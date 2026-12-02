package orm

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gails/gails/orm/dialect"
)

func TestFragment(t *testing.T) {
	cases := []struct {
		frag     string
		args     []any
		want     string
		wantArgs int
		err      string
	}{
		{"a = ? AND b = ?", []any{1, "x"}, "a = $1 AND b = $2", 2, ""},
		{"id IN (?)", []any{[]int64{1, 2, 3}}, "id IN ($1, $2, $3)", 3, ""},
		{"id IN (?)", []any{[]int64{}}, "id IN (NULL)", 0, ""},
		{"data = ?", []any{[]byte("raw")}, "data = $1", 1, ""},
		{"settings ?? 'k' AND n = ?", []any{1}, "settings ? 'k' AND n = $1", 1, ""},
		{"name = '?' OR name = ?", []any{"a"}, "name = '?' OR name = $1", 1, ""},
		{`"we?ird" = ?`, []any{1}, `"we?ird" = $1`, 1, ""},
		{"a = ? AND b = ?", []any{1}, "", 0, "more placeholders"},
		{"a = ?", []any{1, 2}, "", 0, "1 placeholders but 2 arguments"},
	}
	for _, c := range cases {
		b := &builder{d: dialect.Postgres{}}
		err := b.fragment(c.frag, c.args)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: err = %v, want %q", c.frag, err, c.err)
			}
			continue
		}
		if err != nil || b.String() != c.want || len(b.args) != c.wantArgs {
			t.Errorf("%q: got %q (%d args, %v), want %q (%d args)", c.frag, b.String(), len(b.args), err, c.want, c.wantArgs)
		}
	}
}

type orderModel struct {
	Model
	Title string
}

func TestParseOrder(t *testing.T) {
	m, err := metaOf(reflect.TypeOf(orderModel{}))
	if err != nil {
		t.Fatal(err)
	}
	d := dialect.Postgres{}
	ok := map[string]string{
		"title":                       `"order_models"."title"`,
		"title desc, id":              `"order_models"."title" DESC, "order_models"."id"`,
		" created_at ASC NULLS LAST ": `"order_models"."created_at" ASC NULLS LAST`,
		"users.name":                  `"users"."name"`,
	}
	for in, want := range ok {
		if got, err := parseOrder(d, m, in); err != nil || got != want {
			t.Errorf("parseOrder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "nope", "title; drop table x", "title desc desc", "(select 1)", "title,", "1"} {
		if got, err := parseOrder(d, m, bad); err == nil {
			t.Errorf("parseOrder(%q) = %q, want error", bad, got)
		}
	}
}

func TestConditions(t *testing.T) {
	title := C[orderModel, string]("title")
	id := C[orderModel, int64]("id")
	cond := And(title.Eq("a"), Or(id.In(1, 2), Not(title.IsNull())), SQLCond[orderModel]("length(title) > ?", 3))
	b := &builder{d: dialect.Postgres{}}
	if err := cond.build(b, "t"); err != nil {
		t.Fatal(err)
	}
	want := `("t"."title" = $1 AND ("t"."id" IN ($2, $3) OR NOT ("t"."title" IS NULL)) AND (length(title) > $4))`
	if b.String() != want || len(b.args) != 4 {
		t.Errorf("got  %s\nwant %s", b.String(), want)
	}
	b = &builder{d: dialect.Postgres{}}
	_ = Or[orderModel]().build(b, "t")
	if b.String() != "FALSE" {
		t.Errorf("empty Or = %q", b.String())
	}
	if EscapeLike(`50%_a\b`) != `50\%\_a\\b` {
		t.Errorf("EscapeLike = %q", EscapeLike(`50%_a\b`))
	}
}

// staleModel's scanner was "generated" before Title was added.
type staleModel struct {
	Model
	Title string
}

func (m *staleModel) ORMScanTargets(cols []string, targets []any) error {
	for i, c := range cols {
		switch c {
		case "id":
			targets[i] = &m.ID
		case "created_at":
			targets[i] = &m.CreatedAt
		case "updated_at":
			targets[i] = &m.UpdatedAt
		default:
			return fmt.Errorf("orm: result column %q has no field in staleModel", c)
		}
	}
	return nil
}

func TestStaleGeneratedScanner(t *testing.T) {
	if _, err := metaOf(reflect.TypeOf(staleModel{})); err == nil || !strings.Contains(err.Error(), "out of date") {
		t.Fatalf("expected stale-code error, got %v", err)
	}
}
