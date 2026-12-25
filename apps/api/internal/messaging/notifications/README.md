# Notification outbox adapter

This package adapts canonical `notification.requested` outbox events to the provider-neutral notification adapter contract in `internal/outbox`. It implements `outbox.Publisher` and is intended to be composed with the existing leased `outbox.Worker` publisher chain. Delivery scope (tenant, recipient, market, locale and purpose) is explicit all the way to the adapter; adapters never infer a destination.

## Event contract

The versioned JSON Schema is published at `packages/contracts/events/notification.requested.v1.json`.

The outbox payload must be a validated v1 `outbox.DomainEvent` with:

- `type = notification.requested`;
- `aggregate.type = notification` and `aggregate.id = data.notification_id`;
- tenant identity in the canonical envelope;
- data containing only `notification_id`, `recipient_id`, `market_id`, `locale`, `purpose`, `class`, and an opaque JSON `payload`.

The event row's type and aggregate identity must exactly match the canonical envelope. Malformed, mismatched, or unsupported intents fail closed. Other event types are ignored so the publisher can be composed with existing publishers.

## Dispatch policy

- Transactional notifications require an explicitly configured transactional-preference reader. An unset preference is an error; an explicit opt-out suppresses delivery.
- Marketing notifications call the platform-owned `consent.Service.Require` at dispatch time for the exact tenant, recipient, market, locale, and purpose. Missing/revoked/stale consent suppresses delivery; an unavailable or unconfigured policy fails closed.
- Transactional preference never grants marketing consent, and marketing consent never enables transactional delivery.
- The notification adapter is injected and fakeable. `HTTPNotificationAdapter` provides an HTTPS-only bearer-authenticated webhook transport, disables redirects, sends `Notification.ID` as the idempotency key, and uses the outbox retry classifier for HTTP failures. No provider, credential, policy default, or production endpoint is configured here.

The generic outbox worker owns leases, at-least-once publication, stable outbox-row idempotency keys, bounded retries, and dead-letter transitions. The outbox worker composes this publisher only when `NOTIFICATION_DELIVERY_ENABLED=true` and both an HTTPS endpoint and bearer token are supplied. Transactional preferences are read from the durable, tenant/recipient/market/locale-scoped PostgreSQL projection. The authenticated customer/professional API at `PUT/GET /v1/notification-preferences` manages that projection; unset preferences never opt in. Every update appends an immutable audit event in the same transaction. Marketing consent remains exclusively in the platform-owned purpose-specific consent service and is checked against the exact current policy at dispatch time. Production delivery remains disabled by default.

## Verification

Unit tests cover exact-scope preference resolution, explicit opt-out suppression, unconfigured fail-closed behavior, malformed event rejection, and adapter delivery. PostgreSQL durability, lease, retry, dead-letter, replay, and concurrent-claim behavior remain owned by the shared outbox integration suite. The preference repository integration test verifies explicit opt-in/opt-out, recipient isolation, unset fail-closed behavior, and append-only audit history.


Notification adapters must use `Notification.ID` as their stable idempotency key. Replaying the same ID with the same payload must be acknowledged without repeating the external side effect; reusing the ID with a different payload must be rejected as a conflict. The integration suite exercises this contract with an idempotent fake adapter; it does not claim a live provider delivery.
