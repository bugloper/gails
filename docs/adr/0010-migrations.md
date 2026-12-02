# ADR-0010: Own migration engine, Go DSL plus raw SQL

- Status: Accepted · Date: 2026-12-02

## Decision
- A migration is a value `migrate.Migration{Version, Name, Up, Down func(*migrate.Builder)}`, or one using `m.SQL(...)` for raw SQL. Reversible helpers (`CreateTable`, `AddColumn`, `AddIndex`) derive `Down` automatically when it's omitted, like Rails `change`.
- Versions are `YYYYMMDDHHMMSS` from the generator. They're tracked in `schema_migrations(version, applied_at)`.
- `db:migrate` takes a Postgres advisory lock, so concurrent deploys serialize. Each migration runs in a transaction unless `NoTransaction: true` is set (needed for `CREATE INDEX CONCURRENTLY`).
- After migrating in development, it dumps `db/schema.sql` via `pg_dump --schema-only`, if available. Otherwise a warning.
- Registration goes through the generated `db/migrations/registry_gen.go` (ADR-0011).

## Rejected
goose, golang-migrate, and Atlas are solid, but goose's Go migrations rely on `init()` globals, golang-migrate is SQL-file-only, and Atlas is a large declarative system. The engine is small (about 1k lines), and owning it gives us the DSL and generator integration.

## Amendment (2026-12-02, Phase 2)
- **Lock:** a migrator waiting for another polls `pg_try_advisory_lock` every 100 ms instead of blocking in `pg_advisory_lock`. A session blocked inside a lock statement holds a snapshot, and `CREATE INDEX CONCURRENTLY` (a `NoTransaction` migration) waits for every older snapshot, so two concurrent deploys deadlocked without Postgres detecting it (reproduced in `migrate` tests). Concurrent deploys still apply migrations one at a time.
- **DSL:** `CreateTable` and `AlterTable` take `func(*migrate.Table)`. Columns are NOT NULL unless `.Null()`. `References("users")` adds `user_id` with a foreign key and an index. A missing `Down` is derived by reversing `Up`'s operations; `DropTable`, `RemoveColumn`, `RemoveIndex` and `SQL` are irreversible, and rolling back a migration using them without a `Down` fails before running anything.
- **Wiring:** `migrate.Commands(migrate.Setup{Config, DB, Migrations, Models, Seed})`. `Models` feeds `db:check`; `Seed` feeds `db:seed`.
- **Registry:** until the Phase 3 generators exist, an app lists its migrations by hand (`var All = []migrate.Migration{...}` in `db/migrations`). `registry_gen.go` replaces it in Phase 3.
- **Schema dump:** `db/schema.sql` drops the `pg_dump` lines that vary by machine (tool versions, `\restrict` keys) so diffs stay meaningful, and ends with the applied versions so `db:schema:load` leaves the database migrated. Loading uses `psql`, which understands everything `pg_dump` emits.
