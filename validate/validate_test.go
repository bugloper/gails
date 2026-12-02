package validate

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type address struct {
	City string `json:"city" validate:"required"`
}

type item struct {
	SKU string `json:"sku" validate:"required,len=4"`
}

type signup struct {
	Name     string   `json:"name" validate:"required,min=2,max=5"`
	Email    string   `json:"email" validate:"required,email"`
	Age      int      `json:"age" validate:"min=18"`
	Website  string   `json:"website" validate:"omitempty,url"`
	Plan     string   `json:"plan" validate:"oneof=free pro"`
	Password string   `json:"password" validate:"required"`
	Confirm  string   `json:"password_confirmation" validate:"eqfield=Password"`
	Kind     string   `json:"kind"`
	VAT      string   `json:"vat_id" validate:"required_if=Kind business"`
	Nick     *string  `json:"nick" validate:"omitempty,min=3"`
	Address  address  `json:"address"`
	Items    []item   `json:"items" validate:"max=2"`
	Ptr      *address `json:"ptr"`
	Tags     []string `json:"tags" validate:"max=1"`
	ID       string   `json:"id" validate:"omitempty,uuid"`
	Ignored  string   `validate:"-"`
}

func valid() signup {
	return signup{
		Name: "Ann", Email: "ann@example.com", Age: 30, Plan: "free",
		Password: "secret", Confirm: "secret", Address: address{City: "Oslo"},
		Items: []item{{SKU: "AB12"}},
	}
}

func codes(t *testing.T, err error) map[string]string {
	t.Helper()
	if err == nil {
		return nil
	}
	var ve Errors
	if !errors.As(err, &ve) {
		t.Fatalf("expected Errors, got %T: %v", err, err)
	}
	m := map[string]string{}
	for _, f := range ve {
		m[f.Field] = f.Code
	}
	return m
}

func TestValidStruct(t *testing.T) {
	s := valid()
	if err := Struct(context.Background(), &s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRules(t *testing.T) {
	nick := "ab"
	tests := []struct {
		name   string
		mutate func(*signup)
		want   map[string]string
	}{
		{"required", func(s *signup) { s.Name = "" }, map[string]string{"name": "required"}},
		{"min string counts runes", func(s *signup) { s.Name = "é" }, map[string]string{"name": "min"}},
		{"max string", func(s *signup) { s.Name = "abcdef" }, map[string]string{"name": "max"}},
		{"email", func(s *signup) { s.Email = "Ann <ann@example.com>" }, map[string]string{"email": "email"}},
		{"email no tld", func(s *signup) { s.Email = "ann@localhost" }, map[string]string{"email": "email"}},
		{"min number", func(s *signup) { s.Age = 17 }, map[string]string{"age": "min"}},
		{"omitempty skips", func(s *signup) { s.Website = "" }, nil},
		{"url", func(s *signup) { s.Website = "javascript:alert(1)" }, map[string]string{"website": "url"}},
		{"oneof", func(s *signup) { s.Plan = "gold" }, map[string]string{"plan": "oneof"}},
		{"eqfield", func(s *signup) { s.Confirm = "nope" }, map[string]string{"password_confirmation": "eqfield"}},
		{"required_if triggered", func(s *signup) { s.Kind = "business" }, map[string]string{"vat_id": "required_if"}},
		{"required_if satisfied", func(s *signup) { s.Kind = "business"; s.VAT = "X" }, nil},
		{"pointer rules", func(s *signup) { s.Nick = &nick }, map[string]string{"nick": "min"}},
		{"explicit empty pointer is validated", func(s *signup) { e := ""; s.Nick = &e }, map[string]string{"nick": "min"}},
		{"nested struct", func(s *signup) { s.Address.City = "" }, map[string]string{"address.city": "required"}},
		{"nested pointer", func(s *signup) { s.Ptr = &address{} }, map[string]string{"ptr.city": "required"}},
		{"slice of structs", func(s *signup) { s.Items = []item{{SKU: "AB12"}, {SKU: "X"}} }, map[string]string{"items[1].sku": "len"}},
		{"slice length", func(s *signup) { s.Items = make([]item, 3); s.Items[0].SKU = "AAAA" }, map[string]string{"items": "max"}},
		{"slice of strings", func(s *signup) { s.Tags = []string{"a", "b"} }, map[string]string{"tags": "max"}},
		{"uuid", func(s *signup) { s.ID = "not-a-uuid" }, map[string]string{"id": "uuid"}},
		{"uuid ok", func(s *signup) { s.ID = "0193a6c4-7f1e-7b2a-9c3d-4e5f60718293" }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := valid()
			tt.mutate(&s)
			got := codes(t, Struct(context.Background(), s))
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

type withMethod struct {
	A int `json:"a"`
	B int `json:"b"`
}

func (w withMethod) Validate(ctx context.Context) error {
	var errs Errors
	if w.A > w.B {
		errs.Add("a", "lte_b", "must not exceed b")
	}
	return errs.OrNil()
}

type outer struct {
	Inner withMethod `json:"inner"`
}

type failing struct{}

func (*failing) Validate(context.Context) error { return errors.New("db down") }

func TestValidateMethod(t *testing.T) {
	got := codes(t, Struct(context.Background(), outer{Inner: withMethod{A: 2, B: 1}}))
	if got["inner.a"] != "lte_b" {
		t.Fatalf("method errors not merged with prefix: %v", got)
	}
	err := Struct(context.Background(), &failing{})
	if err == nil || err.Error() != "db down" {
		t.Fatalf("non-validation errors must pass through, got %v", err)
	}
}

func TestCustomRule(t *testing.T) {
	v := New()
	v.Register("lower", StringRule(func(s, _ string) bool { return s == strings.ToLower(s) }), "must be lowercase")
	type T struct {
		Slug string `json:"slug" validate:"lower"`
	}
	got := codes(t, v.Struct(context.Background(), T{Slug: "Hello"}))
	if got["slug"] != "lower" {
		t.Fatalf("got %v", got)
	}
}

func TestMisuse(t *testing.T) {
	type badRule struct {
		X string `validate:"nope"`
	}
	type badParam struct {
		X string `validate:"min=abc"`
	}
	type badRef struct {
		X string `validate:"eqfield=Missing"`
	}
	for _, v := range []any{badRule{}, badParam{}, badRef{}, 42} {
		err := Struct(context.Background(), v)
		var ve Errors
		if err == nil || errors.As(err, &ve) {
			t.Errorf("%T: expected a misuse error, got %v", v, err)
		}
	}
}

func TestRegisterPanicsOnBuiltin(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	New().Register("email", StringRule(func(string, string) bool { return true }), "x")
}

func TestProblem(t *testing.T) {
	var errs Errors
	errs.Add("email", "email", "must be a valid email address")
	p := errs.Problem()
	if p.Status != http.StatusUnprocessableEntity || len(p.Fields) != 1 || p.Fields[0].Field != "email" {
		t.Fatalf("unexpected problem: %+v", p)
	}
}

func BenchmarkStruct(b *testing.B) {
	s := valid()
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if err := Struct(ctx, &s); err != nil {
			b.Fatal(err)
		}
	}
}
