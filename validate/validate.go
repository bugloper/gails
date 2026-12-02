// Package validate validates structs using `validate` struct tags for simple
// per-field rules and an optional Validate(ctx) method for everything else.
//
//	type CreateUser struct {
//		Name  string `json:"name"  validate:"required,min=2,max=100"`
//		Email string `json:"email" validate:"required,email"`
//		Age   int    `json:"age"   validate:"min=18"`
//	}
//
// Cross-field and conditional rules that don't fit a tag belong in Go code:
//
//	func (u CreateUser) Validate(ctx context.Context) error {
//		var errs validate.Errors
//		if u.Age < 21 && u.Plan == "pro" {
//			errs.Add("plan", "invalid", "requires age 21+")
//		}
//		return errs.OrNil()
//	}
//
// omitempty skips a field's rules when it is the zero value, or nil for
// pointer fields: a non-nil pointer to "" is an explicit value and is checked.
//
// Field names in errors are the json tag names, so they match what the
// client sent. Nested structs and slices of structs are validated
// recursively, with paths like "address.city" and "items[2].sku".
package validate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/gails/gails/problem"
)

// FieldError is a single failed rule.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Errors is a list of field errors. It implements error and maps to a 422
// problem response.
type Errors []FieldError

// Add appends a field error.
func (e *Errors) Add(field, code, message string) {
	*e = append(*e, FieldError{Field: field, Code: code, Message: message})
}

// OrNil returns e as an error, or nil if it is empty. Return this from
// Validate methods so an empty list is not mistaken for a failure.
func (e Errors) OrNil() error {
	if len(e) == 0 {
		return nil
	}
	return e
}

// Error implements error.
func (e Errors) Error() string {
	parts := make([]string, len(e))
	for i, f := range e {
		parts[i] = f.Field + " " + f.Message
	}
	return "validation failed: " + strings.Join(parts, "; ")
}

// Problem implements problem.Problemer.
func (e Errors) Problem() *problem.Error {
	fields := make([]problem.FieldError, len(e))
	for i, f := range e {
		fields[i] = problem.FieldError(f)
	}
	return &problem.Error{Status: http.StatusUnprocessableEntity, Title: "Validation Failed", Detail: "one or more fields are invalid", Fields: fields}
}

// Validatable is implemented by types with rules beyond struct tags. Validate
// runs after tag rules; returning Errors merges them into the result, any
// other non-nil error aborts validation and is returned as is.
type Validatable interface {
	Validate(ctx context.Context) error
}

// Rule reports whether v satisfies the rule with the given parameter
// (the text after '=' in the tag, or "").
type Rule func(v reflect.Value, param string) bool

// StringRule adapts a function over strings to a Rule. Non-string fields fail.
func StringRule(fn func(s, param string) bool) Rule {
	return func(v reflect.Value, param string) bool {
		return v.Kind() == reflect.String && fn(v.String(), param)
	}
}

type ruleDef struct {
	fn      Rule
	message func(k reflect.Kind, param string) string
	check   func(param string) error // validates the tag parameter at plan time
}

// Validator holds rules and a cache of parsed struct tags. The zero value is
// not usable; use New. A Validator is safe for concurrent use, except that
// Register must complete before the first call to Struct.
type Validator struct {
	rules map[string]ruleDef
	plans sync.Map // reflect.Type → *plan or error
}

// New returns a Validator with the built-in rules: required, omitempty, min,
// max, len, oneof, email, url, uuid, eqfield and required_if.
func New() *Validator {
	v := &Validator{rules: make(map[string]ruleDef, len(builtins))}
	for name, r := range builtins {
		v.rules[name] = r
	}
	return v
}

// Register adds a custom rule. message is the error text and may contain
// "{param}". Register panics if the name is empty, contains ',' or '=', or
// shadows a built-in rule.
func (v *Validator) Register(name string, fn Rule, message string) {
	if name == "" || strings.ContainsAny(name, ",= ") {
		panic(fmt.Sprintf("validate: invalid rule name %q", name))
	}
	if _, ok := builtins[name]; ok || name == "required" || name == "omitempty" || name == "eqfield" || name == "required_if" {
		panic(fmt.Sprintf("validate: rule %q is built in and cannot be replaced", name))
	}
	v.rules[name] = ruleDef{fn: fn, message: func(_ reflect.Kind, p string) string {
		return strings.ReplaceAll(message, "{param}", p)
	}}
}

