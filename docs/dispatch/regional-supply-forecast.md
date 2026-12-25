# Regional dispatch supply forecast

## Purpose

The regional dispatch forecast is a read-only operator advisory. It compares eligible scheduled-order demand with the Analytics projection's verified active-provider count for the same market/geography scope. It does not estimate provider throughput, promise service capacity, or change dispatch settings.

The consumer reads Analytics projections only. It must not query operational Orders or Provider tables, reconstruct missing geography, or turn missing source data into numeric zero.

## Endpoint

`GET /v1/operator/dispatch/forecast`

Required query parameters:

- `market_code`: enabled market code.
- `region_code`: canonical region code.
- `as_of_day`: market-local calendar date in `YYYY-MM-DD` format.
- `horizon_days`: integer from 1 through 7.

Optional scope refinements:

- `city_code`
- `area_code` (requires `city_code`)

The tenant is taken from the authenticated operator identity. The market timezone is read from persisted market configuration and returned as `market_timezone`; timestamp fields are RFC3339 UTC while date-window boundaries follow that market timezone. The cohort is fixed to `production`; callers cannot select another traffic class. Access requires the existing `dispatch:capacity:manage` operator grant. Responses are private and non-cacheable.

## Observation and forecast windows

- Supply snapshot: the end of `as_of_day` in the market's persisted timezone.
- Demand observation window: the 30 market-local calendar days ending at the start of the forecast horizon, inclusive of `as_of_day`.
- Service horizon: the next 1–7 market-local calendar days, with an inclusive start and exclusive end.

Calendar-day boundaries are calculated in the market timezone, not by adding fixed 24-hour durations; this preserves correct boundaries across daylight-saving transitions.

## Versioned rule

Rule version: `scheduled-order-provider-supply-ratio-v1`.

Inputs:

1. `RegionalProviderSupplySnapshot.VerifiedActiveCount` from the active Analytics generation at the as-of snapshot.
2. `RegionalOrderDemandSnapshot.EligibleOrderCount` for orders created in the observation window and scheduled in the requested service horizon.

Pressure ratio:

`eligible scheduled orders / verified active providers`

The numerator is the total eligible order count across the selected horizon. This is a horizon-total indicator: compare results using the same horizon length, because a 7-day horizon naturally accumulates more scheduled demand than a 1-day horizon.

Bands:

| Ratio | Risk level |
| --- | --- |
| ≥ 1.0 | `high` |
| ≥ 0.5 and < 1.0 | `elevated` |
| < 0.5 | `low` |

If verified supply is zero while eligible scheduled demand is positive, the result is `high` with a null ratio; it must not emit infinity or divide by zero.

These bands are explicit heuristic thresholds, not a calibrated probability or capacity guarantee. One active provider is treated as one supply unit only for this coarse pressure indicator.

## Confidence and uncertainty

The response includes the eligible-order sample size, number of hourly buckets across the full service horizon (including zero-demand hours), mean and standard deviation of orders per bucket, coefficient of variation, confidence level and reason codes.

- Fewer than 10 eligible orders, or fewer than 3 hourly buckets: `low`.
- 10–29 eligible orders: `medium`.
- 30 or more eligible orders: `high`.
- A coefficient of variation above 1 downgrades confidence by one level.
- Corrected projections or included late events also downgrade confidence by one level.

Confidence is a transparent data-volume/variability indicator, not a statistically calibrated probability.

## Fail-closed data readiness

The consumer returns `unavailable` or `incomplete` with reason codes and `risk_level=unknown` when any required source is missing or unsafe, including:

- No complete area-level geography catalog or invalid scope hierarchy (for Oman, all 11 governorates must be represented with active area descendants).
- Provider-supply coverage is not attested, has coverage gaps, incomplete baseline provenance, a catalog revision mismatch, or is not finalized/corrected.
- Demand projection is not data-ready or its source coverage is incomplete.
- Either source generation ID is missing; the two projections may have independent active generation IDs, and both are preserved.
- Pending, quarantined, untrusted, unresolved-late, excluded, or missing-regional-metadata events remain.
- The market is disabled or not in the production cohort.

A missing baseline, geography catalog, or demand source is never represented as a zero count. The consumer can be deployed before these upstream gates are satisfied; it will remain unavailable until they are.

## Provenance

Every ready or incomplete result includes:

- Market, persisted market timezone, region and optional city/area scope.
- As-of day, observed window and service horizon.
- Supply and demand Analytics generation IDs and projection statuses.
- Source coverage statuses, event-time watermarks, allowed lateness and event-quality counters.
- Provider baseline ID, source revision, baseline timestamp, source high-watermark, expected/observed area counts, and geography catalog version/revision.
- The versioned rule identifier.

The baseline producer in #1069 must provide an attested supply snapshot. The authoritative nationwide area-level catalog and canonical BlockNumberCode crosswalk tracked by #1070 are a separate data-readiness dependency.

## Safety boundary

This endpoint is read-only. It does not open/close dispatch capacity, assign providers, change scope state, or trigger operational actions. No downstream automation may treat the heuristic risk band as an authorization to change capacity.
