# Notification preferences and delivery

## Scope and separation

The generic transactional outbox and canonical `notification.requested` event contract are shared foundations. This feature adds the notification-specific durable transactional preference, authenticated customer/professional preference API, transactional producers, and optional notification publisher composition.

Transactional notification preference and marketing consent are separate authorities:

- Transactional delivery is permitted only when the recipient has an explicit preference for the exact tenant, market and locale scope and its value is `true`.
- An unset transactional preference is not an opt-in. Suspended, revoked, or missing customer membership also makes the preference unavailable.
- Marketing delivery is permitted only by the platform consent service's current purpose-specific consent for the exact tenant, recipient, market, locale and purpose. A transactional preference never grants marketing consent.
- No locale, market, tenant, recipient or purpose fallback is allowed.

## Durable transactional preference

Migration `079_notification_preferences.sql` creates:

- `notification_transactional_preferences`: current projection keyed by tenant, subject identity, market and locale. Reads and writes require an active customer or professional membership; identity erasure cascades the preference.
- `notification_transactional_preference_events`: append-only audit events. The projection update and event append occur in one PostgreSQL transaction.

The authenticated customer/professional API is:

- `GET /v1/notification-preferences?market_id=DE&locale=de`
- `PUT /v1/notification-preferences` with `market_id`, `locale`, and explicit boolean `enabled`.

Tenant and recipient identity are derived from the authenticated active customer or professional membership, never from request data. The market must be enabled and the locale must exactly equal its persisted default locale. Responses are private and non-cacheable. No preference is created by a read.

## Transactional producers

- `order.cancelled` creates an `order_updates` notification for the order's customer identity.
- `provider.booking_cancelled` creates a `booking_updates` notification for the identity resolved from the booked provider profile.
- `dispatch.offer_created` creates a `dispatch_offers` notification for the identity resolved from each offer's provider profile.

All producer intents are appended in the same PostgreSQL transaction as the domain event and state mutation. The recipient is resolved from authoritative order/booking/offer rows; the locale is the market's persisted default locale only. If that locale is unavailable, no notification is emitted. Payloads contain only the event-specific minimal identifiers/status/expiry.

## Worker activation

The existing leased outbox worker composes the notification publisher only when `NOTIFICATION_DELIVERY_ENABLED=true`. Activation then requires:

- `NOTIFICATION_DELIVERY_URL`: HTTPS endpoint.
- `NOTIFICATION_DELIVERY_TOKEN`: non-empty bearer credential.
- `CONSENT_POLICIES_JSON`: explicitly published consent policies for marketing delivery. An empty registry denies all marketing delivery.

The worker still uses the canonical outbox row ID for transport idempotency and the notification ID for provider idempotency. Provider redirects are disabled. The production Compose profile defaults notification delivery to disabled and does not require notification credentials unless explicitly activated.

## Verification

PostgreSQL integration tests verify unset preferences fail closed, exact-scope explicit opt-in and opt-out, recipient isolation, and immutable audit events. Existing notification publisher tests verify exact-scope marketing consent, adapter idempotency, and separation of transactional preference from marketing consent. The repository's full migration runner verifies migration ordering and replay behavior.
