# ADR-0002: Middleware is `func(http.Handler) http.Handler`

- Status: Accepted · Date: 2026-12-02

## Context
Frameworks like Echo and Gin define their own middleware signature, which cuts them off from the net/http ecosystem (otelhttp, chi middleware, gorilla handlers). Our handlers return `error` (ADR-0004), which tempts us to make middleware return errors too.

## Decision
`type Middleware = func(http.Handler) http.Handler`, at app, group, and route level.
- Handler errors are resolved **at the leaf**: the router's adapter calls the handler, and if it returns an error, the app's error handler writes the response. Middleware sees only completed responses.
- Middleware that must reject a request writes a response with `problem.Write(w, r, err)`, which honors content negotiation, so rejections look identical to handler errors.
- Request-scoped values (request ID, logger, current user) travel in `context.Context` through typed accessors (`middleware.RequestIDFrom(ctx)`), never string keys.

## Consequences
- Any standard middleware works unchanged, and ours works in plain net/http apps.
- Middleware can't intercept a handler's `error` value before it's rendered. Error observation goes through `App.OnError` hooks instead.
- There's one closure allocation per middleware at chain-build time. Chains are composed once when the router freezes, not per request.
