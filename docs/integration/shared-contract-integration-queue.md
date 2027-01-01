# Current coordinator checkpoint — 2027-01-01 (TRUST-004 integration)

- Protected `main`: `d6f0f784f16a2cd08db286777d7e2e4ea5ab93ea` (PR #1222 merged; post-merge CI and Security passed).
- Active execution branch: `work/issue-322-execution`, based on that protected main.
- PR #1223 is open with Auto Merge enabled. It carries migration 104 and the provider-neutral TRUST-004 integration; latest CI/Security are pending after fixes to the consent test import and migration registry.
- The production migration runner now explicitly registers `104_order_contact_relay.sql`; the migration adds contact-version invalidation, private relay metadata, rate-limit storage and append-only audit events.
- Issue #322 remains open. Production relay is deliberately disabled because no production masked-relay provider adapter or approved customer/professional consent policies are present. The HTTP contract returns 503; raw contact fallback is prohibited.
- Only non-default branch currently found: `work/issue-322-execution` (the predecessor branch from PR #1222 was auto-deleted after merge). The active branch will be deleted after PR #1223 merges and main verification completes.

---

## Historical coordinator checkpoint — 2027-01-01 (MSG-004)

**Protected main:** `302f3d422ccf8510f1495c9e1dcda082fe317c51` (PR #1205 merge; exact-head and post-merge Repository Verification/Security passed).  
**Verified migration registry on main:** migrations 001–100 are present and registered exactly once by `apps/api/cmd/migrate/main.go`. Migration 101 is exclusively reserved for #1208 and exists only on its execution branch until merge.  
**Live branches:** `main`; `work/issue-1208-execution` (the only non-default ref). The #1203 implementation branch was deleted after PR #1205 merged.  
**MSG-004 PR state:** PR #1205 is merged and terminal. PR #1209 for Issue #1208 is open with Auto Merge (`rebase`) enabled. The latest PR commit is under CI/Security validation after the initial test-harness fixes. Exact-head and post-merge verification remain pending.

**Queued MSG-004 child work:** #1210 (per-order/per-identity rate limits) and #1211 (policy-bound retention cleanup) are created with branch/base reservations. They are queued behind #1208 because they will touch shared chat paths; no duplicate execution branches have been created.

## Active exclusive allocation

- Parent: #298 (tracking-only; no worker branch).
- Child: #1208 — explicit, bounded Support access to order chat; role membership alone must never expose conversation history or enable sending.
- Branch/Base: `work/issue-1208-execution` from protected `main` at `302f3d422ccf8510f1495c9e1dcda082fe317c51`.
- Coordinator: Issue #232 allocation comment [#8275142200](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-8275142200) and amendment [#8275193912](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-8275193912).
- Reserved migration: `101_order_chat_support_access.sql`; do not allocate migration 101 to another issue.
- Reserved shared paths:
  - `apps/api/migrations/101_order_chat_support_access.sql`
  - `apps/api/cmd/migrate/main.go`
  - `apps/api/cmd/migrate/order_chat_support_access_migration_test.go`
  - `apps/api/internal/marketplace/http.go`
  - `apps/api/internal/marketplace/policy.go`
  - `apps/api/internal/marketplace/operator_permissions.go`
  - `apps/api/internal/marketplace/support_agent_permissions.go`
  - `apps/api/internal/marketplace/order_chat_scope.go`
  - `apps/api/internal/marketplace/order_chat_support_access.go`
  - `apps/api/internal/marketplace/order_chat_support_access_http.go`
  - `apps/api/internal/marketplace/chat_http_test.go`
  - `apps/api/internal/marketplace/order_chat_support_access_test.go`
  - `apps/api/internal/messaging/chat/service.go`
  - `apps/api/internal/messaging/chat/postgres.go`
  - `apps/api/internal/messaging/chat/service_test.go`
  - `apps/api/internal/messaging/chat/postgres_test.go`
  - `packages/contracts/openapi.v1.json`
  - `packages/contracts/events/order.chat.message.created.v1.json`
  - `docs/specs/platform-analytics-b2b-ai.md`
  - `docs/integration/shared-contract-integration-queue.md`
  - `docs/progress.md`
  - `docs/ROADMAP.md`
- Scope: global Support actions `support:order_chat:read` and `support:order_chat:send`; explicit operator action `order_chat:support:grant`; same-tenant, active-agent, per-order grants with `read` or `read_send`, required reason and expiry; idempotent grant/revoke; append-only grant/revoke evidence; support sender/audit provenance; transaction-bound revalidation for history, send and SSE polling; OpenAPI and negative-path tests.
- Exclusions: per-order/per-identity rate limits, retention cleanup worker, MSG-004 feature acceptance, production realtime provider activation and any default/global Support conversation access. No live vendor credentials or policy defaults.
- Security: Support role membership alone is insufficient. Reads require the global read action plus an active same-tenant order grant; sends additionally require the global send action and a `read_send` grant. Operator authority is independently required to grant/revoke. Customer/professional membership and order lifecycle restrictions remain in force. Grant, agent, membership and action rows are locked/rechecked in the transaction; audit records contain no message bodies or raw contact values.
- No other issue or branch may edit these reserved paths until #1208 reaches a terminal PR state or the allocation is explicitly released.

## Completed latest slice

- #1203 / PR #1205 is terminal: merged into protected `main` at `302f3d422ccf8510f1495c9e1dcda082fe317c51`; exact-head and post-merge Repository Verification/Security passed; Issue #1203 is closed and `work/issue-1203-execution` is deleted.
- #1201 / PR #1202 is terminal: migration 100 and durable message persistence/current customer-professional authorization are on main; exact-head and post-merge CI/Security passed; Issue #1201 is closed and `work/issue-1201-execution` is deleted.
- #1204 / Dependabot PR #1204 is merged into `main`; the `golang.org/x/text` dependency update is preserved and its generated branch is deleted.
- #1206 / PR #1207 is terminal: the verified Dependabot-only branch-event exception, regression tests and agent/contributor documentation are merged; post-merge Repository Verification and CodeQL passed; Issue #1206 is closed and `work/issue-1206-execution` is deleted.
- #336 / PR #1185 is merged and `work/issue-336-execution` is deleted. Issue #336 remains open for its unfulfilled ETA/source and evaluation gates; no calibrated ETA is accepted. #1174 / PR #1184 is merged, but AI-010 remains open for missing authoritative source facts and numeric ground truth.
- #1208 / PR #1209 remains the only active shared integration allocation. Auto Merge is enabled but cannot merge until all required checks pass. Do not mark MSG-004 accepted until exact-head checks and post-merge main verification pass. Older dated sections below are historical records; this checkpoint is the current authority.

# Shared integration and migration queue

**Coordinator:** Issue #232  
**Current protected main (2026-12-30):** `main` — `1a769b473b8fcfb572a4404cdcffbe5916a4c3e9`  
**Verified migration registry:** migrations 001–097 are present and registered exactly once in `apps/api/cmd/migrate/main.go`. Migration 097 (`097_order_reviews.sql`) is the latest merged migration. Migration 098 is exclusively allocated to #336; 099+ remains unallocated.  
**Recent merged slice:** AI-010 contract slice PR #1184 merged at `7c3f2df77a4f77bb309d202e47ef6c1fb62b1ca4`. Its operator forecast route, fail-closed scheduled-demand proxy, ETA/price unavailable responses, OpenAPI and forecast contract documentation are on main. The PR's exact-head CI, PostgreSQL/browser integration, production container builds, Security/CodeQL, dependency review, Work Item Guard and Commit Identity passed. Its branch was auto-deleted. AI-010 remains open for arrival/price/geography facts and numeric evaluation; no calibrated forecast or feature acceptance is claimed.  
**Current live branches:** protected `main`; `work/issue-336-execution` (PR #1185, head `d15a0f37069eb3b95280f70ee6c6442c44216872`; branch is one commit behind main and 38 commits ahead). The former #1175 execution branch was auto-deleted after PR #1178 merged. No other non-default refs are present.  
**Current active PRs:** #1185 is a Draft for #336. Its first exact-head CI attempt exposed a malformed migration 098 and a missing optional policy-expiry field; both have been corrected on the branch. Fresh exact-head verification is still required; do not merge until the full #336 acceptance criteria and all required checks pass.  
**Completed allocation:** #1175 / PR #1178 is terminal. Exact PR-head mobile lifecycle tests and post-merge main CI/Security passed; the verification evidence is recorded in #338. The issue is closed and its branch is gone. #1174 / PR #1184 is terminal and all reserved paths are released.  
**Current exclusive allocation:** #336 owns migration 098, runner registration, participant-scoped tracking and professional-consent routes, the existing Consent service's narrowly scoped professional-consent extension, minimized arrival event production/projection, retention cleanup, OpenAPI and this queue header. The exact paths are recorded in #232's latest #336 allocation comment. Do not edit these shared paths for another issue until #336 reaches a terminal PR state.  
**External/data gates:** #1070's authoritative Oman geography catalog is still unavailable; do not substitute synthetic or OSM geography. AI-010's price facts and numeric ground-truth evaluation dataset are also absent. #336 may produce minimized arrival facts, but ETA remains unavailable until source and evaluation gates pass.  
**Next shared integration candidate:** none while #336 owns the exclusive shared-path allocation. Module-private work may proceed only on its explicit issue branch and outside the paths reserved above.  
**Policy:** one shared migration/HTTP registration/OpenAPI integration at a time; module-private work may proceed only within its explicit issue allocation. Never infer feature acceptance, production activation, legal-policy defaults, or external consumer compatibility from a merged implementation slice.

> The dated sections below are retained as historical coordination records. Their pre-merge migration counts and allocation statements are not current authority; use this header and the latest dated authoritative reconciliation section.

## Shared-path ownership

Issue #232 owns migration numbering and runner registration, shared HTTP route registration, OpenAPI/JSON Schema, canonical event schema wiring and cross-module persistence proposals. Feature issues own their module-private services/repositories and tests. Do not assign future migration numbers until the current integration is merged and the live registry, runner, fixtures, grants, route registry and OpenAPI have been re-read.

## Completed migration line

| Migration | Owner | Status |
|---|---|---|
| 046 | #591 | Support escalation persistence/routes — merged |
| 047 | #615 | Professional export audit — merged |
| 048 | #592 | Growth publication lifecycle — merged |
| 049 | #593 | Professional offline command journal — merged |
| 050 | #650 | Support teams — merged |
| 051 | #657 | Offline-sync key ring rotation — merged |
| 052 | #639 | Tenant membership lifecycle — merged in PR #683 |
| 053 | #654 | Signed permission-manager recovery — merged in PR #685 |
| 054 | #631 | Finance source-capture exposure index — merged in PR #691 |
| 055 | #536 | B2B integration credentials — merged in PR #694 |
| 056 | #633 | Finance case settlement mappings — merged in PR #699 |
| 057 | #619 | Non-cash entitlement expiry policy — merged in PR #704 |
| 058 | #707 | Chargeback terminal reversal mapping — merged in PR #708 |
| 059 | #537 | B2B webhook delivery persistence/replay evidence — merged in PR #721 |
| 060 | #712 | Immutable invoice and tax snapshots — merged in PR #724 |
| 061 | #693 | Finance case terminal evidence — merged in PR #746 |
| 062 | #57 | Immutable order audit outbox — merged in PR #761 |
| 063 | #337 | Customer-approved order variation commands — merged in PR #780 |
| 064 | #273 | Identity address book and provider links — merged in PR #781 |
| 065 | #789 | Inspection quote HTTP lifecycle and durable idempotency — merged in PR #790 |
| 066 | #340 | Versioned package subscriptions — merged in PR #801; `066_price_package_subscriptions.sql` registered exactly once |
| 067 | #804 | Service package menu identity guard — merged in PR #817; `067_service_package_menu_identity_guard.sql` registered exactly once |

## Historical integration checkpoints: #639 / migration 052 and #654 / migration 053

PR #683 replayed the 53-commit #639 implementation linearly onto main and merged migration 052 at `e587c4a5d37066a1a0669dced20965a35e827951`. Exact-head CI, Security, Work Item Guard and Commit identity passed. Issue #639 is closed completed; the original PR #679 history was preserved.

PR #685 merged #654 and migration 053 at `2f894a7ccb22754aa8a97ed7ede729fe967d1c6d`. It adds the deployment-only signed recovery command, persistent replay protection, separate append-only evidence and PostgreSQL tests for preview, replay-after-revocation, concurrent attempts, cross-tenant denial, audit rollback and immutability. Exact-head repository verification, PostgreSQL/browser integration, production image builds, Security/CodeQL, Work Item Guard and Commit identity passed. Issue #654 is closed completed. The migration runner registers 053.

## Historical allocation snapshot — #789 / migration 065 (pre-merge, 2026-12-12)

At this refresh, main contains migrations 001–064 and the ordered runner registers all 64. Migrations 054–064 are merged. Migration 065 is allocated to #789 and proposed on `feature/issue-789-inspection-quote-http-lifecycle` in PR #790. After merge, #232 must refresh this queue before any migration 066 allocation.

- Migration 064 is the latest registered migration, owned by #273 and merged in PR #781 as `b56e42bf09161e9734a938d65c07ba7c80d103fd`.
- Shared public Growth resolver route/OpenAPI work is merged in PR #725; B2B outbox worker registration is merged in PR #748; Growth editorial queue/history HTTP/OpenAPI is merged in PR #758.
- Migration 065 is reserved to #789 for durable inspection-quote creation idempotency. Do not allocate migration 066+ until #789 merges and #232 re-reads the exact main SHA, migration files and runner, integration fixtures, grants/action allowlists, route registry, OpenAPI, and the current dependency graph.
- A merged migration or route does not imply adopter acceptance, external consumer compatibility, production activation, or a feature pass flag.

## Historical next-candidate snapshot — migration 065 allocated to #789 (pre-merge)

| Workstream | Integrated baseline | Remaining gate / coordinator action |
|---|---|---|
| #537 / #718 B2B webhooks | Persistence/replay migration 059 merged in PR #721; gated outbox worker merged in PR #748. | External consumer compatibility #626 and canonical event policy #87 remain. No new migration or live sink/credential activation. |
| #789 Inspection quote HTTP lifecycle | Existing Store quote/variation lifecycle and variation routes are merged; quote create/list/approve/reject/accept have no HTTP/OpenAPI surface. | Migration 065 and the authenticated quote API are allocated to #789. No further migration allocation until this slot merges. |
| #719 / #731 Growth public/editorial APIs | Exact-key public resolver route merged in PR #725; tenant-scoped editorial queue/history merged in PR #758. | Continue only module-private work outside shared paths; revalidate #523 dependencies before any further Web integration. No migration. |
| #712 Finance invoices | Immutable invoice/tax snapshots and migration 060 merged in PR #724. | Adopter tax configuration #503 is required before issuance. No live tax defaults or issuance enablement. |
| #234 Identity | Address book/provider-link implementation and migration 064 merged in PR #781 through child #273. | Parent identity/privacy scope remains open; external provider/geocoder activation stays fail-closed without explicit configuration. No new migration allocated. |
| #318 / #662 Evidence retention | Retryable deletion, tombstones, orphan inventory and retention-management software are integrated. | Adopter policy #502, backup expiry, coordinated restore and key-retirement evidence remain; automatic destructive cleanup stays disabled. No new migration. |
| #314 Analytics event-time finality | Historical PR #354 remains Draft/non-mergeable; migration 036 is already occupied. | Reconcile provenance #87 and metric-family contracts #297/#299/#301 on current main before any new shared schema proposal. Do not reuse migration 036. |
| #266 / #276 Canonical order events | Internal implementation is in two open Draft PRs. PR #276 head `0b9998b6a79caa198160e5bacd0e072d0c28ae91` is 15 ahead / 0 behind with all exact-head checks passing; it remains Draft pending external consumer compatibility evidence #626. PR #266 head `3c41223acf1c9fb886f04f4332ec73188f116b6d` is 26 ahead / 948 behind with CI, Security and Work Item Guard passing (the 2026-12-05 guard failure was superseded by the passing exact-head rerun on 2026-12-12). | External consumer inventory/version/schema and migration-window evidence #626 is still absent. Keep both Draft; do not merge or update #266 while the external gate remains unresolved. |

These are coordination candidates, not additional migration assignments. Migration 065 is reserved to #789; no migration number after 065 is reserved.

## Independent work that may proceed in parallel

- Module-private work may continue in package-owned paths when it does not touch coordinator-owned migrations, shared routes, grants, action allowlists or OpenAPI. B2B credentials (#536, PR #694), webhook persistence (#537, PR #721) and the gated outbox worker (#718, PR #748) are already integrated; do not describe them as pending Draft work.
- Analytics metric-family contracts #297/#299/#301 may proceed in their own scope. Event-time finality #314 remains blocked on canonical provenance #87; migration 036 is already occupied and must not be reused.
- Web rendering #523 may proceed only after its market configuration #224, catalog visibility #228 and Growth API #522 dependencies are reconciled. The shared public resolver route is already merged in PR #725.
- Retention/cleanup work must remain bounded and non-destructive until adopter policy #502, backup expiry, coordinated restore and key-retirement evidence are supplied. No default retention or automatic destructive cleanup.

## External and governance gates

- **#626:** adopter-owned external outbox consumer inventory/version/schema/evidence is absent. PRs #266/#276 remain open and blocked; internal CI and placeholder receivers are not external compatibility proof.
- **#87:** canonical event provenance and downstream compatibility policy remain prerequisites for expanding event producers/consumers; do not infer acceptance from additive internal tests.
- **#503:** adopter tax configuration remains required before invoice issuance; migration 060 is storage/contract infrastructure, not authorization to issue invoices.
- **#562/#623:** active `protect main` ruleset has not yet been verified to require `commit-identity`. #623 cleanup must wait for the owner-side required-check update.
- **#581:** no reusable trusted maintainer-authorized protected-workflow path is established; do not simulate review or bypass the base-branch guard.
- **#653:** key-ring software is merged, but no deployment target/secret owner or live provisioning evidence is available.
- **#57:** public deployment, real OTP delivery, deployed SHA and off-host restore evidence remain separate release gates.
- **#502/#318:** retention, legal hold, backup expiry, restore and key-retirement policy/evidence remain adopter-owned.

## Merge and branch discipline

- The repository enables automatic source-branch deletion after merge.
- Use only exact-head required checks. A stale-head pass is historical, not current acceptance.
- Preserve existing commit history. No force-push, reset, squash or required-check bypass.
- A merged module-private PR or a passing CI run is not maintainer acceptance or production evidence.
- Do not change `feature_list.json` acceptance fields.


## Historical reconciliation after PR #790 (before PR #795) — 2026-12-12

**Main immediately after PR #790, before PR #795:** `a049b7e80552432dba293f795be45200229d73bc`.

### Migration 065 — completed

- PR #790 merged as `a049b7e80552432dba293f795be45200229d73bc` from exact PR head `f3666d516820586ba1f380bfabf52dcb400aab75`.
- `apps/api/migrations/065_inspection_quote_commands.sql` is present and `apps/api/cmd/migrate/main.go` registers it after migration 064.
- A fresh tree inventory contains exactly 65 numbered SQL migrations (001–065); migration 066 has an approved exclusive allocation to #340, but its file and runner entry are not yet present.
- The merged slice provides authenticated inspection-quote create/read/approve/reject/accept HTTP routes, PostgreSQL-backed quote queries and durable actor/tenant-scoped idempotency, OpenAPI contracts and integration tests.
- Exact-head CI, PostgreSQL/browser integration, production container builds, repository verification, Security/CodeQL, dependency review, Work Item Guard and Commit Identity passed. The bootstrap guard was skipped because no bootstrap-managed files changed.
- This implementation merge does not mark parent feature #243 accepted and does not authorize payment movement, production activation or external event delivery.

### Next serialized integration slot

- **Migration 066 is allocated exclusively to #340 / PRICE-004** as `066_price_package_subscriptions.sql` for package versions, immutable subscription snapshots, guarded lifecycle/idempotency and append-only audit. The migration file and runner registration are present on the reserved branch `feature/issue-340-versioned-package-subscription-lifecycle` (PR #801, Draft) but are not yet on main. Before merging, #340 must re-read the exact current main SHA and migration runner, confirm the allocation remains exclusive, and ensure the registration occurs exactly once.
- **Exact implementation checkpoint:** PR #801 currently points to `e4a68ee6d5dfd98861bd5850434c9c69e8e53d69` against main `6f70132171ba49f601dd502c96058cbe55e166cc`. The branch now includes idempotent package/subscription commands, content-fingerprint verification, active-price-version enforcement, cross-tenant authorization tests, concurrent version allocation/publication and transition-race coverage. The exact-head CI/security/Work Item Guard run is queued/in progress; no merge or production billing activation is claimed.
- **Coordinator approval source:** issue #232 comment #7655206503 (2026-12-12 16:05 UTC) explicitly approves the exclusive 066 → #340 allocation; this queue entry mirrors that decision.
- **Migration 067+ is unallocated.** Do not preallocate future slots. Before any later allocation, re-read the migration directory/runner, shared-path queue, fixtures, grants/action allowlists, route registry, OpenAPI, active PRs and dependency graph.
- Module-private work may continue only outside coordinator-owned shared paths. Keep one shared migration/HTTP/OpenAPI integration active at a time.
- Do not use the historical pre-merge queue entries above as current allocation authority.

### Event compatibility and remaining gates

| Item | Exact current state | Coordinator disposition |
|---|---|---|
| #276 cancellation producers | PR head `b0789ef5b2bc0135a2fcd8f77885b58cae9ea021`; 17 ahead / 0 behind current main `6f70132171ba49f601dd502c96058cbe55e166cc`; Draft; exact-head CI is rerunning after the Gateway update. | Preserve Draft. Do not merge until adopter-owned external consumer evidence #626 or an explicitly approved migration/rollback window exists. |
| #266 scheduled-order producers | PR head `3c41223acf1c9fb886f04f4332ec73188f116b6d`; 26 ahead / 955 behind current main `6f70132171ba49f601dd502c96058cbe55e166cc`; Draft | Preserve Draft. Do not replay, update or merge while #626 is unresolved. |
| #626 / #87 | No adopter-owned inventory of actual external sinks, owners, deployed consumer versions/schemas or consumer acceptance evidence is recorded. | Hard blocker for event producer merge or live sink activation; internal CI and placeholder receivers are insufficient. |
| #502 | Retention, backup-expiry, coordinated-restore and key-retirement policy/evidence remain adopter-owned. | Keep destructive expiry/deletion disabled. |
| #503 | Adopter tax configuration remains absent. | No invoice issuance or tax defaults. |
| #57 / #653 | Public deployment/restore evidence and deployment-owned key provisioning remain outstanding. | No production activation or credential provisioning is inferred. |
| #562 / #623 | Owner-side required-check ruleset update and live verification remain outstanding. | Do not delete historical governance branches or change protection as a substitute. |

No migration 067+, feature acceptance flag, production credential, production data, live external sink, tax default or real-money operation is authorized by this queue refresh.


## Current-main allocation — migration 067 / PRICE-004 menu identity guard (#804) — 2026-12-13

Current protected main at allocation review: d4116a38a468b999c09c81eb1a01d868e9309184. The live migration directory contains 001–066, and apps/api/cmd/migrate/main.go registers 066_price_package_subscriptions.sql exactly once. No 067 file or runner entry exists. The current queue has no competing 067 allocation.

**Exclusive allocation: migration 067 → Issue #804 (PRICE-004 follow-up).** Reserved filename: 067_service_package_menu_identity_guard.sql. Keep 068+ unallocated.

Approved shared contract:
- Reject updates to service_price_menus.category_id or service_code once either service_price_versions.menu_id or service_packages.price_menu_id references that menu. A new identity requires a new menu; historical price/package identity must not be rewritten.
- Serialize reference creation against identity mutation. BEFORE INSERT guards on service_price_versions and service_packages must acquire FOR SHARE on the referenced service_price_menus row. The menu identity UPDATE path takes the conflicting row lock before checking both reference tables. If an insert obtains the share lock first, the update waits and then rejects; if the update obtains its lock first, the insert waits and observes the committed identity. Tests must cover both race orders for both reference tables.
- Keep package/subscription read paths unchanged if the database guard proves the identity contract. Add immutable snapshot columns only if tests demonstrate the trigger contract is insufficient; do not implement both without evidence.
- Migration 067 is additive only. No backfill, destructive migration, new HTTP/OpenAPI route, canonical event, PSP integration, ledger posting, invoice issuance, or real-money movement.
- The migration runner is coordinator-owned by #232. The allocation authorizes exactly one runner registration for 067 in the #804 implementation PR after this queue allocation is merged; verify registration exactly once. Do not edit the runner in this queue-only PR.
- #804 owns the migration body and PostgreSQL regression tests. The feature remains unaccepted until its full acceptance evidence and exact-head checks are reviewed; do not change feature_list.json.

Allocation source: #804 requests in #232 comments #7655993371 and #7656013440. This queue update records the coordinator decision; it does not create the migration file or runner entry.


## Authoritative reconciliation after PRICE-004 migration 067 merge — 2026-12-13

This section supersedes the pre-merge migration-067 checkpoint above. Earlier checkpoints are retained as history and must not be used as current allocation state.

- Protected `main` at this refresh: `dc51ea373d89fde1f13560ef291bb1d55405d746`.
- Migration files `001–067` are present on main. `apps/api/cmd/migrate/main.go` registers `067_service_package_menu_identity_guard.sql` exactly once.
- Migration 067 / PRICE-004 menu identity guard is **merged and implemented**. The clean current-main implementation port merged in PR #817 at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`. Its exact-head CI, full Compose verification, Security/CodeQL/dependency review, Work Item Guard and Commit Identity evidence is recorded in PR #817.
- The migration-067 allocation is consumed. Do not describe #804 as awaiting migration 067, do not replay the migration or add a second runner registration, and do not reopen the superseded historical PR/branch to continue implementation.
- Migration `068+` remains **unallocated**. The historical #807 request for 068 was explicitly withdrawn after confirming the implementation was already present on main; #807 is closed as not planned. No new migration slot is authorized by this refresh.
- #714 / Professional Academy persistence and Trust-owned qualification evidence has a complete proposal recorded in #232 comment [#7677219432](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-7677219432). It is **pending coordinator allocation**: no migration number, shared route/OpenAPI slot, permission/action identifier or implementation branch is assigned. Do not start migration/runner/grant/route/OpenAPI edits until the coordinator records the exact allocation and branch contract. Module-private work may proceed only if it avoids all coordinator-owned shared paths and does not imply durable persistence or qualification activation.
- The external event-consumer gates #87/#626 remain independent and unresolved for PRs #266/#276. Keep both Draft; do not merge or activate live sinks based on internal CI.
- Re-read the live migration directory and runner, fixtures, grants/action allowlists, route registry, OpenAPI, active PRs and dependency graph before any subsequent shared integration allocation.

No feature acceptance flag, production credential, live external sink, tax default, payment movement, Trust qualification, or dispatch eligibility is authorized by this reconciliation.


## Completed shared-path allocation — migration 084 / TRUST-008 (#235) — 2026-12-26

**Status: Completed.** PR #1108 merged to `main` at `d3eedba7eeb3ca77b06f6b5b794554f313b1dbb7`. The migration runner registers `084_professional_credential_reviews.sql` exactly once, and the migration is present on the default branch. The source branch was automatically deleted by the repository's delete-on-merge setting.

The completed exclusive shared paths were:
- `apps/api/migrations/084_professional_credential_reviews.sql`
- `apps/api/cmd/migrate/main.go` and `apps/api/cmd/migrate/main_test.go`
- `apps/api/cmd/api/main.go` and `apps/api/internal/marketplace/http.go`
- `apps/api/internal/marketplace/policy.go`, `operator_permissions.go`
- `apps/api/internal/marketplace/dispatch_candidates.go`, `dispatch_offers.go`
- `packages/contracts/openapi.v1.json` and `docs/specs/trust-and-safety.md`

The module-private Trust application, persistence, provider-neutral configuration, encrypted evidence, retention/key-rotation integration and tests were merged in the same PR. Exact-head Go race, PostgreSQL/browser/backup-restore E2E, full Compose, production image, CodeQL, dependency review, Work Item Guard, branch-name and commit-identity checks passed.

The allocation is now released; no active #235 reservation remains. The merge does not authorize feature acceptance, live provider credentials, legal-policy defaults, production provider activation, or host-side retention/key rotation. Those remain separate adopter/operational acceptance boundaries.


## Next serialized shared-path reservations — 2026-12-26

The #232 coordinator allocation records the next two migrations after the completed 084 transaction:
- **Migration 085 / #329** — Dispatch-owned strategy configuration, reassignment state and Dispatch-owned HTTP/API paths. Reserved branch: `work/issue-329-execution`. It may begin after 084 is merged and released; all existing tenant, provider eligibility, consent and authorization gates remain mandatory.
- **Migration 086 / #313** — Market-scoped feature-flag configuration and the initial admin route shell. Reserved branch: `work/issue-313-execution`. It follows #329/085 and must not reuse migration 034.

These are sequential reservations, not parallel permission to edit shared migration-runner, OpenAPI or route-registry paths. #714 / Professional Academy persistence has no migration allocation yet; submit its proposal to #232 after the existing reservations are reconciled. No feature acceptance fields or production activation are implied.


## Current coordinator checkpoint — 2026-12-28 (post #753; #611 active)

This section supersedes all earlier "next allocation" and reservation checkpoints above. Older entries remain historical evidence only.

- Protected `main` is `817f6c2210b351e64564d9f18bbaeb6954540e61`.
- The live migration directory contains 001–092, and `apps/api/cmd/migrate/main.go` registers all 92 exactly once. No new migration or runner entry is allocated to the current work.
- Prior shared allocations are consumed: #233 / 083 (PR #1096), #235 / 084 (PR #1108), #329 / 085 (PR #1112), #313 / 086 (PR #1116), and #714 / 074 plus 092 (PR #1129) are merged and closed. No active migration, runner, permission or API composition allocation remains from those items.
- FIN-007 operator invoice API #753 merged in PR #1132 at the current main SHA. Main Repository Verification, Go Race Detection, PostgreSQL/browser/backup-restore E2E, production API image builds, CodeQL (Go/Python/JavaScript-TypeScript) and aggregate `verify` all passed. Issue #753 is closed. Its source branch was auto-deleted by the repository merge policy.
- Coordinator #232 re-read the live route registry, OpenAPI, migration runner, active PRs and branches after #753 main verification. There were no open PRs and only protected `main` before #611 branch creation.

### Exclusive active allocation — #611 Professional CRM invoice request/read integration

- **Branch:** `work/issue-611-execution`
- **Exact base:** `main` at `817f6c2210b351e64564d9f18bbaeb6954540e61`
- **Coordinator authorization:** #232 comment 8132470444; the Branch/Base pair is also recorded in issue #611 before branch creation.
- **Shared paths exclusively owned by #611:** `apps/api/internal/marketplace/mvp_http.go` (professional route dispatch), `apps/api/internal/marketplace/http.go` (early no-store headers before cookie-CSRF), and `packages/contracts/openapi.v1.json`.
- **Issue-owned module-private work:** `professional_invoice_http.go`, Finance invoice source/read/list methods in `finance_invoice_store.go`, policy/DTO reuse in `invoice_http.go`, PostgreSQL/HTTP tests and Finance/Professional documentation.
- Reuse #720's Finance-owned `CreateProfessionalInvoiceRequest` contract. Professional access is restricted to the active, verified provider currently assigned to the exact order in the configured tenant. No tenant-wide Finance operator grant is added; correction records are read-only to professionals.
- No migration, migration-runner, permission identifier or grant allowlist change is allocated or expected. If a concrete requirement emerges, stop before touching shared registries and request a new exclusive #232 allocation.
- #503 remains the adopter-owned issuer/tax policy release gate. Missing approved policy or successful capture attribution fails closed; no legal issuance, tax defaults or production activation is inferred.
- This is the only active shared route/OpenAPI allocation. It releases after #611 merges and exact-main verification, or if #611 is superseded/closed.



## Authoritative reconciliation — 2026-12-28

- SUP-003 is implemented on main and Issue #305 is closed after post-merge CI/Security verification. Its migration is `093_support_knowledge_base.sql`, registered in the migration runner.
- PR #1136's exact-head CI and Security passed; post-merge main CI #52247465059 and Security #52247464996 passed. Branch `work/issue-305-execution` is absent.
- SUP-004 (#307) is the next support integration candidate. The feature record and detailed support specification already exist; no duplicate feature entry is needed.
- The active `work/issue-307-execution` branch is restricted to specification/progress/queue reconciliation. The shared implementation migration number and code paths must be assigned only after this phase merges and a fresh live-state inspection.


## Authoritative reconciliation — 2026-12-28 (after PR #1137)

- PR #1137 merged at `dde1815498c113bea0df5105bdb433e6f6921b37`; Repository Verification and Security passed. The `work/issue-307-execution` branch is deleted.
- The active `docs/issue-307` branch is limited to feature-ledger notes and specification/progress/queue reconciliation; it does not contain implementation code.
- SUP-004 has a detailed spec and a module-private service (PR #582). Existing migrations 046 and 050 already provide policy/candidate/team persistence. A new migration is not assumed; any additive schema change must be justified by the exact live schema and allocated by #232.
- After this docs branch merges, #232 must re-read current main and allocate the exact Postgres repository, transaction/auth, outbox, route/OpenAPI and test paths before implementation begins.


## Branch cleanup note — 2026-12-28

The first feature-ledger branch attempt `docs/issue-307` was rejected by the canonical branch validator and PR #1138 was closed without merging. PR #1139 then failed the feature-acceptance guard because it changed `feature_list.json` without the required acceptance Issue authorization; no acceptance fields changed. Its useful specification/progress/queue changes are being transferred to the issue-reserved `work/issue-307-execution` branch. Both superseded refs require Gateway GH-005 cleanup after their PR/dependency state is terminal.


## 2027-01-01 — current allocation checkpoint

- **Verified main:** `0eaa2caa15159978ca640e2992c990ae2b78006c`. PR #1223 / migration 104 is merged. Post-merge main CI/Security passed, including Go race tests, PostgreSQL/browser E2E, Full Compose, production API image and CodeQL. Its branch is absent. Issue #322 remains open for a real masked-relay provider and adopter-approved customer/professional policies.
- **Exclusive active allocation:** #292 / B2B-004A owns migration `105_maintenance_contracts.sql`, production migration registration, maintenance-contract API/OpenAPI and B2B contract specification. Exact branch `work/issue-292-execution`, base `main` at the verified SHA above, PR #1224. Auto Merge is enabled; exact-head CI is being repaired/verified. No other issue may edit migration runner, shared migration sequence or OpenAPI until #292 reaches a terminal PR state.
- **Contract boundary:** #292 manages versioned commercial terms and property snapshots only. It does not create recurring orders, charge customers, issue invoices or post ledger entries. Owner/admin mutations and manager read-only access are the initial explicit role matrix; every command rechecks active memberships.
- **Next shared slot:** none until PR #1224 merges and post-merge main verification passes. The next candidate must be selected from dependency-ready issues only after the current allocation is terminal.