var std = New()

// Struct validates s with the built-in rules. Use a Validator from New to
// add custom rules.
func Struct(ctx context.Context, s any) error { return std.Struct(ctx, s) }

// Struct validates s, which must be a struct or a pointer to one. It returns
// nil, an Errors value, or another error for misuse (bad tags, wrong type)
// or one returned by a Validate method.
func (v *Validator) Struct(ctx context.Context, s any) error {
	rv := reflect.ValueOf(s)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return errors.New("validate: nil pointer")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return fmt.Errorf("validate: expected a struct, got %s", rv.Type())
	}
	var errs Errors
	if err := v.validateStruct(ctx, rv, "", &errs); err != nil {
		return err
	}
	return errs.OrNil()
}

type fieldPlan struct {
	index    []int
	name     string // display/JSON name
	goName   string
	required bool
	omit     bool
	reqIf    *crossRef
	eqField  *crossRef
	rules    []boundRule
}

type crossRef struct {
	index []int
	name  string // display name of the other field
	value string // for required_if
}

type boundRule struct {
	name  string
	param string
	def   ruleDef
}

type plan struct {
	fields []fieldPlan
}

func (v *Validator) planFor(t reflect.Type) (*plan, error) {
	if p, ok := v.plans.Load(t); ok {
		if err, isErr := p.(error); isErr {
			return nil, err
		}
		return p.(*plan), nil
	}
	p, err := v.buildPlan(t)
	if err != nil {
		v.plans.Store(t, err)
		return nil, err
	}
	v.plans.Store(t, p)
	return p, nil
}

func (v *Validator) buildPlan(t reflect.Type) (*plan, error) {
	p := &plan{}
	type pending struct {
		field        int // index into p.fields
		kind, target string
		value        string
	}
	var refs []pending
	for _, sf := range reflect.VisibleFields(t) {
		if !sf.IsExported() || sf.Anonymous {
			continue
		}
		tag := sf.Tag.Get("validate")
		if tag == "-" {
			continue
		}
		if _, isAssoc := sf.Tag.Lookup("orm"); isAssoc {
			continue // ORM associations are not validated with their owner
		}
		fp := fieldPlan{index: sf.Index, name: displayName(sf), goName: sf.Name}
		self := len(p.fields)
		for _, part := range splitTag(tag) {
			name, param, _ := strings.Cut(part, "=")
			switch name {
			case "required":
				fp.required = true
			case "omitempty":
				fp.omit = true
			case "eqfield":
				if !sf.Type.Comparable() {
					return nil, fmt.Errorf("validate: %s.%s: eqfield needs a comparable type", t, sf.Name)
				}
				refs = append(refs, pending{field: self, kind: "eqfield", target: param})
			case "required_if":
				target, val, ok := strings.Cut(param, " ")
				if !ok {
					return nil, fmt.Errorf("validate: %s.%s: required_if needs \"Field value\"", t, sf.Name)
				}
				refs = append(refs, pending{field: self, kind: "required_if", target: target, value: val})
			default:
				def, ok := v.rules[name]
				if !ok {
					return nil, fmt.Errorf("validate: %s.%s: unknown rule %q", t, sf.Name, name)
				}
				if def.check != nil {
					if err := def.check(param); err != nil {
						return nil, fmt.Errorf("validate: %s.%s: rule %q: %v", t, sf.Name, name, err)
					}
				}
				fp.rules = append(fp.rules, boundRule{name: name, param: param, def: def})
			}
		}
		p.fields = append(p.fields, fp)
	}
	byGoName := make(map[string]int, len(p.fields))
	for i, f := range p.fields {
		byGoName[f.goName] = i
	}
	for _, r := range refs {
		self := &p.fields[r.field]
		oi, ok := byGoName[r.target]
		if !ok {
			return nil, fmt.Errorf("validate: %s.%s: %s refers to unknown or untagged-out field %q", t, self.goName, r.kind, r.target)
		}
		other := p.fields[oi]
		ref := &crossRef{index: other.index, name: other.name, value: r.value}
		if r.kind == "eqfield" {
			self.eqField = ref
		} else {
			self.reqIf = ref
		}
	}
	return p, nil
}

