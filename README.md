# Gails

A Rails-inspired full-stack web framework for Go. It aims for Rails' conventions and developer experience while keeping Go's type safety, performance, and single-binary deployment.

> **Status: Phase 1 of 6.** The HTTP foundation and API-only mode work. The ORM, migrations, CLI generators, and full-stack rendering aren't built yet. See [the roadmap](docs/roadmap.md). The API is unstable until v1.

```go
func main() {
	cfg, err := config.Load(appconfig.Environments) // GAILS_ENV, .env in dev, env vars
	if err != nil {
		log.Fatal(err)
	}
	app := gails.NewAPI(cfg)
	app.Get("/up", app.Health)
	app.Namespace("api/v1", func(api *gails.Router) {
		api.Resources("todos", controllers.Todos{Store: store}) // Index/Show/Create/Update/Destroy
	})
	if err := app.Run(); err != nil { // "server" (default), "routes", custom commands
		log.Fatal(err)
	}
}
```

## What works today

- **Routing**:
  - Zero-allocation trie router with static, `{param}`, constrained (`{id:int}`, `{id:uuid}`, `{v:regexp}`) and catch-all (`{path...}`) segments.
  - 405 responses with an `Allow` header, automatic HEAD and OPTIONS, and path-cleaning redirects.
  - Named routes with reverse URLs, groups, namespaces (API versioning), Rails-style `Resources`/`Resource` with nesting, and member and collection routes.
- **Controllers**: plain structs with injected dependencies. RESTful actions are detected through interfaces (`gails.Indexer`, `gails.Shower`, ...).
- **Context**:
  - Implements `context.Context`.
  - Typed `Bind[T]` / `BindQuery[T]` for JSON, forms and query strings, with validation.
  - JSON, text, HTML, file and attachment responses.
  - Redirects that guard against open redirects, plus secure cookie defaults.
- **Errors**: everything renders as RFC 9457 problem+json. Internal details are hidden in production. Full-stack apps get HTML error pages for browsers.
- **Validation**: `validate` tags with nested structs and slices, `eqfield`/`required_if` rules, custom rules, and a `Validate(ctx)` hook for cross-field logic.
- **Middleware**: standard `func(http.Handler) http.Handler`. The built-ins are RequestID, Logger (slog), Recover, CORS, Timeout, BodyLimit, SecureHeaders, Compress, RateLimit, RealIP and IPFilter.
- **Lifecycle**: start/stop hooks with rollback, graceful shutdown that drains in-flight requests, and a `/up` health endpoint that reports draining.
- **Profiles**: `NewAPI` and `New` share everything. `New` adds CSRF protection (`http.CrossOriginProtection`), browser security headers, and HTML errors.
- **Testing**: `gailstest` drives the app in-process with chainable assertions.

Core has no third-party dependencies.

## Try it

```sh
go run ./examples/todo-api            # http://127.0.0.1:3000/api/v1/todos
go run ./examples/todo-api routes
scripts/check.sh                      # gofmt, vet, staticcheck, race tests, depcheck, govulncheck
```

## Documentation

- [Architecture](docs/architecture.md)
- [ORM design](docs/orm.md)
- [CLI](docs/cli.md)
- [Roadmap](docs/roadmap.md)
- [ADRs](docs/adr/README.md)
- [Benchmarks](bench/results/)
