# Shared integration and migration queue

**Coordinator:** Issue #232  
**Default branch at refresh:** `main` — `6bffc6a2fde446b6c80bb98e99134b94ab6a7921`  
**Migration registry:** 001–053 present and registered  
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
| 054 | #631 | Source-capture exposure index — allocated; implementation in PR #691 |

## Latest integrations: #639 / migration 052 and #654 / migration 053 — complete

PR #683 replayed the 53-commit #639 implementation linearly onto main and merged migration 052 at `e587c4a5d37066a1a0669dced20965a35e827951`. Exact-head CI, Security, Work Item Guard and Commit identity passed. Issue #639 is closed completed; the original PR #679 history was preserved.

PR #685 merged #654 and migration 053 at `2f894a7ccb22754aa8a97ed7ede729fe967d1c6d`. It adds the deployment-only signed recovery command, persistent replay protection, separate append-only evidence and PostgreSQL tests for preview, replay-after-revocation, concurrent attempts, cross-tenant denial, audit rollback and immutability. Exact-head repository verification, PostgreSQL/browser integration, production image builds, Security/CodeQL, Work Item Guard and Commit identity passed. Issue #654 is closed completed. The migration runner registers 053.

## Current serialized integration: #631 / migration 054 — in progress

Migration 054 is allocated exclusively to #631 because cumulative payout/refund/chargeback exposure is the highest-priority financial safety gate before any future live provider execution or available-balance use. PR #691 is a Draft implementation on current-main replay branch `fix/issue-631-finance-case-exposure-cap-current-main-v2` `fix/issue-631-finance-case-exposure-cap-current-main`.

The implementation locks the immutable successful-capture attribution row `FOR UPDATE`, resolves idempotency before reservation, and calculates aggregate exposure in the same PostgreSQL transaction. Requested/accepted/unknown/confirmed/reconciled payout/refund/chargeback amounts remain reserved; authenticated failed payout/refund outcomes release only when no external effect is proven; chargebacks remain reserved because the case model cannot represent authoritative withdrawal/win evidence; only a reconciled exact payout reversal offsets its original payout. Migration 054 adds only a covering index; it adds no case columns or money-movement capability. Exact-head CI, PostgreSQL integration, Security, Work Item Guard and Commit identity are pending.

No migration 055+ is allocated.

## Next shared integration candidates — revalidate before allocation

1. **#536 — property-scoped B2B integration credentials.** Module-private Draft PR #686 adds a PostgreSQL repository and resolver, and corrects the missing authenticated identity parameter in the resolver interface. Its recorded CI/Security passed, but the branch is behind main after PRs #685/#687 and needs a current-main replay before merge. Coordinator work still required later: credential/property/scope/audit tables, operator grant/action allowlist, shared auth/routes and OpenAPI. Migration 055 is not allocated. #88's underlying resolver implementation is on main; parent acceptance remains gated by #57/#10/#87.
2. **#537 — durable B2B webhooks.** Module-private Draft PR #688 adds the delivery repository and receiver replay-claim store. Its shared subscription/delivery/attempt/replay schema, canonical outbox linkage and worker registration remain coordinator-owned. #87/#626 external consumer compatibility gates remain; no live sink or credentials. Migration 056 is not allocated.
3. **#314 — analytics event-time finality.** PR #354 remains Draft/non-mergeable and its branch is stale. Its proposed migration 036 is already occupied by ledger truncate guard. Rebuild on current main only after #87 provenance and #297/#299/#301 metric-family contracts are reconciled; do not reuse migration 036.
4. **#662 — adopter-governed retention/cleanup.** Design contract merged in PR #678. Bounded worker remains blocked on adopter-approved retention/deletion policy #502. No default retention period or destructive cleanup.

These are priority candidates, not migration assignments. Do not reserve 055+ until #232 revalidates the live registry, runner, fixtures, grants, routes and OpenAPI for the chosen candidate.

## Independent work that may proceed in parallel

- Module-private B2B credential and webhook service work may proceed only within their owned package paths and without editing shared migrations, outbox, HTTP registration or OpenAPI.
- Analytics metric-family contract work (#297/#299/#301) may proceed independently of shared event-time schema allocation.
- Adoption-owned policy/evidence collection (#502, #626, #653) may proceed without code branches or production mutations.
- Web rendering #523 remains dependent on Growth API #522, market configuration #224, catalog visibility #228 and shared route contracts.

## External and governance gates

- **#626:** adopter-owned external outbox consumer inventory/version/schema/evidence is absent. PRs #266/#276 remain open and blocked; internal CI and placeholder receivers are not external compatibility proof.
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
