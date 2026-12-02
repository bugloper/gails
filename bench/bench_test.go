// Package bench holds microbenchmarks for the request path. They report
// ns/op and allocs/op only; throughput comparisons against other frameworks
// are Phase 6 work with a documented methodology.
//
//	go test ./bench -bench . -benchmem
package bench

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/gails/gails"
	"github.com/gails/gails/config"
)

type sink struct{ h http.Header }

func (s *sink) Header() http.Header         { return s.h }
func (s *sink) Write(b []byte) (int, error) { return len(b), nil }
func (s *sink) WriteHeader(int)             {}

func run(b *testing.B, h http.Handler, path string) {
	req, _ := http.NewRequest(http.MethodGet, path, nil)
	w := &sink{h: http.Header{}}
	b.ReportAllocs()
	for b.Loop() {
		clear(w.h)
		h.ServeHTTP(w, req)
	}
}

var payload = map[string]any{"id": 1, "title": "hello"}

func gailsApp(defaults bool) *gails.App {
	opts := []gails.Option{gails.WithLogger(slog.New(slog.DiscardHandler))}
	if !defaults {
		opts = append(opts, gails.WithoutDefaultMiddleware())
	}
	app := gails.NewAPI(config.Default(config.Production), opts...)
	ok := func(c *gails.Context) error { return c.NoContent(http.StatusNoContent) }
	app.Get("/", ok)
	app.Get("/users", ok)
	app.Get("/users/{id}", func(c *gails.Context) error { return c.JSON(http.StatusOK, payload) })
	app.Get("/orgs/{org}/repos/{repo}/issues/{number:int}/comments", ok)
	app.Resources("posts", posts{})
	return app
}

type posts struct{}

func (posts) Index(c *gails.Context) error { return c.NoContent(204) }
func (posts) Show(c *gails.Context) error  { return c.NoContent(204) }

// Router only: no middleware.
func BenchmarkRouterStatic(b *testing.B) { run(b, gailsApp(false), "/users") }
func BenchmarkRouterParam(b *testing.B)  { run(b, gailsApp(false), "/posts/42") }
func BenchmarkRouterDeep(b *testing.B) {
	run(b, gailsApp(false), "/orgs/gails/repos/gails/issues/42/comments")
}
func BenchmarkRouterNotFound(b *testing.B) { run(b, gailsApp(false), "/nope/nope") }

// Full API profile: request ID, logging (discarded), recovery, security
// headers, body limit, routing and a JSON response.
func BenchmarkAPIStackJSON(b *testing.B) { run(b, gailsApp(true), "/users/42") }

// Baselines with net/http.ServeMux and the same JSON response.
func BenchmarkNetHTTPServeMuxJSON(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		_ = r.PathValue("id")
		data, _ := json.Marshal(payload)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(data)
	})
	run(b, mux, "/users/42")
}

func BenchmarkGailsNoMiddlewareJSON(b *testing.B) { run(b, gailsApp(false), "/users/42") }
