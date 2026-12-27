# ADR 0014: Configured dispatch ranking and bounded fairness

- Status: Proposed for review
- Date: 2026-12-27
- Related issue: #331
- Feature: DISP-006

## Context

Dispatch eligibility is already resolved by tenant, market, category ancestry, provider membership and verification, exact service area, availability, capacity, trust, and authorization checks. Ranking must not widen or replace that candidate set. A configurable ranking policy is useful only when its signals are grounded, scoped, reproducible, and explainable.

## Decision

1. Apply ranking only to the candidate set returned after every existing hard eligibility and trust gate. Ranking cannot add a provider or override verification, capacity, tenant, market, service-area, authorization, or safety rules.
2. Store immutable, monotonically versioned ranking configurations per tenant + market + service category. Each replacement records an append-only audit snapshot and emits a tenant-scoped outbox event. A dispatch round and every candidate evidence row pin the exact configuration ID and version.
3. Require an explicit operator configuration. When none exists, retain deterministic provider-ID ordering and record that no ranking configuration was applied. Do not invent a default weight or fairness threshold.
4. Use only currently grounded ranking signals: availability-window slack, booking load, and recorded offer exposure. Verified skill remains a hard eligibility gate, not a ranking signal: the current provider_skills model records only whether the exact category is verified, and every candidate must already pass that gate. Skill-fit, distance, and quality weights therefore remain zero until differentiated skill evidence, canonical provider coordinates, and a trusted review/quality source exist.
5. Scope booking and offer exposure queries to the exact tenant, market, and service category. Count exposure only inside ExposureWindowDays, but retrieve the last known offer across max(ExposureWindowDays, StarvationDays) so an older offer is not mistaken for no history. Missing legacy timestamps independently mark the exposure and starvation windows incomplete; never infer zero exposure from missing data.
6. Apply explicit fairness controls for booking/offer load, concentration, and starvation age. Exploration uses a stable hash of order, provider, and policy version, is bounded by the configured rate and maximum candidate count, and is disabled whenever the exposure-count window is incomplete. Starvation inference is disabled whenever its longer history window is incomplete. These controls affect ordering only; they do not alter provider eligibility or reputation.
7. Keep ranking advisory to the dispatch strategy. It cannot suspend a provider, change payout, penalize reputation, or override an authorized operator decision.

## Consequences

- Operators must deliberately configure weights and thresholds for each tenant/market/category scope before weighted ranking is active.
- Historical dispatch rounds remain explainable after a policy changes because each round pins its version and evidence.
- Missing skill-fit, distance, quality, or legacy exposure data remains visible rather than being silently imputed; binary skill verification remains a hard eligibility gate.
- Separate exposure-count and starvation-history windows prevent a provider's last offer outside the exposure-count window from being mistaken for never having been offered.
- Tests must cover validation boundaries, deterministic fallback/exploration, tenant/market/category isolation, missing evidence, concentration, starvation, and exact version pinning.

## Rejected alternatives

- Global or hard-coded weights: rejected because they impose unreviewed market policy.
- Treating missing quality/distance as zero-quality or zero-distance: rejected because it creates fabricated ranking evidence.
- Ranking before eligibility: rejected because scores must never make an ineligible provider eligible.
- Autonomous punitive actions based on ranking: rejected because ranking is advisory and not an authority boundary.
