# Shared integration and migration queue

**Coordinator:** Issue #232  
**Default branch at refresh:** `main` — `f2213b81808c35fa495e02c224f2eebc89b829f4`  
**Migration registry:** 001–051 present and registered  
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
| 052 | #639 | Tenant membership lifecycle — allocated; PR #679 ready, exact checks passed, merge pending safe base reconciliation |

## Active integration: #639 / migration 052

PR #679 adds tenant-scoped membership grant, suspend, reactivate, revoke and role-change operations; active-membership revalidation; optimistic versions and idempotency; append-only audit; HTTP routes; OpenAPI; PostgreSQL race/audit tests; and bootstrap documentation.

Exact-head CI, Go race tests, PostgreSQL/browser/backup-restore E2E, production image builds, Security/CodeQL/dependency review, Work Item Guard and Commit identity passed on `84daac2082e3d51d4bc6c8875305f426eba23818`.

GitHub reports PR #679 as `behind` by two commits because #678 and #680 were merged after the feature branch base. The active main ruleset requires strict up-to-date checks and rejected the merge with seven required checks expected. The 52-commit feature branch has not been force-pushed, reset, squashed or rewritten. Reconcile it with current main while preserving commit history, then rerun exact-head checks before merging or closing #639.

## Next integration candidates — not preallocated

1. **#654 — signed permission-manager recovery.** Design contract merged in PR #680. Runtime deployment-only command, dedicated append-only recovery-event schema and PostgreSQL replay/concurrency tests remain. Keep recovery separate from normal bootstrap; no public endpoint or manual SQL.
2. **#536 — property-scoped B2B integration credentials.** Module-private PR #569 merged. Durable PostgreSQL credential repository, migration and shared auth/route integration remain. Revalidate #88 membership/property resolver before allocating shared paths.
3. **#537 — durable B2B webhooks.** Module-private PR #568 merged. Durable subscriptions, delivery attempts, receiver replay claims and shared outbox integration remain. Preserve #87/#626 consumer compatibility and idempotency gates; no live sink or credentials.
4. **#314 — analytics event-time finality.** PR #354 remains Draft/non-mergeable and its branch is hundreds of commits behind. Its proposed migration 036 is already occupied by ledger truncate guard. Rebuild on current main only after #87 provenance and #297/#299/#301 metric-family contracts are reconciled.
5. **#662 — adopter-governed retention/cleanup.** Design contract merged in PR #678. Bounded worker remains blocked on adopter-approved retention/deletion policy #502. No default retention period or destructive cleanup.

These are priority candidates, not migration assignments. Do not reserve 053+ until #639 is merged and the live migration registry is revalidated.

## Independent work that may proceed in parallel

- Module-private B2B credential and webhook service work may proceed only within their owned package paths and without editing shared migrations, outbox, HTTP registration or OpenAPI.
- Analytics metric-family contract work (#297/#299/#301) may proceed independently of shared event-time schema allocation.
- Adoption-owned policy/evidence collection (#502, #626, #653) may proceed without code branches or production mutations.
- Web rendering #523 remains dependent on Growth API #522, market configuration #224, catalog visibility #228 and shared route contracts.

## External and governance gates

- **#626:** adopter-owned external outbox consumer inventory/version/schema/evidence is absent. PRs #266 and #276 remain open and non-mergeable; internal CI and placeholder receivers are not external compatibility proof.
- **#562/#623:** active `protect main` ruleset ID 27618467 requires `verify`, `detect`, three CodeQL contexts, `dependency-review` and `guard`, but not `commit-identity`. #623 cleanup must wait for the owner-side required-check update.
- **#581:** no reusable trusted maintainer-authorized protected-workflow path is established; do not simulate review or bypass the base-branch guard.
- **#653:** key-ring software is merged, but no deployment target/secret owner or live provisioning evidence is available. The connected Railway workspace has no project for this repository.
- **#57:** public deployment, real OTP delivery, deployed SHA and off-host restore evidence remain separate release gates.
- **#502/#318:** retention, legal hold, backup expiry, restore and key-retirement policy/evidence remain adopter-owned.

## Merge and branch discipline

- The repository enables automatic source-branch deletion after merge.
- Use only exact-head required checks. A stale-head pass is historical, not current acceptance.
- Preserve existing commit history. No force-push, reset, squash or required-check bypass.
- A merged module-private PR or a passing CI run is not maintainer acceptance or production evidence.
- Do not change `feature_list.json` acceptance fields.
