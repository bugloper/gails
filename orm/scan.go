package orm

import (
	"database/sql"
	"fmt"
	"reflect"
)

// Scannable is implemented by generated model code to scan rows without
// reflection. ORMScanTargets fills targets with pointers to the fields for
// the given columns and reports a column it does not know.
type Scannable interface {
	ORMScanTargets(columns []string, targets []any) error
}

type rowScanner struct {
	m       *meta
	cols    []string // model columns (excluding extras)
	idx     [][]int
	targets []any
	extra   int
}

// newRowScanner maps result columns to fields. The last extra columns are
// not model columns; the caller supplies their targets.
func newRowScanner(m *meta, cols []string, extra int) (*rowScanner, error) {
	s := &rowScanner{m: m, cols: cols[:len(cols)-extra], extra: extra, targets: make([]any, len(cols))}
	if m.scanFast {
		return s, nil
	}
	s.idx = make([][]int, len(s.cols))
	for i, c := range s.cols {
		f := m.byColumn[c]
		if f == nil {
			return nil, fmt.Errorf("orm: result column %q has no field in %s; select only mapped columns or add the field", c, m.typ.Name())
		}
		s.idx[i] = f.index
	}
	return s, nil
}

// scan reads the current row into dst, an addressable struct value.
func (s *rowScanner) scan(rows *sql.Rows, dst reflect.Value, extras ...any) error {
	n := len(s.cols)
	if s.m.scanFast {
		if err := dst.Addr().Interface().(Scannable).ORMScanTargets(s.cols, s.targets[:n]); err != nil {
			return err
		}
	} else {
		for i, ix := range s.idx {
			s.targets[i] = dst.FieldByIndex(ix).Addr().Interface()
		}
	}
	copy(s.targets[n:], extras)
	return rows.Scan(s.targets...)
}

// scanAll reads every row into a new slice of the model type.
func scanAll(rows *sql.Rows, m *meta) (reflect.Value, error) {
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return reflect.Value{}, err
	}
	sc, err := newRowScanner(m, cols, 0)
	if err != nil {
		return reflect.Value{}, err
	}
	out := reflect.MakeSlice(reflect.SliceOf(m.typ), 0, 16)
	for rows.Next() {
		out = reflect.Append(out, reflect.Zero(m.typ))
		if err := sc.scan(rows, out.Index(out.Len()-1)); err != nil {
			return reflect.Value{}, err
		}
	}
	return out, rows.Err()
}
