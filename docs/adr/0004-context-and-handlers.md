# ADR-0004: `func(*gails.Context) error` handlers; Context implements context.Context

- Status: Proposed · Date: 2026-12-02

## Context
Returning errors from handlers removes the repeated "write error, return" pattern and centralizes error rendering. Spec examples pass the handler context straight into data calls (`Users.All(ctx)`).

## Decision
- `type HandlerFunc func(*Context) error`. Plain `http.Handler`s mount with `r.Handle(...)`.
- `*Context` implements `context.Context` by delegating to `Request().Context()`, so it can be passed to any `ctx` parameter.
- Context is small: request accessors, response helpers, logger, and request ID. Feature data (session, flash, current user, CSRF token) uses package-level typed accessors that take the Context, so Context doesn't depend on those packages.
- Contexts are pooled. Holding a `*Context` after the handler returns is a bug. Goroutines must use `c.Request().Context()` or `context.WithoutCancel`, and that's documented and caught by a `-race` test helper.
- Generic helpers are functions (`gails.Bind[T](c)`), because methods can't take type parameters.

## Consequences
- Controllers are testable without a server: `gailstest` builds a Context from an `httptest` request.
- Pooling adds a misuse risk. We can drop it if benchmarks show no gain.
