// Command todo-api is the Phase 1 reference application: a JSON API built
// with Gails' API profile.
//
//	go run ./examples/todo-api            # serve on :3000
//	go run ./examples/todo-api routes     # list routes
package main

import (
	"log"

	"github.com/gails/gails"
	gailsconfig "github.com/gails/gails/config"

	"github.com/gails/gails/examples/todo-api/app/controllers"
	"github.com/gails/gails/examples/todo-api/app/models"
	"github.com/gails/gails/examples/todo-api/config"
)

func main() {
	cfg, err := gailsconfig.Load(config.Environments)
	if err != nil {
		log.Fatal(err)
	}
	if err := build(cfg).Run(); err != nil {
		log.Fatal(err)
	}
}

// build wires the application; tests call it with test configuration.
func build(cfg gailsconfig.Config, opts ...gails.Option) *gails.App {
	app := gails.NewAPI(cfg, opts...)
	config.Routes(app, controllers.New(models.NewStore()))
	return app
}
