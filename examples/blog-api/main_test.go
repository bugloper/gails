package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"testing"

	"github.com/gails/gails"
	gailsconfig "github.com/gails/gails/config"
	"github.com/gails/gails/gailstest"
	"github.com/gails/gails/migrate"
	"github.com/gails/gails/orm"

	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/examples/blog-api/config"
	"github.com/gails/gails/examples/blog-api/db/migrations"
	"github.com/gails/gails/examples/blog-api/db/seeds"
)

var (
	testCfg gailsconfig.Config
	testDB  *orm.DB
)

// TestMain builds a fresh database (<GAILS_TEST_DATABASE_URL>_blog) with
// the app's own db:* commands. Each test then runs in a transaction that is
// rolled back.
func TestMain(m *testing.M) {
	base := os.Getenv("GAILS_TEST_DATABASE_URL")
	if base == "" {
		fmt.Println("blog-api: skipping; set GAILS_TEST_DATABASE_URL (e.g. postgres:///gails_test)")
		os.Exit(m.Run())
	}
	u, err := url.Parse(base)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	u.Path += "_blog"
	cfg, err := gailsconfig.LoadFrom(gailsconfig.Test, config.Environments, func(k string) (string, bool) {
		if k == "DATABASE_URL" {
			return u.String(), true
		}
		return "", false
	})
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	db, err := orm.Open(cfg.Database)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	cmds := map[string]gails.Command{}
	for _, c := range migrate.Commands(migrate.Setup{Config: cfg, DB: db, Migrations: migrations.All, Models: models.All}) {
		cmds[c.Name] = c
	}
	for _, name := range []string{"db:drop", "db:create", "db:migrate", "db:check"} {
		if err := cmds[name].Run(context.Background(), nil); err != nil {
			fmt.Println(name+":", err)
			os.Exit(1)
		}
	}
	testCfg, testDB = cfg, db
	code := m.Run()
	_ = cmds["db:drop"].Run(context.Background(), nil)
	os.Exit(code)
}

func setup(t *testing.T) (*gailstest.App, *orm.DB) {
	t.Helper()
	if testDB == nil {
		t.Skip("GAILS_TEST_DATABASE_URL not set")
	}
	tx := gailstest.DB(t, testDB)
	return gailstest.New(t, build(testCfg, tx, gails.WithLogger(slog.New(slog.DiscardHandler)))), tx
}

func createUser(t *testing.T, app *gailstest.App, name string) int64 {
	t.Helper()
	var u struct{ ID int64 }
	app.Post("/api/v1/users", gailstest.JSON{"name": name, "email": name + "@Example.com"}).
		AssertStatus(http.StatusCreated).
		AssertJSONPath("email", name+"@example.com").
		DecodeJSON(&u)
	return u.ID
}

func TestUsers(t *testing.T) {
	app, _ := setup(t)
	id := createUser(t, app, "ada")
	createUser(t, app, "bob")

	app.Get(fmt.Sprintf("/api/v1/users/%d", id)).AssertStatus(http.StatusOK).AssertJSONPath("name", "ada")
	app.Get("/api/v1/users?sort=-name&per_page=1").AssertStatus(http.StatusOK).
		AssertJSONPath("data.0.name", "bob").
		AssertJSONPath("meta.total", 2).
		AssertJSONPath("meta.total_pages", 2)
	app.Get("/api/v1/users?sort=password").AssertStatus(http.StatusBadRequest)

	app.Post("/api/v1/users", gailstest.JSON{"name": "ada2", "email": "ADA@example.com"}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "email").
		AssertJSONPath("errors.0.code", "taken")
	app.Post("/api/v1/users", gailstest.JSON{"email": "not-an-email"}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "name")

	app.Patch(fmt.Sprintf("/api/v1/users/%d", id), gailstest.JSON{"name": "Ada L."}).
		AssertStatus(http.StatusOK).AssertJSONPath("name", "Ada L.").AssertJSONPath("email", "ada@example.com")
	app.Delete(fmt.Sprintf("/api/v1/users/%d", id)).AssertStatus(http.StatusNoContent)
	app.Get(fmt.Sprintf("/api/v1/users/%d", id)).AssertStatus(http.StatusNotFound)
	app.Get("/api/v1/users/nope").AssertStatus(http.StatusNotFound)
}

