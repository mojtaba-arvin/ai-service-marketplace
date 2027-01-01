# M8–M14 — Messaging, Admin, Growth, Analytics, B2B, Platform and AI Specification

**Feature IDs:** MSG-001–MSG-006, ADMIN-001–ADMIN-006, GROW-001–GROW-004, AN-001–AN-003, B2B-001–B2B-005, PLAT-001–PLAT-007, AI-001, AI-005–AI-010  
**Status:** adapter, outbox, market-config and AI intake/evaluation foundations exist. B2B-001 and B2B-002 and PLAT-005 are maintainer-accepted (2026-12-31); B2B-003 and dependent order/finance capabilities remain gated. The Growth recurrence engine/persistence foundation and other Growth, analytics and admin capabilities remain separate backlog.

## Platform and adapters (M13)

Market configuration is explicit and immutable after registry construction. Country/market code, locale, currency, IANA timezone and policy version are required; resolution is exact and fails closed. The PLAT-005 capability matrix is keyed by exact market, locale and adapter. Unknown market/locale, unsupported policy version, unavailable adapter or unknown required capability returns a typed error; there is no fallback or inferred adapter. Locale direction is derived from the validated language and explicitly recognizes RTL languages. Representative fixtures cover currency, locale, IANA timezone, RTL direction and adapter availability. Implementation: `internal/marketconfig`, `internal/adapters`.

External effects are behind provider-neutral interfaces. Each adapter needs a deterministic fake, contract tests, bounded timeout/retry, idempotency and unknown-outcome handling. No live credentials are required in CI.

## Messaging (M8)

The transactional outbox is written in the same PostgreSQL transaction as the aggregate. Publishers claim bounded leased batches; delivery is at-least-once; consumers deduplicate by stable event ID and commit the processed marker with business effects. Implementation: `internal/outbox`, `internal/marketplace/outbox.go`, migrations `001` and `019`.

Notification preferences and provider delivery adapters are implemented in PRs #953 and #1057: recipient-scoped durable preferences, explicit opt-in/opt-out, same-transaction producers and default-off worker composition. Delivery remains disabled by default; no production endpoint or credential is configured, and no marketing producer is enabled. The publisher rechecks purpose-specific consent at dispatch. Do not equate a persisted outbox event with successful user notification.

The MSG-004 contact-filter foundation remains module-private under `internal/messaging/chat`. Its policy must explicitly enable email, URL, phone and any additional configured patterns; there are no implicit channel or phone-number defaults. Detection normalizes common Unicode compatibility forms and zero-width obfuscation, redacts matched spans with a fixed placeholder, and returns reason codes without matched values. The filter is defense-in-depth only: it is not participant authorization and does not replace controlled support escalation. PR #1202 (#1201) merged and passed post-merge verification: migration 100 now provides durable order-scoped messages, stable idempotency, bounded history, state-version binding and append-only metadata-only audit, with current customer/professional participant authorization as the initial Orders contract. The service fails closed when explicit contact-filter or positive retention policy is absent.

Child #1203 is terminal: PR #1205 merged into protected `main`; exact-head and post-merge Repository Verification/Security passed, Issue #1203 is closed, and `work/issue-1203-execution` was deleted. It delivered transaction-bound Orders scope resolution, authenticated send/history routes, provider-neutral SSE with Last-Event-ID reconnect, and the tenant-scoped metadata-only `order.chat.message.created` outbox event. Explicit contact-filter/retention environment configuration remains fail-closed: missing or invalid values disable the service (503), with no inferred channels or retention duration. Resolved orders are read-only; pre-acceptance and cancelled orders deny chat. No live realtime vendor is activated.

