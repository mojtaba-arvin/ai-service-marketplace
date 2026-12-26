# Growth recurrence worker

The worker is the execution boundary for Growth-owned schedule occurrences. It
claims due work through the PostgreSQL repository, revalidates purpose-specific
consent, resolves the exact customer-approved fulfillment context, creates
orders through the Orders-owned transaction boundary, and advances the cursor
only after the idempotent order has committed.

## Safety contract

- The process is opt-in. The production Compose service is behind the
  `growth-recurrence` profile and `GROWTH_RECURRENCE_WORKER_ENABLED` defaults
  to `false`.
- An existing order for an occurrence is replayed and completed before mutable
  consent or fulfillment sources are consulted. Replay never creates a second
  order and remains possible after a later context edit.
- For a new order, `consent.Service.Require` runs after claim and again
  immediately before the Orders command. Missing, revoked, stale, or mismatched
  consent blocks the occurrence and cannot create an order.
- A recurrence policy pins a customer-selected order snapshot through
  `fulfillment_context_order_id` and the exact `geography_catalog_version`.
  Orders resolves the context from that order's immutable address snapshot,
  area codes, service-form version, and answer row. Growth stores only those
  opaque references; it never duplicates raw address or answer data.
- The context order must belong to the same customer, tenant, market, and menu
  as the subscription. Its saved-address row must still match the approved
  snapshot. The exact geography catalog version and codes must remain valid.
  A changed address, unavailable form/answer version, missing order, or catalog
  mismatch is stale context and fails closed. There is no fallback to a current
  address, latest form, inferred area, or default answer.
- Changing fulfillment context requires a new customer-approved policy and
  subscription. Existing policies never silently move to a newer context.
- Every recurring order is linked to its exact `growth_occurrence_id`; a unique
  database index prevents two orders for one occurrence. The Orders transaction
  verifies the current worker lease, policy context, subscription customer,
  pinned price/menu, occurrence idempotency key, and scheduled instant before
  inserting the order.
- Orders revalidates the same context and saved-address snapshot inside the
  transaction that serializes subscription state and creates the order.
- If Pause wins after an occurrence is claimed, its lease is released back to
  pending without consuming a retry attempt. A rapid resume is handled from the
  Pricing transition audit. Cancel does not release the occurrence for retry.
- Occurrences that had no durable record and became due inside a completed
  pause interval are advanced to the first recurrence strictly after resume.
  The immutable `growth_occurrence_skips` ledger records the skipped ordinal
  range and exact pause/resume interval. Existing pending/retryable occurrences
  are never skipped.
- Retry attempts and delays use the named, versioned policy below. No retry,
  timezone, consent, address, or form defaults are inferred.

## Worker configuration

The binary remains disabled unless `GROWTH_RECURRENCE_WORKER_ENABLED=true`.
When enabled, all of the following must be supplied explicitly:

- `DATABASE_URL`
- `GROWTH_RECURRENCE_WORKER_ID`
- `GROWTH_RECURRENCE_WORKER_BATCH_SIZE` (1–1000)
- `GROWTH_RECURRENCE_WORKER_LEASE_SECONDS` (1–3600)
- `GROWTH_RECURRENCE_WORKER_POLL_INTERVAL_SECONDS` (1–3600)
- `GROWTH_CONSENT_POLICY_FILE`: an operator-mounted JSON document containing
  a non-empty `policies` array containing a current published policy for the
  exact purpose `recurring_service_fulfillment` and the approved market/locale.

The policy registry is deployment input. The repository does not ship legal
text, invent a consent purpose, or enable a consent policy by default. An
invalid or absent registry prevents the enabled worker from starting.

The geography directory must contain a valid market JSON catalog for every
current recurrence policy market, and each approved locale must be listed in
that catalog. The repository intentionally ships only the catalog schema and
operator guidance, not real-world country/region/city/area data. Missing or
invalid catalogs prevent worker startup.

For Docker Compose, copy `.env.example` to `.env`, provide the adopter-managed
consent policy file and geography directory through
`GROWTH_CONSENT_POLICY_FILE_HOST` and `GROWTH_GEOGRAPHY_CATALOG_DIR_HOST`, then
start the opt-in profile with:

```sh
docker compose --profile growth-recurrence up --build growth-recurrence-worker
```

The profile is not enabled by default. Do not commit the consent registry,
legal policy text, customer data, or adopter geography datasets.

## Retry policy

Recurring order creation uses the explicit, versioned
`growth-order-create-v1` policy. It permits at most five total attempts; retry
delays are 1, 2, 4 and 8 minutes, with a 16-minute cap. The occurrence
idempotency key is reused for every retry. The worker rejects unversioned or
differently configured retry policies.

## Verification

Unit tests cover competing workers, existing-order replay, pause-aware lease
release, quick-resume races, consent revocation during fulfillment resolution,
immediate pre-order consent revalidation, and missing/invalid context. The
PostgreSQL integration test covers cursor advancement, immutable context
resolution, stale-address fail-closed behavior, idempotent replay, pause/resume
retry accounting, and audited skipping of missed occurrences.
