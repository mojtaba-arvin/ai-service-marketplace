# Finance order/payment attribution

- Status: implementation proposal for Issue #595; merge and maintainer acceptance pending
- Migration: `042_order_payment_attribution.sql`
- Related: #232, #386, #590, #595, #596, #597, #11, #12
- Builds on ADR 0006 and the immutable payment/ledger contracts in migrations 011/012.

## Source boundary

A payment operation is order-attributed only when its order and tenant are bound explicitly at creation by the Store from the authenticated customer Actor and the persisted order. Request JSON never supplies tenant, market, amount, currency or attribution IDs. Generic non-order operations and all historical operations remain unattributed.

The operation's `(order_id, tenant_id)` pair is nullable and all-or-nothing, with a composite foreign key to `orders(id, tenant_id)`. Both fields are immutable after insertion. A capture must be bound to a same-tenant order owned by the authenticated customer, and the customer membership row is held with a share lock through operation creation.

## Eligibility

Only a `capture` operation can become the source. It must be successful, and the order must be in `requested`, `accepted`, `in_progress` or `completed`; `cancelled` and `disputed` orders fail closed. Order amount and currency are the authoritative snapshot used to create the capture operation.

The order's two-letter `country_code` must resolve to an existing market code, and that market's canonical currency must equal the order currency. The market need not remain enabled after the order was placed: disabling a market stops new bookings but must not strand an existing valid obligation. Missing market or currency mismatch denies attribution; no country, market or currency default is inferred.

Attribution requires the exact immutable `payment_ledger_links` row for the operation and journal. The journal currency and both debit and credit totals must equal the order amount and currency. No amount, customer identity, provider reference, description or timestamp heuristic is used.

## Idempotency and immutability

- A provider/idempotency-key replay must preserve operation type, amount, currency, tenant and order; a changed order or payload conflicts.
- At most one capture per order may be pending, unknown or successful. A known failed capture releases the slot for a new idempotency key. An unknown outcome blocks a second capture until reconciliation resolves it.
- Exactly one attribution is allowed per tenant/order, capture operation and journal. Identical replay returns the same opaque attribution ID; a competing source fails closed.
- The attribution row and its `attributed` evidence event are append-only. UPDATE, DELETE and TRUNCATE are rejected. The database trigger rechecks capture state, order state, amount/currency, market mapping and exact balanced ledger link before insertion.

## Rollback and operational boundary

This is an additive, forward-only migration. Rollback is application-first: disable order-capture attribution and any consumer of the attribution read model, but retain the nullable operation columns, foreign keys, attribution rows and append-only evidence. Do not delete, rewrite or backfill legacy payment/order/ledger records. Physical removal requires a separate reviewed migration after proving there are no dependent records and the feature is retired.

No provider call, authorization/capture execution, journal posting, refund, payout, settlement or money movement is implemented here. #596 owns explicit cash account mappings; #597 owns atomic applications and compensating reversals; #598 owns authenticated Finance lifecycle routes/OpenAPI. No feature acceptance flag is changed.
