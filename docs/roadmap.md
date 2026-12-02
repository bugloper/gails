# Gails — Implementation Roadmap

Every phase ends with the same gate:

- `go test ./...` with the race detector and `go vet ./...` pass, and `gofmt -l .` / `staticcheck` print nothing.
- The import-graph check (`scripts/depcheck`) passes.
- The relevant benchmarks are run and their results recorded in `bench/results/` with hardware, Go version, and date.
- The docs and examples are updated, and every example app builds and passes its tests.
- A short review of package boundaries goes into the phase's PR description.

"Done" means implemented and tested. Nothing is marked done while it still has placeholders (brief rule 18).

## Phase 0: Architecture (this document set) ✅

Deliverables: architecture.md, orm.md, cli.md, roadmap.md, and ADRs 0001–0014. Reviewed and accepted 2026-12-02.

## Phase 1: Foundation → a working API app ✅ (2026-12-02)

| # | Work item | Package | Tests |
|---|---|---|---|
| 1.1 | Module skeleton, CI scripts (fmt, vet, staticcheck, race, depcheck) | root | — |
| 1.2 | `config`: `Config` struct, environments, env-var loading with typed parsing, `.env` reader in dev, `Validate()` | `config` | table tests |
| 1.3 | `problem`: error type, RFC 9457 rendering, sentinel mapping | `problem` | unit |
| 1.4 | Router: trie with static > param > catch-all priority, `{id}`, `{path...}`, constraints (`int`, `uuid`, regex), 404/405 + `Allow`, automatic HEAD/OPTIONS, path cleaning + redirect, named routes, `URL()` reverse generation, route table | root | unit + **fuzz** + benchmarks |
| 1.5 | Groups, `Namespace`, `Resources`/`Resource` with interface-detected actions, nesting, `Only`/`Except` | root | unit |
| 1.6 | `Context`: params, query, headers, cookies, `Bind[T]` (JSON + form + query, with size limit, unknown-field policy, validation), responses (JSON/HTML/Text/Redirect/File/Attachment/NoContent), `context.Context` implementation, pooled allocation (dropped in Phase 2, ADR-0004 amendment) | root | unit + allocation benchmarks |
| 1.7 | `validate`: tag rules (required, min, max, len, email, oneof, url, uuid, regexp-free set), nested structs/slices, custom rules per `Validator`, `Validate() error` hook, `Errors` type | `validate` | unit |
| 1.8 | `middleware`: RequestID, Recover, Logger (slog), CORS, Timeout, BodyLimit, SecureHeaders, Compress (gzip), RateLimit (in-memory token bucket, keyed), IPFilter | `middleware` | unit each |
| 1.9 | App lifecycle: `New`/`NewAPI`, profiles, `OnStart`/`OnStop`, `Run` with command dispatch (`server`, `routes`), signal handling, graceful shutdown, readiness, `/up` health check | root | unit + process-level shutdown test |
| 1.10 | Test that **`NewAPI` constructs no view/session/asset components** (assert through an internal construction counter), plus a `go list -deps` check that an API-only example doesn't link `view` | root | unit + CI script |
| 1.11 | `gailstest` (HTTP part): `New`, request builders, `AssertStatus`/`AssertJSON`/`AssertHeader` | `gailstest` | used by all tests above |
| 1.12 | Example `examples/todo-api`: in-memory store, `Resources`, validation, errors, pagination helper, tests | examples | integration |
| 1.13 | Benchmarks: router lookup (static/param/deep), full request through default stack vs bare `net/http` handler (ns/op, allocs/op). No throughput claims yet. | `bench/` | — |

Out of Phase 1: DB, CLI generators, views. `Context.Render` doesn't exist yet. It arrives with the view layer in Phase 4, instead of being stubbed now.

**Phase 1 outcome:**
- All 13 items are implemented.
- `scripts/check.sh` passes gofmt, vet, staticcheck, `go test -race`, and depcheck.
- `govulncheck` is clean once `go.mod` pins `toolchain go1.26.11`. The machine's go1.26.4 had standard-library advisories, and Go downloads the pinned toolchain automatically (`GOTOOLCHAIN=auto`).
- Benchmarks are in `bench/results/2026-12-02-phase1.md`.

**Deviations from the plan above:**
- 1.10 has nothing to construct yet in full-stack mode beyond CSRF protection, browser headers, and HTML error pages. The test asserts that those aren't installed by `NewAPI`, and depcheck asserts that the API example links no full-stack package.
- 1.13 benchmarks live in `bench/` inside the main module, since they need no third-party framework until the Phase 6 comparisons.
- `Group` takes a path prefix (`Group("/admin", fn)`, `""` for none), matching the brief's example.

