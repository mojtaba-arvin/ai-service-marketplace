# Branch Lifecycle Audit

**Status:** In progress — inventory and reconciliation are complete for this snapshot; full disposition review of the PR-associated historical branches is not complete.

**Snapshot date:** 2026-12-12  
**Default branch:** `main`  
**Default-branch SHA:** `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf`  
**Tracking issue:** #802

## Inventory and reconciliation

The snapshot was collected independently from the repository branch inventory, Git refs, and the complete pull-request inventory.

| Observation | Result |
|---|---:|
| Branch refs | 239 (238 non-default) |
| Direct Git refs | 239 |
| PR records | 610 across 7 pages (100 + 100 + 100 + 100 + 100 + 100 + 10) |
| Distinct PR head refs | 585 |
| Current branch refs with at least one PR-head association | 222 |
| Current branch refs without a PR-head association | 16 |
| Open PRs | 3 |

All PR head repositories in this snapshot are `mojtaba-arvin/ai-service-marketplace`. The Git refs endpoint returned the same 240 refs as the paginated branch inventory.

### PR-head reconciliation

These counts are per PR record, not per unique branch. Several PRs share a head branch.

| Result | PR records | Meaning |
|---|---:|---|
| `MATCHED` | 220 | Direct ref SHA matches the PR head SHA and the branch inventory. Includes 3 open PRs and 217 closed, unmerged PR records. |
| `UNRESOLVED / REF_ABSENT` | 379 | No current head ref exists. This includes 249 merged PR records and 130 closed, unmerged PR records. There is no current branch ref to delete. |
| `STALE` | 11 | A current branch ref exists, but its SHA differs from an associated PR's recorded head SHA. Eight are closed/unmerged PR records; three are closed/merged PR records. |

A closed PR is not, by itself, deletion evidence. The 217 matched closed/unmerged PR records still require issue-level and tree-level disposition review. The 130 closed/unmerged PR records with absent refs have no current ref to delete. The 248 merged PR records with absent refs are already cleaned up.

## Current open PRs

Exact head refs were read back independently and matched each PR's head SHA.

| PR | Head branch | Head SHA | Base SHA | State |
|---|---|---|---|---|
| #266 | `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | `1e844de40c53b585eeb8c67c7bb76fb51c007f37` | Draft; dirty; preserve pending adopter-owned #626 evidence and branch repair. |
| #276 | `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `b0789ef5b2bc0135a2fcd8f77885b58cae9ea021` | `6f70132171ba49f601dd502c96058cbe55e166cc` | Draft; behind current main; preserve pending #626 evidence. |
| #803 | `docs/issue-802-complete-branch-lifecycle-audit-current-main` | `1dc6ddeecb8262cf53f706dbeb79d2221edd97c7` (pre-refresh) | `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf` | Draft; this audit PR; this update advances its head. |

PR #800 (shared integration queue refresh) merged at `72b628158623d6886966de1b2e77294cdf5d1f4f`. Its required checks passed, and its head branch was deleted after merge. The merged queue records migration 066 exclusively for #340; migration 067+ remains unallocated.

PR #801 merged at main SHA `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf` from exact head `1062bbe8f46610217ee36fac5aa7059ad9fb5c92`. Exact-head CI run `48998925307`, Security run `48998925314`, Work Item Guard run `48998922663`, Commit Identity runs `48999141449` / `48999044879` / `48998925286`, and post-merge CI/Security runs `49000061197` / `48999479503` passed. The direct active/paused subscription INSERT regression and cross-tenant test are present in the merged PostgreSQL suite. Issue #340 remains open for separate maintainer acceptance; `feature_list.json` still has zero accepted pass flags and PRICE-004 remains unaccepted. One post-merge integrity concern remains from review: migration 066 does not add an immutability guard for referenced `service_price_menus.category_id` / `service_code` or copy those identity fields into package-version snapshots. Keep that concern explicit for maintainer resolution; do not infer acceptance from merge or CI.

## Current refs without a PR-head association

Sixteen current refs without a PR-head association were reviewed against their linked issues and history. They are preserved. The Issue #802 audit branch is now associated with open PR #803 and is not part of this set.

