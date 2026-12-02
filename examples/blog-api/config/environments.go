// Package config holds the application's configuration and routes.
package config

import (
	"time"

	gailsconfig "github.com/gails/gails/config"
)

// Environments adjusts the framework defaults per environment. Environment
// variables (DATABASE_URL, PORT, GAILS_LOG_LEVEL, ...) override these.
var Environments = gailsconfig.Environments{
	gailsconfig.Development: func(c *gailsconfig.Config) {
		c.AppName = "blog-api"
		c.Database.URL = "postgres:///blog_api_development"
	},
	gailsconfig.Test: func(c *gailsconfig.Config) {
		c.AppName = "blog-api"
		c.Database.URL = "postgres:///blog_api_test"
	},
	gailsconfig.Production: func(c *gailsconfig.Config) {
		c.AppName = "blog-api"
		c.Server.ShutdownTimeout = 20 * time.Second
	},
}