## Phase 2: Database and ORM → CRUD on Postgres ✅ (2026-12-02)

The ORM slices are listed in [orm.md §10](orm.md#10-delivery-slices-phase-2). Plus: `migrate` engine + DDL builder + locking + `db:*` commands inside the app binary, `orm.Attach` lifecycle wiring, `gailstest.DB` transaction-per-test, and model validation. **Deliverable:** `examples/blog-api` (users, posts, comments, tags; pagination/filtering; no auth yet).

**Phase 2 outcome:**
- All seven ORM slices, the `migrate` package with the ten `db:*` commands, `gailstest.DB`, and `examples/blog-api` are implemented.
- Tests run against PostgreSQL 18: ORM, migrations (including two migrators racing and a failing migration), generated code (golden file plus a runtime agreement test), and the blog API end to end. The blog API was also smoke-tested as a binary: create → migrate → seed → serve → shutdown → drop.
- `scripts/check.sh` now requires `GAILS_TEST_DATABASE_URL`, checks that generated code is current, and passes, with govulncheck clean.
- Benchmarks are in `bench/results/2026-12-02-phase2.md`. With generated scanners, a 100-row scan matches hand-written `database/sql`.

**Deviations from the plan above:**
- No `orm.Attach`. Apps register `app.Hook(gails.Hook{Name: "database", OnStart: db.Ping, OnStop: db.Shutdown})`, so `orm` doesn't import `gails`. orm.md §11 lists every API change from the draft.
- `gails generate models [-check]` and a minimal `cmd/gails` arrived here (Phase 3 planned the CLI), because the example and the gate need the generated code. Migrations are listed by hand until the Phase 3 registry generator.
- Phase 1 fix: `Context` is no longer pooled (ADR-0004 amendment). The blog API's `-race` tests caught `database/sql` reading a recycled Context after the handler returned.
- Added beyond the plan: `db:schema:dump`; `orm.DB.BeginForTest`, so a write a test makes fail on purpose doesn't abort the test transaction (Rails' behavior); and timestamps scanned as UTC regardless of the server's zone.
- The migration lock polls `pg_try_advisory_lock` instead of blocking (ADR-0010 amendment): blocking deadlocked with `CREATE INDEX CONCURRENTLY`.

## Phase 3: CLI and generators → Rails workflow

`cmd/gails`: `new [--api]`, `generate` (model, migration, controller, resource, scaffold), `--check`, AST-based route insertion, proxying, `server` dev loop with rebuild/restart, `routes`, `runner`, `dbconsole`, `test`. Golden-file tests for every generator, plus an end-to-end test: `gails new` → `g scaffold` → `go test ./...` passes in the generated app. **Deliverable:** `gails new myapi --api && cd myapi && gails server` works.

## Phase 4: Full-stack → server-rendered app

`view` (layouts, partials, helpers, embed.FS + dev reload, boot-time compile, `views:check`), `session` (AES-GCM cookie store, DB store, rotation), flash, CSRF (`CrossOriginProtection` + form tokens), `form` helpers with field-error rendering, `asset` (fingerprint, `asset_path`, importmap, immutable caching headers), multipart uploads with limits and content sniffing, and HTML error pages. **Deliverable:** `examples/blog` (Application B).

## Phase 5: Advanced → production-capable

`auth` (argon2id, session auth, token auth, optional JWT with refresh rotation, reset/verify flows, lockout), `authz` (policies + RBAC), `jobs` (API, Postgres adapter, retries/backoff/scheduling/uniqueness/dead letter, graceful drain; River evaluation ADR first), `cache` (memory LRU + redis, `Fetch[T]`, namespaces, stats), `mail`, `storage` (disk, S3-compatible), `websocket`, encrypted credentials, OpenAPI generation from typed handlers. **Deliverable:** finish Application A with auth, and build Application C (SaaS: tenancy, roles, jobs, cache, audit log, versioned API).

## Phase 6: Production readiness

Comparative benchmarks (API mode, full-stack mode, bare `net/http`, chi or echo equivalent) with a published methodology. pprof profiling passes. Prometheus metrics endpoint, OTel example. A security review (gosec, govulncheck in CI, fuzzing of binders and router, CSP review). Deployment examples (Docker distroless, systemd, Fly/Render). A doc site. API freeze review toward `v1`.

## Sequencing rationale

- The router and Context come first because every other layer's tests run through them.
- The ORM comes before the generators because the generators emit ORM code. Writing generators against an unstable API means rewriting their templates.
- Full-stack comes after the CLI because scaffolds for HTML need the view conventions, and the API path (`--api`) is complete without them.
