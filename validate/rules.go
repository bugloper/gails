package validate

import (
	"fmt"
	"net/mail"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

var builtins = map[string]ruleDef{
	"min": {fn: compare(func(n, p float64) bool { return n >= p }), message: sizeMessage("at least"), check: numberParam},
	"max": {fn: compare(func(n, p float64) bool { return n <= p }), message: sizeMessage("at most"), check: numberParam},
	"len": {fn: compare(func(n, p float64) bool { return n == p }), message: sizeMessage("exactly"), check: numberParam},
	"oneof": {fn: oneOf, message: func(_ reflect.Kind, p string) string {
		return "must be one of: " + strings.Join(strings.Fields(p), ", ")
	}, check: nonEmptyParam},
	"email": {fn: StringRule(isEmail), message: fixed("must be a valid email address")},
	"url":   {fn: StringRule(isHTTPURL), message: fixed("must be a valid http or https URL")},
	"uuid":  {fn: StringRule(isUUID), message: fixed("must be a valid UUID")},
}

func fixed(msg string) func(reflect.Kind, string) string {
	return func(reflect.Kind, string) string { return msg }
}

func numberParam(p string) error {
	if _, err := strconv.ParseFloat(p, 64); err != nil {
		return fmt.Errorf("parameter %q is not a number", p)
	}
	return nil
}

func nonEmptyParam(p string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("parameter is required")
	}
	return nil
}

// measure returns the value compared by min/max/len: rune count for strings,
// length for collections and the value itself for numbers.
func measure(v reflect.Value) (float64, bool) {
	switch v.Kind() {
	case reflect.String:
		return float64(utf8.RuneCountInString(v.String())), true
	case reflect.Slice, reflect.Array, reflect.Map:
		return float64(v.Len()), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		return v.Float(), true
	}
	return 0, false
}

func compare(ok func(n, p float64) bool) Rule {
	return func(v reflect.Value, param string) bool {
		n, measurable := measure(v)
		if !measurable {
			return false
		}
		p, _ := strconv.ParseFloat(param, 64) // checked when the plan was built
		return ok(n, p)
	}
}

func sizeMessage(bound string) func(reflect.Kind, string) string {
	return func(k reflect.Kind, p string) string {
		switch k {
		case reflect.String:
			return fmt.Sprintf("must be %s %s characters", bound, p)
		case reflect.Slice, reflect.Array, reflect.Map:
			return fmt.Sprintf("must have %s %s items", bound, p)
		}
		if bound == "exactly" {
			return "must equal " + p
		}
		return fmt.Sprintf("must be %s %s", bound, p)
	}
}

func oneOf(v reflect.Value, param string) bool {
	var s string
	switch v.Kind() {
	case reflect.String:
		s = v.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		s = strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s = strconv.FormatUint(v.Uint(), 10)
	default:
		return false
	}
	for _, opt := range strings.Fields(param) {
		if s == opt {
			return true
		}
	}
	return false
}

func isEmail(s string, _ string) bool {
	if len(s) > 254 {
		return false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return false
	}
	_, domain, _ := strings.Cut(s, "@")
	return strings.Contains(domain, ".") && !strings.HasSuffix(domain, ".")
}

func isHTTPURL(s string, _ string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func isUUID(s string, _ string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}
