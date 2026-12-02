package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

func runHook(ctx context.Context, rec any, hook string) error {
	var err error
	switch hook {
	case "BeforeSave":
		if h, ok := rec.(BeforeSaver); ok {
			err = h.BeforeSave(ctx)
		}
	case "BeforeCreate":
		if h, ok := rec.(BeforeCreator); ok {
			err = h.BeforeCreate(ctx)
		}
	case "BeforeUpdate":
		if h, ok := rec.(BeforeUpdater); ok {
			err = h.BeforeUpdate(ctx)
		}
	case "AfterCreate":
		if h, ok := rec.(AfterCreator); ok {
			err = h.AfterCreate(ctx)
		}
	case "AfterUpdate":
		if h, ok := rec.(AfterUpdater); ok {
			err = h.AfterUpdate(ctx)
		}
	case "AfterSave":
		if h, ok := rec.(AfterSaver); ok {
			err = h.AfterSave(ctx)
		}
	case "BeforeDelete":
		if h, ok := rec.(BeforeDeleter); ok {
			err = h.BeforeDelete(ctx)
		}
	case "AfterDelete":
		if h, ok := rec.(AfterDeleter); ok {
			err = h.AfterDelete(ctx)
		}
	}
	return err
}

func runHooks(ctx context.Context, rec any, hooks ...string) error {
	for _, h := range hooks {
		if err := runHook(ctx, rec, h); err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) queueAfterCommit(ctx context.Context, rec any) {
	if h, ok := rec.(AfterCommitter); ok {
		db.afterCommit(ctx, h.AfterCommit)
	}
}

// timestamp is the stored precision of timestamptz (microseconds), so the
// value in memory equals the value read back.
func (db *DB) timestamp() time.Time { return db.now().UTC().Truncate(time.Microsecond) }

// returning appends RETURNING with every column and scans the row into rec.
func (db *DB) execReturning(ctx context.Context, m *meta, b *builder, rec reflect.Value) (bool, error) {
	b.write(" RETURNING ")
	for i, f := range m.fields {
		if i > 0 {
			b.write(", ")
		}
		b.ident(f.column)
	}
	rows, err := db.query(ctx, b.String(), b.args)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return false, rows.Err()
	}
	cols, err := rows.Columns()
	if err != nil {
		return false, err
	}
	sc, err := newRowScanner(m, cols, 0)
	if err != nil {
		return false, err
	}
	if err := sc.scan(rows, rec); err != nil {
		return false, err
	}
	return true, rows.Close()
}

func isZero(v reflect.Value) bool { return v.IsZero() }

// Create validates rec, runs its callbacks, inserts it and reads back every
// column (generated ID, defaults, timestamps). Zero CreatedAt/UpdatedAt are
// set to now; a zero UUID primary key is generated.
func Create[T any](ctx context.Context, db *DB, rec *T) error {
	return db.write(ctx, func(db *DB) error { return create(ctx, db, rec) })
}

func create[T any](ctx context.Context, db *DB, rec *T) error {
	m, err := metaFor[T]()
	if err != nil {
		return err
	}
	if err := db.validator.Struct(ctx, rec); err != nil {
		return err
	}
	if err := runHooks(ctx, rec, "BeforeSave", "BeforeCreate"); err != nil {
		return err
	}
	v := reflect.ValueOf(rec).Elem()
	now := db.timestamp()
	for _, f := range []*field{m.created, m.updated} {
		if f != nil && isZero(v.FieldByIndex(f.index)) {
			v.FieldByIndex(f.index).Set(reflect.ValueOf(now))
		}
	}
	if m.pk.typ == reflect.TypeFor[UUID]() && isZero(v.FieldByIndex(m.pk.index)) {
		v.FieldByIndex(m.pk.index).Set(reflect.ValueOf(NewUUID()))
	}

	b := &builder{d: db.dialect}
	b.write("INSERT INTO ")
	b.ident(m.table)
	var cols []*field
	for _, f := range m.fields {
		fv := v.FieldByIndex(f.index)
		if (f == m.pk || f.dbDefault) && isZero(fv) {
			continue
		}
		cols = append(cols, f)
	}
	if len(cols) == 0 {
		b.write(" DEFAULT VALUES")
	} else {
		b.write(" (")
		for i, f := range cols {
			if i > 0 {
				b.write(", ")
			}
			b.ident(f.column)
		}
		b.write(") VALUES (")
		for i, f := range cols {
			if i > 0 {
				b.write(", ")
			}
			b.arg(v.FieldByIndex(f.index).Interface())
		}
		b.write(")")
	}
	if _, err := db.execReturning(ctx, m, b, v); err != nil {
		return err
	}
	if err := runHooks(ctx, rec, "AfterCreate", "AfterSave"); err != nil {
		return err
	}
	db.queueAfterCommit(ctx, rec)
	return nil
}

