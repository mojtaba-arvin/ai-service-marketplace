# Dispatch capacity controls

## Operator contract

The operator endpoints are `GET /v1/operator/dispatch/capacity` (list up to 100 scopes in the authenticated tenant, optionally filtered by `market_code`) and `POST /v1/operator/dispatch/capacity` (create or version-update one exact service scope). The mutation accepts an explicit time interval:

- `market_code`, `category_id`, `region_code`, `city_code`, and `area_code`
- `open` (required boolean; omitted values are rejected)
- RFC 3339 `effective_from` and `effective_until` timestamps
- a non-empty audit `reason` (maximum 500 characters)
- `expected_version` (zero for creation, current version for replacement)

The tenant and actor identity are derived from the authenticated session. A caller cannot choose a tenant. The operation requires an active same-tenant operator membership and the separate persisted `dispatch:capacity:manage` grant; operator role or `order:assign` alone is not sufficient.

A scope is keyed by tenant, market, category, region, city, area and effective start. Replacing a scope uses optimistic version checking. The scope change and its append-only audit event commit in one transaction. The database rejects update, delete and truncate attempts against audit rows.

## Dispatch enforcement

A matching closed scope blocks a candidate query whenever its effective interval overlaps the requested service interval. Candidate discovery and offer creation both re-check the gate. The mutation path and dispatch reads acquire the same transaction-scoped advisory lock for the exact tenant/service-region key: a close operation therefore serializes against an in-flight candidate/offer transaction rather than racing after a stale pre-check.

An open or absent matching scope does not create a capacity guarantee; provider skill, market membership, service area, availability, booking, order state and the existing dispatch authorization checks still apply. The control is an additional hard gate, not a substitute for existing eligibility. Before migration 080 is installed, dispatch checks detect the absent schema and preserve legacy dispatch behavior; the operator capacity API returns 503 until the schema is installed. Once the migration exists, any matching closed scope blocks dispatch.

## Forecast availability

No forecast is published by this slice. Forecasts remain unavailable until the canonical Analytics event/projection source and its coverage/freshness contract are approved and implemented. The capacity service does not query operational tables to synthesize historical demand or supply, and forecast output cannot mutate market, provider, ranking or order state.

## Migration sequencing

The schema draft is held at `apps/api/internal/marketplace/testdata/dispatch_capacity_controls.sql` so isolated PostgreSQL tests can exercise the exact DDL without placing an unregistered file in `apps/api/migrations`. The production migration file `080_dispatch_capacity_controls.sql` and migration-runner registration are intentionally deferred until migrations 076–079 are merged in sequence (#297 → #966 → #306 → #245). The draft SQL will be moved into the migration directory and registered as 080 only after #245/079 merges; no test invariant is weakened.
