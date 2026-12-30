# AI product forecast contract (AI-010)

## Endpoint and authority

`GET /v1/operator/ai/forecasts` returns the three forecast-kind contracts for the authenticated operator's tenant. Required query parameters are the same as the regional scheduled-demand projection: `market_code`, `region_code`, `as_of_day` and `horizon_days` (1–7). `city_code` and `area_code` are optional refinements; `category_code` is accepted but remains unavailable until the canonical Analytics projection carries an approved category dimension.

The endpoint requires an active operator membership and the explicit `analytics:read` grant. It is read-only and returns `Cache-Control: private, no-store`. No tenant identifier, order identifier, address, coordinates, customer/provider identifier or free text is returned.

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


## Professional arrival observation source (ORDER-007)

The tracking implementation adds a separate `POST /v1/professional/orders/{order_id}/tracking/arrival` command. It is accepted only for the currently assigned professional after the Orders lifecycle is `ARRIVED`, with current purpose-specific `professional_location_tracking` consent and an active adopter policy. Consent is re-read under the same database transaction that appends the event, so a concurrent revocation serializes with the observation.

The canonical v1 event type is `professional.arrival_observed`. Its data is limited to:

- `category_code`, coarse `region_key`, market-local `scheduled_hour`, and `market_timezone`;
- `observed_duration_seconds` and `observed_at`;
- `source_version` and the exact `consent_policy_version`.

The tenant-scoped envelope metadata contains only `market_code` and `traffic_class`. The aggregate ID is a deterministic hash of the bucket dimensions. The event and Analytics projection contain no order ID, assignment ID, professional/customer identity, phone, address, coordinates, or free text. Analytics aggregates observations by tenant, market, traffic class, category, coarse region, local scheduled hour/timezone, source version and consent-policy version. Replayed events do not increment the aggregate twice.

This is an observation source, not an ETA model. ETA remains `unavailable` until the authoritative geography source (#1070) and an exact numeric evaluation dataset/protocol are available and pass the forecast contract. The event source alone does not satisfy model calibration, confidence or feature acceptance.

### Policy and encryption configuration

Tracking operations fail closed unless all of the following adopter-controlled settings are present and valid:

- `PROFESSIONAL_TRACKING_POLICIES_JSON`: explicit market/locale tracking policies, including collection, customer-display, support-access, arrival-observation, accuracy, freshness, retention, and effective/expiry bounds.
- `PROFESSIONAL_TRACKING_ENCRYPTION_KEYS_JSON`: JSON object mapping key references to base64 AES key material (16, 24 or 32 bytes).
- `PROFESSIONAL_TRACKING_ACTIVE_KEY_REF`: the active key reference present in that key map.
- `PROFESSIONAL_TRACKING_FINGERPRINT_KEY`: base64-encoded 32-byte HMAC key.

No policy, retention duration, support grant duration, or encryption key is generated by the application. Location payloads are envelope-encrypted before persistence; database rows retain the key reference, nonce, ciphertext and keyed content fingerprint only.

### Expiry-only cleanup

Location rows and arrival idempotency rows persist the expiry derived from the approved policy. Database triggers reject early deletion, updates to location payloads, and truncation. Append-only access audit and aggregate arrival buckets are not deleted by this worker.

The one-shot cleanup worker is not started by default. Run it from the opt-in Compose profile only when an operator intentionally enables deletion:

```sh
PROFESSIONAL_TRACKING_CLEANUP_EXECUTE=true \
PROFESSIONAL_TRACKING_CLEANUP_BATCH_LIMIT=100 \
docker compose --profile professional-tracking-retention run --rm professional-tracking-retention-worker
```

The worker deletes at most the configured batch limit from each expiring table per invocation; schedule repeated invocations through the deployment's approved scheduler. The explicit execute flag defaults to false.
