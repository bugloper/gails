# ADR-0010: Own migration engine, Go DSL plus raw SQL

- Status: Proposed · Date: 2026-12-02

## Decision
- A migration is a value `migrate.Migration{Version, Name, Up, Down func(*migrate.Builder)}`, or one using `m.SQL(...)` for raw SQL. Reversible helpers (`CreateTable`, `AddColumn`, `AddIndex`) derive `Down` automatically when it's omitted, like Rails `change`.
- Versions are `YYYYMMDDHHMMSS` from the generator. They're tracked in `schema_migrations(version, applied_at)`.
- `db:migrate` takes a Postgres advisory lock, so concurrent deploys serialize. Each migration runs in a transaction unless `NoTransaction: true` is set (needed for `CREATE INDEX CONCURRENTLY`).
- After migrating in development, it dumps `db/schema.sql` via `pg_dump --schema-only`, if available. Otherwise a warning.
- Registration goes through the generated `db/migrations/registry_gen.go` (ADR-0011).

## Rejected
goose, golang-migrate, and Atlas are solid, but goose's Go migrations rely on `init()` globals, golang-migrate is SQL-file-only, and Atlas is a large declarative system. The engine is small (about 1k lines), and owning it gives us the DSL and generator integration.
