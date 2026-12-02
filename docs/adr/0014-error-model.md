# ADR-0014: Errors render as RFC 9457 problem details

- Status: Proposed · Date: 2026-12-02

## Decision
- `problem.Error{Status, Title, Detail, Type, Fields map[string][]FieldError, Extensions}` implements `error`.
- The central handler maps: `*problem.Error` → as-is. `validate.Errors` → 422 with `errors` fields. `orm.ErrNotFound` → 404. `orm.ErrStaleObject` → 409. `*orm.UniqueViolation` → 422. `context.DeadlineExceeded` → 503. `http.MaxBytesError` → 413. Anything else → 500 with a generic title, logged with stack and request ID.
- Content negotiation: `application/problem+json` by default. In the full-stack profile, HTML requests get `public/<status>.html` or the error template.
- Responses always include `request_id`. Internal error text never reaches clients in production. In development, the 500 body includes it.

## Consequences
One consistent error shape across handlers, middleware rejections, and binding failures, and standard tooling understands it.
