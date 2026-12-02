# ADR-0012: Dependency policy

- Status: Accepted · Date: 2026-12-02

## Decision
- Core (root, middleware, problem, config, validate, orm, migrate, view, session, asset, gailstest, cmd/gails) may depend only on the standard library, `github.com/jackc/pgx/v5`, and `golang.org/x/crypto`.
- Optional packages may add one justified dependency each, recorded here when added: `cache/redis` → go-redis, `auth/jwt` → golang-jwt v5, and possibly `jobs` → River (pending its own ADR).
- Every new dependency needs an ADR entry: why the standard library isn't enough, the maintenance status, and its transitive dependency count.
- `govulncheck` runs in CI from Phase 1.
