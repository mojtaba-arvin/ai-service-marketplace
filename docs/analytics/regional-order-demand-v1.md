# Regional scheduled-order demand projection v1

## Purpose and boundary

This projection is a privacy-minimized **scheduled-order-created demand proxy**. It is not total customer intent, abandoned request volume, all marketplace orders, or a predictive model by itself.

The source is the active Analytics generation's `order.created` facts in the `order_funnel` event-time family. It is tenant-scoped and filtered to one market and `traffic_class=production`.

## Regional provenance

A fact contributes to a regional bucket only when its data contains:

- `regional_dimensions_status=validated`
- `region_code`, `city_code`, and `area_code` as a complete triplet
- A valid RFC 3339 `scheduled_at`

The scheduled-order producer sets the regional status to `validated` only after the market geography catalog verifies the full region → city → area hierarchy. If the catalog is missing or the selected nodes are unavailable, the producer emits `catalog_unavailable` or `node_unavailable` and omits all three fields. Historical events with no regional status are never assigned geography.

Events with missing/unvalidated dimensions increase `missing_regional_metadata_event_count` and make source coverage incomplete for an observation window that includes them. No address, coordinates, postal code, customer/provider ID, saved-address ID, or free text is projected.

## Time windows and buckets

The filter has two independent UTC windows:

- `observed_from` / `observed_to`: event `occurred_at` observation window.
- `service_from` / `service_to`: scheduled service-time window applied to `scheduled_at`.

Buckets are UTC scheduled-hour × region × city × area. This projection does not infer a market-local timezone or convert free-text location values. Callers must pass explicit UTC instants.

The projection reuses the existing `order.created` / `order_funnel` event-time policy and its allowed lateness. A window newer than the event-time watermark is `immature`, not finalized.

## Counting and deduplication

- Count distinct `order_id` once within tenant and market.
- Duplicate event IDs are handled by the Analytics ingestion generation.
- Multiple distinct created facts for one order ID count once and set `correction_required`; the earliest event-time fact is selected deterministically.
- No order IDs are included in the returned snapshot.

## Readiness

`data_ready=true` only when all of the following hold:

- Active Analytics generation exists.
- At least one eligible, catalog-validated scheduled order exists.
- No missing regional metadata remains in the selected observation window.
- Event-time completeness is `finalized` or `corrected`.
- No pending order-created ingestion, quarantine, untrusted ingestion timestamp, excluded production fact, or duplicate-reorder conflict remains.

Otherwise the snapshot reports `incomplete`, `immature`, `correction_required`, or `unavailable` with the corresponding counts. A missing catalog or zero eligible rows is never represented as zero demand or as a ready forecast.

## Data access

Metric values are read from `analytics_event_facts` in the active generation. Analytics-owned quarantine, duplicate, generation and ingestion bookkeeping plus the transactional outbox/processed-event ledger may be read only to determine completeness. The projection never joins operational Orders, Customers, Providers, Provider service areas, addresses, or service-form tables.

## Known deployment prerequisite

The repository's geography configuration is adopter-managed and contains no market catalog by default. The deployment guide documents `DEFAULT_MARKET_CODE=OM`, but there is no `config/geography/OM.json` in the repository. Until an authoritative catalog is provisioned under #1070, new scheduled orders must keep `regional_dimensions_status=catalog_unavailable`; this projection will correctly remain incomplete/unavailable for those events.
