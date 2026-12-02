package main

import (
	"log/slog"
	"net/http"
	"testing"

	"github.com/gails/gails"
	gailsconfig "github.com/gails/gails/config"
	"github.com/gails/gails/gailstest"

	"github.com/gails/gails/examples/todo-api/config"
)

func testApp(t *testing.T) *gailstest.App {
	cfg, err := gailsconfig.LoadFrom(gailsconfig.Test, config.Environments, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return gailstest.New(t, build(cfg, gails.WithLogger(slog.New(slog.DiscardHandler))))
}

func TestTodoLifecycle(t *testing.T) {
	app := testApp(t)

	res := app.Post("/api/v1/todos", gailstest.JSON{"title": "Write ADRs"}).
		AssertStatus(http.StatusCreated).
		AssertHeader("Location", "/api/v1/todos/1").
		AssertJSONPath("title", "Write ADRs").
		AssertJSONPath("done", false)
	var created struct{ ID int64 }
	res.DecodeJSON(&created)

	app.Get("/api/v1/todos/1").AssertStatus(http.StatusOK).AssertJSONPath("id", created.ID)
	app.Patch("/api/v1/todos/1", gailstest.JSON{"done": true}).AssertStatus(http.StatusOK).
		AssertJSONPath("done", true).AssertJSONPath("title", "Write ADRs")
	app.Delete("/api/v1/todos/1").AssertStatus(http.StatusNoContent)
	app.Get("/api/v1/todos/1").AssertStatus(http.StatusNotFound).AssertJSONPath("detail", "todo not found")
}

func TestTodoValidation(t *testing.T) {
	app := testApp(t)
	app.Post("/api/v1/todos", gailstest.JSON{}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "title").
		AssertJSONPath("errors.0.code", "required")
	app.Post("/api/v1/todos", gailstest.JSON{"title": "x"})
	app.Patch("/api/v1/todos/1", gailstest.JSON{"title": ""}).
		AssertStatus(http.StatusUnprocessableEntity).AssertJSONPath("errors.0.code", "min")
	app.Get("/api/v1/todos/abc").AssertStatus(http.StatusNotFound)
}

func TestTodoIndexPaginationFilterSort(t *testing.T) {
	app := testApp(t)
	for _, title := range []string{"c", "a", "b"} {
		app.Post("/api/v1/todos", gailstest.JSON{"title": title}).AssertStatus(http.StatusCreated)
	}
	app.Patch("/api/v1/todos/2", gailstest.JSON{"done": true})

	app.Get("/api/v1/todos?sort=title&per_page=2").AssertStatus(http.StatusOK).
		AssertJSONPath("data.0.title", "a").
		AssertJSONPath("data.1.title", "b").
		AssertJSONPath("meta", gailstest.JSON{"page": 1, "per_page": 2, "total": 3, "total_pages": 2})
	app.Get("/api/v1/todos?sort=title&per_page=2&page=2").AssertJSONPath("data.0.title", "c")
	app.Get("/api/v1/todos?done=false&sort=-id").
		AssertJSONPath("meta.total", 2).AssertJSONPath("data.0.id", 3)
	app.Get("/api/v1/todos?sort=secret").AssertStatus(http.StatusBadRequest)
	app.Get("/api/v1/todos?done=maybe").AssertStatus(http.StatusUnprocessableEntity)
}

func TestHealthAndHeaders(t *testing.T) {
	app := testApp(t)
	res := app.Get("/up").AssertStatus(http.StatusOK).AssertJSONPath("status", "ok")
	for _, h := range []string{"X-Request-Id", "Content-Security-Policy", "X-Content-Type-Options"} {
		if res.Header.Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	app.Get("/api/v1/todos").AssertHeader("RateLimit-Limit", "300")
}
