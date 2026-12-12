# Shared integration and migration queue

**Coordinator:** Issue #232  
**Default branch at refresh:** `main` — `a049b7e80552432dba293f795be45200229d73bc` (2026-12-12)  
**Migration registry at refresh:** 001–065 are on main; migration 066+ is not allocated  
**Policy:** one shared migration/HTTP registration/OpenAPI integration at a time; module-private work may proceed in parallel only outside coordinator-owned paths.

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

## Historical integration checkpoints: #639 / migration 052 and #654 / migration 053

PR #683 replayed the 53-commit #639 implementation linearly onto main and merged migration 052 at `e587c4a5d37066a1a0669dced20965a35e827951`. Exact-head CI, Security, Work Item Guard and Commit identity passed. Issue #639 is closed completed; the original PR #679 history was preserved.

PR #685 merged #654 and migration 053 at `2f894a7ccb22754aa8a97ed7ede729fe967d1c6d`. It adds the deployment-only signed recovery command, persistent replay protection, separate append-only evidence and PostgreSQL tests for preview, replay-after-revocation, concurrent attempts, cross-tenant denial, audit rollback and immutability. Exact-head repository verification, PostgreSQL/browser integration, production image builds, Security/CodeQL, Work Item Guard and Commit identity passed. Issue #654 is closed completed. The migration runner registers 053.

## Completed serialized migration — #789 / migration 065 (2026-12-12)

At this refresh, main contains migrations 001–065 and the ordered runner registers all 65. Migrations 054–065 are merged. Migration 065 was allocated to #789 and merged in PR #790 as `a049b7e80552432dba293f795be45200229d73bc` from exact PR head `f3666d516820586ba1f380bfabf52dcb400aab75`. Issue #789 is closed. No migration 066+ is allocated; #232 must re-read the exact main SHA, migration files and runner, integration fixtures, grants/action allowlists, route registry, OpenAPI and dependency graph before assigning the next shared migration.

- Migration 064 remains owned by #273 and was merged in PR #781 as `b56e42bf09161e9734a938d65c07ba7c80d103fd`.
- Shared public Growth resolver route/OpenAPI work is merged in PR #725; B2B outbox worker registration is merged in PR #748; Growth editorial queue/history HTTP/OpenAPI is merged in PR #758.
- Migration 065 is the latest registered migration, owned by #789 and merged in PR #790. It adds durable tenant/actor-scoped inspection-quote idempotency and the authenticated quote HTTP lifecycle. Do not allocate migration 066+ until #232 re-reads the live main SHA, migration files and runner, integration fixtures, grants/action allowlists, route registry, OpenAPI, and current dependency graph.
- A merged migration or route does not imply adopter acceptance, external consumer compatibility, production activation, or a feature pass flag.

## Next shared integration candidates — no migration 066 allocated

| Workstream | Integrated baseline | Remaining gate / coordinator action |
|---|---|---|
| #537 / #718 B2B webhooks | Persistence/replay migration 059 merged in PR #721; gated outbox worker merged in PR #748. | External consumer compatibility #626 and canonical event policy #87 remain. No new migration or live sink/credential activation. |
| #789 Inspection quote HTTP lifecycle | Authenticated quote create/list/approve/reject/accept HTTP/OpenAPI lifecycle and durable idempotency are merged in PR #790 with migration 065. | Parent PRICE feature #243 still requires separate feature-scope and acceptance reconciliation; this merge does not set feature pass flags or imply adopter acceptance. |
| #719 / #731 Growth public/editorial APIs | Exact-key public resolver route merged in PR #725; tenant-scoped editorial queue/history merged in PR #758. | Continue only module-private work outside shared paths; revalidate #523 dependencies before any further Web integration. No migration. |
| #712 Finance invoices | Immutable invoice/tax snapshots and migration 060 merged in PR #724. | Adopter tax configuration #503 is required before issuance. No live tax defaults or issuance enablement. |
| #234 Identity | Address book/provider-link implementation and migration 064 merged in PR #781 through child #273. | Parent identity/privacy scope remains open; external provider/geocoder activation stays fail-closed without explicit configuration. No new migration allocated. |
| #318 / #662 Evidence retention | Retryable deletion, tombstones, orphan inventory and retention-management software are integrated. | Adopter policy #502, backup expiry, coordinated restore and key-retirement evidence remain; automatic destructive cleanup stays disabled. No new migration. |
| #314 Analytics event-time finality | Historical PR #354 remains Draft/non-mergeable; migration 036 is already occupied. | Reconcile provenance #87 and metric-family contracts #297/#299/#301 on current main before any new shared schema proposal. Do not reuse migration 036. |
| #266 / #276 Canonical order events | Internal implementation is in two open Draft PRs. PR #276 head `0b9998b6a79caa198160e5bacd0e072d0c28ae91` is 15 ahead / 0 behind with all exact-head checks passing; it remains Draft pending external consumer compatibility evidence #626. PR #266 head `3c41223acf1c9fb886f04f4332ec73188f116b6d` is 26 ahead / 948 behind with CI, Security and Work Item Guard passing (the 2026-12-05 guard failure was superseded by the passing exact-head rerun on 2026-12-12). | External consumer inventory/version/schema and migration-window evidence #626 is still absent. Keep both Draft; do not merge or update #266 while the external gate remains unresolved. |

These are coordination candidates, not additional migration assignments. Migration 065 is merged; no migration 066+ is reserved.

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
