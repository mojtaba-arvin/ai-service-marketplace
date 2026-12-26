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

A matching closed scope blocks a candidate query whenever its effective interval overlaps the requested service interval. Candidate discovery and offer creation both re-check the gate. Dispatch reads acquire a shared transaction-scoped advisory lock; capacity mutations acquire the matching exclusive lock. This allows concurrent dispatch readers while a close operation waits for in-flight candidate/offer transactions rather than racing after a stale pre-check.

An open or absent matching scope does not create a capacity guarantee; provider skill, market membership, service area, availability, booking, order state and the existing dispatch authorization checks still apply. The control is an additional hard gate, not a substitute for existing eligibility. Before migration 080 is installed, dispatch checks detect the absent schema and preserve legacy dispatch behavior; the operator capacity API returns 503 until the schema is installed. Once the migration exists, any matching closed scope blocks dispatch.

## Forecast availability

No forecast is published by this capacity-control slice. The read-only forecast consumer is tracked separately in #1063 and depends on Analytics regional supply projection #1059. It must not query operational tables to synthesize historical demand or supply, and forecast output cannot mutate market, provider, ranking, capacity or order state.

## Migration sequencing

The production schema is `apps/api/migrations/080_dispatch_capacity_controls.sql`, registered immediately after notification-preferences migration 079. It extends both operator grant/audit allowlists, creates tenant-scoped capacity and append-only audit tables, and installs immutable audit triggers. Isolated PostgreSQL tests apply this exact production migration; there is no duplicate testdata DDL. Region/city/area codes are validated against the active hierarchical market geography catalog and constrained to the canonical bounded code pattern.
