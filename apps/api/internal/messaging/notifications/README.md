# Notifications

This package implements provider-neutral `notification.requested` publication and delivery through the leased outbox worker.

- Transactional preferences are recipient-wide per tenant, subject identity, market, and persisted market default locale.
- Active customers and professionals can manage their own preference through `GET/PUT /v1/notification-preferences`.
- An absent preference is unconfigured and never implies opt-in.
- Marketing consent remains separate and purpose-scoped through the platform consent service.
- Domain producers append minimal notification intents in the same transaction as order cancellation, provider booking cancellation, and dispatch offer creation.
- The worker routes notification events exclusively to this publisher; they never reach the generic HTTP or B2B publisher.
- Disabled delivery and missing explicit preferences defer outbox events without consuming retry attempts.
- Production delivery remains disabled unless the explicit enable flag, HTTPS endpoint, credential, and durable preference store are configured.

The event payload contains resource identifiers only. Recipient contact data is resolved by the delivery adapter and must not be copied into the outbox event. Market locale comes only from `markets.default_locale`; there is no header, phone, device, or country-based fallback.
