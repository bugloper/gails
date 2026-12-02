package orm

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/gails/gails/internal/naming"
)

// Q is a query for model T. It is an immutable value: every method returns
// a new query, so partial queries can be shared and extended safely.
type Q[T any] struct {
	db       *DB
	m        *meta
	err      error
	wheres   []func(*builder, string) error
	ordersT  []Order[T]
	limit    int
	offset   int
	preloads []string
	joins    []string
	unscoped bool
	lock     bool
	distinct bool
}

// Query starts a query for model T.
func Query[T any](db *DB) Q[T] {
	m, err := metaFor[T]()
	return Q[T]{db: db, m: m, err: err, limit: -1}
}

func (q Q[T]) withErr(err error) Q[T] {
	if q.err == nil {
		q.err = err
	}
	return q
}

// Where adds typed conditions, ANDed with existing ones.
func (q Q[T]) Where(conds ...Cond[T]) Q[T] {
	ws := slices.Clip(q.wheres)
	for _, c := range conds {
		ws = append(ws, c.build)
	}
	q.wheres = ws
	return q
}

// WhereSQL adds a condition written in SQL with '?' placeholders:
//
//	q.WhereSQL("published = ? AND views > ?", true, 100)
//
// Values are always bound as parameters. A slice argument expands for IN.
// The fragment is SQL: never build it from user input.
func (q Q[T]) WhereSQL(frag string, args ...any) Q[T] {
	return q.Where(SQLCond[T](frag, args...))
}

// Order adds typed ORDER BY terms.
func (q Q[T]) Order(orders ...Order[T]) Q[T] {
	q.ordersT = append(slices.Clip(q.ordersT), orders...)
	return q
}

// OrderSQL adds ORDER BY terms like "created_at DESC, title". Each term must
// be a column of T (or table.column) with an optional direction and NULLS
// FIRST/LAST; anything else is an error, so a validated user-supplied sort
// field (see gails.SortFrom) is safe here.
func (q Q[T]) OrderSQL(spec string) Q[T] {
	if q.err != nil {
		return q
	}
	s, err := parseOrder(q.db.dialect, q.m, spec)
	if err != nil {
		return q.withErr(err)
	}
	q.ordersT = append(slices.Clip(q.ordersT), Order[T]{raw: s})
	return q
}

// Limit caps the number of rows.
func (q Q[T]) Limit(n int) Q[T] { q.limit = n; return q }

// Offset skips rows.
func (q Q[T]) Offset(n int) Q[T] { q.offset = n; return q }

// Unscoped includes soft-deleted rows.
func (q Q[T]) Unscoped() Q[T] { q.unscoped = true; return q }

// ForUpdate locks the selected rows (SELECT ... FOR UPDATE); use it inside a
// transaction.
func (q Q[T]) ForUpdate() Q[T] { q.lock = true; return q }

// Distinct selects distinct rows, useful with has_many Joins.
func (q Q[T]) Distinct() Q[T] { q.distinct = true; return q }

// Scope applies reusable query functions:
//
//	func Published(q orm.Q[Post]) orm.Q[Post] { return q.Where(PostCols.Published.Eq(true)) }
//	orm.Query[Post](db).Scope(Published).All(ctx)
func (q Q[T]) Scope(fns ...func(Q[T]) Q[T]) Q[T] {
	for _, fn := range fns {
		q = fn(q)
	}
	return q
}

// Preload loads associations after the main query, one query per
// association level (no N+1): q.Preload(PostAssoc.Comments.Then("Author")).
func (q Q[T]) Preload(assocs ...Assoc[T]) Q[T] {
	ps := slices.Clip(q.preloads)
	for _, a := range assocs {
		ps = append(ps, a.path)
	}
	q.preloads = ps
	return q
}

// Joins adds an INNER JOIN to an association, for filtering on its columns
// with WhereSQL("users.active = ?", true). It does not load the association.
func (q Q[T]) Joins(assocs ...Assoc[T]) Q[T] {
	js := slices.Clip(q.joins)
	for _, a := range assocs {
		js = append(js, a.path)
	}
	q.joins = js
	return q
}

func (q Q[T]) whereClause(b *builder) error {
	var conds []func(*builder, string) error
	if q.m.deleted != nil && !q.unscoped {
		col := q.m.table + "." + q.m.deleted.column
		conds = append(conds, func(b *builder, _ string) error { b.ident(col); b.write(" IS NULL"); return nil })
	}
	conds = append(conds, q.wheres...)
	for i, c := range conds {
		if i == 0 {
			b.write(" WHERE ")
		} else {
			b.write(" AND ")
		}
		if err := c(b, q.m.table); err != nil {
			return err
		}
	}
	return nil
}