// Update validates rec, runs its callbacks and writes it back by primary
// key, then reads every column back. With cols, only those columns (plus
// updated_at) are written; otherwise all columns except id and created_at.
// Models with a LockVersion field are updated only if the version is
// unchanged, else ErrStaleObject is returned.
func Update[T any](ctx context.Context, db *DB, rec *T, cols ...Column[T]) error {
	return db.write(ctx, func(db *DB) error { return update(ctx, db, rec, cols) })
}

func update[T any](ctx context.Context, db *DB, rec *T, cols []Column[T]) error {
	m, err := metaFor[T]()
	if err != nil {
		return err
	}
	if err := db.validator.Struct(ctx, rec); err != nil {
		return err
	}
	if err := runHooks(ctx, rec, "BeforeSave", "BeforeUpdate"); err != nil {
		return err
	}
	v := reflect.ValueOf(rec).Elem()
	if m.updated != nil {
		v.FieldByIndex(m.updated.index).Set(reflect.ValueOf(db.timestamp()))
	}

	var set []*field
	if len(cols) == 0 {
		for _, f := range m.fields {
			if f != m.pk && f != m.created && f != m.deleted && f != m.lock {
				set = append(set, f)
			}
		}
	} else {
		seen := map[*field]bool{}
		for _, c := range cols {
			f := m.byColumn[c.column()]
			if f == nil {
				return fmt.Errorf("orm: %s has no column %q", m.typ.Name(), c.column())
			}
			if f == m.pk || f == m.lock {
				return fmt.Errorf("orm: Update cannot set %q", f.column)
			}
			seen[f] = true
			set = append(set, f)
		}
		if m.updated != nil && !seen[m.updated] {
			set = append(set, m.updated)
		}
	}

	b := &builder{d: db.dialect}
	b.write("UPDATE ")
	b.ident(m.table)
	b.write(" SET ")
	for i, f := range set {
		if i > 0 {
			b.write(", ")
		}
		b.ident(f.column)
		b.write(" = ")
		b.arg(v.FieldByIndex(f.index).Interface())
	}
	if m.lock != nil {
		b.write(", ")
		b.ident(m.lock.column)
		b.write(" = ")
		b.ident(m.lock.column)
		b.write(" + 1")
	}
	b.write(" WHERE ")
	b.ident(m.pk.column)
	b.write(" = ")
	b.arg(v.FieldByIndex(m.pk.index).Interface())
	if m.lock != nil {
		b.write(" AND ")
		b.ident(m.lock.column)
		b.write(" = ")
		b.arg(v.FieldByIndex(m.lock.index).Interface())
	}
	found, err := db.execReturning(ctx, m, b, v)
	if err != nil {
		return err
	}
	if !found {
		if m.lock != nil {
			return ErrStaleObject
		}
		return ErrNotFound
	}
	if err := runHooks(ctx, rec, "AfterUpdate", "AfterSave"); err != nil {
		return err
	}
	db.queueAfterCommit(ctx, rec)
	return nil
}

// Delete removes rec by primary key, running BeforeDelete/AfterDelete. For
// soft-delete models it sets deleted_at instead. It returns ErrNotFound if
// no row was affected.
func Delete[T any](ctx context.Context, db *DB, rec *T) error {
	return deleteRecord(ctx, db, rec, false)
}

// HardDelete removes rec even if the model uses soft delete.
func HardDelete[T any](ctx context.Context, db *DB, rec *T) error {
	return deleteRecord(ctx, db, rec, true)
}

func deleteRecord[T any](ctx context.Context, db *DB, rec *T, hard bool) error {
	return db.write(ctx, func(db *DB) error { return deleteOne(ctx, db, rec, hard) })
}

