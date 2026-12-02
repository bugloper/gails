// Package config holds the application's configuration and routes.
package config

import (
	"time"

	gailsconfig "github.com/gails/gails/config"
)

// Environments adjusts the framework defaults per environment. Environment
// variables (PORT, HOST, GAILS_LOG_LEVEL, ...) override these.
var Environments = gailsconfig.Environments{
	gailsconfig.Development: func(c *gailsconfig.Config) { c.AppName = "todo-api" },
	gailsconfig.Test:        func(c *gailsconfig.Config) { c.AppName = "todo-api" },
	gailsconfig.Production: func(c *gailsconfig.Config) {
		c.AppName = "todo-api"
		c.Server.ShutdownTimeout = 20 * time.Second
	},
}
