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
