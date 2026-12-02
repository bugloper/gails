# ADR-0005: Controllers are plain structs; resources discover actions by interface

- Status: Accepted · Date: 2026-12-02

## Decision
- A controller is any value with action methods. There's no required base type. Dependencies are struct fields, injected from a generated `controllers.New(...)`. There are no global singletons.
- `r.Resources("posts", ctrl)` type-asserts `ctrl` against single-method interfaces (`Indexer`, `Shower`, `Newer`, `Creator`, `Editor`, `Updater`, `Destroyer`) and registers the Rails route set for what's implemented. There's no reflection, and the method set is checked by the compiler.
- Rails-style filters (`before_action`) are group or route middleware. Per-action middleware: `r.Resources("posts", c, gails.Middleware(auth.Require), gails.Only("create"))`.

## Consequences
- Misspelled action names (`Destory`) silently fail to register. Mitigation: `Resources` panics if *zero* actions match, `gails routes` shows what's registered, and the generators emit compile-time assertions (`var _ gails.Destroyer = PostsController{}`).

## Amendment (2026-12-02, Phase 1)
The resource middleware option is `gails.With(mws...)`, not `gails.Middleware(...)`: `gails.Middleware` is the middleware type alias. `With` applies to every route the resource registers. Resource handlers are listed under the controller's type name (`controllers.PostsController.Index`) by `routes`.
