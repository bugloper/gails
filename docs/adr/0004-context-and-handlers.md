# ADR-0004: `func(*gails.Context) error` handlers; Context implements context.Context

- Status: Accepted · Date: 2026-12-02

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

## Amendment (2026-12-02, Phase 2)
Contexts are **no longer pooled**. Passing `c` as the `ctx` of a database call, which is the intended use, is enough to break pooling: `database/sql` keeps the context in a goroutine (`Rows.awaitDone`) that calls `ctx.Err()` after the rows close, which can be after the handler returns. With pooling, that read raced with the next request's reset of the same Context (caught by `-race` in `examples/blog-api`). No API can tell when every holder of a context is done with it, so the "don't keep a `*Context`" rule couldn't be followed. The cost is one 416-byte allocation per request, about 40 ns: the routing microbenchmarks went from 142 to about 183 ns/op (static route), and the full API stack from 24 to 25 allocs/op, with the time change inside run-to-run noise (bench/results/2026-12-02-phase2.md). Route params still live in fixed arrays inside the Context, so routing adds no allocations beyond it.
