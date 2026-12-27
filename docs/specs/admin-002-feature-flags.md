# ADMIN-002 — platform feature flags

Tracking: [Issue #313](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/313)

Status: implementation in progress on `work/issue-313-execution` (canonical issue execution ref; transferred from the prior feature-named branch without changing the implementation tree). Keep `ADMIN-002.passes=false` until exact-head CI, PostgreSQL integration, security checks and maintainer acceptance review are complete. This specification records the maintainer-directed safe-flag contract added to Issue #313 on 2026-12-25 and supersedes the earlier tenant-owned proposal below.

## Scope and target hierarchy

ADMIN-002 provides platform-owned availability controls for optional marketplace features and read models. The authenticated operator session is in the `platform` tenant; that server-derived tenant is the only configuration tenant. The request body and query string cannot select a tenant or actor. These are platform rollout settings, not customer-tenant-specific policy overrides.

Target hierarchy, most specific first:

1. Platform + market + category override.
2. Platform + market override.
3. Platform default.
4. The registry's explicit safe default, which is disabled for every version-one key.

A category override requires an enabled market, an enabled category, and a visible `market_category_visibility` row for that market/category pair. A disabled market or unavailable category dominates every override; child configuration cannot reactivate a disabled parent. Unknown markets, categories, or market/category combinations fail closed.

The existing market lifecycle remains authoritative in `markets.go`, migrations 007/026 and `market_config_audit`. Do not duplicate or modify that lifecycle.

## Closed boolean inventory

Version one accepts boolean values only. Arbitrary JSON, strings, numbers, expressions and caller-defined keys are rejected. The compile-time registry is closed and contains exactly these maintainer-approved keys:

| Key | Owner | Safe default | Purpose |
|---|---|---:|---|
| `catalog.featured_content` | catalog | false | Featured catalog content |
| `dispatch.customer_choice` | dispatch | false | Customer choice among eligible dispatch offers |
| `growth.recurring_services` | growth | false | Recurring service scheduling |
| `growth.referral_attribution` | growth | false | Referral attribution and reward eligibility |
| `analytics.provider_supply` | analytics | false | Provider-supply analytics read models |

The key inventory and boolean-only contract were selected by the maintainer in Issue #313's 2026-12-25 addendum. The code registry records that approval reference. New keys require a separate code change and tests; database rows and API requests cannot extend the registry.

A flag is an availability/rollout control only. Setting it true never grants identity, tenant, operator, finance, trust, safety or data access. Every protected operation independently enforces authentication, membership, persisted grants and its existing domain policy. No flag weakens financial invariants, verification, consent or safety requirements.

## Authorization and transaction boundary

The existing persisted platform `market:configure` grant is the authorization mechanism for ADMIN-002, as explicitly directed by the maintainer in Issue #313. Do not create a second grant vocabulary for this slice. The actor and platform tenant are derived exclusively from the authenticated server-side operator session.

Membership and the active `market:configure` grant are checked in the same database transaction as every protected write. A grant revocation racing a write must serialize so the operation is either authorized before revocation or denied after it. UI visibility, client navigation, route presence and feature-flag values never grant access.

## Versioning, audit and consistency

Each mutation requires a bounded non-empty reason and an expected configuration version. Writes serialize per platform/key/target. A stale expected version returns a conflict and never silently overwrites a concurrent update.

A successful write increments the target version and appends an immutable audit event in the same transaction. Audit failure rolls back the setting write. The database enforces setting-version progression, one audit event per committed version, and append-only audit history; application paths expose no update/delete operation.

Audit records include platform tenant, actor identity, key, target scope, reason, before/after state, previous/new version and timestamp. Audit reads are platform-scoped and require the same persisted grant.

Version one uses direct database reads and introduces no cache. A successful committed write is visible to subsequent reads under normal database transaction visibility; one resolution request observes a consistent database snapshot. Any future cache requires a separate decision specifying a numeric maximum-staleness bound, monotonic version handling, deterministic invalidation, restart behavior and stale-read tests.

## API and admin UI

- `GET /v1/operator/feature-flags?market_code=…&category_id=…` returns the closed inventory, effective value, selected source, target override value/version and inheritance state.
- `POST /v1/operator/feature-flags` creates or updates a setting using `key`, optional `market_code`/`category_id`, boolean `value`, `expected_version` and mandatory `reason`.
- `GET /v1/operator/feature-flags/audit?key=…&market_code=…&category_id=…` returns bounded append-only history for the selected target and its inherited scopes.

No endpoint accepts `tenant_id` or `actor_id`. OpenAPI documents the closed key/value contract, target scope, version precondition, effective-value explanation and audit history.

The existing React admin shell and `/feature-flags` navigation entry are extended rather than recreated. The page displays current effective value, target scope, source/version, the value being written and audit history. Loading, unavailable, unauthorized, stale and server-error states are distinct and non-permissive. A conflict refreshes current state and requires an intentional retry; it never auto-overwrites.

## Shared route and migration ownership

- Issue #312's transaction-bound authorization hardening is merged through PR #389 and remains a prerequisite.
- The coordinator record #232 allocates migration 086, `apps/api/cmd/migrate/main.go`, the OpenAPI contract and the single `mvp_http.go` integration hook to Issue #313.
- ADMIN-002 owns the initial Go operator route registry in `operator_admin_routes.go`. The registry is dispatch only, never authorization. It is immutable after construction; duplicate method/path registrations fail deterministically.
- Downstream modules contribute descriptors to this one registry. They must not create another operator mux, catch-all dispatcher or direct `mvp_http.go` registration.
- Reuse market migrations 007/026. Do not modify `markets.go` or those migrations.
- Migration 086 is reserved for this feature-flag schema. Later work must re-read the live migration registry and coordinator allocation before choosing a number.
- `apps/admin/src/app/routes.ts` is client navigation only; it is not the Go API registry or an authorization boundary.

## Verification required before acceptance

- Exactly the five approved keys are registered; unknown keys and non-boolean values fail closed.
- Category > market > platform default > disabled registry fallback is deterministic and reports its source/version.
- Disabled market, disabled category and invisible market/category pairs reject reads/writes; market overrides do not leak to another market.
- Missing/revoked platform grant denies access; authorization and write share one transaction.
- Stale versions conflict; concurrent updates serialize and exactly one stale-version writer succeeds.
- Setting and audit commit/rollback atomically; database triggers reject audit UPDATE/DELETE/TRUNCATE and unaudited setting versions.
- No flag bypasses authentication, membership, persisted grants, finance, trust or safety checks.
- UI never treats missing/error state as enabled; conflict handling does not overwrite.
- Exact-head CI, PostgreSQL integration tests, security checks and admin UI build pass.
- No `feature_list.json` acceptance field is changed by this implementation.
