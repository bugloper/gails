# ADR-0006: API-only and full-stack are initialization profiles of one App

- Status: Accepted · Date: 2026-12-02

## Decision
`gails.New` and `gails.NewAPI` return the same `*App`. The profile decides which components are **constructed**, which default middleware is installed, and how errors are rendered. In API mode, view, session, CSRF, and asset components are never constructed. `Options` can enable them individually (`WithSessions`, `WithViews`). Calling a disabled feature (`c.Render`) returns a descriptive error instead of panicking.

## Consequences
- One codebase and one test matrix, with shared routing, controllers, middleware, validation, and ORM.
- A test asserts non-construction (`NewAPI` → zero component constructors invoked).
- Rejected: separate `gails/api` and `gails/web` frameworks (duplicated surface), and build tags (invisible, and hostile to tooling).

## Amendment (2026-12-02, Phase 1)
Until Phase 4 adds views, sessions and assets, the full-stack-only components are cross-origin request protection (stdlib `http.CrossOriginProtection`), the browser security-header set, and HTML error pages. `TestProfiles` asserts an API app installs none of them, and `scripts/depcheck.sh` asserts the API example links no full-stack package. The options that opt individual components in (`WithSessions`, `WithViews`) arrive with those components.
