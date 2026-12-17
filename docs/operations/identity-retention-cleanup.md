# Identity retention cleanup operations

Issue #662 implements a bounded, one-shot cleanup executor for OTP challenges and terminal authentication-session families. This command is opt-in and is not installed as a scheduler or production worker.

## Mandatory adopter policy

The command requires an explicit policy file supplied by the deployment owner. The platform has no default retention duration and does not infer a jurisdiction, legal basis, or retention period.

Example shape (replace every value with the adopter's approved values):

```json
{
  "policy_id": "deployment-identity-retention",
  "version": "2026-01",
  "effective_at": "2026-01-01T00:00:00Z",
  "approved_by": "adopter-policy-owner",
  "evidence_ref": "internal-policy-record",
  "rules": [
    {"record_class": "otp_challenge", "retention_seconds": 2592000},
    {"record_class": "auth_session", "retention_seconds": 7776000}
  ]
}
```

The example durations are illustrative only, not recommendations or defaults. Do not copy them without the adopter's own policy approval. Policy changes are prospective; records created before the policy's effective time are ineligible.

## Read-only preview

Use the existing preview command before any destructive run:

```sh
DATABASE_URL="$IDENTITY_RETENTION_READONLY_DATABASE_URL" \
IDENTITY_RETENTION_POLICY_FILE="/secure/path/identity-retention-policy.json" \
go run ./cmd/identity-retention-preview
```

The preview is repeatable-read and read-only. It emits aggregate counts by fixed record class/reason and truncation flags, not record IDs or identity values.

## Explicit one-shot execution

A destructive invocation requires the explicit `IDENTITY_RETENTION_CLEANUP_EXECUTE=true` opt-in:

```sh
DATABASE_URL="$IDENTITY_RETENTION_DATABASE_URL" \
IDENTITY_RETENTION_POLICY_FILE="/secure/path/identity-retention-policy.json" \
IDENTITY_RETENTION_CLEANUP_EXECUTE=true \
IDENTITY_RETENTION_CLEANUP_BATCH_LIMIT=50 \
IDENTITY_RETENTION_CLEANUP_LEASE_SECONDS=300 \
go run ./cmd/identity-retention-cleanup
```

The command processes one bounded batch and exits. It does not loop, schedule itself, start a background worker, or activate automatically at deployment. The batch limit is 1–500 (default 50); the lease is 30–3600 seconds (default 300). The output contains aggregate inspected, claimed, skipped, deleted and failed counts only.

Use a dedicated database role with only the permissions required for the selected operation. Do not point the command at a production database until the adopter has reviewed the policy, preview, backup/restore procedure and operational recovery plan.

## Safety and recovery

- Missing, malformed, not-yet-effective or incomplete policy fails closed.
- The worker considers only OTP challenges and auth-session families. Phone identities, devices, memberships, privacy-export artifacts, trusted-device proofs, immutable security/audit events and offline-command evidence are excluded.
- OTP challenges remain protected while they contribute to the existing one-hour issuance-rate-limit evidence window or have an unknown external foreign-key dependency.
- Session families remain protected when any member is active, a replay window remains open, offline-command dependencies exist, a cross-family replacement reference exists, or the foreign-key dependency inventory is incomplete.
- Claims are bounded, use row locks and `SKIP LOCKED`, and have stable lease tokens. Expired leases can be reclaimed; execution rechecks eligibility under lock. Ineligible candidates retain a deferred skip state and next-recheck time, so old protected records do not consume every batch or flood the audit log; a policy ID/version change triggers re-evaluation.
- The append-only audit insert and deletion share one database transaction. If the audit write or deletion fails, the transaction rolls back. Retryable failures are recorded separately when the database remains available.
- Audit rows contain a one-way digest of the opaque record reference, policy identity/version, finite outcome/reason, claim token, attempt number, worker version and database timestamp. They do not contain phone numbers, OTPs, tokens, session IDs, or raw provider errors.
- The cleanup audit is immutable. Its retention is not governed by this command.
- This command does not purge backups, WAL archives, evidence volumes, key rings or off-host snapshots. A successful live-row deletion does not imply backup erasure.
- A restored database must preserve cleanup audit and policy provenance. Rehearse restore before production use.

## Verification

Run the repository's normal exact-head checks and PostgreSQL integration suite. In particular, verify migration 071, concurrent claim behavior, lease expiry/reclaim, audit-write rollback, OTP rate-limit preservation, session-family references, bounded batches and retry behavior before treating the executor as operationally accepted.