func deleteOne[T any](ctx context.Context, db *DB, rec *T, hard bool) error {
	m, err := metaFor[T]()
	if err != nil {
		return err
	}
	if err := runHook(ctx, rec, "BeforeDelete"); err != nil {
		return err
	}
	v := reflect.ValueOf(rec).Elem()
	b := &builder{d: db.dialect}
	soft := m.deleted != nil && !hard
	if soft {
		now := db.timestamp()
		b.write("UPDATE ")
		b.ident(m.table)
		b.write(" SET ")
		b.ident(m.deleted.column)
		b.write(" = ")
		b.arg(now)
		b.write(" WHERE ")
		b.ident(m.pk.column)
		b.write(" = ")
		b.arg(v.FieldByIndex(m.pk.index).Interface())
		b.write(" AND ")
		b.ident(m.deleted.column)
		b.write(" IS NULL")
		n, err := execRows(ctx, db, b)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		v.FieldByIndex(m.deleted.index).Set(reflect.ValueOf(&now))
	} else {
		b.write("DELETE FROM ")
		b.ident(m.table)
		b.write(" WHERE ")
		b.ident(m.pk.column)
		b.write(" = ")
		b.arg(v.FieldByIndex(m.pk.index).Interface())
		n, err := execRows(ctx, db, b)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
	}
	if err := runHook(ctx, rec, "AfterDelete"); err != nil {
		return err
	}
	db.queueAfterCommit(ctx, rec)
	return nil
}

