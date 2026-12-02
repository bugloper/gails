# Gails CLI — Specification

Status: **Draft for review**; the database commands and `gails generate models` are implemented (Phase 2) · Related: ADR-0013

## 1. Two binaries, one experience

Go can't load application code at runtime, so a command that needs **your app's compiled code** (routes, migrations, seeds, jobs) has to run *inside your app binary*. Rails does the same thing: `bin/rails` boots your app.

| Binary | Where it comes from | Commands |
|---|---|---|
| `gails` | `go install github.com/gails/gails/cmd/gails@latest` | `new`, `generate`/`g`, `destroy`/`d`, `server`/`s` (dev loop), `test`, `version`, and **proxies** everything else |
| your app (`./blog`, `go run .`) | built from `main.go` | `server` (default), `routes`, `db:*`, `jobs:work`, `runner`, plus custom commands registered with `app.AddCommands` |

**Proxying:** inside an app directory (detected through `go.mod` + `main.go` importing `gails`), `gails routes` runs `go run . routes`. In dev it uses a cached build in `tmp/gails-bin` keyed by a source hash. So the brief's `go run . routes` and `framework routes` both work.

The parser is stdlib `flag` with a small subcommand dispatcher. Help output follows `go help` style.

## 2. Command reference

### Project

| Command | Behavior |
|---|---|
| `gails new <name> [--api] [--database postgres] [--module <path>] [--skip-git]` | Creates the app directory (layout in [architecture.md §7](architecture.md#7-directory-structures)), writes `go.mod` (module = `--module` or `<name>`), runs `go mod tidy`, and runs `git init` unless skipped. `--api` omits views, assets, and sessions, and uses `gails.NewAPI`. Only `postgres` is accepted until other dialects land. Refuses to write into a non-empty directory. |
| `gails version` | Prints CLI version, Go version, and, inside an app, the app's gails module version. Warns on mismatch. |

### Development

| Command | Behavior |
|---|---|
| `gails server [-p 3000] [-b 127.0.0.1]` | **Dev loop:** build → run app `server` → watch `*.go`, `*.tmpl`, `assets/` (stdlib polling, 500 ms) → on Go change: regenerate `*_gen.go`, rebuild, restart gracefully. On template or asset change: no restart, because dev mode reads them from disk. Build errors print in the terminal and on a dev error page. Outside dev (`GAILS_ENV=production`) it just runs the binary. |
| `<app> server` | Runs the server with no watching. This is what production runs. |
| `gails routes [--grep posts] [--json]` | Prints a table: `Name  Verb  Path  Handler  Middleware`. `--json` is for tooling and docs. |
| `gails runner <file.go \| -e 'expr'>` | Compiles and runs a Go file that receives a booted app (`func Run(ctx context.Context, app *runner.Env) error`) — Rails' `runner`. |
| `gails dbconsole` | `exec`s `psql` with the configured DATABASE_URL. |
| `gails test [go test flags]` | Sets `GAILS_ENV=test`, ensures the test DB is migrated, runs `go test ./...`. |

### Database (executed inside the app binary)

Implemented in Phase 2 by `migrate.Commands(migrate.Setup{...})`. Flags take one or two dashes (Go `flag`).

| Command | Behavior |
|---|---|
| `db:create` / `db:drop` | Creates or drops the configured database, connecting to the `postgres` maintenance DB. Needs `DATABASE_URL` as a `postgres://` URL. `db:drop` refuses to run in production without `-force-production`. |
| `db:migrate [-to VERSION]` | Takes the migration advisory lock, applies pending migrations in version order, each in its own transaction unless marked `NoTransaction`, records them in `schema_migrations`, then dumps `db/schema.sql` in development (a warning if `pg_dump` is missing). A waiting migrator polls `pg_try_advisory_lock` rather than blocking in `pg_advisory_lock`, so `CREATE INDEX CONCURRENTLY` in one deploy can't deadlock with another deploy's lock wait (ADR-0010 amendment). A failed statement is reported with the migration and the SQL. |
| `db:rollback [-step N]` | Reverts the last N applied migrations (default 1), running `Down` or the derived reverse of `Up`. Fails before running anything if one is irreversible. |
| `db:status [-json]` | `up/down  version  name`, plus versions recorded in the DB that are missing from the code (flagged). |
| `db:seed` | Runs `Setup.Seed(ctx, db)` in a transaction. |
| `db:reset` | drop → create → migrate → seed (seed only when configured). Refuses in production. |
| `db:check` | Fails on pending migrations, applied versions missing from the code, and model/schema drift (`orm.Check`: missing tables, columns, join tables; nullable columns mapped to non-nullable fields). Meant for CI. |
| `db:schema:dump` | Writes `db/schema.sql` with `pg_dump --schema-only`, without the lines that vary by machine (tool versions, `\restrict` keys), followed by the applied versions. |
| `db:schema:load` | Loads `db/schema.sql` into an empty database with `psql`. Faster than replaying migrations for tests and CI. |

### Generators

All generators:

- write **plain, readable Go** that you own afterwards. No base classes are required.
- refuse to overwrite existing files unless given `--force`, and print `create`/`skip`/`conflict`/`update` per file, Rails-style.
- edit existing files (e.g. adding a route) **through `go/ast` + `go/format`** at marked insertion points. If the marker is missing, they print the snippet to add by hand instead of guessing.
- support `--dry-run`.
- after writing, run `gofmt` and regenerate the affected `*_gen.go` files.

| Command | Produces |
|---|---|
| `g models [-check] [dir]` | **Phase 2.** Regenerates `<dir>/models_gen.go` (default `app/models`): `All`, typed `<Model>Cols` and `<Model>Assoc`, and reflection-free scanners ([orm.md §4](orm.md#4-metadata-codegen-and-the-reflection-budget)). `-check` fails instead of writing when the file is stale. |
| `g model User name:string email:string:uniq age:int team:references` | `app/models/user.go`, regenerated `models_gen.go`, migration `create_users`, `user_test.go` |
| `g migration AddAgeToUsers age:int` | Timestamped migration. Name patterns `CreateX`, `AddYToX`, `RemoveYFromX`, `AddIndexToX` prefill the body, as in Rails. Regenerates `registry_gen.go`. |
| `g controller Users index show [--api]` | Controller with the listed actions, routes inserted, views (full-stack), test |
| `g resource Post title:string body:text` | model + migration + empty RESTful controller + `r.Resources("posts", ...)` |
| `g scaffold Post title:string body:text` | resource + all 7 actions implemented + views/forms (full-stack) or serializer + request structs (API) + tests |
| `g job SendEmail` | `app/jobs/send_email_job.go` + test, registry update |
| `g mailer, g policy, g serializer` | Phase 4–5 |
| `generate --check` | Regenerates all `*_gen.go` in memory and fails if any differ (for CI). |

Field types: `string text int bigint float decimal bool date datetime timestamp uuid json jsonb binary references`. Modifiers: `:uniq`, `:index`, `:null` (nullable → pointer type), `:default=…`.

### Jobs (Phase 5)

`jobs:work [--queues default,mail] [--concurrency 10]`, `jobs:status`, `jobs:retry ID`, `jobs:discard ID`.

## 3. Exit codes and output

- `0` success · `1` command error · `2` usage error · `3` pending migrations (from `server` in production when `RequireMigrated` is set).
- Human output goes to stdout and diagnostics to stderr. `--json` is available on `routes` and `db:status`.
- No color when `NO_COLOR` is set or stdout isn't a TTY.
