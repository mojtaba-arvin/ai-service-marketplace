# ADR 0011: Identity device trust and privacy request lifecycle

- **Status:** Proposed
- **Date:** 2026-11-29
- **Scope:** M1 / IDENT-005–007 / Issue #233
- **Related:** ADR 0007 (scoped operator permissions), ADR 0009/0010 (private storage and retention boundaries), Issue #232 (shared schema/API integration)

## Context

The existing identity foundation owns phone identity, sessions, memberships and role resolution. Device inventory and revocation are already implemented: authenticated registration binds a device to the active session and identity, refresh rotation preserves the binding, and revoking a device revokes its bound sessions. A device label is user-provided metadata only.

The remaining gaps are privacy export/deletion orchestration and trusted-device proof/step-up enforcement. These capabilities cross module data ownership, require persistent state and public HTTP/OpenAPI integration, and must not be implemented by duplicating session/identity foundations or by sweeping tenant tables from a generic identity handler.

No universal retention duration, legal basis, attestation technology, authentication factor, risk score, or sensitive-action threshold is selected by the platform. Adopters and owning modules must provide explicit policy and provider capabilities.

## Decisions

### 1. Preserve identity and tenant authorization ownership

- The authenticated principal's server-resolved identity is the sole subject selector for self-service privacy requests. Never accept a subject identity, tenant, role, device owner or authorization result from the request body as authority.
- Identity records remain identity-scoped. Tenant-owned records are exported or changed only through their owning module's adapter, which independently verifies the identity's persisted relationship to each record.
- A user with memberships in multiple tenants may request their own subject data, but the operation must not disclose other identities' data, tenant secrets, private operational data, or records merely visible through a shared tenant.
- Do not change Actor, role resolution, session issuance/rotation/revocation, device binding, or existing operator-grant semantics to implement these workflows.

### 2. Privacy export is a module-owned, auditable orchestration

- Define a versioned registry of module-owned export adapters. Each adapter declares the data classes it owns and exports only records attributable to the authenticated data subject.
- Export adapters return bounded structured records, not SQL access to another module's tables. Missing, unavailable or unregistered adapters make the export incomplete; the service must not report a complete export.
- Exclude credentials and security secrets (raw access/refresh tokens, token digests, OTP values/digests, encryption keys, provider secrets and raw authentication assertions). Include only the minimum security metadata needed to explain account/device/session state.
- Shared tenant records must be minimized so another person's personal data and tenant-confidential fields are not disclosed.
- Build an immutable, versioned export manifest with per-module completion status and a content digest. Audit request, authorization outcome, adapter outcome, artifact creation and retrieval without putting exported content or secrets in audit rows.
- Store export artifacts only through a private, encrypted storage adapter. No public or presigned URL. Artifact expiry/cleanup must use an explicitly configured adopter policy; no platform default is introduced. If required storage or artifact-lifecycle configuration is absent, fail closed rather than create an unbounded export artifact.
- Export retrieval is authenticated and re-authorized to the same data subject. Downloads are bounded and non-cacheable.

### 3. Deletion/anonymization requires an explicit, versioned policy

- A deletion request is an orchestration request, not permission to delete every row sharing an identity ID.
- The adopter must configure a versioned policy for every declared data class with an explicit disposition: delete, anonymize through the owning module's approved adapter, or retain under an explicitly recorded legal/contractual basis. No default retention duration or legal basis is inferred.
- If a data class has no policy, its owning adapter is unavailable, or a required legal/contractual decision is unresolved, the request remains blocked/pending and is never reported complete.
- Immutable financial ledgers, append-only security/audit records and other legally required records are not rewritten or deleted by a generic identity workflow. Any allowed minimization/anonymization must be implemented and proven by the owning module without violating immutability or referential integrity.
- Process bounded, idempotent module operations with durable per-module outcomes. Partial failures remain retryable; completion is recorded only after every required adapter has confirmed its policy disposition.
- Audit request, policy version, actor/subject references, module outcome and bounded reason categories. Never copy personal payloads, raw provider errors or secrets into audit records.
- Backup copies are governed by adopter backup/restore policy. Application deletion must not be represented as backup erasure; restore procedures must not silently resurrect data that the active policy has already deleted.

