# ADR-0012: Dependency policy

- Status: Accepted · Date: 2026-12-02

## Decision
- Core (root, middleware, problem, config, validate, orm, migrate, view, session, asset, gailstest, cmd/gails) may depend only on the standard library, `github.com/jackc/pgx/v5`, and `golang.org/x/crypto`.
- Optional packages may add one justified dependency each, recorded here when added: `cache/redis` → go-redis, `auth/jwt` → golang-jwt v5, and possibly `jobs` → River (pending its own ADR).
- Every new dependency needs an ADR entry: why the standard library isn't enough, the maintenance status, and its transitive dependency count.
- `govulncheck` runs in CI from Phase 1.

## Amendment (2026-12-02, Phase 2)
`github.com/jackc/pgx/v5` (v5.13.0) is the first third-party dependency. It brings `github.com/jackc/pgpassfile`, `github.com/jackc/pgservicefile`, `github.com/jackc/puddle/v2`, `golang.org/x/sync` and `golang.org/x/text`, all linked through `orm`. pgx is actively maintained by its author and is the most widely used Postgres driver for Go. The standard library has no Postgres driver, and `lib/pq` is in maintenance mode. `scripts/depcheck.sh` allows exactly these modules plus `golang.org/x/crypto`. It also fails if the root package, `gailstest` or `examples/todo-api` link pgx, so an app without a database never pulls in the driver. `govulncheck` reports no vulnerabilities in the set (with Go toolchain go1.26.11, pinned in `go.mod`).