Child #1208 / PR #1209 is merged into protected `main` at `45a6b50ae78c770daf909c4bdc276a1a0a97c410`; Issue #1208 is closed and its execution ref is absent. Migration 101 provides explicit, reason-coded, expiring, idempotent per-order Support grants and append-only grant/revoke evidence. Support access requires both global Support actions (`support:order_chat:read` and `support:order_chat:send`) and an active order-scoped `read` or `read_send` grant; sending requires both send permissions. The operator grant action is `order_chat:support:grant`. Message/audit rows carry grant provenance, the metadata-only `order.chat.message.created` event permits the `support` sender role, and authorization is re-evaluated in the transaction for history, send and SSE polling. Support access does not bypass tenant, participant-membership or order-lifecycle checks. Child #1210 / PR #1212 is merged at `5b7fc9ecdedfaf77a7cec670920e53bba7470201` with exact-head and post-merge CI/Security verification; Issue #1210 is closed. Child #1211 / PR #1213 is merged into protected `main` at `d1b24309a6518429817102ddde67876f25200a2f`; Issue #1211 is closed and exact-head/post-merge checks passed. The one-shot cleanup command deletes only expired rows with explicitly allowlisted persisted policy versions, uses bounded `FOR UPDATE SKIP LOCKED` claims and the transaction-local deletion guard, and writes append-only metadata-only run evidence in the same transaction. It is disabled by default and has no inferred retention duration. Child #1214 / PR #1215 is complete: the PostgreSQL regression verifies Support read-quota isolation from Customer and Professional identities, bounded Retry-After on exhaustion, and authorization-before-quota after grant revocation. PR #1215 merged at `64dcf1310b8c38c8c0666b0a8c4af43fb76d38e0`; Issue #1214 is closed and exact-head/post-merge CI and Security passed. The execution branch was automatically deleted. MSG-004 is not accepted.

Per-order/per-identity rate limits are implemented by #1210. PostgreSQL atomically enforces separate send and history/SSE-read fixed windows keyed by tenant, order, identity and operation. Counts and windows are validated explicit configuration via ORDER_CHAT_SEND_RATE_LIMIT_COUNT, ORDER_CHAT_SEND_RATE_LIMIT_WINDOW_SECONDS, ORDER_CHAT_READ_RATE_LIMIT_COUNT and ORDER_CHAT_READ_RATE_LIMIT_WINDOW_SECONDS; no defaults are inferred, and incomplete or invalid configuration keeps chat disabled. Successful sends and authorized reads consume quota in the same transaction as their message/history/audit operation; idempotent send replays, authorization failures and rolled-back operations do not consume quota. HTTP throttling returns 429 with a bounded Retry-After; SSE polling emits a terminal rate-limited event with the retry delay. Expired counters are reclaimed in bounded SKIP LOCKED batches. Policy-bound order-chat retention cleanup is implemented by #1211 / PR #1213. Support read quota isolation regression coverage was delivered by #1214 / PR #1215 and is merged. MSG-004 feature acceptance and production provider activation remain separate release gates.

## Admin (M9)

The API is the authorization boundary. Operator/support roles are tenant-scoped and sensitive actions require audit evidence. The admin UI must never rely on hidden controls as authorization. Market configuration changes require explicit permission, validation, audit and fail-closed rollback.

## Growth (M10)

Growth owns service-region SEO, content, referrals, campaigns, attribution, A/B experiments and lifecycle messaging. Recurring service-plan scheduling is a distinct GROW-002 capability and does not change the ownership of subscription commercial or financial state.

