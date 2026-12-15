# Growth recurring service scheduling

This package owns the recurrence policy and occurrence-generation side of recurring service plans.

## Ownership boundaries

- Pricing owns the subscription aggregate, immutable commercial snapshot, approval, active/paused/cancelled state, transitions and audit. Growth must not duplicate or write Pricing-owned state.
- Growth owns the explicit recurrence policy reference, next-occurrence cursor, occurrence identity/idempotency and retry/failure orchestration.
- Orders owns scheduled-order creation. Growth must use the Orders application command and must not write order tables or resolve a replacement active price.
- Consent owns purpose-specific grants/revocations. Growth must call `consent.Service.Require` immediately before every new occurrence; it must not create another consent store.
- Finance owns billing and ledger activity. A schedule occurrence is not a charge instruction.

## Domain primitives

- `RecurrencePolicy` requires an immutable reference/version, interval unit/count, explicit IANA timezone and explicit purpose-specific consent scope (market, locale, purpose). Tenant identity is derived from the Pricing-owned subscription. There is no implicit timezone, cadence, market, locale or consent-purpose default.
- `RecurrencePolicy.OccurrenceAt` uses calendar arithmetic, preserves local wall-clock time, clamps month-end/leap-day dates and rejects nonexistent local times.
- `OccurrenceIdempotencyKey` binds a subscription, policy version and scheduled instant.
- `ScheduleCursor` retains the same occurrence key through retryable, terminal or consent-blocked outcomes and advances only after the exact matching occurrence has created an order.

## Integration still pending

The current branch contains deterministic domain primitives and tests only. PostgreSQL schedule/occurrence persistence requires migration 070 and migration-runner allocation from #232 (now released after Consent merged). A dedicated worker requires the allocated Dockerfile and production Compose paths. The Orders boundary still needs to serialize new occurrence creation against Pricing's active subscription lock while allowing exact idempotent replay after a later pause/cancel.

The product contract in #869 must explicitly determine pause/resume catch-up behavior, retry policy/version, recurring fulfillment context (saved address/service area/form answers), and exact consent scope/policy version before the production worker is activated. The policy type now requires an explicit consent market, locale and purpose; no fallback is permitted. No policy, timezone, consent, billing, retention, fulfillment or legal defaults are invented here.
