package orm

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/gails/gails/orm/dialect"
)

// builder accumulates SQL text and bind arguments. Values only ever enter
// the SQL as placeholders; identifiers only ever enter quoted.
type builder struct {
	d    dialect.Dialect
	sb   strings.Builder
	args []any
}

func (b *builder) write(s string)    { b.sb.WriteString(s) }
func (b *builder) ident(name string) { b.sb.WriteString(b.d.QuoteIdent(name)) }
func (b *builder) arg(v any) {
	b.args = append(b.args, v)
	b.sb.WriteString(b.d.Placeholder(len(b.args)))
}
func (b *builder) String() string { return b.sb.String() }

// fragment appends a SQL fragment written with '?' placeholders, binding
// args. "??" is a literal '?' (for Postgres jsonb operators). A slice
// argument expands to a list, so "id IN (?)" works with []int64; an empty
// slice becomes NULL, which matches nothing. Placeholders inside quoted
// strings are left alone.
func (b *builder) fragment(frag string, args []any) error {
	n := 0
	var quote byte
	for i := 0; i < len(frag); i++ {
		c := frag[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
			b.sb.WriteByte(c)
		case c == '\'' || c == '"':
			quote = c
			b.sb.WriteByte(c)
		case c == '?' && i+1 < len(frag) && frag[i+1] == '?':
			b.sb.WriteByte('?')
			i++
		case c == '?':
			if n >= len(args) {
				return fmt.Errorf("orm: %q has more placeholders than arguments (%d)", frag, len(args))
			}
			b.expand(args[n])
			n++
		default:
			b.sb.WriteByte(c)
		}
	}
	if n != len(args) {
		return fmt.Errorf("orm: %q has %d placeholders but %d arguments", frag, n, len(args))
	}
	return nil
}

func (b *builder) expand(v any) {
	if _, isValuer := v.(driver.Valuer); !isValuer {
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8 {
			if rv.Len() == 0 {
				b.write("NULL")
				return
			}
			for i := 0; i < rv.Len(); i++ {
				if i > 0 {
					b.write(", ")
				}
				b.arg(rv.Index(i).Interface())
			}
			return
		}
	}
	b.arg(v)
}

// --- typed columns ---

// Col is a typed column of model T holding values of type V. Generated
// model code declares one per column (PostCols.Title), so predicates are
// checked by the compiler: PostCols.Title.Eq(42) does not compile.
type Col[T, V any] struct{ name string }

// C declares a column. Generated code calls it; hand-written declarations
// work too: var Title = orm.C[Post, string]("title").
func C[T, V any](name string) Col[T, V] { return Col[T, V]{name: name} }

// Name returns the column name.
func (c Col[T, V]) Name() string { return c.name }

func (c Col[T, V]) column() string { return c.name }
func (c Col[T, V]) model(T)        {}

// Column is any column of model T; Update and Select take them.
type Column[T any] interface {
	column() string
	model(T)
}

func (c Col[T, V]) cmp(op string, v V) Cond[T] {
	return Cond[T]{func(b *builder, table string) error {
		b.ident(table + "." + c.name)
		b.write(" " + op + " ")
		b.arg(v)
		return nil
	}}
}

// Eq is column = v.
func (c Col[T, V]) Eq(v V) Cond[T] { return c.cmp("=", v) }

// NotEq is column <> v.
func (c Col[T, V]) NotEq(v V) Cond[T] { return c.cmp("<>", v) }

// Gt is column > v.
func (c Col[T, V]) Gt(v V) Cond[T] { return c.cmp(">", v) }

// Gte is column >= v.
func (c Col[T, V]) Gte(v V) Cond[T] { return c.cmp(">=", v) }

// Lt is column < v.
func (c Col[T, V]) Lt(v V) Cond[T] { return c.cmp("<", v) }

// Lte is column <= v.
func (c Col[T, V]) Lte(v V) Cond[T] { return c.cmp("<=", v) }

// Like is column LIKE pattern. Escape user input with EscapeLike.
func (c Col[T, V]) Like(pattern string) Cond[T] {
	return Cond[T]{func(b *builder, table string) error {
		b.ident(table + "." + c.name)
		b.write(" LIKE ")
		b.arg(pattern)
		return nil
	}}
}

// In is column IN (vs...). An empty list matches nothing.
func (c Col[T, V]) In(vs ...V) Cond[T] {
	return Cond[T]{func(b *builder, table string) error {
		b.ident(table + "." + c.name)
		b.write(" IN (")
		b.expand(vs)
		b.write(")")
		return nil
	}}
}

// IsNull is column IS NULL.
func (c Col[T, V]) IsNull() Cond[T] {
	return Cond[T]{func(b *builder, table string) error { b.ident(table + "." + c.name); b.write(" IS NULL"); return nil }}
}