- **Pricing / #340** owns package definitions, immutable commercial snapshots, customer approval, subscription lifecycle state/transitions and audit. Growth must not duplicate or write Pricing-owned lifecycle state.
- **Growth / #287** owns the separately approved recurrence policy reference, schedule cursor, occurrence identity/idempotency, retry/failure state and schedule-generation orchestration. Service cadence is independent of the Pricing billing interval.
- **Orders** owns scheduled-order creation through `marketplace.Store.CreateScheduledOrderForSubscriptionOccurrence`. It locks the Pricing subscription row, derives the exact immutable snapshot price-version ID, and creates the order/outbox event in that same transaction. Growth must not write order tables or resolve a replacement active price.
- **Consent / #850** owns purpose-specific grants and revocations. The production worker must call `consent.Service.Require` immediately before every new occurrence; Growth must not create another consent store.
- **Finance** owns payment collection and ledger postings. A scheduled occurrence is not a charge instruction.
- PR #860 implements the timezone-aware recurrence policy/engine/cursor, stable occurrence idempotency, migration 070, Growth-owned PostgreSQL policy/cursor/occurrence persistence, worker lease/retry/failure state and PostgreSQL integration coverage. This is an engine/persistence foundation only; it does not add a production worker, HTTP activation or payment behavior.
- Before production activation, #287 still requires the dedicated worker and Docker/Compose wiring and the immediate current-consent check. Worker-level concurrency and consent-revocation tests remain. Pause/resume catch-up, fulfillment-context source/lifecycle, exact consent scope and retry policy remain explicit product decisions in #869. Missing policy/context/consent must fail closed; no implicit defaults are allowed.

## Analytics (M12)

