# TRUST-008 professional credential review acceptance

**Status:** Test plan for Issue #235 / PR #1108. Passing implementation CI is not adopter-policy approval, production provider activation, or feature acceptance.

## Policy and provider configuration

| ID | Scenario | Required result |
|---|---|---|
| TRUST-008-01 | Empty `TRUST_VERIFICATION_CONFIG_JSON` | No legal screening, consent, expiry, locale, recheck, or retention defaults are invented; no category is implicitly classified as restricted. |
| TRUST-008-02 | Category has an explicit restricted-risk binding but no exact market/locale policy | Resolution is restricted and unavailable; credential status is NOT-VERIFIED and restricted dispatch is denied. |
| TRUST-008-03 | Policy exists but the compiled adapter or required capability is missing | Resolution remains unavailable; no provider call and no dispatch. |
| TRUST-008-04 | Policy version differs from the current market policy version | Check and dispatch fail closed until the adopter publishes matching configuration. |
| TRUST-008-05 | Adopter changes a consent policy version without changing the TRUST-008 screening-policy version | Consent provenance retains its own version; the two version domains are never compared or substituted for one another. |

## Check execution, consent, and evidence

| ID | Scenario | Required result |
|---|---|---|
| TRUST-008-06 | Consent is required but missing, revoked, wrong-purpose, wrong-subject, or no longer current | No provider call; restricted dispatch remains blocked. |
| TRUST-008-07 | Two concurrent requests use the same tenant/subject/idempotency key and payload | One provider execution and one persisted credential; the replay returns the original result. |
| TRUST-008-08 | Same idempotency key is reused with a different request payload | Conflict; the existing credential is not overwritten. |
| TRUST-008-09 | Evidence has an unsupported media type, exceeds the configured bound, or scanner is unavailable/rejects | Fail closed; raw evidence is not retrievable and no credential is accepted. |
| TRUST-008-10 | Evidence upload succeeds but the credential transaction fails | Staged object is deleted or later discovered by orphan reconciliation; no unreferenced evidence is disclosed. |
| TRUST-008-11 | Professional lists checks | Only the authenticated subject's tenant-scoped credential records are returned; evidence bytes and raw provider payloads are absent. |

## Operator review, dispatch, and audit

| ID | Scenario | Required result |
|---|---|---|
| TRUST-008-12 | Operator lacks `trust:credentials:review` | List, event, evidence-read, and review operations are denied; support/operator membership alone is insufficient. |
| TRUST-008-13 | Operator lacks `trust:evidence:manage` | Retention and legal-hold mutation is denied even when the operator can review credentials. |
| TRUST-008-14 | Operator attempts cross-tenant access or reads private evidence | No evidence disclosure; denied access is audited without raw evidence, filenames, or provider error bodies. |
| TRUST-008-15 | Provider returns adverse/failed outcome | Credential remains review-required/not verified; restricted dispatch is denied until an authorized, reasoned review. |
| TRUST-008-16 | Operator revokes a credential and then attempts to approve it | Reinstatement is rejected; only a fresh provider result can create a new verified state. |
| TRUST-008-17 | Credential is expired, recheck-due, revoked, failed, missing evidence, or its policy/consent is stale | Candidate selection, offer creation, and offer acceptance all deny restricted dispatch. |
| TRUST-008-18 | Credential or evidence state changes | Append-only audit event is committed with the state transition; direct audit update/delete/truncate is rejected. |

## Retention and cryptographic lifecycle

| ID | Scenario | Required result |
|---|---|---|
| TRUST-008-19 | No explicit evidence retention date is configured | Credential evidence is not automatically deleted; incident-evidence retention defaults are not inherited. |
| TRUST-008-20 | Authorized evidence manager sets/clears retention or legal hold | Change requires a reason, is audited, and legal hold blocks deletion. |
| TRUST-008-21 | Retention worker claims/deletes evidence, crashes, or storage deletion fails | Claim fencing, retry, missing-object reconciliation, and append-only outcomes preserve an auditable tombstone. |
| TRUST-008-22 | Offline key rotation runs with historical keys and both evidence domains present | Incident and professional credential evidence are re-encrypted and reread with the active key; trust evidence start/result events are recorded. |
| TRUST-008-23 | Unknown storage object or unresolved orphan exists during key rotation | Rotation stops and historical keys remain required; unknown objects are never deleted automatically. |
| TRUST-008-24 | Independent restore is rehearsed after deletion and legal hold | Deleted evidence is not retrievable after restore; held evidence remains available. Operational restore evidence is required before historical key retirement. |

## Verification boundary

- Automated CI may verify domain policy, migration registration/schema, HTTP route registration, evidence deletion/rotation fixtures, Go race tests, Compose, production image build, CodeQL, and exact-head checks.
- No live provider credentials or real provider calls are part of this implementation.
- No legal policy, consent wording, retention period, backup lifetime, or production activation is inferred.
- Host-side retention, key rotation, backup coordination, and restore rehearsal remain operational acceptance evidence; they must be rehearsed end-to-end in CI before any dedicated-host execution.
