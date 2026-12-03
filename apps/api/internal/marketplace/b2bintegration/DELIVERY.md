# B2B webhook delivery service boundary

This package builds on the #296 token, authorization and HMAC signature primitives. It defines a bounded at-least-once delivery worker, payload-free operator inspection, reasoned dead-letter replay and a receiver-side durable event-ID claim contract.

## Required repository guarantees

The concrete PostgreSQL repository is implemented against the coordinator-allocated migration 059 schema. Its claim operation uses a transaction plus `FOR UPDATE SKIP LOCKED`, persists a lease token/expiry and claim audit, and selects only due non-terminal deliveries. Every result transition compares the lease token and writes the attempt plus state/audit atomically.

The schema proposal needs:
- tenant/subscription/event IDs, stable event type/schema version and exact minimized JSON payload bytes;
- delivery state, attempts, next-attempt time, lease token/expiry, created/updated timestamps and dead-letter/stopped state;
- append-only attempt rows with HTTP status/category, secret version and timestamps (never response body or secret);
- unique tenant + event ID receiver claims with expiry and a durable unique constraint;
- operator replay audit preserving the original event ID and payload.

Shared canonical outbox/event schema and migration allocation remain #232-owned. Migration 059 is already merged; this integration uses it and allocates no new migration.

## Delivery safety

Only HTTPS destinations accepted by the injected endpoint policy are contacted. Canonical event-type/schema payload validation is required before sending; redirects are not followed. Each attempt obtains the current versioned secret, signs the exact JSON payload bytes with the stable event ID and timestamp, and sends bounded headers/body. Secret material is cleared after use. Network/408/425/429/5xx failures retry with bounded exponential backoff and jitter; other 4xx/3xx responses dead-letter. Revoked/inactive subscriptions stop immediately.

Operator inspection returns a payload-free summary and bounded attempt metadata. Read and manage grants are distinct. Manual replay is limited to repository-authorized dead letters and must preserve event ID/payload. Receiver integrations must call `VerifyAndClaimReceiverEvent` before applying any side effect; the durable claim must outlive the signature validity window.

The current-main integration adds an idempotent canonical outbox fanout publisher, a mounted-file secret resolver, canonical payload validation, public-HTTPS/DNS-pinned outbound transport, and delivery/health metrics in the existing `outbox-worker` process. The B2B delivery feature is disabled by default. No live endpoint, credential bytes, or production feature activation is enabled.


## Current-main PostgreSQL repository implementation

`delivery_postgres.go` implements `DeliveryRepository` and `EventClaimStore` against coordinator-owned tables. Claims use a transaction with `FOR UPDATE SKIP LOCKED`, unique random lease tokens and bounded lease expiry. Every outcome transition compares the current lease token and unexpired lease and commits the attempt row plus delivery state atomically. Dead-letter replay rechecks the active operator membership and `b2b:webhooks:manage` grant inside the transaction, requires an active subscription, preserves the event ID, exact payload bytes and subscription binding, and appends a separate replay audit. Receiver claims use a tenant/event unique constraint and fail closed on duplicates.

The claim query intentionally includes due deliveries whose subscription has since been revoked. The worker must re-read the subscription before sending and mark the delivery stopped; filtering revoked subscriptions out at claim time would strand their pending rows indefinitely. No delivery payload, receiver response body, secret or signing material is written to attempt/audit records.

## Existing coordinator-owned schema (migration 059)

Issue #232 allocated migration 059 and owns canonical outbox linkage and process registration. The existing schema is:

