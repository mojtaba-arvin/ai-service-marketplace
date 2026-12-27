# Identity retention and cleanup contract

**Status:** normative design contract; implementation delivered by PRs #880, #881, #882 and #929. The bounded one-shot cleanup executor exists, but destructive execution remains disabled unless an explicit adopter policy and execution opt-in are supplied. No scheduler or default retention period is enabled.

## Policy ownership

Identity data retention is adopter-governed. The platform must not invent a universal duration, infer a jurisdiction, or silently apply a default. Each deletable record class requires an explicit policy identifier/version and a positive retention rule supplied by the deployment owner. Missing, malformed, contradictory or unsupported policy disables destructive cleanup and is surfaced as an unconfigured operational state.

A policy change is prospective unless the adopter explicitly approves a separate backfill/reclassification operation. Changing a duration must not silently make existing records eligible for deletion.

## Record-class boundaries

| Record class | Cleanup boundary |
|---|---|
| OTP challenges | Eligible only after terminal/expired state and the explicitly configured challenge retention interval. Preserve unresolved challenge state and rate-limit evidence until policy says eligible. |
| Auth sessions | Eligible only when expired or revoked, outside any active refresh/replay window, and after the configured session evidence interval. Never delete an active or unexpired session. |
| Device registrations | Not eligible while any session references the device. User-visible device inventory is not deleted merely because a session expires; it requires its own explicit policy and safe reference check. |
| Phone identities | Never auto-delete in this cleanup slice. Membership, order, audit and other business references may depend on the identity. Privacy erasure/anonymization belongs to #233 and requires a separate module-owned reference-resolution plan. |
| Tenant memberships | Never auto-delete. Membership state and historical authorization provenance belong to #639. |
| Immutable security/audit events | Never delete through the identity cleanup worker. Their own retention/legal-hold policy must be separately approved and coordinated with audit/backup ownership. |

The initial implementation should prefer OTP challenges and terminal sessions only. Device rows, phone identities, memberships and immutable audit remain excluded until a separate dependency and policy review explicitly authorizes them.

## Eligibility and dependency checks

A cleanup candidate must satisfy all of the following in the same database transaction:
- the record is in an allowed terminal state;
- the explicit policy ID/version exists and is active for that record class;
- the configured retention boundary has elapsed according to the database clock;
- the record is not referenced by an active session, unresolved replay family, pending workflow, audit foreign key or other protected dependency;
- the policy version used for eligibility is recorded with the cleanup outcome.

Do not infer eligibility from creation time alone when the authoritative terminal/expiry timestamp exists. Do not treat a missing timestamp as old. Do not use client clocks.

## Bounded, resumable execution

### Read-only preview behavior

The preview uses a read-only repeatable-read transaction and one database transaction timestamp. It applies a per-record-class candidate limit, reports truncation explicitly, and returns only aggregate counts by fixed class and finite reason code. It must not return record IDs, phone values, OTPs, token hashes, device identifiers or raw provider errors.

OTP issuance currently counts every challenge created in the preceding one-hour window, regardless of consumed/invalidated state. A challenge inside that existing rate-limit evidence window is therefore protected from cleanup even when its terminal-state retention interval has elapsed.

Auth sessions are evaluated as complete families. The preview uses the latest family terminal timestamp and maximum refresh expiry; any active family member, open replay window, offline-command foreign-key reference, cross-family replacement reference, missing offline-command reference registry, or unknown external foreign key preserves the family. An incomplete dependency inventory is not interpreted as an unreferenced row.

The worker must:
- refuse destructive mode when any required policy is absent or invalid;
- support a read-only preview/dry-run that reports counts by fixed record class and outcome, never identity or phone values;
- claim a bounded batch with row locks and SKIP LOCKED;
- persist a claim/attempt and append-only cleanup audit before destructive I/O;
- use a stable claim token/lease so a crashed worker can be resumed safely;
- commit each bounded batch independently, retry transient failures, and make repeated execution idempotent;
- expose counts for eligible, skipped, deleted, retried and failed records using finite labels;
- never hold a transaction open across remote calls or wait on external services.

No bulk unbounded DELETE, cascade into business records, truncate, or silent ignore-on-error is allowed. A failed audit write prevents deletion. A failed delete remains retryable and visible.

## Immutable cleanup evidence

