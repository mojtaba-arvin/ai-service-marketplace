# M7 and M9 — Trust, Safety and Support Specification

**Feature IDs:** TRUST-001–TRUST-004, SUP-001–SUP-002  
**Status:** SUP-001 support case lifecycle and SUP-002 append-only support action audit are implemented and maintainer-accepted via Issue #1020 (2026-12-26). TRUST-002 incident intake/reviewer workflow, private evidence upload/retrieval, and separately authorized retention/legal-hold management are implemented; retryable byte deletion, backup coordination, operational recovery and other maintainer acceptance remain incomplete. Dispute workflow and privacy-contact capabilities remain incomplete.

## Ownership

- **Professional verification:** verification case lifecycle, private evidence references, reviewer decisions and append-only review events. Implementation: `professional_verification.go`, migration `020_professional_verification.sql`.
- **Support:** requester-owned cases, tenant-scoped support agents, assignment, guarded status transitions and append-only action events. Implementation: `support_cases.go`, migration `021_support_cases.sql`. Creation, assignment and status changes record actor, action, reason and before/after JSON in the same transaction; PostgreSQL rejects UPDATE/DELETE on event rows. This implements SUP-001 and SUP-002.
- **Incident/safety reports:** `incident_reports` and `incident_report_events` own order-bound intake, reporter reads and the explicit `incident:review` workflow (migrations 033–034; `incidents.go`). Evidence bytes use the replaceable private storage interface in `evidence.go`, encrypted filesystem adapter, API-mediated reporter/reviewer retrieval, ClamAV scanning and append-only access events (migration 035; #217). Active same-tenant operators with the separate `incident:evidence:manage` grant may set/clear explicit expiry and legal hold through the reason-required lifecycle API; before/after state is audited transactionally (migration 037; #249). No default expiry or deletion worker is enabled: expiry denies retrieval, while byte deletion and backup coordination remain open.
- **Dispute adjudication and privacy-preserving contact:** remain separate backlog capabilities until their own policy, data and workflow contracts are approved. They must not be inferred from support cases or order cancellation.

## Data and evidence boundaries

Verification evidence is represented by a private object reference, not a public URL or a document body. The storage adapter must enforce private access, short-lived retrieval authorization, encryption, malware/content validation, retention and deletion policy. A syntactically valid `private://` reference is not proof that storage access controls are implemented.

Support case records and events are tenant-scoped. Support assignment must target an active support-agent record in the same tenant. Support actions must be attributable and append-only.

## Background checks and periodic review

TRUST-008 extends professional verification with market- and service-risk-specific background-check adapters, consent/evidence minimization, expiry, re-review and deterministic dispatch blocking for failed or expired checks. The platform does not invent check providers or legal criteria; adopters configure approved sources and policy.


TRUST-008 extends professional verification with market- and service-risk-specific background-check adapters, consent/evidence minimization, expiry, re-review and deterministic dispatch blocking for failed or expired checks. The platform does not invent check providers or legal criteria; adopters configure approved sources and policy.

The current module-private domain boundary is `apps/api/internal/trust/verification`: it validates an exact market/locale/policy version and configured adapter capability, validates consent chronology and opaque evidence references, records provider outcomes, applies configured recheck/expiry transitions, requires reasoned human review for adverse/failed outcomes, and evaluates dispatch eligibility fail-closed. The trusted application boundary must supply the tenant-scoped policy; provider requests receive opaque subject/consent references, not raw identity documents or tenant identifiers.

This package is not yet wired to durable credential/consent/audit storage, the existing private evidence storage/access-control adapter, HTTP routes or production dispatch. CMD-1754 owns the shared migration/store/contract/HTTP/dispatch integration proposal. A `private://` prefix is only reference syntax and does not prove storage authorization, encryption, malware scanning, retention or deletion controls. Revoked credentials require a fresh provider result in this slice; any human-reinstatement exception requires an explicit adopter-approved policy. No live background-check provider or legal screening policy is configured.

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
- Define contact relay, disclosure controls, abuse reporting and retention before implementing TRUST-004.
- Complete backup-expiry coordination; prove operational encryption-key rotation/restore and scanner/storage failure recovery. Live-object deletion remains distinct from backup erasure. Do not infer that expiry deleted bytes or that legal hold is operational.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.

## Full-product support backlog

SUP-001 and SUP-002 are maintainer-accepted via Issue #1020 after review of current-main implementation parity, tenant-isolation and authorization tests, same-transaction audit writes, the PostgreSQL append-only trigger, and exact-head CI/Security evidence. Preserve the existing `support_case_events` trigger and same-transaction event writes. Parent Issue #13 remains open for SUP-003/SUP-004/AI-007 and later integration work.

### SUP-003 — Approved tenant-scoped knowledge base

Tracking: [#305](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/305).

- Article lifecycle is draft → review → publish → retire. Published revisions are immutable; corrections create a new revision.
- Platform-managed articles require a dedicated platform content-management grant. Tenant-authored articles and retrieval results are visible only within their owning tenant.
- Author, reviewer and publisher capabilities are explicit; support role alone does not grant publication authority.
- Retrieval exposes only approved active revisions matching authenticated tenant scope, market and locale, with immutable revision provenance.
- Every revision/review/publication/retirement mutation appends actor, scope, reason and before/after revision references atomically. Read/export auditing follows the approved privacy policy.
- Unknown scope, missing grant, stale revision, unpublished content or retrieval outage fails closed. Never fall back to drafts or another tenant's content.
- Acceptance tests cover cross-tenant isolation, role grants, publication races, immutability, provenance, search failure and transaction rollback.

### SUP-004 — Operator-approved escalation

Tracking: [#307](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/307).

- Escalation policies are tenant-scoped, versioned and effective-dated. Thresholds are adopter-configured; the persisted case `sla_due_at` is authoritative.
- SLA monitoring may create deduplicated candidate alerts only. Assignment, priority, escalation level, case state and external notification require explicit approval by an authorized same-tenant operator.
- Policy administration, candidate visibility and approval use separate least-privilege grants; target agents must be active in the same tenant.
- Approval, case mutation, immutable escalation/case audit and transactional outbox intent commit atomically with stable idempotency keys.
- Duplicate workers, stale case versions, revoked grants, missing policies and notification failures fail safely and remain observable/retryable.
- Acceptance tests cover exact SLA boundaries/time zones, scheduler replay, concurrent approval, cross-tenant denial, same-transaction audit/outbox, and fake notification adapter failure semantics.

### AI-007 — Support Copilot

Tracking: [#309](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/309); feature record remains owned by the M14 AI backlog and Issue #18.

Support Copilot is advisory only. It may read an authorized case through the support module boundary and retrieve approved SUP-003 revisions for the authenticated tenant/market/locale. It must redact PII/secrets before model invocation, validate citations against exact retrieved revisions, and record redacted-input provenance. It has no write tools and cannot resolve/close cases, assign agents, alter priority/SLA, publish knowledge, trigger escalation or notify customers. Every consequential action remains a separate operator-approved domain command with its own authorization, reason and immutable audit. Redaction/retrieval/model/schema/citation failure returns abstain/unavailable rather than ungrounded text. Golden evaluations cover prompt injection, authority escalation, sensitive data leakage, unsupported claims, stale citations and malformed output.
