package gails_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gails/gails"
	"github.com/gails/gails/gailstest"
)

type full struct{}

func (full) Index(c *gails.Context) error   { return c.Text(200, "index") }
func (full) New(c *gails.Context) error     { return c.Text(200, "new") }
func (full) Create(c *gails.Context) error  { return c.Text(201, "create") }
func (full) Show(c *gails.Context) error    { return c.Text(200, "show "+c.Param("id")) }
func (full) Edit(c *gails.Context) error    { return c.Text(200, "edit "+c.Param("id")) }
func (full) Update(c *gails.Context) error  { return c.Text(200, "update "+c.Param("id")) }
func (full) Destroy(c *gails.Context) error { return c.NoContent(204) }

type comments struct{}

func (comments) Index(c *gails.Context) error { return c.Text(200, "comments of "+c.Param("post_id")) }
func (comments) Show(c *gails.Context) error {
	return c.Text(200, "comment "+c.Param("id")+" of "+c.Param("post_id"))
}

type createOnly struct{}

func (createOnly) Create(c *gails.Context) error { return c.Text(201, "created") }

type nothing struct{}

func routeTable(app *gails.App) string {
	var b strings.Builder
	for _, r := range app.Routes() {
		b.WriteString(strings.TrimSpace(r.Method+" "+r.Pattern+" "+r.Name) + "\n")
	}
	return b.String()
}

func TestResources(t *testing.T) {
	app := newApp()
	app.Resources("posts", full{}).Nested(func(r *gails.Router) {
		r.Resources("comments", comments{})
	})
	want := `GET /posts posts
POST /posts
GET /posts/new new_post
GET /posts/{id} post
PATCH /posts/{id}
PUT /posts/{id}
DELETE /posts/{id}
GET /posts/{id}/edit edit_post
GET /posts/{post_id}/comments post_comments
GET /posts/{post_id}/comments/{id} post_comment
`
	if got := routeTable(app); got != want {
		t.Fatalf("routes:\n%s\nwant:\n%s", got, want)
	}

	ta := gailstest.New(t, app)
	ta.Get("/posts/new").AssertStatus(200).AssertBodyContains("new")
	ta.Get("/posts/5").AssertBodyContains("show 5")
	ta.Put("/posts/5", nil).AssertBodyContains("update 5")
	ta.Patch("/posts/5", nil).AssertBodyContains("update 5")
	ta.Delete("/posts/5").AssertStatus(204)
	ta.Get("/posts/5/edit").AssertBodyContains("edit 5")
	ta.Get("/posts/5/comments/9").AssertBodyContains("comment 9 of 5")

	urls := []struct {
		name string
		args []any
		want string
	}{
		{"posts", nil, "/posts"},
		{"new_post", nil, "/posts/new"},
		{"edit_post", []any{3}, "/posts/3/edit"},
		{"post_comment", []any{3, 4}, "/posts/3/comments/4"},
	}
	for _, u := range urls {
		if got, err := app.URL(u.name, u.args...); err != nil || got != u.want {
			t.Errorf("URL(%s) = %q, %v; want %q", u.name, got, err, u.want)
		}
	}
}

func TestResourceOptions(t *testing.T) {
	app := newApp()
	app.Namespace("admin", func(r *gails.Router) {
		r.Resources("users", full{}, gails.Only("index", "show"))
	})
	app.Resources("tags", full{}, gails.Except("new", "edit", "update", "destroy"))
	app.Resources("signups", createOnly{})
	app.Resources("news", full{}, gails.Only("index"))
	want := `GET /admin/users admin_users
GET /admin/users/{id} admin_user
GET /tags tags
POST /tags
GET /tags/{id} tag
POST /signups signups
GET /news news_index
`
	if got := routeTable(app); got != want {
		t.Fatalf("routes:\n%s\nwant:\n%s", got, want)
	}
	mustPanic(t, "has no Index method", func() { newApp().Resources("signups", createOnly{}, gails.Only("index")) })
	mustPanic(t, "implements none", func() { newApp().Resources("things", nothing{}) })
	mustPanic(t, "unknown action", func() { gails.Only("list") })
	mustPanic(t, "snake_case", func() { newApp().Resources("Posts", full{}) })
}

func TestSingularResourceAndMembers(t *testing.T) {
	app := newApp()
	app.Resource("profile", full{})
	app.Resources("posts", full{}, gails.Only("show")).
		Member(func(r *gails.Router) { r.Post("/publish", echo("id")).Name("publish_post") }).
		Collection(func(r *gails.Router) { r.Get("/drafts", echo()).Name("drafts") })
	want := `GET /profile profile
POST /profile
GET /profile/new new_profile
PATCH /profile
PUT /profile
DELETE /profile
GET /profile/edit edit_profile
GET /posts/{id} post
POST /posts/{id}/publish publish_post
GET /posts/drafts drafts
`
	if got := routeTable(app); got != want {
		t.Fatalf("routes:\n%s\nwant:\n%s", got, want)
	}
	gailstest.New(t, app).Post("/posts/8/publish", nil).AssertStatus(http.StatusOK).AssertJSONPath("id", "8")
}

func TestResourceMiddleware(t *testing.T) {
	deny := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}
	app := newApp()
	app.Resources("secrets", full{}, gails.Only("index"), gails.With(deny))
	gailstest.New(t, app).Get("/secrets").AssertStatus(http.StatusForbidden)
}
