package config

import (
	"time"

	"github.com/gails/gails"
	"github.com/gails/gails/examples/todo-api/app/controllers"
	"github.com/gails/gails/middleware"
)

// Routes draws the application's routes.
func Routes(app *gails.App, c *controllers.Set) {
	app.Get("/up", app.Health).Name("health")

	app.Namespace("api/v1", func(api *gails.Router) {
		api.Use(middleware.RateLimit(middleware.RateLimitConfig{Requests: 300, Per: time.Minute}))
		api.Resources("todos", c.Todos)
	})
}
