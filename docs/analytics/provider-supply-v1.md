# Provider supply metric contract v1

Status: implementation in PR #1073; final CI, merge and active-generation acceptance remain pending.

Parent: #87. Owner: Analytics projection. Producer owner: Provider/Trust.

## Metric: verified active provider supply

- Source lifecycle facts: canonical provider verification/activation and deactivation/revocation events. The producer must supply a stable provider aggregate ID, tenant derived from persisted authorization context, market code from persisted market configuration, production traffic classification, schema version, event ID and occurred_at.
- Snapshot instant: end of the market-local calendar day, converted to UTC using the persisted IANA timezone for that market. Never use worker/database session timezone.
- Numerator: distinct provider IDs whose latest valid lifecycle state at the snapshot instant is verified and active. Order by occurred_at and stable event ID; conflicting same-identity facts are quarantined rather than resolved by arrival order.
- Denominator: none. This is a stock count, not a rate.
- Dimensions: tenant_id, market_code, snapshot date, production traffic class. Do not expose provider contact or credential data.
- Deactivation/revocation removes a provider from subsequent snapshots; re-verification/reactivation restores supply only from its effective event time. Missing lifecycle transitions make the affected snapshot incomplete.
- Re-verification is idempotent by event ID. Duplicate ID with identical payload is a no-op; duplicate ID with conflicting payload is quarantined. Reordered delivery and replay must reproduce the same snapshot.
- Late-arrival behavior: use the versioned provider_supply policy (provider-supply-event-time-v1) and its currently implemented 72-hour allowed-lateness starting value. Within-window events update their original event-time snapshot. Older arrivals set correction_required and require deterministic shadow-generation replay; they are not silently dropped. This is not a retention or legal rule.
- Readiness: missing provider lifecycle source coverage, tenant/market/traffic metadata, quarantined events, untrusted ingestion timestamps or unresolved duplicate conflicts means unavailable/incomplete, never zero supply.

## Separate metrics — not implied by verified supply

Offer coverage, provider response, fill rate, utilization and provider-time capacity each require their own event source and denominator. Do not infer availability from verification. Do not publish these metrics until availability/booking and dispatch source coverage, eligibility windows, timezone, cancellation handling and late-event policy are explicitly implemented and tested.

## Acceptance evidence

PostgreSQL tests must cover tenant isolation, duplicate/reordered lifecycle events, re-verification, deactivation, late arrival, replay determinism and concurrent consumer delivery. A missing source event or metadata must produce unavailable/incomplete, not zero. Reconcile every snapshot to exact source event IDs. No operational provider/credential/availability/booking table reads from analytics.

## Current blockers

- #87 canonical producer adoption and privacy contract.
- TRUST-001 provider verification lifecycle.
- DISP-001 availability and DISP-003 offer workflow for optional capacity/dispatch metrics.
- #626 external outbox consumer compatibility remains a separate gate for producer changes that affect configured external sinks.

This contract does not claim that provider lifecycle producers or a verified-supply projection are complete, deployed or accepted.

## Regional provider supply extension

The internal Analytics query `QueryRegionalProviderSupplySnapshot` accepts tenant, market, explicit traffic class, region, optional city/area, market-local date and persisted IANA timezone. It counts distinct providers only when the latest lifecycle state is both verified and active and at least one active service-area row matches the exact hierarchical scope. Region/city rollups deduplicate providers across child scopes; area scope is exact.

### Provider-owned baseline and coverage marker

The Provider producer emits two distinct event types:

- `provider.service_area_baseline`: one current-state fact per persisted service-area row for the explicit tenant and enabled market. It carries provider/service-area identity, region/city/area codes, active state, row version, source update time, deterministic baseline ID and source/catalog revisions. It is not a fabricated historical `created` or `updated` transition.
- `provider.service_area_coverage_attested`: one separate marker appended after all baseline row facts in the same PostgreSQL transaction. It binds the baseline ID, source revision, catalog version/revision, baseline timestamp, source high-watermark and expected row count.

`Store.EmitProviderServiceAreaBaseline(ctx, tenantID, marketCode)` reads only Provider-owned state: enabled market configuration, active tenant membership, provider profiles, provider-market memberships and service-area rows. It requires the tenant and market explicitly, obtains traffic class from persisted market configuration, validates every geography path against the authoritative market catalog, and locks the relevant market/membership/service-area rows while taking the snapshot. It acquires a tenant/market advisory lock before any row locks; all service-area and market-membership mutations acquire that same lock before profile, membership, market or service-area row locks. This gives baseline generation and mutations one lock order, preventing deadlocks and changes from slipping between the snapshot and its coverage marker. Deterministic event IDs make unchanged reruns idempotent. The batch is bounded to 10,000 rows and fails closed on a missing catalog, invalid row, disabled market, missing tenant, missing traffic classification or oversized batch.

