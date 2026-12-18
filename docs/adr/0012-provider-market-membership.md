# ADR 0012 — Explicit provider-market membership

- Status: Accepted
- Date: 2026-12-18
- Owners: Marketplace / Professional Workspace

## Context

Provider profiles persist an identity and tenant, while market configuration is global. Provider service-area rows contain geographic tuples and a provider can have more than one service area. Therefore a service-area row cannot serve as the authoritative provider-market association, and a tenant identifier is not a market identifier. Service-area management (#910) and provider-supply analytics (#297) require a stable, explicit provider-market relation.

## Decision

1. Persist provider-market membership in `provider_market_memberships`, keyed by provider profile and configured market. A professional may explicitly enroll in multiple enabled markets.
2. Derive provider and tenant from the authenticated professional membership and persisted provider profile. Never accept provider ID, tenant ID, or owner identity as authorization input.
3. Validate enrollment against the persisted enabled `markets` configuration. A market code is an explicit resource selector, not an authorization identity.
4. Use idempotent PUT/DELETE semantics and a monotonically increasing version. An active deactivation requires the current `If-Match` ETag; repeated deactivation of an already inactive membership is a no-op.
5. Write an actor-attributed audit event in the same transaction as each state transition. The audit is append-only at the database layer.
6. Do not backfill provider-market membership from historical service-area rows, tenant IDs, or deployment defaults.

## Consequences

- #910 must require an active provider-market membership before adding or updating service areas and must preserve the market association in future eligibility checks.
- #297 may consume provider-market membership as an explicit market dimension, while keeping tenant separate.
- Existing provider service-area rows remain unmapped until an authenticated professional explicitly enrolls in a market; no ownership or market is fabricated.
- A disabled market blocks new enrollment/reactivation but does not erase existing membership or audit history.
