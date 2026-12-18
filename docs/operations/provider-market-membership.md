# Provider-market membership operations

## Purpose

Provider-market membership is the explicit association between an authenticated professional's persisted provider profile and an enabled configured market. It is separate from the tenant and from individual service-area rows. Never reconstruct this association from `provider_service_areas`, a country/service-area tuple, tenant ID, or a deployment default.

## API

- `GET /v1/professional/markets`: list the caller's memberships, including inactive rows and the current market-enabled flag.
- `PUT /v1/professional/markets/{market_code}`: enroll or reactivate the caller's provider profile in an enabled market. Repeating an active enrollment is idempotent.
- `DELETE /v1/professional/markets/{market_code}`: deactivate the caller's membership. Active changes require the current `If-Match` version. Repeating DELETE for an already inactive membership is a no-op.

The API derives provider identity and tenant from the authenticated professional membership and persisted profile. No client-supplied provider ID, tenant ID, or owner identity is accepted. Responses use `Cache-Control: private, no-store`; cookie-authenticated mutations are protected by the shared CSRF middleware.

## Persistence and audit

Migration `072_provider_market_memberships.sql` creates `provider_market_memberships` and `provider_market_membership_audit`. Membership rows are unique by provider and market, versioned, and retain tenant ownership. The audit records actor identity, tenant, provider, market, old/new active state, version and timestamp in the same transaction. Audit UPDATE, DELETE and TRUNCATE are blocked by database triggers.

A disabled market prevents new enrollment and reactivation. Existing memberships remain visible with `market_enabled=false` so professionals can understand why the market is unavailable; they may still deactivate the membership.

## Operational boundaries

- No historical service-area rows are backfilled into provider-market memberships. Existing associations must be explicitly enrolled.
- #910 consumes this relation when creating or changing service areas and when enforcing future eligibility.
- #297 consumes this relation for market-aware provider analytics; it must not infer market from service-area rows.
- Membership deactivation does not rewrite orders, assignments, bookings, or historical audit records.
- Feature acceptance remains owned by the feature roadmap and is not changed by this API implementation.

## Migration rollout and recovery

Migration 072 is additive and the migration runner applies each file in its own transaction. It creates no historical memberships and does not rewrite service-area, order, booking, or assignment data. If any statement fails, the runner rolls back the complete migration transaction rather than leaving a partially applied schema.

The migration adds a narrow unique index on `provider_profiles(id, tenant_id)` to support the tenant-consistent foreign key. Index creation scans the existing provider-profile table and blocks writes for the duration of the index build/transaction. Check the production table size and rollout window before applying it; if that table has become large, split the index into a separately planned concurrent-index rollout rather than silently running a long write-blocking migration.

If the application release must be rolled back, roll back the API binary while retaining the membership and audit tables and their rows. Do not drop membership or audit history after enrollments exist. No destructive down migration is provided; any future data removal requires an explicit retention/export decision.
