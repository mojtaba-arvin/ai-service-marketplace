# TRUST-002 Private Evidence — maintainer acceptance Matrix

**Scope:** Issue #217 and the private-evidence implementation proposed in PR #219.  
**Purpose:** Give an maintainer verification operator a reproducible, evidence-oriented test plan. This document is a test plan, not a claim that any scenario has passed.

## Preconditions

- Deploy the exact reviewed commit to an isolated test environment; record repository SHA, image digests, deployment time and configuration version.
- Use disposable test tenants A and B. Create distinct reporter identities, an active operator with the `incident:review` grant in tenant A, an operator without that grant, and a support-only identity.
- Configure a private evidence volume, a dedicated encryption key ring with an active key ID, an explicit allowed media-type list, bounded upload size/count and a reachable ClamAV endpoint. Keep secrets outside source control and test logs.
- Create one incident report per reporter. Record opaque report/evidence IDs only; never attach real personal or production evidence.
- Capture API responses, database audit rows, scanner test results and filesystem metadata without recording plaintext evidence, credentials, key material or storage paths in application logs.

## Acceptance scenarios

| ID | Scenario | Expected result / evidence |
|---|---|---|
| EVD-01 | Reporter uploads an allowed, clean file to their own report | Upload succeeds; response contains only opaque evidence ID, sniffed media type and byte count |
| EVD-02 | Reporter lists and downloads their own evidence | Metadata is listed; bytes round-trip exactly; response is private/no-store/nosniff |
| EVD-03 | Client supplies a misleading filename or MIME header | Filename/header do not control storage name or accepted media type; content is sniffed |
| EVD-04 | Unsupported, malformed, empty or oversized content | Rejected; no retrievable object or orphaned metadata remains |
| EVD-05 | Upload exceeds per-report item limit, including legacy references | Rejected without partial state |
| EVD-06 | ClamAV reports FOUND, times out, is unreachable or returns malformed output | Upload fails closed; no plaintext/unscanned fallback and no accepted evidence metadata |
| EVD-07 | Reporter requests another reporter's report/evidence | Denied; no metadata or bytes disclosed; denial audit event recorded |
| EVD-08 | Tenant A reviewer accesses tenant B report/evidence | Denied even with a valid reviewer grant in tenant A; denial audit event recorded |
| EVD-09 | Operator without `incident:review`, or support-only actor, requests evidence | Denied; role name alone does not confer reviewer authority |
| EVD-10 | Active same-tenant reviewer lists/downloads evidence | Allowed and attributed to the authenticated reviewer in the append-only access audit |
| EVD-11 | Successful and denied list/download attempts | Audit records actor, tenant, report/evidence identifiers, action, outcome, reason category and timestamp; no bytes/secrets |
| EVD-12 | Inspect private volume and database | Stored object is encrypted; filesystem root/object permissions are private; DB stores metadata, not evidence bytes |
| EVD-13 | Restart API and repeat authorized retrieval | Evidence remains available and decrypts correctly; no dependence on process-local state |
| EVD-14 | Add a new key ID while retaining the historical key | Existing objects remain decryptable; new writes use the active key ID |
| EVD-15 | Remove a required historical key in a disposable test | Retrieval fails closed and emits no plaintext; restore the key ring before continuing |
| EVD-16 | Configured retention expiry is reached and worker runs | Retrieval is denied; only an explicit non-null due expiry with no legal hold is eligible; worker commits a tombstone and audit after durable object absence |
| EVD-17 | Legal hold and lifecycle management | Verify the #249 manager-only API sets/clears legal hold and explicit expiry, rejects reviewer/Support/cross-tenant actors, and writes before/after reasoned audit snapshots; worker must never claim held evidence |
| EVD-18 | Restore database, encrypted evidence volume and key ring together | Restored evidence decrypts and authorization/audit metadata remains consistent; record restore duration and observed data loss |
| EVD-19 | Restore without the matching key ring | Retrieval fails closed; document the unrecoverable-data consequence and recovery procedure |
| EVD-20 | Inspect logs, metrics and error responses | No evidence bytes, original filenames, storage paths, encryption keys or credentials leak |
| EVD-21 | Expiry worker claims eligible evidence | Only explicit due expiry with no legal hold is claimed under row lock; null expiry remains active |
| EVD-22 | Storage deletion fails or process crashes after claim | Metadata remains `deletion_pending`; sanitized failure audit and attempt count persist; a later run retries |
| EVD-23 | Storage deletion succeeds before DB finalization, then worker crashes | Retry sees the absent object and finalizes the permanent tombstone idempotently |
| EVD-24 | Object is already missing when eligible expiry is processed | Missing object is treated as confirmed absence; tombstone and success audit are committed |
| EVD-25 | Two workers race for the same eligible row | `SKIP LOCKED` plus claim lease/token permits one active claimant; stale workers cannot finalize another claim |
| EVD-26 | Manager changes hold/expiry while worker claims | Both serialize on the evidence row; hold/edit is accepted only while active; pending/deleted rows cannot be changed |
| EVD-27 | Reviewer, support-only, ungranted or cross-tenant actor attempts deletion | No user deletion endpoint exists; only the isolated worker acts on policy-eligible rows, and manager API remains separately authorized |
| EVD-28 | Reconcile a pending row whose object is absent | Reconciliation appends an audit event and finalizes only the pending tombstone; active rows are never silently removed |
| EVD-29 | Re-encrypt existing evidence from a historical key to a new active key | Verify the offline-gated `cmd/evidence-key-rotation` decrypts with historical keys, atomically replaces with the active key, rereads and verifies plaintext, and appends start/result audit events. The utility is implemented; operational execution and coordinated restore rehearsal are still required before historical keys may be retired |
| EVD-30 | Inventory storage objects with no matching database metadata | Verify the bounded filesystem inventory returns only opaque fingerprints, compares them with permanent evidence metadata, records append-only `orphan_detected`/`orphan_linked` events, and never deletes unknown objects. This is inventory evidence, not authorized orphan cleanup |

