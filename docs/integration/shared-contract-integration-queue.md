# Shared-contract integration queue (Issue #232)

**Inventory timestamp:** 2026-12-01 07:09 +0400  
**Inspected main:** `9db3841a1a69bca3a6d251e87390baa8d4a4e0c7`  
**Coordinator branch:** `docs/issue-232-integration-queue-current-main-v7`

This is a serialized proposal and ownership ledger. It does not declare any feature accepted, migration applied, PR mergeable, or external consumer compatible. Reconcile every PR against current main immediately before integration; branch heads and check results are mutable.

## Authoritative current-main reconciliation — 2026-12-01

This section supersedes every older inventory, migration allocation and PR-status snapshot below. Inspected main: `9db3841a1a69bca3a6d251e87390baa8d4a4e0c7`. The migration runner registers 001–045; **046 is reserved for #631 after #598 merges**. Migration 047 is reserved for #633 after #631 merges; migration 048+ remains unallocated.

### Completed shared migrations

| Migration | Issue | Current status |
|---:|---:|---|
| 040 | #590 | Finance rule lifecycle persistence merged |
| 041 | #386 | Operator audit-read grant merged |
| 042 | #595 | Tenant-scoped order/payment attribution merged |
| 043 | #596 | Explicit finance ledger account mappings merged |
| 044 | #597 | Idempotent applications and compensating reversals merged |
| 045 | #308 | Finance case workflows merged; case tracking/reconciliation only |

The earlier sections that show #595, #596 or #597 as pending are historical. The mapping specification must say implemented; no default account codes or financial policy were inferred.

### Current shared integration order

1. **#598 / PR #636 — Finance rule lifecycle HTTP/OpenAPI.** Route-only; no migration. The branch also carries #635's effective-until scheduling/activation guard because the routes expose these transitions. PR #636 is open and exact-head checks have not yet been confirmed here; no acceptance or merge is claimed.
2. **#631 — FIN-008 cumulative source-capture exposure.** Product decision recorded; migration 046 reserved after #598. Aggregate payout/refund/chargeback exposure transactionally; unknown outcomes stay reserved; reconciled payout reversal offsets only its original payout. No provider submission.
3. **#633 — FIN-007 settlement mappings.** Separate case-settlement mapping contract and explicit debit/credit account roles; migration 047 reserved after #631. No defaults and no provider submission.
4. **#591 — Support escalation persistence/routes.** Module-private #307 is merged; next shared integration after #633.
5. **#615 — Professional CRM export audit.** Privacy/audit-critical. Persist metadata and hashes only; never persist CSV bodies or unnecessary PII.
6. **#592 — Growth publication persistence/routes.** Module-private #522 is merged; publication and scheduled activation must recheck current eligibility transactionally.
7. **#593 — Professional offline-sync journal/replay.** Module-private #343 is merged; Orders, Identity/device/session, offer and client dependencies must be verified before allocation.

Only one shared migration/HTTP registration/OpenAPI integration may be active at a time. Module-private work may proceed in parallel only on non-coordinator-owned paths. Allocate 046 only when the next proposal is reviewed against the live registry and exact current-main diff.

### Finance case follow-ups — separate product decisions

- **#631:** exposure policy decision recorded; implementation is queued on migration 046 after #598. This is required before provider submission or treating case records as available-balance accounting.
- **#633:** separate case-settlement mapping contract and semantic debit/credit direction recorded; keep it separate from #596 rule mappings. Migration 047 is reserved after #631, subject to a fresh registry check.
- #308 / migration 045 does not enable provider submission or real-money movement.

### Governance, release and compatibility gates

- PR #634 merged: Work Item Guard emits the real required `guard` context; Commit identity uses a separate `bootstrap-guard` context. The guard policy script is protected and checked out from base on subsequent PRs. #627 is closed.
- #562 remains open because the live `protect main` ruleset still does not require `commit-identity`. This is an owner-side ruleset change; #623 cleanup remains blocked until the required check is configured and verified.
- #581 remains open for a reusable maintainer-authorized path for future protected workflow changes. PR #634's exact PR-scoped bootstrap is not a general authorization mechanism.
- #87 external-consumer compatibility, #57 public release/restore evidence, and #318 retention/restore/key-retirement remain separate hard gates. Internal CI is not external-consumer or production evidence.

Historical queue snapshots below are retained for audit context only. Reconcile every new PR against current main and exact-head required checks immediately before merge.

## 1. Ownership contract

Issue #232 is the sole coordinator for shared integration artifacts:

| Shared surface | Coordinator-owned paths | Worker rule |
|---|---|---|
| PostgreSQL migration registry/schema | `apps/api/migrations/**`, migration runner/test harness where needed | Domain workers submit migration proposals; no direct edits |
| HTTP public contract | `packages/contracts/openapi.v1.json`, shared JSON Schemas under `packages/contracts/**` and `schemas/**` | Workers submit DTO/route proposals; no direct edits |
| Event envelope/schema compatibility | `schemas/domain-event.schema.json`, event schemas under `packages/contracts/events/**` | Producer/consumer workers own only private code and tests; schema changes require coordinator review |
| Shared HTTP registration | `apps/api/internal/marketplace/http.go`, `mvp_http.go` | Workers provide handler/application interface proposals; no direct route registration |
| Shared store/domain integration | `apps/api/internal/marketplace/store.go` and shared domain/actor/registration files | Workers do not modify shared wiring/types |
| Cross-module coordination | this queue and feature-linked integration proposals | No feature acceptance flags or production operations |

Root `AGENTS.md` governs all paths. The current repository has no nested `AGENTS.md` files. Module-private ownership remains with the owning feature branch; the coordinator consumes only the documented public application boundary.

## 2. Historical baseline and PR inventory (snapshot at ae156a1; superseded by section 7)

Main is at `ae156a1259a4a6df2a7bafbbd36817e11c1f6d73`. Main contains migrations 001–036; migration 036 is `036_ledger_truncate_guard.sql` and is registered in `apps/api/cmd/migrate/main.go`. Therefore any proposal naming migration 036 is stale/conflicting even if it was valid against an earlier base.

Open PRs at inventory time:

| PR | Head / branch | Scope and relevant files | Integration disposition |
|---|---|---|---|
| #285 | `0fbfb478` docs/issue-224-align-market-code-contract | `apps/api/internal/marketconfig/README.md` | Non-shared docs; preserve and reconcile market-code wording |
| #284 | `e37abd16` feature/issue-262-additive-event-compatibility (Draft) | `order_history.go`, `scheduled_orders.go`, tests, `outbox/http_publisher.go`, tests, OpenAPI | Shared OpenAPI collision with #266/#249; keep Draft until consumer binding and #87 evidence |
| #283 | `912b28ba` chore/issue-282-commit-identity-policy (Draft) | `AGENTS.md`, `COMMIT_IDENTITY.md`, identity-check script | Workflow/policy change; independent of this integration queue |
| #276 | `050f9db7` fix/issue-275-migrate-cancellation-producers-to-canonical-tenant | cancellation code/tests and migration playbook | Blocked by additive compatibility and #87 external-consumer gate |
| #272 | `c0b6b7b5` feature/issue-271-add-external-identity-verification-and-linking | adapter and identity-module private code/tests | Keep private; depends on coordinator-owned nonce/link schema and routes |
| #270 | `7c52307e` feature/issue-269-add-customer-address-book-and-geocoding | adapter and identity-module private code/tests | Keep private; depends on coordinator-owned address/snapshot schema and routes |
| #266 | `ae21f1bd` feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events | analytics/projector regression, order-history/scheduled-order/outbox code/tests, OpenAPI | Overlaps #284 on the same event files and OpenAPI; consolidate once, never merge both copies independently |
| #265 | `a5c84b27` docs/issue-260-record-address-and-provider-integration-boundaries | adapter README and identity spec | Non-shared proposal documentation; reconcile with #270/#272 contracts |
| #264 | `05bac168` docs/issue-259-prevent-command-wide-false-blockers | execution/blocker playbooks | Independent docs |
| #258 | `b0577dd8` docs/issue-257-align-branch-contract | `AGENTS.md`, `CONTRIBUTING.md` | Workflow docs; preserve, review separately |
| #255 | `68e7ae74` feature/issue-228-secure-category-lifecycle-and-market-visibility | `catalog.go`, `catalog_localization.go`, tests, marketplace-core spec | Private catalog logic; behind main; shared route/OpenAPI integration is this issue |
| #252 | `9a7d157f` feature/issue-235-add-provider-neutral-credential-review-lifecycle | trust verification policy and professional verification private code/tests/spec | Separate trust proposal; no shared migration/API registration in this PR |
| #249 | `0a7080de` feature/issue-217-add-separately-authorized-evidence-lifecycle-management | migration 036 proposal, OpenAPI, migrate/bootstrap wiring, evidence code/tests, ADR 0010, progress docs | Shared-path collision: main already owns migration 036; proposal must be renumbered to 037. Branch is 33 commits behind and diverged from current main; preserve its unique implementation and rebuild on current main before integration |

Historical #223 is closed and superseded by #249; it is not an active blocker and was not merged. Its original 036 proposal is preserved in #249. Closed #227 is test-only and does not allocate a migration. Earlier #110/#137 were superseded/recovered into current event work; inspect their closed/open state before relying on old notes.

## 3. Serialized integration queue

No later row may be integrated ahead of an unmet predecessor. Independent module-private work may continue in parallel only within its owned files.

### Q0 — Shared-path collision disposition: #249 (TRUST-002 lifecycle)

**Priority:** prerequisite before any shared migration/OpenAPI write.  
**Proposal:** #249 adds `037_incident_evidence_lifecycle.sql` (renumbered from its conflicting 036 proposal), evidence lifecycle API and tests, permission bootstrap wiring, ADR 0010 update and OpenAPI additions.  
**Shared paths:** `apps/api/migrations/037_incident_evidence_lifecycle.sql`; `packages/contracts/openapi.v1.json`; `apps/api/cmd/migrate/main.go`; `apps/api/cmd/operator-permissions-bootstrap/main.go`; related permission/policy wiring; `docs/adr/0010-private-incident-evidence-lifecycle.md`; `docs/progress.md`.  
**Dependency:** current main includes migrations 001–036; `036_ledger_truncate_guard.sql` is registered in `apps/api/cmd/migrate/main.go`. #249's current branch diverges from main (33 commits behind); its previous CI evidence is not evidence for a replacement head.  
**Decision:** migration 036 remains immutable. Allocate 037 to #249, preserve its feature-owned implementation, and create/reconcile a current-main replacement rather than merging its stale branch. Resolve the OpenAPI and runner changes against current main; do not copy duplicate shared hunks from #351.  
**Acceptance evidence:** exact-head migration up/down rehearsal on disposable PostgreSQL; idempotent migration runner; PostgreSQL authorization/tenant/audit/immutability tests; OpenAPI validation and backward-compatibility diff; required exact-head CI/security checks. Rollback cutoff must be documented. No production rollout or retention policy is implied.

