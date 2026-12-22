# Catalog geography hierarchy

**Owner:** Catalog (M2). **Implementation issue:** #908. **Shared contract allocation:** #232. **Status:** implementation in progress; no feature acceptance state is changed by this specification.

## Purpose and authority

The Catalog module owns the canonical, market-scoped geography codes used by customer and professional order flows. The source of truth is an adopter-managed, versioned file catalog. The platform does not download a global geography dataset, infer real-world codes, or repurpose the service-category taxonomy as geography.

An external adapter is permitted only when an adopter explicitly selects and configures it for a market. The default path is local configuration and has no external network dependency.

## Data contract

Each enabled market may have one `<MARKET_CODE>.json` file under the configured geography catalog directory. The file contains:

- `market_code` and an adopter-managed `catalog_version`;
- `default_locale` and the explicitly supported locales;
- stable node `code`, `parent_code`, hierarchy `level`, explicit `active` state and deterministic `sort_order`;
- a localized label for every supported locale.

The public hierarchy consists of region → city → area. The existing order contract's `country_code` is the market code; no synthetic country node is introduced. Region nodes have no parent; city nodes reference a region; area nodes reference a city. Codes are unique within a market. Parent references must resolve in the same file and level order. The loader rejects duplicate JSON keys, unknown fields, missing locale labels, duplicate codes, malformed hierarchy, and invalid locale/code syntax.

No real-world market file is seeded by this change. A missing file, empty file, invalid file, or catalog whose market/version/locales do not match the enabled market configuration is unavailable, not an empty successful catalog.

## Read API

`GET /v1/markets/{market_code}/geography`

Query parameters:

- `locale`: optional BCP-47-like supported locale. A supported request is used; otherwise the market's configured default locale is selected. There is no cross-market or global fallback.
- `parent_code`: optional active node code. The response contains only direct children. Omit it to list top-level regions.
- `limit`: optional integer from 1 through 100 (default 50).
- `offset`: optional integer from 0 through 10000 (default 0).

The response includes market code, catalog version, resolved locale, nodes, limit, offset, total and an optional next offset. Results are ordered by `sort_order`, then stable code. Only active nodes whose complete ancestor chain is active are visible. An unknown, inactive or cross-market parent is rejected.

## Failure behavior

- Unknown/disabled market: `404 market_unavailable`.
- Missing, invalid or mismatched catalog: `503 geography_catalog_unavailable`.
- Invalid locale syntax, bounds or pagination: `400` with a finite error code.
- Unknown, inactive or cross-market parent: `404 geography_node_unavailable`.
- A valid catalog with no active children for a selected parent returns an empty page with the authoritative total of zero; it is distinct from an unconfigured market/catalog, which is an error.

The endpoint is read-only and public. It does not create provider service areas or mutate order requests. #910 must accept only codes present in this Catalog contract.

## Required verification

- Strict schema/load validation, duplicate keys, unknown fields and trailing JSON.
- Market-file isolation and mismatch rejection.
- Default/supported locale resolution and missing-label rejection.
- Stable unique codes, parent-level integrity, inactive ancestors and invalid parent references.
- Deterministic sort order, pagination bounds and offset behavior.
- Missing/invalid catalog returns unavailable rather than a successful empty catalog.
- HTTP route status/error mapping and OpenAPI parity.
- No network calls, fabricated market data, migration, order schema changes or feature acceptance mutation.
