# Growth recurrence worker

The worker package is a dedicated execution boundary for Growth-owned schedule
occurrences. It claims due work through the PostgreSQL repository, revalidates
purpose-specific consent, resolves an explicit fulfillment context, creates
orders only through the Orders-owned transaction boundary, and advances the
cursor only after the exact idempotent order has been committed.

## Safety contract

- The process is opt-in. The production Compose service is behind the
  `growth-recurrence` profile and `GROWTH_RECURRENCE_WORKER_ENABLED` defaults
  to `false`.
- Every new occurrence calls `consent.Service.Require` after claim and again
  immediately before the order command. A missing, revoked, stale, or
  mismatched grant blocks the occurrence and cannot create an order.
- Fulfillment context is an injected port. The worker does not infer a service
  area from an address, choose a default address, copy a previous order, or
  invent form answers. Missing or invalid country/region/city/area/address
  context is terminally failed closed without creating an order.
- Orders retains the Pricing subscription row lock and checks active state in
  the same transaction as order/outbox creation. If Pause or Cancel wins that
  lock, the worker creates no order and leaves the lease to expire. This avoids
  choosing a Resume/catch-up policy implicitly.
- A created order is completed through `CompleteOccurrence`; a retry reuses
  the same occurrence idempotency key and pinned subscription price snapshot.
- Retry attempts and delays are explicit worker configuration; no silent
  policy defaults are introduced.

## Production activation gate

Issue #869 remains a maintainer-owned product decision before production
activation. In particular, the fulfillment-context source has not yet been
selected. The binary therefore exits fail-closed if explicitly enabled without
an approved adapter. This does not block compiling, testing, or merging the
worker execution boundary.

The worker-level tests cover competing workers, Pause/Cancel winning the order
transaction race, consent revocation during fulfillment resolution, immediate
pre-order consent revalidation, and missing/invalid fulfillment context.


### Retry policy

Recurring order creation uses the explicit, versioned `growth-order-create-v1` policy. It permits at most five total attempts; retry delays are 1, 2, 4 and 8 minutes, with a 16-minute cap. The occurrence idempotency key is reused for every retry. The worker rejects unversioned or differently configured retry policies; no deployment default is inferred.
