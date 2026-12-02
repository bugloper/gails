# ADR-0008: database/sql with the pgx v5 stdlib driver

- Status: Proposed · Date: 2026-12-02

## Context
Native pgx (`pgxpool`) is faster and exposes Postgres features (COPY, LISTEN). `database/sql` is the common denominator for MySQL and SQLite later, and for any tooling users bring.

## Decision
The ORM and migrate run on `*sql.DB`/`*sql.Tx` with `github.com/jackc/pgx/v5/stdlib`. Postgres-specific needs (LISTEN/NOTIFY for jobs, COPY for bulk import) use `conn.Raw` to reach the underlying `*pgx.Conn`.

## Consequences
- We pay some throughput overhead, which Phase 2 benchmarks will measure and record.
- A dialect interface sized to actual migrate and orm needs.
- Revisit if the benchmarks show the gap matters for realistic workloads.
