package orm

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gails/gails/orm/dialect"
	"github.com/gails/gails/problem"
)

type sentinel struct {
	msg    string
	status int
	detail string
}

func (e *sentinel) Error() string           { return e.msg }
func (e *sentinel) Problem() *problem.Error { return problem.New(e.status, e.detail) }

var (
	// ErrNotFound is returned when a query for one record matches none. It
	// renders as 404.
	ErrNotFound error = &sentinel{"orm: record not found", http.StatusNotFound, "record not found"}
	// ErrStaleObject is returned when an optimistic-locking update finds the
	// record changed since it was loaded. It renders as 409.
	ErrStaleObject error = &sentinel{"orm: stale object (lock_version changed)", http.StatusConflict, "the record was modified by someone else; reload and retry"}
)

// ConstraintError is a violated database constraint. Unique, foreign-key,
// not-null and check violations render as 422 field errors.
type ConstraintError struct {
	Kind       string // "unique", "foreign_key", "not_null", "check"
	Constraint string
	Table      string
	Columns    []string
	Err        error
}

func (e *ConstraintError) Error() string {
	return "orm: " + e.Kind + " constraint " + e.Constraint + " violated"
}
func (e *ConstraintError) Unwrap() error { return e.Err }

// IsUnique reports whether err is a unique-constraint violation.
func IsUnique(err error) bool {
	var ce *ConstraintError
	return errors.As(err, &ce) && ce.Kind == "unique"
}

// Problem implements problem.Problemer.
func (e *ConstraintError) Problem() *problem.Error {
	m, ok := constraintMessages[e.Kind]
	if !ok {
		m = [2]string{"invalid", "is invalid"}
	}
	code, msg := m[0], m[1]
	field := strings.Join(e.Columns, ",")
	if field == "" {
		field = e.Constraint
	}
	p := problem.Unprocessable("the record violates a database constraint", problem.FieldError{Field: field, Code: code, Message: msg})
	p.Title = "Validation Failed"
	return p
}

var constraintMessages = map[string][2]string{
	"unique":      {"taken", "has already been taken"},
	"foreign_key": {"invalid_reference", "refers to a record that does not exist, or is still referenced"},
	"not_null":    {"required", "is required"},
	"check":       {"invalid", "is invalid"},
}

func translateError(err error) error {
	var dce *dialect.ConstraintError
	if errors.As(err, &dce) {
		return &ConstraintError{Kind: dce.Kind, Constraint: dce.Constraint, Table: dce.Table, Columns: dce.Columns, Err: dce.Err}
	}
	return err
}
