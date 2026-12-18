# Professional service-area operations

## Contract

The professional API is scoped to the authenticated professional profile. Provider IDs, tenant IDs and owner identities are never accepted as authorization inputs.

- `GET /v1/professional/service-areas` lists the caller's service areas, including inactive entries and legacy entries that predate explicit market assignment.
- `POST /v1/professional/service-areas` creates or reactivates an area using `market_code`, `region_code`, `city_code` and `area_code`.
- `PATCH /v1/professional/service-areas/{service_area_id}` updates the geography tuple for an owned area. The market is immutable for an existing row.
- `DELETE /v1/professional/service-areas/{service_area_id}` deactivates an owned area. Active rows require the current quoted version in `If-Match`; repeating DELETE for an inactive row is idempotent.

All responses use `Cache-Control: private, no-store`. Successful writes return a quoted integer ETag, for example `ETag: "2"`. Cookie-authenticated mutations pass through the shared CSRF middleware.

## Market and geography rules

A new or updated area requires an active provider-market membership and an enabled configured market. The service validates the complete region → city → area hierarchy against the adopter-managed market geography catalog and rejects inactive, unknown, mismatched or cross-market codes.

The market code is explicit. Do not infer it from tenant IDs, a country/service-area tuple, the provider's previous rows or deployment defaults.

Migration 073 intentionally leaves historical rows without `market_code`. They remain visible to the owning professional but are not eligible for dispatch until the professional creates an explicitly market-scoped area. Legacy rows can be deactivated; their audit record has a null market code because no authoritative market association exists.

## Concurrency and audit

Service-area mutations lock the authenticated provider profile and the target row, enforce monotonically increasing versions, and write an actor-attributed audit event in the same PostgreSQL transaction. Audit records are append-only and reject UPDATE, DELETE and TRUNCATE. A failed audit insert rolls back the service-area mutation.

Deactivation affects future eligibility only. It does not rewrite orders, assignments, offers already accepted, bookings or historical records. Dispatch candidate and offer eligibility require both an active service area and an active provider-market membership in an enabled market.

## Adopter configuration

Configure the market in the normal market registry and supply its geography catalog under `GEOGRAPHY_CATALOG_DIR` (or the documented default catalog directory). No global geography dataset is bundled or fetched. An unavailable or invalid catalog fails closed; it does not fall back to guessed country or region values.

## Verification

Run the repository's API verification and PostgreSQL integration suite. The service-area PostgreSQL tests apply migrations 001–073 in an isolated schema and cover idempotency, stale versions, provider isolation, membership gating and append-only audit behavior.

The existing `POST /v1/professional/profile/qualification` contract retains its v1 `country_code` property for compatibility. Its value is treated as an explicit market code (not inferred from a service-area row), and the professional must first enroll in that enabled market through `PUT /v1/professional/markets/{market_code}`. The qualification endpoint also validates the submitted geography against that market's catalog.

For compatibility with the original provider table, new market-scoped rows also store the explicit market code in the legacy `country_code` column. Migration 073 widens that column to text for the registry's 2–8 character market codes. Historical rows retain their original two-letter country code and have `market_code` unset; no market is inferred from them.
