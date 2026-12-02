package gailstest

import (
	"fmt"
	"io"
	"net/http"
	"testing"
)

// recorder captures assertion failures instead of failing the real test.
type recorder struct {
	testing.TB
	failures []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, a ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, a...))
}

func handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
		w.WriteHeader(http.StatusCreated)
		b, _ := io.ReadAll(r.Body)
		if len(b) == 0 {
			b = []byte(`{"data":[{"title":"a"}],"n":1}`)
		}
		_, _ = w.Write(b)
	})
}

func TestAssertions(t *testing.T) {
	app := New(t, handler())
	app.Get("/").
		AssertStatus(http.StatusCreated).
		AssertJSONPath("data.0.title", "a").
		AssertJSONPath("n", 1).
		AssertBodyContains(`"n":1`)
	app.Post("/", JSON{"x": []int{1}}).
		AssertHeader("Content-Type", "application/json").
		AssertJSON(map[string]any{"x": []int{1}})
	app.Post("/", Form{"a": {"b"}}).AssertHeader("Content-Type", "application/x-www-form-urlencoded").AssertBodyContains("a=b")
}

func TestFailuresAreReported(t *testing.T) {
	rec := &recorder{TB: t}
	app := New(rec, handler())
	app.Get("/").
		AssertStatus(200).
		AssertJSONPath("data.5.title", "a").
		AssertJSONPath("missing", 1).
		AssertJSONPath("n", 2).
		AssertHeader("X", "y").
		AssertJSON(JSON{"n": 2})
	if len(rec.failures) != 6 {
		t.Fatalf("expected 6 failures, got %d: %q", len(rec.failures), rec.failures)
	}
}
