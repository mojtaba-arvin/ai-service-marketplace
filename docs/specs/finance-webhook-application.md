# Finance webhook application design

Issue: #373
Owner: `apps/api/internal/marketplace`
Related integration boundary: #232

## Current gap

`payment.go` currently exposes three separate primitives:
- `PaymentProvider.VerifyWebhook` validates a signed provider payload.
- `Store.RecordPaymentWebhook` durably deduplicates a provider/event ID and rejects a changed payload hash.
- `Store.RecordPaymentOutcome` and `Store.ResolveUnknownPayment` enforce guarded payment-operation state transitions and append immutable operation events.

There is no method that composes those primitives. In particular, receipt insertion and operation transition currently occur in separate transactions. A process failure after recording a receipt but before recording the outcome can make a provider retry look like a completed duplicate while the operation remains unchanged.

## Transaction contract

The provider signature and payload are verified before opening a database transaction. The application method then performs the following work in one PostgreSQL transaction:

1. Insert the immutable receipt keyed by `(provider_code, event_id)`.
2. On conflict, lock and compare the existing SHA-256 payload hash. Same hash is an idempotent replay; a different hash is `ErrPaymentWebhookConflict`.
3. Lock the operation selected only by `provider_code` and the exact `operation_key` carried by the verified event. Do not infer identity from amount, currency, description, timestamps, or external reference.
4. For `pending` or `unknown`, apply the verified `succeeded` or `failed` outcome using the existing database transition guard.
5. For an already-terminal operation, preserve its terminal state. Record an immutable ignored-webhook audit event rather than a contradictory transition.
6. Append exactly one immutable operation event for a newly accepted receipt.
7. Commit receipt, state transition and audit event together. Any error before commit rolls all three back.

## State policy

| Current state | Verified webhook | Result |
|---|---|---|
| pending | succeeded / failed | Apply terminal outcome |
| unknown | succeeded / failed | Resolve unknown outcome |
| succeeded | succeeded / failed | Preserve succeeded; record ignored event |
| failed | succeeded / failed | Preserve failed; record ignored event |

A successful outcome must include a non-empty external reference. An invalid signature, malformed event, missing operation, changed event payload, invalid transition, audit insert failure or commit failure must not leave a receipt that suppresses a retry.

## Concurrency and failure tests

- Same event ID + same payload concurrently: one application, one duplicate.
- Same event ID + different payload concurrently: one accepted receipt, one conflict.
- Distinct event IDs delivered out of order: terminal state never regresses and no contradictory transition is appended.
- Invalid signature: no receipt, state change or audit event.
- Failure while inserting the audit event or at transaction commit: no receipt or partial state transition survives.
- Replaying a committed event: no additional operation event.
- All tests use PostgreSQL and deterministic fake providers; no live provider, credentials or real funds.

## Boundaries

This package-level method does not register HTTP routes, modify OpenAPI, or define canonical public event names. Those shared integration files remain allocated to #232. No feature-acceptance flag or production provider enablement is part of this issue.


## Current module-private implementation (Issue #373)

The current issue branch implements `Store.ApplyPaymentWebhook` in `payment_webhook_application.go`:

1. Enforce a 1 MiB payload bound and canonical provider code.
2. Verify the provider signature and strict event fields before opening a database transaction.
3. Insert the immutable `payment_webhook_receipts` row (or lock and compare the existing SHA-256 payload hash).
4. Resolve the operation only by `provider_code` and the exact `operation_key`; lock that row.
5. Apply `pending → succeeded/failed` or `unknown → succeeded/failed` in the same transaction.
6. Append one immutable `provider_webhook` audit event. For already-terminal operations, append a `webhook_ignored` event without changing terminal state.
7. Commit receipt, operation transition and audit event together. Any failure rolls all new writes back.

A same-event/same-payload replay is acknowledged without a second audit event. A changed payload under the same provider/event ID conflicts. If a legacy receipt-only row exists without its corresponding application audit event, the atomic method completes the missing application instead of treating it as fully processed. The receipt-only `RecordPaymentWebhook` primitive is documented as legacy; new handlers must use `ApplyPaymentWebhook`.

The module-private tests cover successful and failed outcomes, duplicate and changed-payload delivery, invalid signatures, missing-operation rollback, unknown-outcome resolution, injected audit-insert rollback, concurrent duplicate/changed-payload races, and distinct out-of-order terminal deliveries.

This does not register an HTTP route, alter OpenAPI, publish a canonical cross-module event, enable a live provider, or move real funds. Shared route/OpenAPI/event registration remains #232-owned. Exact-head PostgreSQL, CI, Security and Work Item Guard results are still required before merge.


## Optional provider metadata and legacy recovery

A provider failure-code is optional metadata; a verified `failed` outcome remains valid when the provider omits it. A verified `succeeded` outcome requires a non-empty external reference to satisfy the existing payment-operation invariant. If a legacy receipt-only row exists with the same provider/event and payload hash but no matching application audit event, `ApplyPaymentWebhook` completes the operation transition and audit atomically rather than acknowledging the receipt as fully applied. Changed payload under the same event ID remains a conflict.
