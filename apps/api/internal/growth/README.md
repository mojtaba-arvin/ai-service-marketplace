# Growth recurring service scheduling

This package owns the recurrence policy and occurrence-generation side of recurring service plans.

## Ownership boundaries

- Pricing owns the subscription aggregate, immutable commercial snapshot, customer approval, active/paused/cancelled state, transitions and audit. Growth does not duplicate or write Pricing-owned lifecycle state.
- Growth owns the immutable recurrence policy reference, schedule cursor, occurrence identity/idempotency and retry/failure records.
- Orders owns scheduled-order creation. Growth uses the Orders application command and preserves the exact approved price version; it does not write order tables or resolve a replacement active price.
- Consent owns purpose-specific grants and revocations. The production worker must call `consent.Service.Require` immediately before each new occurrence; Growth does not create another consent store.
- Finance owns billing and ledger activity. A schedule occurrence is not a charge instruction.

## Implemented in this branch

- Immutable, versioned recurrence policy with explicit interval unit/count, IANA timezone and purpose-specific market/locale/purpose scope.
- Deterministic day/week/month/year occurrence calculation, local wall-clock preservation, month-end/leap-day clamping and rejection of nonexistent local times.
- Stable occurrence idempotency key bound to subscription, policy version and exact occurrence instant.
- Schedule cursor that advances only after the matching occurrence has created its order.
- Migration 070 and migration-runner registration for Growth-owned policy, cursor and occurrence/retry/lease persistence.
- PostgreSQL repository operations for policy creation, due listing, worker leasing, retry/failure transitions, consent-blocked requeue and atomic occurrence completion/cursor advancement.
- Pricing/Orders transaction boundary: `marketplace.Store.CreateScheduledOrderForSubscriptionOccurrence` locks the Pricing subscription row, derives the immutable snapshot's exact price version, and creates the order/outbox event in the same transaction. New occurrences are rejected after pause/cancel while an existing idempotent order remains replayable.
- PostgreSQL integration coverage for tenant/customer ownership, duplicate policy rejection, lease exclusion, retry identity, consent-blocked state, exact occurrence/order identity, pinned-price scheduled-order creation and cursor advancement.

## Remaining before production activation

- Add the dedicated schedule worker and its Docker/Compose wiring. Keep it inactive until the product decisions in #869 are resolved.
- Wire the worker to re-read the current purpose-specific consent policy and call `consent.Service.Require` immediately before every new occurrence; missing, revoked or mismatched consent must fail closed.
- Implement only the explicit pause/resume catch-up, fulfillment-context and retry/version policy accepted in #869. Do not invent timezone, catch-up, retry, consent, locale, fulfillment, retention or legal defaults.
- Add the dedicated worker, then add worker-level PostgreSQL concurrency and consent-revocation tests; the Pricing/Orders transaction-boundary tests now cover the paused-state rejection and idempotent replay contract.

No recurring payment collection, ledger posting, duplicate Pricing lifecycle, duplicate consent store or external operator written-consent process is introduced.
