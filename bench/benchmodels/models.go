// Package benchmodels holds models with generated scanners for the ORM
// benchmarks (bench/orm_test.go). Regenerate with
// go run ./cmd/gails generate models bench/benchmodels.
package benchmodels

import (
	"time"

	"github.com/gails/gails/orm"
)

// BenchPost mirrors bench.ReflectPost, plus generated code.
type BenchPost struct {
	orm.Model
	UserID      int64
	Title       string
	Body        string
	Views       int64
	PublishedAt *time.Time
}
