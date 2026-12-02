package gails

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/gails/gails/config"
)

type postsCtrl struct{}

func (postsCtrl) Index(c *Context) error { return nil }
func (postsCtrl) Show(c *Context) error  { return nil }

func TestRoutesCommand(t *testing.T) {
	app := NewAPI(config.Default(config.Test), WithLogger(slog.New(slog.DiscardHandler)))
	app.Resources("posts", postsCtrl{})
	app.Get("/up", app.Health).Name("health")
	var out bytes.Buffer
	app.stdout = &out

	if err := app.RunArgs(context.Background(), []string{"routes"}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Name    Verb  Path         Handler",
		"posts   GET   /posts       gails.postsCtrl.Index",
		"post    GET   /posts/{id}  gails.postsCtrl.Show",
		"health  GET   /up          gails.App.Health",
	}
	if got := strings.TrimSpace(out.String()); got != strings.Join(want, "\n") {
		t.Fatalf("routes output:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}

	out.Reset()
	if err := app.RunArgs(context.Background(), []string{"routes", "-json", "-grep", "posts/"}); err != nil {
		t.Fatal(err)
	}
	var rows []RouteInfo
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Name != "post" {
		t.Fatalf("json output %s: %v", out.String(), err)
	}

	out.Reset()
	_ = app.RunArgs(context.Background(), []string{"help"})
	if !strings.Contains(out.String(), "routes") {
		t.Fatalf("help output: %s", out.String())
	}
}

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		"/": "/", "": "/", "/a//b": "/a/b", "/a/./b": "/a/b", "/a/../b": "/b",
		"/../a": "/a", "/a/": "/a/", "/a/b/..": "/a/", "/.well-known/x": "/.well-known/x",
	} {
		if got := cleanPath(in); got != want {
			t.Errorf("cleanPath(%q) = %q, want %q", in, got, want)
		}
	}
}
