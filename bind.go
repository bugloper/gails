package gails

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gails/gails/problem"
	"github.com/gails/gails/validate"
)

// maxMultipartMemory is how much of a multipart body is held in memory; the
// rest spills to temporary files. The total is still capped by BodyLimit.
const maxMultipartMemory = 32 << 20

// Bind decodes the request body into a new T and validates it.
//
//	in, err := gails.Bind[CreatePost](c)
//	if err != nil {
//		return err // 400 malformed, 415 unsupported type, 422 invalid
//	}
//
// JSON bodies are decoded with encoding/json (unknown fields are ignored);
// urlencoded and multipart forms are decoded using `form` struct tags.
func Bind[T any](c *Context) (T, error) {
	var v T
	err := c.Bind(&v)
	return v, err
}

// BindQuery decodes the query string into a new T using `query` struct tags,
// and validates it.
func BindQuery[T any](c *Context) (T, error) {
	var v T
	err := c.BindQuery(&v)
	return v, err
}

// Bind decodes the request body into dst (a pointer) and validates it.
func (c *Context) Bind(dst any) error {
	ct := c.req.Header.Get("Content-Type")
	mt, _, err := mime.ParseMediaType(ct)
	if ct != "" && err != nil {
		return problem.New(http.StatusUnsupportedMediaType, "malformed Content-Type")
	}
	switch {
	case mt == "application/json" || strings.HasSuffix(mt, "+json"):
		if err := decodeJSON(c.req.Body, dst); err != nil {
			return err
		}
	case mt == "application/x-www-form-urlencoded":
		if err := c.req.ParseForm(); err != nil {
			return formError(err)
		}
		if err := decodeValues(c.req.PostForm, dst, "form"); err != nil {
			return err
		}
	case mt == "multipart/form-data":
		if err := c.req.ParseMultipartForm(maxMultipartMemory); err != nil {
			return formError(err)
		}
		if err := decodeValues(c.req.MultipartForm.Value, dst, "form"); err != nil {
			return err
		}
	case ct == "" && (c.req.Body == nil || c.req.Body == http.NoBody || c.req.ContentLength == 0):
		return problem.BadRequest("request body is empty")
	default:
		return problem.New(http.StatusUnsupportedMediaType, fmt.Sprintf("unsupported Content-Type %q; use application/json or a form encoding", ct))
	}
	return c.validate(dst)
}

// BindQuery decodes the query string into dst (a pointer) and validates it.
func (c *Context) BindQuery(dst any) error {
	if err := decodeValues(c.QueryValues(), dst, "query"); err != nil {
		return err
	}
	return c.validate(dst)
}

func (c *Context) validate(dst any) error {
	t := reflect.TypeOf(dst)
	if t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.Struct {
		return c.app.validator.Struct(c, dst)
	}
	return nil
}

func formError(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return err
	}
	return problem.BadRequest("malformed form body").WithCause(err)
}

func decodeJSON(body io.Reader, dst any) error {
	if body == nil {
		return problem.BadRequest("request body is empty")
	}
	dec := json.NewDecoder(body)
	err := dec.Decode(dst)
	if err == nil {
		if _, err := dec.Token(); err != io.EOF {
			return problem.BadRequest("unexpected data after the JSON value")
		}
		return nil
	}
	var (
		syn *json.SyntaxError
		typ *json.UnmarshalTypeError
		mbe *http.MaxBytesError
	)
	switch {
	case errors.As(err, &mbe):
		return err
	case errors.Is(err, io.EOF):
		return problem.BadRequest("request body is empty")
	case errors.As(err, &syn):
		return problem.BadRequest(fmt.Sprintf("malformed JSON at byte %d", syn.Offset)).WithCause(err)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return problem.BadRequest("malformed JSON: unexpected end of input").WithCause(err)
	case errors.As(err, &typ):
		field := typ.Field
		if field == "" {
			return problem.BadRequest(fmt.Sprintf("JSON body must be %s, got %s", jsonKind(typ.Type), typ.Value))
		}
		return validate.Errors{{Field: field, Code: "type", Message: "must be " + jsonKind(typ.Type)}}
	}
	var inv *json.InvalidUnmarshalError
	if errors.As(err, &inv) {
		return fmt.Errorf("gails: Bind needs a non-nil pointer: %w", err)
	}
	return problem.BadRequest("malformed JSON").WithCause(err)
}

