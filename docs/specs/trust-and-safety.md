# M7 and M9 — Trust, Safety and Support Specification

**Feature IDs:** TRUST-001–TRUST-004, SUP-001–SUP-004  
**Status:** SUP-001 support case lifecycle and SUP-002 append-only support action audit are implemented and maintainer-accepted via Issue #1020 (2026-12-26). SUP-003 implementation is merged in PR #1136 at `9351530c55228b1b041b1c13e43b670658b0d2c7` and maintainer-accepted in PR #1200 after exact-head and post-merge CI/Security passed. SUP-004 module-private escalation service PR #582, shared PostgreSQL policy/candidate/team/audit/outbox/approval integration #591 / PR #645, provider delivery/retry #245 / PR #1057, and operator-raised request integration PR #1141 are merged on main. The endpoint and dedicated request grant are implemented; SUP-004 is maintainer-accepted in PR #1200 after exact-head and post-merge CI/Security passed. TRUST-002 incident intake/reviewer workflow, private evidence upload/retrieval, and separately authorized retention/legal-hold management are implemented; retryable byte deletion, backup coordination and operational recovery remain incomplete. TRUST-008 credential-review integration is implemented on PR #1108 and awaits exact-head CI and merge; implementation merge is not feature acceptance. AI-007 Support Copilot is maintainer-accepted in PR #1200 as an API-only advisory capability with disabled-by-default external inference and no mutation tools. Dispute workflow remains incomplete. TRUST-004 has a provider-neutral implementation in PR #1223, but production acceptance is pending a production provider adapter and approved current customer/professional consent policies.

## Ownership

