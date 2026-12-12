# Operator permission-manager recovery contract

**Status:** design contract for Issue #654. This document does not provision an operator, change grants, or bypass the one-time bootstrap.

## Purpose and trust boundary

The normal `operator-permissions-bootstrap` command remains one-time per tenant. Recovery is a separate, deployment-only path for the narrow state in which the tenant has an existing bootstrap marker but has no active `operator:permissions:manage` grant.

Recovery is not an HTTP endpoint, a normal operator action, a repeatable bootstrap, or a database-edit procedure. It must not rewrite the bootstrap marker, the bootstrap manifest, or historical permission events.

## Independent approval

Require a signed, short-lived, single-use recovery manifest approved outside the target deployment. The deployment receives only the trusted Ed25519 public key; the private signing key remains under the platform owner's offline/out-of-band control.

The versioned manifest binds all of the following:
- a unique recovery ID and cryptographically random nonce;
- exact tenant ID and target operator identity ID;
- the sole permitted action, `operator:permissions:manage`;
- the identity of the independent approver, distinct from the target operator;
- issue and expiry timestamps with a maximum validity window of 15 minutes; timestamps are canonical UTC RFC3339;
- the reason and manifest version.

Verify the detached Ed25519 signature encoded as unpadded base64url over canonical UTC JSON, reject unknown/duplicate fields and unsupported versions, compare the manifest tenant/target/action against explicit command arguments, and reject expired, future-dated, reused, or malformed approval. The manifest itself is bounded to 16 KiB; the nonce is exactly 32 random bytes encoded as unpadded base64url. Never accept approval supplied through the target operator's session or request body.

The public key is deployment configuration, not a secret. The private key, signature material and manifest must not be copied into Git, logs, CI artifacts, or issue comments. Record only the public-key fingerprint and manifest digest in audit evidence.

## Eligibility and transaction

The command must fail closed unless all of these conditions hold:
1. The target tenant exists and has an existing one-time bootstrap marker.
2. The target identity exists and has an active `operator` membership in exactly that tenant.
3. No active `operator:permissions:manage` grant exists for any identity in that tenant.
4. The manifest signature, approver/target separation, expiry, nonce and exact action all validate.
5. The recovery ID and nonce have not been used previously.

Run the operation in one PostgreSQL SERIALIZABLE transaction under the same tenant-scoped advisory lock used by normal bootstrap. Recheck all eligibility conditions after acquiring the lock. Insert exactly one `operator:permissions:manage` grant and its recovery audit evidence atomically. Persist the unique recovery ID and nonce so concurrent or repeated executions cannot replay the approval. A failure to persist the audit event must roll back the grant.

Do not change or delete the original bootstrap marker, add broad grants, elevate an inactive or non-operator identity, permit self-grant, or recover a tenant that already has an active permission manager.

## Append-only evidence

Use a dedicated recovery-event relation rather than disguising recovery as a normal bootstrap or operator grant. Record tenant, recovery ID, nonce digest, target identity, approver identity, fixed action, bounded reason, public-key fingerprint, manifest digest, and database timestamp. Reject UPDATE, DELETE and TRUNCATE. Do not store the private key, full manifest, detached signature, OTPs, tokens, phone numbers, or other unnecessary PII.

The original `operator_permission_bootstraps` row and `operator_permission_events` history remain unchanged. The new event must make it possible to distinguish a normal first bootstrap from a separately approved recovery.

## Operator workflow and rollback

- Provide a preview mode that reports eligibility and the exact tenant/target/action without changing state.
- Require an explicit command confirmation value before the write path.
- Document public-key provisioning, signer custody, key rotation/revocation, manifest generation, audit lookup and incident response.
- Do not provide manual SQL instructions or a public API recovery route.
- If the grant succeeds but the operator cannot sign in, recovery is not repeated automatically; issue a new separately approved manifest only after reviewing the prior recovery event and current grant state.
- Rollback is a separately authorized revocation through the ordinary audited permission lifecycle; never delete the recovery event or reset the bootstrap marker.

## Shared integration ownership

Issue #232 owns migration numbering, migration-runner registration and any shared deployment/contract wiring. Issue #654 owns the recovery protocol, signed-manifest validation, deployment-only command, eligibility logic and tests. Do not allocate a migration number or modify shared migration/runner paths until #232 assigns the next slot after the active #639 migration 052 work.

## Required verification

- Valid signed approval creates exactly one manager grant and one append-only recovery event.
- Missing/invalid signature, wrong public key, wrong tenant/target/action, unknown manifest field, unsupported version, future issue time and expired approval fail closed.
- Target equals approver, target lacks active same-tenant operator membership, bootstrap marker is absent, or an active manager already exists: all fail closed.
- Reused recovery ID/nonce and concurrent invocations create no duplicate grant or audit record.
- Grant/audit atomicity: audit failure rolls back the grant.
- Original bootstrap marker and historical events are byte-for-byte unchanged.
- Recovery event UPDATE/DELETE/TRUNCATE are rejected.
- Preview mode is read-only; normal API startup never runs recovery.
- PostgreSQL concurrency, replay, cross-tenant, rollback and exact-head CI/Security/Work Item Guard pass.

No production tenant is changed by this design slice.