A bounded operator command is provided; it does not create a service, migration or Docker wiring:

```sh
cd apps/api
DATABASE_URL="$DATABASE_URL" go run ./cmd/provider-service-area-baseline --tenant-id "$TENANT_ID" --market-code "$MARKET_CODE"
```

Both scope arguments are required; there is no default tenant, inferred market or inferred traffic class. The market must be enabled and use the currently supported ISO alpha-2 market code. The command is safe to rerun: an unchanged source revision returns the original baseline metadata and emits no additional events.

### Analytics verification and availability semantics

The Analytics projector validates both event contracts and their aggregate identities. The regional query reads only the active Analytics generation's `analytics_event_facts`, plus outbox/processed state, quarantine and duplicate evidence. It does not join Provider or Trust operational tables.

Before setting `source_coverage_status=attested`, the reducer verifies that:
- the marker is present in the selected active generation and is within the snapshot instant;
- every selected baseline row references the same baseline ID, source revision, catalog version/revision and baseline timestamp;
- the observed unique service-area row count equals the marker's expected count;
- the deterministic source revision and baseline ID recompute from the observed row set;
- the source high-watermark equals the maximum row update time (or is explicitly null for an empty baseline);
- the event-time generation is complete, with no pending/quarantined/untrusted source events or stale watermark.

The reducer seeds current area state from the baseline and applies only subsequent `provider.service_area_changed` transitions after the baseline timestamp. Earlier transitions are not replayed on top of current state. Existing version checks and same-instant conflict handling remain in force.

A zero-row baseline is explicit: its marker has `expected_area_count=0` and a null source high-watermark. It remains `unavailable`, never an available numeric zero and never a synthetic provider/area row. By contrast, when the market-wide baseline is non-empty and attested, a particular region with no matching service areas may correctly return an available count of zero.

Missing markers, row-count/source-revision/high-watermark mismatches, partial generations, pending or quarantined events, untrusted ingestion timestamps, unresolved duplicates and immature event-time watermarks keep coverage unattested/incomplete (or correction-required where the late-event policy requires replay). When the event-time source is otherwise complete but coverage is absent or mismatched, the reducer may expose a provisional `verified_active_count` from observed lifecycle/service-area facts while retaining `status=incomplete`; consumers must ignore that count for forecasts, availability and consequential decisions. No addresses, coordinates, contact details, customer data or free text are emitted.

The implementation adds no migration and no public API/OpenAPI route. A missing or invalid authoritative geography catalog remains a hard producer failure; the protocol never turns missing catalog data into available supply.

## Remaining dependencies

- #1070 authoritative market geography catalog: required before a real market baseline can be emitted. Missing catalog data is a fail-closed condition, not a reason to synthesize coverage.
  - OeGAF IRM v2.0 identifies the canonical hierarchy as Region → Wilayat → Town → Block → Plot. It specifies `BlockNumberCode` as a seven-character code sourced from the Ministry of Housing; Region/Wilayat/Town codes are five characters. The Land entity is classified Internal Use Only. See the [official OeGAF IRM v2.0](https://www.ita.gov.om/itaportal_ar/Data/SiteImgGallery/202541311257123/OeGAF%20Information%20Reference%20Model%202.0.pdf).
  - The [public NCSI administrative-boundary layer](https://ncsigeostatportal.ncsi.gov.om/server/rest/services/NCSIData/AdminBoundEn/MapServer/1) is useful for region/wilayat cross-checks but does not expose the canonical BlockNumberCode. Muscat-only Housing Areas polygons are not a nationwide substitute. Do not treat GIS OBJECTIDs or generated name hashes as canonical area codes.
  - The remaining data dependency is an authorized, versioned nationwide Block polygon export with BlockNumberCode and parent TownCode/WilayatCode/RegionCode, geometry, effective status/dates, source revision and usage terms.
- #87 canonical producer adoption and privacy contract.
- TRUST-001 provider verification lifecycle.
- DISP-001 availability and DISP-003 offer workflow for optional capacity/dispatch metrics.
- #626 external outbox consumer compatibility remains a separate gate for producer changes that affect configured external sinks.

This contract does not claim that optional offer coverage, provider response, fill rate, utilization or provider-time capacity are implemented by verified supply. Those metrics require their own source events, denominators, eligibility windows, timezone, cancellation handling and late-event policy.