func (q Q[T]) joinClause(b *builder) error {
	for _, name := range q.joins {
		a, tm, err := q.m.assoc(name)
		if err != nil {
			return err
		}
		switch a.kind {
		case belongsTo:
			b.write(" INNER JOIN ")
			b.ident(tm.table)
			b.write(" ON ")
			b.ident(tm.table + "." + a.targetKey)
			b.write(" = ")
			b.ident(q.m.table + "." + a.ownerKey)
		case hasOne, hasMany:
			b.write(" INNER JOIN ")
			b.ident(tm.table)
			b.write(" ON ")
			b.ident(tm.table + "." + a.targetKey)
			b.write(" = ")
			b.ident(q.m.table + "." + a.ownerKey)
		case manyToMany:
			b.write(" INNER JOIN ")
			b.ident(a.joinTable)
			b.write(" ON ")
			b.ident(a.joinTable + "." + a.targetKey)
			b.write(" = ")
			b.ident(q.m.table + "." + a.ownerKey)
			b.write(" INNER JOIN ")
			b.ident(tm.table)
			b.write(" ON ")
			b.ident(tm.table + ".id")
			b.write(" = ")
			b.ident(a.joinTable + "." + a.joinKey)
		}
		if tm.deleted != nil {
			b.write(" AND ")
			b.ident(tm.table + "." + tm.deleted.column)
			b.write(" IS NULL")
		}
	}
	return nil
}

func (q Q[T]) orderClause(b *builder, defaultPK bool, reverse bool) {
	terms := make([]string, 0, len(q.ordersT)+1)
	for _, o := range q.ordersT {
		s := o.raw
		if s == "" {
			s = q.db.dialect.QuoteIdent(q.m.table + "." + o.column)
			if o.desc {
				s += " DESC"
			}
		}
		terms = append(terms, s)
	}
	if len(terms) == 0 && defaultPK {
		terms = append(terms, q.db.dialect.QuoteIdent(q.m.table+"."+q.m.pk.column))
	}
	if reverse {
		for i, t := range terms {
			terms[i] = reverseTerm(t)
		}
	}
	if len(terms) > 0 {
		b.write(" ORDER BY " + strings.Join(terms, ", "))
	}
}

func reverseTerm(t string) string {
	switch {
	case strings.Contains(t, " DESC"):
		return strings.Replace(t, " DESC", " ASC", 1)
	case strings.Contains(t, " ASC"):
		return strings.Replace(t, " ASC", " DESC", 1)
	}
	if i := strings.Index(t, " NULLS"); i >= 0 {
		return t[:i] + " DESC" + t[i:]
	}
	return t + " DESC"
}

// selectSQL renders the SELECT.
func (q Q[T]) selectSQL(cols string, defaultOrder, reverse bool) (string, []any, error) {
	if q.err != nil {
		return "", nil, q.err
	}
	b := &builder{d: q.db.dialect}
	b.write("SELECT ")
	if q.distinct {
		b.write("DISTINCT ")
	}
	b.write(cols)
	b.write(" FROM ")
	b.ident(q.m.table)
	if err := q.joinClause(b); err != nil {
		return "", nil, err
	}
	if err := q.whereClause(b); err != nil {
		return "", nil, err
	}
	q.orderClause(b, defaultOrder, reverse)
	if q.limit >= 0 {
		b.write(" LIMIT " + strconv.Itoa(q.limit))
	}
	if q.offset > 0 {
		b.write(" OFFSET " + strconv.Itoa(q.offset))
	}
	if q.lock {
		b.write(" FOR UPDATE")
	}
	return b.String(), b.args, nil
}

func (q Q[T]) columnList() string { return quotedColumns(q.db, q.m, true) }

// All returns every matching row.
func (q Q[T]) All(ctx context.Context) ([]T, error) {
	return q.fetch(ctx, false, false)
}