- `b2b_webhook_subscriptions`: tenant-scoped subscription ID, HTTPS endpoint, active/revoked state, externally managed secret reference/version metadata and timestamps. Never store secret bytes.
- `b2b_webhook_deliveries`: tenant/subscription/event IDs, stable event type/schema version, exact minimized payload bytes, state (`pending`, `leased`, `retry`, `delivered`, `dead_letter`, `stopped`), `attempts_since_replay`, monotonic `total_attempts`, next-attempt time, lease token/expiry and timestamps. Unique (tenant, subscription, event ID); composite tenant/subscription foreign key.
- `b2b_webhook_delivery_attempts`: append-only attempt number, start/finish time, HTTP status, failure category and secret version. Never persist response bodies or secret material. Unique (delivery, lifetime attempt number). Replay resets only `attempts_since_replay`; it never resets or deletes attempt history.
- `b2b_webhook_delivery_replay_events`: append-only operator identity, bounded reason and timestamp; replay never mutates event ID/payload/subscription.
- `b2b_webhook_receiver_event_claims`: unique (tenant, event ID), expiry and created time; durable claim is committed before receiver side effects.

The schema enforces tenant-safe composite foreign keys, state/lease consistency, bounded payload size, append-only attempt/replay evidence and indexes for due-delivery/tenant lookups. It also allowlists `b2b:webhooks:manage` without implicitly granting it.

## Outbox fanout and activation gates

The existing outbox worker now composes its generic HTTP publisher (when configured) with `b2bintegration.OutboxPublisher`. The B2B publisher skips legacy non-canonical outbox rows, accepts only canonical version-1 tenant events (legacy, incomplete and unsupported-version rows are skipped for B2B while the generic outbox publisher continues), enforces an explicit event-type allowlist, preserves the exact canonical payload bytes, and inserts one idempotent delivery per active tenant subscription (bounded to 500 active subscriptions per tenant/event). Retries with the same tenant/subscription/event identity are no-ops only when the event type, schema version and exact payload bytes match; a changed payload is rejected.

B2B delivery remains **disabled by default**. Enabling it requires all of the following deployment settings:
- `B2B_WEBHOOK_DELIVERY_ENABLED=true`
- `B2B_WEBHOOK_COMPATIBILITY_EVIDENCE_REF` pointing to an accepted comment on #626
- `B2B_WEBHOOK_SECRET_LIFECYCLE_EVIDENCE_REF` pointing to accepted owner/rotation/recovery evidence on #747
- `B2B_WEBHOOK_ALLOWED_EVENT_TYPES` containing an explicit comma-separated event allowlist approved by the adopter (no wildcard)
- `B2B_WEBHOOK_SECRET_DIR` pointing to the read-only mounted secret directory (Compose maps host path `B2B_WEBHOOK_SECRET_HOST_DIR`, default `./b2b-webhook-secrets`, to `/run/secrets/b2b-webhooks`)

Each subscription uses a file named `<subscription-id>.json` with only `version` and `value_base64` fields, for example:

```json
{"version":"v2","value_base64":"<base64-encoded-secret-bytes>"}
```

Files must be regular, non-symlink, not group/world writable, and contain at least 32 secret bytes. The resolver reads the current file on each attempt, so the secret manager can atomically rotate versions without storing secret bytes in PostgreSQL or restarting the process. Secret values and payloads are never logged. The outbound policy permits HTTPS on port 443 only, rejects private/reserved DNS results, pins the actual TCP connection to a freshly validated public IP (mitigating DNS rebinding), and does not follow redirects.

The existing outbox worker exposes loopback-only `/healthz`, `/readyz` and `/metrics` endpoints by default at `127.0.0.1:9091`. When B2B delivery is enabled, readiness requires a successful worker poll within the last 30 seconds. Metrics are aggregate only (due, leased, delivered, retry, dead-letter and stopped); no tenant IDs, endpoints or payloads are labels. `infra/compose.production.yml` mounts the secret directory read-only, adds a readiness probe, and keeps the B2B flag false by default.

Until #626 consumer compatibility and #747 signing-secret ownership/rotation/recovery evidence are accepted, do not set the enable flag or send production tenant events. No provider credential or secret is to be pasted into GitHub, CI logs or chat.
