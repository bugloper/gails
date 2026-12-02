# Gails — Architecture

Status: **Draft, needs review before Phase 1 starts**
Working name: **Gails** (from the repo directory). The CLI binary is `gails`, and the root package is `gails`.
Module path placeholder: `github.com/gails/gails`. See [Open questions](#11-open-questions).
Minimum Go version: **1.25**, because we depend on `net/http.CrossOriginProtection` and range-over-func iterators. We develop on 1.26.

Companion documents:

- [ORM design](orm.md)
- [CLI specification](cli.md)
- [Implementation roadmap](roadmap.md)
- [Architectural decision records](adr/README.md)

---

## 1. What we take from Rails, and what we don't

Rails gets its productivity from four things: **conventions**, which remove decisions; **generators**, which remove typing; **one coherent stack**, which removes integration work; and **runtime dynamism**, which removes declarations. Go lets us keep the first three. We have to replace the fourth with code generation and generics, which also gives us the compile-time checks Rails can't offer.

| Rails concept | Verdict | Gails design |
|---|---|---|
| Directory conventions (`app/models`, `config/routes.rb`, `db/migrate`) | **Adopt** | Same layout. Go packages map to directories. |
| `rails new` / `rails generate` | **Adopt** | `gails new` / `gails generate`. The output is plain, idiomatic Go that you own. |
| RESTful `resources` routing, nested resources, named routes, `*_path` helpers | **Adopt** | `r.Resources("users", UsersController{})`. Action discovery uses interface assertions, not reflection. Route names give reverse URLs. |
| Middleware stack (Rack) | **Adopt, but use Go's standard shape** | Middleware is plain `func(http.Handler) http.Handler`. See ADR-0002. |
| ActiveRecord dynamic finders, `method_missing`, attribute magic | **Redesign** | Generic `orm.Query[T]`, plus generated typed column descriptors. See [orm.md](orm.md). |
| ActiveRecord callbacks and validations | **Redesign** | Optional interfaces on the model (`BeforeCreate(ctx) error`, `Validate(ctx) error`) and `validate` tags. No class-level macros. |
| Lazy association loading (`user.posts` hits the DB) | **Drop** | Go can't intercept field access. Associations load explicitly (`Preload`, `orm.Load`). That's a feature, because N+1 queries become visible. |
| Autoloading / Zeitwerk / class discovery | **Redesign** | Code generation writes explicit registry files (ADR-0011). No `init()` self-registration into globals. |
| `ApplicationController` inheritance, `before_action` | **Redesign** | Controllers are plain structs with injected dependencies. Filters become group or route middleware. Embedding isn't needed. |
| Concerns / mixins | **Redesign** | Struct embedding and small helper functions. |
| `Rails.application.config` and global singletons (`Rails.logger`, `Rails.cache`) | **Drop** | One typed `config.Config` value passed explicitly. Logger, DB, and cache are fields on the app and on controllers. There's no global mutable state. |
| Active Job | **Adopt API, redesign mechanics** | Typed job structs with `Perform(ctx) error`. The generated registry maps a kind name to a type. Postgres is the first backend. |
| Action View (ERB, layouts, partials, helpers) | **Adopt with `html/template`** | Layouts, partials, and helpers come from `FuncMap`. Templates are embedded with `embed.FS` for single-binary deploys. |
| Asset pipeline (Sprockets) | **Drop.** Adopt **Propshaft + importmap** (Rails 8 style) | Fingerprint and serve static files with no JS bundler. Bun or esbuild stay optional for the app. |
| `rails console` (IRB) | **Redesign (scoped down)** | Go has no practical REPL. We ship `gails runner <file.go>` and `gails dbconsole`. See risk R5. |
| Encrypted credentials (`credentials.yml.enc`) | **Adopt later** | Phase 5: AES-GCM credential files keyed by `GAILS_MASTER_KEY`. Phase 1 uses env vars. |
| `config/environments/*.rb` | **Adopt** | `config/environments/{development,test,production}.go` are typed functions that adjust `config.Config`. |
| Rails API mode (`--api`) | **Adopt** | `gails.NewAPI()` is the same `App` with a different initialization profile (ADR-0006). |
| Strong parameters | **Redesign** | Typed request structs. Decoding into a struct *is* the permit list. |

---

## 2. Evaluation of the existing Go ecosystem

### Full frameworks

| Project | What it got right | Why it isn't our answer / what we learn |
|---|---|---|
| **Buffalo** | Was the closest to "Rails in Go": generators, Pop ORM, Plush templates, asset pipeline | No longer actively maintained. It glued many third-party pieces (Pop, Plush, Gorilla, webpack) together and stalled as they churned. **Lesson: own the seams, and keep the number of dependencies small.** |
| **Beego** | MVC, ORM, `bee` CLI, batteries included | Heavy global state (`beego.BConfig`, global ORM registry). We want the same breadth without the globals. |
| **Revel** | Convention-driven, hot reload | Dormant, and code-generation-heavy in opaque ways. |
| **Gin / Echo / Chi** | Fast routers with good middleware ecosystems | These are routers, not frameworks. Chi's `func(http.Handler) http.Handler` compatibility is worth copying. Echo's `func(c) error` handler shape is worth copying. |
| **Fiber** | Express-like and fast | Built on fasthttp, so it's incompatible with the `net/http` ecosystem. Ruled out by the brief. |
| **Encore** | Strong developer experience and introspection | Infrastructure-from-code with a proprietary toolchain. Different goal. |

### Libraries considered for reuse

| Concern | Candidates | Decision |
|---|---|---|
| HTTP server | `net/http` | **Use.** |
| Router | `net/http.ServeMux` (1.22+ patterns), chi, httprouter | **Build our own.** ServeMux has no named routes, reverse URLs, constraints with fall-through, or introspection (ADR-0003). |
| Postgres driver | `pgx/v5` (native or `stdlib`), `lib/pq` (maintenance mode) | **Use pgx v5 through `database/sql`** (ADR-0008). |
| ORM | GORM, ent, Bun, sqlx, sqlc, Jet | **Build our own.** GORM is reflection-heavy and dynamic, ent is a graph schema DSL, sqlc is SQL-first. None of them gives the ActiveRecord-shaped API. We borrow ideas: sqlc/ent for codegen, Bun/sqlx for scanning. |
| Migrations | goose, golang-migrate, Atlas | **Build our own** small engine (ADR-0010). It needs the Rails-like DSL, locking, and generator integration. goose's design is the reference. |
| Validation | go-playground/validator | **Build our own small engine.** The playground validator relies on a global-ish instance and string DSLs for cross-field rules. We prefer tags for simple rules and Go methods for complex ones. |
| Templates | `html/template`, templ | **`html/template`** by default. templ (typed, compiled) is a later opt-in candidate (risk R4). |
| Sessions / CSRF | alexedwards/scs, gorilla/csrf | **Build our own.** Cookie sessions are about 200 lines on top of `crypto/aes` + GCM. CSRF uses stdlib `http.CrossOriginProtection` plus form tokens. |
| Password hashing | `golang.org/x/crypto/argon2`, bcrypt | **Use x/crypto** (argon2id). It's semi-standard library, and you never hand-roll crypto. |
| JWT | golang-jwt/jwt v5 | **Use**, behind an optional package, only when JWT is enabled. |
| Jobs | River (Postgres), asynq (Redis) | **Our API, with River evaluated as the Postgres engine** in Phase 5 (risk R7). |
| Redis | go-redis, rueidis | **go-redis**, in an optional package (Phase 5). |
| CLI | Cobra, stdlib `flag` | **stdlib `flag`** (ADR-0013). |
| Config | Viper, koanf, TOML libraries | **Typed Go config + env vars**, with no dependency (ADR-0007). |
| Logging | `log/slog` | **Use.** |
| Metrics / tracing | Prometheus client, OpenTelemetry SDK | Write our own small Prometheus text exposition. OTel works through standard middleware (`otelhttp`) with no core dependency. |

**Dependency budget for core (Phases 1–3): `pgx/v5` and `golang.org/x/crypto`.** Everything else in core is the standard library. Optional packages (redis, jwt) are in the same module, but an API binary only links them if it imports them. See ADR-0012.

---

## 3. Build vs reuse summary

**We build (this is the product):** the application lifecycle, router, request context, middleware set, error model, configuration, ORM, query builder, migrations, validation, generators/CLI, sessions, flash, CSRF wiring, view layer, asset fingerprinting, the job API, the cache API, test helpers, and serializers.

**We reuse (mature and hard to get right):** `net/http`, `database/sql`, `pgx`, `html/template`, `crypto/*`, `x/crypto/argon2`, `log/slog`, `encoding/json`, `embed`. Later, and optionally: go-redis, golang-jwt, and possibly River.

---

## 4. Package boundaries

The brief proposed about 40 packages (`core/application`, `core/lifecycle`, `database/connection`, and so on). That splits things too finely for Go, where a package is a unit of API, not a folder for organizing files. We collapse it into roughly 20 packages, each with a clear job. In Go, it's more idiomatic to grow a package later than to merge packages later.

```
gails/                      root facade: App, Config wiring, Context, Router, Resources, Run
├── problem/                HTTP error type, RFC 9457 problem+json rendering        (leaf)
├── middleware/             net/http middleware: RequestID, Logger, Recover, CORS,  (std only)
│                           Timeout, BodyLimit, SecureHeaders, Compress, RateLimit, IPFilter
├── config/                 typed Config, environment detection, env-var loading    (leaf)
├── validate/               validation engine, structured errors                     (leaf)
├── orm/                    models, Query[T], associations, callbacks, tx, scanning
│   └── dialect/            Dialect interface + postgres (mysql, sqlite later)
├── migrate/                migration engine, DDL builder, locking, schema dump
├── serialize/              typed resource serializers, pagination envelopes
├── view/                   html/template engine: layouts, partials, helpers        (full-stack)
├── session/                cookie + DB session stores, flash                       (full-stack)
├── asset/                  fingerprinting, static serving, importmap               (full-stack)
├── form/                   form-builder template helpers                           (full-stack)
├── auth/                   password hashing, session/token auth, reset/verify flows
├── authz/                  policies, roles
├── jobs/                   Job API, worker pool, postgres adapter
├── cache/                  Fetch[T], memory + redis stores
├── mail/                   mailers (templates + SMTP adapter)
├── storage/                file storage (disk, S3-compatible later)
├── websocket/              (Phase 5; evaluate coder/websocket vs own)
├── gailstest/              test app, request builders, assertions, DB tx helpers
├── cmd/gails/              the CLI
├── internal/gen/           generators (ormgen: model code), safe file editing, Go AST helpers
├── internal/naming/        pluralize, snake/camel, table names
├── examples/               blog-api, blog, saas-api
└── bench/                  comparative benchmarks (separate module)
```

### Dependency diagram

Arrows mean "imports". Lower layers never import higher ones. Feature packages never import each other unless an arrow is drawn here. The import graph is enforced in CI with a `go list -deps` check (Phase 1 deliverable).

```mermaid
flowchart TD
    subgraph L0[Leaf / standard-library-only]
        problem
        config
        validate
        naming[internal/naming]
    end

    subgraph L1[HTTP kernel]
        middleware --> problem
        gails[gails root] --> middleware
        gails --> problem
        gails --> config
        gails --> validate
    end

    subgraph L2[Full-stack, constructed only by gails.New]
        view
        session
        asset
        form --> view
    end
    gails --> view
    gails --> session
    gails --> asset

    subgraph L3[Data]
        dialect[orm/dialect]
        orm --> dialect
        orm --> validate
        orm --> config
        orm --> problem
        orm --> naming
        migrate --> orm
        migrate --> dialect
        migrate --> naming
        migrate --> config
    end
    migrate --> gails

    subgraph L4[Capabilities: imported by the app, never by gails root]
        auth --> orm
        auth --> session
        authz
        jobs --> orm
        cache
        mail --> view
        serialize
        storage
    end

    gailstest
    cli[cmd/gails] --> gen[internal/gen]
    gen --> naming
```

Key rules:

1. **The `gails` root never imports `orm`, `migrate`, `jobs`, `cache`, or `auth`.** The app wires them in (generated `main.go`), so an API binary without a database doesn't link a database stack. `migrate` imports the root only for the `gails.Command` type. `gailstest` imports no Gails package (`gailstest.DB` is generic over the handle), so tests of an app without a database don't link a driver either. depcheck asserts that the root, `gailstest` and `examples/todo-api` link no pgx.
2. **Full-stack packages (`view`, `session`, `asset`) don't import `gails`.** They're plain `net/http` and `html/template` components. The root imports them and constructs them only in `gails.New()`. `gails.NewAPI()` never calls their constructors. That's what "not initialized" means, and a test asserts it (roadmap, Phase 1).
3. **Middleware is `func(http.Handler) http.Handler`** (ADR-0002), so `middleware/` doesn't import `gails` and there's no cycle. Any chi or otelhttp middleware works unchanged.
4. **Packages hold no mutable global state.** The one deliberate exception is the per-`reflect.Type` metadata cache in `orm` and `validate`. Like `encoding/json`'s, it's write-once and safe for concurrent use.

---

## 5. Application lifecycle

```mermaid
sequenceDiagram
    autonumber
    participant M as main.go
    participant A as gails.App
    participant C as Components (DB, views, jobs...)
    participant S as http.Server
    participant OS

    M->>A: gails.New(cfg) / gails.NewAPI(cfg)
    Note over A: Construct only. No I/O, no goroutines.<br/>API profile skips view/session/asset construction.
    M->>A: app.Use(...), routes.Draw(app), app.OnStart/OnStop(...)
    M->>A: app.Run() parses os.Args → command
    alt command = routes / db:* / custom
        A->>A: run command, exit with its code
    else command = server (default)
        A->>A: cfg.Validate(). Fail fast with readable errors
        A->>A: freeze router, precompute middleware chains
        A->>C: OnStart hooks in registration order (DB ping, template compile, workers)
        Note over A,C: any error → run OnStop for already-started hooks (reverse), exit 1
        A->>S: ListenAndServe (readiness = true)
        OS-->>A: SIGINT / SIGTERM
        A->>A: readiness = false (health endpoint returns 503)
        A->>S: Shutdown(ctx with cfg.ShutdownTimeout). Drain in-flight requests
        A->>C: OnStop hooks in reverse order (stop workers, close DB)
        A->>M: return error (nil on clean shutdown)
    end
```

Lifecycle rules:

- **Construction is pure.** `New`/`NewAPI` and route drawing do no I/O. That makes `routes` and `--help` instant and lets tests build the whole app without a database.
- **Hooks, not a `Component` interface.** `app.OnStart(func(ctx) error)` and `app.OnStop(func(ctx) error)` are all we need. Packages that need lifecycle expose the functions to register, and the app wires them: `app.Hook(gails.Hook{Name: "database", OnStart: db.Ping, OnStop: db.Shutdown})`. (The draft had `orm.Attach(app, db)`; it would make `orm` import `gails`.) If a real need appears we can add an interface later. Removing one would be a breaking change, so we don't start with it.
- **`context.Context` flows from `Run`.** The base context is cancelled on shutdown signal. Request contexts derive from `http.Server.BaseContext`, so long-running handlers and job workers see cancellation.
- **Startup is bounded.** OnStart hooks share a startup timeout (default 30s).

---

## 6. API-only vs full-stack

There's one `App` type and two constructors:

```go
func New(cfg config.Config, opts ...Option) *App    // full-stack profile
func NewAPI(cfg config.Config, opts ...Option) *App // API profile
```

| Capability | `NewAPI` | `New` |
|---|---|---|
| Router, Context, resources, groups, named routes | ✓ | ✓ |
| Default middleware: RequestID, Recover, Logger, SecureHeaders (API set), BodyLimit | ✓ | ✓ |
| JSON binding, validation, problem+json errors | ✓ | ✓ |
| Error rendering | problem+json always | HTML error pages for `Accept: text/html`, problem+json otherwise |
| View engine (`view`, Phase 4) | ✗ not constructed. `c.Render` will return a descriptive error | ✓ |
| Sessions + flash (`session`, Phase 4) | ✗ (an option will opt in) | ✓ cookie store by default |
| CSRF (`http.CrossOriginProtection` + form tokens) | ✗. Token auth APIs don't need it. Opt in for cookie auth. | ✓ |
| Asset serving + fingerprinting (`asset`) | ✗ | ✓ `/assets/*` |
| Security headers | `nosniff`, `frame-ancestors 'none'`, no CSP needed for JSON | Full set including a default CSP |

A full-stack app can mount an API group with its own middleware (no CSRF, token auth). That's the same mechanism Rails uses for `namespace :api`.

---

## 7. Directory structures

### Framework repository

See §4.

### Generated application (`gails new blog`)

```
blog/
├── main.go                     // ~15 lines: config.Load → app := gails.New → wire → app.Run()
├── app/
│   ├── controllers/
│   │   ├── controllers.go      // shared deps struct (DB, Logger, ...) — replaces ApplicationController
│   │   └── users_controller.go
│   ├── models/
│   │   ├── user.go             // hand-written struct + methods
│   │   └── user_gen.go         // generated: columns, scanner, associations (do not edit)
│   ├── jobs/   mailers/   policies/   serializers/   services/   queries/
│   └── views/                  // full-stack only
│       ├── layouts/application.html.tmpl
│       └── users/index.html.tmpl
├── config/
│   ├── application.go          // app-wide typed config + middleware stack
│   ├── routes.go               // func Draw(r *gails.Router, c *controllers.Set)
│   └── environments/{development,test,production}.go
├── db/
│   ├── migrations/
│   │   ├── 20261202093000_create_users.go
│   │   └── registry_gen.go     // generated list of all migrations
│   ├── seeds/seeds.go
│   └── schema.sql              // dumped after migrate
├── public/                     // static files, served as-is
├── assets/                     // fingerprinted (full-stack)
├── storage/
├── test/                       // integration tests; unit tests sit next to code (Go convention)
├── go.mod
└── .env.example
```

Two deliberate departures from Rails:

- **No `framework.toml`.** Config is Go code plus env vars (ADR-0007). The app's `go.mod` tells the CLI where the app is.
- **Unit tests live next to the code** (`user_test.go` beside `user.go`), because that's how Go works. `test/` holds cross-cutting integration tests only.

---

## 8. Public API examples

Everything here is a **proposal**. Each example is written to be implementable in Go as it exists today.

### main.go (generated)

```go
package main

import (
    "log"

    "github.com/gails/gails"
    "github.com/gails/gails/config"
    "github.com/gails/gails/orm"
    "github.com/gails/gails/migrate"

    "blog/app/controllers"
    "blog/app/models"
    appconfig "blog/config"
    "blog/db/migrations"
    "blog/db/seeds"
)

func main() {
    cfg, err := config.Load(appconfig.Environments) // reads GAILS_ENV, .env in dev, env vars
    if err != nil {
        log.Fatal(err)
    }

    if err := orm.Register(models.All...); err != nil { // model metadata checked at boot
        log.Fatal(err)
    }
    db, err := orm.Open(cfg.Database)               // lazy: no connection until first use
    if err != nil {
        log.Fatal(err)
    }

    app := gails.NewAPI(cfg)
    app.Hook(gails.Hook{Name: "database", OnStart: db.Ping, OnStop: db.Shutdown})
    app.AddCommands(migrate.Commands(migrate.Setup{
        Config: cfg, DB: db, Migrations: migrations.All, Models: models.All, Seed: seeds.Run,
    })...)

    appconfig.Routes(app, controllers.New(db))

    if err := app.Run(); err != nil {
        log.Fatal(err)
    }
}
```

### Routes

```go
func Routes(app *gails.App, c *controllers.Set) {
    app.Use(middleware.CORS(corsConfig))                       // root Use = global: runs before routing
    app.Get("/", c.Home.Index).Name("root")
    app.Get("/up", app.Health).Name("health")                  // Rails 7.1-style /up; 503 while draining

    app.Resources("posts", c.Posts).                           // /posts, /posts/{id}
        Nested(func(r *gails.Router) {
            r.Resources("comments", c.Comments)                // /posts/{post_id}/comments
        }).
        Member(func(r *gails.Router) {
            r.Post("/publish", c.Posts.Publish).Name("publish_post")
        })
    app.Resource("profile", c.Profile)                         // singular: /profile (no index, no id)

    app.Namespace("api/v1", func(api *gails.Router) {          // path prefix + route-name prefix "api_v1_"
        api.Use(middleware.RateLimit(middleware.RateLimitConfig{Requests: 100, Per: time.Minute}))
        api.Resources("users", c.APIUsers, gails.Only("index", "show"))
    })

    app.Group("/admin", func(admin *gails.Router) {            // prefix may be "" for a middleware-only group
        admin.Use(auth.Require(c.Auth), authz.RequireRole("admin"))
        admin.Get("/", c.Admin.Dashboard).Name("admin")
    })

    app.Get("/files/{path...}", c.Files.Show)                  // catch-all
    app.Get("/users/{id:int}", c.Users.Show)                   // constraints: int, uuid, or a regexp
}
```

The `Resources` action set comes from **interface assertions** at registration time, with no reflection:

```go
type Indexer   interface { Index(*gails.Context) error }   // GET    /posts
type Shower    interface { Show(*gails.Context) error }    // GET    /posts/{id}
type Newer     interface { New(*gails.Context) error }     // GET    /posts/new        (full-stack)
type Creator   interface { Create(*gails.Context) error }  // POST   /posts
type Editor    interface { Edit(*gails.Context) error }    // GET    /posts/{id}/edit  (full-stack)
type Updater   interface { Update(*gails.Context) error }  // PATCH/PUT /posts/{id}
type Destroyer interface { Destroy(*gails.Context) error } // DELETE /posts/{id}
```

If a controller implements none of them, registration panics at boot with a precise message. The routes table and the `routes` command show exactly what got registered. Route names follow Rails (`posts`, `post`, `new_post`, `edit_post`, `post_comments`), and `app.URL("post", 42)` → `/posts/42`. `gails.With(mws...)` applies middleware to one resource's routes.

### Controller

```go
type PostsController struct {
    DB *orm.DB          // explicit dependencies, no globals, no embedded base type required
}

func (pc PostsController) Index(c *gails.Context) error {
    page, err := gails.PageFrom(c, 25)                       // ?page=&per_page=, clamped to MaxPerPage
    if err != nil {
        return err
    }
    posts, err := orm.Query[models.Post](pc.DB).
        Where(models.PostCols.Published.Eq(true)).
        Order(models.PostCols.CreatedAt.Desc()).
        Limit(page.Limit()).Offset(page.Offset()).
        All(c)                                                // *gails.Context is a context.Context
    if err != nil {
        return err                                            // central handler: ErrNotFound→404, etc.
    }
    return c.JSON(http.StatusOK, gails.Paginate(posts, page, total)) // {"data": [...], "meta": {...}}
}

func (pc PostsController) Create(c *gails.Context) error {
    in, err := gails.Bind[CreatePostRequest](c)              // decode + validate → 400/422 problem
    if err != nil {
        return err
    }
    post := models.Post{Title: in.Title, Body: in.Body}
    if err := orm.Create(c, pc.DB, &post); err != nil {
        return err
    }
    return c.JSON(http.StatusCreated, serializers.Post(post))
}
```

`Bind` is a generic **function**, not a method, because Go methods can't have type parameters. That language constraint shapes several APIs; see §10.

### Context surface (deliberately small)

```go
// Request
c.Request() *http.Request         c.Param("id") string        c.ParamInt("id") (int64, error)
c.Query("q") string               c.Header("X-Foo") string    c.Cookie("name") (*http.Cookie, error)
gails.Bind[T](c) (T, error)       gails.BindQuery[T](c)       c.Logger() *slog.Logger
c.RequestID() string              c.RoutePattern() string     c.URL("post", 42) (string, error)
// Response
c.JSON(status, v) error           c.HTML(status, string) error   c.Text(status, string) error
c.Render(status, "posts/index", data) error      // full-stack only, Phase 4
c.Redirect(status, "/local") error              // refuses non-local targets (open-redirect guard)
c.RedirectExternal(status, url) error           c.RedirectTo(status, "post", 42) error
c.NoContent(status) error         c.File(path) error          c.Attachment(name, modtime, r) error
c.SetCookie(*http.Cookie)         // Path=/, SameSite=Lax, Secure outside dev/test
c.ResponseWriter() http.ResponseWriter
// context.Context: Deadline/Done/Err/Value delegate to Request().Context()
```

Sessions, flash, current user, and CSRF tokens **aren't methods on Context**. Each package provides typed accessors (`session.From(c)`, `flash.Add(c, ...)`, `auth.CurrentUser[models.User](c)`) so Context doesn't grow without limit. That keeps the brief's own warning against making Context own everything.

### Errors

```go
return problem.NotFound("post not found")
return problem.New(http.StatusConflict, "slug taken").With("field", "slug")
return fmt.Errorf("loading post: %w", orm.ErrNotFound)   // still maps to 404 via errors.Is
```

The central error handler maps known sentinels (`orm.ErrNotFound`, `validate.Errors`, `orm.ErrStaleObject`, `context.DeadlineExceeded`) to statuses. It renders problem+json for API requests and HTML error pages for HTML requests. Anything it doesn't recognize returns a 500 with the error logged and the request ID shown. Internal details are never sent to the client.

### Tests

```go
func TestCreatePost(t *testing.T) {
    tx := gailstest.DB(t, testDB)                   // a transaction rolled back when the test ends
    app := gailstest.New(t, build(testConfig, tx))  // drives the real app in-process via httptest

    app.Post("/posts", gailstest.JSON{"user_id": userID, "title": "Hello", "body": "..."}).
        AssertStatus(http.StatusCreated).
        AssertJSONPath("title", "Hello")
    if n, _ := orm.Query[models.Post](tx).Count(ctx); n != 1 { t.Fatalf("posts = %d", n) }
}
```

### Jobs and cache (Phase 5 shape, shown so earlier phases don't block them)

```go
err := jobs.Enqueue(c, client, SendWelcomeEmail{UserID: u.ID}, jobs.In(5*time.Minute), jobs.Queue("mail"))
user, err := cache.Fetch(c, store, "user:"+id, time.Minute, func(ctx context.Context) (models.User, error) {
    return orm.Query[models.User](db).Find(ctx, id)
})
```

`client` and `store` are explicit values, not package globals. Controllers receive them like `DB`.

---

## 9. Changes to the brief

Where the brief's examples can't work in Go, or would break its own rules (no globals, explicitness), here's what changes:

| Brief | Problem | Gails |
|---|---|---|
| `db.Model[User]()` | Go methods can't have type parameters | `orm.Query[User](db)` |
| `models.Users.All(ctx)` | Needs a global DB handle | `orm.Query[models.User](pc.DB).All(c)`. Controllers hold `DB`. |
| `migration.Register(...)` in `init()` | Global mutable registry, order depends on file init order | Each migration file exports a value. A generated `registry_gen.go` lists them (ADR-0011). |
| `jobs.Enqueue(ctx, job)`, `cache.Fetch(ctx, key, ...)` | Package-level globals | Take an explicit client/store argument |
| `app.Resource("/users", ...)` | Rails distinguishes `resource` (singular) and `resources` | Both exist with Rails semantics |
| `framework.NewTestApp()` | Can't know which app to build | `gailstest.New(t, build)` |
| `framework.Model` embed required for controllers | No behavior to inherit without dynamic dispatch | Controllers are plain structs. `orm.Model` embedding stays for models (ID + timestamps). |
| `framework console` | Go has no workable REPL | `gails runner` + `gails dbconsole`. An interactive console stays an open research item (R5). |
| `framework.toml` | Adds a dependency and a second config language | Typed Go config + env (ADR-0007) |
| `has_many` with lazy loading | Go can't intercept field reads | Explicit `Preload` / `orm.Load` |
| `app.Use(middleware.RequestID())` etc. in user code | Easy to forget Recover in production | Recover, RequestID, and Logger are installed by both profiles. `gails.WithoutDefaultMiddleware()` opts out. The same functions are exported for custom stacks. |

---

## 10. Technical risks and trade-offs

| # | Risk | Mitigation |
|---|---|---|
| R1 | **ORM scope creep.** ActiveRecord is about 20 years of work. | Ship a strict subset per phase ([orm.md §10](orm.md)). Raw SQL (`orm.SQL[T]`) is always available, so missing features never block an app. |
| R2 | **Codegen drift.** `*_gen.go` goes stale after someone edits a model. | Generation is idempotent and fast. `gails generate --check` fails CI on drift. In dev, `gails server` regenerates on save. Without generated code, models still work through the reflection fallback (just less typed). |
| R3 | **Reflection cost** in scanning and validation. | Metadata is computed once per type. Generated scanners skip reflection on the hot path. Benchmarks gate regressions (Phase 2). |
| R4 | **`html/template` is untyped.** Template errors appear at render time. | Compile all templates at boot (fail fast), and run a `gails views:check` lint that executes each template with zero-value data in CI. Revisit templ as an opt-in engine after Phase 4. |
| R5 | **No REPL.** That's a core Rails habit. | `gails runner`, `dbconsole`, and fast `go run`. Evaluate yaegi later, but its generics support is incomplete. We won't promise a console. |
| R6 | **Conventions without runtime discovery.** | Generators write registry files and edit `config/routes.go` safely through Go AST, not regex (`internal/gen`). Discovery happens at generate time, which is visible and reviewable. |
| R7 | **Jobs on Postgres** compete with app queries. | `SKIP LOCKED` polling plus `LISTEN/NOTIFY`, and a separate pool is configurable. Evaluate River as the engine (mature; needs a pgx-native pool), keeping our `jobs` API. |
| R8 | **`database/sql` vs native pgx.** We lose about 10–20% of throughput according to pgx's maintainers. We haven't measured it ourselves. | We accept this for multi-dialect support. The `Dialect` and executor interfaces leave room for a pgx-native fast path later. Benchmark in Phase 2. |
| R9 | **API stability.** The first API is never right. | Stay at `v0.x` until all three reference apps are built on it. Every public package has an `example_test.go`, which counts as part of the API review surface. |
| R10 | **Own router correctness and security** (path cleaning, encoded slashes, method handling). | Port ServeMux's path-cleaning semantics, fuzz the router (`go test -fuzz`), and add conformance tests for 404/405/HEAD/trailing slashes. |
| R11 | **The name "Gails"** may collide with existing projects. | Check before the first public tag. Changing a module path is cheap now and expensive later. |

---

## 11. Open questions

These need your decision. Each one is marked in the docs where it matters.

1. **Name and module path.** Is it `gails` / `github.com/gails/gails`, or something else? It affects every import line from Phase 1 on.
2. **Minimum Go version.** I propose 1.25, the oldest version with `CrossOriginProtection`.
3. **Single module vs multi-module.** I propose a single module, with optional dependencies (redis, jwt) in their own packages. Revisit if `go.sum` size becomes an issue for users.
4. **Phase 1 scope boundary.** Is `config` + env loading + the `routes` command enough, with no CLI generators until Phase 3?
