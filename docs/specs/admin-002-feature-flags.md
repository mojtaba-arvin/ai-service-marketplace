# ADMIN-002 — tenant-scoped market feature flags

Tracking: [Issue #313](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/313)

Status: design contract. The initial client admin shell and navigation registry are on main via PR #435; module-private feature-flag domain logic is tracked in PR #437. No persisted flag API, migration, Go operator route registry, or flag-management UI is complete. Keep `ADMIN-002.passes=false` until exact-head tests and CI/security evidence are reviewed and a maintainer completes the acceptance review.

## Existing contracts and ownership

Existing market configuration remains authoritative in `markets.go`, migrations 007/026, and its `market_config_audit` history. It validates market code, locale, currency, timezone, serializes writes, and authorizes `market:configure` against the platform tenant. Do not duplicate or modify that lifecycle.

The persisted operator authorization model in `operator_permissions.go` is the authorization foundation. `authorizeOperatorTx` requires an operator membership and active persisted grant under the same transaction. ADMIN-002 must add a dedicated allowlisted action for flag management; it must not reuse platform-scoped `market:configure` or infer authority from role alone.

The initial React admin shell and client navigation registry are now present on main via PR #435. They do not constitute the Go operator API route registry. Operator HTTP dispatch still lives in `mvp_http.go`; the separate Go registry and single integration hook remain pending #232 allocation. #313 owns their initial creation, but shared route integration is gated on #232. Do not create a parallel router or duplicate dispatch.

## Scope and tenant isolation

Every flag configuration and audit record is tenant-owned. A tenant's global default means that tenant's default, never a platform-wide value shared across tenants. Market and category overrides are always resolved inside the authenticated tenant boundary.

Target hierarchy:
1. Tenant default for a flag key.
2. Tenant + market override.
3. Tenant + market + category override.

The most specific configured value wins. Missing values inherit from the next less-specific level. No cross-tenant fallback or lookup is permitted. The API derives tenant and actor identity exclusively from the authenticated server-side `Actor`; request bodies cannot select or override tenant or actor.

Market and category identifiers are validated against authoritative existing records. Unknown/disabled markets, unavailable categories, category/market mismatches, and disabled parent targets fail closed. A child override cannot reactivate a disabled market or category.

## Closed vocabulary and typed values

Version 1 accepts boolean values only. Arbitrary JSON, strings, numbers, expressions, and caller-defined keys are rejected.

The implementation must use a compile-time, closed registry. Each key declares its owning capability, immutable value type, validation rule, supported target dimensions, safe default, and operational description. Unknown keys and invalid values are rejected on both write and read boundaries. Registry additions require an explicit code change, owning-feature decision, and tests; an operator cannot create a capability by submitting a new key.

A flag is an availability/rollout control only. Setting it true never grants identity, tenant, operator, finance, trust, safety, or data access. Every protected operation independently enforces authentication, tenant isolation, membership, persisted grants, and its existing domain policy. No flag can weaken these controls or bypass financial invariants, verification, consent, or safety requirements.

The initial key inventory must be approved by capability owners before implementation. This proposal deliberately does not invent feature keys or silently make existing capabilities conditional.

## Resolution contract

Resolution returns the effective boolean and a machine-readable explanation: key, tenant scope, selected target, selected override level, source record/version, and whether the value is inherited or explicit. It must not disclose unrelated tenant or operator data.

Precedence is deterministic: category override, then market override, then tenant default. If no configured value exists, use the key registry's explicit safe default. Missing or invalid registry metadata is a closed failure, not an implicit enable.

A category override requires a valid enabled market and a category available for that market. Disabled market/category state dominates all overrides.

## Authorization, transactions, and audit

Use the existing persisted operator-grant model with a dedicated feature-flag configuration action. Membership and active grant are checked in the same database transaction as the protected write. A grant revocation racing a write must serialize so the operation is either authorized before revocation or denied after it. Never authorize from UI state, role alone, or a request-supplied tenant.

Each mutation requires a bounded non-empty reason and an expected configuration version. Serialize writes per tenant/key/target. A stale expected version returns a conflict and never silently overwrites a concurrent update. A successful write increments the relevant version and appends an immutable audit event in the same transaction. Audit failure rolls back the configuration write.

Audit records include tenant, actor identity, action, flag key, target scope, reason, before/after state, previous/new version, and timestamp. Audit history is append-only at the database boundary; application paths expose no update/delete operation. Audit reads are tenant-scoped and require the appropriate persisted operator grant.

## Consistency and failure behavior

Version 1 uses direct database reads and introduces no cache. A successful committed write is visible to subsequent reads under normal database transaction visibility; one resolution request observes a consistent database snapshot. Any future cache requires a separate decision specifying a numeric maximum-staleness bound, monotonic version handling, deterministic invalidation, restart behavior, and stale-read tests.

Unknown keys, malformed values, invalid target combinations, stale versions, unavailable markets/categories, missing/revoked grants, tenant mismatch, and audit failures fail closed. Errors do not reveal whether a foreign tenant's target exists.

## Admin UI and API boundary

The admin console is a convenience, never an authorization boundary. Display key/description, effective value, target scope, inheritance source, configuration version, and bounded audit history. Mutations require an explicit reason and expected version. A conflict refreshes current state and requires an intentional retry; it never auto-overwrites.

Missing/error API responses must never default to enabled. Loading, unavailable, unauthorized, stale, and server-error states are distinct and non-permissive. OpenAPI must describe the closed key/value contract, target scope, version precondition, effective-value explanation, and audit history.

## Verification required before acceptance

- Closed-key and boolean-value validation, including unknown-key and malformed-target rejection.
- Precedence and effective-source explanation for all three levels.
- Tenant isolation for defaults, overrides, writes, reads, and audit history.
- Market/category validity and disabled-parent fail-closed behavior.
- Missing/revoked grant denial and revocation-vs-write transaction race.
- Stale-version conflict and concurrent update serialization.
- Atomic configuration + audit commit/rollback and database-enforced audit immutability.
- No flag can bypass authentication, tenant isolation, persisted grants, finance, trust, or safety checks.
- UI never treats missing/error state as enabled; conflict handling does not overwrite.
- Exact-head CI, PostgreSQL integration tests, security checks, and documented consistency behavior.

## Shared operator route ownership contract

- ADMIN-002 (#313) owns the initial Go operator route registry in `operator_admin_routes.go`. The single registration hook in `mvp_http.go`, shared permission allowlist, migration and OpenAPI integration remain gated on #232's explicit path allocation.
- Once allocated, downstream feature modules contribute route descriptors to the one registry. Each descriptor has a stable route ID, owning issue/module, HTTP method, exact path pattern, and handler.
- The registry mounts handlers once during startup. Duplicate method/path registrations fail deterministically; the registry is immutable after construction.
- Downstream features must not create another operator mux, catch-all dispatcher, or direct `mvp_http.go` registration. They own their handlers, Store methods, domain policy and tests.
- Route registration is dispatch only, never authorization. Each protected handler derives actor and tenant from authenticated server context and enforces the dedicated persisted grant in the same transaction as the protected operation.
- UI visibility, client-side navigation, feature-flag values and route presence never grant access. Existing identity, tenant, finance, trust and safety checks remain mandatory regardless of flags.
- `apps/admin/src/app/routes.ts` is client navigation only; it is not the Go API registry or an authorization boundary.

## Integration prerequisites

- Reuse existing market APIs and migrations 007/026; do not edit `markets.go` or those migrations.
- Do not guess or allocate a migration number. Mainline currently contains migrations 001–035; migration/OpenAPI ownership is serialized through #232.
- Do not edit shared migration, OpenAPI, shared contract, or `mvp_http.go` route integration paths until #232 resolves the active shared-path ownership collision and explicitly allocates this integration slice.
- ADMIN-001 hardening in #312 is merged through PR #389; preserve its transaction-bound authorization behavior when wiring the shared operator route registry after #232 allocates the integration slice.
- Keep module-private design work separate from shared integration. No change to `feature_list.json` acceptance fields is authorized by this specification.