### Q0b — Evidence deletion/recovery follow-up: #351 (TRUST-002)

**Dependency:** #351 is stacked on the old #249 branch and includes #249's evidence lifecycle changes as well as its own deletion/recovery work. Its current branch diverges from main (33 commits behind) and contains migrations 036/037/038; it is not a clean standalone delta.  
**Migration ownership:** after #249's replacement lands as 037, transplant only #351's unique delta onto the updated main and allocate `038_incident_evidence_deletion.sql` and `039_incident_evidence_orphan_inventory.sql` (renumbered from 037/038). Preserve dependency on the #249 schema/API; do not retarget the stacked branch or merge its duplicate #249 implementation.  
**Shared contract reconciliation:** reapply only the additional OpenAPI operations/fields and runner entries once; reconcile `evidence.go`, `evidence_http_integration_test.go`, `migration_test_helpers_test.go`, `operator_permissions.go`, `policy.go`, bootstrap wiring and shared docs against the merged #249 contract. Resolve overlapping hunks by semantic diff, not by choosing one branch's whole file.  
**Acceptance evidence:** exact-head PostgreSQL migration ordering/up/down rehearsal for 037–039, migration-runner checksum/repeatability tests, tenant/legal-hold/claim/delete/retry/audit/orphan/key-rotation regression tests, OpenAPI compatibility validation and exact-head CI/security/Work Item Guard. The coordinated database + evidence-volume + key-ring restore rehearsal remains an explicit operational gap; do not retire historical keys or mark #318 accepted.  

### Q0c — Analytics event-time finality: #354 (ANALYTICS)

**Dependency:** #354 diverges from current main by 132 commits and its branch adds `036_analytics_event_time_policy.sql`, which collides with main's registered 036. Do not merge or simply rename its migration in isolation.  
**Migration ownership:** allocate `040_analytics_event_time_policy.sql` only on a fresh current-main replacement after Q0/Q0b sequencing is reconciled. Update the migration runner and migration test fixtures in the same change; do not alter the existing 036 ledger guard or rewrite historical outbox rows.  
**Shared contract reconciliation:** rebase the analytics projector/summary/worker and OpenAPI changes against the actual current analytics APIs. Preserve the separation of `occurred_at`, outbox `created_at`, and `projected_at`; fail closed for finance/service-quality families without approved maturity rules; keep late facts and correction generations explicit. Resolve the OpenAPI and `cmd/migrate/main.go` overlap with #249/#351 exactly once.  
**Acceptance evidence:** PostgreSQL tests for watermark boundaries, delayed/out-of-order/duplicate/conflicting events, legacy timestamp quarantine, deterministic correction replay and tenant/market provenance; OpenAPI backward-compatibility and exact-head CI/security. No production rebuild/cutover is implied.  

### Q1 — CAT-001–003 catalog API integration: #228 / #255

**Module-private owner:** #255 owns `apps/api/internal/marketplace/catalog.go`, `catalog_localization.go`, their tests and `docs/specs/marketplace-core.md`. CAT-002's existing `providers.go` remains provider/eligibility-owned; do not move or duplicate it.  
**Coordinator-owned shared paths:** `apps/api/internal/marketplace/mvp_http.go` / route registration in `http.go`; `packages/contracts/openapi.v1.json`; migration registry only if a proven schema gap exists.  
**Existing persistence:** migrations 004 (catalog) and 008 (localization) are already on main. Do not create duplicate taxonomy/visibility/translation tables.  
**Proposal to integrate:** map each lifecycle action (create, move, enable, disable) to the existing catalog application boundary and the explicit platform catalog-management grant; map market/locale discovery to existing market visibility and translation reads; include ancestor-aware visibility, selected market+locale validation, bounded pagination and stable error semantics. No public provider write API or provider policy is inferred from this catalog proposal.  
**Dependencies:** #255's private implementation reconciled onto current main; exact auth actor/grant and marketconfig APIs; Q0 OpenAPI ownership clearance.  
**Acceptance evidence:** PostgreSQL positive/negative tests for authorization, cross-tenant denial, parent/child hierarchy races, cycles, disabled ancestors and market visibility; handler tests for all route methods and invalid market/locale; OpenAPI schema/operation coverage; old route compatibility; exact-head CI. Migration only if a concrete missing constraint is demonstrated with owner-approved proposal.

### Q2 — IDENT-008/009 address, snapshot, nonce and provider integration: #234 children #260/#269/#271/#273

**Module-private owners:** #269/#270 owns `apps/api/internal/marketplace/addresses.go`, `apps/api/internal/adapters/geocoding.go` and private tests. #271/#272 owns `addresses_identity.go`, `identity_token.go` and private tests. #260/#265 owns integration-boundary documentation. #273 is a recovered combined branch; preserve its unique commits but do not merge duplicate implementations on top of #270/#272. Reconcile exact unique diff against both replacement PRs first.  
**Coordinator-owned shared paths:** migration file(s) under `apps/api/migrations/**`; `packages/contracts/openapi.v1.json`; shared identity HTTP route registration in `http.go` / `mvp_http.go`; shared store/domain wiring and order linkage in `store.go` / order creation boundary.  
**Migration proposal (next available number after Q0 is accepted):** additive schema for customer saved addresses; immutable order service-address snapshots; nullable source-address FK from order using RESTRICT; unique external provider-subject links to an existing identity; persisted one-time provider nonce digests with expiry/consumption. Use text IDs consistent with current tables. Add owner/tenant/market indexes, coordinate range checks, one-default-per-identity/tenant/market uniqueness, provider-subject uniqueness and nonce replay constraints. Exact FK names and current order/identity column compatibility must be verified against main before authoring.  
**Order:** (1) resolve and lock authenticated identity/tenant/market context; (2) persist saved address; (3) atomically create immutable snapshot with order and optional RESTRICT source FK; (4) enforce snapshot visibility only to customer and assigned professional; (5) provider linking consumes nonce and creates unique link in one transaction; provider login resolves only existing link and issues normal opaque session.  
**API proposal:** customer address list/create/update/delete/default/geocode; provider link/login start/callback. Exact paths and DTOs must be aligned with existing route conventions before OpenAPI publication. Never expose tokens, assertions, nonce digests, raw provider claims or unredacted address data in logs/events/errors. No email-only linking.  
**Dependencies:** #269/#271 private diffs reviewed and current-base CI; #260 boundary decisions; Q0 migration/OpenAPI collision cleared; exact marketconfig capability contract. #273 branch unique changes preserved/dispositioned.  
**Acceptance evidence:** PostgreSQL tests for CRUD, customer/tenant/market isolation, default races, FK restrict, concurrent order/delete, snapshot immutability after saved-address edits, assigned/unassigned professional visibility, unique provider subject, nonce expiry/replay/atomic consumption and session issuance only from verified linked identities. Adapter tests remain deterministic/offline. OpenAPI/route auth tests and exact-head CI. No live credentials, provider activation, production geocoding or backfill.

### Q3 — Canonical event consumer and compatibility gate: #87 / #262 / #284

**Shared artifacts:** `schemas/domain-event.schema.json`; event schemas under `packages/contracts/events/**`; `packages/contracts/openapi.v1.json`; publisher/timeline integration points.  
**Current producers/consumers:** scheduled-order work #263/#266; cancellation work #275/#276; recovered compatibility #262/#284; in-repo analytics projector.  
**Compatibility design:** preserve historical `payload` byte/shape semantics for all legacy events. Add canonical envelope only as a distinct optional field where a consumer explicitly tolerates unknown fields; malformed/mixed legacy-version payloads fail closed. Validate event type, schema version, aggregate ID and tenant ID against persisted authorized aggregate context. Do not reinterpret a legacy business object's `version` as envelope version.  
**External-consumer gate:** repository currently documents a generic `OUTBOX_PUBLISH_URL` HTTPS sink but does not name concrete downstream consumers, owners or accepted schemas. Internal analytics/projector tests are not external-consumer evidence. Inventory each actual sink/client, version and owner; obtain per-consumer contract test or a named, approved versioned migration window with rollback and compatibility owner. Until that exists, do not enable a publisher shape change that could break an external sink.  
**Dependencies:** Q0 OpenAPI conflict resolution; consumer inventory and tests under #87; consolidate #284 and #266 overlapping order-history/scheduled-order/outbox/OpenAPI hunks exactly once. #276 depends on the same adapter plus #87.  
**Acceptance evidence:** schema validation at publisher/consumer boundary; positive and negative contract tests for every actual sink; tenant/aggregate binding; duplicate/replay/reorder behavior; malformed envelope, unsupported version, unknown optional field and legacy payload regression tests; privacy tests rejecting phone/token/address/evidence fields; exact-head CI. No event producer is unblocked solely by internal CI.

### Q4 — Cancellation producer integration: #275 / #276

**Private owner:** `apps/api/internal/marketplace/cancellation.go` and tests; `docs/playbooks/canonical-cancellation-event-migration.md`.  
**Shared dependency:** Q3 compatibility adapter and #87 external-consumer gate.  
**Acceptance evidence:** PostgreSQL atomicity of cancellation/order/booking release/outbox; idempotent replay emits exactly one event; canonical tenant derived from persisted authorized order/Actor; legacy business fields preserved; sink contract tests for every consumer. Until Q3 is satisfied, keep PR #276 unmerged.

### Q5 — Other shared proposals and conflicts

