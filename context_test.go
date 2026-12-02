package gails_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gails/gails"
	"github.com/gails/gails/config"
	"github.com/gails/gails/gailstest"
)

type createPost struct {
	Title string   `json:"title" form:"title" validate:"required,min=3"`
	Views int      `json:"views" form:"views" validate:"min=0"`
	Tags  []string `json:"tags" form:"tag"`
	Draft *bool    `json:"draft" form:"draft"`
}

func bindApp() *gails.App {
	app := newApp()
	app.Post("/posts", func(c *gails.Context) error {
		in, err := gails.Bind[createPost](c)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, in)
	})
	app.Get("/search", func(c *gails.Context) error {
		type q struct {
			Term  string        `query:"q" validate:"required"`
			Limit int           `query:"limit" validate:"omitempty,max=50"`
			Since time.Time     `query:"since"`
			Wait  time.Duration `query:"wait"`
			IDs   []int64       `query:"id"`
		}
		in, err := gails.BindQuery[q](c)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, gails.Data{"q": in.Term, "limit": in.Limit, "ids": in.IDs, "year": in.Since.Year(), "wait": in.Wait.String()})
	})
	return app
}

func TestBindJSON(t *testing.T) {
	ta := gailstest.New(t, bindApp())
	ta.Post("/posts", gailstest.JSON{"title": "Hello", "views": 3, "tags": []string{"go"}, "unknown": true}).
		AssertStatus(http.StatusCreated).
		AssertJSON(gailstest.JSON{"title": "Hello", "views": 3, "tags": []string{"go"}, "draft": nil})

	ta.Post("/posts", gailstest.JSON{"title": "Hi"}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "title").
		AssertJSONPath("errors.0.code", "min")

	ta.Post("/posts", gailstest.JSON{"title": "Hello", "views": "many"}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "views").
		AssertJSONPath("errors.0.code", "type")

	ta.Post("/posts", `{"title": "Hello"`, gailstest.Header("Content-Type", "application/json")).
		AssertStatus(http.StatusBadRequest)
	ta.Post("/posts", `{"title":"Hello"} {"x":1}`, gailstest.Header("Content-Type", "application/json")).
		AssertStatus(http.StatusBadRequest).AssertBodyContains("unexpected data")
	ta.Post("/posts", ``, gailstest.Header("Content-Type", "application/json")).
		AssertStatus(http.StatusBadRequest).AssertBodyContains("empty")
	ta.Post("/posts", nil).AssertStatus(http.StatusBadRequest)
	ta.Post("/posts", `<post/>`, gailstest.Header("Content-Type", "application/xml")).
		AssertStatus(http.StatusUnsupportedMediaType)
	ta.Post("/posts", `[1]`, gailstest.Header("Content-Type", "application/json")).
		AssertStatus(http.StatusBadRequest)
}

func TestBindForm(t *testing.T) {
	ta := gailstest.New(t, bindApp())
	ta.Post("/posts", gailstest.Form{"title": {"Hello"}, "views": {"2"}, "tag": {"a", "b"}, "draft": {"on"}}).
		AssertStatus(http.StatusCreated).
		AssertJSON(gailstest.JSON{"title": "Hello", "views": 2, "tags": []string{"a", "b"}, "draft": true})
	ta.Post("/posts", gailstest.Form{"title": {"Hello"}, "views": {"x"}}).
		AssertStatus(http.StatusUnprocessableEntity).AssertJSONPath("errors.0.field", "views")
}

func TestBindQuery(t *testing.T) {
	ta := gailstest.New(t, bindApp())
	ta.Get("/search?q=go&limit=10&id=1&id=2&since=2026-01-02T00:00:00Z&wait=1m").
		AssertStatus(http.StatusOK).
		AssertJSON(gailstest.JSON{"q": "go", "limit": 10, "ids": []int{1, 2}, "year": 2026, "wait": "1m0s"})
	ta.Get("/search?limit=10").AssertStatus(http.StatusUnprocessableEntity).AssertJSONPath("errors.0.field", "q")
	ta.Get("/search?q=go&limit=99").AssertStatus(http.StatusUnprocessableEntity)
	ta.Get("/search?q=go&id=x").AssertStatus(http.StatusUnprocessableEntity)
	ta.Get("/search?q=go&since=yesterday").AssertStatus(http.StatusUnprocessableEntity)
}