| Ref | Disposition | Evidence |
|---|---|---|
| `docs/issue-791-refresh-development-progress` | `PRESERVE_HISTORICAL` | Older progress snapshot superseded by merged PR #795; retain pending archive/retirement review. |
| `feat/issue-373-payment-webhook-application-current` | `PRESERVE_HISTORICAL` | Issue #373 explicitly retains older `feat/issue-373-*` refs unchanged. |
| `feat/issue-596-finance-ledger-account-mappings-current-main-v1` | `PRESERVE_HISTORICAL` | Issue #596 identifies this as retained implementation history. |
| `feature/issue-261-analytics-event-fact-projection` | `PRESERVE_HISTORICAL` | Historical projector implementation; exact head already has an archive tag; migration-025-era content is not a current merge candidate. |
| `feature/issue-273-address-book-identity-providers` | `PRESERVE_HISTORICAL` | Issue #273 says the prior branch remains unchanged; replacement work merged via PR #781. |
| `feature/issue-286-attribute-eligible-first-orders` | `PRESERVE_ACTIVE` | Issue #286 is open. |
| `feature/issue-289-add-privacy-safe-campaign-attribution-and-experiments` | `PRESERVE_ACTIVE` | Issue #289 is open. |
| `feature/issue-335-bilateral-order-reviews` | `PRESERVE_ACTIVE` | Issue #335 is open. |
| `feature/issue-336-privacy-scoped-order-tracking` | `PRESERVE_ACTIVE` | Issue #336 is open. |
| `feature/issue-337-order-approved-variations` | `PRESERVE_HISTORICAL` | Issue #337 explicitly says this prior empty reservation must remain unchanged. See correction below. |
| `feature/issue-338-customer-mobile-workflows` | `PRESERVE_ACTIVE` | Issue #338 is open. |
| `feature/issue-339-professional-mobile-workspace` | `PRESERVE_ACTIVE` | Issue #339 is open. |
| `feature/issue-341-professional-academy-assessments` | `PRESERVE_ACTIVE` | Issue #341 is open; this is an empty reservation. |
| `feature/issue-598-finance-rule-lifecycle-http-openapi` | `PRESERVE_HISTORICAL` | Issue #598 identifies older refs as preserved history. |
| `feature/issue-598-finance-rule-lifecycle-http-openapi-current-main` | `PRESERVE_HISTORICAL` | Earlier current-main snapshot; active v3 work is separate. |
| `feature/issue-709-professional-payable-allocation-contract` | `PRESERVE_HISTORICAL` | Issue #709 explicitly preserves the source branch unchanged. |

### Issue-337 preservation correction

A temporary GH-005 deletion of `feature/issue-337-order-approved-variations` was executed under Gateway request #4160. Re-reading Issue #337 exposed an explicit instruction that this previous empty reservation must remain preserved unchanged. Gateway GH-003 request #4170 restored the exact original SHA `efd320e45da6438eca91dae0ccd408324979f079`, and the ref was read back successfully. The second delete request #4178 was closed before execution. **Do not retry deletion, rewrite, rebase, or reuse this ref.**

## Stale PR-head observations

These are the 11 PR records where the current branch ref SHA differs from the PR's recorded head SHA. They require explicit branch/issue reconciliation; none is currently authorized for deletion solely from this observation.