func splitTag(tag string) []string {
	if tag == "" {
		return nil
	}
	parts := strings.Split(tag, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func displayName(sf reflect.StructField) string {
	for _, key := range []string{"json", "form", "query"} {
		if tag, ok := sf.Tag.Lookup(key); ok {
			name, _, _ := strings.Cut(tag, ",")
			if name != "" && name != "-" {
				return name
			}
		}
	}
	return sf.Name
}

func (v *Validator) validateStruct(ctx context.Context, rv reflect.Value, prefix string, errs *Errors) error {
	p, err := v.planFor(rv.Type())
	if err != nil {
		return err
	}
	for i := range p.fields {
		fp := &p.fields[i]
		fv := rv.FieldByIndex(fp.index)
		path := prefix + fp.name

		required := fp.required
		if fp.reqIf != nil {
			if fmt.Sprint(deref(rv.FieldByIndex(fp.reqIf.index)).Interface()) == fp.reqIf.value {
				required = true
			}
		}
		isNilPtr := fv.Kind() == reflect.Pointer && fv.IsNil()
		if required && (isNilPtr || fv.IsZero()) {
			code := "required"
			if fp.reqIf != nil && !fp.required {
				code = "required_if"
			}
			errs.Add(path, code, "is required")
			continue
		}
		if isNilPtr {
			continue
		}
		val := deref(fv)
		// omitempty skips zero values; for pointers, only nil counts as empty,
		// so an explicit "" in a PATCH body is still validated.
		if fp.omit && fv.Kind() != reflect.Pointer && val.IsZero() {
			continue
		}
		failed := false
		for _, r := range fp.rules {
			if !r.def.fn(val, r.param) {
				errs.Add(path, r.name, r.def.message(val.Kind(), r.param))
				failed = true
				break
			}
		}
		if !failed && fp.eqField != nil {
			other := deref(rv.FieldByIndex(fp.eqField.index))
			if !other.IsValid() || !val.Equal(other) {
				errs.Add(path, "eqfield", "must match "+fp.eqField.name)
				failed = true
			}
		}
		if failed {
			continue
		}
		if err := v.nested(ctx, val, path, errs); err != nil {
			return err
		}
	}
	return v.callValidate(ctx, rv, prefix, errs)
}

func (v *Validator) nested(ctx context.Context, val reflect.Value, path string, errs *Errors) error {
	switch val.Kind() {
	case reflect.Struct:
		return v.validateStruct(ctx, val, path+".", errs)
	case reflect.Slice, reflect.Array:
		et := val.Type().Elem()
		for et.Kind() == reflect.Pointer {
			et = et.Elem()
		}
		if et.Kind() != reflect.Struct {
			return nil
		}
		for i := 0; i < val.Len(); i++ {
			ev := val.Index(i)
			if ev.Kind() == reflect.Pointer && ev.IsNil() {
				continue
			}
			if err := v.validateStruct(ctx, deref(ev), path+"["+strconv.Itoa(i)+"].", errs); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *Validator) callValidate(ctx context.Context, rv reflect.Value, prefix string, errs *Errors) error {
	var target any
	if rv.CanAddr() {
		target = rv.Addr().Interface()
	} else if rv.CanInterface() {
		target = rv.Interface()
	}
	vd, ok := target.(Validatable)
	if !ok {
		return nil
	}
	err := vd.Validate(ctx)
	if err == nil {
		return nil
	}
	var ve Errors
	if errors.As(err, &ve) {
		for _, f := range ve {
			f.Field = prefix + f.Field
			*errs = append(*errs, f)
		}
		return nil
	}
	return err
}

func deref(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	return v
}
