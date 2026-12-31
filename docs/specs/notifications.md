# Notification delivery

## Maintainer acceptance — 2026-12-31

MSG-001/002/003/005 are accepted after PR #1194 PostgreSQL outbox/consumer coverage and the notification publisher/preferences implementation in PRs #953 and #1057. The exact-head and current-main PostgreSQL race tests, integration checks and Security evidence are recorded in feature_list.json and Issue #12. MSG-004 chat and MSG-006 voice remain outside this notification slice. Delivery remains fail-closed and default-off; no provider endpoint, token or marketing producer is enabled.

## Scope and separation

The notification package is a provider-neutral adapter behind the leased transactional outbox. It does not own recipient identity, contact discovery, market selection, or marketing consent.

Transactional notification preferences are stored separately from marketing consent. The preference key is recipient-wide within a tenant and market: `tenant_id`, `subject_identity_id`, `market_id`, and the market's persisted `default_locale`. Both active customer and professional identities can manage their own preference. An absent row is `configured=false` with `preference=null`; it is not an implicit opt-in or opt-out.

Marketing remains purpose-scoped through the existing consent service. No marketing producer is added by this work.

## Self-service API

- `GET /v1/notification-preferences?market_id=DE&locale=de`
- `PUT /v1/notification-preferences` with `market_id`, `locale`, and explicit boolean `enabled`.

The authenticated customer or professional identity and tenant are derived from the session. Request bodies cannot override recipient or tenant identifiers. The market must be enabled, and the supplied locale must exactly match the persisted `markets.default_locale`; the API does not infer a locale from request headers, phone numbers, device settings, or country heuristics.

The response always includes `configured` and `preference`. An unconfigured preference is represented as `preference: null`. A stored `false` is an explicit opt-out; a stored `true` is an explicit opt-in.

## Transactional event producers

The producers append `notification.requested` in the same database transaction as the domain event and state mutation:

| Domain event | Recipient | Purpose |
| --- | --- | --- |
| `order.cancelled` | Customer identity on the order | `order.cancellation` |
| `provider.booking_cancelled` | Identity on the booked provider profile | `provider.booking_cancellation` |
| `dispatch.offer_created` | Identity on the provider profile for that offer | `dispatch.offer_created` |

The event class is `transactional`. Its payload contains only the relevant resource identifiers and status/expiry metadata. Phone numbers, email addresses, physical addresses, access tokens, and raw personal data are prohibited. The locale is read only from the market's configured default locale; if that locale is absent or invalid, no notification intent is appended.

The outbox row ID is the stable publication idempotency key. The notification ID is stable across provider retries.

## Delivery and fail-closed behavior

The production outbox worker routes `notification.requested` only to the notification publisher. It is never passed to the generic outbox HTTP publisher or the B2B webhook publisher.

Notification delivery is disabled by default. It requires all of:

- `NOTIFICATION_DELIVERY_ENABLED=true`
- an HTTPS `NOTIFICATION_DELIVERY_URL`
- a non-empty `NOTIFICATION_DELIVERY_TOKEN`
- the durable preference repository backed by the same PostgreSQL database.

When delivery is disabled, or when no explicit transactional preference exists yet, the event is deferred: its lease is released, `next_attempt_at` is advanced, and the attempt counter is not incremented. The event remains durable and can be delivered after configuration or an explicit preference is added. An explicit opt-out is acknowledged without sending. Provider errors use the existing bounded retry/dead-letter policy.

No provider endpoint or credential is enabled by this change.

## Persistence and identity erasure

Migration 079 creates the recipient-scoped preference table and immutable change history. Preference and audit rows cascade when the subject identity is erased, in accordance with the identity-erasure policy. Direct mutation of audit rows remains prohibited; only the identity-erasure FK cascade may remove them.
