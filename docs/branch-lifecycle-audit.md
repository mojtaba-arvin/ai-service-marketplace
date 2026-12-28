## Live inventory update — 2026-12-28 (after SUP-004 implementation and Gateway cleanup)

**Protected default branch at cleanup checkpoint:** `main` — `2b330ec471d630f6d903f6567c76378ae11bf441`.

**Complete inventory at the cleanup checkpoint:** GitHub `branches?per_page=100` returned exactly one ref: protected `main`. There were zero open PRs and no active workflows for the retired refs. The first audit branch `work/issue-1142-execution` was automatically removed after PR #1143 merged at `23c4e7b3e051b9739487d43bf68d99e7fdac11f7`; the immediate post-merge branch enumeration again returned only protected `main`. This same Issue then re-created `work/issue-1142-execution` from the new main SHA solely to correct the stale progress/queue wording. It is the only temporary non-default ref now; PR #1144 is documentation-only and the existing auto-delete setting will remove it after merge.

**SUP-004 implementation and exact-main verification:**

- PR #1141 merged at `2b330ec471d630f6d903f6567c76378ae11bf441`; Issue #307 was closed after exact-main verification.
- PR-head workflows passed: CI [#52264856966](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264856966), Security [#52264857025](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264857025), Branch name enforcement [#52264856961](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264856961), Commit identity [#52264857157](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264857157), and PR dependency review all passed.
- Post-merge main workflows passed on the exact merge SHA: CI [#52265458695](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52265458695) and Security [#52265458926](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52265458926). The CI run included Repository Verification, PostgreSQL/browser integration, Full Compose and production image checks; Security included CodeQL Go/Python/JavaScript.
- The source branch `work/issue-307-execution` was automatically removed by the repository's existing `delete_branch_on_merge=true` setting. No repository merge settings or branch protections were changed.

**Gateway GH-005 cleanup of superseded documentation refs:**

- `docs/issue-307` at `21a61a90d23d6439f0cf80a6fedd799f44b2ae28` was deleted through Gateway request [#18510](https://github.com/mojtaba-arvin/github-agent-gateway/issues/18510), preview [#52266568267](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266568267), queue [#52266626446](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266626446), and execution [#52266686975](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266686975). The mutation returned HTTP 204 and the exact-ref read-back returned 404.
- `docs/issue-307-sup-004-specification-reconciliation` at `94db3b5a6172167cad2748253b617ea39ad237cb` was deleted through Gateway request [#18513](https://github.com/mojtaba-arvin/github-agent-gateway/issues/18513), preview [#52266611876](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266611876), queue [#52266652589](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266652589), and execution [#52266761359](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266761359). The mutation returned HTTP 204 and the exact-ref read-back returned 404.
- Both GH-005 results were `status: ok`, with exact expected-SHA guards, complete branch/open-issue/active-workflow inventories, and the configured `owner-branch-lifecycle-authorization:v1` standing policy for owner ID `6056661`. Each result ignored the one machine-state index Issue (#873), as intended. No open PR or active workflow depended on either ref.
- Both terminal branches had four changed paths against current main. The Gateway preserved the already-identical `docs/progress.md` blob and reported the unique discarded paths as `docs/integration/shared-contract-integration-queue.md`, `docs/specs/trust-and-safety.md`, and `feature_list.json`. The docs/spec and queue content was superseded by merged PRs #1140/#1141. The feature-ledger delta contained notes only; it was intentionally not merged, and no `passes` or `verified_by` acceptance field changed. No code or test implementation was lost.
- PRs #1138 and #1139 were closed unmerged; the useful documentation was reconciled in PR #1140 and the implementation in PR #1141. The old note that Gateway was unavailable is historical and superseded by the successful GH-005 executions above.

**Final lifecycle disposition:** after Gateway cleanup, the complete live branch inventory returned to protected `main` only. PR #1141's execution branch was auto-deleted by repository policy; both superseded documentation refs were explicitly deleted and read-back verified by Gateway. SUP-004 remains implementation-complete but not feature-accepted: `feature_list.json` is unchanged, `passes=false`, and `verified_by=null`.

---

## Live inventory update — 2026-12-17 (after customer mobile merge and empty-ref cleanup)

**Default branch:** `main` at `5e98db43cc335cd2b346f4f5d296b2aa9794f40e`.

**Complete live branch enumeration:** GitHub REST `branches?per_page=100&page=1` returned exactly 2 refs; page 2 returned 0. Current inventory: 2 refs total / 1 non-default:

- `main` — protected default branch at `5e98db43cc335cd2b346f4f5d296b2aa9794f40e`.
- `docs/issue-920-refresh-live-branch-inventory` — this documentation branch, carrying PR #921; preserve until the audit PR merges, then allow normal auto-delete.

**Complete open-PR enumeration:** GitHub REST `pulls?state=open&per_page=100` returned exactly one open PR: #921, the documentation-only audit. No product implementation PR remains open.

**Empty reservation cleanup:** Issue #911's empty branch reservation was deleted through Gateway GH-005 request [#7855](https://github.com/mojtaba-arvin/github-agent-gateway/issues/7855). The exact ref `heads/feature/issue-911-mobile-platform-runners` pointed at the same SHA as protected `main`, with zero unique commits, zero unique files, and no PR. Gateway verified the expected SHA and default-branch SHA, completed branch inventory, and returned `status: ok` in [execution run #50010551353](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/50010551353). No unique content was discarded. Issue #911 is now unbranched and remains open for future runner implementation.

**Completed merges and branch disposition:**

- PR #918 — Vite dev dependency update; merged as `861c71f138f298382a4e465b43ac0ffd5e401412`. Source branch `dependabot/npm_and_yarn/apps/admin/vite-6.4.6` was deleted after merge.
- PR #889 — customer Flutter implementation slice; merged as `5e98db43cc335cd2b346f4f5d296b2aa9794f40e`. Source branch `work/issue-338-execution` was deleted after merge.
- PR #892 — professional mobile workspace foundation; merged as `00c8ca0ff76c8b8d292c5a2d59f7a5045163aebc`. Source branch `feature/issue-339-professional-mobile-workspace` was deleted after merge.
- PR #916 — professional workspace accessibility; merged as `be5b780936e5d247569fb4c52fadf8a1651287d3`. Source branch `work/issue-912-professional-accessibility` was deleted after merge.

**Verification evidence:**

- Customer PR #889 exact head `2221043816b165c83430769f365630056278685c`: CI [#50007380828](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007380828), Security [#50007380959](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007380959), Work Item Guard [#50007380419](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007380419), Commit Identity [#50007380919](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007380919), and exact-head Android/iOS native codec tests [#50007696687](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007696687) passed.
- Post-merge main CI [#50007977278](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007977278) and Security [#50007977260](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007977260) passed on `5e98db43cc335cd2b346f4f5d296b2aa9794f40e`.
- Post-merge native workflow [#50007977346](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50007977346) passed customer Android and iOS codec tests. Together with professional exact-head run [#49779400276](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49779400276) and professional post-merge main-push run [#49779748136](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49779748136), this completed Issue #893; it is closed.
- Formatter follow-up #902 is closed after exact-head Flutter formatting, analysis and tests passed for the customer PR and professional PR #892.

**Remaining roadmap / issue disposition:**

- #338 and #339 remain open; the mobile implementation merges do not mark CLIENT-001, CLIENT-002 or PRO-003 accepted. No `feature_list.json` acceptance field was changed.
- #911 is unbranched and open for Android/iOS runner projects for both apps and device/simulator lifecycle evidence. Reserve a fresh branch only when implementation can start.
- #919 tracks Android debug and iOS simulator build verification in CI. It is explicitly labeled `needs-human` / `policy` because its required `.github/workflows/**` path is protected and needs a narrow maintainer-authorized Work Item Guard exception. Do not bypass the Guard.
- #908, #909 and #910 remain open for the localized service-area hierarchy, professional availability management and professional service-area management APIs. They remain coordinated through #232; do not allocate migrations or invent routes/identifiers independently.
- PR #921 is the documentation-only audit PR. After it merges and its branch auto-deletes, the expected inventory is only protected `main`.

**Branch-lifecycle conclusion:** all previous unique mobile and Dependabot branches were merged and auto-deleted. The empty #911 reservation was explicitly deleted through Gateway GH-005 without discarding unique content. The only remaining non-default ref is the documentation branch carrying PR #921. No unique product implementation branch remains unmerged.

---

## Live inventory update — 2026-12-16 (after current mobile branch refresh)

**Default branch:** `main` at `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`.

**Complete current branch enumeration:** 3 refs total / 2 non-default:

- `main` — default branch at `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`.
- `work/issue-338-execution` — active Draft PR #889, exact head `c2f5ba834488e5307b0dec736a785e1fb7620d99`, base `main` at `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`. CI [49736303742](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736303742) fails at Dart formatting; Repository verification, Security, Commit Identity, and Work Item Guard pass. Formatter artifact `16970207767` is exact-head and covers 12 customer Dart files. Customer Android and iOS no-device codec tests pass at this exact head in [49736648908](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736648908). Disposition: **PRESERVE_ACTIVE / REPAIR_THEN_REVIEW**.
- `feature/issue-339-professional-mobile-workspace` — active Draft PR #892, exact head `947e4e252c663a7c1987037112136ba9e21e4da7`, same base. CI [49736413333](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736413333) fails at Dart formatting; Repository verification, Security, Commit Identity, and Work Item Guard pass. Formatter artifact `16970837727` is exact-head and covers 4 professional Dart files. Professional Android and iOS no-device codec tests both pass at this exact head in [49736793420](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736793420). Disposition: **PRESERVE_ACTIVE / REPAIR_THEN_REVIEW**.

**Complete open-PR enumeration:** exactly #889 and #892. Both remain Draft because formatting is not yet applied and Flutter analysis/tests have not run. Their branches contain unique, active product work; neither is obsolete or eligible for deletion.

**Branch updates:** Gateway GH-020 requests #7042 and #7043 updated both PR heads to current `main` without force-push or ruleset bypass. Exact results: [#889](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49736212014) and [#892](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49736293456).

**Outstanding work:** #902 tracks applying the exact-head formatter artifacts (`16970207767`, `16970837727`) through an authorized branch-write path; this remains outstanding. #893 tracks native secure-store codec CI; customer Android/iOS and professional Android pass, professional iOS remains in progress, and main-branch post-merge path verification remains pending. Keep both mobile PRs open and Draft until all exact-head checks pass.

**Recent audit completion:** PR #904 merged at `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`; Issue #903 is completed. Issue #890 was closed as superseded by the newer #903/#904 audit. Historical branch snapshots below remain unchanged.

---

## Live inventory update — 2026-12-16 (after PRs #896/#897 merged)

**Default branch:** `main` at `7395c354fcab42ac21a39eb8b4bc07d38c23b798`.

**Complete live branch enumeration:** 3 refs total / 2 non-default. The GitHub branches endpoint returned exactly these refs:

- `main` — protected default branch, SHA `7395c354fcab42ac21a39eb8b4bc07d38c23b798`.
- `work/issue-338-execution` — active Draft PR #889, head `0b60ea75456cff2f27a1562eb197871fa83befc3`, base `main`. CI [49724810501](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49724810501) fails at Dart formatting (14 files); Security and Commit Identity pass. Formatter artifact `16965800796` is tracked for authorized application in #902. Disposition: PRESERVE / REPAIR_THEN_REVIEW.
- `feature/issue-339-professional-mobile-workspace` — active Draft PR #892, head `610eb3dcfd52f93a1fe42d835c8174b35d343fe0`, base `main`. CI [49725991319](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49725991319) fails at Dart formatting (4 files); Security and Commit Identity pass. Formatter artifact `16965319692` is tracked for authorized application in #902. Disposition: PRESERVE / REPAIR_THEN_REVIEW.

**Complete open-PR enumeration:** exactly #889 and #892. No other open PRs or non-default refs were returned.

**Completed branch cleanup:** PR #896 merged at `5c523064905f72080293f59eca4564f6c5588f29`; PR #897 merged at `84d33a7a2f84fbf9b94bde79210c3416ec3bd787`. Both merge commits are ancestors of current `main`; both source branches are absent from the live branch inventory. Issues #894 and #895 were closed as completed after their respective PRs merged.

**Outstanding work:** Issue #893 remains open for no-device native codec CI; its proposed `ci/issue-893-native-secure-store-tests` branch is not present and no implementation PR is open. Issue #902 tracks applying the exact-head formatter patches to #889/#892 through an authorized branch-write path. Do not bypass branch protection or modify required checks.

**Branch disposition:** Neither remaining non-default branch is obsolete. Both carry unique, active mobile implementation and open Draft PRs. No branch is eligible for deletion. Do not mark CLIENT-001, CLIENT-002 or PRO-003 accepted; `feature_list.json` remains authoritative.

---

## Live inventory update — 2026-12-16 (after #893 branch reservation and PR #897 open)

**Default branch:** `main` at `9e748ebc428f86c9aff8190f585a3eca88b71817`.

**Complete live branch enumeration:** page 1 returned 6 refs with cursor `Ng`; page 2 returned 0 refs and terminal cursor `null`. Current inventory: 6 refs total / 5 non-default:

- `main` — protected default branch at `9e748ebc428f86c9aff8190f585a3eca88b71817`.
- `work/issue-338-execution` — PR #889, Draft/open, head `52ce4688e1714c42251061a424c8e2e177d7761f`; exact-head CI [49707939015](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707939015) failed at the Flutter customer formatting gate (14 Dart files); Security and Commit Identity passed. Preserve unique customer-app work; disposition REPAIR_THEN_REVIEW.
- `feature/issue-339-professional-mobile-workspace` — PR #892, Draft/open, head `92a8e938a71caf1ba4f23b111a42cc10bb48fce6`; exact-head CI [49712659888](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712659888) failed at the Flutter professional formatting gate (11 Dart files); Security and Commit Identity passed. Preserve unique professional-app work; disposition REPAIR_THEN_REVIEW.
- `ci/issue-893-native-secure-store-tests` — Issue #893 reserved branch at base SHA `9e748ebc428f86c9aff8190f585a3eca88b71817`; no unique commit and no PR. The GitHub Connector write was rejected by the branch-protection rule requiring PR changes and 7 checks. Keep the reservation pending the authorized Gateway App path; do not bypass the ruleset. Disposition PRESERVE_PENDING_GATEWAY_WRITE.
- `docs/issue-894-refresh-branch-lifecycle-after-mobile-work` — PR #897, open/non-draft, head `7258c174c2436dc02f26641a597694eeaa74dc63`, based on current `main`. CI [49712516399](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712516399), Security [49712516382](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712516382), and Commit Identity [49712516552](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712516552) passed at this snapshot. Disposition PRESERVE_ACTIVE until docs PR merge and auto-delete.
- `ci/issue-895-dart-format-artifact` — PR #896, open/non-draft, head `d47fcc0e854a2326fa7426070cfa8ee2db69993a`, based on current `main`. CI [49712400837](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712400837), Security [49712400704](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712400704), and Commit Identity [49712400763](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712400763) passed. A merge attempt was rejected because the required `guard` check was still queued; no bypass used. Disposition PRESERVE_ACTIVE pending the required guard result and merge.

**Open-PR inventory:** complete repository PR search returned #889, #892, #896 and #897. PR #891 merged at the current `main` SHA; its `docs/issue-890-refresh-live-branch-audit` ref is absent. Issues #802/#803 are complete; the historical 235-ref inventory is not current.

**External execution dependency:** Gateway qualification request [#6897](https://github.com/mojtaba-arvin/github-agent-gateway/issues/6897) passed Preview but remains queued for Apply; its durable queue wake is tracked in Gateway bug [#6843](https://github.com/mojtaba-arvin/github-agent-gateway/issues/6843), with repair PR #6880. PR #6880's stale one-runner-topology tests have been updated; exact-head Repository policy run [49713723068](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49713723068) is queued. The Gateway App route is required for PR branch update, protected workflow-file creation and check-run inspection; no direct-main write or ruleset bypass is used.

**Product/contract follow-ups:** #339 client queue work is in Draft PR #892. Existing `GET /v1/professional/orders` still omits `assignment_id` and `offer_id` for pre-existing assignments (#343, coordinated through #232); service-area and availability list/update/deactivate endpoints remain absent (#9, coordinated through #232). Native POQ codec CI is tracked by #893. Formatting-patch diagnostics are tracked by #895.

**Acceptance ledger:** `feature_list.json` remains 95 feature records with zero accepted; no `passes` or `verified_by` fields changed.

---

## Historical snapshot — 2026-12-16 (after PR #891 merge; before #893 branch reservation and PR #897 open)

**Default branch:** `main` at `9e748ebc428f86c9aff8190f585a3eca88b71817`.

**Complete live branch enumeration:** page 1 returned 5 refs with cursor `NQ`; page 2 returned 0 refs and terminal cursor `null`. Current inventory: 5 refs total / 4 non-default:

- `main` — protected default branch at `9e748ebc428f86c9aff8190f585a3eca88b71817`.
- `work/issue-338-execution` — PR #889, Draft/open, head `52ce4688e1714c42251061a424c8e2e177d7761f`, base SHA `7825ac9bc1cb9c80195c7c263e08e32714158625`. Exact-head CI run [49707939015](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707939015) failed only at the Flutter customer formatting gate (14 Dart files reported); Repository Verification passed, Security [49707938971](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707938971) passed, and latest Commit Identity [49708247658](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49708247658) passed. Analysis and Flutter tests were not reached.
- `feature/issue-339-professional-mobile-workspace` — PR #892, Draft/open, head `a45677bd28adbc991a2c07648480fab229bc0694`, base SHA `7825ac9bc1cb9c80195c7c263e08e32714158625`. Exact-head CI run [49711368666](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49711368666) failed at the Flutter professional formatting gate (11 Dart files reported); Repository Verification passed, Security [49711368613](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49711368613) passed, and Commit Identity [49711583555](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49711583555) passed. Analysis and Flutter tests were not reached.
- `docs/issue-894-refresh-branch-lifecycle-after-mobile-work` — Issue #894 documentation branch, created from `main` at `9e748ebc428f86c9aff8190f585a3eca88b71817`; this PR will carry the present snapshot. Preserve until its documentation PR merges; normal post-merge auto-delete is expected.
- `ci/issue-895-dart-format-artifact` — PR #896, non-draft/open, head `d47fcc0e854a2326fa7426070cfa8ee2db69993a`, based on current `main` SHA `9e748ebc428f86c9aff8190f585a3eca88b71817`. Exact-head CI [49712400837](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712400837), Security [49712400704](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712400704), and Commit Identity [49712400763](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49712400763) were queued at this snapshot. The workflow is read-only and publishes a formatter patch artifact; it does not push or modify PR branches.

**Open-PR inventory:** complete repository PR search returned exactly #889, #892 and #896. PR #891 merged at the current `main` SHA; its `docs/issue-890-refresh-live-branch-audit` ref is absent from the complete branch enumeration. Issues #802/#803 are completed; the older 235-ref inventory is historical, not the current branch count.

**Dispositions:**

| Ref | Work | Disposition | Next action |
|---|---|---|---|
| `work/issue-338-execution` | #338 / PR #889 | REPAIR_THEN_REVIEW | Use the exact-head formatter artifact, apply the patch, rerun formatter, analysis, Flutter tests and required checks. Preserve unique customer-app work. |
| `feature/issue-339-professional-mobile-workspace` | #339 / PR #892 | REPAIR_THEN_REVIEW | Apply exact-head formatter output, rerun all Flutter checks, then resolve API/native-test dependencies before considering merge. Preserve unique professional-app work. |
| `docs/issue-894-refresh-branch-lifecycle-after-mobile-work` | #894 | PRESERVE_ACTIVE | Complete this audit/progress update, open its docs PR, merge after checks, allow auto-delete. |
| `ci/issue-895-dart-format-artifact` | #895 / PR #896 | PRESERVE_ACTIVE | Verify the read-only workflow PR; after merge, rerun #889/#892 CI and retrieve exact-head formatter patches. |
| `docs/issue-890-refresh-live-branch-audit` | #890 / PR #891 | MERGED_AND_AUTO_DELETED | Confirmed absent from the current branch enumeration. |

No non-default branch is a safe deletion candidate: all four current non-default refs are tied to active, unique work. No GH-005 deletion request is warranted. No force-push, direct-main write, or feature acceptance change occurred.

**Product/contract follow-ups:** #339 client queue work is in Draft PR #892. Existing `GET /v1/professional/orders` still omits `assignment_id` and `offer_id` for pre-existing assignments (#343, coordinated through #232); service-area and availability list/update/deactivate endpoints remain absent (#9, coordinated through #232). Native POQ codec CI is tracked by #893. Formatting-patch diagnostics are tracked by #895.

**Acceptance ledger:** `feature_list.json` contains 95 feature records; 0 have a true `passes` value or a `verified_by` value. This audit changed none of those fields.

---

## Live inventory follow-up — 2026-12-16 (after opening PR #891)

This follow-up supersedes the immediately preceding snapshot's open-PR count and PR #889 head SHA.

- Branch search remains complete: page 1 returned 3 refs with cursor `Mw`; page 2 returned 0 refs and terminal cursor `null`. The two non-default refs are `work/issue-338-execution` and `docs/issue-890-refresh-live-branch-audit`.
- Open PR inventory now contains 2 PRs:
  - PR #889: OPEN, Draft, mergeable; `work/issue-338-execution` at `52ce4688e1714c42251061a424c8e2e177d7761f` → `main` at `7825ac9bc1cb9c80195c7c263e08e32714158625`. Current exact-head workflows [49707939048](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707939048) (Commit Identity), [49707938971](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707938971) (Security), and [49707939015](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707939015) (CI) were pending at this read. Earlier head `faf216e` had a formatter failure; that historical result does not establish the status of `52ce468`.
  - PR #891: OPEN, non-draft, mergeable; `docs/issue-890-refresh-live-branch-audit` at `f280580e31c087ae3bd7a259ba7339b664851827` → `main` at `7825ac9bc1cb9c80195c7c263e08e32714158625`. Exact-head workflows [49707840814](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707840814) (Security), [49707840863](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707840863) (Commit Identity), and [49707840794](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707840794) (CI) were queued at this read.
- PR #889 received a documented regression fix: offline queue mutations are serialized so an order enqueued during a replay cannot be overwritten by the replay's stale snapshot; a regression test covers the in-flight enqueue case. The README remaining-work list was reconciled with the implemented nested/conditional questionnaire renderer.
- Dispositions remain unchanged: #338 is REPAIR_THEN_REVIEW; #890/#891 is PRESERVE_ACTIVE until the audit PR merges. No deletion, merge, force-push, or protected-main write occurred in this follow-up.
- Direct-ref and live-ruleset limitations remain as recorded in the preceding snapshot; no independent direct-ref or current ruleset result is claimed.

---

## Superseding live inventory — 2026-12-16 (Issue #890)

**Protected default branch:** `main` at `7825ac9bc1cb9c80195c7c263e08e32714158625` (PR #888 merge commit; also the current PR #889 base SHA and latest repository commit returned by GitHub commit search).

**Branch inventory:** the first branch-search page returned exactly 3 refs and cursor `Mw`; the follow-up page returned 0 refs and terminal cursor `null`. The current inventory is 3 refs total / 2 non-default:
- `main` — `7825ac9bc1cb9c80195c7c263e08e32714158625`.
- `work/issue-338-execution` — `faf216e19e837d295a6b4114e53f4f710de45628`, linked to Issue #338 and open Draft PR #889.
- `docs/issue-890-refresh-live-branch-audit` — `7825ac9bc1cb9c80195c7c263e08e32714158625`, linked to Issue #890; documentation work in progress, no PR yet.

**Open-PR inventory:** one open PR was returned: #889. Its base is `main` at `7825ac9bc1cb9c80195c7c263e08e32714158625`; head is `work/issue-338-execution` at `faf216e19e837d295a6b4114e53f4f710de45628`; state OPEN, Draft=true, mergeable=true. PR #890 does not yet exist.

**PR #888 / superseded PR #887:** PR #888 merged at `7825ac9bc1cb9c80195c7c263e08e32714158625`. PR #887 is closed unmerged/superseded. The GH-005 request in Gateway Issue #6798 reached terminal `status: ok` (Gateway run [49694763551](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49694763551)); it deleted exact ref `heads/ci/issue-886-add-flutter-verification` at expected SHA `01eb09ed5f7566e3ae528cbfcd18f9e7c0e5c5c0`, against default SHA `7825ac9bc1cb9c80195c7c263e08e32714158625`. The Gateway result reports `expected_sha_guard=true`, `atomic_sha_guard=false`, `branch_inventory_complete=true`, `active_workflow_inventory_complete=true`, `changed_paths_preserved=true`, and no archive tag. Current branch enumeration no longer contains that ref. Do not describe the non-atomic preflight guard as atomic.

**PR #889 exact-head checks:** current head `faf216e19e837d295a6b4114e53f4f710de45628`.
- Security run [49701577245](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49701577245): success.
- Commit Identity reruns [49707617756](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707617756) and [49701577518](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49701577518): success after applying the repository's existing `allow-automation-commits` label for the genuine GitHub App merge commit `faf216e`; no policy or validator was weakened.
- Repository Verification job in CI run [49701577348](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49701577348): success.
- Flutter customer verification in the same CI run: failure at `dart format --output=none --set-exit-if-changed .`; the formatter reported 14 Dart files would change. Dependency resolution succeeded. Analysis and Flutter tests did not run after the formatting gate failed. Production image, professional Flutter, Full Compose and PostgreSQL/browser jobs were skipped by path/eligibility conditions; they are not claimed as executed.
- Combined status API returned no legacy commit statuses; workflow conclusions above are the available check evidence.

**Branch dispositions:**

| Ref | Exact SHA | Linked work | Disposition | Evidence / next action |
|---|---|---|---|---|
| `work/issue-338-execution` | `faf216e19e837d295a6b4114e53f4f710de45628` | Issue #338 / Draft PR #889 | REPAIR_THEN_REVIEW | Wanted customer Flutter implementation; keep active. Format all 14 Dart files with the pinned Flutter 3.50.0 formatter, rerun exact-head CI, then finish the remaining accessibility/widget and native runner acceptance work. Do not merge while Flutter verification is red. |
| `docs/issue-890-refresh-live-branch-audit` | `7825ac9bc1cb9c80195c7c263e08e32714158625` | Issue #890 | PRESERVE_ACTIVE | This documentation branch owns this snapshot and the progress checkpoint. Complete the PR and merge after exact-head checks; allow normal post-merge auto-delete. |

**Inventory limitations:** the connected GitHub action set exposes paginated branch-name search and PR head metadata, but not an independent direct `GET /git/ref/heads/{ref}` read or a live ruleset-list action. Therefore the exact work-branch SHA is corroborated by PR #889 metadata and the machine-maintained pending-work index (#873), and the docs-branch SHA by that index; these are not represented as independent direct-ref reads. Gateway Issue #6798 recorded the target as unprotected and only `main` protected by the active ruleset at its execution time; a fresh ruleset inventory is not available in the connected action set. No destructive disposition is based on these missing direct-read capabilities.

**Disposition summary:** 2 non-default refs; 1 active implementation PR requiring formatting repair; 1 active documentation branch; 0 merge candidates; 0 terminal deletion candidates; 0 branch deletions in this audit cycle. No feature acceptance field, API/event/migration/OpenAPI contract, protected branch, ruleset, required check, or default-branch history was changed. No force-push or direct write to `main` occurred.

This snapshot supersedes older live-inventory counts above it; prior audit records remain historical evidence.

---

## Superseding live inventory — 2026-12-14 (post-PR #848)

**Protected main:** `6b582bcf6536dac6ca1bad4465728abd716ddcda`.
**Completeness:** one branch page returned exactly four refs; no second page. Independent direct-ref reads confirmed main and every non-default SHA. Open-PR inventory returned exactly two PRs (#266 and #276), both Draft. No in-progress workflow runs were found on the three non-default refs.

| Ref | Exact head SHA | Linked work | Disposition | Evidence and next action |
|---|---|---|---|---|
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Draft PR #266 / Issue #263 / gate #626 | PRESERVE_ACTIVE | 26 ahead / 989 behind; diverged; nine changed paths. Preserve until adopter-owned compatibility evidence is recorded in #626. Do not update, merge or activate. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | Draft PR #276 / Issue #275 / gate #626 | PRESERVE_ACTIVE | 11 ahead / 16 behind; diverged; three changed paths. Latest exact-head CI, Security and Commit Identity runs succeeded; external consumer evidence is still absent. Do not update, merge or activate. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | Issue #337 explicit reservation | PRESERVE_HISTORICAL_RESERVATION | 0 ahead / 987 behind; no changed paths. Explicit no-delete/no-rewrite/no-reuse reservation. The implementation already merged through PR #780 at `38bdbfebe63b5f3d43a280004fc6345c75b935cb`; retain this old empty reservation unchanged as required by the Issue branch contract. |

**Disposition summary:** 3 non-default refs; 2 active Draft PR heads gated by #626; 1 explicitly reserved empty ref; 0 merge candidates; 0 terminal deletion candidates; 0 deletions. The #314 source ref is absent after PRs #833/#839 and verified GH-005 request #5889; migration 068 is the current implementation and migration 036 was intentionally not replayed. PR #848 restored the canonical branch-lifecycle skill/playbook. No protected branch was rewritten, no branch was force-pushed, and no required check or feature acceptance state was changed.

This inventory supersedes earlier snapshots below. Historical counts and records are retained for audit chronology.

---

## Superseding live inventory after PR #833 — 2026-12-14 (Issue #834)

**Protected main:** `12f654f0ff105661b7a10600f57a002a1999addf` (PR #833).
**Inventory completeness:** branch search returned 5 refs on the first page with cursor `NQ`; the next page returned 0 refs and terminal cursor `null`. The current snapshot below includes the separately created Issue #834 documentation branch, so live inventory is 6 refs total / 5 non-default. Open-PR search returned exactly 2 open PRs (#266 and #276); no additional page was indicated.
**Issue #834 documentation branch:** `docs/issue-834-refresh-post-833-branch-audit` at base SHA `12f654f0ff105661b7a10600f57a002a1999addf`; active only for this audit PR.

| Ref | Exact head SHA | Linked work | Current disposition | Evidence / next safe action |
|---|---|---|---|---|
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Draft PR #266 / Issue #263 / gate #626 | PRESERVE_ACTIVE — external compatibility gate | 26 ahead / 979 behind main. Historical exact-head CI #46082586220, Security #46082586191 and Work Item Guard #46082586194 passed. Do not update, merge, or activate until adopter-owned evidence is recorded in #626. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | Issue #314 | PRESERVE_ACTIVE — unique source work; migration/dependency gated | 104 ahead / 952 behind main; 17 changed paths. Its migration `036_analytics_event_time_policy.sql` conflicts with the already-used mainline migration 036. Do not merge this stale branch wholesale or replay migration 036. PR #833 extracted only the module-private policy primitives into current main; port remaining work only after #232 allocates a fresh migration and #87/#297/#299/#301 prerequisites are satisfied. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | Explicit Issue #337 reservation | PRESERVE_HISTORICAL_RESERVATION | 0 ahead / 977 behind; no changed paths and no unique tree content. Issue #337 explicitly prohibits delete, rewrite, or reuse. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | Draft PR #276 / Issue #275 / gate #626 | PRESERVE_ACTIVE — external compatibility gate | 11 ahead / 6 behind main. Historical exact-head CI #49146863582, Security #49146863578 and Commit Identity #49146863533 passed. Do not update, merge, or activate until #626 is satisfied; avoid the scheduled rewrite path tracked by #825. |
| `docs/issue-834-refresh-post-833-branch-audit` | `12f654f0ff105661b7a10600f57a002a1999addf` | Issue #834 | PRESERVE_ACTIVE — audit PR in progress | Documentation-only branch created from current main; this PR updates this audit and docs/progress. Merge after exact-head checks pass; branch should auto-delete. |

### PR #833 merge evidence

- PR #833 merged by squash at `12f654f0ff105661b7a10600f57a002a1999addf`; exact PR head was `1a68ab5b54e91899f906c9f23bff439edaf0d94e`.
- Exact-head CI run [49262466255](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49262466255), Security/CodeQL/dependency review [49262466158](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49262466158), and Commit Identity [49262466126](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49262466126) all passed. No review threads remained; repository merge policy requires zero approving reviews.
- The PR head branch `feature/issue-314-event-time-policy-domain-20261214` was automatically deleted and no longer appears in the live branch inventory.
- Post-merge CI [49265539088](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49265539088) and Security [49265539106](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49265539106) were queued at the time of this snapshot; do not describe post-merge workflows as passed until terminal success is read back.
- Merge scope is only versioned order-funnel/provider-supply policy primitives, deterministic classification, database-clock watermark/period maturity and unit tests. No migration, projector, worker, API/OpenAPI, producer, production activation or feature acceptance changed.
- Current `feature_list.json` contains 95 records and 0 accepted (`passes=true`); the PR merge does not alter that acceptance state.

### Branch disposition summary

- No implementation branch met safe merge/delete criteria in this snapshot: #266/#276 remain externally gated; #314 retains unique source work and migration/dependency conflicts; #337 is explicitly reserved.
- The only completed lifecycle mutation in this cycle was merging PR #833; its head branch was automatically deleted and verified absent from the complete branch inventory.
- No direct write to protected main, force-push, archive tag, implementation-branch deletion, ruleset change, required-check bypass, or feature acceptance mutation occurred.

---

## Superseding live inventory — 2026-12-14 (Issue #831)

This snapshot is read from the live repository after main advanced beyond the previous #829 audit. It supersedes the older inventory counts below; prior deletion evidence remains historical and is not reinterpreted.

**Default branch:** `main` at `1af1262bdd2a4e4689f4b028fc5abd98079153de`.
**Inventory completeness:** branches endpoint returned 5 refs in its first 100-item page (terminal page); open-PR endpoint returned 2 records in its first 100-item page (terminal page). Direct `git/ref/heads` reads confirmed all four non-default refs at the exact SHAs below.
**Live inventory:** 5 refs total / 4 non-default; 2 open PRs (#266 and #276); 96 open issues at repository metadata read. No active workflow runs were returned for the inspected implementation heads; all returned runs were terminal.

| Ref | Exact head SHA | Linked work | Current disposition | Evidence / next safe action |
|---|---|---|---|---|
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Draft PR #266 / Issue #263 | PRESERVE_ACTIVE — externally gated | 26 commits ahead / 977 behind current main. Work Item Guard, Security and CI runs on the exact head are successful. Do not update, merge or activate until adopter-owned evidence in #626 is recorded. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | Draft PR #276 / Issue #275 | PRESERVE_ACTIVE — externally gated | 11 commits ahead / 4 behind current main. Commit Identity, Security and CI runs on the exact head are successful. #626 remains unsatisfied; do not merge or activate. Avoid scheduled history rewrites per #825. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | Issue #314 | PRESERVE_ACTIVE — dependency/migration gated | 104 commits ahead / 950 behind current main; unique implementation remains. Its proposed migration `036_analytics_event_time_policy.sql` collides with main's migration history, and #297/#299/#301 plus #87 semantics remain dependencies. Do not merge this stale branch; rebuild only after #232 allocates a fresh migration slot and prerequisites are satisfied. Existing old-head CI results are not current-main verification. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | Closed Issue #337 reservation | PRESERVE_ACTIVE — explicit empty reservation | 0 commits ahead / 975 behind; tree is identical to its merge base and contains no unique change. Issue #337 explicitly says preserve unchanged; do not delete, rewrite or reuse it. |

### PR and workflow reconciliation

- PR #266 is Draft and remains blocked by the adopter-owned external-consumer compatibility decision in #626. Exact-head Work Item Guard, Security and CI returned success; these checks do not replace adopter evidence.
- PR #276 is Draft and remains blocked by #626. Exact-head Commit Identity, Security and CI returned success; it is 4 commits behind current main. Do not use the scheduled branch-maintenance rebase/force-with-lease path tracked by #825.
- The current open-PR inventory contains only #266 and #276. No PR or branch is eligible for merge/deletion based on the current evidence. All four non-default refs have explicit preservation reasons; no branch was mutated in this audit.
- #232 remains the shared integration coordinator. Migration 067 was separately allocated for #804; migration 068+ is not yet allocated. #314 cannot safely claim a migration slot or proceed past its outstanding metric-family dependencies.

No direct write to protected main, force-push, archive tag, deletion, ruleset change, required-check bypass, or feature acceptance mutation occurred.

---

## Superseding live inventory and GH-005 cleanup — 2026-12-14 (Issue #829)

This section supersedes every older live-inventory count and branch-retention statement below. Historical audit tables remain historical evidence; they are not current instructions to preserve every ref.

**Protected main:** `333fcbf8271659d8f6ccb458fcd8280dc78d36cb` (PR #828).
**Before this documentation PR merges:** 6 refs including main / 5 non-default. The extra `docs/issue-829-reconcile-superseded-branch-audit` ref is an empty branch at exactly the main SHA and is used only for this documentation PR.
**After this documentation PR merges:** GitHub auto-deletes its head branch; expected final inventory is 5 refs including main / 4 non-default.
**Open PRs:** #266 and #276 only; both Draft and externally gated by #626.

### Exact GH-005 results — batch authorization #5385

All seven exact refs below were authorized by #5385 against main SHA `333fcbf8271659d8f6ccb458fcd8280dc78d36cb`. Each successful request reports complete branch, open-issue and active-workflow inventories, expected-SHA guard satisfied, and exact ref deletion. No archive tags were created; closed PR records remain as audit history.

| Exact ref | Expected SHA | Terminal Gateway request | Result / replacement |
|---|---|---|---|
| `chore/issue-562-pr-commit-identity-workflow` | `d6a13bde256a30a592b7088d1a1be459574dcc3c` | #5402 (retry after #5387 refused an open Issue reference) | Deleted, DISCARD; run [49209379513](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49209379513). Replaced by merged PR #621; closed PR history retained. |
| `chore/issue-562-pr-commit-identity-workflow-current-main` | `5320d47b30a6bb755e19194c98ede53db886b801` | #5388 | Deleted, DISCARD; run [49208075245](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49208075245). Replaced by merged PR #621. |
| `fix/issue-627-work-item-guard-execution` | `51fdd369dfdce7c73983c9b6a5854f7d0e620b1a` | #5389 | Deleted, DISCARD; run [49208309306](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49208309306). Replaced by merged PR #634. |
| `feature/issue-598-finance-rule-lifecycle-http-openapi-current-main-v2` | `d2f522015f66ca927e07fb111f14ebd77f8ac9e7` | #5390 | Deleted, DISCARD; run [49208508808](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49208508808). Replaced by merged PRs #637/#638; branch-only preview test exists on main. |
| `feature/issue-657-offline-sync-key-ring-rotation-current-main-v2` | `79d9d6b6a95c9b0e0971b24d1ffb62a495291121` | #5391 | Deleted, DISCARD; run [49208717495](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49208717495). Replaced by merged PRs #666/#676. |
| `fix/issue-804-price-menu-identity-guard` | `da12b59cc90dba74812aaa90167e4c7cb3840e7e` | #5415 (corrected #5392, which rejected DISCARD because no unique tree content remained) | Deleted, DELETE; run [49209789294](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49209789294). Four implementation files are identical to main after PR #817. |
| `fix/issue-812-port-menu-identity-guard` | `8d66f0a85f38d0d01083de8b26d1fde0956a215c` | #5419 (corrected #5393, which rejected DISCARD because no unique tree content remained) | Deleted, DELETE; run [49209974496](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49209974496). Four implementation files are identical to main after PR #817; PR #813 remains historical. |

The initial #5387 request for the old #562 branch failed closed because an open Issue still referenced the branch; after the coordinator reference was reconciled, retry #5402 succeeded. No force-push, direct main write, ruleset change or required-check change occurred.

### Separate deferred Align source retirement

Authorization #5405 covered `ci/issue-581-align-bootstrap-no-bot-commit` at SHA `fce0876521c68ea47208d090fc760a710633ee3c`. Gateway request #5406 deleted it with DISCARD; run [49209598601](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49209598601). Align remains deferred; closed PR #752 retains the proposal diff. No provider PASS/CONFLICT or credential validation is claimed.

### Final retained refs and dispositions

| Ref | SHA | Related work | Disposition |
|---|---|---|---|
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | PR #266 / Issue #263 / gate #626 | PRESERVE_ACTIVE. Draft; do not merge until adopter-owned compatibility evidence is recorded. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | PR #276 / Issue #275 / gate #626 | PRESERVE_ACTIVE. Draft; do not merge until adopter-owned compatibility evidence is recorded. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | Issue #314 | PRESERVE_ACTIVE pending a fresh #232 migration allocation and producer/metric-family prerequisites. The old migration-036 proposal conflicts with main; do not merge this stale snapshot. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | Issue #337 | PRESERVE_HISTORICAL_RESERVATION. Explicit no-delete/no-rewrite/no-reuse exception remains in force. |

Issue #825 remains open/needs-human for the protected Branch Maintenance workflow correction; no protected workflow was changed by this cleanup. Issue #626 remains open and blocks #266/#276. Issue #232 remains the shared migration/contract coordinator.

## Live branch lifecycle and cleanup — 2026-12-14 (second cleanup batch)

**Protected main:** 333fcbf8271659d8f6ccb458fcd8280dc78d36cb. This section supersedes earlier branch-retention inventories below.

**Policy:** the maintainer revoked blanket historical-branch retention in #802 through merged PR #828. Branch refs are retained only for active work, explicit current reservations, or an unmet evidence dependency. Closed PRs/issues remain the historical review record; do not keep stale refs solely to preserve history. The #337 empty reservation remains an explicit exception.

### Eight additional branch dispositions

All eight exact refs below were deleted through Gateway GH-005 after complete branch/open-Issue/active-workflow inventory and expected-SHA preflight. Every request used expected default-branch SHA 333fcbf8271659d8f6ccb458fcd8280dc78d36cb. No archive tags were created.

| Ref | Expected SHA | Replacement/evidence | Gateway request/run | Disposition |
|---|---|---|---|---|
| chore/issue-562-pr-commit-identity-workflow-current-main | 5320d47b30a6bb755e19194c98ede53db886b801 | Superseded by merged PR #621; closed PR #617 retains review history. | #5388 / run 49208075245 | DISCARD |
| fix/issue-627-work-item-guard-execution | 51fdd369dfdce7c73983c9b6a5854f7d0e620b1a | Superseded by merged PR #634; closed PR #632 retains review history. | #5389 / run 49208309306 | DISCARD |
| feature/issue-598-finance-rule-lifecycle-http-openapi-current-main-v2 | d2f522015f66ca927e07fb111f14ebd77f8ac9e7 | Effective-window work merged #637; HTTP/OpenAPI work merged #638; preview read-only coverage exists on main. | #5390 / run 49208508808 | DISCARD |
| feature/issue-657-offline-sync-key-ring-rotation-current-main-v2 | 79d9d6b6a95c9b0e0971b24d1ffb62a495291121 | Key-ring implementation merged #676; production configuration merged #666; main has later migration/API/deployment hardening. | #5391 / run 49208717495 | DISCARD |
| chore/issue-562-pr-commit-identity-workflow | d6a13bde256a30a592b7088d1a1be459574dcc3c | Superseded by merged PR #621; closed PR #609 retains review history. | #5402 / run 49209379513 | DISCARD |
| ci/issue-581-align-bootstrap-no-bot-commit | fce0876521c68ea47208d090fc760a710633ee3c | Align is deferred, not required CI; closed unmerged PR #752 retains the proposal diff. The actual reserved maintainer path completed in #757. | #5406 / run 49209598601 | DISCARD |
| fix/issue-804-price-menu-identity-guard | da12b59cc90dba74812aaa90167e4c7cb3840e7e | Four implementation files are byte-identical to main after merged PR #817; no unique tree content remained. | #5415 / run 49209789294 | DELETE |
| fix/issue-812-port-menu-identity-guard | 8d66f0a85f38d0d01083de8b26d1fde0956a215c | Four implementation files are byte-identical to main after merged PR #817; no unique tree content remained. | #5419 / run 49209974496 | DELETE |

### Gateway precondition corrections

- Initial request #5387 for the first #562 branch was rejected because open Issue #623 mentioned a longer, different v3 bootstrap branch whose name shared the same prefix. Issue #623 was updated to remove the ambiguous literal without changing its acceptance scope; retry #5402 succeeded.
- Initial requests #5392 and #5393 incorrectly used DISCARD for #804/#812. GH-005 correctly returned DISCARD_WITHOUT_UNIQUE_CONTENT. The authorization record #5385 was amended and replacement requests #5415/#5419 used DELETE; both succeeded with changed_paths_preserved=true and unique_content_discarded=false.
- The initial #712 request refusal and successful retry #5370 remain documented in the preceding section.
- The expected-SHA preflight is non-atomic because GitHub's delete-ref endpoint has no conditional SHA parameter; the maintainer acknowledged this limitation. Each request verified the expected SHA immediately before deletion and the Gateway result records the deleted ref and previous SHA.

### Current retained branch inventory

Live read-back after the eight deletions and while this documentation PR branch exists: **6 refs total (main + 5 non-default)**.

| Ref | SHA | Disposition |
|---|---|---|
| docs/issue-829-reconcile-superseded-branch-audit | 333fcbf8271659d8f6ccb458fcd8280dc78d36cb | Temporary documentation branch based on this main commit for PR #830; expected to auto-delete on merge. |
| feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events | 3c41223acf1c9fb886f04f4332ec73188f116b6d | Active Draft PR #266; keep until adopter-owned compatibility evidence in #626. |
| feature/issue-314-analytics-event-time-finality | 014af4915784334888b1ee1fcf4d260d7cdec041 | Active Issue #314; keep pending fresh migration allocation and metric-family dependencies #297/#299/#301. |
| feature/issue-337-order-approved-variations | efd320e45da6438eca91dae0ccd408324979f079 | Explicit empty reservation; do not delete, rewrite, or reuse. |
| fix/issue-275-migrate-cancellation-producers-to-canonical-tenant | a89d79b5123d10df9081cc844ce7585670ad201d | Active Draft PR #276; keep until adopter-owned compatibility evidence in #626. |
| main | 333fcbf8271659d8f6ccb458fcd8280dc78d36cb | Protected default branch. |

After PR #830 merges and its branch is automatically deleted, the expected final inventory is **5 refs total (main + 4 non-default)**. The only open implementation PRs are #266 and #276; both remain Draft and blocked by #626. No producer activation or external sink test is authorized. #314 remains a separate active workstream with migration 036 conflict and unresolved metric-family dependencies. #337 remains an explicit reservation.

Issues #734 and #750 remain open for their distinct remaining/future work, but neither has a live implementation branch. Align remains deferred. Issue #825 remains open/needs-human for the protected Branch Maintenance workflow correction. No implementation, migration, production configuration, feature acceptance field, protected workflow, ruleset or required check was changed by this cleanup.

## Live branch lifecycle and retention-policy reset — 2026-12-14

**Snapshot base:** protected main SHA 47b1f58dd22fc4aa4a543d80ebff6f0b61a585fc (after PR #826). The blanket historical-branch retention rule from #802 was explicitly revoked by the maintainer; this section supersedes earlier statements that all historical refs must remain.

- Gateway instance qualification: verified against public target mojtaba-arvin/ai-service-marketplace (repository ID 1463819374), Gateway App 6081322 / installation 189590100. GH-005 permission set was verified: Contents:write, Administration:read, Pull requests:read, Issues:read and Actions:read. Qualification result is recorded in Gateway Issue #5361 / run 49203653144.
- Before cleanup, the live inventory was 18 refs including main / 17 non-default; open PRs were #266 and #276. Both PR heads were matched to their exact refs and remain Draft.
- GH-005 successfully deleted feature/issue-719-public-growth-resolver-contract at exact SHA 8223b6aff5df4fd50ccac53c66c133000bf11352 through Gateway request #5364 / run 49204046594. Disposition was DISCARD under batch authorization #5362. The Gateway confirmed complete branch and open-Issue inventories, no active workflow dependency, and deletion of four superseded unique paths. No archive tag was created.
- GH-005 successfully deleted docs/align-ci-live-validation at exact SHA 1e5c80f5f44522e54ecd946480088bcb60d785c2 through Gateway request #5365 / run 49204259949. Disposition was DISCARD under batch authorization #5362. The Gateway confirmed complete branch and open-Issue inventories and deletion of the obsolete docs/architecture/align-ci.md path. No archive tag was created.
- The first GH-005 attempt for feature/issue-712-finance-invoice-persistence-current-main at SHA 781387845f061e69be419bd9d38689f42a28f578 was refused because open coordinator Issue #232 still referenced its historical branch identity (Gateway request #5363). The active coordinator body was updated to remove the obsolete branch/SHA identifiers while retaining the historical outcome and linking to this audit artifact. Retry #5370 then succeeded: the exact ref was deleted with DISCARD, and the Gateway confirmed five superseded unique paths were discarded (migration 059, invoice store, runner registration and associated PostgreSQL tests). No archive tag was created.
- GH-005 also deleted fix/issue-734-align-diagnostics-and-provider-tests at exact SHA 8632453485302a697c5b9ac655c980404cdce16a through request #5374 / run 49205110635. Issue #734 explicitly reserved no branch; the diagnostic/test snapshot was superseded by PR #743. The Gateway confirmed three discarded unique paths: scripts/align_ci.py, scripts/test_align_ci.py and scripts/verify.sh. Issue #734 remains open for its uncompleted selective decision-alignment scope, with no active branch reserved.
- GH-005 also deleted fix/issue-750-align-ci-diagnostics at exact SHA 05242db2692b902f9419f23f4aec75650bf2ba7c through request #5375 / run 49205110635. The diagnostic-only runner snapshot was superseded by PR #743/#754. The Gateway confirmed the unique scripts/align_ci.py path was discarded. Issue #750 remains open for adopter-owned provider credential validation and the protected workflow bootstrap governed by #581; no branch is reserved.
- Current retained active work: #266/#276 remain Draft and gated by adopter-owned compatibility evidence in #626; #314 remains active with migration 036/shared-path dependencies unresolved; #734 and #750 remain open Align work; the #581 branch remains a prerequisite for the protected Align workflow path; #825 remains open/needs-human for the protected Branch Maintenance workflow correction.
- Independent preservation exceptions remain: #337's explicit no-delete/no-rewrite/no-reuse reservation; branch-specific instructions on #562, #598, #627, #657, #804 and #812. These are not covered by the blanket #802 rule and were not deleted.
- No active PR was merged or closed, no feature acceptance flag changed, and no protected workflow/ruleset/required check was modified. The default branch was not rewritten. GitHub's expected-SHA preflight is non-atomic; this limitation is acknowledged in batch authorization #5362.
- After the five verified deletions and creation of the Issue #827 documentation branch, the live inventory is 14 refs including main / 13 non-default. All five deleted refs are absent from the complete live branch listing. Open PRs are #266, #276 and documentation PR #828. The Issue #827 branch is based on the exact protected-main SHA above.

## Live branch-lifecycle reconciliation after PR #822 — 2026-12-13

**Snapshot:** protected `main` at `c77dfaee187b7821f499a3b2e2925e02192dfdd4`, after squash-merging PR #822. This snapshot includes the new Issue #823 documentation-refresh branch at its initial base SHA; it excludes no live refs.

- Repository: `mojtaba-arvin/ai-service-marketplace`.
- Branch inventory: **19 refs including main / 18 non-default**. Branch page 1 returned 19 and page 2 returned 0. All listed refs resolve to the recorded exact SHAs.
- Open-PR inventory: **3 PRs**. Open-PR page 1 returned 3 and page 2 returned 0. #266 and #276 remain Draft; #824 is the active documentation-only audit PR.
- Active target Actions inventory at refresh: **0 runs** in queued/in-progress/waiting/pending/requested states. Main push CI and Security completed successfully. Scheduled Branch Maintenance run [49146831663](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49146831663) was cancelled through Gateway GH-002 after its first PR update; it is terminal `cancelled`.
- PR #822 merged by squash at `c77dfaee187b7821f499a3b2e2925e02192dfdd4` from exact head `c6e2f7263e2d5e43fd8f55343170d92aa362ee39`. Its source branch `docs/issue-232-post-067-reconciliation` is absent from the complete live branch listing after merge. The PR changed only `docs/integration/shared-contract-integration-queue.md`; `verify`, `detect`, `guard`, Commit Identity, dependency review and all three CodeQL contexts succeeded. PostgreSQL/browser integration, full Compose and production image jobs were correctly skipped for this documentation-only change.
- The active `protect main` ruleset (ID `27618467`) still requires PRs, resolved review threads, linear history, and exact `verify`, `detect`, CodeQL Go/Python/JavaScript, dependency-review and `guard` checks. It requires zero approvals and has no bypass actors. No required check was bypassed.
- PR #266 remains Draft at `3c41223acf1c9fb886f04f4332ec73188f116b6d`, 26 ahead / 973 behind current main. Its exact-head `guard` failed; older CI/CodeQL successes do not clear that failure. Preserve it because Issue #263 remains active, but do not merge or replay it while canonical event compatibility and the adopter-owned #626 gate remain unresolved.
- PR #276 remains Draft at `a89d79b5123d10df9081cc844ce7585670ad201d`, 11 ahead / 0 behind current main. Existing Branch Maintenance run #49146831663 rebased this branch from `f7a01b3b41a5d5aaa67c071d6221be1e87cf252e` using its configured `git rebase` / `--force-with-lease` path; this history rewrite was performed by the pre-existing workflow, not by this execution. Exact-head verify, PostgreSQL/browser integration, production image builds, Security/CodeQL, dependency review, Work Item Guard and Commit Identity all passed on `a89d79b`. PR remains Draft and blocked by adopter-owned evidence in #626; no external sink was contacted and no test event was sent.
- `feature_list.json` remains 95 entries / 0 accepted pass flags in the latest recorded acceptance snapshot. A documentation merge or green CI is not product-feature acceptance.
- Migration 067 remains merged exactly once for PRICE-004 through PR #817. Migration 068+ remains unallocated; #714 remains pending explicit #232 coordinator allocation.
- The existing Branch Maintenance automation rewrote PR #276 as recorded above; this execution did not push or rewrite any ref. The scheduled run was cancelled before it changed PR #266, whose head remains `3c41223acf1c9fb886f04f4332ec73188f116b6d`. Issue #825 now tracks the protected-workflow correction and is marked `needs-human`. PR #822's source branch was auto-deleted by GitHub after squash merge. All explicit historical-preservation instructions remain in force.

### Complete current non-default branch inventory

| Ref | Exact head SHA | Main comparison | Related work | Disposition |
|---|---|---:|---|---|
| `chore/issue-562-pr-commit-identity-workflow` | `d6a13bde256a30a592b7088d1a1be459574dcc3c` | 6 ahead / 646 behind | #575 / #562 | PRESERVE_HISTORICAL; original implementation history is explicitly retained; replacement landed through #621. |
| `chore/issue-562-pr-commit-identity-workflow-current-main` | `5320d47b30a6bb755e19194c98ede53db886b801` | 8 ahead / 637 behind | #609 / #562 | PRESERVE_HISTORICAL; Issue #562 says retain the old branch/PR unchanged. |
| `ci/issue-581-align-bootstrap-no-bot-commit` | `fce0876521c68ea47208d090fc760a710633ee3c` | 9 ahead / 48 behind | #752 / #581 | PRESERVE_HISTORICAL; Align bootstrap/provider gate is deferred and protected workflow work is not authorized for replay. |
| `docs/align-ci-live-validation` | `1e5c80f5f44522e54ecd946480088bcb60d785c2` | 1 ahead / 48 behind | #741 / #734 | PRESERVE_HISTORICAL; unique validation note retained for a future explicit Align decision. |
| `docs/issue-823-refresh-branch-lifecycle-after-pr822` | see PR #824 | audit branch | #823 / #824 | ACTIVE; this branch carries the audit itself, so its final SHA is tracked by PR #824 rather than frozen in its own inventory. |
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | 26 ahead / 973 behind | PR #266 / #263 / #626 | PRESERVE_ACTIVE; Draft, exact-head guard failure and external consumer compatibility gate. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | 104 ahead / 946 behind | #354 / #314 | PRESERVE_ACTIVE; issue remains open; migration 036 conflicts with current main and shared event/migration prerequisites are unresolved. Do not merge stale snapshot. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | 0 ahead / 971 behind | #337 | PRESERVE_HISTORICAL_RESERVATION; intentionally empty reservation; issue history explicitly prohibits deleting, rewriting, rebasing or reusing it. |
| `feature/issue-598-finance-rule-lifecycle-http-openapi-current-main-v2` | `d2f522015f66ca927e07fb111f14ebd77f8ac9e7` | 20 ahead / 547 behind | #636 / #598 | PRESERVE_HISTORICAL; v2 includes superseded shared HTTP/OpenAPI state and Issue #598 preserves its history. |
| `feature/issue-657-offline-sync-key-ring-rotation-current-main-v2` | `79d9d6b6a95c9b0e0971b24d1ffb62a495291121` | 34 ahead / 473 behind | #675 / #657 | PRESERVE_HISTORICAL; key-ring implementation is already represented by newer mainline files; historical branch retained by issue instruction. No live key rotation authorized. |
| `feature/issue-712-finance-invoice-persistence-current-main` | `781387845f061e69be419bd9d38689f42a28f578` | 36 ahead / 212 behind | #716 / #712 | PRESERVE_HISTORICAL; migration 059 was superseded by merged migration 060 / PR #724; do not replay stale migration. |
| `feature/issue-719-public-growth-resolver-contract` | `8223b6aff5df4fd50ccac53c66c133000bf11352` | 9 ahead / 212 behind | #722 / #719 | PRESERVE_HISTORICAL; current-main resolver work was superseded by merged PR #725; original history retained. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | 11 ahead / 0 behind | PR #276 / #275 / #626 | PRESERVE_ACTIVE; Draft; exact-head required checks passed after automated rebase, but adopter-owned compatibility evidence is still mandatory. |
| `fix/issue-627-work-item-guard-execution` | `51fdd369dfdce7c73983c9b6a5854f7d0e620b1a` | 7 ahead / 576 behind | #632 / #627 | PRESERVE_HISTORICAL; Issue #627 explicitly retains this old execution branch; later current-main path was merged via #634. |
| `fix/issue-734-align-diagnostics-and-provider-tests` | `8632453485302a697c5b9ac655c980404cdce16a` | 28 ahead / 48 behind | #743 / #734 | PRESERVE_HISTORICAL; provider gate is deferred; do not reintroduce without explicit product decision. |
| `fix/issue-750-align-ci-diagnostics` | `05242db2692b902f9419f23f4aec75650bf2ba7c` | 4 ahead / 48 behind | #754 / #750 | PRESERVE_HISTORICAL; diagnostic work remains a future candidate, not an active required gate. |
| `fix/issue-804-price-menu-identity-guard` | `da12b59cc90dba74812aaa90167e4c7cb3840e7e` | 15 ahead / 6 behind | closed PR #804 / #804 | PRESERVE_HISTORICAL; unique implementation was ported and merged via #817; old branch contains a rejected bot-authored update-branch commit and must not be rewritten. |
| `fix/issue-812-port-menu-identity-guard` | `8d66f0a85f38d0d01083de8b26d1fde0956a215c` | 5 ahead / 4 behind | closed PR #813 / #812 | PRESERVE_HISTORICAL; superseded by #817; implementation blobs are integrated and the historical branch/PR remains provenance. |

### Current blockers and next safe work

- #626 requires adopter-owned inventory for every configured sink, accountable owner, deployed consumer version/schema, and consumer-owned compatibility evidence or an approved versioned migration/rollback window. This cannot be manufactured by repository CI.
- #266 must remain Draft until its current-head guard and exact-head checks are repaired, and #626 is satisfied. Do not merge or activate it.
- #276 must remain Draft until #626 is satisfied, even though its internal exact-head checks passed after the automated rebase. The scheduled workflow's history-rewriting behavior is tracked in #825; do not repeat it manually.
- #314 requires a current-main implementation plan that resolves migration 036 collision, #232 shared-path allocation, canonical event provenance and metric-family dependencies before a clean PR can be proposed.
- #714 / Professional Academy persistence must not touch shared migrations, route/OpenAPI, grants or runner until #232 explicitly allocates those paths and identifiers.
- #753 invoice routes remain gated by #232 shared-path allocation and #503 adopter-approved tax/source-attribution evidence.
- #825 is a protected-path governance fix: do not modify `.github/workflows/branch-maintenance.yml` until the existing trusted maintainer-authorization mechanism grants the exact file scope.
- Historical branches with explicit preservation instructions are not cleanup candidates. No safe deletion is inferred from age, closure, behind counts or duplicate-looking code.

Older inventory sections below remain historical snapshots and are superseded only for the live counts/state above.

---

## Live branch-lifecycle reconciliation — 2026-12-13 (after PR #819)

**Snapshot:** Protected `main` at `2b36d1983a4262168110b12a88516ec93b0b9d03`, after PR #819's documentation refresh. This 18-ref snapshot was captured immediately before creating Issue #820's audit branch; `docs/issue-820-price004-post-merge-spec-audit` is intentionally excluded.

- Repository: `mojtaba-arvin/ai-service-marketplace`.
- Branch inventory: **18 refs including main / 17 non-default**. Page 1 returned 18 and page 2 returned 0; `GET /git/matching-refs/heads/` returned the same 18 refs and the exact ref/SHA sets match. The temporary Issue #820 audit branch was created after this snapshot and is intentionally excluded.
- Open-PR inventory: **2 PRs**, #266 and #276; page 1 returned 2 and page 2 returned 0. Both head refs resolve to their exact PR head SHAs. No PRICE-004 implementation PR remains open.
- Active target workflow inventory: **0 queued/in-progress/waiting/pending/requested Actions runs** after the #819 main CI and Security runs completed.
- Deterministic reconciliation using Bootstrap `reconcile_inventory(snapshot)` at `f14629e02d866a8e97cf2cae9d20b5e2ba41a0e0` and schema SHA `6107ad4381d524a09ff7fba6787b88aaf2e1da95`: `inventory_complete=true`; both open PR heads are `MATCHED`; 18 branch records reconciled.
- Main contains **67 SQL migrations (001–067)**. Migration 067 is present in main, registered exactly once in `apps/api/cmd/migrate/main.go`, and referenced exactly once by the PostgreSQL test fixture. Migration 067 remains exclusively allocated to PRICE-004 / #804 through coordinator #232 and merged PR #806; 068+ remains unallocated.
- `feature_list.json` remains **95 entries / 0 accepted pass flags**. Merge and CI evidence do not establish product-feature acceptance.
- PR #816 merged the CI capability at `98d5c4d84bf533f80fa7711bd86e910eb98bc54d`. The workflow now has `workflow_dispatch.verify_full`, Gateway request-ID correlation, the dedicated `make verify-full` job, automatic path selection for migration/Compose/verification/CI inputs, and aggregate `verify` enforcement.
- PR #817 merged by squash at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`, from exact head `8608d2916dcccdf04c1bcfca7553ca18f59cef76`. Its diff was exactly four implementation files; its source branch `fix/issue-812-port-menu-identity-guard-current-main` was auto-deleted after merge and exact-ref lookup returned 404.
- PR #819 merged by squash at `2b36d1983a4262168110b12a88516ec93b0b9d03`, from exact head `db17314d135b5be48af5fe18697fefc7ba93f048`. It changed only `docs/branch-lifecycle-audit.md` and `docs/progress.md`; source branch `docs/issue-818-price004-merge-audit` was auto-deleted and exact-ref lookup returned 404.
- PR #817 exact-head PR CI [#49137434420](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49137434420) passed. Gateway-dispatched `workflow_dispatch.verify_full=true` [#49137702777](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49137702777) passed on the exact head, including full Compose verification, repository verification, PostgreSQL/browser/backup-restore E2E, production image builds and aggregate `verify`.
- Post-merge main CI [#49138109325](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138109325) and Security [#49138109310](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138109310) both passed. The main CI included `make verify-full`, repository verification, PostgreSQL/browser integration and production image builds; Security passed CodeQL Go, Python and JavaScript/TypeScript.
- PR #813 is closed unmerged as superseded by #817. Its branch `fix/issue-812-port-menu-identity-guard` remains intentionally preserved at `8d66f0a85f38d0d01083de8b26d1fde0956a215c`. It is 5 commits ahead / 2 behind current main; its tree differs from current main only in the two documentation files later changed by #819, while all four implementation blobs are byte-identical to the merged #817 blobs. No force-push, rebase or history rewrite was used.
- PR #816's source branch `ci/issue-581-maintainer-authorized-workflow-change-path` was auto-deleted after merge; PR #817's implementation branch and PR #819's audit branch were likewise auto-deleted. The original #813 and #804 branches remain preserved as historical evidence; no GH-005 deletion request was made for those refs.

### Open PRs

| PR | Head SHA | Relation to current main | State and disposition |
|---|---|---|---|
| #266 — scheduled-order canonical events | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | 26 ahead / 970 behind | Draft; Work Item Guard failed on exact head. PRESERVE_ACTIVE. #626 adopter-owned compatibility evidence is absent; do not replay, merge or activate. |
| #276 — cancellation canonical events | `f7a01b3b41a5d5aaa67c071d6221be1e87cf252e` | 14 ahead / 4 behind | Draft; exact-head CI/Security/CodeQL/DB-browser integration and Commit Identity passed. PRESERVE_ACTIVE; #626 remains a hard merge/activation gate. No external sink was contacted. |

### PRICE-004 branch dispositions

| PR / branch | Exact head | Disposition |
|---|---|---|
| #817 / `fix/issue-812-port-menu-identity-guard-current-main` | `8608d2916dcccdf04c1bcfca7553ca18f59cef76` | MERGED by squash into main at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`; source branch absent after merge. |
| #813 / `fix/issue-812-port-menu-identity-guard` | `8d66f0a85f38d0d01083de8b26d1fde0956a215c` | CLOSED_UNMERGED / PRESERVE_HISTORICAL. Tree equals main; identical feature blobs are integrated by #817. Retain the original branch/PR record as evidence; no force-push or deletion. |
| #804 / `fix/issue-804-price-menu-identity-guard` | `da12b59cc90dba74812aaa90167e4c7cb3840e7e` | CLOSED_UNMERGED / PRESERVE_HISTORICAL. Earlier Gateway-authored merge commit failed Commit Identity; the original branch/history remains untouched. |

Older inventory and disposition sections below are historical snapshots. This live snapshot supersedes their open-PR counts, main SHA, migration count and PRICE-004 status.

## Terminal refs deleted or superseded

Seven Gateway GH-005 deletions used exact expected-SHA guards and post-operation exact-ref 404 read-backs. Gateway reports `expected_sha_guard=true` and `atomic_sha_guard=false`; the guard is not atomic. Five merged PR source branches (#809, #811, #816, #817 and #819) were separately auto-deleted by GitHub after squash merges.

| Terminal ref | Exact head SHA | Outcome and evidence |
|---|---|---|
| `docs/issue-798-reconcile-pricing-and-branch-lifecycle-20261212` | `4e7190b912ad183357c0ae879af6136fc633d30a` | PR #798 explicitly withdrawn; only unique path was the withdrawn `feature_list.json` note edit. Gateway [#4919](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4919). |
| `test/issue-612-responsive-workspace-loading-mobile-verification` | `0821d38bf623e82500aacecd6af8f599602e3b74` | PR #613 superseded by merged PR #622. Gateway [#4922](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4922). |
| `test/issue-612-responsive-workspace-loading-mobile-verification-current-main-v2` | `5eaf920a83a276695fff7543d65063752ba66665` | PR #618 carried the same patch as merged PR #622. Gateway [#4924](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4924). |
| `test/issue-612-responsive-workspace-loading-mobile-verification-current-main-v3` | `8b70b153d143fb3098331ebe405584aed3a6d963` | PR #620 carried the same patch as merged PR #622. Gateway [#4926](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4926). |
| `ci/issue-734-selective-align-checks-rerun` | `0ee9e3f8e224c2560f64d1fced3378830d110843` | PR #738's patch matched merged PR #739. Gateway [#4927](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4927). |
| `feature/issue-386-operator-audit-read-permission-linear-20261130` | `f10c5ff7bf588654051ee91ac9b384d87c3bb2de` | PR #466 code patches matched merged PR #531; migration/OpenAPI follow-through merged in #605. Gateway [#4928](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4928). |
| `feature/issue-807-offline-sync-key-ring-current-main` | `fc47b705c82adc0876146be1f3450e00edbce446` | Temporary ref had no unique commits or tree paths; closed Issue #807 after comparison showed implementation already on main. Gateway GH-005 [#5047](https://github.com/mojtaba-arvin/github-agent-gateway/issues/5047); `ahead_by=0`, `behind_by=0`, `changed_path_count=0`; exact-ref read-back 404. |
| `docs/issue-808-branch-lifecycle-post-merge-refresh` | `945bf1b991b41a934113a5d8b091ddb398055ea6` | PR #809 merged by squash at `599e3f055ed1c89f30fdc7db52ffbe900274e1d1`; GitHub auto-deleted the source branch and exact-ref read-back returned 404. [PR #809](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/809); Issue #808 closed. |
| `docs/issue-810-branch-lifecycle-after-pr809-merge` | `7b06e6e77597f99b15db2e3bcfde2c175d929c45` | PR #811 merged by squash at `0bc77fea529d6d058c7a18f06ff9fa8549908b3f`; GitHub auto-deleted the source branch and exact-ref read-back returned 404. [PR #811](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/811); Issue #810 closed. |
| `ci/issue-581-maintainer-authorized-workflow-change-path` | `3a8fab0af70716a0080ff09ab0c42aaba0ee49dc` | PR #816 merged by squash at `98d5c4d84bf533f80fa7711bd86e910eb98bc54d`; GitHub auto-deleted the source branch and exact-ref read-back returned 404. |
| `fix/issue-812-port-menu-identity-guard-current-main` | `8608d2916dcccdf04c1bcfca7553ca18f59cef76` | PR #817 merged by squash at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`; GitHub auto-deleted the source branch and exact-ref read-back returned 404. |
| `docs/issue-818-price004-merge-audit` | `db17314d135b5be48af5fe18697fefc7ba93f048` | PR #819 merged by squash at `2b36d1983a4262168110b12a88516ec93b0b9d03`; GitHub auto-deleted the source branch and exact-ref read-back returned 404. |

### Remaining non-default branches

| Ref | Exact head SHA at snapshot | Related PR / Issue | Disposition, reason and action |
|---|---|---|---|
| `chore/issue-562-pr-commit-identity-workflow` | `d6a13bde256a30a592b7088d1a1be459574dcc3c` | PR #575; Issue #562 | PRESERVE_HISTORICAL. Issue #562 explicitly preserves the original six-commit history; replacement implementation merged in #621. |
| `chore/issue-562-pr-commit-identity-workflow-current-main` | `5320d47b30a6bb755e19194c98ede53db886b801` | PR #609; Issue #562 | PRESERVE_HISTORICAL. Issue #562 explicitly says the old branch/PR #609 remain untouched; final implementation merged in #621. |
| `ci/issue-581-align-bootstrap-no-bot-commit` | `fce0876521c68ea47208d090fc760a710633ee3c` | PR #752; Issue #581 | PRESERVE_HISTORICAL. Unique Align CLI/runner work is not required CI after #757; Align remains deferred pending a new product decision. |
| `docs/align-ci-live-validation` | `1e5c80f5f44522e54ecd946480088bcb60d785c2` | PR #741; Issue #734 | PRESERVE_HISTORICAL. Unique validation documentation remains useful for a deferred provider-gate reintroduction; no provider PASS is claimed. |
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | PR #266; Issues #263/#626 | PRESERVE_ACTIVE. Draft, 26 ahead / 970 behind, mergeable=false, Guard failure. External consumer evidence #626 is a hard gate; no replay/merge/activation. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | PR #354; Issue #314 | PRESERVE_ACTIVE. Issue remains open; migration 036 conflicts with main. Wait for #232 migration allocation and #87 canonical event/provenance prerequisites; do not merge stale branch. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | Issue #337; no PR | PRESERVE_HISTORICAL. Explicit empty reservation; prior accidental deletion was restored by GH-003 to this exact SHA. Never delete, rewrite, rebase or reuse. |
| `feature/issue-598-finance-rule-lifecycle-http-openapi-current-main-v2` | `d2f522015f66ca927e07fb111f14ebd77f8ac9e7` | PR #636; Issue #598 | PRESERVE_HISTORICAL. V2 branch/history is explicitly retained; its migration/HTTP work was superseded and is not safe to merge as a stale snapshot. |
| `feature/issue-657-offline-sync-key-ring-rotation-current-main-v2` | `79d9d6b6a95c9b0e0971b24d1ffb62a495291121` | PR #675; Issue #657 | PRESERVE_HISTORICAL. File-level comparison shows `offline_sync_keys.go`, `offline_sync_reencrypt.go`, the rotation command and key tests are byte-identical on main. Main's migration 051 is stricter and its API/runner/Compose/validator/runbook are newer. No missing implementation, no port and no migration 068; retain the historical branch exactly as #657 requires. |
| `feature/issue-712-finance-invoice-persistence-current-main` | `781387845f061e69be419bd9d38689f42a28f578` | PR #716; Issue #712 | PRESERVE_HISTORICAL. Migration 059 was superseded by migration 060 in #724; issue preserves original branch/history. |
| `feature/issue-719-public-growth-resolver-contract` | `8223b6aff5df4fd50ccac53c66c133000bf11352` | PR #722; Issue #719 | PRESERVE_HISTORICAL. Issue preserves original branch/commits; current-main resolver work was superseded by merged PR #725. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `f7a01b3b41a5d5aaa67c071d6221be1e87cf252e` | PR #276; Issues #275/#626 | PRESERVE_ACTIVE. Draft, 14 ahead / 4 behind current main. Exact-head CI/Security/Guard/DB integration passed; #626 blocks merge/activation. |
| `fix/issue-627-work-item-guard-execution` | `51fdd369dfdce7c73983c9b6a5854f7d0e620b1a` | PR #632; Issue #627 | PRESERVE_HISTORICAL. Issue explicitly preserves this historical branch unchanged; later current-main path merged via #634. |
| `fix/issue-734-align-diagnostics-and-provider-tests` | `8632453485302a697c5b9ac655c980404cdce16a` | PR #743; Issues #734/#750 | PRESERVE_HISTORICAL. Unique runner/provider tests are not merged; Align is deferred and requires an explicit product decision before reintroduction. |
| `fix/issue-750-align-ci-diagnostics` | `05242db2692b902f9419f23f4aec75650bf2ba7c` | PR #754; Issue #750 | PRESERVE_HISTORICAL. Distinct diagnostic categorization is not in main; keep as a future candidate, not an active required CI gate. |
| `fix/issue-804-price-menu-identity-guard` | `da12b59cc90dba74812aaa90167e4c7cb3840e7e` | Closed PR #804; parent Issue #804 | PRESERVE_HISTORICAL. Gateway GH-020 #5074 added a bot-authored merge commit rejected by Commit Identity ([run](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49126885007)). Do not rewrite/force-push or delete; the unique implementation was ported to child Issue #812 / PR #813. |
| `fix/issue-812-port-menu-identity-guard` | `8d66f0a85f38d0d01083de8b26d1fde0956a215c` | Closed PR #813; child Issue #812; parent #804 | PRESERVE_HISTORICAL. Closed unmerged as superseded by #817; 5 ahead / 2 behind current main. Its four implementation blobs are byte-identical to main; the only tree differences are the two docs files merged by #819. Retain the branch as provenance; no deletion or rewrite. |

### Remaining blockers and safety

- #266 and #276 remain blocked by missing adopter-owned external compatibility evidence in #626. Internal analytics, local HTTPPublisher fixtures, and `events.example.test` do not satisfy that gate. #266 is 26 ahead / 970 behind with Guard failure; #276 is 14 ahead / 4 behind and its internal checks pass, but #626 remains a hard merge/activation gate.
- PRICE-004 identity integrity is implemented on main through PR #817. PR #804 and PR #813 remain closed unmerged historical records; child Issue #812 is closed. The original #813 branch is preserved because its commit history documents the superseded attempt.
- `make verify-full` is now exposed through `workflow_dispatch.verify_full` and Gateway correlation input `gateway_request_id`. The full gate passed on the exact PR #817 head through automatic CI and Gateway GH-001, and post-merge main CI passed.
- Migration 067 is on main, registered exactly once in the runner and once in the PostgreSQL fixture; it remains exclusively allocated to #804 by #232 / PR #806. Migration 068+ remains unallocated.
- Issue #340 remains open for separate maintainer product acceptance. `feature_list.json` remains 95 entries / 0 accepted pass flags; no billing/PSP/ledger operation or production activation is implied by the merge.
- PR #819 refreshed progress and branch-lifecycle evidence and merged at `2b36d1983a4262168110b12a88516ec93b0b9d03`; its source branch was auto-deleted.
- #657's old branch is a preserved historical snapshot, not an integration candidate. Current main already contains the key-ring/re-encryption implementation and a stricter migration 051.
- PR #809, #811, #816, #817 and #819 source branches were auto-deleted after squash merges; exact-ref read-backs returned 404. No protected default-branch rewrite, direct write to main, force-push, required-check bypass, CI weakening, feature acceptance mutation, migration renumbering, or production event/key operation occurred.
- All seven Gateway GH-005 deletions were guarded but non-atomic (`atomic_sha_guard=false`) and followed by authoritative exact-ref 404 read-backs. Five merged PR source branches were separately auto-deleted by GitHub.
---

# Branch Lifecycle Audit

**Status:** In progress — inventory and reconciliation are complete for this snapshot; full disposition review of the PR-associated historical branches is not complete.

**Snapshot date:** 2026-12-12  
**Default branch:** `main`  
**Default-branch SHA:** `d4116a38a468b999c09c81eb1a01d868e9309184`  
**Tracking issue:** #802

## Inventory and reconciliation

The snapshot was collected independently from the repository branch inventory, Git refs, and the complete pull-request inventory.

| Observation | Result |
|---|---:|
| Branch refs | 235 (234 non-default) |
| Direct Git refs | 235 |
| PR records | 611 across 7 pages (100 + 100 + 100 + 100 + 100 + 100 + 11) |
| Distinct PR head refs | 586 |
| Current branch refs with at least one PR-head association | 218 |
| Current branch refs without a PR-head association | 17 (16 non-default) |
| Open PRs | 3 |

All PR head repositories in this snapshot are `mojtaba-arvin/ai-service-marketplace`. The Git refs endpoint returned the same 235 refs as the paginated branch inventory.

### PR-head reconciliation

These counts are per PR record, not per unique branch. Several PRs share a head branch.

| Result | PR records | Meaning |
|---|---:|---|
| `MATCHED` | 215 | Direct ref SHA matches the PR head SHA and the branch inventory. Includes 3 open PRs and 212 closed, unmerged PR records. |
| `UNRESOLVED / REF_ABSENT` | 385 | No current head ref exists. This includes 251 merged PR records and 134 closed, unmerged PR records. There is no current branch ref to delete. |
| `STALE` | 11 | A current branch ref exists, but its SHA differs from an associated PR's recorded head SHA. Nine are closed/unmerged PR records; two are closed/merged PR records. |

A closed PR is not, by itself, deletion evidence. The 212 matched closed/unmerged PR records still require issue-level and tree-level disposition review. The 134 closed/unmerged PR records with absent refs have no current ref to delete. The 251 merged PR records with absent refs are already cleaned up.

## Current open PRs

Exact head refs were read back independently. The #803 row records the branch head immediately before this audit-doc refresh; this commit advances that branch.

| PR | Head branch | Head SHA | Base SHA | State |
|---|---|---|---|---|
| #266 | `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | `1e844de40c53b585eeb8c67c7bb76fb51c007f37` | Draft; dirty; preserve pending adopter-owned #626 evidence and branch repair. |
| #276 | `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `5e788e1c06e57345c664177e99e5f04a17e55f12` | `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf` | Draft; base is behind current main `d4116a38a468b999c09c81eb1a01d868e9309184`; preserve pending #626 evidence. |
| #803 | `docs/issue-802-complete-branch-lifecycle-audit-current-main` | `8ada9ef318417bb74bacadc15e6de2a5392e7524` (pre-this-report-update) | `d4116a38a468b999c09c81eb1a01d868e9309184` | Draft; GH-020 base update completed; this report refresh advances the branch; full disposition review remains. |

PR #800 (shared integration queue refresh) merged at `72b628158623d6886966de1b2e77294cdf5d1f4f`. Its required checks passed, and its head branch was deleted after merge. The merged queue records migration 066 exclusively for #340; migration 067+ remains unallocated.

PR #801 merged at main SHA `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf` from exact head `1062bbe8f46610217ee36fac5aa7059ad9fb5c92`. Exact-head CI run `48998925307`, Security run `48998925314`, Work Item Guard run `48998922663`, Commit Identity runs `48999141449` / `48999044879` / `48998925286`, and post-merge CI/Security runs `49000061197` / `48999479503` passed. The direct active/paused subscription INSERT regression and cross-tenant test are present in the merged PostgreSQL suite. Issue #340 remains open for separate maintainer acceptance; `feature_list.json` still has zero accepted pass flags and PRICE-004 remains unaccepted. The post-merge identity gap is now tracked in Issue #804. PR #805 merged a documentation-only PRICE-004 specification update at main SHA `d4116a38a468b999c09c81eb1a01d868e9309184`; it records immutable `category_id` / `service_code` after either `service_price_versions` or `service_packages` references a menu, plus the PostgreSQL locking/concurrency test contract. Migration 067 has been requested exclusively through #232 comments #7655993371 and #7656013440 but remains unallocated. No migration or runner changes are permitted before coordinator approval.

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

These are the 11 PR records across 9 current branch refs where the current branch ref SHA differs from the PR's recorded head SHA. They require explicit branch/issue reconciliation; none is currently authorized for deletion solely from this observation.

| PR | Branch | PR head SHA | Current ref SHA | PR result / disposition |
|---|---|---|---|---|
| #742 | `docs/issue-734-align-ci-live-validation` | `9837651ad2e6d4b133674a55562235a318d52f29` | `23418f3a9c3477b54bfc888cddee4244f1e762f5` | Closed/unmerged; Issue #734 is deferred and has no active branch reservation. Preserve historical docs/test work. |
| #680 | `fix/issue-654-recover-permission-manager-bootstrap` | `0f7db63a8e0fde0fa36bfd0e965bd70d2b5862ba` | `220fb5393946aaba6b5699e79ed5f5ac9e09d2ac` | PR #680 merged; current ref is the later head used by PR #682. Preserve pending full #654 code-level disposition. |
| #625 | `feature/issue-308-finance-case-workflows-current-main-v2` | `857ee3013132c434ae4dc408a4c6e1c9ef516e6b` | `71fa76c2c44df75a3bd11b5cb4ddfdeeee0c1b76` | Closed/unmerged; Issue #308 explicitly retains v2 branch/history. Original v2 head is archived; the branch remains preserved. |
| #629 | `feature/issue-308-finance-case-workflows-current-main-v2` | `e72fb05e3b2f90ade788bdec6db3ea996e2c2c9b` | `71fa76c2c44df75a3bd11b5cb4ddfdeeee0c1b76` | Closed/unmerged; duplicate v2 PR head; Issue #308 explicitly retains branch/history. Preserve. |
| #630 | `feature/issue-308-finance-case-workflows-current-main-v2` | `e72fb05e3b2f90ade788bdec6db3ea996e2c2c9b` | `71fa76c2c44df75a3bd11b5cb4ddfdeeee0c1b76` | Closed/unmerged; handler/workflow branch; deletion request was cancelled because Issue #308 explicitly retains v2 branch/history. Preserve. |
| #531 | `feature/issue-386-operator-audit-read-permission-current-main-v3` | `37b212be9980fe6210309d037c99686cd382a1fe` | `8b72d655c8c562cfd6817362e9cca3c20b436cc8` | PR #531 merged; Issue #386 identifies current-main-v3 as a historical recovery ref. Preserve. |
| #509 | `feature/issue-342-professional-crm-business-reporting-after-playbook-merge` | `ee20016cc7815f4bf7381fcbc4277fc9ea6fa761` | `dc7e355aaafe2dcf5a54636967ded92289a235fe` | Closed/unmerged; Issue #342 is open and reserves a separate current-main-v2 branch. Preserve this older alias. |
| #387 | `feature/issue-386-operator-audit-read-permission` | `cfd1d0d3d27a5a030010bd01db7a980fae50c956` | `30a6dfd2535fca4d18e406a4f02fe686c727b62a` | Closed/unmerged; superseded by merged PR #531. Preserve historical source. |
| #328 | `test/issue-57-marketplace-release-verification` | `25fad3e00f98cc01688f1f2d382e29786edc47fb` | `cc99e5009b147e6dc19bfc7323ee94bee32eb777` | Closed/unmerged; OTP regression/release evidence was carried into merged PR #586. Issue #57 remains open for adopter-side evidence. Preserve historical snapshot. |
| #304 | `feature/issue-232-integrate-cross-module-contracts` | `7ea1f09bf9584431c6312195f96494d18e37037f` | `ac0fc2e9014d042fe84212298d8b9752486e8052` | Closed/unmerged; Issue #232 remains open with a separate coordinator reservation. Preserve historical integration branch. |
| #264 | `docs/issue-259-prevent-command-wide-false-blockers` | `47c1a13c8de3a460a720d44a7acd07b058cba222` | `133777d504c283ce4ca59a1cce79cf6b50c9803b` | Closed/unmerged; branch advanced after PR closure. Preserve until its full issue/PR history is reconciled. |

## Verified branch dispositions — 2026-12-12

Retired only after an annotated archive tag was created and independently read back to the exact original head, the working ref was reconciled to the then-current `main` with a non-force two-parent merge commit, and Gateway GH-005 confirmed tree equality and exact-SHA deletion:

- **Issue #731 / PR #745:** `feature/issue-731-growth-editorial-queue-http-current-main`; original head `c267ea550d80fdb62617614ee7a5c582c55ed88c`; tag `archive/issue-731-growth-editorial-queue-http-c267ea5`; reconciled head `b168c0ecf039b5ba7c06c0305893c230244fbc3b`; GH-005 request #4353 succeeded; direct ref read-back returned 404. Replacement PR #758 is merged.
- **Issue #641 / PR #651:** `feature/issue-641-support-agent-action-grants`; original head `a4aa7337bf792bf8c499634da2c4bce8b5d1d37c`; tag `archive/issue-641-support-agent-action-grants-a4aa733`; reconciled head `95c8ef2990840865be1a52832ef46b1552a444e5`; GH-005 request #4355 succeeded; direct ref read-back returned 404. Replacement PR #655 is merged.
- **Issue #619 / PR #701 v1:** `feat/issue-619-explicit-non-cash-entitlement-expiry-current-main`; original head `bd9ea0e046d3323e24456e912c0a90ad078538e5`; tag `archive/issue-619-entitlement-expiry-v1-bd9ea0e`; reconciled head `deb498f5d99d21390c6a1f9d7811e4376b4268e6`; GH-005 request #4393 succeeded; direct ref read-back returned 404. Replacement PR #704 is merged and preserves the original implementation commits on its canonical v2 branch.
- **Issue #792 / PR #792:** `docs/branch-lifecycle-gateway-archive-guard`; original head `19335469deef0233663972e6941d2676476fb407`; tag `archive/branch-lifecycle-pr792-reconciled-1933546`; reconciled head `4549c1ef4e07066e98adbdcb8356de49ffaf5ca3`; GH-005 request #4429 succeeded; direct ref read-back returned 404. The two branch-specific documentation changes were byte-identical to current main through replacement PR #793.

Preserved after exact history review:

- **Issue #308 / PRs #625, #629 and #630:** `feature/issue-308-finance-case-workflows-current-main-v2` remains at `71fa76c2c44df75a3bd11b5cb4ddfdeeee0c1b76`. Original head `e72fb05e3b2f90ade788bdec6db3ea996e2c2c9b` is preserved by `archive/issue-308-finance-case-workflows-v2-e72fb05`. GH-005 request #4354 was closed before execution because Issue #308 explicitly preserves the v2 branch and commit history. Do not delete.
- **Issue #712 / PR #716:** `feature/issue-712-finance-invoice-persistence-current-main` remains preserved; original head `781387845f061e69be419bd9d38689f42a28f578` is tagged `archive/issue-712-finance-invoice-persistence-v1-7813878`. PR #724 explicitly preserves the original branch/history; migration 059 is superseded by approved migration 060.
- **Issue #719 / PR #723:** `feature/issue-719-public-growth-resolver-current-main-v2` remains preserved; original head `5c6df9b283e6b7e1aad7bd0e6426a3698b3961fc` is tagged `archive/issue-719-public-growth-resolver-v2-5c6df9b`. PR #725 explicitly preserves the resolver-only branch/history.
- **Issue #593 / PR #649:** the old `feature/issue-593-offline-sync-persistence-and-replay-integration` ref is already absent; replacement PR #650 is merged. No deletion action was needed.

PR #805 merged the PRICE-004 specification-only follow-up at `d4116a38a468b999c09c81eb1a01d868e9309184`; its branch was automatically deleted. This did not allocate migration 067 or change feature acceptance.

## Next work

1. Finish the remaining 70 matched closed/unmerged PR-record reviews, grouped by issue and replacement PR; do not bulk-delete.
2. Resolve the 9 stale closed/unmerged PR-head records and 2 stale merged PR-head records across 9 current refs against their issue contracts and branch histories.
3. The #792 archive sequence is complete: the original head is preserved by `archive/branch-lifecycle-pr792-reconciled-1933546`; the current head was reconciled to main with a non-force two-parent merge; GH-005 request #4429 deleted the exact ref and direct read-back returned 404.
4. Keep #266/#276 Draft until adopter-owned #626 evidence is available. Keep #803 Draft until all 212 matched closed/unmerged records and remaining stale refs have explicit dispositions and exact-head checks pass.
5. Refresh this report and `docs/progress.md` after each verified merge or branch disposition.

## Guardrails

- No direct push to `main`; no force push, lease override, ruleset bypass, or CI weakening.
- Use normal fast-forward or two-parent merge commits when updating worker branches.
- Use Gateway GH-005 for deletions and GH-003/GH-007 for approved ref/tag operations.
- An archive tag preserves a commit but does not, by itself, satisfy GH-005's tree-equality guard.
- A missing PR head ref is not a branch deletion candidate; it is already absent.


## 2026-12-13 first disposition pass

The live inventory was re-read against protected `main` SHA `d4116a38a468b999c09c81eb1a01d868e9309184`:
- Branch listing pagination: 100 + 100 + 35; terminal cursor exhausted; 235 refs (234 non-default).
- Independent direct Git refs: 235 unique refs.
- Pull requests: 611 records across 7 pages (100 + 100 + 100 + 100 + 100 + 100 + 11); 3 open PRs (#266, #276, #803).
- The ten PR-head records below were directly resolved in their head repository. Each observed ref SHA exactly matched its PR head SHA. No push-event workflow runs were returned for these ten exact SHAs; closed-PR workflow history is not treated as active work.

| Branch | Exact head SHA | PR | Disposition | Evidence / reason |
|---|---|---:|---|---|
| `docs/issue-232-refresh-migration-065-queue` | `e5cab73696775a43f1c437728d0a1cf53710eae0` | #799 | `PRESERVE_HISTORICAL` | One ahead / nine behind; only the shared integration queue document differs. Its migration-065 snapshot is superseded by the later #800 queue refresh and current migration-066 state. Preserve the old checkpoint; do not merge stale queue text. |
| `docs/issue-232-integration-queue-post-065-current-main` | `b05c52e05e9c10b606141cdbdf9d848c88bfe4d9` | #796 | `PRESERVE_HISTORICAL` | Two ahead / nine behind; only the shared integration queue document differs. PR #796 explicitly says #800 reapplies the reviewed refresh on current main and retains this branch pending exact-SHA lifecycle reconciliation. |
| `docs/issue-798-reconcile-pricing-and-branch-lifecycle-20261212` | `4e7190b912ad183357c0ae879af6136fc633d30a` | #798 | `PRESERVE_HISTORICAL` | One ahead / nine behind; the only changed path is `feature_list.json`. PR #798 was withdrawn after Work Item Guard rejected edits to existing PRICE-001/002/003 records. Do not merge this change or alter acceptance flags. |
| `fix/issue-750-align-ci-diagnostics` | `05242db2692b902f9419f23f4aec75650bf2ba7c` | #754 | `PRESERVE_HISTORICAL` | Four ahead / 38 behind; runner diagnostics only. PR #754 is a duplicate of #743. Issue #750 explicitly defers Gemini/Mistral credential validation and future Align reintroduction; do not merge or treat this as a current release gate. |
| `feature/issue-373-payment-webhook-application` | `b0a0b9638075732ca89188018f1c465f58d95371` | #453 | `PRESERVE_HISTORICAL` | 16 ahead / 778 behind; four payment webhook paths. Superseded by linear PR #457 and merged current-main PR #461 (`dc57e9378b761d01817d91d8d353af0c5c5e8c31`); the original branch has two-parent sync history and must not be rewritten. |
| `feature/issue-373-payment-webhook-application-linear` | `3e1018d628dc6000c156790534afb969bd689648` | #457 | `PRESERVE_HISTORICAL` | Four ahead / 778 behind; same four module-private paths. Superseded by merged current-main PR #461; preserve the linear replay history. |
| `feature/issue-374-explainable-fraud-signals` | `66c14bed5678e0c23fee02a911a6f7fd03f438a1` | #385 | `PRESERVE_HISTORICAL` | 21 ahead / 778 behind; eight fraud-signal package files. Superseded through the linear/current-main replay chain and merged PR #551. |
| `feature/issue-374-explainable-fraud-signals-linear` | `0b2949f05c85152f1a5fd93c11a155287a20d99f` | #458 | `PRESERVE_HISTORICAL` | Three ahead / 778 behind; same eight package paths. Superseded by #463 and later #551; preserve the original linear replay. |
| `feature/issue-374-explainable-fraud-signals-current-main` | `db1c5991bd33b17626502557b9111156221b8f84` | #463 | `PRESERVE_HISTORICAL` | One ahead / 777 behind; same eight package paths. Superseded by #472/#490/#505 and merged #551. |
| `feature/issue-374-explainable-fraud-signals-after-payment-merge` | `defd17f47e2da2e744a65a4372d3393d024004a2` | #472 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; same eight package paths. Superseded after payment webhook PR #461 by #490/#505 and merged #551. |
| `feature/issue-374-explainable-fraud-signals-after-invoice-merge` | `fe638f434729177dd20f1f6182a158f3d077c146` | #490 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; same eight package paths. Superseded after invoice PR #471 by #505 and merged #551. |
| `feature/issue-374-explainable-fraud-signals-after-playbook-merge` | `7a0c0ba66b5887cb310b00e4d65d19c4dab894ee` | #505 | `PRESERVE_HISTORICAL` | One ahead / 774 behind; last clean issue-scoped snapshot. Superseded by aggregate v5 and merged current-main-v6 PR #551; no cross-module routes or persistence were added. |
| `feature/issue-374-explainable-fraud-signals-current-main-v2` | `667b06150df8950eb28a3b77f3953741011f0d5a` | #528 | `PRESERVE_HISTORICAL` | 11 ahead / 765 behind; same package paths. Superseded by later current-main replays and merged #551. |
| `feature/issue-374-explainable-fraud-signals-current-main-v3` | `69fa20bd6aeb74eee06b8a7b06aa055c29886719` | #533 | `PRESERVE_HISTORICAL` | Eight ahead / 762 behind; same package paths. Superseded by v4/v5 and merged #551. |
| `feature/issue-374-explainable-fraud-signals-current-main-v4` | `0998b99d4c5c2b47d84534276480293b33eadf1c` | #541 | `PRESERVE_HISTORICAL` | Eight ahead / 758 behind; same package paths. Superseded by v5 and merged #551. |
| `feature/issue-374-explainable-fraud-signals-current-main-v5` | `1c2a8e95e070724c40108c50d797eeff7fbddf45` | #549 | `PRESERVE_HISTORICAL` | Eight ahead / 743 behind; aggregate snapshot, not an issue-scoped PR head. All eight `apps/api/internal/fraudsignals` blobs are byte-identical to main. The stale “three files not in main” note was corrected on #374; merged #551 added the final current-main-v6 history. Do not merge this aggregate branch. |
| `feature/issue-386-operator-audit-read-permission-current-main` | `f98ddb4b7e687ed3d472df73c77e30c7bdbfe984` | #396 | `PRESERVE_HISTORICAL` | One ahead / 876 behind; one authorization spec. Superseded by the module-private implementation chain and merged PR #605; current main's spec now includes migration 041 allocation. |
| `feature/issue-386-operator-audit-read-permission-current-main-2026-11-30` | `dd66818b0a5097a350d91a822d0d9417a59be86b` | #448 | `PRESERVE_HISTORICAL` | Three ahead / 802 behind; module-private action constant, allowlist and deny-by-default tests. Superseded by #450/#466/#475 and final merged #605. |
| `feature/issue-386-operator-audit-read-permission` | `30a6dfd2535fca4d18e406a4f02fe686c727b62a` | #450 | `PRESERVE_HISTORICAL` | Four ahead / 778 behind; exact reserved-branch module-private permission foundation. Superseded by #466/#475 and merged #605; keep the original two-parent history. |
| `feature/issue-386-operator-audit-read-permission-linear-20261130` | `f10c5ff7bf588654051ee91ac9b384d87c3bb2de` | #466 | `PRESERVE_HISTORICAL` | One ahead / 777 behind; linear current-main replay of the same three module-private files. Superseded by #475 and merged #605. |
| `feature/issue-386-operator-audit-read-permission-after-payment-merge` | `ea08b45bd88e390a7901a7c5798c17e8dd9ed021` | #475 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; current-main replay after #461. Superseded by merged #605, which owns migration 041, OpenAPI enums and PostgreSQL grant tests. |
| `feature/issue-522-persist-localized-content-publication-lifecycle` | `28668cecefb73f46ce88631ff06df4365024120b` | #556 | `PRESERVE_HISTORICAL` | Three ahead / 722 behind; two module-private lifecycle files. Superseded by merged PR #594 (`08a36e9a2cda81c0273e546aff92c15a051a20cc`); preserve the original source history. |
| `feature/issue-522-persist-localized-content-publication-lifecycle-current-main-v2` | `e77096971d71b65849a53060f718dd86a6d75879` | #570 | `PRESERVE_HISTORICAL` | Two ahead / 684 behind; same two lifecycle files. Superseded by merged #594; retain the earlier current-main replay. |
| `feature/issue-522-persist-localized-content-publication-lifecycle-current-main-v3` | `b5bd001cc1c96c670910fa609bf40e48e5434229` | #578 | `PRESERVE_HISTORICAL` | Two ahead / 682 behind; same two lifecycle files. Its exact-SHA GH-005 deletion attempt was rejected because tree content differs from current main; the issue explicitly says do not retry. |
| `feature/issue-522-persist-localized-content-publication-lifecycle-current-main-v4` | `67ec0c827ec7612d62bbb0dd125ba1b497cd44e5` | #583 | `PRESERVE_HISTORICAL` | Two ahead / 675 behind; same two lifecycle files and same tree as PR #594's original head. Current main has later #647 persistence/grant/route changes; do not retry deletion. |
| `feature/issue-522-persist-localized-content-publication-lifecycle-current-main-v5` | `782b69c7bd2a016e921c89d8c7889acf977d9fcf` | #585 | `PRESERVE_HISTORICAL` | Two ahead / 671 behind; same two lifecycle files and same tree as PR #594's original head. Current main has later #647 persistence/grant/route changes; do not retry deletion. |
| `feature/issue-537-b2b-webhook-durable-delivery` | `8225f42d38d0cd7a4a9239d180439eb80c5936bb` | #564 | `PRESERVE_HISTORICAL` | 15 ahead / 714 behind; six service/docs paths. Module-private delivery orchestration superseded by merged #568; persistence and receiver claims later merged by #721. |
| `feature/issue-537-b2b-webhook-durable-delivery-current-main-v2` | `128a45006551bb814cd06e154880efa9dddcae86` | #565 | `PRESERVE_HISTORICAL` | Three ahead / 711 behind; three module-private service paths. Superseded by #568 and later #721; preserve replay history. |
| `feature/issue-537-b2b-webhook-postgres-repository-current-main-v2` | `4d81258d72441260e07556c8549bb5215c6d62d2` | #688 | `PRESERVE_HISTORICAL` | 12 ahead / 367 behind; four repository/service paths. Draft implementation passed its required checks after hardening; superseded by #695/#698/#700 and merged #721. |
| `feature/issue-537-b2b-webhook-postgres-repository-current-main-v3` | `9d5e47875b19eb8da6d23508fb311715ab98eb1b` | #695 | `PRESERVE_HISTORICAL` | Six ahead / 357 behind; same four repository/service paths. Superseded by #698/#700 and merged #721. |
| `feature/issue-537-b2b-webhook-postgres-repository-current-main-v4` | `202fed4b3e6a6bf47ea7898015a63e9ff2da1e84` | #698 | `PRESERVE_HISTORICAL` | Four ahead / 315 behind; same four repository/service paths. Superseded by #700/#702 and merged #721. |
| `feature/issue-537-b2b-webhook-postgres-repository-current-main-v5` | `0efa13eadda471000cacfd6bfb1e9316c22fa903` | #700 | `PRESERVE_HISTORICAL` | Four ahead / 312 behind; same four repository/service paths. Superseded by PR #702, then consolidated into merged #721. |
| `feature/issue-598-finance-rule-lifecycle-http-openapi-current-main-v2` | `d2f522015f66ca927e07fb111f14ebd77f8ac9e7` | #636 | `PRESERVE_HISTORICAL` | 20 ahead / 537 behind; ten finance/OpenAPI paths. Superseded by separate merged PR #637 (effective-window guard) and merged #638 (`806b1804840b9007fd62af5c1bfad1cfe2f7807b`, routes/OpenAPI). Its route handler and HTTP test blobs are already identical to main; other files are older snapshots. Do not replay. |
| `feature/issue-536-b2b-credential-persistence-authorization` | `4c86406f21df7066f378e2cb52aaab8112cc9200` | #567 | `PRESERVE_HISTORICAL` | Eight ahead / 711 behind; three module-private credential service/docs paths. Superseded by merged service PR #569; the later persistence/auth implementation merged separately through #694. |
| `feature/issue-536-b2b-credential-persistence-current-main-v3` | `1bb9627e86a9fb0520a672ab465e791b862920c1` | #686 | `PRESERVE_HISTORICAL` | 11 ahead / 380 behind; six credential repository/resolver paths. Superseded by merged current-main PR #694 (`6c76647a31e45c97cdae962795e4d02d00aa8dca`) with migration 055; preserve the v3 history. |
| `feature/issue-296-property-scoped-building-manager-integrations` | `3d450e8ecc8a4fb25ef5be2c5752590db194dbd8` | #382 | `PRESERVE_HISTORICAL` | Seven ahead / 880 behind; module-private token/HMAC primitives and B2B spec. Superseded by current-main replay chain and merged PR #560 (`85017b362b7c2e5373a2355722f40fcbbd63cd6f`). |
| `feature/issue-296-b2b-integration-credentials-current-main` | `085e797a653e5c1791b776413ff0208752529637` | #487 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; two module-private integration files. Superseded by #501/#516 and merged #560. |
| `feature/issue-296-b2b-integration-credentials-after-invoice-merge` | `ea8c839e64f586f7a56d6ee3f710bace4fb911de` | #501 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; same two module-private files. Superseded by #516 and merged #560. |
| `feature/issue-296-b2b-integration-credentials-after-playbook-merge` | `8747f6a74b1d2efc8a31c172ff498a3fca0224b7` | #516 | `PRESERVE_HISTORICAL` | One ahead / 774 behind; same two module-private files. Superseded by #538/#544/#552/#559 and merged #560. |
| `feature/issue-296-property-scoped-building-manager-integrations-current-main` | `4c496f8531425ff87da5c5e25b7a61a03f750bb6` | #538 | `PRESERVE_HISTORICAL` | Three ahead / 762 behind; two code files and B2B spec. Superseded by #544/#552/#559 and merged #560. |
| `feature/issue-296-property-scoped-building-manager-integrations-current-main-v2` | `3d30205e1d40a86f966a8892c75e2079d368bbb9` | #544 | `PRESERVE_HISTORICAL` | Three ahead / 758 behind; same three paths. Superseded by #552/#559 and merged #560. |
| `feature/issue-296-property-scoped-building-manager-integrations-current-main-v3` | `f0fdb5dd8db60203719c45432fa6c09ba0c4c629` | #552 | `PRESERVE_HISTORICAL` | Three ahead / 722 behind; same three paths. Superseded by #559 and merged #560. |
| `feature/issue-296-property-scoped-building-manager-integrations-current-main-v4` | `1f2dae475ba1b68e24429bf731aacb7a97816419` | #559 | `PRESERVE_HISTORICAL` | Three ahead / 714 behind; same three paths. Superseded by merged #560; preserve the replay history. |
| `feature/issue-271-add-external-identity-verification-and-linking` | `14b21a3ec8e10e4f5a7fc9eabb25a486f4eeac83` | #272 | `PRESERVE_HISTORICAL` | 27 ahead / 947 behind; four identity verifier/linking files. Superseded by merged current-main PR #518 (`2f4e639bda873e619b7d4651b8341e26eb537469`) and later address-book integration #781. |
| `feature/issue-271-external-identity-after-invoice-merge` | `092dfbf81c81b1e82cbc3017cd5260b4fb45dfd1` | #498 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; same four identity files. Superseded by #513 and merged #518; preserve the replay history. |
| `feature/issue-271-external-identity-after-playbook-merge` | `0d978334cc0c66c800438ab5dc1bf0c2ea88172b` | #513 | `PRESERVE_HISTORICAL` | One ahead / 774 behind; four identity files. Token verifier and tests plus identity test are byte-identical to main; the only code delta is an older unquoted SQL variant in `addresses_identity.go`. Superseded by merged #518/#781; do not replay. |
| `feature/issue-288-publish-localized-service-region-content` | `1ed4a54a10fc3c572aafddd16ecf53f2392a8a3c` | #381 | `PRESERVE_HISTORICAL` | 36 ahead / 880 behind; module-private resolver/tests and growth spec. Superseded by current-main replay chain and merged PR #526 (`a9f170348ef4745616d777670009a6de44892949`). |
| `feature/issue-288-localized-growth-content-current-main` | `b3c91b1772a4dd6431921d6d45dd4f05895ae7e8` | #486 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; same three resolver/spec paths. Superseded by #500/#515 and merged #526. |
| `feature/issue-288-localized-growth-content-after-invoice-merge` | `b122a0e2f4cac3ea0930ed8809c9a0e2beecd126` | #500 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; same three paths. Superseded by #515 and merged #526. |
| `feature/issue-288-localized-growth-content-after-playbook-merge` | `74c2b21c95a7483aef65de3a020d0d9ef5ac6134` | #515 | `PRESERVE_HISTORICAL` | One ahead / 774 behind; same three paths. Superseded by #524 and merged #526. |
| `feature/issue-288-publish-localized-service-region-content-current-main` | `d02f433cafae09403711945f3fc30675894bee22` | #524 | `PRESERVE_HISTORICAL` | Three ahead / 769 behind; same three resolver/spec paths. Superseded by merged current-main-v2 PR #526; preserve replay history. |
| `feature/issue-342-professional-crm-business-reporting` | `8915e525d8ef85ce6379989bddb0f53ed9956628` | #360 | `PRESERVE_HISTORICAL` | 13 ahead / 778 behind; professional CRM/reporting implementation and tests. Superseded by current-main replay chain and Finance-backed #610/#711. |
| `feature/issue-342-professional-crm-business-reporting-current-main-20261130` | `025f2e657555e220c34f7d1b484cc65b058cea39` | #469 | `PRESERVE_HISTORICAL` | One ahead / 777 behind; two CRM/report files. Superseded by #478/#494/#509 and merged #711. |
| `feature/issue-342-professional-crm-business-reporting-after-payment-merge` | `b9cd3e63439513194139903b8658b874f652b42d` | #478 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; same two files. Superseded by #494/#509 and merged #711. |
| `feature/issue-342-professional-crm-business-reporting-after-invoice-merge` | `9437081dc9a470be6b1397e1953e2247ac434c96` | #494 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; same two files. Superseded by #509 and merged #711. |
| `feature/issue-342-professional-crm-business-reporting-after-playbook-merge` | `ee20016cc7815f4bf7381fcbc4277fc9ea6fa761` | #509 | `PRESERVE_HISTORICAL` | One ahead / 636 behind; same two CRM/report files. Main's `professional_crm.go` and test are newer (639/650 lines vs 485/307); #610/#711 now provide Finance-backed income reconciliation. Do not merge this older snapshot. |
| `feature/issue-310-versioned-invoices-and-market-tax-records` | `76df54ae90e3185535961e30b50905d3d644a799` | #352 | `PRESERVE_HISTORICAL` | 20 ahead / 778 behind; invoice snapshot, tests and finance spec. Superseded by linear #456 and merged module-private PR #471 (`74a17a88d627bbab3899236c6b03df30476374b5`). |
| `feature/issue-310-invoice-tax-domain-linear` | `7f0b4791946155e6712046a0e7b582e4cfebe0cb` | #456 | `PRESERVE_HISTORICAL` | Four ahead / 778 behind; same three invoice/tax domain paths. Superseded by #462 and merged #471. |
| `feature/issue-310-invoice-tax-domain-current-main` | `f9f6bf8b1c3b35adca70bb956ff9e4e2271aebb2` | #462 | `PRESERVE_HISTORICAL` | One ahead / 777 behind; same three domain paths. Superseded by merged #471; exact invoice domain blobs are already on main. |
| `feature/issue-311-versioned-finance-rules` | `da7ab4d86e565aa366373f4f54c55761a25ea896` | #350 | `PRESERVE_HISTORICAL` | Six ahead / 936 behind; evaluator/tests plus migration 036. Migration 036 is already owned by main; do not replay. Superseded by merged pure evaluator #548 and later #576/#624/#704. |
| `feature/issue-311-finance-rules-domain-current-main` | `8527ca7ac28d398baeaf8402fcb7e6fbbde96150` | #485 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; pure evaluator and tests only. Superseded by #499/#514/#530/#540 and merged #548. |
| `feature/issue-311-finance-rules-domain-after-invoice-merge` | `8c62781c31ecd46ea3a98896e45f0fe4cb412262` | #499 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; same evaluator paths. Superseded by #514 and merged #548. |
| `feature/issue-311-finance-rules-domain-after-playbook-merge` | `158d37971b854a69397228f11477b36a81d56225` | #514 | `PRESERVE_HISTORICAL` | One ahead / 774 behind; same evaluator paths. Superseded by #530/#540 and merged #548. |
| `feature/issue-311-finance-rules-domain-current-main-v2` | `883d12536e878310b56ab0cc842d9a86d9301636` | #530 | `PRESERVE_HISTORICAL` | Four ahead / 762 behind; evaluator lifecycle/value-class refinements. Superseded by #540 and merged #548; later application/persistence improvements are in #576/#624/#704. |
| `feature/issue-311-finance-rules-domain-current-main-v3` | `aaab344afd9ff4ff4fc4ac04605e6c4f0ab5a8ea` | #540 | `PRESERVE_HISTORICAL` | Two ahead / 758 behind; pure evaluator snapshot. Main's evaluator has later lifecycle/storage bounds and non-cash policy improvements; merged #548/#576/#624/#704 supersede it. |
| `feature/issue-315-operational-audit-search` | `a3473ac6ebc5354763ab0a8d0bb488b266ad81ba` | #388 | `PRESERVE_HISTORICAL` | One ahead / 879 behind; documentation-only ADMIN-003 contract. Superseded by current-main docs replays and merged #408 (`2e109e098f37148905c91e7fd8f0cf5eb77500c2`); no runtime capability was added. |
| `feature/issue-315-operational-audit-search-current-main` | `13d0fdba4e1edab8b61f10c82ade88ba135dbab8` | #397 | `PRESERVE_HISTORICAL` | One ahead / 876 behind; same single spec file. Superseded by #402/#405 and merged #408. |
| `feature/issue-315-operational-audit-search-latest-main` | `e381dd7f8dd4754e9063e4116459587644c82277` | #402 | `PRESERVE_HISTORICAL` | One ahead / 875 behind; same single spec file. Superseded by #405 and merged #408. |
| `feature/issue-315-operational-audit-search-mainline` | `1d5f62d389d76de8f043aa18b290c2fad3f2853b` | #405 | `PRESERVE_HISTORICAL` | One ahead / 874 behind; same single spec file. Superseded by merged #408; implementation remains blocked on #313/#386/#232. |
| `feature/issue-318-retryable-evidence-deletion` | `5b86f58aa9706a5f97efaf23104fe4a10b0c8dcc` | #351 | `PRESERVE_HISTORICAL` | 113 ahead / 837 behind; stacked trust/evidence deletion history. Verified archive tag `archive-issue-318-stacked-source-20261212` resolves to this exact SHA; unique tree and advanced history prohibit deletion. Superseded by merged #566. |
| `feature/issue-318-retryable-evidence-deletion-current-main` | `5eb4ad098002b03c1e1eda6c690dd6a349271065` | #555 | `PRESERVE_HISTORICAL` | Six ahead / 722 behind; worker-contract package. Verified archive tag `archive-issue-318-worker-contract-20261212` resolves to this exact SHA; retain provenance although the slice is redundant. |
| `feature/issue-318-retryable-evidence-deletion-current-main-v2` | `234655943dd3b21e11d1eeb34e83df722b79cab8` | #561 | `PRESERVE_HISTORICAL` | 25 ahead / 714 behind; 21-file extraction/replay. Verified archive tag `archive-issue-318-current-main-v2-20261212` resolves to this exact SHA; tree differs from main, so retain and do not retry deletion. |
| `feature/issue-313-admin-console-current-main` | `da903b1b6a244642c6533f2b3668b7b0d2a794cd` | #434 | `PRESERVE_HISTORICAL` | Nine ahead / 824 behind; eight admin shell files plus UX contract. Superseded by merged consolidated shell/UX PR #435 (`ad1751b78ae8292a5451ecc15bf32665c29d105d`). |
| `feature/issue-313-admin-shell-latest-main` | `e9908d1b087bc722063e2713153c0a4d7072a0e2` | #432 | `PRESERVE_HISTORICAL` | Nine ahead / 832 behind; eight admin shell files. Superseded by #434/#435; preserve original shell history. |
| `feature/issue-313-market-feature-flags` | `a390db20af2721d3ccd70ec28acb5081ecc7832a` | #375 | `PRESERVE_HISTORICAL` | Two ahead / 880 behind; one feature-flag spec. Superseded by #391/#400 and merged ADMIN-002 domain docs. |
| `feature/issue-313-market-feature-flags-current-main` | `d3bdf36ccfa300d7c9c4d5eea04c9525e6f0ad08` | #394 | `PRESERVE_HISTORICAL` | One ahead / 876 behind; same feature-flag spec. Superseded by merged #400 and later #437 domain implementation. |
| `feature/issue-313-market-feature-flags-domain` | `e494b4d7fd5564f4f23ce9c2fbeb74fc39c2e556` | #436 | `PRESERVE_HISTORICAL` | Three ahead / 822 behind; two module-private domain files. Superseded by merged current-main PR #437 (`ae156a1259a4a6df2a7bafbbd36817e11c1f6d73`). |
| `feature/issue-217-add-separately-authorized-evidence-lifecycle-management` | `0a7080ded95162e9298cf1f417e536cca6c59699` | #249 | `PRESERVE_HISTORICAL` | 46 ahead / 837 behind; unique legacy evidence-lifecycle tree. Verified archive tag `archive-issue-217-legacy-branch-20261212` resolves to this exact SHA. Superseded by merged current-main PR #550; preserve the archived branch and do not retry deletion. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | #354 | `PRESERVE_HISTORICAL` | 104 ahead / 936 behind; 17 analytics/projector/worker/migration/OpenAPI paths. Migration 036 is already occupied by main's ledger guard; upstream #87/#297/#299/#301 contracts and a fresh #232 migration slot are prerequisites. Do not merge or replay this stale branch. |
| `feature/issue-316-operator-step-up-approval` | `b8c18166f82b1cc4a9bcad6429899fc05ad55b6c` | #378 | `PRESERVE_HISTORICAL` | One ahead / 880 behind; documentation-only ADMIN-004 step-up contract. Superseded by merged current-main docs PR #395 (`043a0d93e581433d98991d18aefa0f53ea31ebad`); no runtime, migration or route was implemented. |
| `test/issue-57-marketplace-release-verification` | `cc99e5009b147e6dc19bfc7323ee94bee32eb777` | #452 | `PRESERVE_HISTORICAL` | Ten ahead / 778 behind; OTP-unavailable regression and release evidence checklist. Superseded by #468/#545/#554 and current main's expanded evidence matrix. |
| `test/issue-57-marketplace-release-verification-current-main-20261130` | `53f717676b84e8b6cc2a53cb45930e8e1b52c035` | #468 | `PRESERVE_HISTORICAL` | One ahead / 777 behind; same two paths. Superseded by #545/#554 and current main. |
| `test/issue-57-marketplace-release-verification-current-main-v2` | `09d45d88837e41ba82cb13916fce8be5d6e38283` | #545 | `PRESERVE_HISTORICAL` | Two ahead / 758 behind; same two paths. Superseded by #554 and current main. |
| `test/issue-57-marketplace-release-verification-current-main-v3` | `27475f866d6173d534334d90deaef41d6bec29fc` | #554 | `PRESERVE_HISTORICAL` | Two ahead / 722 behind; OTP test blob is byte-identical to main; its 82-line evidence doc is older than main's 119-line version. No unique diff remains. |
| `test/issue-89-ai-safety-evaluation` | `ea726e0d01cd4d0548360208c2139449a95467fd` | #346 | `PRESERVE_HISTORICAL` | 30 ahead / 880 behind; original 14-file product-wide M14 evaluation. Superseded by linear/current-main replay chain and merged #539 (`6a4051fc29c8fb376528f0051150f4a85d566891`). |
| `test/issue-89-ai-safety-evaluation-linear` | `ac9d3b52300a06ec857ae2b5bda29322b082b9e9` | #459 | `PRESERVE_HISTORICAL` | Four ahead / 778 behind; linear 14-file evaluation diff. Superseded by #464 and merged #539. |
| `test/issue-89-ai-safety-evaluation-current-main` | `441a9d0122ae47281338f5c1d3f9b715f9d55976` | #464 | `PRESERVE_HISTORICAL` | One ahead / 777 behind; same 14-file evaluation paths. Superseded by #473 and merged #539. |
| `test/issue-89-ai-safety-evaluation-after-payment-merge` | `111627fd8ab87ff938c51814dbd65208b619313a` | #473 | `PRESERVE_HISTORICAL` | One ahead / 776 behind; current-main replay after #461. Superseded by #489/#504 and merged #539. |
| `test/issue-89-ai-safety-evaluation-after-invoice-merge` | `9199bfe1ccd0adf6377ab75021c1b8edf6d03d49` | #489 | `PRESERVE_HISTORICAL` | One ahead / 775 behind; replay after #471. Superseded by #504 and merged #539. |
| `test/issue-89-ai-safety-evaluation-after-playbook-merge` | `d1733576855194a05632ff9ffd092f3cd9e207d5` | #504 | `PRESERVE_HISTORICAL` | One ahead / 774 behind; replay after #488. Superseded by #519/#521/#525/#532 and merged #539. |
| `test/issue-89-ai-safety-evaluation-current-main-20261130` | `cac0ef6023930fa081e13ca59cdb1c96ce4374e9` | #519 | `PRESERVE_HISTORICAL` | 14 ahead / 773 behind; current-main evaluation replay. Superseded by #521/#525/#532 and merged #539. |
| `test/issue-89-ai-safety-evaluation-current-main-20261130-v2` | `95f141e18a41e3c5083aa00ff79cfc2ca3140fed` | #521 | `PRESERVE_HISTORICAL` | 14 ahead / 769 behind; current-main replay after #518. Superseded by #525/#532 and merged #539. |
| `test/issue-89-ai-safety-evaluation-current-main-20261130-v3` | `f3bab093a8ed331054654f6880aa58030b389dcf` | #525 | `PRESERVE_HISTORICAL` | 19 ahead / 765 behind; adds synthetic prediction fixture. Superseded by #532 and merged #539. |
| `test/issue-89-ai-safety-evaluation-current-main-20261130-v4` | `9a52d76b9eb66d21e20a0f4a0e0adfc0554ec9e8` | #532 | `PRESERVE_HISTORICAL` | 15 ahead / 762 behind; code, tests, fixtures and README blobs match main. Its two differing files are older than main's current product spec and verification script; no unique evaluation implementation remains. |
| `docs/issue-313-admin-002-contracts-current-main` | `278a856239e1d6d97105f90fd6bf7cc5ee92964a` | #391 | `PRESERVE_HISTORICAL` | Two ahead / 879 behind; feature-flag and UX contracts. Superseded by #400/#426 and the merged #435/#437 paths. |
| `docs/issue-313-admin-002-ux-current-main` | `c3ad0ea0c0f0a492344043bf6cb07de266bb463e` | #426 | `PRESERVE_HISTORICAL` | One ahead / 835 behind; UX contract only. Superseded by #430/#433 and merged shell/UX PR #435. |
| `docs/issue-313-admin-002-ux-final` | `6ce03aa81fe23a68a890f623909caa61c792aab9` | #433 | `PRESERVE_HISTORICAL` | Two ahead / 832 behind; UX contract only. Superseded by merged consolidated shell/UX PR #435. |
| `ci/issue-581-align-bootstrap-no-bot-commit` | `fce0876521c68ea47208d090fc760a710633ee3c` | #752 | `PRESERVE_HISTORICAL` | Nine ahead / 38 behind; protected workflow, runner and test changes. PR #752 says the same file contents were transferred to the exact reserved #581 branch/PR #756. PR #756 is also closed unmerged and #581 remains open; retain this duplicate history until the canonical #581 disposition is settled. |
| `fix/issue-734-align-diagnostics-and-provider-tests` | `8632453485302a697c5b9ac655c980404cdce16a` | #743 | `PRESERVE_HISTORICAL` | 28 ahead / 38 behind; unique runner and tests. PR #743 closed without merge. Issue #750 supersedes its older live-provider acceptance wording and defers the work; preserve rather than merge. |
| `docs/align-ci-live-validation` | `1e5c80f5f44522e54ecd946480088bcb60d785c2` | #741 | `PRESERVE_HISTORICAL` | One ahead / 38 behind; documentation-only live Align validation plan. PR #741 was deliberately not merged pending live provider evidence; Issue #734 now says future reintroduction requires a new issue-linked branch. |
| `ci/issue-734-selective-align-checks-rerun` | `0ee9e3f8e224c2560f64d1fced3378830d110843` | #738 | `PRESERVE_HISTORICAL` | 20 ahead / 51 behind; unique Align runner/test changes. PR #738 closed without merge; Issue #734 has no active implementation branch and requires a new branch if reintroduced. |
| `feature/issue-719-public-growth-resolver-contract` | `8223b6aff5df4fd50ccac53c66c133000bf11352` | #722 | `PRESERVE_HISTORICAL` | Nine ahead / 202 behind; module-private resolver code. PR #722 closed without merge; the public resolver was subsequently integrated through PR #725 and Issue #719 is closed. Retain the old implementation history pending the separate tree/archive review. |
| `feature/issue-537-b2b-webhook-postgres-repository-current-main-v5` | `0efa13eadda471000cacfd6bfb1e9316c22fa903` | #700 | `PRESERVE_HISTORICAL` | Four ahead / 312 behind with four unique B2B repository paths. File comparison shows this snapshot is superseded by merged PR #721: current main adds canonical outbox fan-out and expired-claim reclaim, and tightens lease-expiry checks on completion updates. Do not merge the older implementation; retain its history. |

| `feature/issue-313-market-feature-flags-domain` | `e494b4d7fd5564f4f23ce9c2fbeb74fc39c2e556` | #436 | `PRESERVE_HISTORICAL` | Three ahead / 822 behind; only the two module-private domain files differ. PR #436 explicitly says it was superseded by #437, which merged at `ae156a1259a4a6df2a7bafbbd36817e11c1f6d73`; main has the stricter typed-value metadata. Retain the old branch history. |
| `feature/issue-313-market-feature-flags` | `a390db20af2721d3ccd70ec28acb5081ecc7832a` | #375 | `PRESERVE_HISTORICAL` | Two ahead / 880 behind; only the ADMIN-002 spec differs. PR #375 was superseded; the current specification is on main via PR #400 (`1cca13db06080a3d4bb2b376d159da68e22b787b`) and the domain follow-up #437. Retain the old design snapshot. |
| `chore/issue-282-commit-identity-policy-current-main-v5` | `e328bb48d0e8a834a3bb24205be5418daab925ce` | #696 | `PRESERVE_HISTORICAL` | Three ahead / 357 behind; the old identity-policy, guidance and verification snapshot differs from current main. Issue #282 is closed and the current policy is on main; preserve the historical proposal rather than merging an older policy. |
| `feature/issue-311-versioned-finance-rules` | `da7ab4d86e565aa366373f4f54c55761a25ea896` | #350 | `PRESERVE_HISTORICAL` | Six ahead / 936 behind; includes `036_finance_rule_versions.sql`, but main already uses migration 036 for `036_ledger_truncate_guard.sql`. #232 owns migration allocation; do not merge this conflicting migration. |
| `feature/issue-311-finance-rules-domain-current-main-v2` | `883d12536e878310b56ab0cc842d9a86d9301636` | #530 | `PRESERVE_HISTORICAL` | Four ahead / 762 behind; two module-private evaluator files. Superseded by merged PR #548 at `07a5e18d0448c38f4960a8a863d09cdf3646e8c7`; Issue #311 confirms no active parent worker branch. |
| `feature/issue-311-finance-rules-domain-current-main-v3` | `aaab344afd9ff4ff4fc4ac04605e6c4f0ab5a8ea` | #540 | `PRESERVE_HISTORICAL` | Two ahead / 758 behind; same module-private evaluator slice, superseded by merged PR #548. Retain the old branch history; do not merge duplicate evaluator code. |
| `feature/issue-313-admin-shell-latest-main` | `e9908d1b087bc722063e2713153c0a4d7072a0e2` | #432 | `PRESERVE_HISTORICAL` | Nine ahead / 832 behind; eight admin-shell files. PR #432 was superseded by #434, then #435 merged the combined shell/UX implementation. |
| `docs/issue-313-admin-002-ux-final` | `6ce03aa81fe23a68a890f623909caa61c792aab9` | #433 | `PRESERVE_HISTORICAL` | Two ahead / 832 behind; one UX specification. PR #433 was superseded by #434 and the final current-main implementation #435. |
| `feature/issue-313-admin-console-current-main` | `da903b1b6a244642c6533f2b3668b7b0d2a794cd` | #434 | `PRESERVE_HISTORICAL` | Nine ahead / 824 behind; combined admin shell and UX. PR #434 was superseded by merged PR #435 at `ad1751b78ae8292a5451ecc15bf32665c29d105d`. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | #354 | `PRESERVE_ACTIVE` | 104 ahead / 936 behind with 17 changed paths. Issue #314 remains open and names this exact branch; its migration-036 proposal conflicts with current main's occupied migration 036. Keep the issue branch; #232 must resolve shared migration/provenance ownership before any integration. |
| `feature/issue-386-operator-audit-read-permission-current-main-v3` | `8b72d655c8c562cfd6817362e9cca3c20b436cc8` | #604 | `PRESERVE_HISTORICAL` | Seven ahead / 648 behind; migration 041 and ADMIN-003 authorization docs. Superseded by merged current-main PR #605 (`336916dfaa3aae6a787cd9d2ed04b2978db134e6`); Issue #386 is closed. |
| `docs/issue-313-admin-002-ux-latest-main` | `df8d896d33699426dfaaf975a7e923da33681bef` | #430 | `PRESERVE_HISTORICAL` | One ahead / 834 behind; one UX specification. Superseded by #433 and merged final ADMIN-002 shell/UX PR #435. |
| `feature/issue-313-admin-shell` | `e5a772ca91e810c5bfb345694117c74439a51579` | #427 | `PRESERVE_HISTORICAL` | 18 ahead / 837 behind; eight admin-shell files. PR #427 explicitly says the same issue-owned files were transplanted to #432, then integrated through #435. |
| `docs/issue-313-operator-feature-flag-console` | `80a95927f79325e2562cb5235744122865a7a31b` | #383 | `PRESERVE_HISTORICAL` | One ahead / 880 behind; one UX spec. Superseded by #391, then the merged #400 domain spec and final #435 shell/UX implementation. |
| `fix/issue-312-dispatch-order-authorization-mainline` | `abbd34c798b3eccd8d13d9c8874e25f8ac4caa7c` | #384 | `PRESERVE_HISTORICAL` | Three ahead / 880 behind. Its dispatch implementation blob is identical to main; the test fixture is older (omits migration 064) and its ADMIN-001 doc is superseded. Issue #312 closed through merged PR #389; open parent #14 still references this history. Do not merge the stale test/doc snapshot. |
| `test/issue-55-workspace-loading-mobile-verification` | `4063887ec51740cfc2d72ce7c6d01d7edde96f0f` | #370 | `PRESERVE_HISTORICAL` | Four ahead / 879 behind; two web paths. The E2E test file is byte-identical to main and main already contains the session/workspace loading behavior; the page snapshot is older and differs from current UI. Issue #55 is closed; do not transplant the stale page snapshot. |
| `docs/issue-232-integration-queue-current-main-v6` | `3517a30e3ce8871673f68c080b57bccd39fb5b13` | #603 | `PRESERVE_HISTORICAL` | One ahead / 648 behind; one shared queue document. PR #603 was superseded after #601 merged; current queue state is on main through the later #800 refresh. Do not merge this stale coordinator snapshot. |
| `chore/issue-282-commit-identity-policy-current-main-v4` | `2ccc8f4cd1fd765d1f9e84d63a459155090be8b9` | #602 | `PRESERVE_HISTORICAL` | Four ahead / 648 behind; identity guidance, verifier and workflow paths. Superseded by later v5/current-main policy work; Issue #282 is closed and main has the current policy. |
| `chore/issue-282-commit-identity-policy-current-main-v3` | `f6826bd3ae98cdefd943855a68210f5410e9328d` | #589 | `PRESERVE_HISTORICAL` | Four ahead / 671 behind; same four identity-policy paths. Superseded by #602 and later v5/current-main policy work; do not merge older policy snapshots. |
| `docs/issue-232-integration-queue-current-main-v5` | `1946039fdee8d8242640e71f4f4286eda83061ca` | #587 | `PRESERVE_HISTORICAL` | Two ahead / 671 behind; one shared queue document. Superseded by #603 and the later #800 queue refresh; retain as an earlier coordinator snapshot. |
| `test/issue-55-workspace-loading-mobile-verification-current-main-v2` | `295d77a0b4a3effaf02d07939d603f7904c57748` | #606 | `PRESERVE_HISTORICAL` | Two ahead / 636 behind; web page and E2E paths. The responsive/loading implementation was reworked under Issue #612 and merged by #622; this earlier current-main replay is superseded. |
| `test/issue-612-responsive-workspace-loading-mobile-verification` | `0821d38bf623e82500aacecd6af8f599602e3b74` | #613 | `PRESERVE_HISTORICAL` | Two ahead / 627 behind; same two web paths. Superseded by current-main refreshes #618/#620 and merged #622; Issue #612 confirms no active branch. |
| `test/issue-612-responsive-workspace-loading-mobile-verification-current-main-v2` | `5eaf920a83a276695fff7543d65063752ba66665` | #618 | `PRESERVE_HISTORICAL` | Two ahead / 609 behind; same web paths. Superseded by #620 and merged #622; preserve the earlier replay history. |
| `test/issue-612-responsive-workspace-loading-mobile-verification-current-main-v3` | `8b70b153d143fb3098331ebe405584aed3a6d963` | #620 | `PRESERVE_HISTORICAL` | Two ahead / 605 behind; same web paths. Superseded by merged #622 at `da237269e2eee935785be8cb7c0d8f4c2a7e0a73`; do not merge duplicate UI/tests. |
| `ci/issue-665-playwright-clean-cache-proof` | `024e9f6a93ffcf3342125f3b64907ec838e0eb8d` | #670 | `PRESERVE_HISTORICAL` | One ahead / 464 behind; only `.github/workflows/ci.yml` differs. PR #670's protected workflow approach was superseded by merged #671's script-based clean-browser install; do not merge the guarded workflow change. |
| `docs/issue-313-admin-002-ux-current-main` | `c3ad0ea0c0f0a492344043bf6cb07de266bb463e` | #426 | `PRESERVE_HISTORICAL` | One ahead / 835 behind; one UX spec. PR #426 was superseded by #430/#433 and the final current-main admin shell/UX PR #435. |
| `docs/issue-313-admin-002-contracts-current-main` | `278a856239e1d6d97105f90fd6bf7cc5ee92964a` | #391 | `PRESERVE_HISTORICAL` | Two ahead / 879 behind; two ADMIN-002 specs. PR #391 was superseded by merged #400 for the domain spec and the #426/#433/#435 UX consolidation; retain the old combined snapshot. |
| `feature/issue-639-identity-membership-lifecycle-current-main-v1` | `a50b337e7db2e25a2218995640f4e82c94127c5a` | #679 | `PRESERVE_HISTORICAL` | 54 ahead / 432 behind; 40 changed paths. PR #679 was replayed one-for-one onto current main by merged PR #683 (`e587c4a5d37066a1a0669dced20965a35e827951`); Issue #639 records the original history as preserved. Do not merge the stale-base branch. |
| `fix/issue-654-recover-permission-manager-bootstrap` | `220fb5393946aaba6b5699e79ed5f5ac9e09d2ac` | #682 | `PRESERVE_HISTORICAL` | Seven ahead / 432 behind; three changed paths. Superseded by merged PR #685 (migration 053 and complete deployment-only recovery). Verified annotated archive tag `archive/issue-654-superseded-pr682-20261212` points exactly to this SHA; GH-005 previously rejected deletion because tree content differs from main. Do not retry. |
| `docs/issue-662-identity-retention-policy-mainline-v3` | `08ec53cfb6554c79307c16bf5a86ce2b6e06dd64` | #677 | `PRESERVE_HISTORICAL` | One ahead / 456 behind; one design document. Superseded by merged current-main replay PR #678. Issue #662 remains open for adopter-approved policy and runtime cleanup; this is not an active implementation branch. |
| `feature/issue-657-offline-sync-key-ring-rotation-current-main-v2` | `79d9d6b6a95c9b0e0971b24d1ffb62a495291121` | #675 | `PRESERVE_HISTORICAL` | 34 ahead / 463 behind; 15 changed paths. PR #676 merged a different current-main replay, but Issue #657's branch audit confirms this head has unique stale snapshots that would regress main's stricter migration-051 guards and key-ID checks. Do not replay or delete; operational key provisioning/rotation remains #653-owned. |
| `docs/issue-662-identity-retention-policy-mainline-v2` | `f805ac855eed39405920c312bd87d037334d1710` | #674 | `PRESERVE_HISTORICAL` | One ahead / 463 behind; one design document. Superseded by #677 and merged #678; preserve the older design snapshot. |
| `feature/issue-661-auth-abuse-telemetry-mainline-v2` | `73b342d0a890fbd875d61fc65c5c47a77de0730f` | #672 | `PRESERVE_HISTORICAL` | Seven ahead / 464 behind; seven paths. Superseded by merged current-main replay PR #673; the original branch and exact-head checks remain historical evidence. |
| `docs/issue-662-identity-retention-policy-current-main` | `7b7f865764cdae1f045d28877bf8819b626e596d` | #669 | `PRESERVE_HISTORICAL` | One ahead / 464 behind; one design document. Superseded by #674/#677 and merged #678; preserve the old policy draft while #662 awaits adopter inputs. |
| `feature/issue-661-auth-abuse-telemetry-current-main` | `546999e0456191d2eae9135f43302fa94657c3ad` | #668 | `PRESERVE_HISTORICAL` | Seven ahead / 469 behind; seven paths. Superseded by #672 and merged PR #673; preserve its original implementation/check history. |

No branch in this pass met the DELETE preconditions. These are historical unique-tree snapshots; GH-005 was not dispatched against them. One hundred and forty-two matched closed/unmerged PR records have now been reviewed, reducing the 212 matched records to 70 remaining. The 11 stale PR-head observations (9 closed/unmerged and 2 merged) remain separate and unresolved.


## Deterministic open-PR reconciliation — 2026-12-13

The canonical pure reconciler was sourced from `mojtaba-arvin/github-repository-bootstrap` at `fbf48d14ce377ff484311d9ca6a8e72b22de9fea` (`scripts/github-repository-bootstrap/branch_reconciliation.py`, schema v1). The target repository's branch-lifecycle skill references this helper and schema, but neither file is present in the target tree; this is a skill-packaging/reference gap. The canonical helper was run against the complete target snapshot after correcting the copied inventory to include all 235 refs.

- Branch pagination: 100 + 100 + 35; 235 unique branches including `main` (234 non-default).
- Independent `refs/heads` enumeration: 235 unique refs; set equality with the paginated branch inventory.
- Open PR pagination: one complete page with 3 PRs.
- Direct head-ref lookups: 3 exact lookups.
- Reconciler result: `inventory_complete=true`; all 3 open PR heads are `MATCHED`; 231 non-default branches have no currently open PR head.
- Open PR heads: #266 `3c41223acf1c9fb886f04f4332ec73188f116b6d`; #276 `5e788e1c06e57345c664177e99e5f04a17e55f12`; #803 `e7588cb14754fcf29755623a2933b688479f25d1`.

The reconciler proves only open-PR head/ref consistency. It does not imply that the 231 independent refs are safe to delete; closed PRs, open-issue references, unique tree content, archive tags, active work and workflow dependencies remain separate disposition gates.


### Shared-tree active reservations

The first GraphQL branch-tree pages identified non-default refs with repeated exact trees. The #286/#289 and #335–#339 shared heads are recorded above. The B2B durable-delivery branches #564 and #565 also share tree `6f603173d7693dfef46f6b7980c9418caeb65499` while retaining distinct commit histories; both are superseded by merged #721 and remain historical. 
- `feature/issue-286-attribute-eligible-first-orders` — `fabd68d434d2d07e85566d13e9c89577953e1e83`, tree `321a3cfd567dcda2d0088b57d74a6357049420f5`.
- `feature/issue-289-add-privacy-safe-campaign-attribution-and-experiments` — the same exact commit and tree.

Both Issues #286 and #289 are open, neither branch has an associated PR, and the shared head is an ancestor of main (0 ahead / 880 behind, no changed paths). The shared commit contains no unique delta to merge, but does not complete either issue's separate acceptance scope. Both remain `PRESERVE_ACTIVE`; do not delete one as a duplicate alias.


### B2B delivery consolidation

PR #702's exact head `231b1232ef40b8c11af24e4f2caa716c3082911f` is no longer a live branch ref. Its body records that its unique history was preserved through merge commit `47d8f7c3f73489b4989b1b0b30f8dd9825e2eb8f` on the consolidated `feature/issue-537-b2b-delivery-persistence-current-main` branch. That consolidated branch merged as PR #721 at `d89f0d0341c8322aa16ac34bbeb88a940efd5dc1`; migration 059 and the PostgreSQL delivery/attempt/receiver-claim persistence are now on main. Do not treat #702 as a live branch or recreate its ref.


### FIN-008 finance rule HTTP/OpenAPI consolidation

PR #636's v2 ref is historical. The issue-reserved v3 branch merged through PR #638 (merge commit `806b1804840b9007fd62af5c1bfad1cfe2f7807b`) and was deleted after merge; the separate #635 effective-window fix merged through #637. The original and current-main no-PR branches remain historical snapshots; no active #598 worker branch remains. A correction was posted to #598 because its branch-contract section still named v3 as active.


### Shared-tree active order reservations

`feature/issue-335-bilateral-order-reviews`, `feature/issue-336-privacy-scoped-order-tracking`, `feature/issue-337-order-approved-variations`, `feature/issue-338-customer-mobile-workflows` and `feature/issue-339-professional-mobile-workspace` all point to the same exact commit `efd320e45da6438eca91dae0ccd408324979f079` and tree `0e6a6d79eba6622fc4452ab6805a645e13d1aff2`. Issues #335/#336/#338/#339 are open; #337 is closed; none has a PR. The shared commit is an ancestor of main (0 ahead / 961 behind, no changed paths). Preserve all five refs: four active issue reservations share the head, and the closed #337 ref is only an alias to that shared history; the tree is not equal to main, so do not attempt deletion.


### Complete GraphQL tree inventory — 2026-12-13

- Queried all 235 refs in three bounded GraphQL pages (100 + 100 + 35); 235 unique ref names and 229 distinct tree OIDs were returned.
- Main commit `d4116a38a468b999c09c81eb1a01d868e9309184` has tree `c98bcc98e6444147ed38783812304ed650f66896`. No non-default branch has that exact tree.
- The only repeated non-default tree groups are: #286/#289 (2 refs); #335–#339 (5 refs); and B2B delivery #564/#565 (2 refs). Their issue/PR ownership and dispositions are recorded above.
- Because no non-default tree equals main, no current branch qualifies for GH-005 tree-equality deletion. Do not attempt branch deletion by age, closed-PR state, or ancestor relationship. This is consistent with the explicit GH-005 rejection for #318's v3 tree; retain archived/active histories.


## 2026-12-13 second disposition pass — remaining exact matched closed/unmerged heads

This pass corrects the earlier arithmetic. The first-pass table contains 126 unique PR numbers, but one head is stale against its current ref; therefore it covers 125 current exact matched closed/unmerged PR records, not 142. The prior 142/70 statement incorrectly combined the 16 no-PR branch reservations with PR-head dispositions. Those 16 refs are a separate inventory class.

The complete live snapshot is: 235 branch refs (234 non-default); 611 historical PR records; 215 exact matched PR heads (3 open and 212 closed/unmerged); 11 stale PR-head observations; 385 absent PR-head records; and 16 non-default refs without a PR-head association. The 11 stale observations are kept separate from exact matches.

All 87 remaining exact matched closed/unmerged PR heads were compared against current main; their commit trees were fetched directly and 0/87 trees equal the main tree. The repository has no queued or in-progress Actions runs at this snapshot. These are historical closed-PR branches, not active worker branches. The associated issue state is recorded below; an open parent/coordinator issue does not by itself make a closed PR branch active. Where the issue or coordinator still owns an external/runtime gate, that work remains in the Issue Tracker rather than being represented by this old branch.

The branch lifecycle Skill's valid primary dispositions are used here: UNRESOLVED is intentional. The history is preserved, but deletion is not eligible: the live target GH-005 preflight has rejected tree-divergent branches, and its non-atomic expected-SHA race requires explicit per-ref operator acknowledgement before any deletion. No raw REST/GraphQL/CLI deletion is permitted. No unique branch content is discarded or force-pushed.

| PR | Branch | Exact head SHA | Linked issue state | Classification | Disposition | Evidence / next action |
|---|---|---|---|---|---|---|
| #283 | chore/issue-282-commit-identity-policy | e0f5722efdcb2d29449c4bbd7b48d7ed9f5ca8c8 | #282 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #563 | chore/issue-282-commit-identity-policy-current-main | 4e0c6c47e6aa0ce9728e6a2ce5adb305da1debe9 | #282 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #573 | chore/issue-282-commit-identity-policy-current-main-v2 | 9aee7142e103ee82488a8c327ade9093fa729c80 | #282 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #575 | chore/issue-562-pr-commit-identity-workflow | d6a13bde256a30a592b7088d1a1be459574dcc3c | #562 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #609 | chore/issue-562-pr-commit-identity-workflow-current-main | 5320d47b30a6bb755e19194c98ede53db886b801 | #562 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #617 | chore/issue-562-pr-commit-identity-workflow-current-main-v2 | e309832bb5b3c10277399f99fa9ff91f82337d94 | #562 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #372 | docs/issue-10-finance-lifecycle-dependency-map | 49fab5ef9f51143dbe422004dc3d1c1107fd357d | #10 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #418 | docs/issue-10-finance-lifecycle-dependency-map-current-main | c0b7433ace73c2407be6200993c29c791b46cb62 | #10 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #334 | docs/issue-13-support-capability-decomposition | 93ec9bacceba0f598789470b29c21c2a85cd80ff | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #285 | docs/issue-224-align-market-code-contract | 479e395ab466c7a8bd25e7ef09bc7fd49669fd3a | #224 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #417 | docs/issue-224-market-code-contract-current | 819beadfcde274dc69ce7200e067843e7d94206a | #224 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #363 | docs/issue-224-market-code-contract-mainline | 339f34baac0e1c11d150faf8a94530fa80255915 | #224 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #491 | docs/issue-232-integration-queue-after-invoice-merge | 59358b366b6fdc6672b03c443ad7d78b9ddab509 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #474 | docs/issue-232-integration-queue-after-payment-merge | 71b31ba58629bd96cf91c90b05f2db8f3d420e21 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #506 | docs/issue-232-integration-queue-after-playbook-merge | 514e8ebac720ac22c578666b78ec4eddfbfe5bac | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #465 | docs/issue-232-integration-queue-current-main | b9d462283f9ecf5a8f73022a80a09e6601da0a00 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #447 | docs/issue-232-integration-queue-current-main-2026-11-30 | cd253e76a58df26643461b1145dcb968dc42dd3e | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #529 | docs/issue-232-integration-queue-current-main-20261130-v2 | 4080995aebaa72bae48536edf80afbf6fb9a5cd0 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #534 | docs/issue-232-integration-queue-current-main-20261130-v3 | 69dc9411d7ae4ae296afb627f2dce35932ea157f | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #542 | docs/issue-232-integration-queue-current-main-20261130-v4 | 942fd52f10774be388ad31eabf167db46c6d9ab4 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #553 | docs/issue-232-integration-queue-current-main-20261130-v5 | d4912f39437d38af94eb883978db1c523a71ba89 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #574 | docs/issue-232-integration-queue-current-main-v3 | bc7cd477aeff5951a7e2adf39a1541ce8199c81d | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #580 | docs/issue-232-integration-queue-current-main-v4 | c643838a3d12f478d7a14f76bc44c77399c3998f | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #681 | docs/issue-232-integration-queue-current-main-v8 | 5ae6fcb869515370669b28e45a5e50a7ca06be29 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #684 | docs/issue-232-integration-queue-current-main-v9 | 23450e8bc7d044f77c8d24eb56c888ffed685f0c | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #692 | docs/issue-232-integration-queue-finance-exposure-current-main-v12 | b51169817221f390d54ec667949b4beae1c26bca | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #460 | docs/issue-232-integration-queue-linear | 6ab75375a9d5bab78040d082711aeb2344ff8d32 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #376 | docs/issue-233-device-privacy-policy | a7ff7c63050d020ba30752fe612ef9a5dfa910a1 | #233 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #422 | docs/issue-233-device-privacy-policy-mainline | b1f3ef076d6b17d08ef345769cb124b6435ede0f | #233 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #258 | docs/issue-257-align-branch-contract | b0577dd869077ac4af4b44fb93692414efededf9 | #257 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #449 | docs/issue-259-prevent-command-wide-false-blockers | 133777d504c283ce4ca59a1cce79cf6b50c9803b | #259 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #476 | docs/issue-259-prevent-command-wide-false-blockers-after-payment-merge | 49978d7cbf8e25b35a35600cde3b04850b87c2a6 | #259 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #442 | docs/issue-259-prevent-command-wide-false-blockers-current-main | 19b6eddd93c11a854688bda0f5d48e66ca4e3983 | #259 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #444 | docs/issue-259-prevent-command-wide-false-blockers-current-mainline | d67e339c8b8f664c69fa867e980b3cc76d0b3902 | #259 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #467 | docs/issue-259-prevent-command-wide-false-blockers-linear-20261130 | 093f9bd10b5c10faa8d5183d9f8046c74e4395ac | #259 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #371 | docs/issue-366-additive-feature-registration | 6cf1911f469ae6ad493e1514bf2d773ec422ed5e | #366 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #393 | docs/issue-366-additive-feature-registration-linear | 1b4a19d63ae9a4c5411bcade67c06437d210287d | #366 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #667 | docs/issue-662-identity-retention-policy-contract | 40141cd106ae0b570cde8985b04a1c51ed36d31e | #662 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #599 | feat/issue-590-finance-rule-persistence-integration | 69e5fc74e4ec98d0a7ed81ad6af6983a0b15a39e | #590 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #614 | feat/issue-597-finance-application-reversal-persistence | f403a481aa32752f48b74c430419570e7a4ea5d9 | #597 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #333 | feature/issue-16-b9-analytics-summary-api | 9343d292614bd53bc487e9ffe65657b8ce88c806 | #16 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #451 | feature/issue-232-integrate-cross-module-contracts | ac0fc2e9014d042fe84212298d8b9752486e8052 | #232 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #482 | feature/issue-269-address-book-current-main-20261130 | cddc61aa1ebb4284caa989819a902fb1922f3d6e | #269 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #577 | feature/issue-307-operator-approved-case-escalation-workflows | 4e05bf21ab09a1e1a09a59061060af117a8ac889 | #307 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #353 | feature/issue-308-payout-refund-chargeback-cases | 1b92b0c6f4d4268e31f9cc54c2a9014e09f829be | #308 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #492 | feature/issue-386-operator-audit-read-permission-after-invoice-merge | d5630124966de25f4572e2f56d2a9f4bf4a1a532 | #386 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #507 | feature/issue-386-operator-audit-read-permission-after-playbook-merge | 2fe12a2101e37cefde521726bdbda9036f03a05f | #386 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #527 | feature/issue-386-operator-audit-read-permission-current-main-v2 | 89f2ffc9aeca594ee3a93dfec7c719f8415fa5a2 | #386 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #401 | feature/issue-386-operator-audit-read-permission-latest-main | 34bdec8d8a55cb4073a2671bd134f1d4d7a93e2e | #386 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #557 | feature/issue-546-persist-approved-finance-rules | ac6f0cbcb925c1ec24554864b6d1fa782f03b130 | #546 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #652 | feature/issue-642-support-team-registry | 7c8a56be9a62b9794e483ba5ca1572d417dce998 | #642 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #656 | feature/issue-642-support-team-registry-current-main | a44db9cd16c465a57abd4ba7c2cc1b23f968d402 | #642 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #664 | feature/issue-661-auth-abuse-telemetry | e6d8cec6f96dbf27a7f9d0480848218636445cae | #661 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #716 | feature/issue-712-finance-invoice-persistence-current-main | 781387845f061e69be419bd9d38689f42a28f578 | #712 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #723 | feature/issue-719-public-growth-resolver-current-main-v2 | 5c6df9b283e6b7e1aad7bd0e6426a3698b3961fc | #719 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #332 | feature/issue-88-property-membership-access | b4b585e74b6ce5da32d6c2d860daa58cd02d41f3 | #88 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #403 | fix/issue-13-support-case-nondisclosure-current | 187dd3bd12b83130d2e3ce32c4762ad4db5aebaa | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #409 | fix/issue-13-support-case-nondisclosure-current-main | ba047404980bde659ee24f2353ca4e248a9ec02d | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #412 | fix/issue-13-support-case-nondisclosure-final | 676a47c3ae604f4b8557f9e584f58542374e7793 | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #406 | fix/issue-13-support-case-nondisclosure-latest | ba3dde6943ae40da258bcab69b83ba1aa155c52a | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #399 | fix/issue-13-support-case-nondisclosure-linear | 55fc0498ffab580a524634e9cb9078b90c214d2a | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #347 | fix/issue-225-ledger-truncate-immutability | 472cd84c39a3e22e76912909d5c27a576ff7a5c1 | #225 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #349 | fix/issue-312-dispatch-order-authorization | 55c837922e952d1e89231d34370e2c3a8f0fa85f | #312 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #367 | fix/issue-312-dispatch-order-authorization-current-main | 312faa22c76567fb89103e656162e9ae0fcbd9bc | #312 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #390 | fix/issue-312-dispatch-order-authorization-refresh | 7d0db527d4c72c2b9130c141b67fe3614106c616 | #312 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #632 | fix/issue-627-work-item-guard-execution | 51fdd369dfdce7c73983c9b6a5854f7d0e620b1a | #627 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #689 | fix/issue-631-finance-case-exposure-cap-current-main | c0a92e3d63ac255d8807eb21a591edb0d6d67618 | #631 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #658 | fix/issue-653-offline-sync-deployment-key | d74188f8e7c0170712e5a73450ccfc0d6472d9d9 | #653 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #660 | fix/issue-653-offline-sync-deployment-key-current-main | 9cf3809b091426653389c3ce27f885606e2fbac7 | #653 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #377 | test/issue-13-support-audit-isolation-concurrency-refresh | e7a6c7dbf0095330f5adda879ffcf4de6bd995d3 | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #364 | test/issue-13-support-case-audit-isolation-concurrency | d19ccb2f7bf7638a47377fc5ad60ef685ff0e5af | #13 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #365 | test/issue-282-committer-metadata | ed5fc84e5e82136025b8d608288faf43dbe9bbe6 | #282 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #398 | test/issue-326-finance-concurrency-latest | 83c24976630eeea959f2d33edd417f5bfd7fadde | #326 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #380 | test/issue-326-finance-concurrency-main | 962191106293a397f7682d170a79a3a7bb0a7286 | #326 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #410 | test/issue-326-finance-concurrency-merge-ready | b4d6be4073be02e5c3dc6cc89d104d467f61640e | #326 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #392 | test/issue-326-finance-concurrency-up-to-date | cb058dca5f329a6314dff0366acc4822b62d6034 | #326 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #290 | test/issue-55-workspace-release-verification | 5a9339bdd4a6a2cfe9bb413de9c53cb249f374b3 | #55 CLOSED | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #493 | test/issue-57-marketplace-release-verification-after-invoice-merge | fa046adc67783f768ea9e13e2c51e8bd727f0a3e | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #477 | test/issue-57-marketplace-release-verification-after-payment-merge | 1e97676d68dd41af5d161c51917364ba31f79857 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #508 | test/issue-57-marketplace-release-verification-after-playbook-merge | a4134ddfa3b9a1e21bf068467a329e4f819b9216 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #369 | test/issue-57-marketplace-release-verification-current-main | 4925abba43e14c0198543f0780b409770f12f97f | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #572 | test/issue-57-marketplace-release-verification-current-main-v4 | 6b42195528dc4d4bf3f875b41ba8ce29a36811c1 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #579 | test/issue-57-marketplace-release-verification-current-main-v5 | 80a9aae70781eabf45688e20e9772ce4ca96c9ad | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #584 | test/issue-57-marketplace-release-verification-current-main-v6 | f10d7c65556f2c29bcec483df9d7298272a63640 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #443 | test/issue-57-release-verification-current-main-2026-11-30 | c08eccc7c2b4be1dee17f2924daa36425bb19189 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #439 | test/issue-57-release-verification-main-2026-11-30 | eef0c32d1c573d9e5dbc60c5b8f209308acab533 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |
| #441 | test/issue-57-release-verification-mainline-2026-11-30 | 3d9ec7de0ba4291502e6c28b53af01c8bf51e728 | #57 OPEN | HISTORICAL | UNRESOLVED | Closed PR; no active workflow; exact tree differs from main. Preserve this ref and PR evidence; GH-005 deletion eligibility is not met. |

Second-pass result: 87 additional exact matched closed/unmerged branch heads reviewed; 87/87 tree comparisons differ from main; 0 deletion attempts; 0 active workflow runs. All 212 exact matched closed/unmerged PR records are now accounted for (125 previously documented current matches + 87 in this pass). The 11 stale observations and 16 no-PR refs remain separately tracked above.

## Post-snapshot coordinator branch — 2026-12-13

After the audit snapshot at base main d4116a38a468b999c09c81eb1a01d868e9309184 (235 refs / 611 PR records), the migration-067 coordinator task created branch docs/issue-232-migration-067-allocation and draft PR #806 from that same base. Current live inventory is therefore 236 refs / 612 PR records, with 216 exact matched PR heads (4 open PR heads: #266, #276, #803 and #806; 212 closed/unmerged). PR #806 is a new active coordinator branch after the audit snapshot; it is not part of the 87 historical branches reviewed above.


## Live branch-lifecycle refresh — 2026-12-14 (coordinator #232)

Snapshot default branch: main at `6989b27660d14c6b71a17d61fa001673d2c56426`. Complete live inventory: 9 refs (main + 8 non-default) and 3 open PRs (#839, #276, #266).

| Ref | Exact SHA | Linked PR / issue | Current disposition |
|---|---|---|---|
| `docs/issue-301-finance-current-main` | `b798942bba3eb7db1a476154c5b79513658f3244` | #842 closed; #301 open | Contract content merged in #843; Gateway deletion request #5849 submitted. |
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Draft #266 / #263 | 26 ahead / 985 behind; preserve under adopter-owned compatibility gate #626. No update or merge. |
| `feature/issue-299-service-quality-analytics` | `1d36db52a7db6a3a09a2020e836bc6e0c987cd2a` | #837 closed; #299 open | Contract content merged in #841; Gateway deletion request #5850 submitted. |
| `feature/issue-301-finance-analytics` | `57d98e3076b4d4460436166dfb313c14ff13d650` | #838 closed; #301 open | Contract content merged in #843; Gateway deletion request #5851 submitted. |
| `feature/issue-314-analytics-event-time-finality` | `014af4915784334888b1ee1fcf4d260d7cdec041` | #314 open | 104 ahead / 958 behind; its unique event-time implementation is extracted to current-main PR #839. Preserve until #839 merges and post-merge verification completes; migration 036 is not reused. |
| `feature/issue-314-analytics-event-time-finality-mainline` | `e4f172f62235dc9fb10e81e578fdee09541a3fe7` | Active PR #839 / #314 | 34 ahead / 0 behind at snapshot; preserve as the active current-main implementation branch. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | #337 open | 0 ahead / 983 behind; explicit no-delete / no-rewrite / no-reuse reservation remains in force. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | Draft #276 / #275 | 11 ahead / 12 behind; preserve under #626 external consumer compatibility gate. No producer change or merge. |

## Merged work and remaining gates

- PR #836 merged provider-supply contract; PR #841 merged service-quality contract; PR #843 merged ledger-backed finance contract. These define metric semantics but do not mark the 95 feature records accepted.
- PR #840 merged the exact issue/path authorization extension for #825. PR #844 merged the read-only Branch Maintenance workflow and regression tests; Issue #825 is closed completed. Post-merge CI/Security/CodeQL and repository verification on #844 merge SHA `f166118881d6b3a7300553602bfe3343f46a57ca` passed.
- PR #839 carries the event-time projector, migration `068_analytics_event_time_finality.sql`, summary/OpenAPI completeness, late-arrival/replay tests and a regression test pinning the canonical external outbox envelope. It is not merged at this snapshot; exact-head CI, PostgreSQL/browser and CodeQL remain the gate.
- Migration 068 is exclusively allocated to #314 by coordinator #232. Migration 069+ remains unallocated.
- #626 remains an adopter-owned evidence gate: deployed consumer inventory/version/schema and consumer-owned proof are still absent. No external sink was contacted and no test event was sent.
- Three obsolete documentation branches have exact Gateway `rest.refs.delete` requests #5849, #5850 and #5851. Their content is already present in merged PRs; deletion is pending the Gateway's terminal response. The historical #314 branch is retained until #839 merges. #266, #276 and #337 remain preserved.


## Current live branch-lifecycle inventory — 2026-12-14

Snapshot default branch: `main` at `5e2187997de04021a5a354b2b827c446fe4e43d0`. Complete inventory after deletion: 5 refs total (main + 4 non-default); search pagination exhausted. Open PRs: Draft #266, Draft #276, and documentation PR #846.

| Ref | Snapshot head SHA | Linked PR / issue | Current disposition | Evidence / next action |
|---|---|---|---|---|
| `docs/issue-232-refresh-after-839` | `9b255c59c38889aa956a3e20d58b151360fb6513` (pre-refresh snapshot; PR #846 head advances with this audit commit) | PR #846 / Issue #232 | PRESERVE_ACTIVE | Documentation-only coordinator refresh; exact Branch reservation and Base `main` recorded in #232. PR #846 is open and targets `main`; no direct main write. |
| `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Draft PR #266 / Issue #263 / gate #626 | PRESERVE_ACTIVE | 26 ahead / 987 behind. Adopter-owned external outbox consumer compatibility remains absent. Do not update, merge or activate. |
| `feature/issue-337-order-approved-variations` | `efd320e45da6438eca91dae0ccd408324979f079` | Issue #337 | PRESERVE_ACTIVE | 0 ahead / 985 behind; explicit no-delete / no-rewrite / no-reuse reservation remains in force. |
| `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` | `a89d79b5123d10df9081cc844ce7585670ad201d` | Draft PR #276 / Issue #275 / gate #626 | PRESERVE_ACTIVE | 11 ahead / 14 behind. Exact-head repository checks are recorded in #276, but adopter-owned compatibility evidence is still missing. Do not update, merge or activate. |

## Retired branch evidence — Issue #314

- Ref: `feature/issue-314-analytics-event-time-finality`.
- Retired head: `014af4915784334888b1ee1fcf4d260d7cdec041`; expected default SHA: `5e2187997de04021a5a354b2b827c446fe4e43d0`.
- Issue #314 is closed completed. PR #833 merged event-time policy primitives; PR #839 merged the still-valid projector, summary, rebuild, migration 068, PostgreSQL coverage, worker documentation and OpenAPI. Migration 036 was obsolete and intentionally not replayed.
- Initial Gateway GH-005 request #5856 failed closed with `BRANCH_CONTENT_NOT_PRESERVED`. After inspecting the exact differences and removing the branch SHA from the open coordinator Issue #232, the user-authorized follow-up request #5889 completed with `lifecycle_disposition=DISCARD` and `confirm_unique_content_discard=true`.
- Gateway result: [request #5889](https://github.com/mojtaba-arvin/github-agent-gateway/issues/5889), [Apply run #49284694243](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49284694243). It reported `status=ok`, `expected_sha_guard=true`, `atomic_sha_guard=false`, `branch_inventory_complete=true`, `open_issue_inventory_complete=true`, `active_workflow_inventory_complete=true`, `unique_content_discarded=true`, `history_only=true`, `archive_tag_used=false`, and `deleted_ref=...`.
- The 12 discarded unique paths were: `apps/api/cmd/analytics-rebuild/main_test.go`, `apps/api/cmd/analytics-worker/main_test.go`, `apps/api/cmd/migrate/main.go`, `apps/api/internal/analytics/time_policy.go`, `apps/api/internal/analytics/time_policy_test.go`, `apps/api/internal/analytics/worker.md`, `apps/api/internal/marketplace/analytics_event_time_test.go`, `apps/api/internal/marketplace/analytics_projection_test.go`, `apps/api/internal/marketplace/mvp_http_test.go`, `apps/api/migrations/036_analytics_event_time_policy.sql`, `docs/analytics/api-v1.md`, and `packages/contracts/openapi.v1.json`. These are superseded branch snapshots; migration 068 and the current-main implementation remain intact.
- Independent read-back: the complete branch list contains no such ref; page 2 is empty; fetching `README.md` at that ref returns 404. No active workflow or open PR depended on the branch.

## Merged work and remaining gates

- PR #839 merged at `5e2187997de04021a5a354b2b827c446fe4e43d0`; Issue #314 is closed and the historical branch is retired.
- PRs #836/#841/#843 define provider-supply, service-quality and finance metric contracts. They do not mark any feature accepted.
- PRs #840/#844 merged the exact protected-path authorization and read-only Branch Maintenance fix. Issue #825 is closed.
- #626 remains an adopter-owned evidence gate. No production sink was contacted and no test event was sent. Preserve #266/#276.
- #337 remains protected by its explicit no-delete/no-rewrite/no-reuse reservation.
- PRICE-004 / #340 implementation is merged and post-merge verification is complete; maintainer feature acceptance remains separate.