Use an append-only identity cleanup event table for policy version, record class, opaque record reference/digest, eligibility outcome, action, bounded reason code, claim/attempt ID, worker version and database timestamp. Avoid phone numbers, OTP values, token digests, raw provider errors, request bodies and other PII. The event table must reject UPDATE, DELETE and TRUNCATE. Preserve enough evidence to explain why a record was considered eligible without retaining the deleted secret or personal payload.

Cleanup audit retention is not defined by this worker. It remains immutable until an explicit, separately approved audit-retention policy is supplied.

## Backup and restore

A cleanup policy is not a backup policy. The worker must not purge database backups, WAL archives, evidence volumes, key rings or off-host snapshots. Document the backup set and restore point used by the adopter; require a restore rehearsal before enabling destructive cleanup in production. A restore must preserve cleanup audit and policy version provenance. Do not claim that deleting a live row removes every backup copy.

## Shared integration ownership

Issue #232 owns migration numbering, migration-runner registration, shared route/OpenAPI and shared persistence wiring. On 2026-12-17, #232 allocated migration 071 and its migration-runner registration exclusively to #662. Issue #662 owns the policy semantics, eligibility rules, worker behavior, bounded execution, audit and PostgreSQL evidence. No HTTP route, OpenAPI, event schema or feature acceptance change is allocated.

Coordinate #639 membership lifecycle and #233 privacy export/deletion. Do not delete phone identities or memberships as a shortcut for privacy erasure; do not duplicate export artifact or trusted-device workflows.

## Required verification

- Missing/invalid policy causes destructive mode to fail closed.
- Explicit policy version selection and prospective policy-change behavior.
- Exact retention boundary immediately before/at/after the database-clock cutoff.
- Active, unexpired, replay-window and referenced-session protection.
- OTP challenge terminal/expiry eligibility and rate-limit evidence preservation.
- Device/identity/membership/audit exclusion negatives.
- Concurrent workers, SKIP LOCKED, lease expiry, crash/resume, retry and idempotent repeated runs.
- Audit insert failure rolls back deletion; append-only triggers reject UPDATE/DELETE/TRUNCATE.
- Bounded batch size and finite telemetry labels; no PII in logs or metrics.
- Backup/restore preserves policy and cleanup provenance.
- Exact-head PostgreSQL integration, CI, Security and Work Item Guard checks.

A merged design document or implementation PR is not feature acceptance. Do not edit feature_list.json acceptance fields.


## Operator preview command

Run from `apps/api` with an explicitly approved adopter policy file:

```sh
DATABASE_URL="$IDENTITY_RETENTION_READONLY_DATABASE_URL" \
IDENTITY_RETENTION_POLICY_FILE="/secure/path/identity-retention-policy.json" \
go run ./cmd/identity-retention-preview
```

Optionally set `IDENTITY_RETENTION_PREVIEW_LIMIT` to an integer from 1 through 10000; the default is 500 candidates per record class. This is only a scan bound, not a retention duration. The command exits non-zero if the database URL, policy path, policy document or limit is missing/invalid, and emits aggregate JSON only after a successful read-only preview. Use a database role restricted to the required SELECT permissions. The command cannot claim, mutate, audit or delete records.


## Implementation evidence — Issue #662

- Policy parser/evaluator: PR #880.
- Read-only bounded aggregate preview: PR #881.
- Explicit policy-file preview CLI: PR #882.
- Bounded resumable claim/lease cleanup executor, append-only outcomes and migration 071: PR #929 (merged 2026-12-17).
- Exact-head Repository Verification, PostgreSQL/browser/backup-restore E2E, Full Compose, production image builds, Security and Work Item Guard passed for the executor. The one-shot command is opt-in; no production scheduler or retention duration is enabled.

## Implementation checkpoint — Issue #662

- Migration 071 defines bounded claim/lease records and append-only cleanup outcome evidence.
- The one-shot operator command requires an explicit adopter policy file and the exact `IDENTITY_RETENTION_CLEANUP_EXECUTE=true` opt-in. It processes one bounded batch; it is not a scheduler or production worker.
- Claim and execution paths re-evaluate candidates under row locks. The audit insert and destructive statement share one transaction.
- OTP candidates retain the existing one-hour issuance-rate-limit evidence window. Session families fail closed when the offline-command reference registry or its expected foreign key is unavailable, or when other external references are detected.
- Production activation remains disabled. No retention period, legal rule, worker schedule, route, OpenAPI contract or feature acceptance state is inferred.
