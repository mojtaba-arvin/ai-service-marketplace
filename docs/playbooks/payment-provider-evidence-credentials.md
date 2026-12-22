# Payment-provider evidence credential lifecycle

This playbook defines the adopter-owned controls required before the marketplace accepts authenticated payment-provider evidence. It is provider-neutral: it does not select a provider, deployment platform, secret manager, jurisdiction, retention period or credential lifetime.

**Default state: disabled.** A missing owner, secret reference, compatibility proof, recovery procedure or explicit activation approval is a readiness failure. Do not copy real credentials into this repository, GitHub issues, pull requests, CI variables, logs, metrics or database rows.

## 1. Credential inventory

Maintain one adopter-controlled inventory entry for each provider account and deployment environment. Record identifiers and ownership only, never secret bytes.

| Field | Required evidence |
|---|---|
| Provider and account | Provider name, merchant/account identifier and the exact environment (test/staging/production) |
| Credential class | Inbound webhook verification key, outbound provider API credential, or read-only authoritative evidence-query credential |
| Secret reference | Opaque reference to the adopter's secret manager and immutable version identifier |
| Owner and approver | Named operational owner and independent approver; no shared human account |
| Access policy | Workload identity, least-privilege read access, operator break-glass path and audit source |
| Lifecycle | Provider-defined expiry/rotation requirements, last rotation, next review and revocation procedure |
| Recovery | Recovery custodian, backup/escrow location, restore procedure and last restore-test evidence |
| Activation | Approved endpoint/account binding, compatibility evidence and explicit change approval |

Never reuse a credential across providers, accounts, environments or inbound/outbound purposes. Keep read-only evidence credentials separate from credentials that can initiate money movement. The application must not accept a credential with payment-write permissions for a read-only evidence path.

## 2. Storage and runtime handling

- Store secret material only in an adopter-approved secret manager. The application database may store a secret reference, provider/account binding, version identifier and non-sensitive lifecycle metadata; it must never store secret bytes.
- Grant workload identities access only to the exact provider account, environment and credential version needed by that process. Separate operator read and manage permissions.
- Fetch credentials at the point of use through an injected resolver. Fail closed on missing, malformed, expired, unknown or revoked versions.
- Keep material in memory only for the operation that needs it; avoid copies, clear mutable buffers after use where practical, and never serialize it.
- Redact authorization headers, signatures, tokens, raw webhook bodies and provider error payloads from logs, traces, metrics and audit descriptions. Record stable failure categories and secret version identifiers only.
- Do not place secret values in Compose files, .env files committed to Git, GitHub Actions variables, test fixtures or support bundles. CI uses deterministic fake credentials only.

## 3. Inbound webhook verification

- Verify the signature over the exact raw request bytes using the provider's documented canonicalization and algorithm. Do not parse and re-serialize JSON before verification.
- Bind verification to the expected provider account, environment, endpoint and key version. Reject unknown key IDs, invalid signatures, stale timestamps and malformed event identities.
- Persist a tenant/provider-scoped event identity claim before applying any side effect. A duplicate or out-of-order delivery must not repeat a financial transition.
- During rotation, allow overlapping verification keys only for an explicitly bounded cutover window. Record which non-secret key version verified each event. Revoke the previous version after the provider's delivery/retry window and the adopter's queued-event recovery window have both elapsed.
- Do not infer a withdrawal, win, settlement or other terminal financial outcome from HTTP delivery success, timeout, generic failure or an unsigned status field. #693 owns the domain evidence and journal-reconciliation gate.

## 4. Authoritative read-only evidence queries

- Use a separate credential with provider-enforced read-only scopes. Record the approved endpoints and response fields required for the specific evidence contract.
- Bind every query to the expected provider account, environment, original case/reference and source attribution. Reject cross-account or ambiguous matches.
- Persist only the minimum evidence needed for audit: provider event/reference identity, outcome, observation time, non-secret key version and a digest or bounded normalized evidence record where appropriate.
- Treat missing, stale, conflicting or unavailable responses as unknown. Do not release reserved exposure or trigger money movement without the domain-specific reconciled journal evidence.
- Record query provenance and idempotency so repeated reads are safe and auditable.

## 5. Rotation, revocation and recovery

1. Confirm the provider's documented rotation semantics and the adopter's change window. Identify all workloads and queued events using the current version.
2. Create the replacement version in the secret manager. Do not overwrite the old version in place.
3. Deploy the new version to a non-production environment and verify signature/query behavior with provider test evidence.
4. For inbound verification, configure a bounded dual-key window if the provider supports it. For outbound/read-only credentials, switch the workload reference and verify least-privilege access.
5. Observe success/failure categories and version usage. Confirm no queued or retryable evidence still requires the old version.
6. Revoke the old credential at the provider and secret manager, verify rejection, and preserve non-secret audit metadata.
7. Test recovery from the adopter's approved backup/escrow process. A backup existing is not proof that the key can be restored.

For suspected compromise, revoke or disable the affected credential and integration immediately. Keep evidence processing disabled until a replacement is verified. Do not silently fall back to a revoked or unknown version.

## 6. Readiness gate

Do not enable a live provider endpoint or authoritative query until every item is evidenced by the adopter:

- [ ] Provider, account, environment and endpoint are explicitly selected and approved.
- [ ] Named owner, independent approver and incident contact are recorded.
- [ ] Secret-manager references exist for each credential class; no secret bytes are present in application data or repository artifacts.
- [ ] Workload identity and operator access are least-privilege and auditable.
- [ ] Rotation, overlap, revocation, rollback and recovery have been tested.
- [ ] Inbound event authentication and idempotency have provider-compatible test evidence.
- [ ] Read-only query scopes and authoritative response semantics have provider-compatible test evidence, if used.
- [ ] Downstream consumer compatibility is evidenced under #87 / #626 where event delivery is involved.
- [ ] Domain terminal outcome and journal-reconciliation rules are satisfied under #693.
- [ ] Shared schema, migration and worker wiring are allocated and reviewed through #232.
- [ ] A separate explicit change approval authorizes activation in the named environment.

Until all applicable items are complete, the integration remains disabled and no real provider credentials are fetched.

## 7. Evidence record template

Record the following in the adopter's controlled operations system (not in this repository if it would expose sensitive infrastructure identifiers):

- Provider/account/environment:
- Credential class and secret reference/version:
- Owner / approver:
- Allowed scopes and workload identity:
- Rotation and expiry policy source:
- Last rotation / next review:
- Revocation and rollback procedure:
- Recovery custodian / last restore test:
- Compatibility test reference:
- Activation approval and change record:

This playbook is a generic control contract, not evidence that any provider, secret manager, production environment or credential has been provisioned.
