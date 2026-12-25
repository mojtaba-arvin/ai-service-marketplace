# Provider supply metric contract v1

Status: contract definition; producer coverage and projection acceptance remain pending.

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

The internal Analytics query `QueryRegionalProviderSupplySnapshot` accepts tenant, market, explicit traffic class, region, optional city/area, market-local date and persisted IANA timezone. It counts distinct providers only when the latest lifecycle state is both verified and active and at least one active service-area membership matches the exact hierarchical scope. Region/city rollups deduplicate providers across child scopes; area scope is exact.

The projection consumes provider lifecycle facts and `provider.service_area_changed.v1` from #1058. It validates the `provider_service_area` aggregate identity, replays create/update/move/deactivate/reactivate transitions by event time, and quarantines conflicting same-instant transitions or version gaps. Traffic class is explicit (`production`, `demo`, `test`); it is never inferred.

The query reads only the active Analytics generation, event facts, outbox/processed state, quarantine and duplicate evidence. It does not join Provider or Trust operational tables, adds no public API route and requires no migration because event payloads fit the existing JSONB facts column. The existing provider-supply 72-hour lateness policy is reused.

**Coverage is not yet attested.** The current projection schema has no marker proving that every pre-existing service-area row has been represented in the event stream. Accordingly, the query returns `source_coverage_status=unattested` and keeps a mature computed count `incomplete`. Empty regional source is `unavailable`, never a numeric zero. A producer-owned baseline/coverage-attestation contract is required before consumers may treat regional counts as finalized.

