# PRO-003 — Professional offline capture and synchronization

## Ownership and integration boundary

PRO-003 owns the closed offline command contract, queue encryption format, dependency ordering, synchronization states and server replay semantics. CLIENT-002 owns Flutter presentation, secure-session UX and local queue lifecycle wiring. This package is a Go reference implementation of the protocol and server-side orchestration contract; it does not add Flutter UI or duplicate the CLIENT-002 shell.

The shared migration runner, mvp_http.go route registration, OpenAPI and shared persistence wiring are coordinated by Issue #232. PR #249 was closed without merge. Migration 036 is already allocated to the ledger TRUNCATE guard; the offline-sync migration number remains unallocated and must be selected by #232 from the current registry. This change deliberately does not add a migration, route registration, OpenAPI operation or shared store wiring. Production replay remains blocked until #232 allocates and merges the additive persistence/API integration.

## Permitted commands

A command is a closed object containing only:
- a 256-bit random idempotency key generated once and retained across retries;
- order, assignment and accepted-offer references from the last authenticated server snapshot (preconditions only; never authority);
- client creation timestamp, strictly increasing per-order sequence and optional prior-command dependency;
- one of: checklist item checked/unchecked, bounded plain-text work note, or the non-terminal accepted-to-in_progress status intent.

The server resolves identity, tenant, provider and assignment from the current authenticated principal and persisted records. Client references are compared with the current assignment; they never grant access.

The schema has no fields for bearer/refresh credentials, payment data, identity documents, evidence bytes/references, offer acceptance/decline, cancellation, completion approval, dispute resolution, safety escalation, settlement, payout, refund or other consequential actions. Notes are bounded and reject common credential, contact, payment, safety, evidence and URL patterns. This is defense in depth, not a guarantee that arbitrary prose is free of sensitive data; clients must warn against entering such data and logs must never include note bodies.

## Encrypted local queue

- Serialize only the closed command array; never serialize session tokens, cookies, payment data or raw evidence.
- Encrypt with AES-256-GCM using a fresh random nonce for every write.
- Keep the 32-byte encryption key in OS-provided secure storage, separate from the ciphertext. Never derive it from a password or store it alongside the queue.
- Envelope: four-byte POQ version magic, 12-byte GCM nonce, then authenticated ciphertext/tag. A fixed protocol AAD string binds the format/version.
- Maximum 100 queued commands, 50 commands per sync request, 256 KiB serialized queue and 8 KiB per command. Notes are at most 2 KiB; checklist identifiers at most 80 bytes.
- Authentication failure, unsupported envelope version, malformed payload or queue overflow fails closed; there is no plaintext fallback.
- Persist each generated idempotency key before any retry and never regenerate it for the same intent. Local pending is never rendered as server success.

The Go SealQueue/OpenQueue functions are the executable reference for this envelope. CLIENT-002 must implement the same format with platform secure storage and test cross-language compatibility before connecting the queue to Flutter.

## Sync contract

Each command is an independent atomic application unit, processed in supplied stable sequence. A batch may partially succeed. A command with a dependency is eligible only after that dependency is confirmed synced, either earlier in the batch or in the server idempotency journal. A failed dependency prevents later dependent commands from being applied. Independent commands may still succeed.

Every server application transaction must:
1. Recheck that the current authenticated session exists, is unexpired and is not revoked; never trust an offline session snapshot.
2. Resolve the current professional membership and tenant from the session; ignore/reject client-supplied tenant or identity attribution.
3. Lock and re-read the order and assignment. Require the exact assignment and accepted-offer references captured by the command to remain authoritative. Confirm offer acceptance was committed before its expiry; an expired/unaccepted offer cannot be replayed as accepted.
4. Revalidate current order status and the one allowed status intent. Checklist/note capture does not transition the order aggregate. Never use generic order transitions to smuggle terminal/consequential transitions into replay.
5. Re-run the owning Orders/Dispatch/Identity authorization checks and Finance/Trust restrictions inside the same transaction as idempotency claim and mutation.
6. Persist tenant, identity, idempotency key, canonical payload hash, state and result under a unique constraint. Same key + same hash returns the original committed result; same key + changed hash returns a typed conflict. Row/aggregate locks plus the unique constraint serialize concurrent sync attempts.
7. Commit one command at a time. Never acknowledge a command as synced before its transaction commits. Transient infrastructure errors remain pending and retry with the same key.

Typed outcomes are deterministic: pending (not attempted or retryable infrastructure failure), synced (committed or exact replay), conflict (stale assignment/order/offer, changed-payload key reuse or unsatisfied dependency), and rejected (revoked session, authorization denial, malformed command or prohibited financial/safety operation). Conflicts are visible and recoverable only by refreshing authoritative state and creating a new intent/key where appropriate; the old key/payload pair remains immutable.

## Required shared integration proposal for #232

Production persistence requires a new serialized migration after the currently open migration-036 proposal is reconciled. Proposed table: professional_offline_commands, with tenant/identity/session attribution, order/assignment/offer references, idempotency key, canonical payload hash, per-order sequence, dependency key, closed command type/payload, explicit state/result and server timestamps. Required uniqueness: (tenant_id, identity_id, idempotency_key) and (tenant_id, identity_id, order_id, sequence). Add tenant-scoped FKs, bounded payload checks and append-only command identity/payload fields; permit only the explicit pending-to-synced/conflict/rejected result transition. The exact migration number is intentionally unallocated.

Proposed authenticated endpoint: POST /v1/professional/offline-sync, max 50 commands/request, closed request schema, per-command outcomes and Cache-Control: private, no-store. Route registration and OpenAPI remain #232-owned. The adapter must implement the Applier interface in this package using a transaction per command and the revalidation sequence above.

## Verification boundaries

Package tests cover command allowlisting, bounds, encryption/tamper rejection, sequence/dependency order, stable payload hashes, explicit states, partial failure, dependency blocking, revocation classification and retryable failures. They do not prove PostgreSQL idempotency, tenant/session/assignment revalidation, migration constraints, HTTP authorization or concurrent database replay. Those tests are mandatory in the #232 integration slice before PRO-003 can be called production-complete.
