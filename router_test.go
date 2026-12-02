package gails_test

import (
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/gails/gails"
	"github.com/gails/gails/config"
	"github.com/gails/gails/gailstest"
)

func newApp(opts ...gails.Option) *gails.App {
	return gails.NewAPI(config.Default(config.Test), append([]gails.Option{gails.WithLogger(slog.New(slog.DiscardHandler))}, opts...)...)
}

// echo responds with the route pattern and its params.
func echo(names ...string) gails.HandlerFunc {
	return func(c *gails.Context) error {
		d := gails.Data{"route": c.RoutePattern()}
		for _, n := range names {
			d[n] = c.Param(n)
		}
		return c.JSON(http.StatusOK, d)
	}
}

func TestRouterMatching(t *testing.T) {
	app := newApp()
	app.Get("/", echo())
	app.Get("/posts", echo())
	app.Get("/posts/new", echo())
	app.Get("/posts/{id:int}", echo("id"))
	app.Get("/posts/{slug}", echo("slug"))
	app.Get("/posts/{post_id}/comments/{id}", echo("post_id", "id"))
	app.Get("/files/{path...}", echo("path"))
	app.Get("/u/{id:uuid}", echo("id"))
	app.Get("/v/{ver:v[0-9]+}", echo("ver"))
	ta := gailstest.New(t, app)

	tests := []struct {
		path, route string
		params      map[string]string
	}{
		{"/", "/", nil},
		{"/posts", "/posts", nil},
		{"/posts/new", "/posts/new", nil},
		{"/posts/42", "/posts/{id:int}", map[string]string{"id": "42"}},
		{"/posts/hello-world", "/posts/{slug}", map[string]string{"slug": "hello-world"}},
		{"/posts/7/comments/9", "/posts/{post_id}/comments/{id}", map[string]string{"post_id": "7", "id": "9"}},
		{"/files/a/b/c.txt", "/files/{path...}", map[string]string{"path": "a/b/c.txt"}},
		{"/files/", "/files/{path...}", map[string]string{"path": ""}},
		{"/posts/caf%C3%A9", "/posts/{slug}", map[string]string{"slug": "café"}},
		{"/posts/a%2Fb", "/posts/{slug}", map[string]string{"slug": "a/b"}},
		{"/u/0193a6c4-7f1e-7b2a-9c3d-4e5f60718293", "/u/{id:uuid}", map[string]string{"id": "0193a6c4-7f1e-7b2a-9c3d-4e5f60718293"}},
		{"/v/v2", "/v/{ver:v[0-9]+}", map[string]string{"ver": "v2"}},
	}
	for _, tt := range tests {
		res := ta.Get(tt.path).AssertStatus(http.StatusOK)
		res.AssertJSONPath("route", tt.route)
		for k, v := range tt.params {
			res.AssertJSONPath(k, v)
		}
	}

	for _, p := range []string{"/nope", "/posts/1/comments", "/u/not-a-uuid", "/v/x2", "/files"} {
		ta.Get(p).AssertStatus(http.StatusNotFound).AssertHeader("Content-Type", "application/problem+json")
	}
}

func TestMethodHandling(t *testing.T) {
	app := newApp()
	app.Get("/posts", echo())
	app.Post("/posts", echo())
	app.Delete("/posts/{id}", echo("id"))
	ta := gailstest.New(t, app)

	ta.Request(http.MethodPut, "/posts", nil).
		AssertStatus(http.StatusMethodNotAllowed).
		AssertHeader("Allow", "GET, HEAD, OPTIONS, POST")
	head := ta.Request(http.MethodHead, "/posts", nil).AssertStatus(http.StatusOK)
	if len(head.Body) != 0 {
		t.Errorf("HEAD returned a body")
	}
	ta.Request(http.MethodOptions, "/posts", nil).AssertStatus(http.StatusNoContent).AssertHeader("Allow", "GET, HEAD, OPTIONS, POST")
	// A static route that lacks the method must not shadow a param route that has it.
	app2 := newApp()
	app2.Get("/posts/new", echo())
	app2.Delete("/posts/{id}", echo("id"))
	gailstest.New(t, app2).Delete("/posts/new").AssertStatus(http.StatusOK).AssertJSONPath("id", "new")
}

func TestRedirects(t *testing.T) {
	app := newApp()
	app.Get("/posts", echo())
	app.Post("/posts", echo())
	ta := gailstest.New(t, app)

	ta.Get("/posts/?page=2").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/posts?page=2")
	ta.Post("/posts/", nil).AssertStatus(http.StatusPermanentRedirect)
	ta.Get("/a/../posts").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/posts")
	ta.Get("//posts").AssertStatus(http.StatusMovedPermanently).AssertHeader("Location", "/posts")
	ta.Get("/missing/").AssertStatus(http.StatusNotFound)
}