func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "an integer"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "an array"
	case reflect.Struct, reflect.Map:
		return "an object"
	}
	return "a " + t.String()
}

// --- url.Values decoding ---

type valueField struct {
	index []int
	key   string
}

var valueFields sync.Map // struct{reflect.Type; tag string} → []valueField

type fieldsKey struct {
	t   reflect.Type
	tag string
}

func fieldsFor(t reflect.Type, tag string) []valueField {
	k := fieldsKey{t, tag}
	if f, ok := valueFields.Load(k); ok {
		return f.([]valueField)
	}
	var out []valueField
	for _, sf := range reflect.VisibleFields(t) {
		if !sf.IsExported() || sf.Anonymous {
			continue
		}
		name, _, _ := strings.Cut(sf.Tag.Get(tag), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			if j, _, _ := strings.Cut(sf.Tag.Get("json"), ","); j != "" && j != "-" {
				name = j
			} else {
				name = sf.Name
			}
		}
		out = append(out, valueField{index: sf.Index, key: name})
	}
	valueFields.Store(k, out)
	return out
}

var textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()

// decodeValues sets struct fields from form or query values. It supports
// strings, bools, integers, floats, time.Time (RFC 3339), TextUnmarshalers,
// pointers to those, and slices of those. Keys without a field are ignored.
func decodeValues(vals url.Values, dst any, tag string) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("gails: binding %s values needs a pointer to a struct, got %T", tag, dst)
	}
	sv := rv.Elem()
	var errs validate.Errors
	for _, f := range fieldsFor(sv.Type(), tag) {
		in, ok := vals[f.key]
		if !ok || len(in) == 0 {
			continue
		}
		fv := sv.FieldByIndex(f.index)
		if fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() != reflect.Uint8 && !fv.Addr().Type().Implements(textUnmarshaler) {
			s := reflect.MakeSlice(fv.Type(), len(in), len(in))
			for i, v := range in {
				if err := setValue(s.Index(i), v); err != nil {
					errs.Add(f.key, "type", "must be "+describe(fv.Type().Elem()))
					break
				}
			}
			fv.Set(s)
			continue
		}
		if err := setValue(fv, in[0]); err != nil {
			errs.Add(f.key, "type", "must be "+describe(fv.Type()))
		}
	}
	return errs.OrNil()
}

func setValue(v reflect.Value, s string) error {
	if v.Kind() == reflect.Pointer {
		p := reflect.New(v.Type().Elem())
		if err := setValue(p.Elem(), s); err != nil {
			return err
		}
		v.Set(p)
		return nil
	}
	if v.CanAddr() && v.Addr().Type().Implements(textUnmarshaler) {
		return v.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(s))
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(s)
	case reflect.Bool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			if s != "on" { // HTML checkboxes send "on"
				return err
			}
			b = true
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type() == reflect.TypeFor[time.Duration]() {
			d, err := time.ParseDuration(s)
			if err != nil {
				return err
			}
			v.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(s, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(s, 10, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(s, v.Type().Bits())
		if err != nil {
			return err
		}
		v.SetFloat(f)
	default:
		return fmt.Errorf("unsupported field type %s", v.Type())
	}
	return nil
}

func describe(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[time.Time]() {
		return "an RFC 3339 time"
	}
	if t == reflect.TypeFor[time.Duration]() {
		return "a duration"
	}
	return jsonKind(t)
}