// IsNotNull is column IS NOT NULL.
func (c Col[T, V]) IsNotNull() Cond[T] {
	return Cond[T]{func(b *builder, table string) error {
		b.ident(table + "." + c.name)
		b.write(" IS NOT NULL")
		return nil
	}}
}

// Asc orders by the column ascending.
func (c Col[T, V]) Asc() Order[T] { return Order[T]{column: c.name} }

// Desc orders by the column descending.
func (c Col[T, V]) Desc() Order[T] { return Order[T]{column: c.name, desc: true} }

// Set assigns v to the column in UpdateAll.
func (c Col[T, V]) Set(v V) Assignment[T] { return Assignment[T]{column: c.name, value: v} }

// EscapeLike escapes %, _ and \ so s matches literally inside a LIKE pattern.
func EscapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Cond is a WHERE condition on model T.
type Cond[T any] struct {
	build func(b *builder, table string) error
}

func combine[T any](op string, conds []Cond[T]) Cond[T] {
	return Cond[T]{func(b *builder, table string) error {
		if len(conds) == 0 {
			if op == "AND" {
				b.write("TRUE")
			} else {
				b.write("FALSE")
			}
			return nil
		}
		b.write("(")
		for i, c := range conds {
			if i > 0 {
				b.write(" " + op + " ")
			}
			if err := c.build(b, table); err != nil {
				return err
			}
		}
		b.write(")")
		return nil
	}}
}

// And joins conditions with AND.
func And[T any](conds ...Cond[T]) Cond[T] { return combine("AND", conds) }

// Or joins conditions with OR.
func Or[T any](conds ...Cond[T]) Cond[T] { return combine("OR", conds) }

// Not negates a condition.
func Not[T any](c Cond[T]) Cond[T] {
	return Cond[T]{func(b *builder, table string) error {
		b.write("NOT (")
		if err := c.build(b, table); err != nil {
			return err
		}
		b.write(")")
		return nil
	}}
}

// SQLCond is a condition from a SQL fragment with '?' placeholders, for
// combining with And/Or: orm.Or(PostCols.Draft.Eq(true), orm.SQLCond[Post]("views > ?", 100)).
func SQLCond[T any](frag string, args ...any) Cond[T] {
	return Cond[T]{func(b *builder, _ string) error {
		b.write("(")
		if err := b.fragment(frag, args); err != nil {
			return err
		}
		b.write(")")
		return nil
	}}
}

// Order is an ORDER BY term on model T.
type Order[T any] struct {
	column string
	desc   bool
	raw    string // validated "col [ASC|DESC]" from OrderSQL
}

// Assignment is a column = value pair for UpdateAll.
type Assignment[T any] struct {
	column string
	value  any
}

// Assoc names an association of model T for Preload. Generated code
// declares them (PostAssoc.Comments); A builds one by name. Nested
// associations use dots: A[Post]("Comments.Author").
type Assoc[T any] struct{ path string }

// A refers to an association by Go field name, checked when the query runs.
func A[T any](path string) Assoc[T] { return Assoc[T]{path: path} }

// Then extends the path into an association of the associated model:
// PostAssoc.Comments.Then(CommentAssoc.Author). That the next association
// belongs to the associated model is checked when the query runs.
func (a Assoc[T]) Then(next interface{ Path() string }) Assoc[T] {
	return Assoc[T]{path: a.path + "." + next.Path()}
}

// Path returns the dotted association path.
func (a Assoc[T]) Path() string { return a.path }

var orderTerm = regexp.MustCompile(`(?i)^\s*([a-z_][a-z0-9_]*)(?:\.([a-z_][a-z0-9_]*))?(?:\s+(asc|desc))?(?:\s+nulls\s+(first|last))?\s*$`)

// parseOrder validates "col [ASC|DESC] [NULLS FIRST|LAST], ..." and renders
// it with quoted identifiers. Unqualified columns must belong to m.
func parseOrder(d dialect.Dialect, m *meta, spec string) (string, error) {
	var out []string
	for _, term := range strings.Split(spec, ",") {
		g := orderTerm.FindStringSubmatch(term)
		if g == nil {
			return "", fmt.Errorf("orm: invalid order %q: expected column [ASC|DESC] [NULLS FIRST|LAST]", term)
		}
		col := g[1]
		if g[2] != "" {
			col = g[1] + "." + g[2]
		} else if m.byColumn[col] == nil {
			return "", fmt.Errorf("orm: invalid order %q: %s has no column %q", term, m.typ.Name(), col)
		} else {
			col = m.table + "." + col
		}
		s := d.QuoteIdent(col)
		if g[3] != "" {
			s += " " + strings.ToUpper(g[3])
		}
		if g[4] != "" {
			s += " NULLS " + strings.ToUpper(g[4])
		}
		out = append(out, s)
	}
	return strings.Join(out, ", "), nil
}
