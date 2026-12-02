# ADR-0007: Typed Go configuration and env vars; no TOML

- Status: Proposed · Date: 2026-12-02

## Decision
- `config.Config` is a typed struct (Server, Database, Log, Security, ...) with defaults.
- `config/environments/<env>.go` are functions `func(*config.Config)` selected by `GAILS_ENV` (default `development`).
- Env vars override fields through explicit mapping (`DATABASE_URL`, `PORT`, `GAILS_*`), parsed with types and errors that name the variable.
- In development and test, a `.env` file is read, but existing env vars aren't overwritten. Production never reads `.env`.
- `cfg.Validate()` runs before boot and reports all problems at once.
- Secrets are only ever read from env (Phase 5 adds encrypted credentials).

## Consequences
- Config errors are compile errors or a single startup report. There's no parser dependency and no second config language.
- The brief's `framework.toml` is dropped. If the CLI later needs project metadata, it comes from `go.mod` and conventions.