- **Professional verification:** verification case lifecycle, private evidence references, reviewer decisions and append-only review events. Implementation: `professional_verification.go`, migration `020_professional_verification.sql`.
- **Support:** requester-owned cases, tenant-scoped support agents, assignment, guarded status transitions and append-only action events. Implementation: `support_cases.go`, migration `021_support_cases.sql`. Creation, assignment and status changes record actor, action, reason and before/after JSON in the same transaction; PostgreSQL rejects UPDATE/DELETE on event rows. This implements SUP-001 and SUP-002.
- **Incident/safety reports:** `incident_reports` and `incident_report_events` own order-bound intake, reporter reads and the explicit `incident:review` workflow (migrations 033–034; `incidents.go`). Evidence bytes use the replaceable private storage interface in `evidence.go`, encrypted filesystem adapter, API-mediated reporter/reviewer retrieval, ClamAV scanning and append-only access events (migration 035; #217). Active same-tenant operators with the separate `incident:evidence:manage` grant may set/clear explicit expiry and legal hold through the reason-required lifecycle API; before/after state is audited transactionally (migration 037; #249). No default expiry or deletion worker is enabled: expiry denies retrieval, while byte deletion and backup coordination remain open. PR #1195 adds a deterministic CI restore rehearsal that copies isolated PostgreSQL evidence metadata/audit, encrypted volume objects and a test key ring together; it verifies historical-key decryption, fail-closed behavior without that key, and audited post-restore re-encryption. This is not off-host backup/restore or adopter policy evidence; operational backup expiry, coordinated production restore and key-retirement evidence remain tracked by #318/#502.
- **Dispute adjudication and privacy-preserving contact:** remain separate backlog capabilities until their own policy, data and workflow contracts are approved. They must not be inferred from support cases or order cancellation.

## Data and evidence boundaries

Verification evidence is represented by a private object reference, not a public URL or a document body. The storage adapter must enforce private access, short-lived retrieval authorization, encryption, malware/content validation, retention and deletion policy. A syntactically valid `private://` reference is not proof that storage access controls are implemented.

Support case records and events are tenant-scoped. Support assignment must target an active support-agent record in the same tenant. Support actions must be attributable and append-only.

## Background checks and periodic review

TRUST-008 adds market-, locale- and service-risk-specific professional credential checks through provider-neutral adapters. The adopter supplies `TRUST_VERIFICATION_CONFIG_JSON` with explicit category risk bindings, policy versions, check requirements, consent mode, recheck intervals and adapter capability; production Compose passes this optional variable through to the API. This change intentionally ships no concrete production provider adapter: the compiled adapter registry is empty, so every configured policy remains unavailable until an adopter's reviewed adapter implementation is added and registered. The platform supplies no legal screening criteria, consent wording, expiry/recheck intervals, retention duration, locale fallback or provider availability. A category explicitly classified as restricted but lacking its exact current market/locale policy, compiled adapter, capability, current consent or usable evidence remains NOT-VERIFIED and is excluded from restricted dispatch.

The provider-neutral domain is `apps/api/internal/trust/verification`. The Trust-owned application and persistence boundary is implemented in `apps/api/internal/marketplace/trust_credentials*.go`, `trust_dispatch.go` and `trust_credential_evidence.go`, with migration `084_professional_credential_reviews.sql`. Migration 084 registers provider credential reviews, encrypted evidence metadata, immutable credential and evidence-access events, tenant/provider/subject/market scope constraints, and database guards that require audit events for state transitions. The migration extends the operator action allowlists with separate `trust:credentials:review` and `trust:evidence:manage` capabilities.

Professional check requests derive tenant and subject from the active professional identity, require an idempotency key, resolve an exact market/locale policy and provider capability, and revalidate the current market policy version. When the configured requirement requires consent, the existing purpose-specific consent service `Require` is invoked and the current grant is re-read under a row lock in the credential transaction immediately before the provider call; the consent grant ID, its independent consent-policy version, document digest and grant time are retained as provenance; the consent-policy version is never compared to or substituted for the TRUST-008 screening-policy version. Providers receive opaque subject and consent references only. Provider evidence bytes are content-checked, scanned, encrypted and stored through the existing private evidence service before a private reference is persisted; bytes and raw provider payloads are not returned by the API or stored in PostgreSQL.

The HTTP surface is registered in `apps/api/internal/marketplace/http.go` and documented in `packages/contracts/openapi.v1.json`:
- `GET/POST /v1/professional/credential-checks` — list the authenticated professional's own checks and start an idempotent configured check.
- `GET /v1/operator/trust/credentials` — list tenant-scoped reviews (defaults to `review_required`).
- `GET /v1/operator/trust/credentials/{credential_id}/events` — read append-only lifecycle history.
- `GET /v1/operator/trust/credentials/{credential_id}/evidence` — retrieve private evidence only after the separate review grant and an audited access decision.
- `PATCH /v1/operator/trust/credentials/{credential_id}/evidence/lifecycle` — update explicitly configured retention or legal hold with the separate evidence-management grant and a reason.
- `POST /v1/operator/trust/credentials/{credential_id}/review` — record an authorized human decision with a reason.

Restricted dispatch revalidates the current market policy version, every required credential, evidence availability/retention, configured expiry/recheck transitions and current purpose-specific consent. Failed, expired, recheck-due, revoked, missing or stale credentials fail closed. Revoked credentials can only be replaced by a fresh provider result; a human review cannot reinstate a revoked record. Adverse or failed provider outcomes require authorized, reasoned and audited human review. The evidence-retention worker reuses the existing claim-fenced deletion mechanism; no universal retention period or production provider is configured. The offline-gated `cmd/evidence-key-rotation` worker also re-encrypts professional credential evidence (not only incident evidence), records `key_reencryption_started`/`key_reencrypted` events in the credential evidence-access audit, and remains blocked by unresolved storage orphans. Historical keys must remain available until both evidence inventories are re-encrypted and independent restore evidence is accepted; API and retention-worker writes must be stopped during rotation.

The detailed acceptance matrix is maintained in [TRUST-008 professional credential review acceptance](../qa/trust-008-credential-review-acceptance.md). PR #1108 is the active implementation transaction for Issue #235. Its exact-head CI, PostgreSQL/browser integration, full Compose, production image and Security checks remain the verification boundary. No `feature_list.json` acceptance field is changed by the implementation.
 
## Generic moderation cases and independent appeals (TRUST-007)

**Maintainer acceptance — 2026-12-31:** TRUST-007 is accepted after implementation PR #1188 merged at `c821e53e9a8758f76e82d48d381e648f3326d6af`. Exact PR-head CI #52966657174 / Security #52966657120 and exact-main CI #52967168489 / Security #52967168501 passed. The PostgreSQL suite covers tenant-scoped source provenance, immutable snapshots and audit state, human-only moderation actions, independently assigned appeal reviewers, concurrent stale-appeal supersession and reversal. The feature inventory acceptance changes only TRUST-007. This does not accept TRUST-002–004 or enable adopter-undefined policy defaults.


The generic moderation engine is a Trust-owned overlay for tenant-scoped user-generated content. A source module registers a trusted `ModerationSourceResolver`; the reporting client supplies only the source type and identifier. The resolver returns the tenant, source revision, author identity and source payload. The engine canonicalizes the JSON object, stores its SHA-256 digest and immutable snapshot, and records the source provenance. The initial built-in adapter reads ORDER-006 order-review records. Additional source modules can register adapters without moving their source records into Trust.

Each report is attached to a moderation case. Multiple reports against the same source revision and policy version join an active reported/in-review case; a new case is opened after the previous case is actioned or dismissed. All queries and mutations are tenant-scoped. The original source row is never rewritten, hidden by destructive mutation, or deleted by this engine. Operators can inspect the immutable source snapshot; author notices and appeal responses do not expose private source evidence.

A tenant operator with the separate `policy:manage` grant creates a draft policy and explicitly approves it. A new report must name an approved policy version; there is no default policy and a draft or retired version cannot open a new case. The immutable policy document contains adopter-supplied reason codes, action codes mapped to the generic visibility overlays `unchanged`, `limited` or `hidden`, and an explicit `appeals_enabled` value. No prohibited-content taxonomy, response deadline, appeal-count limit, jurisdiction-specific speech rule, or retention duration is supplied by the platform. Retiring a policy blocks new cases but does not invalidate the policy version retained by existing cases.

The lifecycle is `reported → under_review → actioned | dismissed`. A human moderator with the tenant-scoped `trust:reviews:moderate` grant must choose a reason code and action code from the case's immutable policy version. `unchanged` dismisses the report; `limited` and `hidden` apply non-destructive visibility overlays. The engine has no automated final-action path and does not invoke AI to decide or execute moderation.

Only the source author may appeal an adverse action, and only when the policy explicitly enables appeals. Appeals are not subject to a platform-defined count limit. Each appeal captures the case decision version it challenges. A tenant operator with `trust:reviews:appeal` assigns it to an active authorized reviewer who differs from both the appellant and the original moderator. Only that assigned reviewer can decide it. An uphold advances the case decision version while retaining the action; a reversal advances the version and restores the non-destructive `unchanged` overlay. Other appeals against the superseded decision version are marked `superseded`, and the author may submit a new appeal against a later upheld version. This prevents stale concurrent appeals from deciding an obsolete state without imposing a fixed appeal limit.

Policy lifecycle events, reports, case transitions, appeal assignments and appeal decisions are recorded in append-only tables. Case and appeal updates require matching before/after event evidence in the same transaction. Report, moderation-notice, appeal-submission, assignment, decision and supersession outbox events are committed transactionally. The author-facing API exposes notices and appeal history; no source snapshot or private evidence is returned to the author.

The HTTP surface is registered in `apps/api/internal/marketplace/moderation_http.go` and documented in `packages/contracts/openapi.v1.json`:
- `POST /v1/{customer|professional}/moderation/reports` — report content through a trusted source adapter and an approved policy version.
- `GET /v1/operator/moderation/cases` and `GET .../{case_id}` — queue and full append-only case audit history.
- `POST .../{case_id}/start-review` and `POST .../{case_id}/decision` — tenant-scoped human moderation.
- `GET /v1/{customer|professional}/moderation/notices` and `GET .../appeals` — author-only notices and appeal history.
- `POST /v1/{customer|professional}/moderation/cases/{case_id}/appeals` — affected-author appeal submission.
- `GET /v1/operator/moderation/appeals`, `POST .../{appeal_id}/assign`, and `POST .../{appeal_id}/decision` — independent appeal review.
- `GET/POST /v1/operator/moderation/policies`, `POST .../{version}/approve`, and `POST .../{version}/retire` — immutable adopter policy lifecycle.

ORDER-006 review submission, eligibility, pair publication, withdrawal and reputation behavior remain owned by `apps/api/internal/trust/reviews` and `order_reviews*.go`; TRUST-007 consumes order-review snapshots through an adapter and does not replace or alter that workflow. No automatic expiry or retention deletion is introduced. Retention remains unavailable until an adopter-defined retention policy and separately verified lifecycle are implemented.

## Invariants

1. A professional can submit evidence only for their own profile in their tenant.
2. An operator cannot review their own verification case.
3. A decision requires a valid state and a non-empty reason; approval changes provider verification state transactionally with the audit event.
4. A support actor must have both a support role and an active `support_agents` record for the case tenant.
5. Customers/professionals can read only their own support cases; support staff can read only cases in their active tenant scope.
6. Case creation, assignment and status transitions append audit events in the same transaction.
7. Closed cases cannot be silently reopened; transitions must follow the documented state machine.
8. Safety incidents and disputes require human-owned decisions and must never be auto-resolved by AI.
9. Evidence lifecycle changes require an active same-tenant `incident:evidence:manage` grant and a bounded reason; `incident:review` and Support membership do not confer lifecycle-management authority. Legal hold does not grant evidence-read access.

## Failure behavior

Unknown evidence references, duplicate open verification cases, cross-tenant access, self-review, inactive support agents, invalid state transitions and missing decision reasons fail closed. Sensitive evidence must never appear in ordinary application logs or public API payloads.

## Verification

- Verification: `professional_verification_test.go`
- Support: `support_cases_test.go`
- Support audit storage: `021_support_cases.sql` enforces append-only event rows with a database trigger.
- Required negatives: wrong profile owner, cross-tenant reviewer, self-review, duplicate submission, inactive support actor, cross-tenant support read, unassigned support user, invalid transition and immutable audit-event mutation.

### Dispute Triage AI boundary

The `internal/disputetriage` package provides an advisory case summary, established-fact list, missing-information checklist and possible next-step options. Case reason and retrieved evidence are redacted before model invocation. Evidence retrieval is scoped by market, locale and dispute type; option citations must reference only retrieved evidence. Strict output rejects unknown fields, including verdict, refund amount, settlement or authority-bearing commands.

Every result sets `requires_human_adjudication=true`. AI cannot determine liability, issue refunds, settle a case, change order state or replace an adjudicator. The versioned golden set checks critical evidence coverage. This package is a service boundary only; dispute persistence, evidence storage/access policy, API/UI, appeal workflow and independent adjudicator integration remain open. No evidence-retention period is inferred.

## Open gaps

- Complete exact-head verification of the current-main #318 deletion/recovery replacement, backup-expiry coordination and coordinated restore rehearsal; execute and verify the offline-gated key re-encryption utility before retiring historical keys. Live-object deletion and fingerprint-only orphan inventory are implemented in code; orphan detection is not orphan cleanup. Do not infer backup erasure or invent a universal retention duration.
- Define dispute states, roles, evidence access, appeal and resolution authority before implementing TRUST-003.
- TRUST-004 implementation is in PR #1223: provider-neutral masked relay, dual-purpose consent, transactional scope revalidation, metadata-only audit and retention cleanup. Acceptance still requires a production provider adapter and approved consent/policy configuration.
- Complete backup-expiry coordination; prove operational encryption-key rotation/restore and scanner/storage failure recovery. Live-object deletion remains distinct from backup erasure. Do not infer that expiry deleted bytes or that legal hold is operational.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.

## Full-product support backlog

SUP-001 and SUP-002 are maintainer-accepted via Issue #1020 after review of current-main implementation parity, tenant-isolation and authorization tests, same-transaction audit writes, the PostgreSQL append-only trigger, and exact-head CI/Security evidence. Preserve the existing `support_case_events` trigger and same-transaction event writes. Parent Issue #13 was closed after SUP-003, SUP-004 and AI-007 were maintainer-accepted in PR #1200 (2027-01-01).

### SUP-003 — Approved tenant-scoped knowledge base

Tracking: [#305](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/305); implementation PR #1136 and maintainer acceptance PR #1200 are merged.

- Article lifecycle is draft → review → publish → retire. Published revisions are immutable; corrections create a new revision.
- Platform-managed articles require a dedicated platform content-management grant. Tenant-authored articles and retrieval results are visible only within their owning tenant.
- Author, reviewer and publisher capabilities are explicit; support role alone does not grant publication authority.
- Retrieval exposes only approved active revisions matching authenticated tenant scope, market and locale, with immutable revision provenance.
- Every revision/review/publication/retirement mutation appends actor, scope, reason and before/after revision references atomically. Read/export auditing follows the approved privacy policy.
- Unknown scope, missing grant, stale revision, unpublished content or retrieval outage fails closed. Never fall back to drafts or another tenant's content.
- Acceptance tests cover cross-tenant isolation, role grants, publication races, immutability, provenance, search failure and transaction rollback.

### SUP-004 — Operator-approved escalation

Tracking: [#307](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/307); implementation PR #1141 and maintainer acceptance PR #1200 are merged.

- Escalation policies are tenant-scoped, versioned and effective-dated. Thresholds are adopter-configured; the persisted case `sla_due_at` is authoritative.
- SLA monitoring may create deduplicated candidate alerts only. Assignment, priority, escalation level, case state and external notification require explicit approval by an authorized same-tenant operator.
- An authorized same-tenant operator may raise an explicit request through `POST /v1/support/escalation/requests`. The request requires the distinct `support:escalation:request` grant, a required `Idempotency-Key`, and `case_id`, `policy_id`, `level` and a non-empty reason. Tenant and actor are derived only from the authenticated active support principal; caller-supplied tenant/actor fields are rejected.
- The request resolves the current effective same-tenant policy version and current eligible case inside one repository transaction. It creates a pending candidate, stores an immutable request reason and appends an operator-attributed candidate-created audit event atomically. Exact same-key/same-payload replay returns the original candidate; changed-payload reuse conflicts.
- Request creation never changes case status, priority or assignment and never creates an outbox intent or sends a notification. Existing `support:escalation:approve` authority remains required for consequential case changes; notification still requires a separately approved matching template. No request grant is assigned by default.
- Policy administration, candidate visibility and approval use separate least-privilege grants; target agents must be active in the same tenant.
- Approval, case mutation, immutable escalation/case audit and transactional outbox intent commit atomically with stable idempotency keys.
- Duplicate workers, stale case versions, revoked grants, missing policies and notification failures fail safely and remain observable/retryable.
- Acceptance tests cover exact SLA boundaries/time zones, scheduler replay, concurrent approval, cross-tenant denial, same-transaction audit/outbox, and fake notification adapter failure semantics.

### AI-007 — Support Copilot

Tracking: [#309](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/309); implementation PR #1145 and maintainer acceptance PR #1200 are merged. The feature record remains owned by the M14 AI backlog and Issue #18.

Support Copilot is advisory only. It may read an authorized case through the support module boundary and retrieve approved SUP-003 revisions for the authenticated tenant/market/locale. It must redact PII/secrets before model invocation, validate citations against exact retrieved revisions, and record redacted-input provenance. It has no write tools and cannot resolve/close cases, assign agents, alter priority/SLA, publish knowledge, trigger escalation or notify customers. Every consequential action remains a separate operator-approved domain command with its own authorization, reason and immutable audit. Redaction/retrieval/model/schema/citation failure returns abstain/unavailable rather than ungrounded text. Golden evaluations cover prompt injection, authority escalation, sensitive data leakage, unsupported claims, stale citations and malformed output.


## TRUST-004 — Privacy-preserving order contact relay

Issue #322 is implemented as a provider-neutral, fail-closed integration. The API exposes:

- `POST /v1/orders/{order_id}/contact-relay/sessions` to create a short-lived voice, SMS or email relay.
- `POST /v1/orders/{order_id}/contact-relay/sessions/{session_id}/revoke` to revoke a participant's relay.
- `POST /v1/orders/{order_id}/contact-relay/sessions/{session_id}/abuse` to report abuse and initiate revocation.

The order-scope resolver binds the current customer and assigned professional to the same tenant, the order's active lifecycle state, market default locale, lifecycle-audit version and both phone-identity contact versions. The database revalidates the order, participants, contact versions and both consent grants inside the reservation and activation transactions. A phone-number change or consent revocation between reservation and provider activation causes activation to fail and the provider session to be revoked.

Consent is purpose-specific:

- `order_contact_relay_customer` requires customer-explicit consent.
- `order_contact_relay_professional` requires professional-explicit consent and an active professional membership.

Migration 104 adds private relay-session metadata, rate-limit buckets, append-only metadata-only events and a database-managed contact-version counter. The store persists only the provider session reference, masked address, policy/consent provenance and retention metadata; raw participant contact addresses and provider credentials are not persisted. The application runs periodic retention cleanup, and event deletion is allowed only inside the retention-cleanup transaction.

**Deployment status:** the provider-neutral service, storage, resolver, consent revalidation, HTTP contract and cleanup path are implemented in PR #1223. The production API deliberately leaves the service disabled and returns 503 because no production masked-relay provider adapter or approved current customer/professional consent policies are configured in this repository. No direct-contact fallback, provider credentials, consent wording or retention period is invented. TRUST-004 is not accepted until those prerequisites are configured and provider contract tests pass.