func TestBodyLimitApplies(t *testing.T) {
	cfg := config.Default(config.Test)
	cfg.Server.MaxBodyBytes = 16
	app := gails.NewAPI(cfg, gails.WithLogger(discardLogger()))
	app.Post("/posts", func(c *gails.Context) error {
		_, err := gails.Bind[createPost](c)
		return err
	})
	gailstest.New(t, app).Post("/posts", gailstest.JSON{"title": strings.Repeat("x", 100)}).
		AssertStatus(http.StatusRequestEntityTooLarge)
}

func TestResponses(t *testing.T) {
	app := newApp()
	app.Get("/posts/{id}", func(c *gails.Context) error {
		id, err := c.ParamInt("id")
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, gails.Data{"id": id})
	}).Name("post")
	app.Get("/text", func(c *gails.Context) error { return c.Text(200, "hi") })
	app.Get("/to-post", func(c *gails.Context) error { return c.RedirectTo(http.StatusSeeOther, "post", 5) })
	app.Get("/redirect", func(c *gails.Context) error { return c.Redirect(http.StatusFound, c.Query("to")) })
	app.Get("/bad-json", func(c *gails.Context) error { return c.JSON(200, gails.Data{"ch": make(chan int)}) })
	app.Get("/download", func(c *gails.Context) error {
		return c.Attachment(`report "q1".csv`, time.Time{}, strings.NewReader("a,b\n"))
	})
	app.Get("/cookie", func(c *gails.Context) error {
		c.SetCookie(&http.Cookie{Name: "theme", Value: "dark"})
		return c.NoContent(204)
	})
	app.Get("/ctx", func(c *gails.Context) error {
		var ctx context.Context = c // *Context is a context.Context
		if ctx.Err() != nil || c.RequestID() == "" {
			return errors.New("bad context")
		}
		return c.NoContent(204)
	})
	ta := gailstest.New(t, app)

	ta.Get("/posts/12").AssertStatus(200).AssertJSONPath("id", 12).AssertHeader("Content-Type", "application/json; charset=utf-8")
	ta.Get("/posts/abc").AssertStatus(http.StatusNotFound)
	ta.Get("/text").AssertStatus(200).AssertHeader("Content-Type", "text/plain; charset=utf-8")
	ta.Get("/to-post").AssertStatus(http.StatusSeeOther).AssertHeader("Location", "/posts/5")
	ta.Get("/redirect?to=" + url.QueryEscape("/posts/1")).AssertStatus(http.StatusFound)
	for _, evil := range []string{"https://evil.example", "//evil.example", `/\evil.example`, "javascript:alert(1)"} {
		ta.Get("/redirect?to=" + url.QueryEscape(evil)).AssertStatus(http.StatusInternalServerError)
	}
	ta.Get("/bad-json").AssertStatus(http.StatusInternalServerError).AssertHeader("Content-Type", "application/problem+json")
	ta.Get("/download").AssertStatus(200).AssertHeader("Content-Disposition", `attachment; filename="report \"q1\".csv"`)
	res := ta.Get("/cookie").AssertStatus(204)
	if len(res.Cookies) != 1 || res.Cookies[0].Path != "/" || res.Cookies[0].SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie defaults not applied: %+v", res.Cookies)
	}
	ta.Get("/ctx").AssertStatus(204)
}

func TestPaginationAndSorting(t *testing.T) {
	app := newApp()
	app.Get("/items", func(c *gails.Context) error {
		page, err := gails.PageFrom(c, 10)
		if err != nil {
			return err
		}
		sort, err := gails.SortFrom(c, "name", "created_at")
		if err != nil {
			return err
		}
		items := []string{"a", "b"}
		return c.JSON(200, gails.Data{"page": gails.Paginate(items, page, 95), "offset": page.Offset(), "sort": sort})
	})
	ta := gailstest.New(t, app)
	ta.Get("/items?page=3&per_page=20&sort=-created_at,name").AssertStatus(200).
		AssertJSONPath("page.meta", gailstest.JSON{"page": 3, "per_page": 20, "total": 95, "total_pages": 5}).
		AssertJSONPath("offset", 40).
		AssertJSONPath("sort", []gailstest.JSON{{"Field": "created_at", "Desc": true}, {"Field": "name", "Desc": false}})
	ta.Get("/items?per_page=1000").AssertJSONPath("page.meta.per_page", gails.MaxPerPage)
	ta.Get("/items?page=0").AssertStatus(http.StatusUnprocessableEntity)
	ta.Get("/items?sort=password").AssertStatus(http.StatusBadRequest).AssertJSONPath("allowed_sort_fields", []string{"name", "created_at"})
}
