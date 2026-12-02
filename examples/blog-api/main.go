// Command blog-api is the Phase 2 reference application: a JSON API over
// PostgreSQL with users, posts, comments and tags.
//
//	go run ./examples/blog-api db:create
//	go run ./examples/blog-api db:migrate
//	go run ./examples/blog-api db:seed
//	go run ./examples/blog-api              # serve on :3000
package main

import (
	"log"

	"github.com/gails/gails"
	gailsconfig "github.com/gails/gails/config"
	"github.com/gails/gails/migrate"
	"github.com/gails/gails/orm"

	"github.com/gails/gails/examples/blog-api/app/controllers"
	"github.com/gails/gails/examples/blog-api/app/models"
	"github.com/gails/gails/examples/blog-api/config"
	"github.com/gails/gails/examples/blog-api/db/migrations"
	"github.com/gails/gails/examples/blog-api/db/seeds"
)

func main() {
	cfg, err := gailsconfig.Load(config.Environments)
	if err != nil {
		log.Fatal(err)
	}
	if err := orm.Register(models.All...); err != nil {
		log.Fatal(err)
	}
	db, err := orm.Open(cfg.Database)
	if err != nil {
		log.Fatal(err)
	}
	app := build(cfg, db)
	app.Hook(gails.Hook{Name: "database", OnStart: db.Ping, OnStop: db.Shutdown})
	app.AddCommands(migrate.Commands(migrate.Setup{
		Config:     cfg,
		DB:         db,
		Migrations: migrations.All,
		Models:     models.All,
		Seed:       seeds.Run,
	})...)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// build wires the application; tests call it with a per-test transaction.
func build(cfg gailsconfig.Config, db *orm.DB, opts ...gails.Option) *gails.App {
	app := gails.NewAPI(cfg, opts...)
	config.Routes(app, controllers.New(db))
	return app
}
