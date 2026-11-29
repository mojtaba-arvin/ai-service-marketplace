# Operator admin route ownership contract

Tracking: Issue #313 (ADMIN-002). This contract coordinates the initial shared admin route registry with downstream operator-console features.

## Ownership

- ADMIN-002 (#313) owns the initial Go registry in `apps/api/internal/marketplace/operator_admin_routes.go` and the initial client shell/navigation under `apps/admin/src/app/**`.
- Issue #232 owns serialized shared integration: migration numbering, permission allowlist/bootstrap changes, OpenAPI/JSON Schema publication, shared HTTP registration, and the single integration hook in `mvp_http.go`. ADMIN-002 must not write those shared paths until #232 records an explicit allocation.
- The admin client route registry in `apps/admin/src/app/routes.ts` controls navigation/rendering only. It is not the Go API registry and never grants access.
- Each downstream feature issue owns its handler, Store methods, domain policy, tests, and feature page under its assigned paths. It does not own another top-level router or a second dispatch hook.

## Downstream contribution contract

After #232 allocates the shared integration paths, downstream operator features contribute route descriptors to the one ADMIN-002 registry. A descriptor must have a stable route identifier, owning issue/module, HTTP method, exact path pattern, and handler. The registry is the only place that mounts operator-admin handlers into the shared mux.

- No downstream feature edits `mvp_http.go` to register its own routes.
- No feature creates a parallel operator mux, catch-all dispatcher, or duplicate path.
- Duplicate method/path registrations fail deterministically during construction; registration is immutable after startup.
- Route ordering and registration do not establish authorization. Every handler/Store operation derives the actor and tenant from the authenticated server context and enforces its own persisted grant in the same transaction as protected reads/writes.
- UI visibility, route presence, feature-flag values, and client-supplied tenant/actor fields are never authorization.
- Existing domain checks for identity, tenant isolation, finance, trust, and safety remain mandatory regardless of any flag.

## Integration sequence

1. #232 resolves the active migration-036 conflict and records the next migration allocation and exact shared file ownership.
2. #232 allocates the dedicated tenant-scoped feature-flag permission action and the single API/OpenAPI integration slice.
3. #313 implements the Go registry and one shared registration hook within that allocation, plus the tenant-scoped flag API/persistence.
4. Downstream features contribute descriptors and pages without editing the central dispatcher.
5. Exact-head tests cover duplicate registration, route reachability, authenticated actor derivation, missing/revoked grants, cross-tenant access, and transaction-bound protected operations.

This document is an ownership contract, not evidence that the Go registry, API integration, or feature acceptance is complete.
