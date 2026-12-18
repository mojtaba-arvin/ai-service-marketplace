# Geography catalog operations

## Configure a market

Create a market file named `<MARKET_CODE>.json` in the adopter-managed geography directory. Use the schema in `config/geography/schema.json`. The API validates the file at load time; the JSON Schema is a configuration-authoring aid, not a substitute for runtime validation.

Set `GEOGRAPHY_CATALOG_DIR` to the directory mounted into the API runtime. If unset, the API checks `config/geography` and `../../config/geography` relative to its working directory.

The file's market code must match an enabled row in the market configuration. Its default locale must match the market's configured default locale, and every catalog locale must be among the market's configured locales. Do not copy sample real-world data from another market.

## Maintain catalog versions

Increment `catalog_version` whenever the adopter changes codes, hierarchy, active state, sort order or localized labels. Codes should remain stable across versions. Do not recycle a retired code for a different geographic area.

A node is visible only if it and every ancestor are active. Deactivating a region or city therefore hides its descendants without rewriting provider service-area rows or historical orders.

## Verify the endpoint

```sh
curl -fsS "https://<API_HOST>/v1/markets/<MARKET_CODE>/geography?locale=<LOCALE>&limit=50&offset=0"
```

Use a configured test market and an adopter-owned catalog. Check the returned `catalog_version`, `resolved_locale`, deterministic node order and pagination metadata. Then query a child using `parent_code`.

A missing or invalid file returns `503 geography_catalog_unavailable`; do not replace that response with a fabricated list or an empty array. An unknown/inactive parent returns `404 geography_node_unavailable`.

## Boundaries

- The default catalog is local and does not call an external geography service.
- No real-world dataset is shipped with the repository.
- The API is read-only; provider service-area lifecycle remains separately owned by #910.
- Existing order request fields and historical order snapshots are unchanged.
- Geography catalogs contain public geography labels/codes only, not personal addresses or provider-specific selections.