## Deletion worker operation

Run `apps/api/cmd/evidence-retention-worker` as a separately deployed process with the same private evidence volume/key ring and database. Poll, batch and lease settings are bounded worker controls, not retention policy. The worker acts only on a non-null, due `retention_expires_at` with `legal_hold=false`. It commits `deletion_pending` and a claim audit before storage I/O, retries failures, and permanently retains a `deleted` tombstone plus outcome audit. A missing object is treated as already absent only after the storage adapter confirms durable absence.

The storage adapter exposes a bounded fingerprint-only inventory. The worker periodically compares inventory with permanent metadata, records orphan candidates and later links them if metadata appears, and never deletes unknown objects. This is not a cleanup authorization or proof of backup erasure. Backup expiry is never performed by this worker.

## Required evidence bundle

1. Exact Git commit SHA and immutable API/Web image digests.
2. Sanitized test run with scenario IDs, timestamps and pass/fail outcomes.
3. Redacted API request/response evidence and relevant audit-row identifiers.
4. Filesystem permission and encrypted-object verification (do not attach key material or plaintext).
5. ClamAV clean, infected, unavailable and timeout test evidence.
6. Exact key-rotation command output and append-only start/result audit events, plus a coordinated database + volume + key-ring restore rehearsal. Do not retire historical keys until both execution and restore evidence are recorded. Record EVD-30's exact-head inventory and append-only orphan-event evidence separately.
7. Explicit list of untested scenarios, environment limitations and residual risks.

## Acceptance rules

- The authorized maintainer records the identity, exact commit SHA, environment and evidence reviewed. The maintainer may also be the implementation author; acceptance depends on reproducible scenario evidence and review of the results, not separation of human identities. Where an isolated deployment or disposable tenants are required by a scenario, preserve those technical conditions.
- A green CI run is necessary but does not satisfy this matrix or set `feature_list.json` `passes: true`.
- The #249 lifecycle-administration portion of EVD-17 is implemented but requires exact-head CI and maintainer evidence review. Byte deletion, backup-expiry coordination and restore rehearsal remain separate gates; do not mark those portions passed.
- TRUST-002 remains open until all required implementation, exact-head checks and maintainer acceptance evidence are complete.
- Do not use real customer data or production evidence in this test plan.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


The key-rotation utility is a one-shot maintenance command. Stop API and retention-worker writes before running it, set `EVIDENCE_KEY_ROTATION_CONFIRM_OFFLINE=true`, retain every historical key, and resolve pending orphan inventory first. It verifies active/pending evidence with the active key and records per-object audit outcomes. It does not retire keys or perform a coordinated restore rehearsal.
