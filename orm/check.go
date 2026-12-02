package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
)

// Check compares models with the live database schema and reports every
// mismatch: missing tables and columns, missing join tables, and nullable
// columns mapped to fields that cannot hold NULL (scanning NULL into them
// fails at runtime). The compiler cannot see the database, so run this in CI
// (gails db:check) or at boot in development.
func Check(ctx context.Context, db *DB, models ...any) error {
	var problems []error
	for _, v := range models {
		t := reflect.TypeOf(v)
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		m, err := metaOf(t)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if err := m.resolve(); err != nil {
			problems = append(problems, err)
		}
		cols, err := tableColumns(ctx, db, m.table)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			problems = append(problems, fmt.Errorf("%s: table %q does not exist", t.Name(), m.table))
			continue
		}
		for _, f := range m.fields {
			nullable, ok := cols[f.column]
			switch {
			case !ok:
				problems = append(problems, fmt.Errorf("%s.%s: column %s.%s does not exist", t.Name(), f.goName, m.table, f.column))
			case nullable && !canHoldNull(f.typ):
				problems = append(problems, fmt.Errorf("%s.%s: column %s.%s is nullable but %s cannot hold NULL; make the field a pointer or the column NOT NULL", t.Name(), f.goName, m.table, f.column, f.typ))
			}
		}
		for _, a := range m.assocs {
			if a.kind != manyToMany {
				continue
			}
			jcols, err := tableColumns(ctx, db, a.joinTable)
			if err != nil {
				return err
			}
			if len(jcols) == 0 {
				problems = append(problems, fmt.Errorf("%s.%s: join table %q does not exist", t.Name(), a.name, a.joinTable))
				continue
			}
			for _, c := range []string{a.targetKey, a.joinKey} {
				if _, ok := jcols[c]; !ok {
					problems = append(problems, fmt.Errorf("%s.%s: join table %q has no column %q", t.Name(), a.name, a.joinTable, c))
				}
			}
		}
	}
	return errors.Join(problems...)
}

func tableColumns(ctx context.Context, db *DB, table string) (map[string]bool, error) {
	rows, err := db.query(ctx, `SELECT column_name, is_nullable = 'YES' FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1`, []any{table})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var name string
		var nullable bool
		if err := rows.Scan(&name, &nullable); err != nil {
			return nil, err
		}
		cols[name] = nullable
	}
	return cols, rows.Err()
}

func canHoldNull(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		return true
	}
	// sql.Null[T], sql.NullString and friends, and JSON[T], accept NULL.
	return reflect.PointerTo(t).Implements(scannerType) && t.Kind() == reflect.Struct
}