func TestGroupsNamespacesAndMiddleware(t *testing.T) {
	var trace []string
	mw := func(name string) gails.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				trace = append(trace, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	app := newApp()
	app.Use(mw("global"))
	app.Get("/", echo()).Name("root")
	app.Group("/admin", func(r *gails.Router) {
		r.Use(mw("admin"))
		r.Get("/stats", func(c *gails.Context) error {
			trace = append(trace, "handler:"+c.RouteName())
			return c.NoContent(http.StatusNoContent)
		}, mw("route")).Name("admin_stats")
	})
	app.Namespace("api/v1", func(r *gails.Router) {
		r.Get("/ping", echo()).Name("ping")
	})
	ta := gailstest.New(t, app)

	ta.Get("/admin/stats").AssertStatus(http.StatusNoContent)
	if got := strings.Join(trace, ","); got != "global,admin,route,handler:admin_stats" {
		t.Fatalf("middleware order = %s", got)
	}
	trace = nil
	ta.Get("/nope").AssertStatus(http.StatusNotFound)
	if strings.Join(trace, ",") != "global" {
		t.Fatalf("global middleware must run for 404s, got %v", trace)
	}
	if u, err := app.URL("api_v1_ping"); err != nil || u != "/api/v1/ping" {
		t.Fatalf("namespace URL = %q, %v", u, err)
	}
	if u, _ := app.URL("root"); u != "/" {
		t.Fatalf("root URL = %q", u)
	}
}

func TestURLGeneration(t *testing.T) {
	app := newApp()
	app.Get("/posts/{post_id:int}/comments/{id}", echo()).Name("post_comment")
	app.Get("/files/{path...}", echo()).Name("file")

	if u, err := app.URL("post_comment", 7, "a b/c"); err != nil || u != "/posts/7/comments/a%20b%2Fc" {
		t.Errorf("got %q, %v", u, err)
	}
	if u, err := app.URL("file", "dir/my file.txt"); err != nil || u != "/files/dir/my%20file.txt" {
		t.Errorf("got %q, %v", u, err)
	}
	for _, bad := range [][]any{{1}, {"x", 1}, {1, ""}} {
		if _, err := app.URL("post_comment", bad...); err == nil {
			t.Errorf("URL(post_comment, %v) should fail", bad)
		}
	}
	if _, err := app.URL("missing"); err == nil {
		t.Error("unknown name should fail")
	}
}

func mustPanic(t *testing.T, contains string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		v := recover()
		if v == nil {
			t.Fatalf("expected panic containing %q", contains)
		}
		if msg, _ := v.(string); !strings.Contains(msg, contains) {
			t.Fatalf("panic %q does not contain %q", v, contains)
		}
	}()
	fn()
}

func TestRegistrationErrors(t *testing.T) {
	h := echo()
	mustPanic(t, "conflicts", func() {
		app := newApp()
		app.Get("/posts/{id}", h)
		app.Get("/posts/{slug}", h)
	})
	mustPanic(t, "must start with /", func() { newApp().Get("posts", h) })
	mustPanic(t, "must not end with /", func() { newApp().Get("/posts/", h) })
	mustPanic(t, "whole segments", func() { newApp().Get("/posts/{id}.json", h) })
	mustPanic(t, "last segment", func() { newApp().Get("/f/{p...}/x", h) })
	mustPanic(t, "duplicate parameter", func() { newApp().Get("/a/{id}/b/{id}", h) })
	mustPanic(t, "invalid constraint", func() { newApp().Get("/a/{id:[}", h) })
	mustPanic(t, "already used", func() {
		app := newApp()
		app.Get("/a", h).Name("x")
		app.Get("/b", h).Name("x")
	})
	mustPanic(t, "before routes", func() {
		newApp().Group("", func(r *gails.Router) {
			r.Get("/a", h)
			r.Use(func(next http.Handler) http.Handler { return next })
		})
	})
	mustPanic(t, "already serving", func() {
		app := newApp()
		app.Handler()
		app.Get("/late", h)
	})
}

func TestRoutesListing(t *testing.T) {
	app := newApp()
	app.Get("/posts", listPosts).Name("posts")
	routes := app.Routes()
	if len(routes) != 1 || routes[0].Handler != "gails_test.listPosts" || routes[0].Name != "posts" {
		t.Fatalf("routes = %+v", routes)
	}
}

func listPosts(c *gails.Context) error { return c.NoContent(http.StatusNoContent) }

func FuzzRouter(f *testing.F) {
	app := newApp()
	app.Get("/", echo())
	app.Get("/posts/{id:int}", echo("id"))
	app.Get("/posts/{slug}", echo("slug"))
	app.Get("/posts/{post_id}/comments/{id}", echo("post_id", "id"))
	app.Get("/files/{path...}", echo("path"))
	h := app.Handler()
	for _, s := range []string{"/", "/posts/1", "/posts/%zz", "//..//", "/files/../../etc/passwd", "/posts/1/comments/%2F"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, path string) {
		req, err := http.NewRequest(http.MethodGet, "http://x"+path, nil)
		if err != nil || !strings.HasPrefix(req.URL.Path, "/") {
			return
		}
		w := &discard{h: http.Header{}}
		h.ServeHTTP(w, req) // must not panic
		if w.code == 0 {
			t.Fatalf("no status written for %q", path)
		}
	})
}

type discard struct {
	h    http.Header
	code int
}

func (d *discard) Header() http.Header { return d.h }
func (d *discard) Write(b []byte) (int, error) {
	if d.code == 0 {
		d.code = 200
	}
	return len(b), nil
}
func (d *discard) WriteHeader(c int) {
	if d.code == 0 {
		d.code = c
	}
}
