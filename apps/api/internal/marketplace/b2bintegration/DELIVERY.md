# B2B webhook delivery service boundary

This package builds on the #296 token, authorization and HMAC signature primitives. It defines a bounded at-least-once delivery worker, payload-free operator inspection, reasoned dead-letter replay and a receiver-side durable event-ID claim contract.

## Required repository guarantees

The concrete PostgreSQL repository is a separate persistence slice owned by B2B delivery and coordinated through #232. Its claim operation must use a transaction plus `FOR UPDATE SKIP LOCKED`, persist a lease token/expiry and claim audit, and select only due non-terminal deliveries for active subscriptions. Every result transition must compare the lease token and write the attempt plus state/audit atomically.

The schema proposal needs:
- tenant/subscription/event IDs, stable event type/schema version and exact minimized JSON payload bytes;
- delivery state, attempts, next-attempt time, lease token/expiry, created/updated timestamps and dead-letter/stopped state;
- append-only attempt rows with HTTP status/category, secret version and timestamps (never response body or secret);
- unique tenant + event ID receiver claims with expiry and a durable unique constraint;
- operator replay audit preserving the original event ID and payload.

Shared canonical outbox/event schema and migration allocation remain #232-owned. No migration number is allocated by this package.

## Delivery safety

Only HTTPS destinations accepted by the injected endpoint policy are contacted. Canonical event-type/schema payload validation is required before sending; redirects are not followed. Each attempt obtains the current versioned secret, signs the exact JSON payload bytes with the stable event ID and timestamp, and sends bounded headers/body. Secret material is cleared after use. Network/408/425/429/5xx failures retry with bounded exponential backoff and jitter; other 4xx/3xx responses dead-letter. Revoked/inactive subscriptions stop immediately.

Operator inspection returns a payload-free summary and bounded attempt metadata. Read and manage grants are distinct. Manual replay is limited to repository-authorized dead letters and must preserve event ID/payload. Receiver integrations must call `VerifyAndClaimReceiverEvent` before applying any side effect; the durable claim must outlive the signature validity window.

This PR contains the module-private worker/service contract and fake receiver tests only. No real endpoint, credential, outbox sink or production feature activation is enabled.


## Current-main PostgreSQL repository implementation

`delivery_postgres.go` implements `DeliveryRepository` and `EventClaimStore` against coordinator-owned tables. Claims use a transaction with `FOR UPDATE SKIP LOCKED`, unique random lease tokens and bounded lease expiry. Every outcome transition compares the current lease token and unexpired lease and commits the attempt row plus delivery state atomically. Dead-letter replay rechecks the active operator membership and `b2b:webhooks:manage` grant inside the transaction, requires an active subscription, preserves the event ID, exact payload bytes and subscription binding, and appends a separate replay audit. Receiver claims use a tenant/event unique constraint and fail closed on duplicates.

The claim query intentionally includes due deliveries whose subscription has since been revoked. The worker must re-read the subscription before sending and mark the delivery stopped; filtering revoked subscriptions out at claim time would strand their pending rows indefinitely. No delivery payload, receiver response body, secret or signing material is written to attempt/audit records.

## Coordinator-owned schema proposal (no migration number reserved here)

Issue #232 owns migration numbering, canonical outbox linkage and worker registration. The proposed schema is:

- `b2b_webhook_subscriptions`: tenant-scoped subscription ID, HTTPS endpoint, active/revoked state, externally managed secret reference/version metadata and timestamps. Never store secret bytes.
- `b2b_webhook_deliveries`: tenant/subscription/event IDs, stable event type/schema version, exact minimized payload bytes, state (`pending`, `leased`, `retry`, `delivered`, `dead_letter`, `stopped`), `attempts_since_replay`, monotonic `total_attempts`, next-attempt time, lease token/expiry and timestamps. Unique (tenant, subscription, event ID); composite tenant/subscription foreign key.
- `b2b_webhook_delivery_attempts`: append-only attempt number, start/finish time, HTTP status, failure category and secret version. Never persist response bodies or secret material. Unique (delivery, lifetime attempt number). Replay resets only `attempts_since_replay`; it never resets or deletes attempt history.
- `b2b_webhook_delivery_replay_events`: append-only operator identity, bounded reason and timestamp; replay never mutates event ID/payload/subscription.
- `b2b_webhook_receiver_event_claims`: unique (tenant, event ID), expiry and created time; durable claim is committed before receiver side effects.

The migration must enforce tenant-safe composite foreign keys, state/lease consistency, bounded payload size, append-only attempt/replay evidence and indexes for due-delivery/tenant lookups. It must also allowlist `b2b:webhooks:manage` without implicitly granting it. The module-private repository does not allocate or modify a migration. Until #232 allocates and merges the schema plus canonical outbox/worker integration, no delivery is deployable and no external endpoint or real secret may be activated.
