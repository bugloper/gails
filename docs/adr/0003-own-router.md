# ADR-0003: Own trie router instead of ServeMux

- Status: Accepted · Date: 2026-12-02

## Context
Since Go 1.22, `ServeMux` supports methods and `{wildcards}`. It doesn't support named routes, reverse URL generation, route introspection, or constraints that fall through to the next candidate. It also can't report which pattern matched, along with its metadata, in a way a framework can use.

## Decision
Implement a segment trie. Lookup priority is static > constrained param > param > catch-all. It supports `{name}`, `{name:int|uuid|<regex>}`, and `{name...}`. It returns 405 with an `Allow` header, handles HEAD automatically and OPTIONS when CORS is off, and cleans paths with ServeMux-compatible semantics and a redirect. Params live in a fixed-size array on the pooled Context, so there are no per-request maps. The router freezes at `Run`, and registration after that panics.

## Consequences
- We own correctness and security. Mitigation: port ServeMux's path-cleaning tests, fuzz the router, and benchmark it.
- Route conflicts (two routes with the same shape) are detected at registration and panic at boot with both definitions named.

## Amendment (2026-12-02, Phase 2)
Params live in fixed-size arrays inside the per-request Context, which is no longer pooled (see the ADR-0004 amendment). A request costs one allocation for the Context and none in the router.