Tracking: [#87](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/87). Architecture decision: [ADR 0005](../adr/0005-domain-event-envelope.md).

The canonical event envelope is defined in `schemas/domain-event.schema.json`. The outbox package now exposes `AppendDomainEvent` to validate and persist a canonical envelope in the aggregate transaction, including required tenant attribution and a recursive prohibited-field-name guard. `Append` remains for legacy compatibility; existing producers are not yet fully migrated and analytics consumers must reject or quarantine legacy payloads rather than silently reinterpret them. Analytics consumers must receive minimized, pseudonymized event data and must not query operational tables as an implicit cross-module API.

Metric definitions must specify event source, denominator, time window, timezone, deduplication and late-arrival behavior. The shared event-time policy distinguishes producer `occurred_at` from persisted outbox `created_at` ingestion time; `projected_at` is processing provenance only. The current versioned 72-hour allowed-lateness starting policy applies to `order_funnel` and `provider_supply`; quality maturity and finance effective-time/late-posting policies fail closed until #299 and #301 define their own family contracts. The watermark is database UTC wall clock minus family allowed lateness, never an outbox sequence ID or maximum observed event time. The exact boundary is accepted; older arrivals remain immutable late facts, are excluded from normal metric reads and mark the affected cohort `correction_required`. Clock-skewed future source timestamps are quarantined without inventing a skew tolerance. Legacy outbox transaction-start timestamps are explicitly untrusted for event-time comparison and cannot be promoted to exact ingestion time. A correction requires a new shadow generation explicitly configured with `ANALYTICS_INCLUDE_LATE_EVENTS=true`, source/fact/quarantine/duplicate-outcome validation and the existing atomic generation cutover; the old generation remains retained. Ingestion backlog, source coverage and event-time completeness are separate states. `data_ready` remains ingestion-only. Funnel and supply metrics are not accepted until replay, duplicate delivery, schema-version compatibility, source coverage and period-finality behavior are tested.

## B2B (M11)

Tracking: [#88](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/88). Architecture decision: [ADR 0004](../adr/0004-tenant-organization-boundary.md).

### Implemented on `main`

Migration `024_organizations_properties.sql` and the organization API provide a tenant-scoped B2B foundation:

- Create an organization for an authenticated customer/professional identity in the selected tenant; create the initial owner membership in the same transaction.
- Read organizations and active properties only after checking current organization membership. Owners/admins/managers see all active properties; members/viewers see only explicitly delegated properties.
- Create properties only for active owner/admin/manager memberships.
- Invite identities already registered as customer/professional in the same tenant; invitations are pending memberships and are surfaced through `GET /v1/organization-invitations` (maximum 100, newest first) for the authenticated identity and selected tenant.
- The invitee alone can accept its pending invitation. Membership role changes enforce owner/admin/manager policy. Revocation atomically revokes the organization membership and that identity's active property delegations.
- Organization writes and membership lifecycle mutations persist append-only audit records and canonical tenant-scoped outbox events in the same database transaction.
- Organization owners/admins can update organization names/slugs; only owners can archive an organization. Archiving is soft and terminal in this API: it archives child properties, revokes all organization memberships and property delegations, and retains historical rows.
- Owners/admins/managers can update active property metadata; owners/admins/managers can archive properties. Property archive is soft, revokes active delegations, and preserves the property row for downstream order/ledger history.
- Property delegation APIs list, grant, change and revoke property visibility. Owners/admins can grant manager/viewer and change either role; organization managers can grant/revoke viewer only. Only active organization members with member/viewer roles can receive delegations. Property delegation roles currently grant visibility only and do not confer organization-management or property-write authority.
- The API contract is maintained in `packages/contracts/openapi.v1.json`; tenant selection through `X-Tenant-ID` is a context selector, never proof of authorization.

### Authorization invariants

- Tenant is the security/data-isolation boundary; organization is only a business grouping inside that tenant.
- Every operation resolves the authenticated identity against the selected tenant and current organization membership in the database. Token claims and client-supplied tenant IDs are not sufficient authorization.
- Authorization is deny-by-default. Owners may manage all organization roles; admins cannot grant/manage owners; managers may manage only members/viewers and assign only member/viewer. Other roles cannot manage membership.
- The last active owner cannot be demoted or revoked. Membership mutation transactions serialize on the organization row to prevent concurrent last-owner races.
- Property delegation management is limited to owner/admin/manager actors; manager actors may grant/revoke viewer access only. Delegation targets must be active organization members, and property delegation roles currently control visibility only. Changing an organization role across the eligible member/viewer boundary revokes the identity's active property delegations in the same transaction; member<->viewer changes preserve them. Demotion does not reactivate revoked grants; an explicit regrant is required.
- Archiving is non-destructive: archived organizations and properties remain stored; organization archive revokes all memberships and archives child properties, while property archive revokes only that property's delegations. No order or ledger rows are deleted.
- Cross-tenant organization, member, property, delegation and audit-actor references are rejected by composite database constraints.


### Maintainer acceptance boundary — 2026-12-31

B2B-001 (organization and membership model) and B2B-002 (property and location registry) are accepted after PR #1171's same-tenant cross-organization regression test and exact-main PostgreSQL verification. Evidence is recorded in `docs/qa/issue-88-property-membership-access.md` and `docs/progress.md`. This acceptance covers the tenant-scoped organization/property foundation only. It does not accept B2B-003 or enable order/property attribution, consolidated statements, billing, payment capture or ledger writes; ADR 0006 and #57/#10/#87 remain the governing gates.


### Order and financial relationship — designed, not yet implemented

The organization/property registry is not yet linked to order or finance records. The current order schema has tenant ownership but no organization/property IDs; the current payment operations and ledger journals do not carry a reliable order/tenant attribution key. It is unsafe to infer that relationship from customer identity, service-area text, amount, timestamps or journal descriptions.

[ADR 0006](../adr/0006-b2b-order-finance-attribution.md) defines the staged contract:

- A consumer order has neither B2B reference; a B2B order has both organization and property references, constrained to the same tenant and organization.
- The order's tenant remains the security boundary. The actor must hold a separately authorized `service_order.create` capability; property visibility delegation alone is insufficient.
- Attribution is fixed at order creation and the service-location display data is snapshotted. Property rename/archive never rewrites historical orders.
- Order-linked payment operations must carry validated tenant/order references. Existing `payment_ledger_links` then provides the explicit payment-to-journal bridge. Unattributed journals are excluded from organization statements.
- Consolidated statements are replayable read models over eligible immutable postings, partitioned by tenant, organization, property, currency and period; reversals are included and currencies are never combined. No mutable organization balance is introduced.

No association columns, historical backfill, financial read model or billing operation is included in the current implementation. Implementation is gated on automated order tenant-isolation tests (#57), finance invariant tests (#10), maintainer review of their evidence, and canonical event producer/consumer readiness (#87). Legacy rows remain unassigned unless explicitly reconciled with auditable evidence.

### Explicit limits

Invitation delivery is in-app only: no email/SMS, no invitation to identities that do not yet exist in the tenant, and no invitation expiry/re-send workflow. Pending-invitation pagination beyond the bounded first 100, order/ledger aggregation and consolidated billing remain deferred. No payment capture, money movement or production billing is introduced.

Merged implementation and passing CI are not maintainer verification. The feature inventory remains `passes: false` until reproducible negative-path test evidence is reviewed and recorded by the authorized maintainer.

## AI intake and evaluation (M14)

Tracking: [#89](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/89).

AI intake is a non-authoritative suggestion boundary. It receives redacted text, market/locale and allowed catalog categories; validates strict structured output; records model/version/input hash; and must not create orders or decide money, safety, identity, reputation or disputes. Implementation: `internal/aiintake`, `internal/aieval`, `internal/aiintake`.

Golden datasets are versioned and deterministic. Critical-case failures fail evaluation even if aggregate scores pass. No real customer PII or secrets belong in datasets. Model calls are not required for offline CI.


### Professional Copilot boundary

The new `internal/procopilot` package defines an evidence-grounded, advisory boundary for troubleshooting summaries, safety warnings, execution steps, checklists and quote-scope drafts. Retrieval is scoped by market, locale and service code. User text and retrieved evidence are redacted before model invocation; output citations must refer to evidence returned by the retrieval adapter. Strict structured output rejects unknown fields (including payable amounts), invented citations and unbounded content.

Every suggestion is marked `requires_professional_review=true`. The package has no persistence or command execution capability and cannot approve a quote, mutate an order, set a payable amount or decide safety. The versioned golden set and deterministic evaluator are in `internal/procopilot/golden/v1`; offline tests cover redaction, citation provenance, unknown money fields and critical-case regressions.

This is a reusable service boundary, not yet a production API/UI integration or evidence of product-level AI acceptance. Provider wiring, real knowledge-source integration, operator/professional UX and risk-based adversarial evaluation remain open.


### Dispute Triage Copilot

The `internal/disputetriage` package summarizes dispute cases, lists established facts and missing information, and suggests possible next steps using market/locale/type-scoped evidence retrieval. User reason and retrieved evidence are redacted before inference; citations are restricted to retrieved evidence; strict output rejects verdict, refund, settlement and other authority-bearing fields. Every result requires human adjudication. A versioned golden set covers critical evidence references.

This is an advisory backend boundary only. It does not persist a dispute, adjudicate liability, issue a refund, mutate an order or implement evidence storage, API/UI, appeals or adjudicator assignment. Those remain separate TRUST-003 work. No retention policy is assumed.

## Cross-cutting verification

- Outbox: `internal/outbox/*_test.go`, `outbox_integration_test.go`.
- Adapters: `internal/adapters/runner_test.go`.
- Market config: `internal/marketconfig/config_test.go`.
- AI: `internal/aieval/evaluation_test.go`, `internal/aiintake/service_test.go`, `internal/procopilot/service_test.go`, `internal/procopilot/evaluation_test.go`, `internal/disputetriage/service_test.go`, `internal/disputetriage/evaluation_test.go`.

## Explicitly deferred

Do not mark remaining GROW, AN, B2B, ADMIN, MSG or PLAT features complete based on these foundations. MSG-001/002/003/005 and PLAT-005 are accepted; MSG-004/006 and other unaccepted records remain false until their own dependencies, implementation, tests and maintainer evidence are complete.


## Additional full-product capabilities

- **AI-001 Intake Copilot:** schema-constrained text/image extraction, bounded clarifying questions, catalog/policy provenance, PII redaction and golden evaluations. It cannot submit orders or bind prices; customer confirmation and deterministic policy remain authoritative.
- **MSG-006 Masked voice:** order-scoped call sessions use market-configured adapters, participant authorization, number masking, bounded duration and auditable expiry.
- **ADMIN-005 Operations console:** operators inspect order timelines and queues; manual transitions require permission, reason and configured step-up approval, then append immutable audit/domain events.
- **ADMIN-006 Operational dashboards:** order, supply/demand and finance views consume canonical tenant/market-scoped projections. Every metric exposes source, denominator, time window, timezone, freshness and projection version; financial views reconcile to ledger references.
- **PLAT-007 Consent/retention/secrets:** purpose-specific consent and revocation are enforced; retention is configured by the adopter's valid legal policy; secret injection/rotation is externalized and never logged.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


## B2B-004A — Maintenance contract management

Maintenance contracts are tenant- and organization-scoped commercial records. This slice manages the contract and its immutable terms; it does not schedule recurring orders, create orders, charge customers, issue invoices, post ledger entries or activate external payment flows.

### Authorization

- Active organization owners and administrators may create, revise, approve, suspend and terminate contracts.
- Active organization managers may list and read contracts but cannot mutate them.
- Members and viewers have no maintenance-contract access in this initial capability matrix.
- Every request revalidates the actor's active tenant identity membership and active organization membership inside the database transaction. Revocation or role change therefore takes effect on the next request.
- The organization, tenant, actor and every property are checked together. Cross-tenant, cross-organization and archived-property references fail closed.

### Explicit contract terms

Every revision requires:
- One or more active properties and a service scope with explicit market code, service code and human-readable scope description.
- A frequency unit, interval count and visits per interval.
- Explicit entitlements and a limits array (an empty array means no additional contract-specific limits were supplied).
- An explicit approval-required boolean and approver-role list. The initial approver roles are owner and admin only.
- An explicit price basis: a fixed amount with currency, or a reference to an immutable published service-package version. Package-based terms snapshot package/version, price-version, amount, currency and billing interval; the pricing module remains the source of those values.
- Explicit cancellation and renewal clause references, versions and text. No legal clause, notice period, renewal behavior, price, tax, currency or approval default is inferred.

### Versioning and lifecycle

- Contract revisions are append-only and carry a SHA-256 content hash over normalized terms and the property metadata snapshots.
- Each revision snapshots property code, name and location fields. Later property edits or archival do not rewrite historical contract terms.
- The contract root stores a guarded current-version pointer. The database defers the pointer foreign key and verifies that a newly inserted version has at least one property snapshot before commit.
- Commands use tenant/organization/actor/command-scoped idempotency keys and request hashes. Reuse with a different payload conflicts.
- Revision requires the caller's expected_version_id; concurrent stale amendments conflict rather than overwrite one another.
- A contract with approval_requirements.required=true enters pending_approval; an authorized owner/admin listed in the revision's approver roles must approve it before it becomes active. Otherwise creation/revision activates the contract immediately.
- Active contracts may be suspended; non-terminated contracts may be terminated. Termination is terminal. Reactivation of a suspended contract is intentionally not exposed in this slice.
- Contract state transitions, approvals, audit events, command records and outbox events commit atomically. Version, property-snapshot, approval, audit and command history cannot be updated, deleted or truncated.

### HTTP contract

- GET/POST /v1/organizations/{organization_id}/maintenance-contracts
- GET /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}
- GET /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}/versions
- GET /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}/versions/{version_id}
- POST /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}/revisions
- POST /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}/approve
- POST /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}/suspend
- POST /v1/organizations/{organization_id}/maintenance-contracts/{contract_id}/terminate

All mutations require an Idempotency-Key header. Revision and state-transition commands require an expected current version. This contract does not imply recurring-order execution or billing acceptance.
