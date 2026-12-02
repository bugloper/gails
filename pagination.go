package gails

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gails/gails/problem"
	"github.com/gails/gails/validate"
)

// MaxPerPage caps the page size clients can request.
const MaxPerPage = 100

// Page is a requested page of results, 1-based.
type Page struct {
	Number int
	Size   int
}

// PageFrom reads ?page= and ?per_page= with defaultSize as the default page
// size. per_page is clamped to MaxPerPage; non-numeric or non-positive
// values are a 422 error.
func PageFrom(c *Context, defaultSize int) (Page, error) {
	p := Page{Number: 1, Size: defaultSize}
	var errs validate.Errors
	if v := c.Query("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs.Add("page", "min", "must be a positive integer")
		}
		p.Number = n
	}
	if v := c.Query("per_page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs.Add("per_page", "min", "must be a positive integer")
		}
		p.Size = n
	}
	if err := errs.OrNil(); err != nil {
		return Page{}, err
	}
	p.Size = min(p.Size, MaxPerPage)
	return p, nil
}

// Offset is the number of items before this page.
func (p Page) Offset() int { return (p.Number - 1) * p.Size }

// Limit is the page size.
func (p Page) Limit() int { return p.Size }

// PageMeta describes a page in API responses.
type PageMeta struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

// Meta returns pagination metadata for a result set of total items.
func (p Page) Meta(total int64) PageMeta {
	pages := 0
	if p.Size > 0 {
		pages = int((total + int64(p.Size) - 1) / int64(p.Size))
	}
	return PageMeta{Page: p.Number, PerPage: p.Size, Total: total, TotalPages: pages}
}

// Paginated is the standard envelope for paginated collections.
type Paginated[T any] struct {
	Data []T      `json:"data"`
	Meta PageMeta `json:"meta"`
}

// Paginate wraps one page of items. A nil slice is sent as [].
func Paginate[T any](items []T, p Page, total int64) Paginated[T] {
	if items == nil {
		items = []T{}
	}
	return Paginated[T]{Data: items, Meta: p.Meta(total)}
}

// SortField is one ?sort= term.
type SortField struct {
	Field string
	Desc  bool
}

// SortFrom parses ?sort=-created_at,title (a leading '-' means descending)
// and rejects fields not in allowed with a 400, so the result is safe to map
// to database columns.
func SortFrom(c *Context, allowed ...string) ([]SortField, error) {
	raw := c.Query("sort")
	if raw == "" {
		return nil, nil
	}
	var out []SortField
	for _, term := range strings.Split(raw, ",") {
		f := SortField{Field: strings.TrimSpace(term)}
		if rest, ok := strings.CutPrefix(f.Field, "-"); ok {
			f.Field, f.Desc = rest, true
		}
		if !slices.Contains(allowed, f.Field) {
			return nil, problem.New(http.StatusBadRequest, "cannot sort by "+strconv.Quote(f.Field)).
				With("allowed_sort_fields", allowed)
		}
		out = append(out, f)
	}
	return out, nil
}
