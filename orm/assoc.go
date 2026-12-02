package orm

import (
	"context"
	"fmt"
	"reflect"
	"strings"
)

const preloadChunk = 1000

// Load loads associations into one record:
//
//	err := orm.Load(ctx, db, &post, PostAssoc.Comments, PostAssoc.User)
func Load[T any](ctx context.Context, db *DB, rec *T, assocs ...Assoc[T]) error {
	m, err := metaFor[T]()
	if err != nil {
		return err
	}
	paths := make([]string, len(assocs))
	for i, a := range assocs {
		paths[i] = a.path
	}
	return preloadValues(ctx, db, m, []reflect.Value{reflect.ValueOf(rec).Elem()}, paths)
}

func preload(ctx context.Context, db *DB, m *meta, slice reflect.Value, paths []string) error {
	owners := make([]reflect.Value, slice.Len())
	for i := range owners {
		owners[i] = slice.Index(i)
	}
	return preloadValues(ctx, db, m, owners, paths)
}

// preloadValues loads each path into owners (addressable struct values).
// Paths sharing a first segment are loaded once.
func preloadValues(ctx context.Context, db *DB, m *meta, owners []reflect.Value, paths []string) error {
	var order []string
	nested := map[string][]string{}
	for _, p := range paths {
		first, rest, _ := strings.Cut(p, ".")
		if _, seen := nested[first]; !seen {
			order = append(order, first)
			nested[first] = nil
		}
		if rest != "" {
			nested[first] = append(nested[first], rest)
		}
	}
	for _, name := range order {
		a, tm, err := m.assoc(name)
		if err != nil {
			return err
		}
		targets, err := loadAssoc(ctx, db, m, a, tm, owners)
		if err != nil {
			return fmt.Errorf("orm: preloading %s.%s: %w", m.typ.Name(), name, err)
		}
		if rest := nested[name]; len(rest) > 0 && len(targets) > 0 {
			if err := preloadValues(ctx, db, tm, targets, rest); err != nil {
				return err
			}
		}
	}
	return nil
}

// keyOf returns a comparable map key for a column value, dereferencing
// pointers; ok is false for nil.
func keyOf(v reflect.Value) (any, bool) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	return fmt.Sprint(v.Interface()), true
}

func columnValue(v reflect.Value, m *meta, col string) reflect.Value {
	return v.FieldByIndex(m.byColumn[col].index)
}

// loadAssoc loads one association for all owners and returns the loaded
// records as addressable values (for nested preloading).
func loadAssoc(ctx context.Context, db *DB, m *meta, a *assoc, tm *meta, owners []reflect.Value) ([]reflect.Value, error) {
	// Collect distinct owner keys.
	var keys []any
	seen := map[any]bool{}
	for _, o := range owners {
		kv := columnValue(o, m, a.ownerKey)
		k, ok := keyOf(kv)
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		for kv.Kind() == reflect.Pointer {
			kv = kv.Elem()
		}
		keys = append(keys, kv.Interface())
	}

	// Load targets in chunks; group them by the key they matched.
	byKey := map[any][]reflect.Value{}
	var ownerKeyType reflect.Type = m.byColumn[a.ownerKey].typ
	for start := 0; start < len(keys); start += preloadChunk {
		chunk := keys[start:min(start+preloadChunk, len(keys))]
		b := &builder{d: db.dialect}
		b.write("SELECT ")
		b.write(quotedColumns(db, tm, true))
		matchCol := tm.table + "." + a.targetKey
		if a.kind == manyToMany {
			matchCol = a.joinTable + "." + a.targetKey
			b.write(", ")
			b.ident(matchCol)
		}
		b.write(" FROM ")
		b.ident(tm.table)
		if a.kind == manyToMany {
			b.write(" INNER JOIN ")
			b.ident(a.joinTable)
			b.write(" ON ")
			b.ident(a.joinTable + "." + a.joinKey)
			b.write(" = ")
			b.ident(tm.table + "." + tm.pk.column)
		}
		b.write(" WHERE ")
		b.ident(matchCol)
		b.write(" IN (")
		b.expand(chunk)
		b.write(")")
		if tm.deleted != nil {
			b.write(" AND ")
			b.ident(tm.table + "." + tm.deleted.column)
			b.write(" IS NULL")
		}
		b.write(" ORDER BY ")
		b.ident(tm.table + "." + tm.pk.column)
		if err := scanGrouped(ctx, db, tm, a, b, ownerKeyType, byKey); err != nil {
			return nil, err
		}
	}

	// Assign to owners.
	var loaded []reflect.Value
	for _, o := range owners {
		fv := o.FieldByIndex(a.index)
		k, ok := keyOf(columnValue(o, m, a.ownerKey))
		var matches []reflect.Value
		if ok {
			matches = byKey[k]
		}
		if a.many {
			s := reflect.MakeSlice(fv.Type(), len(matches), len(matches))
			for i, t := range matches {
				if a.elemPtr {
					s.Index(i).Set(t.Addr())
				} else {
					s.Index(i).Set(t)
				}
			}
			fv.Set(s)
			for i := range matches {
				el := s.Index(i)
				if a.elemPtr {
					el = el.Elem()
				}
				loaded = append(loaded, el)
			}
			continue
		}
		if len(matches) == 0 {
			fv.Set(reflect.Zero(fv.Type()))
			continue
		}
		if a.elemPtr {
			fv.Set(matches[0].Addr())
			loaded = append(loaded, matches[0])
		} else {
			fv.Set(matches[0])
			loaded = append(loaded, fv)
		}
	}
	return dedupe(loaded), nil
}

// dedupe drops repeated pointers (a belongs_to target shared by owners), so
// nested preloads query each record once.
func dedupe(vs []reflect.Value) []reflect.Value {
	seen := map[uintptr]bool{}
	out := vs[:0]
	for _, v := range vs {
		p := v.Addr().Pointer()
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, v)
	}
	return out
}

func scanGrouped(ctx context.Context, db *DB, tm *meta, a *assoc, b *builder, ownerKeyType reflect.Type, byKey map[any][]reflect.Value) error {
	rows, err := db.query(ctx, b.String(), b.args)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	extra := 0
	if a.kind == manyToMany {
		extra = 1
	}
	sc, err := newRowScanner(tm, cols, extra)
	if err != nil {
		return err
	}
	for rows.Next() {
		rec := reflect.New(tm.typ).Elem()
		var k any
		if a.kind == manyToMany {
			holder := reflect.New(ownerKeyType)
			if err := sc.scan(rows, rec, holder.Interface()); err != nil {
				return err
			}
			k, _ = keyOf(holder.Elem())
		} else {
			if err := sc.scan(rows, rec); err != nil {
				return err
			}
			k, _ = keyOf(columnValue(rec, tm, a.targetKey))
		}
		byKey[k] = append(byKey[k], rec)
	}
	return rows.Err()
}
