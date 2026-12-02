# Architectural Decision Records

| ADR | Title | Status |
|---|---|---|
| [0001](0001-package-layout.md) | Root facade package plus capability packages | Accepted |
| [0002](0002-standard-middleware.md) | Middleware is `func(http.Handler) http.Handler` | Accepted |
| [0003](0003-own-router.md) | Own trie router instead of ServeMux | Accepted |
| [0004](0004-context-and-handlers.md) | `func(*gails.Context) error` handlers; Context implements context.Context | Accepted |
| [0005](0005-controllers-and-resources.md) | Controllers are plain structs; resources discover actions by interface | Accepted |
| [0006](0006-application-profiles.md) | API-only and full-stack are initialization profiles of one App | Accepted |
| [0007](0007-configuration.md) | Typed Go configuration and env vars; no TOML | Accepted |
| [0008](0008-database-sql-pgx.md) | database/sql with the pgx v5 stdlib driver | Accepted |
| [0009](0009-orm-type-safety.md) | ORM type safety through generics, cached metadata, and optional codegen | Accepted |
| [0010](0010-migrations.md) | Own migration engine, Go DSL plus raw SQL | Accepted |
| [0011](0011-discovery-by-codegen.md) | Convention discovery happens at generate time, not at runtime | Accepted |
| [0012](0012-dependency-policy.md) | Dependency policy | Accepted |
| [0013](0013-cli.md) | Two binaries (gails CLI + app binary) and stdlib flag | Accepted |
| [0014](0014-error-model.md) | Errors render as RFC 9457 problem details | Accepted |

Format: Context → Decision → Consequences (→ Rejected alternatives). An ADR becomes **Accepted** once it's reviewed. Later changes supersede it with a new ADR and don't edit the original.