### 4. Trusted-device status requires verified provider proof

- Existing device registration and labels never establish trust.
- Define a provider-neutral verifier boundary. A successful result must be bound to the exact identity, active session, registered device, challenge nonce, policy version and expiry.
- Only a server-verified assertion from an explicitly configured verifier may create or renew trusted-device state. Client-supplied booleans, labels, device IDs or claims are never proof.
- Persist only bounded proof metadata (provider identifier, policy/version reference, verification time, expiry and opaque evidence reference). Do not persist raw assertions, secrets, biometric material or provider tokens.
- Missing policy, unavailable verifier, invalid/replayed/expired proof, or unsupported provider capability fails closed. No fallback to label-based or client-only trust.
- Device revocation must invalidate its trusted status and outstanding step-up proofs in the same transaction/locking boundary as session revocation. Refresh rotation continues to preserve device binding.

### 5. Step-up policy is explicit and action-bound

- Each owning module declares the actions it considers sensitive and the required step-up policy key. The platform does not invent a global action list, risk threshold, factor, assurance level or timeout.
- Adopter configuration maps each declared policy key to an explicit provider-neutral proof requirement and version. Startup/activation validation rejects missing or unsupported requirements for declared sensitive actions.
- Step-up challenges are one-use, short-lived according to explicit policy, and bound to identity + session + device + action + nonce + policy version. A proof for one action/session/device cannot authorize another.
- The protected operation must verify the proof at its owning authorization/mutation boundary, not solely in an HTTP middleware. Verification and protected mutation share a transaction/locking boundary where persistence is involved, so concurrent revocation cannot race past authorization.
- Persist only proof provenance and outcome metadata. Replay, expiry, provider outage, missing policy and cross-context proof fail closed.

### 6. Shared integration and ownership

- Module-private policy/adapter code and this specification belong to Issue #233.
- Additive migrations, migration-runner registration, OpenAPI/JSON Schema, shared HTTP route registration and shared store/domain wiring are serialized through Issue #232. Do not edit those paths until #232 explicitly allocates the exact files and migration slot.
- Module adapters own their data classes and must not expose raw cross-module table access.
- Do not change feature_list.json acceptance fields. Merged code or CI alone does not accept IDENT-005/006/007.

## Required verification

- Privacy export: authenticated subject scoping, multi-tenant identity, shared-record minimization, missing adapter, adapter failure, secret exclusion, artifact encryption/expiry, cross-subject download denial, audit failure and bounded output.
- Deletion: missing policy, each disposition, legal/contractual retain, immutable-record preservation, partial adapter failure/retry, duplicate/concurrent request, audit failure, backup/restore replay and no false completion.
- Device trust/step-up: client-claim spoofing, missing policy/provider, invalid signature/assertion, nonce replay, expiry, wrong identity/session/device/action/policy version, device revocation race, refresh rotation and provider outage.
- PostgreSQL tests must exercise the same transaction/locking boundaries used in production. Fake adapters only; CI must not require live identity providers or production credentials.
- Exact-head required CI, Security/CodeQL and Work Item Guard evidence is required before merge. No feature acceptance is inferred.

## Consequences and limits

This ADR establishes safe contracts, not a selected attestation technology or legal policy. Until an adopter supplies explicit policy and a compatible verifier, no device can become trusted and no protected action may bypass required step-up. Until every module registers its export/deletion adapter and shared integration is allocated through #232, privacy requests cannot be represented as complete.

## Non-goals

- Rebuilding identity, membership, session, refresh-token or device-revocation foundations.
- Selecting a hardware-attestation vendor, biometric factor, OTP factor, risk score or universal step-up threshold.
- Inventing retention periods, legal bases, backup lifetimes or jurisdiction-specific deletion rules.
- Generic cross-module SQL deletion, rewriting immutable ledgers/audit records, public export URLs or feature acceptance updates.