| PR | Branch | PR head SHA | Current ref SHA | PR result / disposition |
|---|---|---|---|---|
| #792 | `docs/branch-lifecycle-gateway-archive-guard` | `0983e32699e199fa007f451e5d001dc9d07d235f` | `19335469deef0233663972e6941d2676476fb407` | Closed/unmerged; PR #793 superseded the original docs change. Original head has an archive tag. Current head archive request #4214 is queued; reconcile from main before any GH-005 deletion. |
| #742 | `docs/issue-734-align-ci-live-validation` | `9837651ad2e6d4b133674a55562235a318d52f29` | `23418f3a9c3477b54bfc888cddee4244f1e762f5` | Closed/unmerged; Issue #734 is deferred and has no active branch reservation. Preserve historical docs/test work. |
| #680 | `fix/issue-654-recover-permission-manager-bootstrap` | `0f7db63a8e0fde0fa36bfd0e965bd70d2b5862ba` | `220fb5393946aaba6b5699e79ed5f5ac9e09d2ac` | PR #680 merged; current ref is the later head used by PR #682. Preserve pending full #654 code-level disposition. |
| #648 | `feature/issue-641-support-agent-action-grants` | `4ba54e21ccb70ef2c0658e4e1d4cf559abf92457` | `a4aa7337bf792bf8c499634da2c4bce8b5d1d37c` | PR #648 merged; ref advanced afterward. Preserve pending exact post-merge disposition. |
| #625 | `feature/issue-308-finance-case-workflows-current-main-v2` | `857ee3013132c434ae4dc408a4c6e1c9ef516e6b` | `e72fb05e3b2f90ade788bdec6db3ea996e2c2c9b` | Closed/unmerged; superseded by merged PR #628; Issue #308 retains v2 history. |
| #531 | `feature/issue-386-operator-audit-read-permission-current-main-v3` | `37b212be9980fe6210309d037c99686cd382a1fe` | `8b72d655c8c562cfd6817362e9cca3c20b436cc8` | PR #531 merged; Issue #386 identifies current-main-v3 as a historical recovery ref. Preserve. |
| #509 | `feature/issue-342-professional-crm-business-reporting-after-playbook-merge` | `ee20016cc7815f4bf7381fcbc4277fc9ea6fa761` | `dc7e355aaafe2dcf5a54636967ded92289a235fe` | Closed/unmerged; Issue #342 is open and reserves a separate current-main-v2 branch. Preserve this older alias. |
| #387 | `feature/issue-386-operator-audit-read-permission` | `cfd1d0d3d27a5a030010bd01db7a980fae50c956` | `30a6dfd2535fca4d18e406a4f02fe686c727b62a` | Closed/unmerged; superseded by merged PR #531. Preserve historical source. |
| #328 | `test/issue-57-marketplace-release-verification` | `25fad3e00f98cc01688f1f2d382e29786edc47fb` | `cc99e5009b147e6dc19bfc7323ee94bee32eb777` | Closed/unmerged; OTP regression/release evidence was carried into merged PR #586. Issue #57 remains open for adopter-side evidence. Preserve historical snapshot. |
| #304 | `feature/issue-232-integrate-cross-module-contracts` | `7ea1f09bf9584431c6312195f96494d18e37037f` | `ac0fc2e9014d042fe84212298d8b9752486e8052` | Closed/unmerged; Issue #232 remains open with a separate coordinator reservation. Preserve historical integration branch. |
| #264 | `docs/issue-259-prevent-command-wide-false-blockers` | `47c1a13c8de3a460a720d44a7acd07b058cba222` | `133777d504c283ce4ca59a1cce79cf6b50c9803b` | Closed/unmerged; branch advanced after PR closure. Preserve until its full issue/PR history is reconciled. |

## Next work

1. Finish the 217 matched closed/unmerged PR-record review, grouped by issue and replacement PR; do not bulk-delete.
2. Resolve the 8 stale closed/unmerged PR-head records and 3 stale merged PR-head records against their current issue contracts and branch histories.
3. Complete the #792 archive sequence: verify the current-head annotated tag, reconcile the branch to main with a normal two-parent merge commit only after confirming no unique tree content, then request GH-005 deletion and verify the exact ref is absent. If GH-005 rejects the tree, retain the branch and tag; do not bypass the guard.
4. Keep #266/#276 Draft until adopter-owned #626 evidence is available. Keep #801 Draft until all database and acceptance-matrix gaps are covered and exact-head required checks pass.
5. Refresh this report and `docs/progress.md` after each verified merge or branch disposition.

## Guardrails

- No direct push to `main`; no force push, lease override, ruleset bypass, or CI weakening.
- Use normal fast-forward or two-parent merge commits when updating worker branches.
- Use Gateway GH-005 for deletions and GH-003/GH-007 for approved ref/tag operations.
- An archive tag preserves a commit but does not, by itself, satisfy GH-005's tree-equality guard.
- A missing PR head ref is not a branch deletion candidate; it is already absent.
