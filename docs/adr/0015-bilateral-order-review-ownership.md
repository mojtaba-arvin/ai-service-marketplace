# ADR-0015: Bilateral order review ownership and publication

- Status: Accepted
- Date: 2026-12-29
- Owners: Marketplace domain
- Related: ORDER-006 (#335), TRUST-007 (#327), ADR-0002, ADR-0004, ADR-0005, ADR-0007

## Context

Bilateral reviews connect two identities through a completed, tenant-scoped order. The workflow needs order-participant eligibility, moderation, withdrawal, appeals, privacy-preserving publication, and reputation aggregation. Placing all of this in the Orders aggregate would couple order lifecycle state to user-generated-content moderation. Placing order eligibility inside Trust would duplicate or bypass the authoritative Orders boundary. The generic moderation/appeal engine in TRUST-007 is downstream and must not block the first order-review workflow.

The existing order lifecycle already records `DISPUTED` and `RESOLVED` states. The current feature must use those states for visibility without implementing dispute adjudication or changing existing order-state event payloads.

## Decision

1. **Orders owns eligibility, not review data.** Orders remains authoritative for tenant scope, customer identity, assigned professional identity, completion eligibility, and current dispute lifecycle state. Reviews consumes a narrow Orders application context and does not read or mutate private Orders tables or lifecycle internals.
2. **Trust/Reviews owns review data and decisions.** Review records, moderation, publication, withdrawal, appeals, and reputation projections are owned by Trust. The pure domain policy lives in `apps/api/internal/trust/reviews`; the tenant-scoped application, persistence, and HTTP adapter live under `apps/api/internal/marketplace/order_reviews*.go`.
3. **Submission is bilateral and idempotent.** Only the customer and the assigned professional for the same tenant/order may submit one review per direction after the order reaches a completed state. Same idempotency key and same normalized payload replays the original result; changed payloads conflict. A unique tenant/order/direction constraint is the concurrency backstop.
4. **Publication is pair-gated.** Reviews start pending moderation. Both sides must submit and pass moderation before either side is publicly released. A withdrawn, hidden, or rejected side holds the pair. An active `DISPUTED` order suppresses public visibility and reputation contribution, including for previously published reviews; `RESOLVED` removes that hold. The next participant/public read reconciles a ready pair. Dispute adjudication remains outside this feature.
5. **Policy is explicit and conservative.** V1 overall rating is 1–5; optional text is limited to 4,000 Unicode code points; at most five opaque private evidence references of 8–200 characters are accepted. Additional rating dimensions require explicit policy configuration; the initial supported-dimensions set is empty. No review expiry is imposed unless a positive review-window policy is explicitly configured.
6. **Moderation and appeal authority is explicit.** `trust:reviews:moderate` and `trust:reviews:appeal` are separate tenant-scoped operator grants. Every moderation/publication/withdrawal/appeal transition is recorded in append-only audit tables. An appeal reviewer must differ from the review author, the reviewee, and the original moderator. Reviewers cannot moderate their own review or decide an appeal about their own reputation.
7. **Privacy and reputation are pair-aware.** Public provider views expose only eligible published reviews, omit reviewer identity and private evidence references, and compute reputation only from published approved pairs whose order is not currently disputed. Customer-side review records are not publicly enumerable.
8. **No new domain events are emitted.** Review audit records are internal Trust records. ORDER-006 does not emit new order-state or analytics/outbox events and does not modify existing event payloads. Any analytics-facing review event remains gated by the canonical #87 contract.

## Consequences

- Orders remains the single source of truth for order participant and lifecycle eligibility.
- Trust can evolve the generic moderation/appeal engine in TRUST-007 without moving the ORDER-006 records or making TRUST-007 a prerequisite.
- The API and database enforce tenant scope, one review per direction, idempotency, append-only audit, and explicit operator grants.
- Reputation can be recomputed deterministically from the eligible published pair set; no independently mutable reputation counter is required.
- A dispute hold is derived from the existing order lifecycle state and lifecycle audit. This feature does not create a parallel dispute table or adjudication workflow.
- Private evidence references are never included in public review responses.

## Alternatives considered

- **Store reviews inside Orders:** rejected because moderation, appeals, and reputation are Trust-owned concerns and would expand the order aggregate.
- **Publish each review immediately:** rejected because it exposes one side before the other and increases retaliation risk.
- **Add a fixed review expiry window:** rejected because no approved policy value exists; no expiry is applied until an explicit positive policy is configured.
- **Emit new review analytics events now:** rejected because the canonical event/privacy contract #87 has not been accepted for these event types; the core workflow can operate without them.
- **Wait for the generic TRUST-007 moderation engine:** rejected because the generic engine depends on ORDER-006 and would create a dependency cycle. ORDER-006 implements only the minimum review-specific moderation/appeal workflow.
