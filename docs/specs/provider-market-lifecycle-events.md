# Provider lifecycle event contract

**Maintainer acceptance (2026-12-31):** The canonical event schema/validator CI contract (AN-001) was accepted after PR #1050; the provider lifecycle producer merged in PR #1054 at `09cada3a10c9a0f7ee7ff26fa9164729ae83b9b2` from exact head `5f42c164d789ee134d5410a24608d830fe15aa69`. Exact-head CI #51675596111, Security #51675596239 and Commit Identity #51675596294 passed. The producer emits transactionally per explicit provider-market membership with persisted traffic classification; NULL remains unavailable and never defaults to production. External sink activation #626 remains a separate adopter-owned, default-off gate.

Issue: #947  
Consumer: Analytics #297  
Migration: `076_provider_lifecycle_traffic_class.sql`

## Authoritative traffic classification

`markets` is a platform-owned global configuration object. Its `traffic_class` is therefore the source of truth for provider-supply event classification:

- `production`
- `demo`
- `test`

Migration 076 adds the nullable column without backfilling existing markets. NULL is deliberately unavailable, never production. New market configurations must supply an explicit class; `SaveMarket` rejects a new market without one and never defaults to production. Existing NULL rows remain unclassified until a platform operator with `market:configure` authority uses `PUT /v1/platform/markets/{market_code}/traffic-class`; the matching GET returns `traffic_class: null` until then. A tenant operator, professional, or client cannot set or read this global classification. Once a market receives a non-NULL class, reclassification is rejected; create a separately governed market code when a different traffic class is required. This prevents historical production facts from silently changing classification.

The append-only `market_traffic_class_audit` records actor, previous class, new class and time. Initial classification also emits the current verified/active state for existing active provider-market memberships in the same transaction, so already-verified providers are not omitted from the event stream.

## Lifecycle semantics

Provider verification and the provider profile's global active flag are global facts. Analytics facts are emitted separately for each active, explicit `provider_market_memberships` row. Tenant and market remain separate dimensions.

| Transition | Per-market event |
|---|---|
| Global verification changes false → true | `provider.verified`; then `provider.activated` if the profile is globally active |
| Global profile active changes false → true | `provider.activated`, only if verified |
| Global profile active changes true → false | `provider.deactivated`, only if verified |
| New market membership for a verified provider | `provider.verified`; then `provider.activated` if globally active |
| Existing inactive market membership reactivated | `provider.activated` only if verified and globally active; verification is not fabricated again |
| Market membership deactivated | `provider.deactivated` for that market only, if verified |
| Verification revoked | `provider.revoked` for each active membership |

Repeated idempotent writes emit no duplicate transition event. Revocation clears the verification fact but does not mutate the provider's global active flag; the analytics reducer treats revocation as both unverified and inactive until a later verification/activation sequence.

## Event envelope and privacy

- Event types: `provider.verified`, `provider.activated`, `provider.deactivated`, `provider.revoked`.
- Aggregate: `provider`; aggregate ID and `data.provider_id` are the persisted provider profile ID.
- `tenant_id` comes from the persisted provider profile.
- `metadata.market_code` comes only from the active provider-market membership.
- `metadata.traffic_class` comes only from the persisted market configuration.
- Data contains only `provider_id`; no name, phone, address, service area, verification evidence or other personal data is emitted.
- State mutation, membership audit and outbox append share one database transaction. An outbox failure rolls the state transition back.
- Missing traffic classification or market codes outside the Analytics two-letter market contract produce no provider-supply event; no class is inferred.
- Existing outbox and Analytics event-fact/event-time schemas are reused. No parallel projection store or external sink is required for internal software completion.

## Verification boundary

PostgreSQL tests cover explicit classification authorization, immutable classification, append-only audit, per-market tenant metadata, verified/activated/deactivated/revoked transitions, market membership reactivation, duplicate transition suppression and transaction rollback. These tests prove internal event production, not external consumer compatibility or production delivery.
