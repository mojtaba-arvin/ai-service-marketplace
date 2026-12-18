# Adopter-managed geography catalogs

This directory contains the schema and operator guidance for self-hosted, market-scoped geography catalogs. No real-world country, region, city or area dataset is bundled or inferred by the platform.

Create one file per enabled market using the uppercase market code as the filename:

`<MARKET_CODE>.json`

The file must conform to `schema.json` and is validated again by the API loader. The runtime validates market identity, catalog version, supported/default locales, stable unique codes, region → city → area parent integrity, explicit active state, deterministic sort order and a localized label for every supported locale.

The default data source is this local adopter-managed configuration. The API does not download global datasets or call an external geography provider. An adapter may be added only when an adopter explicitly chooses and configures one for a market.

Configure the API directory with `GEOGRAPHY_CATALOG_DIR`. When unset, the API checks `config/geography` and then `../../config/geography` relative to its working directory. A missing or invalid market file returns a typed unavailable response; it is not represented as a successful empty catalog.

Do not put personal addresses, customer data or provider-specific service-area records in this catalog. Nodes are shared market geography codes only. Provider service-area selection must reference codes present in this catalog.