- **#386 / ADMIN-003 audit-read prerequisite:** PR #450 owns only the module-private action constant, closed grant allowlist and deny-by-default regression. Coordinator-owned migration 041 must add exactly `operator:audit:read` to the CHECK constraints on `operator_action_grants.action` and `operator_permission_events.action`, preserving all existing tuple/immutability constraints; update migration runner and migration tests. Add only this literal to the OpenAPI operator-action enum. Do not edit historical rows or implement ADMIN-003 search here. Until migration/OpenAPI integration lands, the database correctly rejects this action.
- **#308 / FIN-006 payout/refund/chargeback:** PR #353's current branch contains migration `037_finance_case_workflows.sql`, migration-runner registration and edits to `policy.go` / `operator_permissions.go`. This collides with Q0 migration 037 and #386's shared action allowlist. Proposed migration 042 after 037–041, with one coordinator-owned runner update and explicit `finance:case:manage` action/allowlist integration alongside #386. Preserve immutable ledger and no-real-money boundaries. #308 has delegated the fraud evaluator to existing AI-008 / #374; do not duplicate it.
- **#89 / AI adversarial/privacy evaluation:** PR #459 is the linear-history replacement for the AI-only evaluation/redaction/provenance slice; it excludes already-merged #357 CI optimization and #344 service-form behavior. The verification script preserves the current deployment-config self-test and emits the AI report even when duplicate Go tests are skipped. PR #346 is closed as superseded; its branch remains historical.
- **#454 / TRUST-003 adopter dispute policy:** Draft PR #455 defines only the versioned policy-bundle metadata/decision-group contract and explicit `NOT_CONFIGURED` behavior; it contains no adopter values. #320 must remain blocked until an authorized adopter/product/legal source supplies and approves every required policy decision. FIN-002 #225 is closed; TRUST-002 #217/#318 remain open.
- **#374 / AI-008 explainable fraud signals:** PR #458 is the linear-history replacement for the module-private provider-neutral advisory contract/evaluator with mandatory source EvidenceVerifier, redaction-before-optional-model inference, synthetic golden dataset and fail-closed evaluation; PR #385 is closed as superseded and its branch remains historical. It does not provide production scoring thresholds, live provider, or financial/account actions. FIN-006 / #308 may consume only this approved signal contract after source attribution and TRUST-003 boundaries are available.
- **#310 / FIN-007 invoice/tax snapshots:** PR #352 is a pure module-private calculator/spec/test slice, with no durable invoice/tax persistence, authorization or HTTP route. Proposed migration 043 only after #308's 042 and explicit order→payment→journal attribution are integrated. Coordinator must own immutable invoice/tax snapshot tables, correction references, tax-rule provenance constraints, migration runner, PostgreSQL concurrency/immutability tests and HTTP/OpenAPI registration. No tax rates, jurisdiction policy, invoice numbering, retention or legal rules may be invented.
- **#373 / FIN-004 payment webhook application:** PR #453 is a Finance-owned atomic handler using existing migration 011 (no new migration proposed). It changes `PaymentWebhook` in `payment.go`; #308 / PR #353 changes the same type/file, notably `FailureCode`. Coordinate one shared type update and land the atomic #373 handler before #308's case callback adapter. Route/OpenAPI/canonical event registration remains #232-owned.
- #252/#235 TRUST-008: PR #252 merged on 2026-11-30 at `87006e26`; its source branch was auto-deleted. The module-private provider-neutral policy/adapter package and TRUST-001 review-state correction are on main. No migration or shared route was included. Durable credential/consent/audit persistence, private evidence storage integration, HTTP/OpenAPI and production dispatch wiring remain open; no provider, retention or legal policy is invented.
- #417/#224: market-code docs only; PRs #285 and #363 are closed exact-diff duplicates. Reconcile #417 against current main before merge.
- #283/#365 commit identity policy and attribution tests: review separately; they do not allocate migration or shared contract paths.
- #354 Analytics event-time finality: coordinator-owned migration/OpenAPI/analytics integration. Its migration 036 conflicts with main; allocate 040 on a fresh current-main replacement after #249 (037) and #351 (038/039) have been reconciled. Its 132-commit divergence and old exact-head checks make the existing branch ineligible for direct merge.
- #283/#258 change root agent/commit policy; review separately and do not let their branch changes overwrite this queue.
- No active PR is authorized to change `feature_list.json` acceptance fields through this coordinator.

## 4. Migration sequence and collision rules

1. Mainline migrations 001–036 are present on main; 036 is `036_ledger_truncate_guard.sql` and is registered in the runner.
2. Allocate 037 to #249's evidence-lifecycle migration on a current-main replacement; never rename or replace main's 036.
3. Allocate 038 and 039 to #351's deletion and orphan-inventory migrations, respectively, only after #249's 037 contract is integrated. Transplant #351's unique delta; do not merge the stacked branch wholesale.
4. Allocate 040 to #354's analytics event-time policy migration on a fresh current-main replacement after the evidence migrations are reconciled.
5. Allocate 041 to #386's exact `operator:audit:read` grant CHECK-constraint and OpenAPI action-enum update, only after the previous slots are reconciled.
6. Allocate 042 to #308's FIN-006 case workflow schema after #386's 041 integration; coordinate `finance:case:manage` action/allowlist changes and migration-runner registration in the same coordinator-owned integration.
7. Allocate 043 to #310's FIN-007 durable invoice/tax snapshot schema only after #308's source order/payment/journal attribution is integrated. Include append-only invoice/correction provenance, versioned tax-rule snapshots and tenant-scoped source constraints; do not encode adopter legal/tax policy.
8. Catalog Q1 should reuse 004/008 unless concrete schema inspection proves a missing constraint/table. No speculative migration.
9. Address/provider Q2 receives the next available migration number only after its predecessors are integrated and the exact main schema is re-read. Its proposal must include address, immutable snapshot/order linkage, external identity link and nonce state with all constraints.
10. Event Q3 should be schema/compatibility work without rewriting historical outbox rows. Do not create a migration merely to transform legacy payloads; use additive/versioned compatibility and a reviewed migration window.
11. For any future migration: one coordinator-owned PR at a time; additive expand/contract; estimate locks; verify constraints against existing data; document rollback cutoff; run supported PostgreSQL migration tests and `make verify-full`. Never use destructive rollback after dependent data exists.

## 5. ADR invariants and global acceptance gates

- **ADR 0004:** tenant is the security boundary; organization is not a tenant or authorization shortcut. Cross-tenant references fail at database and service boundaries.
- **ADR 0005:** canonical v1 event identity/type/version/time/tenant/aggregate/data; tenant derives from authorized aggregate context; minimize data; no historical payload rewrite; idempotent at-least-once consumers.
- **ADR 0006:** B2B order attribution is explicit and tenant-preserving. Never infer tenant/organization/property/order attribution from identity, amount, description, timestamp or location similarity. No mutable organization balance or real-money movement.
- OpenAPI is the HTTP source of truth; JSON Schema is the event/payload contract source. Compatibility changes require old/new contract tests and version/rollback evidence.
- Every adapter has local fakes; CI requires no live third-party credentials.
- No production backfill, destructive migration, payment movement, legal/tax/retention policy invention or production provider activation.
- No feature is accepted merely because its PR merges. Record exact-head PostgreSQL, contract, security and required CI evidence; maintainers decide acceptance.

## 6. Coordinator verification checklist

- [ ] Re-read current main and every candidate PR diff before each integration.
- [ ] Confirm exact owner and file allowlist for each module-private worker.
- [ ] One active writer for each migration number and each shared OpenAPI/HTTP/store file.
- [ ] PostgreSQL migration up/down rehearsal on disposable database; migration runner repeatability.
- [ ] PostgreSQL concurrency, tenant-isolation, authorization and immutability tests.
- [ ] OpenAPI parse/lint and backward-compatibility check; JSON Schema validation.
- [ ] Event contract tests cover every actual consumer, not only in-repo fixtures.
- [ ] `make verify` and `make verify-full` outcomes recorded exactly; no inferred passes.
- [ ] Exact-head required CI/security checks green after final integration commit.
- [ ] Dependent issues unblocked only with exact artifact links and passing evidence.
- [ ] No `feature_list.json` acceptance mutation by module workers or this queue.

**Inventory result:** queue established; shared implementation is not yet integrated. The only safe immediate work is module-private development within existing PR ownership and the explicit Q0 reconciliation. No dependent issue is unblocked by this document alone.

## 7. Current-main reconciliation checkpoint (2026-11-30)

