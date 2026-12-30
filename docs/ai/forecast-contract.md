# AI product forecast contract (AI-010)

## Endpoint and authority

`GET /v1/operator/ai/forecasts` returns the three forecast-kind contracts for the authenticated operator's tenant. Required query parameters are the same as the regional scheduled-demand projection: `market_code`, `region_code`, `as_of_day` and `horizon_days` (1–7). `city_code` and `area_code` are optional refinements; `category_code` is accepted but remains unavailable until the canonical Analytics projection carries an approved category dimension.

The endpoint requires an active operator membership and the explicit `dispatch:capacity:manage` grant. It is read-only and returns `Cache-Control: private, no-store`. No tenant identifier, order identifier, address, coordinates, customer/provider identifier or free text is returned.

## Demand

The currently available source is the accepted, tenant-scoped Analytics `order.created` projection described in [regional-order-demand-v1](../analytics/regional-order-demand-v1.md). It counts distinct, catalog-validated scheduled orders in the requested service horizon. The API labels this result `proxy_available`, not a calibrated forecast.

The deterministic proxy uses model version `scheduled-order-demand-proxy-v1`, training version `not-applicable-deterministic`, and evaluation version `product-scope/v1`. Its `evaluation_status=contract_and_safety_only` is deliberate: the product-scope golden set verifies schema and authority boundaries, not numeric forecast accuracy. The result exposes the eligible scheduled-order count, data watermark, as-of time, generation time and transparent sample/variability confidence. It must not be presented as total customer intent, a calibrated model prediction, or a capacity guarantee.

Demand is unavailable when the active generation, source coverage, event-time finality, watermark, geography, bucket integrity or ingestion quality is incomplete. It is also unavailable when the existing uncertainty calculation returns low confidence because of an insufficient sample or high variability; a low-confidence estimate is never emitted. For any unavailable demand result, numeric sample counts and uncertainty statistics are suppressed as well; only the stable reason code, scope and non-sensitive freshness timestamps remain. Zero rows are not converted into a ready zero-demand forecast. Category-specific demand is unavailable until category is part of the accepted source projection. The current repository also has no authoritative `config/geography/OM.json`; until #1070 provisions the required nationwide source-attributed catalog, the API must return an explicit geography-unavailable reason rather than infer or synthesize regional demand.

## ETA and price

ETA is always `unavailable` with `arrival_observation_source_unavailable` until an approved privacy-safe arrival-observation projection and exact numeric evaluation dataset exist. The current order lifecycle does not provide an accepted arrival-duration source; this endpoint does not infer one or add lifecycle events.

Price range is always `unavailable` with `canonical_price_fact_source_unavailable` until Pricing owns and publishes immutable amount/currency facts and Analytics provides the corresponding tenant-scoped projection and exact numeric evaluation dataset. The endpoint does not read Pricing operational tables, invent prices, or expose payable amounts.

## Output semantics

Every item includes `forecast_kind`, market/category scope, horizon, uncertainty, confidence, model/training/evaluation versions, evaluation status, source-data watermark when available, as-of time, generation time, status and stable reason codes. An unavailable item has no estimate or range. A proxy item is explicitly distinguished from a calibrated forecast.

All outputs are advisory. They cannot change pricing rules, dispatch policy, provider assignment, order state, finance, or operator decisions. `feature_list.json` acceptance state is not changed by implementation alone.