func TestPostsLifecycle(t *testing.T) {
	app, _ := setup(t)
	ada := createUser(t, app, "ada")
	bob := createUser(t, app, "bob")

	var post struct{ ID int64 }
	app.Post("/api/v1/posts", gailstest.JSON{"user_id": ada, "title": "Hello Gails", "body": "First!", "tags": []string{"Go", "go ", "web"}}).
		AssertStatus(http.StatusCreated).
		AssertJSONPath("tags.0.name", "go").
		AssertJSONPath("tags.1.name", "web").
		AssertJSONPath("published_at", nil).
		DecodeJSON(&post)
	path := fmt.Sprintf("/api/v1/posts/%d", post.ID)

	app.Post("/api/v1/posts", gailstest.JSON{"user_id": 999999, "title": "orphan"}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "user_id").
		AssertJSONPath("errors.0.code", "invalid_reference")
	app.Post("/api/v1/posts", gailstest.JSON{"user_id": ada}).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertJSONPath("errors.0.field", "title")

	app.Patch(path, gailstest.JSON{"published": true, "tags": []string{"sql"}}).
		AssertStatus(http.StatusOK).
		AssertJSONPath("title", "Hello Gails").
		AssertJSONPath("tags.0.name", "sql")
	res := app.Get(path).AssertStatus(http.StatusOK)
	var shown models.Post
	res.DecodeJSON(&shown)
	if shown.PublishedAt == nil || shown.User == nil || shown.User.Name != "ada" || len(shown.Tags) != 1 {
		t.Fatalf("show: %+v", shown)
	}

	comments := path + "/comments"
	app.Post(comments, gailstest.JSON{"author_id": bob, "body": "Nice"}).AssertStatus(http.StatusCreated)
	app.Post(comments, gailstest.JSON{"author_id": bob}).AssertStatus(http.StatusUnprocessableEntity)
	app.Get(comments).AssertStatus(http.StatusOK).
		AssertJSONPath("data.0.body", "Nice").
		AssertJSONPath("data.0.author.name", "bob")
	app.Get(path).AssertJSONPath("comments.0.author.name", "bob")

	app.Get("/api/v1/tags").AssertStatus(http.StatusOK).
		AssertJSONPath("data.0.name", "go").AssertJSONPath("data.0.posts_count", 0).
		AssertJSONPath("data.1.name", "sql").AssertJSONPath("data.1.posts_count", 1)

	app.Delete(path).AssertStatus(http.StatusNoContent)
	app.Get(path).AssertStatus(http.StatusNotFound)
	app.Get(comments).AssertStatus(http.StatusNotFound)
	app.Get("/api/v1/tags").AssertJSONPath("data.1.posts_count", 0)
}

func TestPostFilters(t *testing.T) {
	app, db := setup(t)
	if err := seeds.Run(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	var ada models.User
	ada, err := orm.Query[models.User](db).FindBy(context.Background(), models.UserCols.Email.Eq("ada@example.com"))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		query string
		total int
		first string
	}{
		{"", 3, ""},
		{"?published=true&sort=title", 2, "Just a hobby"},
		{"?published=false", 1, "Draft: Bernoulli numbers"},
		{"?tag=MATH&sort=-title", 2, "Notes on the analytical engine"},
		{fmt.Sprintf("?user_id=%d&sort=title", ada.ID), 2, "Draft: Bernoulli numbers"},
		{"?q=HOBBY", 1, "Just a hobby"},
		{"?q=100%25", 0, ""},
		{"?sort=title&per_page=1&page=2", 3, "Just a hobby"},
	}
	for _, c := range cases {
		res := app.Get("/api/v1/posts"+c.query).AssertStatus(http.StatusOK).AssertJSONPath("meta.total", c.total)
		if c.first != "" {
			res.AssertJSONPath("data.0.title", c.first)
		}
	}
	app.Get("/api/v1/posts?per_page=1").AssertJSONPath("data.0.user.name", "Linus")
	app.Get("/api/v1/posts?page=0").AssertStatus(http.StatusUnprocessableEntity)
	app.Get("/api/v1/posts?user_id=abc").AssertStatus(http.StatusUnprocessableEntity)
}