func (q Q[T]) fetch(ctx context.Context, defaultOrder, reverse bool) ([]T, error) {
	if q.err != nil {
		return nil, q.err
	}
	query, args, err := q.selectSQL(q.columnList(), defaultOrder, reverse)
	if err != nil {
		return nil, err
	}
	rows, err := q.db.query(ctx, query, args)
	if err != nil {
		return nil, err
	}
	v, err := scanAll(rows, q.m)
	if err != nil {
		return nil, err
	}
	out := v.Interface().([]T)
	if len(q.preloads) > 0 && len(out) > 0 {
		if err := preload(ctx, q.db, q.m, reflect.ValueOf(out), q.preloads); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Each streams matching rows without loading them all into memory. Stop
// early by breaking out of the loop. Preload is not supported with Each.
func (q Q[T]) Each(ctx context.Context) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		if q.err != nil {
			yield(zero, q.err)
			return
		}
		if len(q.preloads) > 0 {
			yield(zero, errors.New("orm: Preload is not supported with Each; use All in batches"))
			return
		}
		query, args, err := q.selectSQL(q.columnList(), false, false)
		if err != nil {
			yield(zero, err)
			return
		}
		rows, err := q.db.query(ctx, query, args)
		if err != nil {
			yield(zero, err)
			return
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			yield(zero, err)
			return
		}
		sc, err := newRowScanner(q.m, cols, 0)
		if err != nil {
			yield(zero, err)
			return
		}
		for rows.Next() {
			var t T
			if err := sc.scan(rows, reflect.ValueOf(&t).Elem()); err != nil {
				yield(zero, err)
				return
			}
			if !yield(t, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(zero, err)
		}
	}
}

func (q Q[T]) one(ctx context.Context, reverse bool) (T, error) {
	var zero T
	q.limit = 1
	out, err := q.fetch(ctx, true, reverse)
	if err != nil {
		return zero, err
	}
	if len(out) == 0 {
		return zero, ErrNotFound
	}
	return out[0], nil
}

// First returns the first row by the query's order, or by primary key.
// It returns ErrNotFound when nothing matches.
func (q Q[T]) First(ctx context.Context) (T, error) { return q.one(ctx, false) }

// Last returns the last row by the query's order, or by primary key.
func (q Q[T]) Last(ctx context.Context) (T, error) { return q.one(ctx, true) }

// Find returns the row with the given primary key. A string id is parsed
// into the key's type, so c.Param("id") can be passed directly; an
// unparsable id is ErrNotFound.
func (q Q[T]) Find(ctx context.Context, id any) (T, error) {
	if q.err != nil {
		var zero T
		return zero, q.err
	}
	key, err := coerceKey(q.m.pk.typ, id)
	if err != nil {
		var zero T
		return zero, ErrNotFound
	}
	pk := q.m.table + "." + q.m.pk.column
	return q.Where(Cond[T]{func(b *builder, _ string) error { b.ident(pk); b.write(" = "); b.arg(key); return nil }}).First(ctx)
}

// FindBy returns the first row matching conds, or ErrNotFound.
func (q Q[T]) FindBy(ctx context.Context, conds ...Cond[T]) (T, error) {
	return q.Where(conds...).First(ctx)
}

func coerceKey(t reflect.Type, id any) (any, error) {
	s, isString := id.(string)
	if !isString {
		return id, nil
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.ParseInt(s, 10, 64)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.ParseUint(s, 10, 64)
	}
	if t == reflect.TypeFor[UUID]() {
		return ParseUUID(s)
	}
	return s, nil
}

// Count returns the number of matching rows (ignoring Limit and Offset).
func (q Q[T]) Count(ctx context.Context) (int64, error) {
	if q.err != nil {
		return 0, q.err
	}
	q.limit, q.offset, q.ordersT = -1, 0, nil
	cols := "count(*)"
	if q.distinct {
		q.distinct = false
		cols = "count(DISTINCT " + q.db.dialect.QuoteIdent(q.m.table+"."+q.m.pk.column) + ")"
	}
	query, args, err := q.selectSQL(cols, false, false)
	if err != nil {
		return 0, err
	}
	var n int64
	err = q.scalar(ctx, query, args, &n)
	return n, err
}

// Exists reports whether any row matches.
func (q Q[T]) Exists(ctx context.Context) (bool, error) {
	q.limit, q.ordersT = 1, nil
	query, args, err := q.selectSQL("1", false, false)
	if err != nil {
		return false, err
	}
	var one int
	err = q.scalar(ctx, query, args, &one)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (q Q[T]) scalar(ctx context.Context, query string, args []any, dst any) error {
	rows, err := q.db.query(ctx, query, args)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return ErrNotFound
	}
	if err := rows.Scan(dst); err != nil {
		return err
	}
	return rows.Close()
}

// Pluck returns one column of the matching rows.
//
//	titles, err := orm.Pluck(ctx, orm.Query[Post](db), PostCols.Title)
func Pluck[T, V any](ctx context.Context, q Q[T], col Col[T, V]) ([]V, error) {
	if q.err != nil {
		return nil, q.err
	}
	query, args, err := q.selectSQL(q.db.dialect.QuoteIdent(q.m.table+"."+col.name), false, false)
	if err != nil {
		return nil, err
	}
	rows, err := q.db.query(ctx, query, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []V
	for rows.Next() {
		var v V
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// UpdateAll sets columns on every matching row without loading them,
// skipping callbacks, validations and updated_at (as Rails' update_all).
func (q Q[T]) UpdateAll(ctx context.Context, sets ...Assignment[T]) (int64, error) {
	if q.err != nil {
		return 0, q.err
	}
	if len(sets) == 0 {
		return 0, errors.New("orm: UpdateAll needs at least one assignment")
	}
	if len(q.joins) > 0 || q.limit >= 0 || q.offset > 0 {
		return 0, errors.New("orm: UpdateAll does not support Joins, Limit or Offset")
	}
	b := &builder{d: q.db.dialect}
	b.write("UPDATE ")
	b.ident(q.m.table)
	b.write(" SET ")
	for i, s := range sets {
		if i > 0 {
			b.write(", ")
		}
		b.ident(s.column)
		b.write(" = ")
		b.arg(s.value)
	}
	if err := q.whereClause(b); err != nil {
		return 0, err
	}
	return q.execCount(ctx, b)
}

// DeleteAll deletes every matching row without loading them and without
// callbacks. For soft-delete models it sets deleted_at; HardDeleteAll removes
// the rows.
func (q Q[T]) DeleteAll(ctx context.Context) (int64, error) {
	if q.m != nil && q.m.deleted != nil {
		now := q.db.now().UTC()
		return q.UpdateAll(ctx, Assignment[T]{column: q.m.deleted.column, value: now})
	}
	return q.HardDeleteAll(ctx)
}

// HardDeleteAll deletes every matching row, even for soft-delete models.
func (q Q[T]) HardDeleteAll(ctx context.Context) (int64, error) {
	if q.err != nil {
		return 0, q.err
	}
	if len(q.joins) > 0 || q.limit >= 0 || q.offset > 0 {
		return 0, errors.New("orm: DeleteAll does not support Joins, Limit or Offset")
	}
	b := &builder{d: q.db.dialect}
	b.write("DELETE FROM ")
	b.ident(q.m.table)
	if err := q.whereClause(b); err != nil {
		return 0, err
	}
	return q.execCount(ctx, b)
}

func (q Q[T]) execCount(ctx context.Context, b *builder) (n int64, err error) {
	err = q.db.write(ctx, func(db *DB) error {
		res, err := db.Exec(ctx, b.String(), b.args...)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}

// SQL runs a raw query (in the dialect's placeholder syntax, $1 for
// Postgres) and scans the rows into R by column name, using the same
// mapping as models. Every result column must map to a field of R.
//
//	rows, err := orm.SQL[Report](ctx, db, `SELECT user_id, count(*) AS posts FROM posts GROUP BY 1 HAVING count(*) > $1`, 10)
//
// R needs no primary key or table; its fields map to columns by `db` tag or
// snake_case name.
func SQL[R any](ctx context.Context, db *DB, query string, args ...any) ([]R, error) {
	m, err := resultMeta(reflect.TypeFor[R]())
	if err != nil {
		return nil, err
	}
	rows, err := db.query(ctx, query, args)
	if err != nil {
		return nil, err
	}
	v, err := scanAll(rows, m)
	if err != nil {
		return nil, err
	}
	return v.Interface().([]R), nil
}

// resultMeta builds column mappings for a result struct that may lack a
// primary key (reports, projections).
func resultMeta(t reflect.Type) (*meta, error) {
	if m, err := metaOf(t); err == nil {
		return m, nil
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("orm: SQL result type %s must be a struct", t)
	}
	m := &meta{typ: t, byColumn: map[string]*field{}}
	for _, sf := range reflect.VisibleFields(t) {
		if !sf.IsExported() || (sf.Anonymous && sf.Type.Kind() == reflect.Struct && !isColumnType(sf.Type)) {
			continue
		}
		name, _, _ := strings.Cut(sf.Tag.Get("db"), ",")
		if name == "-" || !isColumnType(sf.Type) {
			continue
		}
		if name == "" {
			name = naming.Snake(sf.Name)
		}
		f := &field{column: name, goName: sf.Name, index: sf.Index, typ: sf.Type}
		m.fields = append(m.fields, f)
		m.byColumn[name] = f
	}
	return m, nil
}
