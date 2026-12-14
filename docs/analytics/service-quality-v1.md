# Service quality metric contract v1

Status: metric contract definition; adjudicated source events, projection and maturity policy remain pending.

Parent: #87. Analytics owns the read model. Order/Review and Trust own authorized source events.

## Shared cohort and privacy rules

- Every fact is tenant-scoped and derived from an authorized persisted aggregate; clients cannot provide tenant attribution.
- Use only minimized canonical events. Never project raw review text, contact data, private evidence references, identity documents or unredacted dispute content.
- A metric is unavailable when its required source event family is absent or coverage is incomplete. Missing events are never interpreted as zero.
- Cohort dates use the persisted market IANA timezone. Store event instants in UTC and derive local calendar boundaries from that configuration.
- Deduplicate by canonical event ID and business identity. Conflicting event-ID/payload pairs quarantine. Replays and reordered delivery must be deterministic.
- Service quality has no inherited 72-hour finality rule. The order_funnel/provider_supply 72-hour policy does not apply to reviews or adjudication. Quality maturity is state-based: only terminal, authorized review/dispute outcomes qualify. Pending, appealed, reversed or reopened outcomes remain non-final and must not be counted as negative outcomes. A later authorized correction changes the affected cohort through an auditable correction/replay; no arbitrary fixed maturity duration is invented.

## Published-review rate

- Eligible population: distinct orders with a canonical completed-order fact and a review-eligibility fact, after the review publication/withdrawal policy has reached a terminal state.
- Numerator: distinct eligible completed orders with a currently effective, authorized published-review outcome.
- Denominator: distinct eligible completed orders in the same matured order-completion cohort.
- Cohort: completed-order occurred_at, bucketed in market-local time. Do not use review submission time as the denominator cohort.
- Exclusions: withdrawn, rejected, pending moderation, duplicate, unauthorized and non-eligible reviews. Report excluded counts separately; do not silently treat them as unpublished customer dissatisfaction.

## Rating distribution

- Population: currently effective published ratings linked to eligible completed orders.
- Measures: count, mean and median rating, plus an explicit distribution by rating value. Always return sample size.
- No ratings means unavailable/null, not numeric zero. Do not average across tenants or markets unless an explicitly authorized aggregate contract exists.
- Edited, withdrawn or moderated ratings are represented by their authorized effective event state; immutable history remains available for audit but does not double-count.

## Substantiated service-issue rate

- Numerator: distinct eligible completed orders with an authorized, finalized substantiated service-issue outcome.
- Denominator: distinct eligible completed orders in the same matured completion cohort.
- Pending, unreviewed, dismissed, withdrawn, reversed or appealed cases are not substantiated outcomes. A reversal removes the prior outcome from the effective metric state through an explicit correction fact; it does not erase the audit trail.
- Publish sample size and finalized/pending/reversed coverage separately. Missing adjudication coverage makes the metric incomplete, not zero.

## Event-time and maturity contract

- Source event occurred_at is retained; projection time is provenance only.
- Quality policy is not assigned the 72-hour order/supply watermark. Maturity depends on the review moderation/appeal and dispute adjudication state machines reaching their documented terminal states.
- A terminal outcome later reopened or reversed invalidates the affected cohort and requires deterministic replay/correction. Until the source owner provides stable terminal-state and correction events, quality metrics remain disabled/unavailable.
- Do not use analytics as a reputation score, provider ranking, punitive decision engine or automated suspension trigger.

## Acceptance evidence

Golden fixtures: no reviews, sparse samples, duplicates, edits/withdrawals/moderation, pending and reversed dispute outcomes, reopened adjudication and immature cohorts. Add tenant isolation, privacy redaction, duplicate/reorder/replay, late correction and authorization tests. Reconcile each aggregate to exact eligible source event IDs. No direct operational SQL reads.

## Dependencies

#87 canonical events/privacy; ORDER-002 completion; TRUST-003 dispute workflow and TRUST-007 review moderation/appeals; existing AN-001/AN-002 contracts. This document does not claim those producers or the projection are implemented or accepted.