**Current main:** `87006e261d808dcd0422cf503855534e1d13d873` (PR #440 merged after all exact-head CI, Security and Work Item Guard checks passed).

The inventory in section 2 is historical and must not be used as current branch or PR state. The following comparisons were re-run against the current `main` above:

| Work | Current branch / PR | Ahead / behind main | Exact-head checks observed | Disposition |
|---|---|---:|---|---|
| TRUST-002 evidence lifecycle | #249 `feature/issue-217-add-separately-authorized-evidence-lifecycle-management` | 46 / 54 | CI, Security, Guard passed on old head | Draft; migration 036 conflicts with main's ledger guard. Preserve unique implementation; rebuild on current main with migration 037. |
| TRUST-002 deletion/recovery | #351 `feature/issue-318-retryable-evidence-deletion` | 113 / 54 | CI and Security passed; Work Item Guard absent | Stacked on old #249 and carries duplicate lifecycle work plus migrations 036/037/038. Do not retarget wholesale. After #249 replacement lands, transplant only unique deletion/orphan delta as migrations 038/039 and rerun all gates. |
| AN event-time finality | #354 `feature/issue-314-analytics-event-time-finality` | 104 / 154 | CI, Security, Guard passed on old head | Migration 036 conflicts. Create current-main replacement and allocate migration 040; preserve event-time semantics and exact migration runner ownership. |
| Catalog lifecycle | #255 `feature/issue-228-secure-category-lifecycle-and-market-visibility` | 10 / 165 | CI, Security, Guard passed on old head | Do not merge stale branch. Reconcile module-private code against current main and coordinate shared HTTP/OpenAPI registration here. |
| Scheduled-order canonical producer | #266 `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | 26 / 181 | CI, Security, Guard passed on old head | Mergeability false; reconcile against merged compatibility PR #284 and current producer/consumer contracts. Do not copy stale OpenAPI/order-history hunks. |
| Cancellation canonical producer | #276 `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | 8 / 165 | CI, Security, Guard passed on old head | External sink compatibility remains a hard gate. Current internal CI is not evidence for actual downstream consumer acceptance. |
| Credential review | PR #252 / #235 | merged at `87006e26`; source branch auto-deleted | Exact-head CI, PostgreSQL/browser, production images, all CodeQL, dependency review and Guard passed | Module-private TRUST-008 policy/adapter and TRUST-001 review-state correction merged; #235 remains open for durable persistence, private evidence and dispatch/API integration. |
| AI-008 fraud signals | #458 / #374 `feature/issue-374-explainable-fraud-signals-linear` | 2 / 0 | Exact-head checks pending | Linear-history replacement for the module-private advisory contract/evaluator; PR #385 closed as superseded, original branch retained. |
| AI safety/evaluation gates | #459 / #89 `test/issue-89-ai-safety-evaluation-linear` | 3 / 0 | Exact-head checks pending | Linear-history replacement for offline seven-capability evaluation, redaction and complete provenance; PR #346 closed as superseded. |
| TRUST-003 dispute policy | #455 / #454 `docs/issue-454-adopter-dispute-policy-bundle` | 1 / 0 | Exact-head checks pending | Draft policy contract only; no policy values. #320 blocked pending adopter approval and #217/#318. |
| TRUST-003 dispute workflow | #320 `feature/issue-320-human-reviewed-dispute-case-workflow` | no branch/PR | Not started | Reserved branch only; waits on TRUST-002 #217/#318 and approved policy #454. FIN-002 #225 is closed. |
| FIN-006 payout/refund/chargeback | #353 / #308 `feature/issue-308-payout-refund-chargeback-cases` | 66 / 158 | No checks observed for current head after the compile fix | Draft; migration 037 conflicts. Shared migration/runner/action paths require #232; proposed migration 042 after 041. Fraud evaluator belongs to #374. |
| PRO-003 offline sync | #359 / #343 `feature/issue-343-professional-offline-sync` | 12 / 0 | Exact-head checks pending after current-main sync | Draft private protocol/reference core; no migration, route, OpenAPI or Store wiring. |
| FIN-007 invoice/tax snapshots | #456 / #310 `feature/issue-310-invoice-tax-domain-linear` | 3 / 0 | Exact-head checks pending | Linear-history replacement for the bounded module-private domain slice; durable persistence, tenant authorization and source attribution remain open. PR #352 closed as superseded; old branch retained. |
| PRO CRM/reporting | #360 / #342 `feature/issue-342-professional-crm-business-reporting` | 13 / 0 | Exact-head checks pending after current-main sync | Draft module-private CRM/reporting; invoice attribution and #232 audit/HTTP integration remain. |
| Release verification | #452 / #57 `test/issue-57-marketplace-release-verification` | 10 / 0 | Exact-head checks pending after current-main sync | Draft OTP regression/evidence matrix; deployed SHA, real OTP, public smoke and off-host restore remain external gates. |
| FIN-004 atomic payment webhook | #457 / #373 `feature/issue-373-payment-webhook-application-linear` | 3 / 0 | Exact-head checks pending | Linear-history replacement for the atomic receipt/state/audit handler using existing migration 011; PR #453 closed as superseded, original branch retained. |
| ADMIN-003 audit-read prerequisite | #450 / #386 `feature/issue-386-operator-audit-read-permission` | 4 / 0 | Exact-head checks pending after current-main sync | Draft private action/allowlist foundation; proposed migration 041 and OpenAPI enum remain coordinator-owned. |
| Agent execution playbook | #449 / #259 `docs/issue-259-prevent-command-wide-false-blockers` | 11 / 0 | Exact-head checks pending after current-main sync | Documentation-only on exact reserved branch; duplicate #444 closed. |
| Cross-module queue | #460 / #232 `docs/issue-232-integration-queue-linear` | self / 0 | Exact-head checks pending | Linear-history documentation replacement; PR #451 closed as superseded and original branch retained. |

Additional branch/PR observations:
- PR #284 (additive event compatibility) is merged. Its internal publisher/timeline compatibility work does **not** establish external sink acceptance; that remains #275/#276's gate.
- PR #440, #445 and #446 are merged. #445 records Issue #88 property-membership evidence; #446 reconciles Issue #16 analytics scope. Neither merge by itself closes its parent issue.
- PR #252 merged as `87006e26`; its source branch was auto-deleted. Issue #235 remains open for durable consent/credential/audit persistence, private evidence integration and dispatch/API wiring.
- PR #352, #346, #385, #453 and #451 are closed as superseded because their branches accumulated multiple two-parent sync commits and GitHub rejected rebase merge under linear-history rules. Their branches were not force-rewritten or deleted; linear replacements are #456, #459, #458, #457 and #460 respectively.
- #270/#272 remain module-private address/identity adapter branches; they still require coordinator-owned schema, nonce/link persistence, OpenAPI and route registration. #273 is a recovered combined branch and must not duplicate #270/#272.
- #249/#351/#354/#255/#266/#276 remain stale and cannot be merged on historical CI. Their current divergence is recorded in the table; migration 036 conflicts on #249/#351/#354 and the external sink gate remains for #276.
- #308 / PR #353 remains 66 ahead / 158 behind and includes a conflicting migration 037 plus shared runner/permission files. It is not mergeable as-is. The atomic webhook boundary is now in linear PR #457; #308 must reuse it rather than duplicate receipt/state handling.
- CI workflow optimization #357 and conditional service-form behavior #344 are already separate merged work; the linear AI safety replacement #459 excludes those out-of-scope changes.
- Branch refs retained for superseded PRs are historical evidence, not active implementation. Branch existence alone is not proof of an open PR or unique unmerged work; compare tree content and PR state before deletion.
- Current main is `87006e261d808dcd0422cf503855534e1d13d873`; the branch table above is the current comparison snapshot.

### Updated serialized integration order

1. **Q0 — #249 / TRUST-002 lifecycle:** current-main replacement; allocate 037; preserve current main's migration 036. Require PostgreSQL up/down, runner repeatability, authorization/tenant/audit/immutability, OpenAPI compatibility, exact-head CI/Security/Guard.
2. **Q0b — #351 / TRUST-002 deletion and orphan inventory:** only after Q0 contract is merged; transplant unique delta; allocate 038/039. Require legal-hold, claim/delete/retry/audit/orphan/key-rotation and coordinated database + evidence-volume + key-ring restore rehearsal.
3. **Q0c — #354 / AN event-time finality:** independent analytics semantics but shared migration runner/OpenAPI. Fresh current-main replacement after Q0/Q0b numbering is fixed; allocate 040. Never rewrite historical outbox timestamps or treat proposed 72-hour values as finance/service-quality finality.
4. **Q0d — #454 / TRUST-003 policy inputs:** collect adopter-approved policy values with provenance; no migration and no default values. #320 cannot enable dispute transitions until #454 is approved and #217/#318 evidence boundaries exist.
5. **Q1 — #255 / CAT lifecycle:** reconcile private code to current main; integrate existing category routes and OpenAPI through this coordinator. Reuse migrations 004/008; no duplicate tables.
6. **Q2 — #270/#272/#273 / IDENT-008/009:** consolidate unique private deltas and allocate address snapshot, external identity link and nonce schema only after exact current-main schema inspection. No live provider credentials, email-only linking or inferred ownership.
7. **Q3 — #266/#276 / canonical event producers:** use merged #284 additive compatibility; consolidate shared files once. Keep external sink/consumer evidence as a gate, not a local fixture assumption.
8. **Q4 — #386 / ADMIN-003:** allocate 041 only after preceding shared migrations are reconciled; add exact `operator:audit:read` DB grant constraint and OpenAPI enum through the coordinator.
9. **Q5 — #308 / FIN-006:** allocate 042 after 041; integrate human-reviewed case schema, explicit financial authorization and shared action/runner registration. Reuse #457's atomic webhook application boundary and #458's AI-008 advisory signal contract.
10. **Q6 — #310 / FIN-007:** allocate 043 only after #308's explicit order/payment/journal attribution is integrated. Preserve immutable invoice/tax provenance and tenant authorization.
11. **Q7 — #373 / FIN-004:** no new migration; use existing migration 011. Merge the module-private atomic application service before #308's callback adapter; #232 owns HTTP/OpenAPI/canonical event registration and the one shared `PaymentWebhook` type update.
12. Other module-private work proceeds in parallel only within its explicit file ownership. Do not block unrelated work on these shared-path queues.

### Current migration sequence

- 036 remains `036_ledger_truncate_guard.sql` on main.
- 037: #249 incident evidence lifecycle.
- 038: #351 incident evidence deletion.
- 039: #351 orphan inventory.
- 040: #354 analytics event-time policy.
- 041 (proposed): #386 exact `operator:audit:read` grant CHECK constraint and OpenAPI action enum.
- 042 (proposed): #308 FIN-006 dispute/payout/refund/chargeback case schema and authorization/audit boundaries.
- 043 (proposed): #310 FIN-007 durable invoice/tax snapshot and correction schema, after explicit source attribution.
- #373 uses existing migration 011; no new migration is proposed.
- #454 adopter dispute policy is a versioned policy contract; no migration or values are created until adopter approval.
- Catalog Q1 reuses 004/008 unless inspection proves a missing constraint.
- Address/provider Q2 receives the next available migration number after predecessors and exact main schema are re-read.
- One coordinator-owned shared migration/OpenAPI writer at a time; no migration renumbering by changing a filename alone. Update runner registration, fixtures, rollback plan and PostgreSQL tests together.

### Acceptance and safety boundary

This checkpoint is a current branch/dependency assessment, not a claim that migrations have been applied, features accepted, external consumers tested, or production systems operated. Old-head CI is historical evidence only. No `feature_list.json` acceptance fields, live credentials, production payment behavior, production backfills, or protected shared implementation files are changed by this queue document.


### New dependency notes (2026-11-30)

- **TRUST-008 / #235:** PR #252 merged at `87006e26`; its source branch auto-deleted. Issue #235 remains open for durable credential/consent/audit persistence, private evidence integration, HTTP/OpenAPI and production dispatch wiring.
- **TRUST-002 / #217 and #318:** both remain open. PR #249/#351 are stale and their migrations must be rebuilt as 037–039; do not merge old branches wholesale.
- **TRUST-003 / #320:** no implementation branch or PR exists; only the branch name is reserved. FIN-002 #225 is closed/satisfied. #320 waits on #217/#318 and adopter-approved policy #454. Draft PR #455 defines only the `NOT_CONFIGURED` policy contract; no values are supplied.
- **FIN-004 / #373:** linear PR #457 is 3 commits / 0 behind and uses existing migration 011. It atomically verifies, deduplicates receipt, applies outcome and appends audit; failure-code metadata is optional, success requires external reference. PR #453 is closed as superseded, old branch retained. #232 owns HTTP/OpenAPI/canonical event registration and shared `PaymentWebhook` integration with #308.
- **FIN-006 / #308:** PR #353 is 66 ahead / 158 behind, has a migration-037 collision and shared runner/permission paths. The compile fix adding `crypto/subtle` is not CI evidence. Proposed migration 042 follows #386's 041. Reuse #457 atomic webhook application and #458 AI-008 signals; do not duplicate them.
- **FIN-007 / #310:** linear PR #456 is 3 commits / 0 behind. PR #352 is closed as superseded because GitHub rejected rebase merge on multiple merge commits; its old branch remains historical. The pure calculator rejects whitespace/duplicate source references. Durable persistence, tenant authorization and Order→Payment→Journal attribution remain open; migration 043 is downstream of #308.
- **AI-008 / #374:** linear PR #458 is 2 commits / 0 behind; PR #385 is closed as superseded and its branch retained. The module-private advisory signal contract requires source EvidenceVerifier, redaction-before-model and synthetic evaluation; no production thresholds or live providers.
- **AI safety / #89:** linear PR #459 is 3 commits / 0 behind; PR #346 is closed as superseded and its branch retained. It excludes already-merged CI optimization #357 and service-form behavior #344, preserves current deployment-config validation, and runs the AI report even when duplicate Go tests are skipped.
- **TRUST-003 / #454:** PR #455 is a Draft policy contract only; adopter values and approval provenance are still missing. #320 remains blocked.
- **AI-006 / #415:** remains blocked until #320 and private evidence boundaries are implemented; #89 is an additional adversarial/privacy/prompt-version gate.
- **PRO-003 / #343, CRM / #342, release / #57, agent playbook / #259, admin audit / #386:** their active branches are current-main synced but exact-head checks must be rerun after each base update; no production interoperability, deployed release or admin audit API is implied.
- **Coordinator / #232:** linear PR #460 is the current one-commit queue document; PR #451 is closed as superseded, its original branch retained.
- No migration number is allocated by this document alone. Each slot becomes allocated only when the coordinator accepts a complete proposal and integrates the migration, runner, fixtures, rollback and PostgreSQL evidence together.


### Execution reconciliation (2026-11-30, after FIN-004/FIN-007 merges)

- Current main: `74a17a88d627bbab3899236c6b03df30476374b5`. PR #461 merged FIN-004 atomic webhook application using existing migration 011; Issue #373 is closed. PR #471 merged the module-private FIN-007 invoice/tax snapshot calculator; Issue #310 remains open for persistence, tenant authorization, issue/correction/export operations and authoritative Order→Payment→Journal attribution.
- PR #488 is the current-main replacement for Issue #259's execution playbook; the prior #449/#467/#476 branches remain historical. Exact-head checks pending.
- PR #489 is the current-main replacement for Issue #89's product-wide offline AI safety evaluation; PR #490 is the current-main replacement for Issue #374's advisory fraud-signal contract. Neither is accepted until exact-head checks and merge.
- PR #475/#477/#478/#479 are earlier current-main slices for #386/#57/#342/#343 and must be refreshed after the latest main advance before merge. PR #481/#482/#483 similarly represent #228/#269/#271 and require current-main refresh.
- PR #485 separates FIN-008's pure rule evaluator from its stale migration proposal. The old migration 036 conflicts with main's existing 036; #232 must allocate migration 044 only after the 037–043 queue is resolved, with runner, authorization, append-only evidence and PostgreSQL tests. No rates/policies are seeded.
- Issue #480 owns external outbox consumer inventory, owner confirmation and consumer-owned compatibility evidence or approved migration/rollback. This is a hard prerequisite for producer migrations #263/#275; local CI is not evidence of external sink acceptance.
- Issue #484 owns explicit authorized tenant context for legacy `CreateOrder` and `CreateOrderFromPrice` producers. #263 remains limited to scheduled orders with verified Actor context; never infer tenant identity.
- #308 FIN-006 must reuse #461's atomic webhook application and establish explicit Order→Payment→Journal attribution before #310 can persist/issue invoices. Its current PR #353 is stale (66 commits ahead / 160 behind) and conflicts on migration 037/shared payment and permission paths; no merge is permitted without a coordinator-owned rebuild.
- #217/#318 evidence lifecycle branches #249/#351 remain stale and share migration runner, permission, OpenAPI and storage paths. Migration 036 is occupied on main; rebuild as 037–039 only under coordinator ownership with PostgreSQL, retention/legal-hold and recovery evidence.
- #314 analytics event-time policy PR #354 proposes migration 036 and is stale (104 ahead / 160 behind); rebuild as proposed 040 only after TRUST-002 037–039, and keep metric-family finality gates explicit.
- #263/#275 event producers remain blocked by #480; #263's legacy CreateOrder/CreateOrderFromPrice tenant-context gap is tracked separately in #484.
- All superseded PRs are closed, but their branches are retained as historical evidence. No force-push, reset or squash has been used.


### Follow-up reconciliation (2026-11-30, after Issue #259 playbook merge)

- Current main: `456e3c1b9604fb34075adb4b023afeb82240cef4`. PR #488 merged the Issue #259 execution playbook; Issue #259 is closed. PR #504 is the refreshed current-main M14 safety evaluation; PR #505 is the refreshed current-main AI-008 advisory fraud-signal contract. Both require exact-head checks.
- PR #492–#501 were based on the previous main and are being refreshed after the #488 merge; use only the latest replacement refs, not their historical predecessors.
- Issue #502 now owns adopter-approved evidence retention/deletion, backup expiry and key-destruction policy inputs for #217/#318. No retention defaults or automatic deletion are enabled without an approved bundle.
- Issue #503 now owns adopter-approved invoice issuer/numbering and market-tax configuration/provenance for #310. Invoice issuance remains NOT_CONFIGURED until approved values exist.
- The #217/#318 shared migration queue remains 037–039, #314 proposed 040, #386 proposed 041, #308 proposed 042, #310 proposed 043, and #311 proposed 044. These numbers remain unallocated until coordinator integration of migration SQL, runner, tests and rollback evidence.
- #480 remains the external outbox consumer compatibility gate; #484 owns authorized tenant context for legacy CreateOrder/CreateOrderFromPrice producers. Neither internal CI nor the scheduled-order producer proves external sink acceptance.


## Execution reconciliation — 2026-11-30 after catalog and identity module merges

Current main at this snapshot: `49cd5425ef7dbd7b02b90b723ee9c5720852e151`. This section supersedes older branch/PR statuses above where they conflict; all historical check evidence remains historical unless exact-head is stated.

### Completed module-private slices (shared integration remains pending)

- **PLAT-001/002/005 / #224:** closed after existing registry/adapter foundations, PR #229 (PLAT-005), and documentation PR #440. No live provider credentials or feature acceptance flags changed.
- **CAT-001–003 / #228:** closed after module-private catalog lifecycle/visibility PR #511. Shared public routes, OpenAPI, customer market/locale selection remain #232-owned; feature acceptance remains false.
- **IDENT-008 / #269:** closed after PR #520 merged at `49cd5425ef7dbd7b02b90b723ee9c5720852e151`. Address CRUD/geocoding module-private code is merged; customer address migration, order snapshot/FK, routes/OpenAPI remain #232-owned. Default-address lock/reset is locale-scoped.
- **IDENT-009 / #271:** closed after PR #518 merged at `2f4e639bda873e619b7d4651b8341e26eb537469`. JWT verification/link orchestration is merged; nonce/link tables, routes/OpenAPI remain #232-owned. No provider credentials or activation.

### Current active module-private PRs

| Issue | PR | Scope | Current status |
|---|---:|---|---|
| #89 | #525 | Seven-capability offline AI safety evaluation, redaction/provenance regression | Current-main replacement; CI in progress at snapshot; Security and Guard passed |
| #288 | #526 | Growth pure published-content resolver, canonical/alternate/sitemap contract | Current-main replacement; CI and Security in progress; Guard passed |
| #386 | #527 | Explicit `operator:audit:read` action/allowlist and deny-by-default tests only | Current-main module-private slice; CI/Security/Guard queued; migration 041 and OpenAPI remain coordinator work |
| #374 | #528 | Advisory fraud signal contract, source verification, redaction and synthetic evaluator | Current-main replacement; CI/Security/Guard queued; broader dependencies #320/#10/#89 remain |

### Growth decomposition

- #288 remains open. PR #526 is only the pure module-private resolver/spec slice; it is not the persistence-backed editorial lifecycle or web experience.
- #522 owns persistence-backed Growth content lifecycle/service logic. Shared migration, grant schema and HTTP/OpenAPI registration remain coordinator-owned here; do not allocate a migration number from the child issue.
- #523 owns web editorial/public rendering, canonical metadata and sitemap UI; depends on #522 and the shared routes/contracts here.

### Coordinator queue reminders

- No shared migration number is allocated by this snapshot. Proposed 037–044 remain proposals pending accepted complete SQL + runner + fixtures + rollback + PostgreSQL evidence.
- #232 retains sole ownership of migration registry, shared OpenAPI, canonical event schemas, shared HTTP registration, shared store/domain wiring, and cross-module migration allocation.
- #386's module-private action PR #527 does not authorize grants until coordinator-owned migration 041/OpenAPI integration is accepted.
- Address and identity module merges do not create tables or routes; integrate their proposed address snapshot/FK, external identity link and nonce schema after exact current-main schema inspection and migration-order reconciliation.
- #288's Growth persistence proposal and #522/#523 depend on #232 for shared schema and public API contracts. No web route or editor can assume unapproved catalog/market state.
- #89/#374 remain advisory/offline only. No AI feature acceptance, production model, fraud threshold or consequential action is authorized.
- External consumer compatibility #480, authorized tenant context #484, TRUST-002 evidence/retention #217/#318/#502, TRUST-003 policy #454/#320, FIN-006 #308 and FIN-007 #310 remain separate gates. Internal CI is not external-consumer evidence.

This is a coordinator status update only; it changes no shared implementation, migration allocation, feature acceptance flag or production behavior.


### Exact-head refresh (2026-11-30)

The following supersedes the earlier check snapshot in the table above. All SHAs below are the current PR heads after the latest review fixes; queued/in-progress checks are not passes.

| PR | Exact head | CI | Security | Work Item Guard |
|---|---|---|---|---|
| #525 / #89 | `f3bab093a8ed331054654f6880aa58030b389dcf` | pending | queued | queued |
| #526 / #288 | `87cd593b9f6edd6aebe6d97884967f9e2c75e26c` | queued | completed success | completed success |
| #527 / #386 | `d37f41e7bdeee160d46a2887975814854575e828` | queued | queued | completed success |
| #528 / #374 | `667b06150df8950eb28a3b77f3953741011f0d5a` | pending | queued | queued |
| #529 / #232 | `13b8053234844e796bd500d922c1a47589b3351` | newly triggered by queue refresh | newly triggered | newly triggered |

PR #525 now loads an independent, complete, versioned synthetic prediction fixture rather than generating predictions from expected details at runtime. PR #528 sanitizes verifier/redactor/provider errors and applies the optional inference timeout to redaction plus model invocation. PR #526 aligns market/locale validators with upstream marketconfig. Exact-head checks must be re-read immediately before any merge.


### Q8 — Growth localized content lifecycle and web publication: #288 / #522 / #523

- **Current module-private foundation:** #288 resolver/spec PR #526 merged as `a9f170348ef4745616d777670009a6de44892949`. It supplies exact market/locale/service/region matching, published-only resolution, canonical URL, same-scope alternates and deterministic sitemap primitives. It does not supply persistence or routes.
- **Module owner:** #522 owns immutable Growth content versions and transactional author/submit/review/reject/schedule/publish/unpublish lifecycle under `apps/api/internal/growthcontent/**`. #523 owns the editorial/public Web routes, canonical metadata, locale alternates, sitemap consumption and cache invalidation under `apps/web/**`.
- **Coordinator-owned integration:** #232 owns the shared migration allocation, operator-grant allowlist/DB constraint for `growth:content:author`, `growth:content:review`, `growth:content:publish`, OpenAPI and shared HTTP registration. No role membership implies these grants; author self-review/self-publish is denied; reviewer cannot publish without the separate publish grant.
- **Candidate schema proposal (unallocated):** immutable version rows keyed by tenant + market + locale + service + canonical region + monotonically increasing version; append-only lifecycle transition rows with unique idempotency key; a current-publication pointer/unique scope constraint; approval/publisher references and timestamps; AI-origin provenance separate from public body. Use existing text-ID conventions and existing catalog/marketconfig public boundaries. Do not copy catalog tables, invent foreign keys, or assign a migration number before exact main schema inspection.
- **Migration order:** candidate slot after the existing Q0–Q7 proposals (037–044), tentatively the next available slot only after all predecessors are resolved. This is a proposal, not allocation. SQL, runner, fixtures, rollback and PostgreSQL evidence must land together.
- **Publication safety:** AI output is draft-only; no AI submit/approve/publish. Scheduled activation rechecks market/locale/service/region eligibility. Public reads and sitemap exclude draft/rejected/scheduled/unpublished/disabled content. No request Host canonicalization, cross-market locale fallback or public editorial metadata.
- **Dependencies:** #224 market config and #228 catalog visibility module-private foundations are merged; #232 shared schema/routes remain pending. #523 depends on #522 and #232. #288 remains open until both child delivery slices and exact-head verification are complete.


### Exact-head refresh after #526 merge and current-main replay

Main snapshot: `a9f170348ef4745616d777670009a6de44892949`. Previous PRs #525, #527 and #528 were superseded after main advanced; do not use their old check evidence. Current replacements are #532 (AI safety evaluation), #531 (operator audit-read module-private action), and #533 (fraud signal advisory contract). #530 is the finance rule evaluator module-private slice. #534 is this coordinator queue refresh. All are based on the main snapshot above; their exact-head CI/Security/Work Item Guard results must be rechecked immediately before merge. PR #526 is merged; #288 remains open with #522/#523 pending. No migration allocation or feature acceptance changes are made by this snapshot.


### Exact-head refresh after #531 merge — 2026-11-30

Current main snapshot: `3088ad7953ec55efe049180cc1d15e7f11daf2ae`. PR #531 merged the module-private `operator:audit:read` action/allowlist/documentation slice as `3088ad7953ec55efe049180cc1d15e7f11daf2ae`. This does not allocate migration 041 or enable production grants; #232 still owns DB constraint/OpenAPI/bootstrap.

Current replacement PRs based on this main snapshot:

| PR | Issue | Scope | Status at snapshot |
|---:|---:|---|---|
| #539 | #89 | Seven-capability offline safety evaluation with explicit synthetic predictions | Exact-head checks queued |
| #540 | #311 | FIN-008 pure versioned rule evaluator, explicit lifecycle/value class | Exact-head checks queued |
| #541 | #374 | Advisory fraud signal contract with verified evidence and sanitized errors | Exact-head checks queued |
| #535 | #343 | Bounded encrypted offline command/queue/sync protocol | Exact-head checks queued |
| #538 | #296 | B2B token/signature primitives with trusted authorization resolver | Exact-head checks queued |
| #542 | #232 | This coordinator queue refresh | Exact-head checks queued |

Older PRs #530–#535 (except #535) and #538 may be historical/superseded; use the replacement links above and exact head SHA only. Child issues #536/#537 split durable B2B credential authorization and webhook delivery. #522/#523 split Growth persistence and web rendering. No shared migration allocation or feature acceptance status changes.


### Final current-main worklist refresh — 2026-11-30

The active replacement PRs at this point are #539 (AI safety evaluation), #540 (finance rule evaluator), #541 (advisory fraud signals), #543 (offline sync protocol), #544 (B2B credential/webhook primitives), #545 (release verification evidence), and #542 (this queue document). Previous PRs #530–#535, #538 are superseded/closed unmerged; do not treat their checks as current. Exact-head checks must be verified on each replacement immediately before merge.

New B2B decomposition: #536 owns durable credential issuance/revocation and trusted property authorization; #537 owns durable signed webhook delivery/retry/rotation/replay. Both depend on #232 and #87/#88 foundations. Growth decomposition remains #522 persistence lifecycle and #523 web rendering. No branch for #522/#523 has been started pending shared schema/API allocation. #57 remains open for external deployment/OTP/public smoke/off-host restore evidence.


### FIN-008 decomposition — #311 / #540 / #546 / #547

- #540 is the pure module-private rule evaluator only: explicit lifecycle status, approved-only resolution, cash/non-cash value class, five rule kinds, deterministic integer arithmetic and rule+input fingerprint. It does not persist rules or apply money/value.
- #546 owns immutable rule-version persistence, preview/diff, approval/scheduling/retirement lifecycle and authorization. #232 owns migration allocation, grant schema, audit/HTTP/OpenAPI and shared store wiring.
- #547 owns idempotent application, balanced cash journal postings and separate non-cash entitlement/coupon/credit lifecycle. #232 owns ledger/journal/outbox transaction integration; #308/#310 remain separate FIN-006/007 scopes.
- Candidate migration slot is not allocated. Prior comments referencing migration 044 are historical proposals; current queue still treats 037–044 as unallocated pending complete SQL/runner/fixtures/rollback/PostgreSQL evidence. Do not assign 045 or any other number from this child issue.
- No rates, reward values, penalty policy, coupon terms, expiry or tax treatment are inferred; missing/ambiguous adopter policy fails closed.


## Execution reconciliation — after PR #550 merged (2026-11-30)

Current main: `d79fda50f5abb84e9c5b5d7960d8a7001b1c9fff`.

### Migration queue update

- **037 is now allocated and merged** by PR #550 for #217: `037_incident_evidence_lifecycle.sql`. It adds the separately authorized `incident:evidence:manage` grant action, audited retention/legal-hold state snapshots and corresponding contract/runner registration. It does not configure retention defaults or delete evidence bytes. Exact-head CI #46394587430 passed Go race tests, PostgreSQL/browser integration and API image build; Security #46394587414 and Work Item Guard #46394587405 passed.
- Migration **036** remains the ledger truncate guard already on main.
- Migration **041** remains proposed for #386 operator audit-read database grant; #531's module-private action/allowlist is already merged but grants remain unavailable until the coordinator migration/OpenAPI integration.
- Migration **042** remains the proposed #308 FIN-006 case/payout integration slot, after source attribution and payment webhook overlap are reconciled.
- Proposals **038–040** retain the prior #249/#351/#354 ordering only where those PRs' exact merged state supports it; no new allocation is made by this documentation update.
- Proposals **043–044** remain unallocated pending complete FIN-007/FIN-008 schema and source-attribution evidence. Do not infer rates, tax treatment or policy defaults.

### Current mainline implementation PRs after #550

| Issue | PR | Scope | Status at snapshot |
|---|---:|---|---|
| #374 | #551 | Advisory fraud signal contract/evaluator, redaction and synthetic golden tests | New current-main branch; exact-head checks pending |
| #296 | #552 | B2B integration credential/webhook primitives | New current-main branch; exact-head checks pending |
| #57 | #545 | Repository-side release verification refresh | Existing branch is behind main; replay required before relying on its checks |
| #232 | #542 | Prior integration queue refresh | Superseded; this PR is replaced by this current-main queue snapshot |

#217 is closed after PR #550. #502 remains the adopter-policy evidence owner; #318 remains retryable byte deletion, tombstones, backup expiry/reconciliation and restore semantics. Neither issue is implied complete by PR #550.

### Active follow-ups

- #536/#537 are the durable B2B credential and webhook delivery children of #296; they depend on #552's contract but do not require each other to be developed in parallel.
- #522/#523 remain Growth persistence and web rendering children; #288's resolver contract alone is not full GROW-003 completion.
- #546/#547 remain the FIN-008 persistence/approval and idempotent application children of #311; #540 is only the pure evaluator.
- #551 remains advisory only and does not complete AI-008 integration until #320/#10 evidence and #232 wiring exist.

This update records the coordinator's explicit conditional migration decision as satisfied by the merged #550 exact-head evidence. It does not allocate any additional migration, modify feature acceptance, or authorize production rollout.


## Execution reconciliation — after PRs #566, #568 and #569 — 2026-11-30

Current main snapshot: `71040cafb8f75eb59888815b83eaa17b9cd38b32`. This section supersedes earlier branch/PR statuses where they conflict.

### Merged module-private slices

- **IDENT-008 / #269:** PR #520 merged; address book/geocoding module-private service. Shared address schema, order snapshot/FK, routes/OpenAPI remain coordinator work.
- **TRUST-002 / #217:** PR #550 merged; explicit evidence lifecycle management and migration 037.
- **TRUST-002 / #318:** PR #566 merged; migration 038 deletion/tombstones, 039 fingerprint-only orphan inventory, retry worker, key-rotation utility and deployment profile. #318 remains open for #502 policy evidence, off-host backup expiry, coordinated restore and operational key-rotation evidence.
- **AI-008 / #374:** PR #551 merged; advisory fraud-signal contract/evaluator. Integration with authoritative payment evidence and human review is split to #558; no production scoring or consequential actions.
- **B2B-005 / #296:** PR #560 merged; module-private token/HMAC, trusted authorization resolver and credential/webhook primitives. Parent #296 remains open.
- **B2B-005 / #537:** PR #568 merged; module-private delivery/retry/replay contract. Durable delivery repository, attempt/receiver-claim schema and canonical outbox remain pending.
- **B2B-005 / #536:** PR #569 merged; module-private credential issuance/revocation service. Durable PostgreSQL repository and #88 membership/property resolver remain pending.
- **CAT-001–003 / #228:** PR #511 merged; module-private catalog lifecycle/visibility. Shared routes, OpenAPI and customer market/locale selection remain #232-owned.
- **IDENT-009 / #271:** PR #518 merged; identity link/JWT module-private slice. Shared nonce/link tables and route integration remain #232-owned.

### Current active PRs

| Issue | PR | Scope | Status at snapshot |
|---|---:|---|---|
| #522 | #570 | Growth persistence lifecycle service contract | Exact-head checks pending |
| #546 | #571 | Finance immutable rule approval lifecycle service contract | Exact-head checks pending |
| #57 | #572 | Repository-side release verification refresh | Exact-head checks pending |
| #282 | #573 | Commit identity policy/validator and verify self-tests | Exact-head checks pending |
| #232 | #574 | Coordinator integration queue refresh | Exact-head checks pending |

### Open child work and dependencies

- **Growth:** #288 parent remains open. Resolver PR #526 merged; #522 owns persistence-backed author/review/publish lifecycle; #523 owns web editor/public rendering and depends on #522 plus shared API contracts.
- **B2B:** #296 parent remains open. #536 owns durable credentials and #537 durable webhook delivery; both depend on #232 schema/API/outbox work. #87 owns canonical event consumer compatibility; #88 owns organization/property membership/delegation.
- **Finance:** #311 remains open. PR #548 pure evaluator merged; #546 lifecycle service and #547 idempotent application remain separate. Shared rule/grant schema, invoice and case integration remain coordinator-owned.
- **Evidence:** #318 implementation merged but remains open for #502 adopter policy, backup expiry and restore evidence. #320 dispute workflow remains blocked until #318/#502 prerequisites are accepted.
- **AI:** #89 evaluation foundation is merged; #558 tracks authoritative source attribution, durable signal persistence and human review integration.
- **Commit identity:** #282 policy/validator PR #573 is not live PR enforcement. #562 separately tracks the `.github` workflow and required-check governance.
- **Release:** #57 remains open until exact deployed SHA, real OTP delivery, public smoke, live core workflow and off-host restore evidence are recorded.

### Migration ownership and non-allocation

- **037:** evidence lifecycle management (#550), merged.
- **038:** evidence deletion/tombstones (#566), merged.
- **039:** evidence orphan inventory (#566), merged.
- **041:** explicit operator audit-read grant remains coordinator-owned and pending for #386.
- No migration number is allocated here for B2B credential persistence, webhook delivery/receiver claims, Growth publication, Finance rule lifecycle or fraud-signal persistence. The owning child PRs define contracts only; #232 must inspect the current registry and allocate one non-conflicting migration per accepted schema slice.
- Existing proposals 040 and 042–044 remain unallocated until complete SQL, runner, fixtures, rollback and PostgreSQL evidence are reviewed.

### Operational boundaries

No feature acceptance flags are changed by these merges. Module-private code, repository CI and passing synthetic fixtures do not prove external-consumer compatibility, live provider behavior, public deployment or human acceptance. No payment, payout, refund, account penalty or production fraud action is enabled by the AI advisory slice. No automatic retention default, backup deletion or historical key retirement is enabled by the evidence worker.


## Current-main reconciliation — 2026-11-30 15:52 +0400

This section supersedes earlier PR/head snapshots above. Current main is `3eb5ece1a5801024be64e9c74621782cc3aa0378`. No shared migration number, shared schema, route, OpenAPI registration, production grant or feature acceptance flag is allocated by this update.

### Newly merged module-private foundation

- **FIN-008 / #546:** PR #571 merged the immutable finance-rule lifecycle service. Issue #546 remains open for coordinator-owned durable persistence and integration.
- Existing migrations 037–039 remain evidence lifecycle/deletion/orphan inventory; migration 036 remains the ledger truncate guard. No new migration is allocated for Finance, Growth or Support escalation.

### Active implementation PRs on current main

| Issue | PR | Exact head | Scope | Exact-head checks at snapshot |
|---|---:|---|---|---|
| #562 | #575 | `943b3fa3c4fa58cca51ba9fbacf86182a3b2805d` | PR commit-identity workflow bootstrap and narrowly scoped guard exception | Commit identity passed; CI/Security pending; Work Item Guard bootstrap remains blocked by base-branch protected-path policy |
| #547 | #576 | `1e3ed89eafb68357d6f28f3f02f727864e5c89d8` | Finance idempotent application, entitlement lifecycle and compensating-reversal contracts | Security and Guard passed; repository verification and API image passed; PostgreSQL/browser E2E was still in progress |
| #307 | #577 | `4e05bf21ab09a1e1a09a59061060af117a8ac889` | Operator-approved Support escalation policy/candidate/approval service | CI/Security/Guard queued |
| #522 | #578 | `b5bd001cc1c96c670910fa609bf40e48e5434229` | Growth immutable publication lifecycle service; current-main replacement of stale PR #570 | CI/Security/Guard queued |
| #57 | #579 | `80a9aae70781eabf45688e20e9772ce4ca96c9ad` | Release verification evidence refresh and missing-OTP-adapter regression; current-main replacement of stale PR #572 | CI/Security/Guard queued |
| #232 | #574 (superseded) | `bc7cd477aeff5951a7e2adf39a1541ce8199c81d` | Prior coordinator queue snapshot | Two commits behind main; do not merge its stale head |

PR #570 and #572 are superseded by #578 and #579 respectively because their branches were two commits behind current main. Preserve their histories; do not force-push or reuse their old check evidence. This coordinator refresh itself is on a new current-main branch and will have its own exact-head checks.

### Integration ownership after the latest work

- **Finance #547:** module-private application/entitlement/reversal interfaces are in PR #576. #232 must supply atomic application + balanced immutable journal or entitlement + audit transaction adapter, grant persistence/allowlist and route/OpenAPI wiring. No ledger account mapping, commission, tax, expiry or coupon default is inferred.
- **Growth #522:** PR #578 is the module-private lifecycle service slice. #232 still owns immutable version tables, transition audit, grant schema, migration runner, route and OpenAPI. #523 remains the separate Web rendering/editorial task.
- **Support #307 / SUP-004:** PR #577 defines tenant-scoped policies, SLA candidate generation, operator approval and an optional approved-template outbox intent. #232 owns grant persistence, PostgreSQL locking/version checks, immutable escalation audit, transactional outbox and HTTP/OpenAPI integration. Candidate generation is non-consequential; no automatic assignment or customer contact.
- **Support #305 / SUP-003:** the feature record and trust/support specification are already present on current main with `passes=false` and `verified_by=null`. Implementation remains gated on maintainer review of SUP-001/SUP-002 authorization/audit boundaries. PR #334 was closed unmerged; its state is not treated as merge evidence.
- **Release #57:** PR #579 keeps real OTP provider delivery, deployed SHA, public smoke, and off-host production restore explicitly not run. Repository CI does not satisfy those owner-only release gates.
- **Commit identity #282/#562:** PR #573's validator/policy is not live enforcement. PR #575 adds the workflow, but the current base Work Item Guard rejects the protected workflow path before the PR's branch-local exception can execute. No required check is bypassed. The guard bootstrap needs a valid pre-authorized governance path; keep #562 open.

### Current external compatibility and migration gates

- #87/#262/#263/#275 remain a hard gate for canonical event producers: no producer merge without actual consumer inventory, consumer contract tests, or an approved versioned migration/rollback window with named owners.
- #480 external-consumer evidence remains separate from internal CI.
- #386's operator audit-read action remains module-private; the coordinator-owned database grant migration (previously proposed as 041) and OpenAPI/bootstrapping are still pending.
- No migration is allocated here for #547, #522, #307, B2B credentials/webhooks or fraud-signal persistence. The current migration registry and SQL/runner/fixtures/rollback/PostgreSQL evidence must be inspected before each allocation.
- #318/#502 backup expiry, adopter retention policy and coordinated restore remain open. No key retirement or byte deletion is authorized.
- #308/#310 finance cases/invoices and #558 authoritative fraud integration remain separate from the module-private service slices above.

### Evidence discipline

Only exact-head checks qualify. A queued or in-progress workflow is not a pass; a green check on a superseded branch is historical only. Merged module-private code does not close an issue whose persistence, integration, external-consumer, deployment or maintainer-acceptance gates remain outstanding. This queue update changes documentation only.


## Current-main reconciliation after PR #582 — 2026-11-30

This section supersedes the earlier current-main reconciliation above. Current main is e2f29f13dd4b92cf4f0fd1bedfa98f9f96cce709.

### Latest merged module-private slices

- PR #576 / #547: Finance application idempotency, cash-journal/entitlement effect contracts, explicit entitlement lifecycle and compensating reversals merged at b3f69a978cf31ac9aaba5bd29bc89f44de926fc9. All seven required checks, PostgreSQL/browser integration and production images passed on the exact PR head.
- PR #582 / #307: Support escalation policy, SLA candidate, bounded queue, operator approval and approved-template outbox-intent contracts merged at e2f29f13dd4b92cf4f0fd1bedfa98f9f96cce709. All seven required checks, PostgreSQL/browser integration and production images passed on the exact PR head.
- PR #571 / #546: Finance immutable rule lifecycle service merged at 3eb5ece1a5801024be64e9c74621782cc3aa0378.
- PR #548 / #311: Pure finance rule evaluator merged at 07a5e18d0448c38f4960a8a863d09cdf3646e8c7.
- PR #526 / #288: Pure Growth resolver/spec contract merged at a9f170348ef4745616d777670009a6de44892949.
- PR #531 / #386: Module-private operator audit-read action/allowlist tests merged at 3088ad7953ec55efe049180cc1d15e7f11daf2ae.

All merged branches above were automatically deleted. Their parent issues remain open for coordinator-owned integration; no feature acceptance fields were changed.

### Active current-main PRs after the #582 merge

| Issue | PR | Head | Status |
|---|---:|---|---|
| #522 / GROW-003 | #585 | 782b69c7bd2a016e921c89d8c7889acf977d9fcf | Fresh current-main Growth lifecycle service slice; CI pending |
| #57 / release verification | #586 | 2c932e7533e2c72e89689de38816b5d663446dd9 | Fresh current-main OTP regression/evidence slice; CI pending |
| #562 / commit identity | #575 | 943b3fa3c4fa58cca51ba9fbacf86182a3b2805d | Validator and all non-guard checks pass; protected-path guard bootstrap unresolved |
| #282 / identity policy | #573 | chore/issue-282-commit-identity-policy-current-main-v2 | Stale, nine commits behind; enforcement depends on #562/#581 |

PRs #570/#578/#583 (Growth), #572/#579/#584 (release evidence), and #574/#580 (prior coordinator docs) were closed without merge after their branches became stale. Their histories are preserved; their checks are not reused. The previous #577 Support PR was similarly superseded by merged PR #582.

### Remaining shared integration queue

1. **Finance #546/#547:** #232 must implement the immutable PostgreSQL rule/application records, unique idempotency constraint, atomic balanced cash journal or non-cash entitlement transaction, append-only application/reversal audit, exact action grants, migration/runner/rollback evidence, and HTTP/OpenAPI wiring. No ledger account mapping, commission, tax, expiry or coupon default is inferred.
2. **Support #307:** #232 must implement policy/candidate persistence, row locks and stale-case revalidation, same-transaction case mutation + immutable escalation audit + optional outbox intent, active same-tenant target validation, grant persistence and routes/OpenAPI. #245 owns provider delivery/retry/unknown-outcome semantics. Approved templates remain an explicit dependency; no message content is invented.
3. **Growth #522/#523:** #232 owns versioned content storage, lifecycle audit, grant persistence, market/locale/service/region eligibility transaction, route/OpenAPI and sitemap integration; #523 owns Web rendering/editorial UI.
4. **ADMIN-003/#386:** operator audit-read database grant/migration 041 and OpenAPI/bootstrap integration remain #232-owned. The merged module-private action is not sufficient to unblock #315.
5. **B2B #296/#536/#537:** module-private credential, usage and webhook contracts do not replace durable persistence, encrypted secret handling, rotation/replay protection and delivery evidence in #232/#245.
6. **FIN-006/#308 and FIN-007/#310:** separate payout/refund/chargeback and invoice/tax policies remain blocked on shared ledger/outbox contracts and adopter-approved financial policy. Do not copy their stale migration proposals into the registry.
7. **Event compatibility #87/#262/#263/#275:** no producer merge without actual consumer inventory, consumer contract tests, or an approved versioned migration/rollback window with named owners.
8. **Retention/restore #318/#502:** backup expiry, adopter retention policy, coordinated restore and key retirement remain separate owner-controlled gates. No byte deletion or key retirement is authorized here.

### Open issue and branch inventory

The repository currently has 99 open issues. Forty-three contain an explicit branch contract; 27 of those contract branches exist, while 11 planned branches have not yet been created. Fifty-six open issues have no explicit worker-branch contract (mostly parent epics, blocked work or tasks not yet started). Merged module-private issues #311/#288/#386/#546/#547 have been updated to state that their worker branches were deleted and no active branch remains.

The 11 missing reserved branches are #320, #523, #340, #287, #331, #330, #323, #329, #321, #319 and #317. They should not be created until their documented dependencies are satisfied and the shared integration owner assigns the required boundary.

### Guard bootstrap remains a hard gate

PR #575's commit-identity check and other checks pass on its latest head, but the base Work Item Guard cannot accept .github/workflows/commit-identity.yml because its trusted base version has no #562 authorization exception. The branch-local exception cannot authorize itself. Issue #581 tracks a reusable maintainer-authorized path. No required check is bypassed or simulated.

### Evidence and acceptance discipline

Exact-head checks only. Queued/in-progress workflows are not passes; checks on superseded heads are historical. Module-private merges do not close parent issues or set feature acceptance. The current issue/PR and branch statuses above are a snapshot; re-check the exact head and required contexts immediately before each merge. This document-only PR allocates no migration and changes no feature acceptance.


## Final current-main workstream update — 2026-11-30 (after Finance lifecycle integration)

This section supersedes all earlier current-main snapshots above. Current main is `d6536b7173e1698f4736e5021fc13cd973308118`, produced by merging PR #600 / Issue #590. Re-check current refs and exact-head checks before every subsequent integration.

### Newly merged integration slice

- **Finance rule lifecycle #590 / PR #600:** merged at `d6536b7173e1698f4736e5021fc13cd973308118`. Migration `040_finance_rule_lifecycle.sql` is registered after 001–039; tenant-scoped immutable versions and append-only lifecycle audit are persisted; lifecycle repository uses transactional tenant/grant checks, version/status compare-and-set and immutable event enforcement. Exact-head CI #1897, Security #1898 and Work Item Guard #764 passed; PostgreSQL/browser integration and API image build passed. Issue #590 is closed as completed.
- The migration slot 040 is consumed. Do not reuse or renumber it.

### Active module-private and governance PRs

| Issue | PR | Branch | Current status |
|---|---:|---|---|
| #343 offline protocol | #601 | `feature/issue-343-professional-offline-sync-current-main-v5` | Fresh current-main replacement for #588; exact-head checks pending |
| #282 commit identity policy | #602 | `chore/issue-282-commit-identity-policy-current-main-v4` | Fresh current-main replacement for #589; exact-head checks pending |
| #562 workflow enforcement | #575 | `chore/issue-562-pr-commit-identity-workflow` | Commit identity, CI and Security checks pass; trusted-base Work Item Guard bootstrap remains blocked by #581 |

PR #588 and #589 were closed unmerged as stale after their replacement PRs were opened. Their histories and branches were not rewritten. PR #587 is itself a stale coordinator-document PR and must not be merged as-is; this replacement updates the queue from current main.

### Shared integration queue — serialize migration, grants, routes and OpenAPI

1. **Finance source attribution #595:** authoritative tenant-scoped order/payment/capture/journal linkage. No inferred source ownership or market defaults.
2. **Finance account mapping #596:** explicit tenant/market/currency/kind debit-credit mappings and grant/audit. No default account codes.
3. **Finance applications #597:** depends on #595 and #596; idempotent application, cash journal or non-cash entitlement, immutable audit and compensating reversal. No provider movement or inferred expiry/tax/commission.
4. **Finance lifecycle HTTP/OpenAPI #598:** depends on completed #590; authenticated routes, exact grants and read-only preview. No cash/entitlement effects through preview.
5. **Support escalation #591:** module-private #307 / PR #582 is merged; coordinator owns durable policy/candidate persistence, row locks, same-transaction case+audit+outbox approval, grants and routes. Provider delivery/retry remains #245.
6. **Growth publication #592:** module-private #522 / PR #594 is merged; coordinator owns immutable versions, lifecycle audit, grants, current eligibility transaction and routes/OpenAPI. Web rendering remains #523.
7. **Professional offline sync #593:** depends on #343 module-private protocol PR #601; coordinator owns migration, idempotency journal, transaction adapter, authenticated route and OpenAPI. Flutter queue remains #339.
8. **ADMIN-003/#386:** module-private audit-read action is merged; database grant migration, route/OpenAPI and bootstrap remain coordinator work.
9. **B2B #296/#536/#537:** durable encrypted credential persistence, scoped authorization, usage, secret rotation, webhook replay and delivery evidence remain integration work.
10. **FIN-006/#308 and FIN-007/#310:** payout/refund/chargeback and invoice/tax policies remain separate; no stale migration proposal is accepted.
11. **Retention/restore #318/#502/#454:** adopter-approved retention, backup expiry, coordinated restore and key retirement remain owner-controlled gates. No deletion or key retirement is authorized.

Only one shared migration/route/OpenAPI integration branch should be active at a time. Module-private implementation and tests can continue in parallel if they do not touch coordinator-owned paths.

### Product and compatibility gates

- **Canonical event compatibility #87/#262/#263/#275:** no producer merge until actual consumer inventory, consumer-owned contract tests, or an approved versioned migration/rollback window with named owners exists. Internal CI is not external-consumer evidence. PRs #266 and #276 remain blocked.
- **Release #57:** repository CI is not public deployment evidence. Real OTP delivery, deployed SHA, public smoke and off-host restore remain unrun until an owner-controlled environment is available.
- **Commit identity #282/#562:** #602 supplies policy/validator; #575 is not operational until #581 provides a valid trusted-base protected-workflow bootstrap. Do not bypass the guard or simulate required checks.
- No feature acceptance flags are changed by these integrations. A merged module-private PR does not imply parent feature acceptance.

### Evidence discipline

Only exact-head checks qualify. A check on an old PR head or superseded branch is historical, not a pass for its replacement. A skipped job is not evidence that the underlying capability ran. PostgreSQL tests must be reported with their actual configured execution, and production/deployment claims require exact deployed-SHA and environment evidence.