func execRows(ctx context.Context, db *DB, b *builder) (int64, error) {
	res, err := db.Exec(ctx, b.String(), b.args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// maxParams is Postgres' bind-parameter limit per statement.
const maxParams = 65535

// InsertAll inserts recs with multi-row INSERTs and reads every column back
// into recs. Like Rails' insert_all it skips validations and callbacks;
// timestamps and UUID keys are still filled in. Integer primary keys and
// `db:",default"` columns are left to the database when zero in every record.
func InsertAll[T any](ctx context.Context, db *DB, recs []T) error {
	return db.write(ctx, func(db *DB) error { return insertAll(ctx, db, recs) })
}

func insertAll[T any](ctx context.Context, db *DB, recs []T) error {
	if len(recs) == 0 {
		return nil
	}
	m, err := metaFor[T]()
	if err != nil {
		return err
	}
	now := db.timestamp()
	isUUID := m.pk.typ == reflect.TypeFor[UUID]()
	for i := range recs {
		v := reflect.ValueOf(&recs[i]).Elem()
		for _, f := range []*field{m.created, m.updated} {
			if f != nil && isZero(v.FieldByIndex(f.index)) {
				v.FieldByIndex(f.index).Set(reflect.ValueOf(now))
			}
		}
		if isUUID && isZero(v.FieldByIndex(m.pk.index)) {
			v.FieldByIndex(m.pk.index).Set(reflect.ValueOf(NewUUID()))
		}
	}
	var cols []*field
	for _, f := range m.fields {
		if f == m.pk || f.dbDefault {
			zeros := 0
			for i := range recs {
				if isZero(reflect.ValueOf(&recs[i]).Elem().FieldByIndex(f.index)) {
					zeros++
				}
			}
			if zeros == len(recs) {
				continue
			}
			if zeros > 0 {
				return fmt.Errorf("orm: InsertAll: column %q is set in some records and zero in others", f.column)
			}
		}
		cols = append(cols, f)
	}
	if len(cols) == 0 {
		return errors.New("orm: InsertAll: no columns to insert")
	}
	batch := maxParams / len(cols)
	for start := 0; start < len(recs); start += batch {
		end := min(start+batch, len(recs))
		if err := insertBatch(ctx, db, m, cols, recs[start:end]); err != nil {
			return err
		}
	}
	return nil
}

func insertBatch[T any](ctx context.Context, db *DB, m *meta, cols []*field, recs []T) error {
	b := &builder{d: db.dialect}
	b.write("INSERT INTO ")
	b.ident(m.table)
	b.write(" (")
	for i, f := range cols {
		if i > 0 {
			b.write(", ")
		}
		b.ident(f.column)
	}
	b.write(") VALUES ")
	for r := range recs {
		if r > 0 {
			b.write(", ")
		}
		v := reflect.ValueOf(&recs[r]).Elem()
		b.write("(")
		for i, f := range cols {
			if i > 0 {
				b.write(", ")
			}
			b.arg(v.FieldByIndex(f.index).Interface())
		}
		b.write(")")
	}
	b.write(" RETURNING ")
	b.write(quotedColumns(db, m, false))
	rows, err := db.query(ctx, b.String(), b.args)
	if err != nil {
		return err
	}
	defer rows.Close()
	resCols, err := rows.Columns()
	if err != nil {
		return err
	}
	sc, err := newRowScanner(m, resCols, 0)
	if err != nil {
		return err
	}
	// Postgres returns rows of a single INSERT ... VALUES in input order.
	i := 0
	for rows.Next() {
		if i >= len(recs) {
			return errors.New("orm: InsertAll: more rows returned than inserted")
		}
		if err := sc.scan(rows, reflect.ValueOf(&recs[i]).Elem()); err != nil {
			return err
		}
		i++
	}
	return rows.Err()
}

func quotedColumns(db *DB, m *meta, qualified bool) string {
	key := quotedKey{dialect: db.dialect.Name(), qualified: qualified}
	if s, ok := m.quoted.Load(key); ok {
		return s.(string)
	}
	cols := make([]string, len(m.fields))
	for i, f := range m.fields {
		name := f.column
		if qualified {
			name = m.table + "." + name
		}
		cols[i] = db.dialect.QuoteIdent(name)
	}
	s := strings.Join(cols, ", ")
	m.quoted.Store(key, s)
	return s
}

// Upsert inserts rec, or on a conflict over the given columns (which need a
// unique index) updates every other column except id and created_at, then
// reads the row back. It skips validations and callbacks, like Rails' upsert.
func Upsert[T any](ctx context.Context, db *DB, rec *T, conflict ...Column[T]) error {
	return db.write(ctx, func(db *DB) error { return upsert(ctx, db, rec, conflict) })
}

func upsert[T any](ctx context.Context, db *DB, rec *T, conflict []Column[T]) error {
	m, err := metaFor[T]()
	if err != nil {
		return err
	}
	if len(conflict) == 0 {
		return errors.New("orm: Upsert needs the conflict columns")
	}
	v := reflect.ValueOf(rec).Elem()
	now := db.timestamp()
	for _, f := range []*field{m.created, m.updated} {
		if f != nil && isZero(v.FieldByIndex(f.index)) {
			v.FieldByIndex(f.index).Set(reflect.ValueOf(now))
		}
	}
	if m.pk.typ == reflect.TypeFor[UUID]() && isZero(v.FieldByIndex(m.pk.index)) {
		v.FieldByIndex(m.pk.index).Set(reflect.ValueOf(NewUUID()))
	}
	keys := map[string]bool{}
	for _, c := range conflict {
		if m.byColumn[c.column()] == nil {
			return fmt.Errorf("orm: %s has no column %q", m.typ.Name(), c.column())
		}
		keys[c.column()] = true
	}
	b := &builder{d: db.dialect}
	b.write("INSERT INTO ")
	b.ident(m.table)
	b.write(" (")
	var cols []*field
	for _, f := range m.fields {
		if (f == m.pk || f.dbDefault) && isZero(v.FieldByIndex(f.index)) {
			continue
		}
		cols = append(cols, f)
	}
	for i, f := range cols {
		if i > 0 {
			b.write(", ")
		}
		b.ident(f.column)
	}
	b.write(") VALUES (")
	for i, f := range cols {
		if i > 0 {
			b.write(", ")
		}
		b.arg(v.FieldByIndex(f.index).Interface())
	}
	b.write(") ON CONFLICT (")
	for i, c := range conflict {
		if i > 0 {
			b.write(", ")
		}
		b.ident(c.column())
	}
	b.write(") DO UPDATE SET ")
	n := 0
	for _, f := range cols {
		if f == m.pk || f == m.created || keys[f.column] {
			continue
		}
		if n > 0 {
			b.write(", ")
		}
		b.ident(f.column)
		b.write(" = EXCLUDED.")
		b.ident(f.column)
		n++
	}
	if n == 0 {
		return errors.New("orm: Upsert has no columns to update")
	}
	_, err = db.execReturning(ctx, m, b, v)
	return err
}
