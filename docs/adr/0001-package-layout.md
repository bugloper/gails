# ADR-0001: Root facade package plus capability packages

- Status: Accepted · Date: 2026-12-02

## Context
The brief proposed about 40 packages (`core/application`, `core/lifecycle`, `database/connection`, ...). In Go, a package is a unit of API and of compilation. Splitting closely related types across packages forces exported internals and import cycles.

## Decision
- The root package `gails` holds what every app touches: `App`, `Router`, `Context`, `HandlerFunc`, resources, and lifecycle.
- Each capability is one package (`orm`, `migrate`, `validate`, `view`, `session`, `jobs`, `cache`, ...), split further only when one becomes a real dependency problem.
- Shared mechanics with no stable API go under `internal/`.
- The root may import `middleware`, `problem`, `config`, `validate`, and the full-stack packages (`view`, `session`, `asset`). It must **not** import data or capability packages (`orm`, `migrate`, `jobs`, `cache`, `auth`). Apps wire those in.
- The import graph is enforced by a CI script.

## Consequences
- Users mostly import `gails` plus the few capabilities they use.
- An API binary links `view`/`session`/`asset` code but never constructs them (ADR-0006). Linking `html/template` costs binary size, not runtime.
- Alternative rejected: type aliases re-exported from a kernel package. That was only needed if middleware imported the root, and ADR-0002 avoids that.
