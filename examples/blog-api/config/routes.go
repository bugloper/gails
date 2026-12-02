package config

import (
	"github.com/gails/gails"
	"github.com/gails/gails/examples/blog-api/app/controllers"
)

// Routes draws the application's routes.
func Routes(app *gails.App, c *controllers.Set) {
	app.Get("/up", app.Health).Name("health")

	app.Namespace("api/v1", func(api *gails.Router) {
		api.Resources("users", c.Users)
		api.Resources("posts", c.Posts).Nested(func(r *gails.Router) {
			r.Resources("comments", c.Comments)
		})
		api.Resources("tags", c.Tags)
	})
}
