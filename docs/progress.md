## 2027-01-01 — TRUST-004 order contact relay integration

- PR #1223 (branch `work/issue-322-execution`) adds the provider-neutral masked relay integration for issue #322: migration 104, customer/professional purpose-specific consent, professional grant-source enforcement, order-scoped resolution, transactional consent/contact-version revalidation, idempotency, rate limits, active-session cap, revoke/abuse paths, metadata-only audit and retention cleanup.
- The API contract is documented in `packages/contracts/openapi.v1.json`; HTTP routes return only masked provider addresses and fail closed when no relay service is configured.
- The API process now runs periodic relay retention cleanup. Migration 104 is registered in the production migration runner.
- PostgreSQL tests cover both participant consents, contact mutation and consent revocation between reservation and activation, provider cleanup, revocation and retention deletion. HTTP tests cover masked-only output, authentication and fail-closed behavior.
- Production remains intentionally disabled: this repository has no production masked-relay provider adapter or approved current customer/professional consent policies. No direct phone/email fallback, provider credentials, consent wording or retention duration was invented. TRUST-004 is not accepted and issue #322 remains open until those deployment prerequisites and provider contract tests are complete.
- Auto Merge is enabled on PR #1223. An initial CI attempt identified a missing test import and the migration registry omission for migration 104; both were corrected. The latest CI/Security run is pending.

## 2027-01-01 — MSG-004 shared order-chat status

- PR #1209 merged Support authorization / migration 101 into protected `main` at `45a6b50ae78c770daf909c4bdc276a1a0a97c410`; Issue #1208 is closed and its execution branch is absent.
- PR #1212 merged per-order/per-identity send and read/SSE quotas into protected `main` at `5b7fc9ecdedfaf77a7cec670920e53bba7470201`; Issue #1210 is closed. Exact-head and post-merge main checks passed. GitHub auto-deleted the execution branch. Gateway's read-only ref lookup returned `GITHUB_NOT_FOUND` (the request had `contents:read`, not `contents:write`); no Gateway mutation occurred and the branch inventory at that point contained only `main`.
- PR #1213 merged policy-bound order-chat retention cleanup into protected `main` at `d1b24309a6518429817102ddde67876f25200a2f`; Issue #1211 is closed. Exact-head and post-merge main checks passed, including Go race tests, PostgreSQL/Browser integration, Full Compose, production image build and CodeQL. GitHub auto-deleted the execution branch. Gateway's read-only ref lookup returned `GITHUB_NOT_FOUND`; no Gateway mutation occurred because the ref was already absent.
- Issue #1214 / PR #1215 is terminal: Support read-quota isolation regression tests merged at `64dcf1310b8c38c8c0666b0a8c4af43fb76d38e0`; Issue #1214 is closed and `work/issue-1214-execution` was automatically deleted. Exact-head CI #53131797357 / Security #53131797450 and post-merge main CI #53132204825 / Security #53132204789 passed. Coordinator #232 released the #1214 allocation in comment #8283096085.
- Support access remains explicit and transaction-bound: global `support:order_chat:read` / `support:order_chat:send` actions plus active same-tenant per-order grants; the operator grant action is `order_chat:support:grant`. Support access preserves participant and lifecycle checks and is not role-only.
- MSG-004 remains unaccepted until feature acceptance and production provider activation are separately verified. No live vendor credentials or retention/rate-limit defaults are enabled.

---

## 2026-12-31 — Platform capability matrix acceptance

- Main baseline for the protected acceptance transaction: 858f10e4c8576ea3ee072b2ce8551ba715836ef6.
- Feature inventory after this transaction: 95 records; 52 maintainer-accepted and 43 still pending. This checkpoint supersedes the earlier 51/95 messaging checkpoint below.
- PLAT-005 is maintainer-accepted after review of the immutable market/locale/adapter capability matrix, typed fail-closed resolution, exact locale/market matching, RTL direction, and representative currency/timezone/adapter fixtures. Implementation PR #229 and documentation PR #440 are merged.
- PR #229 exact-head CI #45796430954, Security #45796430132 and Work Item Guard #45796431746 passed. PR #440 CI #46361834821, Security #46361834874 and Work Item Guard #46361834793 passed. Current main Repository Verification #52978384491 and Security #52978384370 passed.
- PLAT-001 and PLAT-002 dependencies were already accepted. No provider credential, default adapter or production integration was enabled.
- Remaining work stays feature-scoped; the feature ledger is authoritative and unaccepted records remain false.

---

## 2026-12-31 — M8 Messaging acceptance and Trust restore rehearsal

- Main baseline for the protected acceptance transaction: 7ed5babc0165991a2cfc05afb7cd17b13afcf5cd.
- Feature inventory after the acceptance transaction: 95 records; 51 maintainer-accepted and 44 still pending. This checkpoint supersedes the older dated inventory snapshots below.
- Messaging: PR #1194 adds dedicated PostgreSQL 17 tests for transactional outbox, lease fencing, bounded retry/dead-letter and idempotent consumer effects. PR #953 provides the provider-neutral notification publisher and HTTPS adapter; PR #1057 completes migration 079, durable transactional preferences, same-transaction notification producers and the default-off worker composition. MSG-001, MSG-002, MSG-003 and MSG-005 are recorded as accepted in the protected feature-ledger transaction. MSG-004 chat (#298) and MSG-006 voice (#300) remain active and unaccepted.
- Delivery boundary: notification delivery remains disabled by default; no provider endpoint/token is configured, no marketing producer is enabled, and transactional preferences do not grant marketing consent.
- Trust restore rehearsal: PR #1195 adds a deterministic CI rehearsal for incident/credential evidence metadata and audit history, encrypted evidence-volume objects and a test key ring. It verifies restored decryption, fail-closed behavior without the historical key and audited post-restore re-encryption. This is not off-host or production backup/restore evidence.
- Verification: PR #1194 exact-head CI #52973312909 and Security #52973312886 passed; its post-merge main CI #52973844991 and Security #52973845026 passed. PR #953 CI #50523036963 / Security #50523037027 and PR #1057 CI #51738631372 / Security #51738631341 passed. PR #1195 exact-head CI #52975841970 and post-merge main CI #52976265774 / Security #52976265970 passed.
- Remaining external Trust gate: #318 / #502 still require adopter-approved retention/deletion policy, off-host backup expiry, coordinated production restore and operational key-retirement evidence. No legal or retention defaults were invented.
- Branch hygiene: repository delete_branch_on_merge is enabled. Merged implementation branches were automatically removed; the final post-merge inventory is main only. No repository protection or settings were weakened.

---

## 2026-12-28 — SUP-004 operator-raised request implementation and branch cleanup

- **Issue / PR / main:** Issue #307 closed after PR #1141 merged into protected `main` at `2b330ec471d630f6d903f6567c76378ae11bf441`.
- **Completed foundations:** module-private escalation service PR #582; shared PostgreSQL policy/candidate/team/audit/outbox/approval integration #591 / PR #645; provider delivery/retry #245 / PR #1057; documentation reconciliation PR #1140; operator-raised request integration PR #1141.
- **Implementation:** distinct least-privilege `support:escalation:request` grant; `POST /v1/support/escalation/requests` with required `Idempotency-Key`; current same-tenant policy/case validation; immutable request reason; operator-attributed candidate-created audit; atomic candidate/audit persistence; exact replay and changed-payload conflict handling.
- **Safety boundary:** request creates a pending candidate only. It does not change case status, priority or assignment and does not create an outbox intent or notification. Existing approval and approved-template notification gates remain unchanged. No default request grants are issued.
- **Verification:** PR-head CI [#52264856966](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264856966), Security [#52264857025](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264857025), Branch name enforcement [#52264856961](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264856961), Commit identity [#52264857157](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52264857157), and PR dependency review passed. Exact post-merge main CI [#52265458695](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52265458695) and Security [#52265458926](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52265458926) also passed on the merge SHA.
- **Branch cleanup:** `work/issue-307-execution` was automatically removed by the existing `delete_branch_on_merge=true` setting. The two superseded documentation refs from closed PRs #1138/#1139 were deleted through Gateway GH-005 requests #18510 and #18513; execution runs [#52266686975](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266686975) and [#52266761359](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/52266761359) each returned DELETE 204 and exact-ref read-back 404. The complete inventory returned to `main` only. No repository settings or branch protections were changed.
- **Feature acceptance:** `feature_list.json` is unchanged. SUP-004 remains `passes=false` and `verified_by=null`; implementation completion does not claim separate maintainer acceptance.
- **Current documentation follow-up:** PR #1143 merged at `23c4e7b3e051b9739487d43bf68d99e7fdac11f7`; its audit branch was auto-deleted. Issue #1142 continues with a final status-wording correction on the re-created `work/issue-1142-execution` branch from that main SHA; it is the only temporary non-default ref and is documentation-only. No product implementation branch or open product PR remains; PR #1144 will auto-delete this branch on merge.

---

## 2026-12-28 — SUP-004 documentation reconciliation

- **Issue / PR:** #307 / PR #1140 on `work/issue-307-execution`, based on current `main`.
- **Scope:** documentation-only clarification of the operator-raised escalation-request boundary and reconciliation of the shared integration queue.
- **Preservation:** PR #1139 was closed unmerged after its feature-ledger path failed the exact Issue-scoped acceptance guard. Its useful documentation changes were transferred; `feature_list.json` is excluded and no `passes`/`verified_by` field changed.
- **Acceptance:** SUP-004 remains unaccepted (`passes=false`, `verified_by=null`). This documentation PR does not claim implementation completion.
- **Dependencies:** shared PostgreSQL persistence/audit/outbox/grants/routes remain coordinated through #232 and #591; provider delivery/retry/unknown-outcome remains #245.

---

## 2026-12-28 — SUP-003 approved support knowledge base

- **Issue / PR:** #305 / #1136; Issue #305 closed after exact-main verification.
- **Merge:** `9351530c55228b1b041b1c13e43b670658b0d2c7` on `main`; canonical execution branch `work/issue-305-execution` was automatically deleted.
- **Implementation:** tenant-private and platform-scoped versioned articles; explicit support-agent and platform grants; independent review and publication; self-approval prevention; immutable published revisions; optimistic expected-revision writes; explicit supersession audit; retirement; published-only market/locale retrieval; module-owned `SupportKnowledgeRetriever` boundary; no-store HTTP routes and OpenAPI contracts.
- **Safety:** read-only agents see published revisions only; authors/reviewers/publishers can inspect current working revisions; cross-tenant IDs return not-found; search has no cache or draft fallback; retrieval storage failure is explicit unavailable; publication and audit are atomic; failed publication preserves the prior published revision.
- **Audit boundary:** mutation events store actor, reason, revision references, policy version and content hash, not article bodies. Read/export auditing is not enabled because no repository policy defines its scope/retention. No feature acceptance field was changed by the implementation.
- **Exact-head evidence:** PR CI #52246946115 and Security #52246946143 passed. Post-merge main CI #52247465059 passed Repository verification, PostgreSQL/browser integration, production container builds, Full Compose and final verify; post-merge Security #52247464996 passed all applicable CodeQL jobs.
- **Follow-up:** SUP-004 is tracked by #307; its specification/feature record were aligned by PR #1137 at `dde1815498c113bea0df5105bdb433e6f6921b37`. Shared implementation paths remain unallocated pending fresh exact-main inspection and #232 allocation.

---

## 2026-12-27 — DISP-006 configured ranking and fairness

- **Issue / PR:** #331 / Draft PR #1113 on `work/issue-331-execution`.
- **Migration order:** #313/086 and durable release-guard migrations 087–090 are merged on `main`; DISP-006 ranking is migration 091.
- **Implementation:** tenant/market/category-scoped immutable ranking configuration; append-only create/supersede audit; tenant-scoped outbox; ranking version pinning; availability-slack, booking-load and offer-exposure evidence; starvation/concentration controls; deterministic bounded exploration; stable provider-ID fallback.
- **Safety boundary:** ranking runs only after hard eligibility and Trust filters and cannot widen the candidate set. Verified skill remains a hard gate, not a score; skill-fit, distance and quality weights remain zero until differentiated or canonical evidence exists. No implicit weights or fairness thresholds are introduced.
- **History semantics:** exposure counts use the configured exposure window while last-offer history spans the longer of exposure and starvation windows. Missing legacy timestamps independently disable exposure scoring/exploration and starvation inference for the affected windows.
- **Test reconciliation:** candidate and dispatch-offer fixtures apply release guards 089/090 before ranking migration 091; the offer fixture skips replay of migration 018 when the newer strategy schema is already installed, preserving the 085/091 guard; growth recurrence fixture preserves the 086 skip and skips 091 only when its schema is already installed. Exact-head CI is pending.

---

## 2026-12-27 — DISP-004 dispatch strategy and reassignment

- **Issue / PR:** #329 / draft PR #1112 (`work/issue-329-execution`).
- **Implemented:** immutable versioned strategy configuration and audit; round-pinned strategy versions; immutable candidate evidence; aging-first fairness ranking (oldest last booking, then 30-day booking load, then stable provider ID); broadcast, sequential and customer-choice offer lifecycles; sequential advancement after decline/expiry with live eligibility and trust rechecks; order-owner-only customer choice with one immutable selection per round; transactional timeout/cancellation/delay release; bounded reassignment; transactional replacement booking and assignment.
- **Persistence/API:** migration `085_dispatch_strategies_reassignment.sql`; customer-choice GET/POST contract in `packages/contracts/openapi.v1.json`; architecture decision `docs/adr/0013-dispatch-strategy-and-reassignment.md`; lifecycle specification in `docs/specs/marketplace-core.md`.
- **Validation at implementation code head `bfbde82c9e0d9235a81abd4ed82421803b0d2e6c`:** CI run `52009551775` succeeded, including repository verification and race tests, Full Compose verification, PostgreSQL/browser integration, and production container image builds. CodeQL (Go, JavaScript/TypeScript, Python), dependency review, Work Item Guard, branch-name enforcement and commit-identity checks also passed. Mobile build jobs were correctly skipped because this change does not touch mobile targets.
- **Branch cleanup:** temporary CI alias `ci/issue-329-rerun-002` was removed through the Gateway workflow; the subsequent Git ref read-back returned 404. The implementation branch remains until PR merge.
- **Remaining:** rerun required checks after this progress-document update, merge PR #1112, verify the merged state on `main`, close #329, delete the implementation branch through Gateway and verify its removal. Then re-inventory the repository and continue with the next independent actionable issue; this PR does not mark W4 or the repository complete.

---
## Current live snapshot — 2026-12-25 (main c32212ed65533361453880a4ce7a44fdff1286a5)

This dated section supersedes the earlier December 25 snapshot below. It is based on a fresh one-page GitHub REST inventory and exact-head check-run reads at 2026-12-25 07:12 UTC. Historical records remain below unchanged.

### Repository inventory

- Default branch: `main` at `c32212ed65533361453880a4ce7a44fdff1286a5`.
- Branch inventory: 10 refs total, 9 non-default refs. The nine refs are listed below; the temporary Issue #1062 documentation branch is included separately from the eight pre-existing work branches.
- Open pull requests: 6 — #1006, #1024, #1029, #1031, #1047 and #1064.
- Open Issues excluding PRs: 93. The API response contains 99 open issue/PR records in total.
- Repository metadata confirms `allow_auto_merge=true` and `delete_branch_on_merge=true`.
- Current-main CI run #51741975089 and Security run #51741975088 completed successfully on exact main SHA `c32212ed65533361453880a4ce7a44fdff1286a5`.
- The current feature inventory remains 95 records / 4 accepted (FIN-001–004). No feature acceptance field was changed in this execution.

### Open PRs and exact-head evidence

| PR | Exact head / base SHA | Exact-head verification and disposition |
|---|---|---|
| #1006 | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` / stale `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | Repository Verification, verify, CodeQL/Security and Commit Identity passed. Work Item Guard failed because the diff changes protected `.github/workflows/bootstrap-cancel-closed-pr-runs.yml`. PostgreSQL/browser, production-image, Full Compose and mobile lanes were skipped. Draft; preserve until a trusted exact-path guard route exists. |
| #1024 | `709721c770ef6fd493ff922397d64be082c58b3e` / stale `3799464a70a848a440d0fe3a358590d08194949b` | Verify, CodeQL and Commit Identity passed. Work Item Guard failed because the PR records PRICE-004 acceptance outside the current issue-scoped trusted path. PostgreSQL/browser, production-image, Full Compose and mobile lanes were skipped. Draft; no acceptance field changed. |
| #1029 | `e220a556ee4c4ae703d283087e6bf6679348c61a` / stale `39f8015308bc76aca91e1c07a40494ece66d03bc` | Verify, CodeQL and Commit Identity passed. Work Item Guard failed on protected `scripts/template_update_authorization.py`; the v0.2.23 source is not in the target's pinned Gateway v0.2.0 GH-021 source allowlist. PostgreSQL/browser, production-image, Full Compose and mobile lanes were skipped. Draft; preserve its branch family. |
| #1031 | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` / stale `39f8015308bc76aca91e1c07a40494ece66d03bc` | Verify, CodeQL and Commit Identity passed. Work Item Guard failed: the PR directly changes Gateway-owned child artifacts and its v0.2.25 source is not accepted by the target's pinned GH-021 catalog. PostgreSQL/browser, production-image, Full Compose and mobile lanes were skipped. Draft; preserve until a valid Gateway Preview/Apply transaction and target read-back exist. |
| #1047 | `8192d505913caab528c3dc7fa14f8f5ae40bca65` / `c32212ed65533361453880a4ce7a44fdff1286a5` | Current-main merge commit added to the branch without path conflicts. Work Item Guard #51745131915 and Commit Identity #51745137815 passed; Dependency Review passed. Repository Verification and PostgreSQL/browser integration are in progress; production image builds are queued; Security/CodeQL are in progress. Mobile lanes were skipped. Migration 080 is registered after main's migration 079 in this PR only; do not merge until exact-head checks finish. |
| #1064 | `2ccaca3e806fd94ba4f69da13ca88c33e04584e8` / `c32212ed65533361453880a4ce7a44fdff1286a5` | Work Item Guard #51745188768 and Commit Identity #51745188653 passed; Dependency Review passed. Repository Verification, PostgreSQL/browser integration and production-image builds are in progress; Security/CodeQL are queued. Mobile lanes were skipped. This is the Analytics-only regional provider-supply consumer for #1059. |

A green verify/CodeQL result does not override a failed Work Item Guard. Skipped lanes are not passes. Neither #1047 nor #1064 is merge-ready until all required exact-head checks complete and the current PR head is re-read.

### Complete branch inventory and lifecycle disposition

| Ref | Exact SHA | Linked work / current disposition |
|---|---|---|
| `chore/issue-962-template-update-0-2-20` | `a525301381c027d70ea82544a2c13386e9b2a504` | Historical #962 v0.2.20 transaction. Its managed-path content is not yet proven identical to the newer transaction; retain until the template source/authorization path is reconciled and content is preserved. |
| `chore/issue-962-template-update-0-2-23` | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Active PR #1029; protected-path Guard failure and pinned Gateway source mismatch. Preserve. |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical PR #963 closed unmerged; its 29-path managed/template diff contains unique content not yet reconciled. Preserve; do not discard based on age or closed PR state. |
| `chore/issue-1030-template-update-5ee42534d48b` | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Active PR #1031; Gateway child ownership and pinned-source gates remain unresolved. Preserve. |
| `docs/issue-1019-accept-price-004` | `709721c770ef6fd493ff922397d64be082c58b3e` | Active Draft PR #1024; exact acceptance evidence exists, but Work Item Guard rejects the existing-feature mutation. Preserve. |
| `docs/issue-1062-reconcile-live-progress-2026-12-25` | `c32212ed65533361453880a4ce7a44fdff1286a5` | This documentation-only reconciliation branch. Merge after exact documentation read-back; repository auto-delete-on-merge is enabled. |
| `feature/issue-330-regional-capacity-and-supply-forecasts` | `8192d505913caab528c3dc7fa14f8f5ae40bca65` | Active PR #1047. Current main is merged into the branch; capacity tests and migration 080/runner registration are under exact-head CI. Preserve until merge and Issue closure. |
| `feature/issue-1059-regional-provider-supply-projection` | `2ccaca3e806fd94ba4f69da13ca88c33e04584e8` | Active PR #1064. Exact main base; coordinator #232 allocated Analytics-only paths in comment 8059324481 after #1058 merged. Preserve until merge and Issue closure. |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Active Draft PR #1006; protected workflow edit lacks an exact trusted base-branch authorization. Preserve. |

No branch was deleted during this checkpoint. The eight pre-existing refs are either attached to active PRs/issues or contain unique, unreconciled content. GH-005 must be run only after the relevant PR/Issue work is terminal and exact changed-path preservation is proven.

### Dependency and migration order

- #947 / migration 076 and #297 / Analytics market-level provider-supply foundation are merged.
- #966 / migration 077, #306 / migration 078 and #245 / migration 079 are present in the current main migration registry. Migration 079 is therefore no longer a blocker for #330.
- #330 / PR #1047 owns migration 080 and its runner registration. The PR branch now contains the exact current main commit as a second parent; migration 080 remains outside protected main until exact-head validation and merge.
- #1058's canonical provider service-area lifecycle producer is merged in current main. Coordinator #232 allocated the regional Analytics consumer paths to #1059 in comment 8059324481; PR #1064 is the implementation.
- #1063 remains downstream of both #330 and #1059. Its demand input must come from an existing approved canonical Analytics projection; do not query operational order/provider tables or fabricate history.
- The pending-work state Issue #873 remains machine-owned and was not edited.

### Protected-path authorization status

- The maintainer explicitly authorized autonomous resolution of repository-owned blockers in the current execution instruction. The stale `needs-human` labels were removed from #1019, #1020 and #1051, and comments 8059356177, 8059356706 and 8059355574 record that no additional owner decision is pending.
- #1026/#1051 still have a technical, self-referential bootstrap gap: the trusted base-branch Work Item Guard has no current exact issue/branch route for modifying its own protected authorization policy. Do not bypass the Guard, reuse closed #279/#581 branches, or push directly to main. Continue independent work while preserving the affected PRs.
- #933/#764 remain the narrow Bootstrap/Gateway adoption authorization path. The target's pinned Gateway v0.2.0 GH-021 catalog does not accept the v0.2.23 or v0.2.25 sources currently bound by #1029/#1031. Do not edit Gateway-owned child artifacts directly or fabricate Preview/Apply evidence.
- #1005/#1006 remains blocked by the same kind of protected-path bootstrap for `.github/workflows/bootstrap-cancel-closed-pr-runs.yml`; green ordinary CI does not authorize the workflow change.

### Gateway qualification and cleanup evidence

- Fresh GH-022 request `marketplace-gh022-20261225-1105` completed with terminal status `ok` and `qualified=true`.
- Exact target: repository ID `1463819374`, `mojtaba-arvin/ai-service-marketplace`.
- Exact Gateway pin: `mojtaba-arvin/github-agent-gateway@3a4c433942f0f35d253efb3114a7ec351d3f075b`, Skill `0.2.0`, App ID `6081322`, installation ID `189590100`.
- Required GH-005 installation permissions were verified: Contents:write, Administration:read, Pull requests:read, Issues:read and Actions:read. Qualification attestation SHA-256: `63a11fb06bc3ae8dec529e628e897690007a584b9b423a05eb157d8f15a55326`.
- No GH-005 deletion request has reached terminal success in this execution; no ref-absence read-back is claimed. The exact branch SHAs and lifecycle dispositions above are retained for subsequent per-ref Gateway cleanup after merge/reconciliation.

## Historical live snapshot — 2026-12-25 (main 8740698dee2793fab96dbd7601dbb0a691dc3f09)

This is the authoritative live snapshot after PR #1050 merged. Historical snapshots below are retained for provenance.

### Repository inventory

- Repository: public `mojtaba-arvin/ai-service-marketplace`; protected default branch `main` at `8740698dee2793fab96dbd7601dbb0a691dc3f09`.
- Complete branch inventory: one REST page (`per_page=100`) returned 10 refs including `main`; nine pre-existing non-default refs are listed below. The temporary Issue #1052 documentation branch was created from this exact main SHA and is expected to be auto-deleted when its PR merges (`delete_branch_on_merge=true)).
- Open PRs: 6 — #1001, #1006, #1024, #1029, #1031 and #1047.
- Open Issues excluding PRs: 99 at audit time, including tracking Issue #1052; #1052 closes when its documentation PR merges.
- Feature inventory: 95 records / 4 accepted (FIN-001, FIN-002, FIN-003, FIN-004). PR #1050's AN-001 implementation evidence is merged, but acceptance fields remain unchanged pending the maintainer decision in #1051.
- Repository settings read-back: `allow_auto_merge=true`, `delete_branch_on_merge=true`; no current open PR has Auto-merge enabled in the live PR API read-back.
- Current-main checks on exact SHA: `verify`, Repository Verification, PostgreSQL/browser integration, production container image builds, and CodeQL Python/Go/JavaScript all succeeded. Dependency Review was skipped for this event (not a pass). The pending-work state rebuild was still in progress at audit time.
- PR #1050 merged at this main SHA; no feature acceptance fields were changed.

### Open PRs and exact-head status

| PR | Exact head / base SHA | Current evidence and disposition |
|---|---|---|
| #1001 | `1a092abe9166404d2b4ff8f18a507a6de8e6d457` / `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | Open, non-draft, GitHub reports `mergeable=false`; base is 15 commits behind main. Verify, PostgreSQL/browser integration, Full Compose, production image builds, Security/CodeQL and Work Item Guard passed on exact head; mobile build lanes were skipped. Merge remains blocked by #297/migration 076, #966/migration 077 and required human financial-ledger migration review. No Auto-merge. |
| #1006 | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` / `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | Draft; base 15 commits behind main. Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#50982605849) because the PR changes protected `.github/workflows/bootstrap-cancel-closed-pr-runs.yml` without a trusted maintainer authorization. Mobile, PostgreSQL/browser and production-image lanes were skipped. Preserve; no bypass or Auto-merge. |
| #1024 | `709721c770ef6fd493ff922397d64be082c58b3e` / `3799464a70a848a440d0fe3a358590d08194949b` | Draft; base 9 commits behind main. Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#51307889898) for protected PRICE-004 acceptance writes. #1026 owns the reusable maintainer authorization design. Acceptance remains unchanged; no Auto-merge. |
| #1029 | `e220a556ee4c4ae703d283087e6bf6679348c61a` / `39f8015308bc76aca91e1c07a40494ece66d03bc` | Draft; base 8 commits behind main. Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#51322642915) on protected `scripts/template_update_authorization.py`. Bootstrap v0.2.23 source `41b015994c617fd1921d79c96daf1fc04fef08c6` is absent from the target's exact pinned Gateway 0.2.0 GH-021 allowlist. No valid Preview/Apply; preserve with historical #962 refs. |
| #1031 | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` / `39f8015308bc76aca91e1c07a40494ece66d03bc` | Draft; base 8 commits behind main. Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#51335335729). It directly edits Gateway-owned `.github/agent-gateway.json` and `.github/agent-gateway-skill.json`, contrary to #1030; the manifest claims `INSTALLED_QUALIFIED` before the three child operations and target read-back are verified. Source v0.2.25 is not accepted by the target's pinned GH-021 catalog. Preserve; no Preview/Apply or Auto-merge. |
| #1047 | `275a3d9ed963e533e854907afa0316f155aa12ea` / `3c8e4b97590d719fba322dd734f716ccd501e5ae` | Draft; base 1 commit behind main. Exact-head verify, PostgreSQL/browser integration, production image builds, Security/CodeQL, Work Item Guard and Commit Identity passed; mobile lanes were skipped. Merge remains explicitly sequenced after #245/migration 079; this PR implements the next #330/migration 080 slice. Keep draft and preserve; do not merge early or enable Auto-merge. |

A successful Verify or Security run does not override a failed Work Item Guard. Skipped lanes are not passes. No PR is currently merge-ready under its issue contract.

### Complete pre-existing branch inventory and lifecycle disposition

| Ref | Exact SHA | Linked work / disposition |
|---|---|---|
| `chore/issue-962-template-update-0-2-20` | `a525301381c027d70ea82544a2c13386e9b2a504` | Historical #962 transaction superseded by the v0.2.23 preparatory branch. Preserve until the replacement transaction is terminal and all unique content is reconciled; do not delete while #1029 remains unresolved. |
| `chore/issue-962-template-update-0-2-23` | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Active PR #1029; protected-path guard failure and pinned-source mismatch. Preserve. |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical PR #963 closed unmerged; unique managed-path changes remain un-reconciled. Preserve; do not discard based only on age or closed PR state. |
| `chore/issue-1030-template-update-5ee42534d48b` | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Active PR #1031; Gateway child ownership and protected-path/source gates remain unresolved. Preserve. |
| `docs/issue-1019-accept-price-004` | `709721c770ef6fd493ff922397d64be082c58b3e` | Active PR #1024; acceptance update blocked by #1026 maintainer authorization. Preserve. |
| `feature/issue-306-order-escrow-holds` | `97be343539c76cc5e3dc1267215e015d9edc1b44` | Legacy alias of `work/issue-306-execution`; comparison confirms it is 12 commits behind the canonical branch with no unique commits. #306 explicitly retains it until PR #1001 merges and replacement preservation is verified. A previous GH-005 attempt (#14207) failed `BRANCH_CONTENT_NOT_PRESERVED`; no deletion occurred. Preserve until the replacement merge. |
| `feature/issue-330-regional-capacity-and-supply-forecasts` | `275a3d9ed963e533e854907afa0316f155aa12ea` | Active PR #1047; exact-head checks pass, but merge is sequenced after #245/migration 079. Preserve. |
| `work/issue-306-execution` | `1a092abe9166404d2b4ff8f18a507a6de8e6d457` | Active PR #1001; migration 078 and human financial-ledger review gates remain. Preserve. |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Active PR #1006; protected workflow edit lacks maintainer authorization. Preserve. |

The temporary Issue #1052 documentation branch is not part of the nine pre-existing refs above; repository auto-delete-on-merge is enabled and its ref is expected to disappear with the merged documentation PR. Issue #873 remains machine-owned and was not edited.

### Dependency graph and human decision gates

- Provider lifecycle policy #947 / canonical event contract #87 must resolve traffic classification, global-versus-market lifecycle scope, and re-verification/reactivation ordering before #297 can complete migration 076.
- Saved-address response snapshot retention #970 requires an owner decision on storage permission, retention/erasure and encryption/key management before #966 can complete migration 077.
- #297/076 and #966/077 precede #306/078. #306 also requires human review of its financial-ledger migration; PR #1001 must not merge before all three gates pass.
- #306/078 precedes #245/079. #245 owns the next notification worker/preferences migration and shared-path allocation through coordinator #232.
- #245/079 precedes #330/080; PR #1047 is intentionally held behind that sequence.
- #1026 and #1051 are maintainer decisions for narrow, issue-scoped `feature_list.json` acceptance updates. No acceptance field may be changed until the exact policy path and maintainer authorization are in force.
- #933/#764 own the protected Bootstrap/Gateway adoption authorization. No agent may self-apply `needs-human`, bypass the Work Item Guard, or directly edit externally-managed Gateway child files.
- #1005/#1006 requires a protected workflow authorization path; ordinary branch naming or green Verify checks do not authorize a `.github/workflows/**` edit.
- #958 remains a triage-only CI queue investigation; it does not authorize runner-size, billing, secrets, quota, or branch-protection changes.

### Gateway qualification and branch deletion

- Target Gateway config and Skill lock agree on public `mojtaba-arvin/github-agent-gateway`, immutable ref `3a4c433942f0f35d253efb3114a7ec351d3f075b`, Skill version `0.2.0`.
- Fresh GH-022 request #14904 completed successfully (Apply run #51668457169): target repository ID `1463819374`, App ID `6081322`, installation ID `189590100`, and the required permission set for GH-005 were verified. Qualification attestation SHA-256: `63a11fb06bc3ae8dec529e628e897690007a584b9b423a05eb157d8f15a55326`.
- Live Gateway main at audit time was `2396faf4c153a1b1627f152e4d4619680dd09bf2`, version `0.3.12`. Its current catalog registers GH-005 as live-verified with a documented non-atomic GitHub delete-ref limitation; the target's pinned 0.2.0 skill also defines GH-005. The exact operation was not invoked because no branch currently satisfies its lifecycle disposition and replacement-preservation guards.
- No branch was deleted. The alias branch is explicitly retained until PR #1001 merges; the template and acceptance branches remain tied to unresolved policy/authorization or unique-content reconciliation. Re-evaluate each ref after its dependency reaches a terminal state.


## Historical live snapshot — 2026-12-24 (main ca8c7a226e8eefbe5f629760f1f7357ef7d45e40)

Historical snapshot retained for provenance; superseded by the current live snapshot dated 2026-12-25 above.

### Repository inventory

- Protected default: `main` at `ca8c7a226e8eefbe5f629760f1f7357ef7d45e40`.
- Complete live inventory after creating this documentation task: 10 refs total / 9 non-default; one REST page (`per_page=100`) returned all refs. The tenth ref is this Issue #1045 documentation branch and carries this snapshot.
- Open pull requests: 5 — #1001, #1006, #1024, #1029 and #1031.
- Open Issues excluding PRs: 98 (GitHub issue search returned 98 results, including this documentation Issue #1045).
- Feature inventory: 95 records / 4 accepted (FIN-001, FIN-002, FIN-003, FIN-004). No acceptance fields were changed.
- PR #1044 merged by squash at `ca8c7a226e8eefbe5f629760f1f7357ef7d45e40` on 2026-12-23 20:35:00 UTC. Its exact-head CI #51431673017, Security #51431673090, Work Item Guard #51431666731 and Commit Identity #51431672972 all passed. Issue #1043 closed automatically; its source branch is absent from the current branch inventory.
- Post-merge main CI #51432174218 passed on exact main SHA. Main Security #51432174088 is still in progress at the time of this snapshot; do not call the post-merge main validation fully green until it completes.

### Open PRs and exact-head status

| PR | Exact head / base SHA | Current evidence and disposition |
|---|---|---|
| #1001 | Head `1a092abe9166404d2b4ff8f18a507a6de8e6d457`; base `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | Verify, PostgreSQL/browser integration, Full Compose, production image builds, Security/CodeQL, Work Item Guard and Commit Identity passed on the recorded head. GitHub reports `mergeable=false`; base is stale. Keep open: migration 078 follows #297/076 and #966/077; financial-ledger migration review remains mandatory. No Auto-merge. |
| #1006 | Head `fa2130042d8a301b5b4119b8027afc6fa8e78a63`; base `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#50982605849) because the PR modifies protected `.github/workflows/bootstrap-cancel-closed-pr-runs.yml` without trusted-base authorization. Preserve; no bypass and no Auto-merge. |
| #1024 | Head `709721c770ef6fd493ff922397d64be082c58b3e`; base `3799464a70a848a440d0fe3a358590d08194949b` | Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#51307889898): PRICE-004 acceptance writes are restricted to the one-time #279 authorization path. Auto-merge is enabled but cannot override the guard. #1026 owns the reusable authorization design. |
| #1029 | Head `e220a556ee4c4ae703d283087e6bf6679348c61a`; base `39f8015308bc76aca91e1c07a40494ece66d03bc` | Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#51322642915) on protected `scripts/template_update_authorization.py`. The bound v0.2.23 source `41b015994c617fd1921d79c96daf1fc04fef08c6` is absent from the exact target-pinned GH-021 allowlist. Auto-merge is enabled but cannot override the guard or source mismatch. Preserve; no Preview/Apply. |
| #1031 | Head `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360`; base `39f8015308bc76aca91e1c07a40494ece66d03bc` | Verify, Security/CodeQL and Commit Identity passed; Work Item Guard failed (#51335335729) on protected Gateway child files. Its bound v0.2.25 source `5ee42534d48b3a4ce0ded5daf30e669754735dee` is absent from the exact target-pinned GH-021 allowlist. This PR also edits Gateway-owned child artifacts directly, contrary to its own Issue #1030 contract. Preserve pending a reviewed pin/source/ownership resolution; no Preview/Apply or Auto-merge. |

A successful verify/security run does not override a failing Work Item Guard. Platform lanes marked skipped are not passes. All five product/template PR base SHAs above predate current main and must be reconciled before any merge attempt.

### Acceptance, policy and dependency gates

- #1026: reusable maintainer-led feature-acceptance authorization for the protected Work Item Guard. A fresh, narrowly scoped bootstrap authorization is required; do not reuse one-time #279/#581 paths or weaken the guard.
- #933: exact protected Bootstrap/Gateway adoption authorization. A maintainer applies `needs-human` only after a READY digest-bound GH-021 Preview and exact PR markers exist. The agent must not self-apply that label or run Apply without it.
- #1005/#1006: protected-path authorization is missing for the closed-PR cleanup workflow; passing tests do not authorize a protected workflow edit.
- #1019/#1024 PRICE-004: acceptance proposal is not on main. Do not update `feature_list.json` or treat implementation evidence as acceptance.
- #1020 SUP-001/SUP-002 acceptance and #305 SUP-003 depend on the reusable maintainer path in #1026. SUP-003 is already present in `feature_list.json` and `docs/specs/trust-and-safety.md`; #305 was updated to avoid duplicate specification work.
- #947 provider lifecycle event semantics remain owner-decision-gated: authoritative persisted `traffic_class`, global-versus-market lifecycle scope, and re-verification/reactivation event ordering. #297/migration 076 depends on #947.
- #970 saved-address command-result retention remains an owner decision: response snapshot permission, retention/erasure conditions, and encryption/key-management boundary. #966/migration 077 depends on #970.
- #306/#1001 migration 078 remains downstream of #297/076 and #966/077 plus financial-ledger migration review. #245/migration 079 follows #306/078.
- #245 worker/delivery and #714 shared persistence require explicit allocation through coordinator #232.
- #626 remains an adopter-owned external-consumer compatibility gate; do not send production events or infer consumer readiness.

### Complete branch inventory and lifecycle disposition

| Ref | Exact SHA | Disposition |
|---|---|---|
| `main` | `ca8c7a226e8eefbe5f629760f1f7357ef7d45e40` | Protected default. |
| `chore/issue-962-template-update-0-2-20` | `a525301381c027d70ea82544a2c13386e9b2a504` | Historical template transaction; preserve until #1029 is terminal and all unique content is reconciled. |
| `chore/issue-962-template-update-0-2-23` | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Active PR #1029; preserve. |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical template transaction with unique managed-path changes; preserve pending exact-path reconciliation. |
| `chore/issue-1030-template-update-5ee42534d48b` | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Active PR #1031; preserve. |
| `docs/issue-1019-accept-price-004` | `709721c770ef6fd493ff922397d64be082c58b3e` | Active PR #1024; preserve. |
| `feature/issue-306-order-escrow-holds` | `97be343539c76cc5e3dc1267215e015d9edc1b44` | Legacy alias; preserve until PR #1001 merges. GH-005 #14207 failed `BRANCH_CONTENT_NOT_PRESERVED`; no mutation occurred. Retry after merge with exact merged-PR proof. |
| `work/issue-306-execution` | `1a092abe9166404d2b4ff8f18a507a6de8e6d457` | Active PR #1001; preserve. |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Active PR #1006; preserve. |

The tenth ref is Issue #1045 branch `docs/issue-1045-reconcile-post-merge-progress-2026-12-24`, which carries this snapshot. Its exact head is the live branch tip and is not duplicated here to avoid a self-referential SHA entry.

The machine-maintained pending-work Issue #873 was read at 2026-12-23T20:36:26Z with branch/Issue/PR coverage complete. It tracks #306 as ambiguous (two branches), #962 as ambiguous (three branches), and #1005, #1019 and #1030 as matched active work. Issue #1045 and its branch were created after that index snapshot; do not edit #873 directly.

### Gateway GH-022 / GH-005 / GH-021 evidence

- Target Gateway config and Skill lock agree: public `mojtaba-arvin/github-agent-gateway`, immutable ref `3a4c433942f0f35d253efb3114a7ec351d3f075b`, Skill `0.2.0`, Gateway repository ID `1485549376`, App ID `6081322`.
- Fresh GH-022 qualification request [#14197](https://github.com/mojtaba-arvin/github-agent-gateway/issues/14197) completed with `Status: ok`. It verified target repository ID `1463819374`, App installation `189590100`, and the required `contents:write`, `administration:read`, `pull_requests:read`, `issues:read` and `actions:read` permissions. Attestation digest: `63a11fb06bc3ae8dec529e628e897690007a584b9b423a05eb157d8f15a55326`.
- GH-005 request [#14207](https://github.com/mojtaba-arvin/github-agent-gateway/issues/14207) targeted only the #306 alias at exact SHA `97be343539c76cc5e3dc1267215e015d9edc1b44`. Preview passed; Apply failed `BRANCH_CONTENT_NOT_PRESERVED` at run #51431156687 with no mutation evidence. The alias tip is the merge base/ancestor of PR #1001's branch (0 commits ahead, 12 behind), so its commit history remains reachable through the open PR, but exact changed-path blobs differ. Preserve until #1001 merges; then retry GH-005 using the exact merged-PR proof and verify ref absence.
- The target-pinned GH-021 catalog at ref `3a4c433942f0f35d253efb3114a7ec351d3f075b` / Skill `0.2.0` has primary source `e395d8b0fc1d78371b4bf6d27788b05575667fe0`; its accepted-source list does not contain #962's v0.2.23 source `41b015994c617fd1921d79c96daf1fc04fef08c6` or #1030's v0.2.25 source `5ee42534d48b3a4ce0ded5daf30e669754735dee`. No Preview/Apply was attempted with either unqualified source.
- The live Gateway main runtime is now ref `e223f8e761d6b48fc33c30a264c2c78f5af23f6b`, VERSION `0.3.7`; its GH-021 catalog primary is `6dba46f05c1137346650f5a624454d1c5b3a14c7` and it accepts both newer source commits. This does not update the target's immutable consumer pin and cannot be substituted silently. Issue #933 now records the required maintainer-reviewed consumer-pin/authorization resolution.
- Never infer branch deletion from a closed Gateway Issue. Verify every exact ref absent from GitHub after terminal successful GH-005.

### Execution priority

1. Resolve the narrow maintainer authorization and consumer-pin paths #933, #1026 and #1005 without weakening Work Item Guard or self-applying protected labels.
2. Resolve the #962/#1030 GH-021 source/version mismatch through the reviewed target consumer-pin path; preserve their branches and do not run Preview/Apply until the exact pinned contract accepts the source.
3. Obtain explicit #947 and #970 policy decisions; meanwhile preserve fail-closed behavior and do not invent provider classification or PII retention.
4. Complete #297/076 and #966/077 only after their policy/source dependencies are resolved.
5. Reconcile #306/078 after 076/077 and financial-ledger migration review; then sequence #245/079.
6. Retire #306/#962 historical refs only after their owning PRs are terminal and GH-005 proves content preservation/disposition.
7. Continue independent roadmap work whose contract, shared-path ownership and acceptance evidence are complete; do not treat human gates as a reason to stop unrelated work.

### Documentation task

Issue #1045 owns this refresh. It changes only the current section of `docs/progress.md`; historical snapshots, `feature_list.json`, production code, migrations, Gateway pins, CI policy and protected paths remain untouched.

---

## Historical snapshot — 2026-12-23 (pre-PR #1023; superseded)

## Historical snapshot — 2026-12-23 (pre-PR #1023; superseded)

**Protected default:** `main` at `260422e612470333e20de216885915144c6cbfc9`. The roadmap remains the complete W0–W11 home-services marketplace plan; this is not an MVP boundary. This snapshot was taken from live GitHub reads and preserves every historical entry below.

### Complete live inventory

- **Branches:** 17 refs total / 16 non-default; one page of 100 was returned and exhausted.
- **Open PRs:** exactly #1012, #1006 and #1001; one page of 100 was returned and exhausted.
- **Open Issues:** 95 (excluding PRs).
- **Feature inventory:** 95 records; 0 accepted (`passes=true`). No acceptance fields were changed.
- **Main:** `260422e612470333e20de216885915144c6cbfc9`.

| Ref | Exact head | Lifecycle |
|---|---|---|
| `main` | `260422e612470333e20de216885915144c6cbfc9` | Protected default |
| `docs/issue-1016-reconcile-2026-12-23-progress` | `260422e612470333e20de216885915144c6cbfc9` | This documentation task, Issue #1016 |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Active PR #1006; exact-head Work Item Guard fails on protected workflow path |
| `work/issue-306-execution` | `1a092abe9166404d2b4ff8f18a507a6de8e6d457` | Active PR #1001; 17 ahead / 3 behind current main; merge gates unresolved |
| `feature/issue-306-order-escrow-holds` | `97be343539c76cc5e3dc1267215e015d9edc1b44` | Legacy #306 alias; preserve until exact-path transfer and issue/PR lifecycle are reconciled |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical Template Update branch; preserve until the replacement #962 transaction is complete |
| `chore/dart-format-apply-workflow` | `37c24f24069328963fa70cc8c838f9b1d6e30fc1` | Formatter helper ref; same head as the issue-scoped alias below; retain until PR #1012 is terminal |
| `chore/issue-943-dart-format-apply-workflow` | `37c24f24069328963fa70cc8c838f9b1d6e30fc1` | Duplicate formatter alias; retain until PR #1012 is terminal, then use Gateway GH-005 |
| `feature/issue-943-professional-availability-ui` | `ba51f4525649c9b9a59110aa7a3a58a8d16cba24` | Superseded #943 attempt (PR #949 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear` | `9412eb81a4b2c99ecbff9e84bb46c0431fc79583` | Superseded #943 attempt (PR #979 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear2` | `bb307bc263ac59d1c2b25febe4a89572ac9bf6cc` | Superseded #943 attempt (PR #976 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear3` | `6ed7f1f45e1f9826eb40490dba6c64e035bae1e3` | Superseded #943 attempt (PR #981 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear5` | `f106f7eea0be762e36c0600d4a1debe4b7fcd3c1` | Source of transferred implementation (PR #987 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear6` | `585205bf1681ecfd564c3693a0f8d8d630c2274a` | Superseded #943 attempt (PR #1000 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear7` | `4191c419509e38cee1ca6830bb22bd0957795c7d` | Superseded #943 attempt (PR #1004 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear8` | `fc7953c15c42218e84a24316e2a6c772561f6f95` | Superseded #943 attempt (PR #1009 closed); retain pending exact-path GH-005 review |
| `feature/issue-943-professional-availability-ui-linear9` | `42206a3d62308e31cd31eb58f2e74eaf149c0a5a` | Active PR #1012; exact-head iOS Simulator build remains queued |

No non-default branch has been deleted in this snapshot. Branches with active work remain preserved. Superseded #943 refs and the duplicate formatter refs require exact content, linked-Issue, active-workflow and SHA reconciliation through Gateway GH-005 after PR #1012 merges. The #306 alias and #962 historical branch remain preserved until their owning work is terminal; age or closed historical PRs alone are not deletion evidence.

### Active PRs and exact-head evidence

- **PR #1012 — professional availability and service-area management.** Exact head `42206a3d62308e31cd31eb58f2e74eaf149c0a5a`, base `main` at `260422e612470333e20de216885915144c6cbfc9`, 69 commits ahead / 0 behind, mergeable. Squash Auto-merge was explicitly enabled and read back successfully.
  - The previous exact-head run failed one widget test because `ensureVisible(find.text('Availability schedule'))` queried a heading outside the lazy list. The test now uses `scrollUntilVisible` in commit `42206a3d62308e31cd31eb58f2e74eaf149c0a5a`.
  - Exact-head CI [#51296065610](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51296065610) is still queued; the Professional iOS Simulator job [#158459191088](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51296065610/job/158459191088) remains queued. Do not claim aggregate CI success.
  - On this exact head, Flutter professional verification, Professional Android debug APK, Repository Verification, Work Item Guard, CodeQL, Dependency Review, Security and Commit Identity have passed. The iOS lane is the remaining non-terminal required validation.
  - No review threads are open. Do not merge until the iOS Simulator job and aggregate exact-head checks complete successfully.
- **PR #1006 — cancel closed-PR runs by exact head SHA.** Exact head `fa2130042d8a301b5b4119b8027afc6fa8e78a63`, base `4e9a4bc91c322f243256d230177cb784d6c5aa5b`; current main is 3 commits ahead of that base, while the PR branch is 1 commit ahead / 3 behind. CI [#50982605860](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605860), Security [#50982605888](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605888) and Commit Identity [#50982605830](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605830) passed. Work Item Guard [#50982605849](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605849) failed because the PR modifies protected `.github/workflows/bootstrap-cancel-closed-pr-runs.yml` without a trusted, exact-path maintainer authorization. Do not self-authorize, change the guard, or merge.
- **PR #1001 — order-scoped escrow hold lifecycle.** Exact head `1a092abe9166404d2b4ff8f18a507a6de8e6d457`, base `4e9a4bc91c322f243256d230177cb784d6c5aa5b`; current main is 3 commits ahead and the PR branch is 17 commits ahead. Exact-head CI [#50977745400](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50977745400), Security [#50977745419](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50977745419), Work Item Guard [#50977739120](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50977739120), Commit Identity [#50980224352](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50980224352), CodeQL and Dependency Review passed on the recorded head. It is mergeable but must not merge yet: migration 078 is sequenced after 076/#297 and 077/#966, and a maintainer financial-ledger migration review remains mandatory. No Auto-merge is enabled.

### Dependency graph and human decisions

- **#232 coordinator:** migration 078/#306 must wait for migration 076/#297 and migration 077/#966; migration 079/#245 follows #306. Do not renumber migrations or silently change shared-path allocations.
- **#297 / migration 076:** the reducer is already merged. Remaining producer/source coverage depends on authoritative decisions in #947; do not invent provider-to-market attribution or lifecycle event semantics.
- **#947:** maintainer decisions remain outstanding for authoritative `traffic_class` values, global-versus-market lifecycle scope, and re-verification/reactivation event ordering.
- **#966 / migration 077:** blocked on #970's explicit saved-address response-snapshot retention, encryption and erasure policy. Do not persist exact replay snapshots until the owner decision is recorded.
- **#970:** privacy/retention policy is an owner decision; do not invent retention periods or legal behavior.
- **#306 / migration 078:** code and PostgreSQL tests exist in PR #1001, but merge is blocked by 076/077 ordering and human financial-ledger migration review.
- **#1005:** PR #1006 is a protected-path authorization blocker, not a source/test failure. Preserve the branch and require a narrowly scoped maintainer-approved policy path.
- **#958:** a fresh exact-head queue sample is recorded. The iOS job was queued with no steps/logs exposed by the available wrapper; there is not enough evidence to attribute the delay to runner quota or a shared GitHub outage. No concurrency change, rerun storm, or required-check bypass was made.

### Bootstrap Template Update and Gateway

- Target `bootstrap-manifest.json` still declares Bootstrap v0.2.13 / component commit `2c2aa8d4f6956e5fabed782a003c8681a3da9bda`; the local `scripts/template_update_authorization.py` adapter still pins Bootstrap v0.2.4 source `76f2b3281fd198b71b26c7bc55b3d3bd3490c86a`.
- Bootstrap v0.2.20 immutable release commit is `c8778886fda3d490cb95e9d02bfe25fad79b6031`; its functional source is `a2476c86d9f131596d13bc1e800aebffdf07fa7b`. Gateway v0.3.3 release (published 2026-12-23 09:06 UTC) declares v0.2.20 as the primary existing-consumer Template Update source.
- Bootstrap v0.2.21 was published at 09:08 UTC, but its own release descriptor marks Gateway compatibility pending; Gateway v0.3.3 does not yet declare v0.2.21 as the primary source. Do not use v0.2.21 for GH-021 until Gateway publishes a compatible contract.
- Target Gateway child remains pinned to ref `3a4c433942f0f35d253efb3114a7ec351d3f075b`, Skill `0.2.0`. Gateway v0.3.3 main is `8b0b156156411db9cc4ba964e71cbe420a0dc75a`. GH-022 qualification Issue [#12259](https://github.com/mojtaba-arvin/github-agent-gateway/issues/12259) is closed and qualified the target installation for Contents:write, Administration:read, Pull requests:read, Issues:read and Actions:read, but its attestation is bound to the target's older Gateway ref/Skill pin. Requalify immediately before new Gateway mutations.
- The pinned Skill 0.2.0 describes the direct single-ref GH-005 delete contract; its batch procedure differs from the current Gateway v0.3.3 single-run batch route. Until the target pin is deliberately upgraded, use only the compatible direct single-ref GH-005 path for exact refs, or complete a reviewed Gateway-pin update first. Never substitute raw GitHub ref deletion.
- Issue #962 remains gated on PR #1012 merging and a fresh destination-main read. Its mandatory #933 human authorization gate remains: after a READY, digest-bound GH-021 Preview and exact PR markers exist, a maintainer must apply `needs-human` to the destination PR. Do not self-apply that label or run Apply without it. Preserve the historical #962 branch until the new transaction is complete.

### Roadmap and acceptance baseline

The complete W0–W11 roadmap remains active. The 95-record `feature_list.json` still has zero accepted features; no acceptance fields were changed. This snapshot records implementation and CI evidence only, not product acceptance or production readiness.

### Execution order from this snapshot

1. Finish PR #1012 exact-head iOS/aggregate CI, allow squash Auto-merge, verify the merge on `main`, then close Issue #943.
2. Reconcile and retire only superseded #943/formatter branches through the configured Gateway GH-005 direct path after exact-path preservation and no-linked-work checks.
3. Resume #962 from the exact post-merge main SHA, reconcile the v0.2.20 source and current authorization adapter, run a fresh GH-021 Preview, and stop at the required maintainer `needs-human` label before Apply.
4. Keep #1006 blocked until the protected-path authorization is explicitly resolved; continue #297/#966 only after #947/#970 decisions; keep #1001/#306 behind the migration-order and financial-ledger review gates.
5. Continue independent, agent-executable roadmap work; do not treat these human gates as a reason to stop the repository.

### Documentation task

Issue #1016 owns this progress refresh. This update changes only `docs/progress.md`; `feature_list.json`, production code, migrations, Gateway pins, CI policy and protected paths remain untouched.

---

## Live progress update — 2026-12-22 (ai-service-marketplace autonomous execution)

**Protected default:** `main` at `11cfd01d38bef4a8065117bdf2aa904f0c4320b7`. The roadmap remains the complete W0–W11 home-services marketplace plan; this is not an MVP boundary. This snapshot was taken after live GitHub reads and preserves all historical progress entries below.

### Complete live inventory

- **Branches:** 11 refs total / 10 non-default. One page of 100 was returned and exhausted.
- **Open PRs:** exactly #1000 and #1001. One page of 100 was returned and exhausted.
- **Open Issues:** 94 (excluding PRs).
- **Feature inventory:** 95 records; 0 accepted (`passes=true`). No acceptance fields were changed.
- **Main:** `11cfd01d38bef4a8065117bdf2aa904f0c4320b7`.

| Ref | Exact head | Lifecycle |
|---|---|---|
| `main` | `11cfd01d38bef4a8065117bdf2aa904f0c4320b7` | Protected default |
| `feature/issue-943-professional-availability-ui-linear6` | `905fed086f861cf44baeda6ddb2f13084bd45607` | Active PR #1000 |
| `work/issue-306-execution` | `a16f1cdc904cc80f4b4f6750121a9449054308cf` | Active PR #1001 |
| `feature/issue-306-order-escrow-holds` | `97be343539c76cc5e3dc1267215e015d9edc1b44` | Legacy duplicate alias; preserve until PR #1001 merges and exact-path preservation is verified |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical PR #963 branch; preserve until the new #962 Template Update transaction is complete |
| `feature/issue-943-professional-availability-ui` | `ba51f4525649c9b9a59110aa7a3a58a8d16cba24` | Superseded #943 attempt (PR #949 closed); retain pending GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear` | `9412eb81a4b2c99ecbff9e84bb46c0431fc79583` | Superseded #943 attempt (PR #979 closed); retain pending GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear2` | `bb307bc263ac59d1c2b25febe4a89572ac9bf6cc` | Superseded #943 attempt (PR #976 closed); retain pending GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear3` | `6ed7f1f45e1f9826eb40490dba6c64e035bae1e3` | Superseded #943 attempt (PR #981 closed); retain pending GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear5` | `f106f7eea0be762e36c0600d4a1debe4b7fcd3c1` | Source of transferred implementation (PR #987 closed); retain pending GH-005 unique-content review |
| `docs/issue-1002-refresh-live-progress` | `11cfd01d38bef4a8065117bdf2aa904f0c4320b7` | This documentation task, Issue #1002 |

No non-default branch was deleted in this snapshot. The old #943 refs and #306 alias require exact content/PR/workflow reconciliation through the configured Gateway GH-005 path after their replacement PRs merge. The #962 branch is historical but may still contain useful prior template-update work; do not discard it before the new GH-021 Apply/PR is complete.

### Active PRs and exact-head evidence

- **PR #1000 — professional market enrollment, availability and service-area management.** Exact head `905fed086f861cf44baeda6ddb2f13084bd45607`, base `11cfd01d38bef4a8065117bdf2aa904f0c4320b7`, 3 commits ahead / 0 behind, mergeable, squash auto-merge enabled.
  - CI [#50974786595](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50974786595): Repository Verification and changed-path classification passed; Flutter formatting and analyzer passed; Flutter tests were in progress; iOS Simulator was queued.
  - Professional Android debug APK job [#157371839143](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50974786595/job/157371839143) failed only because Maven Central returned HTTP 429 while Gradle downloaded Kotlin artifacts. Gradle retried once and received the same 429. This is a dependency-registry rate-limit response, not an observed source/build failure. GitHub rejected an early single-job retry with 403 because the aggregate workflow was still running; retry only this failed job after the workflow becomes terminal.
  - Security [#50974786563](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50974786563), Work Item Guard [#50974786643](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50974786643), and Commit Identity [#50974968608](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50974968608) passed.
  - Do not merge until the current exact-head Flutter tests, iOS Simulator build and controlled Android retry succeed. Auto-merge remains enabled and must be read back after terminal checks.

- **PR #1001 — order-scoped escrow hold lifecycle.** Exact head `a16f1cdc904cc80f4b4f6750121a9449054308cf`, base `11cfd01d38bef4a8065117bdf2aa904f0c4320b7`, 15 commits ahead / 0 behind, mergeable, no auto-merge.
  - Initial exact-head CI exposed an undefined `ProviderWebhookEvent` test type; the fixture now uses the canonical `PaymentWebhook` contract and exact amount/currency fields.
  - Self-review added a database trigger that prevents mutation of escrow identity and the immutable policy snapshot, plus PostgreSQL regression checks.
  - A follow-up failure-path test covers provider success followed by ledger-posting failure: the operation is persisted as `unknown`, can be reconciled after the ledger account is restored, and does not call the provider a second time.
  - The trigger's dollar-quote delimiter and webhook fixture fields were corrected after CI evidence.
  - Exact-head CI [#50975833348](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50975833348), Security [#50975833291](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50975833291), Work Item Guard [#50975829808](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50975829808), and Commit Identity [#50975974724](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50975974724) were queued/pending at this snapshot; no current-head pass is claimed.
  - Migration 078 must not merge before 076 (#297) and 077 (#966) are resolved and the migration registry is reconciled. A maintainer financial-ledger migration review remains mandatory. No auto-merge is enabled.

### Dependency graph and human decisions

- **#232 coordinator:** a dependency-cycle reconciliation comment is recorded. Current order #306 → #245 → re-evaluate #297/#966 conflicts with PR #1001's explicit requirement that migrations 076/#297 and 077/#966 merge before migration 078/#306. #245 owns migration 079 and waits for #306/078. Do not silently reorder or renumber migrations.
- **#297 / migration 076:** existing migrations 030 and 068 already provide the provider-supply fact store and event-time policy. Do not reserve or add schema without evidence. Remaining provider lifecycle/source coverage depends on #947.
- **#947:** maintainer decisions are still missing for authoritative `traffic_class` values, global-versus-market lifecycle scope, and re-verification/reactivation event ordering. No producer contract or source-completeness claim may be invented.
- **#966 / migration 077:** blocked on #970's explicit saved-address response snapshot policy. Do not persist exact replay snapshots until retention, erasure and encryption behavior are decided.
- **#306 / migration 078:** software implementation continues, but merge is blocked by 076/077 ordering and human financial-ledger migration review.
- **#245 / migration 079:** its shared migration-runner/worker integration remains sequenced after #306; the module-owned slice in PR #953 is already merged.
- These dependencies are recorded in #232. No migration allocation, policy, retention period or provider lifecycle semantics were changed.

### Bootstrap Template Update and Gateway

- Bootstrap repository `github-repository-bootstrap` currently reports version `0.2.11`.
- Issue #962 is the next target-repository template update after PR #1000 merges. Its current adapter/tests still pin the historical `0.2.4` source `76f2b3281fd198b71b26c7bc55b3d3bd3490c86a`; the authorized v0.2.11 source is `d6a3224b288fbc5ee1afef74d691b22894589c59`.
- Gateway mainline contract `9d7e61ba8d0e9b38d3019727e778654874b19b9d` explicitly allowlists the v0.2.11 source. Do not reuse the historical PR #963 branch or its prior preview digests; create the reserved fresh branch from then-current main after #1000 merges, update the narrow authorization adapter/tests, then run GH-021 Preview.
- GH-022 qualification for target `ai-service-marketplace` is tracked by Gateway request Issue [#11924](https://github.com/mojtaba-arvin/github-agent-gateway/issues/11924); workflow [#50975759925](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/50975759925) was queued at this snapshot. No GH-005 branch deletion or GH-021 Apply has been executed.
- The target's pinned Gateway child remains version `0.2.0` at `3a4c433942f0f35d253efb3114a7ec351d3f075b`; this snapshot does not change protected Gateway configuration.

### CI and pending-work diagnostics

- Issue #958 now records the current queue sample and Maven Central 429 evidence. No runner-quota or shared root cause has been inferred; no rerun storm, concurrency change, dependency pin change or check bypass was made.
- Machine-owned pending-work Issue #873 was last observed generated at `2026-12-22T04:38:21Z`; it predates the current PR heads and Issue #1002 branch. It is an eventually consistent read model and must not be edited manually. Wait for its scheduled refresh and continue using live GitHub evidence meanwhile.
- Issue #1002 owns this documentation refresh. This update changes only `docs/progress.md`; `feature_list.json`, production code, migrations, Gateway pins, and CI policy remain untouched.

---

## Live progress update — 2026-12-20 (after PR #965 merge and PR #967 implementation start)

**Protected default:** `main` at `470af21d09858d24c041afa5eb2763a2a277cff7`. PR #965 merged as `470af21d09858d24c041afa5eb2763a2a277cff7`; its exact-head CI [50658836158](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658836158), Security [50658836112](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658836112), Work Item Guard [50658834662](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658834662), and Commit Identity [50658836157](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658836157) passed. Issue #964 closed and its docs branch was deleted automatically.

**Live inventory at this snapshot (before opening this #968 documentation PR):** 7 refs total / 6 non-default; 5 open PRs. Branch and PR pagination returned no second page.
- `main` — `470af21d09858d24c041afa5eb2763a2a277cff7`.
- `feature/issue-943-professional-availability-ui` — PR #949, head `fff9589634ea6179b465589889bd949146f60a07`.
- `ci/issue-581-maintainer-authorized-workflow-change-path` — PR #954, head `85f7efed6a76d6e7326cdf0710551fd7188221a0`.
- `chore/issue-951-work-item-guard-concurrency` — exact duplicate of PR #954's head `85f7efed6a76d6e7326cdf0710551fd7188221a0`; no unique tree delta, but preserve while linked Issue #951/PR #954 remain active.
- `feature/issue-955-customer-location-selection` — PR #957, head `6b9cbd89f6686e70ad2a54857a44fd9285b08ac7`.
- `chore/issue-962-template-update-8d648c91cca2` — PR #963, head `410850536d65d65512e14c9bb813beffd6e21a35`.
- `feature/issue-956-customer-saved-address-management` — PR #967, head `5cdc6b83a3ede663e8e27f1b57bb3915ee687390`.
- This progress refresh is on `docs/issue-968-reconcile-progress-after-pr-965`, based on the exact current main SHA above.

### Active PR status and exact-head evidence

- **PR #949 — professional availability/service-area mobile UI.** Head `fff9589634ea6179b465589889bd949146f60a07`; current compare is 87 ahead / 2 behind. Repository verification, Android/iOS builds, CodeQL, Work Item Guard and Commit Identity passed, but Flutter professional verification failed only at Dart formatting in `apps/mobile-pro/test/professional_geography_selector_test.dart`. Exact formatter patch artifact `17374363754` from preview run [50647144646](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50647144646) is available and downloaded, but not applied. Keep Draft; do not merge until formatter correction, exact-head tests, and current-base update are complete.
- **PR #954 — Work Item Guard concurrency.** Head `85f7efed6a76d6e7326cdf0710551fd7188221a0`; current compare is 1 ahead / 3 behind. CI and Security passed on the exact head; Work Item Guard still requires the separate protected-path owner authorization. Gateway GH-022 verified that installation App 6081322 has `contents:write` but lacks `pull_requests:write` and `actions:write`; Issue #961 tracks owner permission approval. No direct API/CLI, PAT, force update or bypass was used.
- **PR #957 — customer market-geography selector.** Head `6b9cbd89f6686e70ad2a54857a44fd9285b08ac7`; current compare is 24 ahead / 2 behind. Applied exact two-file formatter artifact `17379256190`. CI [50658751817](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658751817) passed Repository Verification, Flutter Customer analysis/tests, Android debug APK and iOS Simulator build. Security [50658751811](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658751811), Work Item Guard [50658748784](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658748784), and Commit Identity [50658863237](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50658863237) passed. PR is Ready for Review with squash auto-merge enabled; it still needs GH-020 update from current main before merge.
- **PR #963 — Bootstrap template update.** Head `410850536d65d65512e14c9bb813beffd6e21a35`; current compare is 1 ahead / 1 behind. CI, Security and Commit Identity passed, but Work Item Guard [50648874357](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50648874357) rejected six protected paths. The fail-closed authorization path remains tracked in #933; do not merge or weaken the guard.
- **PR #967 — saved-address client foundation.** Head `5cdc6b83a3ede663e8e27f1b57bb3915ee687390`; current compare is 9 ahead / 1 behind. Draft PR adds authenticated market/locale-scoped saved-address repository operations, PUT/DELETE transport support, response parsing that distinguishes geocoded from non-geocoded addresses, and offline-queue rejection of raw address/coordinate data while permitting only opaque `saved_address_id`. Work Item Guard [50659357536](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50659357536) and Commit Identity [50659357412](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50659357412) passed; CI [50659357373](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50659357373) and Security [50659357399](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50659357399) are in progress. UI picker/order submission remains dependent on #955 and is not claimed complete.

### Additional API gap discovered

Issue #966 tracks server-side idempotency for saved-address create/update/delete/default. The current backend handlers do not persist or enforce idempotency keys for these operations; the key is only required by the optional geocoding path. The mobile client does not claim server-side deduplication. #232 must allocate the required backend/store/migration paths before that separate implementation.

### Branch lifecycle and roadmap

- Preserve active PR branches #949, #954, #957, #963 and #967.
- Preserve the exact duplicate #951 branch until its linked issue/PR work is terminal; then perform GH-005 preflight and exact-SHA read-back before deletion.
- Do not delete the Bootstrap template branch while PR #963 remains active.
- Current-base updates for #949/#954/#957/#963/#967 are blocked by missing Gateway `pull_requests:write`; GH-020 must be used after owner permission approval and a fresh GH-022 qualification. PR #957 already has auto-merge enabled and will merge only after the current-base and exact-head required checks pass.
- `feature_list.json` remains unchanged: 95 feature records, 0 accepted. No capability is marked accepted from PR/CI status alone.
- Current operational follow-ups: #933 (Bootstrap protected paths), #958 (CI queue/formatting diagnostics), #961 (Gateway permissions), #966 (address mutation idempotency), and #968 (this progress refresh).

---

## Live progress update — 2026-12-20 (after PR #960 merge and current branch reconciliation)

**Protected default branch:** `main` at `cf8ae8f84d2028b069749ef5284ec7b095b0c76d` (PR #960 merged as the current snapshot commit). The latest Task-v1 rebuild on this SHA is still running: [run 50657296381](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50657296381) is in progress and [run 50657324522](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50657324522) is pending. Do not treat either as completed evidence.

**Complete live inventory:** 7 refs total / 6 non-default; page 2 returned an empty array. Open PR inventory at this snapshot: #949, #954, #957, #963 and #965 (this documentation PR); page 2 returned an empty array.
- `main` — `cf8ae8f84d2028b069749ef5284ec7b095b0c76d`, protected default.
- `feature/issue-943-professional-availability-ui` — PR #949, head `fff9589634ea6179b465589889bd949146f60a07`.
- `ci/issue-581-maintainer-authorized-workflow-change-path` — PR #954, head `85f7efed6a76d6e7326cdf0710551fd7188221a0`.
- `chore/issue-951-work-item-guard-concurrency` — same exact head `85f7efed6a76d6e7326cdf0710551fd7188221a0` as the active PR #954 branch; no open PR uses this duplicate ref.
- `feature/issue-955-customer-location-selection` — PR #957, head `3d6fffe2df7eb69a7a5fd0635fb589b8fb7ba7eb`.
- `chore/issue-962-template-update-8d648c91cca2` — PR #963, head `410850536d65d65512e14c9bb813beffd6e21a35`.
- `docs/issue-964-refresh-live-progress-after-pr-updates` — this documentation update, tracked by Draft PR #965.

### Active pull requests and exact-head evidence

- **PR #949 — professional availability/service-area mobile UI.** Compare against current main: 87 commits ahead / 1 behind. Exact head `fff9589634ea6179b465589889bd949146f60a07`. Repository verification, Android/iOS builds, CodeQL, Work Item Guard and Commit Identity passed on this head; aggregate `verify` and Flutter professional verification failed because Dart formatting reported `apps/mobile-pro/test/professional_geography_selector_test.dart`. Exact preview artifact `dart-format-pr-949-run-50646716028` (artifact ID `17374363754`) was downloaded and metadata-verified against this head, but its patch has not yet been applied. Keep Draft until applied, current-head Flutter analysis/tests pass, the branch is updated from current main, and required checks pass.
- **PR #957 — customer market-geography selector.** Current exact head `6b9cbd89f6686e70ad2a54857a44fd9285b08ac7`, based on implementation head `7055bd8e26badbb59b5e14e758f961731fa9b33a`. Exact-head CI [50657579774](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50657579774) passed repository verification, customer Android and iOS builds, Security, Work Item Guard and Commit Identity; only Dart formatting failed in `customer_app.dart` and `customer_workflow_test.dart`. Applied the exact two-file formatter-preview artifact `dart-format-pr-957-run-50657579774` (artifact ID `17379256190`) in commit `6b9cbd89f6686e70ad2a54857a44fd9285b08ac7`. New exact-head CI, Security, Work Item Guard and Commit Identity must complete before merge; keep Draft until then and until current-main base reconciliation is completed.
- **PR #954 — Work Item Guard concurrency.** Exact head `85f7efed6a76d6e7326cdf0710551fd7188221a0`; compare against current main: 1 commit ahead / 2 behind. CI run [50520636189](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50520636189) and Security [50520636298](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50520636298) passed on this head; Work Item Guard [50520636252](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50520636252) failed because the protected-path owner authorization is still pending; Commit Identity [50638046742](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50638046742) passed. Issue #961 verifies that the installed Gateway App lacks `pull_requests:write` (needed for GH-020 branch update) and `actions:write` (needed for GH-006 workflow dispatch). No raw API/CLI, force update or check bypass was used. Keep the PR/branch active until the owner authorization and exact current-base update are completed.
- **PR #963 — Bootstrap template update from immutable source `8d648c91cca290e0b238747093491fce6d87f764`.** Exact head `410850536d65d65512e14c9bb813beffd6e21a35`, current main base, 1 commit ahead / 0 behind. Repository verification, aggregate `verify` and CodeQL passed. Work Item Guard run [50648874357](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50648874357) failed because the ordinary issue-scoped implementation branch attempted to change six protected paths: `.github/agent-capabilities.md`, `.github/agent-gateway-skill.json`, `.github/agent-gateway.json`, `.github/workflows/bootstrap-cancel-closed-pr-runs.yml`, `.github/workflows/pending-actions-manual.yml`, and `.github/workflows/pending-actions.yml`. The exact follow-up is tracked in #933, using the fail-closed design in #764. Do not merge or broaden the guard.

- **PR #965 — live progress snapshot refresh.** This documentation PR records the current protected-main SHA, complete inventories, exact-head check evidence and active blockers. It preserves the historical entries and does not change `feature_list.json`; its own exact-head checks are pending.

### Branch lifecycle decisions

- Preserve PR #949, #954, #957 and #963 branches: each contains active, issue-linked work and unresolved required gates.
- Preserve the new #964 documentation branch until its PR is merged.
- `chore/issue-951-work-item-guard-concurrency` is a redundant ref with the exact same commit as the active `ci/issue-581-maintainer-authorized-workflow-change-path` PR branch. It is not the PR head, but Issue #951 remains linked to open PR #954; defer GH-005 deletion until the issue/PR dependency is terminal and Gateway confirms no linked work or active runs. The user's branch-cleanup authorization does not waive GH-005's exact-SHA/default-SHA checks or its non-atomic delete-ref race guard.
- No non-default branch was deleted in this snapshot; no branch with active issue/PR work was discarded.

### Roadmap and acceptance baseline

The product roadmap remains the complete W0–W11 open-source marketplace plan in `docs/ROADMAP.md`, not an MVP boundary. The feature inventory currently contains 95 records; 0 are marked accepted (`passes=true`). This snapshot does not change `feature_list.json` or claim feature acceptance. The immediate execution order is: finish the customer/professional mobile PR exact-head validation; obtain the narrowly scoped owner authorization and Gateway App permissions for PR #954; resolve the Bootstrap Template Update protected-path authorization for PR #963; then merge eligible PRs and perform exact-SHA branch cleanup.

**Open governance/engineering blockers:** #933/#764 (Bootstrap protected-path authorization), #958 (CI queue/formatting diagnostics), #961 (Gateway App permissions and GH-020), and #962 (current template update). Reconcile these against live state before acting; this snapshot is a point-in-time record.

---

## Live progress update — 2026-12-20 (after current branch audit and roadmap reconciliation)

- Protected `main`: `278dd2876040378fc518016ed1a1c98d7bd8906f`. Main CI [#50523565230](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50523565230) passed, including `go test -race ./...` with `TEST_DATABASE_URL` configured; Security [#50523565251](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50523565251) passed.
- Complete branch enumeration: **6 refs total / 5 non-default** — `main`, `feature/issue-943-professional-availability-ui`, `ci/issue-581-maintainer-authorized-workflow-change-path`, `chore/issue-951-work-item-guard-concurrency`, `feature/issue-955-customer-location-selection`, and `docs/issue-959-refresh-live-roadmap-progress`. The follow-up page was empty and terminal.
- Complete open-PR inventory: exactly **#949, #954, #957 and #960**. All four are Draft/open; no PR is represented as merged.
- PR #949 — professional mobile availability/service-area management:
  - Branch `feature/issue-943-professional-availability-ui`, exact head `890f3ae9a63e2b8cc0dda54bb9e2ce7b9145007c`, **83 commits ahead / 0 behind** current main.
  - CI [#50642844305](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50642844305): repository verification and Android/iOS builds passed; Flutter professional verification still fails the Dart format check in `apps/mobile-pro/test/professional_geography_selector_test.dart`; aggregate `verify` remains queued.
  - Security [#50642844264](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50642844264) is in progress; Work Item Guard [#50642842153](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50642842153) and Commit Identity [#50642891359](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50642891359) passed.
  - The five-signature manual formatting attempt was insufficient. Do not merge until the exact formatter output is applied and current-head Flutter analysis/tests plus all required checks pass.
- PR #957 — customer mobile market-geography selector:
  - Branch `feature/issue-955-customer-location-selection`, exact head `d1e051819fe1b1f562e422620b54c6791c120b31`, **10 commits ahead / 0 behind** current main.
  - CI [#50643203330](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50643203330): Repository verification and customer iOS Simulator build are running; customer Flutter verification and Android build are queued.
  - Security [#50643203158](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50643203158), Work Item Guard [#50643199416](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50643199416), and Commit Identity [#50643221665](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50643221665) passed.
  - Superseded CI run #50642382975 failed on an earlier malformed repository insertion; the file was reconstructed from current main and corrected at the current head. Only current-head results count.
- PR #954 — Work Item Guard concurrency:
  - Branch `ci/issue-581-maintainer-authorized-workflow-change-path`, head `85f7efed6a76d6e7326cdf0710551fd7188221a0`; it is **1 commit ahead / 1 behind** current main and remains mergeable without conflicts. GH-022 qualification confirmed the installed Gateway App has `pull_requests:read` only; GH-020 requires `pull_requests:write`. Owner permission action is tracked in #961. Do not use a direct API/CLI fallback; update the branch through GH-020 only after the permission read-back succeeds.
  - CI [#50520636189](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50520636189), Security [#50520636298](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50520636298), and Commit Identity [#50638046742](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50638046742) passed. Work Item Guard [#50520636252](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50520636252) failed because the required owner `needs-human` authorization label is absent.
  - Do not bypass the protected workflow path or self-authorize. The PR remains Draft until the repository owner applies the required label and the exact-head guard passes.
- PR #960 — this live progress snapshot refresh:
  - Branch `docs/issue-959-refresh-live-roadmap-progress`, Draft/open against `main`. Its exact current head and check-run IDs are intentionally maintained in PR metadata rather than duplicated inside this self-referential snapshot.
  - Scope is limited to `docs/progress.md`. The protected `feature_list.json` registry remains unchanged because Work Item Guard permits only additive registration or the maintainer acceptance workflow; SUP-001/SUP-002 verification evidence is recorded in issue #13 instead.
- Branch-lifecycle disposition: the `chore/issue-951-work-item-guard-concurrency` branch is identical to the `ci/issue-581` branch at SHA `85f7efed6a76d6e7326cdf0710551fd7188221a0` (zero ahead/behind, identical tree). Preserve both while PR #954 is open; after its content is merged, delete the redundant `chore/` ref through the authorized Gateway GH-005 path. Preserve the active feature branches and the documentation branch while their PRs are open. No branch has been deleted in this snapshot; no archive/provenance branch is retained.
- Customer mobile parent #338 now tracks #955 (geography selector, PR #957) and #956 (saved-address management, dependent on #955). Professional mobile parent #339 tracks #943 (PR #949).
- CI queue investigation is #958. Runner delay and deterministic formatter failure are tracked separately; no required check is skipped or weakened.
- Notification epic #245 remains dependent on shared-path allocation through #232. Do not invent a migration number, shared worker allocation, or preference/producer ownership.
- Support issue #13 has been reconciled with current PostgreSQL test coverage and successful main CI evidence. SUP-001/SUP-002 remain unaccepted pending maintainer review; their `passes=false` and `verified_by=null` values are preserved.
- `feature_list.json` contains 95 records and zero `passes=true` features. No acceptance fields were changed.
- This snapshot supersedes earlier live-inventory counts and SHA snapshots below; historical audit entries remain historical evidence.
---

## Live progress update — 2026-12-16 (after current mobile branch refresh)

- Protected `main`: `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`.
- Complete current branch inventory: 3 refs total / 2 non-default — `main`, `work/issue-338-execution` (PR #889), and `feature/issue-339-professional-mobile-workspace` (PR #892). No other branch refs are present.
- Complete open-PR inventory: #889 and #892 only. Both are Draft, open, and carry unique active mobile implementation; preserve both branches. No branch is eligible for deletion.
- PR #889 current exact head: `c2f5ba834488e5307b0dec736a785e1fb7620d99`, base `main` at `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`. CI [49736303742](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736303742) fails only at the Dart formatting gate; Repository verification, Security [49736303876](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736303876), Commit Identity [49736303789](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736303789), and Work Item Guard [49736301375](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736301375) pass. Exact-head formatter artifact `16970207767` covers 12 customer Dart files and is tracked in #902. Exact-head customer Android and iOS codec tests both pass in [native run 49736648908](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736648908).
- PR #892 current exact head: `947e4e252c663a7c1987037112136ba9e21e4da7`, same base. CI [49736413333](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736413333) fails only at the Dart formatting gate; Repository verification, Security [49736413243](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736413243), Commit Identity [49736413270](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736413270), and Work Item Guard [49736406671](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736406671) pass. Exact-head formatter artifact `16970837727` covers 4 professional Dart files and is tracked in #902. Professional Android and iOS codec tests both pass on this exact head in [native run 49736793420](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49736793420).
- Gateway GH-020 requests #7042 and #7043 successfully updated both PR branches from their prior heads to current `main`; results: [PR #889 update](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49736212014) and [PR #892 update](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49736293456).
- Issue #902 remains open: exact-head formatter patches are generated and validated, but their application to PR branches remains outstanding. Do not merge either PR until formatting, analysis, Flutter tests, and all required checks pass.
- Issue #893 remains open while the professional iOS native codec test completes and post-merge path-scoped main behavior is verified.
- PR #904 merged as `c780100d2480fdb9a11b913905e4d23ebe1dbbc4`; Issue #903 closed completed. Issue #890 was closed completed as superseded by the newer #903/#904 audit.
- `feature_list.json` remains authoritative; no feature acceptance fields were changed.

---

## Live progress update — 2026-12-16 (after PRs #896/#897 merged)

- Protected `main`: `7395c354fcab42ac21a39eb8b4bc07d38c23b798`.
- Complete branch enumeration: 3 refs total / 2 non-default — `main`, `work/issue-338-execution` (PR #889), and `feature/issue-339-professional-mobile-workspace` (PR #892).
- Complete open-PR inventory: #889 and #892 only. Both remain Draft and carry unique, active product work; preserve both branches.
- PR #896 merged at `5c523064905f72080293f59eca4564f6c5588f29`; PR #897 merged at `84d33a7a2f84fbf9b94bde79210c3416ec3bd787`. Both merge commits are ancestors of current main and both source branches are absent.
- Issues #894 and #895 closed as completed after their PRs merged.
- PR #889 exact head `0b60ea75456cff2f27a1562eb197871fa83befc3`: CI [49724810501](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49724810501) fails at formatting (14 Dart files); Security and Commit Identity pass. Formatter artifact #16965800796 and authorized application tracked by #902.
- PR #892 exact head `610eb3dcfd52f93a1fe42d835c8174b35d343fe0`: CI [49725991319](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49725991319) fails at formatting (4 Dart files); Security and Commit Identity pass. Formatter artifact #16965319692 and authorized application tracked by #902.
- Issue #893 remains open for no-device native codec CI; its proposed branch is not present in the current inventory.
- Issue #902 tracks authorized application of exact-head formatting patches; no branch protection or required-check bypass.
- Issue #903 tracks this audit refresh. No branch is obsolete or eligible for deletion.
- `feature_list.json` remains authoritative; no CLIENT-001, CLIENT-002 or PRO-003 acceptance field was changed.

---

## Live progress update — 2026-12-16 (after #893 branch reservation and PR #897 open)

- Protected `main`: `9e748ebc428f86c9aff8190f585a3eca88b71817`.
- Complete branch inventory: 6 refs total / 5 non-default. The open PRs are #889, #892, #896 and #897; #893 has a reserved empty branch pending the Gateway-authorized write path.
- PR #891 merged and its docs branch is absent. No current non-default branch is eligible for deletion: #889/#892 contain active mobile work, #896 contains the formatter artifact workflow, #897 contains the live audit update, and #893 is the reserved native-test branch.
- #889 remains Draft/REPAIR_THEN_REVIEW: exact-head Security and Commit Identity pass; Flutter customer format gate fails (14 files). Analysis and tests have not run.
- #892 remains Draft/REPAIR_THEN_REVIEW: exact-head Security and Commit Identity pass; Flutter professional format gate fails (11 files). The identity-bound encrypted POQ queue is implemented; pre-existing assignments still lack assignment/offer identifiers in the API projection (#343/#232), and availability CRUD is absent (#9/#232).
- #896's CI, Security and Commit Identity pass, but GitHub rejected the merge while required `guard` remained queued. The workflow is read-only and uploads exact-head formatter patches without branch writes.
- #897's CI, Security and Commit Identity pass at this snapshot; it records the six-ref inventory and the Gateway dependency.
- #893's reserved branch has no unique commit because direct workflow-file creation was rejected by branch protection. The configured Gateway App qualification request is pending the durable queue repair tracked in Gateway #6843/#6880; no bypass or direct-main write has been used.
- #893 native Android/iOS POQ codec tests, #894 branch audit, and #895 formatter artifacts are tracked independently.
- `feature_list.json` remains 95 records with zero accepted. No feature acceptance field, API/event/migration/OpenAPI contract, protected setting, or `main` history was changed in the mobile work.
- Historical #802/#803 audit is complete; the old 235-ref inventory is not current.

---

## Historical progress snapshot — 2026-12-16 (before #893 branch reservation and PR #897 open)

- Protected `main` is `9e748ebc428f86c9aff8190f585a3eca88b71817`.
- Complete branch enumeration: 5 refs total / 4 non-default (`work/issue-338-execution`, `feature/issue-339-professional-mobile-workspace`, `docs/issue-894-refresh-branch-lifecycle-after-mobile-work`, `ci/issue-895-dart-format-artifact)); page 2 was empty and terminal.
- Open PR inventory: #889, #892 and #896. PR #891 merged; its documentation branch is absent. No active branch is eligible for deletion.
- #889 remains Draft/REPAIR_THEN_REVIEW: exact-head repository verification, Security and Commit Identity pass; Flutter customer verification fails only at the formatter gate (14 files). Analysis and tests have not run.
- #892 remains Draft/REPAIR_THEN_REVIEW: exact-head repository verification, Security and Commit Identity pass; Flutter professional verification fails only at the formatter gate (11 files). Analysis and tests have not run. The app includes the identity-bound encrypted POQ queue, but existing assignments still lack assignment/offer identifiers in the API projection (#343/#232), and availability CRUD is absent (#9/#232).
- #896 adds a read-only exact-head formatter-patch artifact workflow; checks were queued at this snapshot. It does not write to PR branches or change existing gates.
- #893 tracks native Android/iOS POQ codec test execution; #894 tracks this documentation refresh; #895 tracks formatter patch artifacts.
- `feature_list.json` remains at 95 records; 0 are marked accepted by `passes=true` or `verified_by`. No feature acceptance field, API/event/migration/OpenAPI contract, protected setting, or `main` history was changed in the mobile work.
- Historical #802/#803 work is complete; the prior 235-ref inventory is not current.

---

## Latest live execution follow-up — 2026-12-16 (PR #889 head update / PR #891)

- Branch inventory is 3 refs total / 2 non-default; pagination completed with a 3-ref first page and an empty terminal second page.
- Open PR inventory is now exactly #889 and #891.
- PR #889 remains Draft/open/mergeable at head `52ce4688e1714c42251061a424c8e2e177d7761f`, based on `main` `7825ac9bc1cb9c80195c7c263e08e32714158625`. Its latest exact-head CI, Security and Commit Identity runs were pending at this read (49707939015, 49707938971, 49707939048 respectively).
- PR #891 is the documentation audit PR, open/non-draft/mergeable at head `f280580e31c087ae3bd7a259ba7339b664851827`, based on the same protected main SHA. Its exact-head CI, Security and Commit Identity runs were queued at this read (49707840794, 49707840814, 49707840863 respectively).
- PR #889 now includes serialized offline queue mutations and a regression test for enqueue-during-replay data loss; its README no longer lists implemented conditional/nested questionnaire rendering as unfinished.
- No branch disposition changed. #338 remains REPAIR_THEN_REVIEW until current-head formatting, analysis and Flutter tests pass. #890 remains active through PR #891 until its documentation checks pass and it merges. No branch was deleted or merged in this follow-up.

## Latest live execution checkpoint — 2026-12-16 (Issue #890 / PR #888 / PR #889)

- Protected `main` is `7825ac9bc1cb9c80195c7c263e08e32714158625`, the merge SHA of PR #888.
- Complete branch-name enumeration returned 3 refs on page 1 (cursor `Mw`) and 0 on page 2 (terminal cursor `null`): `main`, `work/issue-338-execution` and `docs/issue-890-refresh-live-branch-audit`. There are 2 non-default refs.
- Open-PR search returned only Draft PR #889. Its exact base is `main` at `7825ac9bc1cb9c80195c7c263e08e32714158625`; exact head is `faf216e19e837d295a6b4114e53f4f710de45628`. It remains open and mergeable, but not ready to merge.
- PR #888 merged at `7825ac9bc1cb9c80195c7c263e08e32714158625`. Superseded PR #887 is closed unmerged. Gateway GH-005 Issue #6798 completed with `status: ok` and deleted `heads/ci/issue-886-add-flutter-verification` at exact expected SHA `01eb09ed5f7566e3ae528cbfcd18f9e7c0e5c5c0`; Gateway run [49694763551](https://github.com/mojtaba-arvin/github-agent-gateway/actions/runs/49694763551). The result explicitly reports a non-atomic SHA preflight guard; no atomic compare-and-delete is claimed.
- PR #889 verification on exact head: Security [49701577245](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49701577245) passed; Commit Identity reruns [49707617756](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49707617756) and [49701577518](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49701577518) passed after the existing `allow-automation-commits` label was applied for the genuine GitHub App merge commit; Repository Verification passed in CI [49701577348](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49701577348). Flutter customer verification failed because 14 Dart files need formatting. Dependency resolution passed; analysis/tests were not reached. Other unrelated CI jobs were skipped and are not represented as passed.
- Active branch dispositions: #338 branch is `REPAIR_THEN_REVIEW` and remains preserved while formatting, Flutter tests, accessibility/widget coverage and platform runner acceptance remain. Issue #890 docs branch is `PRESERVE_ACTIVE` until this audit PR is merged. No non-default branch is currently a safe deletion candidate.
- The connected GitHub action set does not expose independent direct-ref reads or live ruleset listing. Exact SHAs are corroborated by PR metadata and pending-work index #873, not described as independent direct-ref reads. Gateway #6798's ruleset observation is historical to its execution time.
- No feature acceptance values, API/event/migration/OpenAPI contracts, protected settings, required checks, or `main` history were modified. No force-push or direct main write occurred.

## Latest live execution checkpoint — 2026-12-16 (post-PR #883)

- Protected `main` received PR #883 by squash merge at `378f80f747bf1310752a934a30c1ad943f73bcc6`; the exact reviewed PR head was `c72e9d4cf5daca0505e660845eb7b8f047daa7d1`.
- PR #883 exact-head checks: Repository Verification run [49602531155](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49602531155) passed; Security run [49602531219](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49602531219) passed; latest Commit Identity run [49602847047](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49602847047) passed. Superseded/cancelled Commit Identity run 49602531306 is not counted.
- PR #883 was non-draft, mergeable, 15 commits ahead / 0 behind current `main`, and had no unresolved review threads. No approval was required by the repository's current zero-approval ruleset.
- GitHub auto-deleted `feature/issue-297-provider-supply-analytics`. Complete branch enumeration (including the follow-up page) returned only `main`; the open-PR inventory was empty immediately after merge.
- Post-merge checks on merge commit `378f80f747bf1310752a934a30c1ad943f73bcc6` subsequently completed successfully: Repository Verification run [49676723713](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49676723713) passed (including Go race tests, PostgreSQL/browser/backup-restore E2E and production API image build); Security run [49676723748](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49676723748) passed (CodeQL Go, Python and JavaScript/TypeScript). Full Compose verification and dependency review were skipped by their path/eligibility rules; they are not claimed as executed.
- PR #883 delivers only the deterministic Analytics reducer and canonical event-consumer contract/test foundation. Issue #297 remains open. Provider/Trust lifecycle event production, persisted snapshot query/integration, source coverage, market-local snapshot scheduling, and late-event shadow-generation replay remain outstanding.
- The authoritative tenant/provider-to-market mapping and shared migration/runner allocation request is recorded in coordinator #232 (comment [7743600402](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-7743600402)). Current `provider_profiles` has no persisted market association; `markets` is global; a provider may have multiple service areas. Do not infer a market from service areas or deployment configuration. The requested migration slot remains unassigned while existing #714/#662 migration-071 proposals are reconciled.
- A follow-up execution checkpoint was recorded on Issue #297, and the coordinator was updated after the merge. No migration number, shared path, feature acceptance field, or production activation was changed.
- `feature_list.json` remains unchanged; no `passes=true` or `verified_by` value is claimed. The complete product remains M1–M14, and roadmap outcomes remain subject to their own evidence and dependencies.
- No direct write to protected `main`, force-push, ruleset bypass, required-check weakening, or branch deletion outside GitHub's PR auto-delete behavior occurred.

This checkpoint supersedes earlier live-inventory counts and SHA snapshots below; historical audit entries remain historical evidence.

---

## Latest live execution checkpoint — 2026-12-15 (post-GH-005 #6681, PR #877 and PR #860)

- Protected `main` at checkpoint: `e6f9c6588233064eb7497aa1903850421fd091b7`. This documentation update is delivered by PR #879 from Issue #878; no direct protected-branch write or history rewrite is used.
- Verified live inventory after GH-005 and while PR #879 is open: **2 refs total** — protected `main` at `e6f9c6588233064eb7497aa1903850421fd091b7`, and `docs/issue-878-refresh-post-merge-roadmap-inventory` at the current PR head. Open PR inventory: exactly PR #879.
- Branch lifecycle:
  - `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` at expected SHA `3c41223acf1c9fb886f04f4332ec73188f116b6d` was deleted through Gateway GH-005 request [#6681](https://github.com/mojtaba-arvin/github-agent-gateway/issues/6681), against default SHA `e6f9c6588233064eb7497aa1903850421fd091b7`. Gateway returned `status: ok`, `expected_sha_guard: true`, `atomic_sha_guard: false`, `lifecycle_disposition: DISCARD`, and `unique_content_discarded: true`; direct ref read-back returned 404 and the complete branch inventory now contains only `main` plus this documentation branch. The operation reported 26 commits ahead / 1002 behind, 9 changed paths, 7 discarded unique paths, 18 tree lookups, and one ignored machine-maintained `bootstrap:state` index Issue. No archive tag was created.
  - The seven discarded paths were reviewed against merged PR contents: PR #877 changes `apps/api/internal/analytics/projector.go`, `apps/api/internal/marketplace/analytics_projection_test.go`, `apps/api/internal/marketplace/order_history_test.go`, `apps/api/internal/marketplace/scheduled_orders.go`, and `apps/api/internal/marketplace/scheduled_orders_test.go`; PR #284 changes `apps/api/internal/marketplace/order_history_test.go`, `apps/api/internal/outbox/http_publisher_test.go`, and `packages/contracts/openapi.v1.json`. The branch's old tree snapshots were discarded, not archived; the current-main implementation deltas were reworked/replayed through #284 and #877. Gateway did not claim byte-for-byte preservation of the historical tree.
  - The first GH-005 request #6675 correctly failed closed because open parent Issue #87 still contained the stale branch reference. Issue #87 was reconciled to record #263 completion and PR #877 before the successful retry #6681.
  - `docs/issue-878-refresh-post-merge-roadmap-inventory` is the only remaining non-default ref and is owned by documentation PR #879; GitHub auto-deletes it after merge.
- PR and issue reconciliation:
  - PR #284 merged at `f924117ebbe009a44cb770bb20e869ff9fcb21a5`: shared additive event publisher/timeline compatibility.
  - PR #276 merged at `a3fe442a26d86dd8966ba2e63dad1275b95fda83`: canonical cancellation producer; source branch auto-deleted.
  - PR #877 merged at `5e852c10661f704fbd3cd5bb2da21ec0bb0ad882`: canonical scheduled-order producer and optional Analytics `service_form_version_id` metadata; Issue #263 is complete. Superseded PR #266 is closed unmerged.
  - PR #860 merged at `e6f9c6588233064eb7497aa1903850421fd091b7`: Growth recurrence persistence and fail-closed worker boundary; Issue #287 software implementation is complete.
  - PR #876 merged at `ad5589b464140b829d0884f362b9c3cd48e5ce2b`; Issue #875 is closed completed.
- Remaining activation/owner gates are deliberately separate from repository-owned implementation:
  - #626 remains open only for adopter-owned compatibility evidence required before enabling the opt-in B2B webhook worker. It does not block #263/#275 producer implementation or #87 software completion. B2B delivery remains disabled; no production sink was contacted and no test event was sent.
  - #869 remains open for explicit recurring-service pause/resume, fulfillment-context, consent-scope and retry/version policy. PR #860's worker is opt-in and fails closed until approved fulfillment-context and policy inputs exist; no recurring payment collection or Finance behavior is enabled.
  - #714 Professional Academy persistence/Trust integration has a complete allocation proposal submitted to coordinator #232; no migration or shared-path write is made before explicit allocation. The module-private foundation is merged in PR #713 (`0944092fa4368805bfe952c48fc3f35064bad7c8`); Trust's provider-neutral domain boundary is in PR #252 (`87006e261d808dcd0422cf503855534e1d13d873`).
  - #753 invoice routes remain gated on coordinator-owned shared route/OpenAPI allocation and adopter-approved tax/source evidence in #503. No tax/legal defaults or invoice issuance are inferred.
- The full product scope remains M1–M14, not an MVP. The current `feature_list.json` contains 95 feature entries, 0 with `passes: true`, and 0 with `verified_by` set. Merges and green workflows do not imply feature acceptance. No acceptance fields were changed.
- No direct write to protected `main`, force-push, ruleset bypass, required-check weakening, migration-number allocation, production activation or external consumer operation occurred. This checkpoint supersedes earlier live counts and SHA snapshots; historical audit entries below remain historical evidence.


---

## Latest live execution checkpoint — 2026-12-14 (post-PR #851)

- Protected `main`: `2fc2c5cd087b6261701c0fc3a42eefadcd389e96` (PR #851 squash merge).
- PR #851 delivered the purpose-specific consent source for #850: explicit fail-closed policy registry, PostgreSQL grant/revocation projections with append-only event history and idempotency, authenticated policy/current/grant/revoke endpoints, OpenAPI contracts, migration 069 and migration-runner registration. Exact-head verify, PostgreSQL/browser integration, Full Compose, production image builds, CodeQL (Go/JavaScript/Python), dependency review, Work Item Guard, Commit Identity and path classification were successful before merge. Issue #850 is closed completed.
- #287 is now the next consumer: Growth must use `consent.Service.Require` immediately before every recurring schedule generation. It must not create another consent store, use marketing/transactional preferences, or introduce payment/ledger behavior. Migration 070 and shared HTTP/OpenAPI paths remain coordinator-owned and require explicit #232 allocation.
- Live branch inventory: 4 refs total / 3 non-default. #266 (scheduled-order event producer) and #276 (cancellation producer) remain Draft and must be preserved while #626 lacks adopter-owned external consumer evidence or an approved migration/rollback window. Internal CI is not external-consumer acceptance.
- `feature/issue-337-order-approved-variations` remains the explicit empty no-delete/no-rewrite/no-reuse reservation. Issue #337 implementation was already delivered by PR #780; do not repurpose this ref.
- The #851 source branch `feature/issue-850-purpose-specific-consent` was automatically deleted after merge and is absent from the live branch inventory. No other branch was deleted or rewritten in this checkpoint.
- No feature acceptance fields were changed. PR #851 does not close broader PLAT-007 retention or secret-lifecycle work and does not complete GROW-002.

This checkpoint supersedes older branch counts and main SHA snapshots below; historical audit entries remain historical evidence.

---

## Latest live branch-lifecycle checkpoint — 2026-12-14 (post-PR #848)

- Protected `main`: `6b582bcf6536dac6ca1bad4465728abd716ddcda` (direct ref read-back; PR #848 is merged).
- Complete branch inventory: **4 refs total / 3 non-default**. The first 100-ref page returned all four refs; there is no second page. Independent direct-ref reads matched all four names and SHAs. Open PR inventory: exactly **2** (#266 and #276); both are Draft.
- `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` — `3c41223acf1c9fb886f04f4332ec73188f116b6d`, Draft PR #266 / Issue #263. Compare to current main: 26 ahead / 989 behind, diverged; nine changed paths. Preserve while #626 lacks adopter-owned consumer compatibility evidence. Do not merge, activate, or update/rewrite this branch before the gate is satisfied.
- `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` — `a89d79b5123d10df9081cc844ce7585670ad201d`, Draft PR #276 / Issue #275. Compare to current main: 11 ahead / 16 behind, diverged; three changed paths. Its latest exact-head CI, Security and Commit Identity runs are successful, but #626 remains a hard external compatibility gate. Preserve without update, merge or activation until that evidence exists.
- `feature/issue-337-order-approved-variations` — `efd320e45da6438eca91dae0ccd408324979f079`, explicit Issue #337 no-delete/no-rewrite/no-reuse reservation. Compare to main: 0 ahead / 987 behind and no changed paths. Preserve exactly as reserved; do not repurpose it. Issue #337's implementation is already delivered by merged PR #780 (merge SHA `38bdbfebe63b5f3d43a280004fc6345c75b935cb`); this ref is only the old empty reservation, which the Issue explicitly says to leave unchanged.
- Direct refs for all three non-default branches and main were read back independently. No in-progress workflow runs were returned for the three non-default refs.
- No branch meets terminal DELETE/DISCARD criteria. No deletion was attempted; the user's standing deletion authorization does not override the explicit #337 reservation or the active #626 dependencies.
- The earlier #314 branch is no longer present: its implementation was carried to main through PRs #833/#839, Issue #314 is complete, and the historical source ref was retired through verified Gateway GH-005 request #5889. Migration 068 is in main; migration 036 was not replayed.
- PR #848 restored the canonical Bootstrap dev27 branch-lifecycle skill and disposition playbook. PR #846 already refreshed the coordinator record. The current live coordinator checkpoint is Issue #232; #626 remains the only external evidence gate for #266/#276.
- No protected-main write, force-push, ruleset bypass, required-check weakening, migration change, production configuration change, or feature acceptance mutation occurred in this inventory pass.

This checkpoint supersedes older branch counts and SHA snapshots below; older entries remain historical evidence only.

---

## Latest live branch and roadmap checkpoint — 2026-12-14 (Issue #831)

- Live protected `main`: `1af1262bdd2a4e4689f4b028fc5abd98079153de`.
- Complete current inventory: 5 refs including main / 4 non-default; 2 open PRs (#266, #276); 96 open issues at repository metadata read. Branch and open-PR collections each fit in one 100-item page, and direct ref reads verified every non-default SHA.
- All four non-default branches remain justified and must be preserved: #266 and #276 are Draft and blocked by adopter-owned compatibility evidence in #626; #314 has unique code but a stale migration-036 collision and dependencies #87/#297/#299/#301; #337 is an explicitly preserved empty reservation. No merge or deletion is safe on the evidence currently available.
- Exact-head workflow results returned successful terminal Work Item Guard/Security/CI for #266, and Commit Identity/Security/CI for #276. These are repository checks, not external-consumer acceptance. No active runs were returned for the inspected heads.
- #314 must be rebuilt from current main only after #232 allocates a fresh migration slot (068+ currently unallocated) and the metric-family prerequisites are resolved. Do not merge its stale 036 migration branch.
- #825 protects the branch-maintenance workflow path; do not allow scheduled rebases or force-with-lease updates to rewrite externally gated Draft PR heads.
- No branch was changed or deleted; no feature acceptance fields, protected settings, migrations, or production configuration were modified.

This checkpoint supersedes earlier live-inventory counts and SHA snapshots below; historical audit evidence remains intact.

---

## Marketplace branch cleanup — final live state, 2026-12-14

Protected main is `333fcbf8271659d8f6ccb458fcd8280dc78d36cb` (PR #828). The seven exact refs in Gateway batch authorization #5385 were retired, plus the separate deferred Align source ref under #5405. Successful GH-005 terminal requests: #5402, #5388, #5389, #5390, #5391, #5415, #5419 and #5406. The #562 initial request #5387 and the initial #804/#812 requests #5392/#5393 failed closed; retries/corrected DELETE dispositions succeeded. All successful results verified the expected SHA and ref deletion. No archive tags, force-pushes, direct main writes, ruleset changes or required-check changes were used.

Before PR #830 merges, the live repository has 6 refs including main / 5 non-default; the documentation branch contains only the audit/progress documentation updates and is expected to auto-delete on merge. After normal PR merge and automatic branch deletion, the expected final inventory is 5 refs including main / 4 non-default:

- `feature/issue-263-emit-canonical-tenant-scoped-scheduled-order-events` — PR #266 Draft; preserve until adopter-owned #626 compatibility evidence exists.
- `fix/issue-275-migrate-cancellation-producers-to-canonical-tenant` — PR #276 Draft; preserve until adopter-owned #626 compatibility evidence exists.
- `feature/issue-314-analytics-event-time-finality` — active Issue #314; old migration 036 conflicts with main, so do not merge the stale branch. Rebuild only after fresh #232 allocation and prerequisite evidence.
- `feature/issue-337-order-approved-variations` — explicit no-delete/no-rewrite/no-reuse reservation.

Open PR inventory: #266, #276 and documentation PR #830. The implementation PRs remain Draft; internal CI cannot replace external consumer evidence. Issue #825 remains needs-human because its protected workflow file cannot be edited without the trusted maintainer path. Issue #232 remains open as coordinator. Align source branch #581 was deleted under #5405; closed PR #752 retains the proposal, and Align remains deferred.

This snapshot supersedes older inventory counts and stale branch-preservation notes elsewhere in this document. It does not mark product features accepted.

## Latest execution snapshot — 2026-12-14 (second branch cleanup)

- Protected main: 333fcbf8271659d8f6ccb458fcd8280dc78d36cb.
- The maintainer's explicit cleanup directive supersedes prior branch-specific historical-retention wording for #562, #598, #627, #657, #804 and #812. The deferred non-authorized Align source branch used by closed PR #752 was also retired; #337's explicit no-delete reservation remains.
- Eight additional refs were deleted through Gateway GH-005: #562 old/current-main, #627, #598, #657, #581 Align source, #804 and #812. Exact SHAs, replacement PRs, request IDs, run IDs and read-back evidence are recorded at the top of docs/branch-lifecycle-audit.md.
- Successful requests: #5388, #5389, #5390, #5391, #5402, #5406, #5415 and #5419. Initial failures were corrected: #5387 was blocked by an ambiguous longer branch reference in #623 and succeeded on retry #5402; #5392/#5393 were corrected from DISCARD to DELETE because no unique tree content remained.
- No archive tags were created. No direct main write, force-push, ruleset change, required-check change, migration allocation, or feature acceptance update occurred.
- Live branch inventory while documentation PR #830 is open: 6 refs including main / 5 non-default. After PR #830 merges and its branch auto-deletes, expected final inventory: 5 refs including main / 4 non-default.
- Open implementation PRs #266 and #276 remain Draft and blocked by adopter-owned compatibility evidence in #626. Do not merge or activate either producer until the external evidence is recorded.
- Active Issue #314 remains blocked by migration 036 collision and dependencies #297/#299/#301; keep its branch. Keep #337's explicit empty reservation. Align Issue #750 remains open as deferred future reintroduction record; its non-authorized source branch is gone and closed PR #752 retains the diff.
- Issues #734/#750 remain open for remaining/future work with no live implementation branch. #825 remains open/needs-human for protected Branch Maintenance.
- Exact final branch list and all issue dispositions are maintained in docs/branch-lifecycle-audit.md.

## Latest execution snapshot — 2026-12-14 (historical branch retention reset)

- Protected main: 47b1f58dd22fc4aa4a543d80ebff6f0b61a585fc (PR #826 merge SHA).
- The maintainer revoked the blanket historical-branch retention rule from Issue #802. Issue #827 tracks the durable documentation update; #802 remains closed as the completed audit.
- Gateway GH-022 qualification verified the exact public target and App installation 6081322 / 189590100 with the full GH-005 permission set.
- GH-005 deleted #719's superseded public resolver branch and #741's obsolete Align validation documentation branch through requests #5364 and #5365. Both were explicit DISCARD dispositions in batch authorization #5362; exact SHAs and terminal evidence are recorded at the top of docs/branch-lifecycle-audit.md.
- The #712 historical branch deletion was initially refused because active coordinator #232 still mentioned its old ref. The stale identifiers were removed from #232 while retaining the coordinator's historical decision; GH-005 retry #5370 then deleted the exact branch SHA and verified the disposition.
- Current live inventory after five deletions and creation of the #827 documentation branch: 14 refs including main / 13 non-default. Live read-back confirmed all five deleted refs are absent. The complete branch inventory is in docs/branch-lifecycle-audit.md.
- Open implementation PRs #266 and #276 remain Draft and blocked by adopter-owned compatibility evidence in #626. Documentation PR #828 carries the revised branch-retention policy and exact cleanup evidence. No producer activation or external sink test is authorized.
- Active work #314, #734, #750 and #825 remains open. The obsolete #734/#750 diagnostic branches were discarded; their remaining Issues are still open with no branch reserved. Independent branch-preservation instructions for #337, #562, #598, #627, #657, #804 and #812 remain in force.
- No feature acceptance flag, migration allocation, production configuration, protected workflow, ruleset or required check changed. No direct write or history rewrite was made to main.

## Latest execution snapshot — 2026-12-13 (after PR #822)

- Protected `main`: `c77dfaee187b7821f499a3b2e2925e02192dfdd4`.
- PR #822 merged by squash at `c77dfaee187b7821f499a3b2e2925e02192dfdd4` from exact head `c6e2f7263e2d5e43fd8f55343170d92aa362ee39`. It reconciles the shared migration queue after PRICE-004 migration 067, preserves the #87/#626 external consumer gates, and keeps #714 pending coordinator allocation. Source branch was automatically removed.
- Current branch inventory: **19 refs including main / 18 non-default**. Branch page 1 returned 19; page 2 returned 0. Open-PR inventory: **#266, #276 and #824**; page 1 returned 3; page 2 returned 0. The full per-branch disposition and exact SHAs are in [branch-lifecycle-audit.md](branch-lifecycle-audit.md).
- At the protected-main snapshot, no main-branch Actions runs remained active; main push CI and Security had passed. Scheduled Branch Maintenance run [49146831663](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49146831663) was cancelled through Gateway GH-002 after automatically rebasing PR #276; it was stopped before it changed PR #266. The subsequent PR #824 documentation update triggered its own exact-head CI/Security/Commit Identity/Guard runs, which are checked separately.
- PR #822 exact-head required contexts passed: `verify`, `detect`, `guard`, Commit Identity, dependency review and CodeQL Go/Python/JavaScript. PostgreSQL/browser integration, full Compose and production image builds were path-skipped for its documentation-only diff. No required context was bypassed.
- PR #266 remains Draft at `3c41223acf1c9fb886f04f4332ec73188f116b6d` (26 ahead / 973 behind); its exact-head `guard` failed and it was not changed by the cancelled maintenance run. PR #276 remains Draft at `a89d79b5123d10df9081cc844ce7585670ad201d` (11 ahead / 0 behind); Branch Maintenance #49146831663 automatically rebased it from `f7a01b3...` using `--force-with-lease`, then its exact-head verify, PostgreSQL/browser, production image, Security/CodeQL, dependency, Guard and Commit Identity checks all passed. Both PRs remain blocked by missing adopter-owned evidence in #626; do not merge or activate external event producers.
- Migration 067 is implemented on main via PR #817 and registered exactly once. Migration 068+ remains unallocated. #714 awaits explicit #232 coordinator allocation. #753 invoice routes remain gated by #232 and #503.
- Existing automation rewrote PR #276 as described above; this execution did not push or rewrite any branch. No branch was deleted, no ruleset bypass occurred, and no feature acceptance flag changed. Issue #825 (`needs-human`) tracks the protected branch-maintenance workflow correction; its protected path is not edited in this PR.
- Issue #823 owns this documentation-only refresh; implementation/runtime state and `feature_list.json` acceptance fields are unchanged.

# Development Progress

> Rolling evidence snapshot: 2026-12-13 (refreshed after live branch-lifecycle reconciliation). Earlier snapshots remain historical evidence. Never mark a feature accepted without reproducible evidence reviewed and recorded by the authorized maintainer.

## Latest execution snapshot — 2026-12-13 (after PR #819)

- Protected `main`: `2b36d1983a4262168110b12a88516ec93b0b9d03`. The 18-ref snapshot below is immediately before creating Issue #820's temporary audit branch; that branch is intentionally excluded.
- Branch inventory: **18 refs including main / 17 non-default**. Page 1 returned 18, page 2 returned 0, and the complete matching-refs set is identical. The Issue #820 audit branch was created after this snapshot and is intentionally excluded.
- Open-PR inventory: **#266 and #276 only**; page 1 returned 2 and page 2 returned 0. Both remain Draft. #266 is 26 ahead / 970 behind; #276 is 14 ahead / 4 behind. Both remain gated by adopter-owned compatibility evidence in #626.
- Deterministic branch reconciliation from Bootstrap `reconcile_inventory(snapshot)`: `inventory_complete=true`; both open PR heads are `MATCHED`; 18 branch records reconciled. No queued/in-progress/waiting/pending/requested target Actions runs remained at this snapshot.
- PR #816 merged at `98d5c4d84bf533f80fa7711bd86e910eb98bc54d`. It adds the `workflow_dispatch.verify_full` boolean input, Gateway request-ID correlation through `gateway_request_id` / `run-name`, a dedicated `make verify-full` job, automatic full verification for migration/Compose/verification/CI inputs, and aggregate-check enforcement. Its source branch is no longer present in the live branch inventory.
- PR #817 merged by squash at `96e94bf6f2c871372e596e7cdda3fdbf5de23291` from exact head `8608d2916dcccdf04c1bcfca7553ca18f59cef76`. It contains exactly four implementation files; its source branch is no longer present after merge.
- PR #819 merged by squash at `2b36d1983a4262168110b12a88516ec93b0b9d03`; it refreshed `docs/branch-lifecycle-audit.md` and `docs/progress.md`, and its source branch was auto-deleted.
- PR #813 is closed unmerged as superseded by #817. Its branch `fix/issue-812-port-menu-identity-guard` is deliberately retained at `8d66f0a85f38d0d01083de8b26d1fde0956a215c`; it is 5 ahead / 2 behind current main. Its tree differs from current main only in the two docs files merged by #819; all four implementation blobs are identical to the merged #817 blobs. No force-push or history rewrite was used.
- Exact-head PR #817 CI run [#49137434420](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49137434420) passed. Gateway-dispatched `workflow_dispatch.verify_full=true` run [#49137702777](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49137702777) also passed on the exact PR head.
- Post-merge main CI run [#49138109325](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138109325) passed, including `make verify-full`, repository verification, PostgreSQL/browser/backup-restore integration, production image builds and aggregate `verify`. Main Security run [#49138109310](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138109310) passed CodeQL Go, Python and JavaScript/TypeScript.
- Post-merge docs-refresh CI [#49138965963](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138965963) and Security [#49138965951](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138965951) also passed on main SHA `2b36d1983a4262168110b12a88516ec93b0b9d03`.
- Main contains **67 SQL migrations (001–067)**. Migration 067 appears exactly once in the migration runner and once in the PostgreSQL test fixture. It remains exclusively allocated to PRICE-004 / #804 through coordinator #232 and merged PR #806; migration 068+ remains unallocated.
- `feature_list.json` remains **95 entries / 0 accepted pass flags**. No feature acceptance flag, production configuration or runtime activation was changed by these merges.

## Current roadmap execution — PRICE-004 identity integrity (#804)

- Allocation source: coordinator #232, recorded in merged PR #806 at `4b9e3d272390d0de6b31e9bb02183da5e14ff556`. Migration 067 remains exclusively assigned to the PRICE-004 identity-integrity follow-up; no new migration number was allocated.
- Implementation merged through PR #817 at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`. The merged files are:
  - `apps/api/cmd/migrate/main.go` — one migration-067 runner registration.
  - `apps/api/internal/marketplace/service_packages_postgres_test.go`.
  - `apps/api/internal/marketplace/service_price_menu_identity_guard_postgres_test.go`.
  - `apps/api/migrations/067_service_package_menu_identity_guard.sql`.
- Migration 067 is additive. It prevents changing a referenced `service_price_menus.category_id/service_code` identity after either an immutable price-version or service-package reference exists. Reference INSERTs take `FOR SHARE` locks; identity UPDATEs take the conflicting row lock before checking both reference tables.
- PostgreSQL tests cover both reference tables, both concurrent insert/update orderings, identity immutability, unchanged-identity updates and the unrelated `active_version_id` update. The migration runner and test fixture each reference migration 067 exactly once.
- Exact-head validation passed: `make verify-full`, repository verification including Go race tests and Compose validation, PostgreSQL/browser/backup-restore E2E, production API/Web image builds, CodeQL Go/Python/JavaScript, dependency review, Work Item Guard and Commit Identity. The Gateway-dispatched run and post-merge main CI are linked above.
- PR #813 was closed as superseded; its original branch remains preserved as historical evidence. PR #817 is the sole merged implementation line. PR #812 is closed by the merge.
- PRICE-004 product acceptance remains separate: Issue #340 is still open and `feature_list.json` still has zero accepted pass flags. Do not infer product acceptance or production activation from the migration merge and green CI.
- No new HTTP/OpenAPI route, payment-provider call, ledger posting, invoice issuance, event emission or production activation was added by this identity guard.
- Remaining repository blockers are #266/#276, which stay Draft until adopter-owned #626 compatibility evidence is supplied. Do not merge or activate those event-producer changes without that evidence.

## Product direction

AI Service Marketplace is a complete open-source, self-hostable, multi-market home-services platform spanning M1–M14. It is not an MVP, demo-only product or single vertical slice. See [README](../README.md), [Product Scope](product-scope.md), [Business Vision](vision/business-plan.md), [Technical Plan](vision/tech-plan.md) and [Roadmap](ROADMAP.md).

## Integrated on main

- Main at snapshot: `0d2d67a274cbbb106b0ac52385cb1a445f46373d` (after PR #220).
- PRs #146, #150, #149, #152, #148, #193, #194, #195, #196, #197, #198, #199, #200, #201, #202, #203, #204, #206, #208, #209, #210, #211, #212, #213, #214 and #215 are merged. #205 and #207 were closed as superseded by refreshed PRs #206 and #208. #148 adds deterministic AI timeout, caller-cancellation and output-bound tests; it does not by itself establish product-level AI safety acceptance. #195/#197 record analytics runtime and release-gate decisions; #198 delivers the historical rebuild/rollback command; #199 records that delivery and its remaining gates; #200 refreshes deployment and analytics operations guidance.
- PR #194: migration 030, tenant/generation-scoped immutable analytics facts and quarantine, per-tenant active-generation pointer, bounded live analytics worker, active-generation-only summaries with pending-event readiness, production image and optional Compose profile. PostgreSQL integration tests cover restart, generation mismatch, idempotency, shadow isolation and pointer cutover; CI/E2E/Security/CodeQL/Agent Guard passed on exact head.
- PR #196: authenticated `GET /v1/operator/analytics/summary`, operator-only `analytics:read`, tenant taken exclusively from the authenticated principal, RFC3339 bounded-window validation, `Cache-Control: private, no-store`, OpenAPI/metric contracts, and PostgreSQL privacy/quarantine/immutability/idempotency plus route-authorization tests. Exact-head Go tests, E2E, Compose validation, API/web image builds, Security/CodeQL and Agent Guard passed.
- PR #200: corrects deployment evidence and adds a guarded analytics rebuild/cutover/worker-handoff/rollback runbook. It is documentation only; no production deployment or analytics operation is claimed.
- PR #201: reconciles Golden Dataset v2 and Prompt Governance documentation, separating offline evaluator results from live-model acceptance.
- PR #202: records the existing tenant-scoped append-only support action audit implementation (SUP-002) with code, migration and test evidence; maintainer verification remains pending.
- Go/PostgreSQL modular-monolith API; Next.js customer web; React/Vite operator UI; Flutter mobile direction; isolated Python AI workloads.
- Identity/tenant memberships, customer order workflows, professional eligibility, scheduling, availability, dispatch, cancellation, history and transactional outbox.
- Immutable ledger primitives, payment adapter boundaries, market configuration/localization, B2B foundations, migrations, Compose deployment, CI, E2E, backup/restore, CodeQL, Dependency Review and Agent Guard.
- PR #156: complete fourteen-domain product definition, adopter-facing README, business/technical vision and dependency-aware roadmap.
- PRs #159/#162: grounded Professional Copilot and append-only market-configuration audit with before/after snapshots.
- PRs #168/#180: dynamic service-form validation and market/locale version publication lifecycle.
- PR #171: initial 77-feature inventory; all entries remained passes=false.
- PRs #175/#177: session-bound device inventory/revocation and evidence-grounded Dispute Triage advisory boundary.
- PR #181 (`6167b8fcbf79cbe24e26296237373453ab701910`): published-form answer validation, immutable order snapshots and semantic idempotent replay.
- PR #182 (`57ad0061c4f621a141b2169ccce5534cf8f4321e`): corrected full-product language, web security docs and deployment/contract boundaries.
- PR #183 (`2eada2b6242276c0719e778ab5d77aa743418bb0`): recursive customer questionnaire renderer and structured answer submission.
- PR #184 (`f7431d3570030f6ac0d4d70bc4c9fab76e0df7f0`): expanded the inventory from 79 to 93 features with 14 additional M1–M14 capabilities; updated module specs and issue epics.
- SUP-002 is already implemented with SUP-001 in `support_cases.go` and migration `021_support_cases.sql`: case creation, assignment and status transitions append actor/action/reason/before-after audit events transactionally; PostgreSQL rejects UPDATE/DELETE. `support_cases_test.go` exercises lifecycle, inactive-agent and ownership denials, invalid transitions and event counts. maintainer verification remains pending; do not mark passes=true.

These are repository capabilities, not evidence that every domain is complete or that a production marketplace is publicly deployed.

## Product workstreams and gates

1. **M1 Identity/privacy:** trusted-device attestation/step-up policy; privacy export/deletion only under approved policy.
2. **M2 Catalog/pricing:** form lifecycle and order snapshots, immutable price rules, packages/subscriptions and localized SEO.
3. **M3/M4 Customer/professional:** intake, scheduling, estimates, tracking, masked communications, completion/variations/reviews/reorder; onboarding/KYC/academy, quotes, earnings, CRM and offline-safe mobile.
4. **M5 Matching:** broadcast/sequential/customer-choice strategies, reassignment, capacity and advisory demand/supply forecasts.
5. **M6 Finance:** escrow/holds, payouts/refunds/chargebacks, tax/invoices/reconciliation; gated on automated Order/Ledger invariants and maintainer review of the resulting evidence.
6. **M7/M8 Trust and communications:** SOS/claims/disputes/moderation/audit, consent-separated channels, protected chat and support copilot.
7. **M9/M10 Admin and growth:** guarded state machine, step-up approval, queues/dashboards, SEO/referrals/campaigns/experiments/lifecycle.
8. **M11/M12 B2B and data:** property-attributed orders/ledger, contracts/webhooks, canonical events, replayable projections and warehouse/dashboards.
9. **M13/M14 Platform and AI:** market/adapters, privacy/DR/observability, Intake/Pro/Dispute/Support/Fraud/Quality/Forecast AI.

## Hard blockers and safety boundaries

- #110: external consumer compatibility for canonical scheduled-order events; include optional `service_form_version_id` from #181 in the consumer compatibility review. Do not infer external compatibility from internal publisher/timeline tests.
- #133 is closed as superseded by #194 and #196. Do not reopen or reintroduce its migration 025 or duplicate projector/summary package. Its former API route/contracts work was reconstructed against current main and merged in #196.
- PR #194 provides live polling without a monotonically advancing ID watermark: query bounded outbox rows absent from the generation-specific `processed_events`, then call transactional `Consumer.Process`. Keep this pattern; PostgreSQL sequence IDs can commit out of order.
- PR #196 exposes the summary API, but `data_ready` is an ingestion-lag indicator only: it is not event-time finality, a late-arrival watermark, or a finance/contractual close signal.
- PR #198 (`c322bad528d84753c64bc7ecfad12b76d84540ee`) adds the one-shot shadow-generation rebuild/rollback command. It uses generation-scoped `processed_events` polling without an ID watermark, tenant-scoped advisory locking, source/processed/fact/quarantine one-to-one validation, source-payload SHA-256 verification, a guarded pending-event check, and an atomic generation-state/active-pointer cutover. Rollback catches a retained retired generation up, validates it, then atomically restores its pointer. The production image packages the command and Compose/runbook describe the one-shot workflow. Exact-head CI, PostgreSQL integration, Security, all CodeQL languages, and Agent Guard passed before merge. This closes the repository implementation gap for historical rebuild, but not operational proof: no real production rebuild/cutover, live-worker handoff observation, load rehearsal, maintainer review of analytics operational evidence, or metric late-arrival/finality policy is claimed. Keep AN-001/AN-002 `passes:false` until maintainer acceptance and metric semantics are signed off.
- #137: canonical cancellation-event compatibility. Preserve legacy payloads for existing event types; add canonical data additively or under a versioned event contract, with old/new contract tests and a recorded consumer migration plan. Repository docs identify only a generic optional HTTPS sink; no actual sink/owner/contract is recorded.
- B2B billing waits for automated Order/Ledger invariants and maintainer evidence review (#57/#10) and canonical event readiness (#87).
- No retention duration, privacy policy, fairness threshold, tax/legal rule or regulated-provider approval is invented.
- GitHub security settings require owner-side confirmation; AI affecting money, safety, identity, access or reputation remains advisory until deterministic policy and/or authorized human approval.
- Fake adapters are for local/CI only; no real payment capture, KYC or production messaging is implied.

## Acceptance and execution rules

- `feature_list.json` is the structured 93-feature inventory; as of 2026-11-25, 0/93 have maintainer acceptance evidence recorded. This is an acceptance-evidence count, not an implementation count. Do not set passes=true from CI alone.
- Keep module ownership and public API/event boundaries; use small independent PRs and work on other tasks while CI runs.
- Required checks must pass on current PR head and current main base. Do not bypass branch protection, security gates or maintainer verification.
- `progress.md` records evidence; roadmap records intended outcomes. Neither substitutes for issue-level acceptance.
- Local GitHub CLI access from this runtime was unavailable (DNS); GitHub-hosted CI is the execution evidence. No local test success is claimed.

## Latest delivery — 2026-11-25

- PR #198 merged as `c322bad528d84753c64bc7ecfad12b76d84540ee` after exact-head CI, PostgreSQL integration, Security/CodeQL and Agent Guard all passed.
- PR #200 merged as `61d3528ad2ca451aad841e831ebd46a5d9d474c7`; deployment and analytics runbooks now reflect the integrated repository evidence and retain explicit external-operation gates.
- PR #201 merged as `9bc0ae14338b340868517766e3f9a8325a1e9513`; Golden Dataset v2 and Prompt Governance evidence is clarified.
- PR #202 merged as `8022c689c5183ae85b12da22406f0ce283d74315`; SUP-002 implementation evidence is reconciled without changing maintainer acceptance status.
- The rebuild tool is a guarded one-shot operation, not an automatic deployment hook. Never execute it against production without a tenant/generation-specific change plan, a fresh generation ID, a database backup/restore checkpoint and a monitored worker handoff.
- The old generation is retained for rollback. Do not add automated generation deletion until retention, privacy and recovery policies are explicitly defined.
- The rebuild command catches events committed before the cutover snapshot; events committed after cutover are expected to be consumed by the new live worker after it is restarted with the new generation. Production cutover still needs an observed end-to-end run.
- `data_ready` continues to mean ingestion backlog drained only; it is not event-time finality, financial close, or contractual completion.


## Latest delivery — 2026-11-25 (ADMIN-001 / TRUST-002)

- PR #203 refreshed this progress snapshot through PR #202; PRs #204 and #206 then merged the ADMIN-001 and TRUST-002 architecture decisions (ADRs 0007 and 0008).
- PR #208 merged as `b2e961d91c0362b98c3f20b8dbbd450d9338c30a` after exact-head CI, Security (including all CodeQL jobs) and Agent Guard succeeded. It adds migration 031 for tenant-scoped operator action grants, a one-time per-tenant bootstrap marker, append-only permission audit events, and a deployment-only bootstrap command packaged in the API image.
- PR #208 is provisioning infrastructure only. ADMIN-001 is **not** complete: persisted grants are not yet enforced at every sensitive Store boundary; runtime grant/revoke operations, no-self-grant authority, transaction-aware authorization, and concurrency/negative tests remain. Existing operator memberships are deliberately not grandfathered.
- TRUST-002 intake is implemented in PR #211: order-bound reports, reporter-only reads, append-only audit, bounded fields and opaque evidence references. The reviewer workflow follows ADR 0008 and PR #214's explicit same-tenant `incident:review` grant; private evidence storage/access and adopter-configured retention remain separate boundaries. Do not imply emergency monitoring or guaranteed response.
- PRs #205 and #207 are superseded and closed. Their old branches may be deleted; refreshed PR branches #206 and #208 contain the retained work.
- No acceptance flags changed: `feature_list.json` remains 0/93 with maintainer acceptance evidence recorded. CI proves repository checks, not complete product acceptance or production operation.

## Current execution priorities

1. **P0 — Deployment Foundation / Core QA:** repository assets and CI rehearsals are integrated, but a real host, DNS, OTP delivery, production secrets, deployment, public smoke test, backup/restore and exact-deployment end-to-end validation and maintainer evidence review are still external gates.
2. **P1 — ADMIN-001 operational acceptance:** runtime grant enforcement and tenant-scoped grant/revoke APIs are merged in PR #213; validate real tenant bootstrap, permission-manager recovery and maintainer acceptance.
3. **P1 — TRUST-002 evidence lifecycle:** add a dedicated `incident:evidence:manage` permission, audited retention/legal-hold administration, retryable expiry deletion and PostgreSQL-backed evidence-handler regression tests; then complete maintainer acceptance.
4. **P1 — Event Compatibility:** #110 and #137 remain blocked on external consumer compatibility evidence and a migration window. Do not change or merge payload contracts without it.
5. **P1 — Analytics / Support Audit:** rebuild/rollback and support audit code are integrated; real operational execution and maintainer acceptance remain.
6. **P2 — Remaining M1–M14 scope:** continue the complete product roadmap; do not collapse it into the initial workflow baseline.

## Persistent engineering decisions

- ADMIN-001: RoleOperator membership is eligibility, not authorization. Sensitive actions require a persisted `(identity_id, tenant_id, action)` grant. Keep `Actor` transport-neutral; enforce in the Store/application transaction that performs the protected mutation. Unknown actions and absent/revoked grants deny. No implicit grandfathering and no self-grant.
- Bootstrap: one-time, explicit deployment-controlled action set and reason, existing operator membership required, serializable transaction and tenant lock, immutable audit. Never bootstrap through OTP, login, HTTP, CI or normal application startup.
- Revocation consistency: authorization and protected mutation must share one transaction/locking boundary so a concurrent revoke cannot race past a sensitive operation.
- TRUST-002: incident intake is not an emergency response channel. Derive tenant from the persisted order, authorize reporters against order participation, and never accept a tenant ID from request input. AI may advise but must not decide severity, liability, refund or closure.
- Event contracts: retain #110/#137 branches while external compatibility is unresolved. Internal tests are not evidence of consumer migration approval.
- Do not mark any feature `passes=true` from CI, merged code or architecture documentation alone.


## Latest delivery — 2026-11-25 (ADMIN-001 runtime / TRUST-002 reviewer workflow)

- PR #210 merged with merge commit `73a0a32c02afdcdff78fc3de5e89b626dc401a04`. It adds migration 032, a composite unique key and FK binding each permission audit event to the exact grant tuple `(grant_id, tenant_id, identity_id, action)`. This closes the audit-tuple integrity prerequisite only.
- PR #211 merged as `f3197510b94ab7b29d348cd97d0a58b3cd4cb95b` after CI, Security/CodeQL and Agent Guard passed on exact head `a43b76295e916dbd9902c48c5cbfa9b0fca68e78`. It contains migration 033 and the first TRUST-002 order-bound incident intake slice. Reviewer workflow was delivered later in PR #215; private evidence storage/access, retention and maintainer acceptance remain out of scope.
- PR #212 merged the progress snapshot documentation.
- PR #213 merged as `88ec53e396fb411dfe7930b218b76cf478c1ec60` after CI, PostgreSQL tests, browser E2E, Compose, production image builds, all CodeQL languages and Agent Guard passed on exact head `3f358b0d616cc6d71316e18490082a55db0b46fa`. It adds explicit transaction-bound operator grants, one-way revocation, audit, tenant-scoped grant-management APIs and least-privilege E2E bootstrap.
- PR #214 merged the TRUST-002 reviewer authorization and transition ADR: dedicated `incident:review` grant, same-tenant active reviewers, support-role insufficiency, forward-only transitions and reasoned same-transaction audit.
- PR #215 merged as `3078e2112ae8ecd8c4418d171c02711e4a4421b3` after CI, PostgreSQL and HTTP integration tests, browser E2E, Compose, production API/web images, all CodeQL languages and Agent Guard passed on exact head `c8bd5d71198bb5b25d585eec5ba2694e17ed165c`. It delivers tenant-scoped reviewer queue/read/transition APIs, active same-tenant assignment, reasoned severity/status changes and a database trigger requiring matching same-transaction audit.
- ADMIN-001 runtime enforcement is implemented in PR #213: transaction-bound checks cover operator order/provider/analytics reads; market and catalog configuration; service-form publishing; provider verification, availability and booking; dispatch candidate/offer operations; cancellation-policy writes; and professional-verification review/evidence reads. Pure `Authorize` denies operator actions without persisted grant context. The tenant-scoped grant history/create/revoke API requires `operator:permissions:manage`; self-grant and self-revocation are denied. maintainer acceptance remains pending.
- PR #110 and #137 remain open and blocked on external consumer compatibility evidence. Keep their branches.
- No feature acceptance flags changed: `feature_list.json` remains 0/93 with maintainer acceptance evidence recorded. CI and merged code are not maintainer acceptance evidence.





## Current operational priorities after PR #220 — 2026-11-26

1. TRUST-002 evidence lifecycle: PR #550 merged the separate `incident:evidence:manage` grant and audited retention/legal-hold API as migration 037. Issue #318 is extracting retryable deletion, permanent tombstones, orphan inventory and key rotation from its historical stacked branch onto current main as migrations 038/039; exact-head checks and coordinated restore remain required. Keep opaque refs non-public and do not invent retention periods.
2. Deployment/Core QA: execute against real adopter infrastructure and maintainer verification; GitHub CI cannot provide host, DNS, OTP provider, production secrets or backup-restore acceptance.
3. ADMIN-001: review recorded tenant-isolation, bootstrap-recovery and permission-revocation test evidence; merged implementation is not acceptance.
4. Analytics/Support: execute the merged runbooks and retain operational evidence.
5. Event compatibility #110/#137: await external consumer compatibility approval; do not change event contracts without it.

maintainer acceptance remains `0/93`. No feature pass flag is changed by these merges.


## Latest delivery — 2026-11-26 (TRUST-002 private evidence)

- PR #216 merged the progress reconciliation. PR #218 merged as `4879935e770eacf6cf472267b6c5e87034f50eec`, recording ADR 0009's provider-neutral private-evidence boundary.
- PR #219 merged as `e8593a64ac07133fc86b5b20db70ddcc8faa77f2` after exact-head CI, Security (all CodeQL languages) and Agent Guard passed. It adds migration 035; a replaceable private storage interface and self-hosted filesystem adapter; AES-256-GCM encryption with versioned key IDs; reporter upload and reporter/reviewer evidence listing and retrieval; byte/item limits, content sniffing and ClamAV scanning; append-only access audit; production configuration, OpenAPI and deployment documentation.
- Production startup fails closed without the storage root, valid key ring, explicit allowed media types and private clamd endpoint. No public/presigned URLs or plaintext/unscanned fallback are introduced.
- PR #220 merged as `0d2d67a274cbbb106b0ac52385cb1a445f46373d`; it adds the maintainer acceptance matrix covering authorization, tenant isolation, scanner failures, append-only audit, encryption, key rotation, retention boundaries and restore. The matrix is a procedure, not maintainer acceptance evidence.
- Explicit remaining work: retention expiry currently denies retrieval but does not delete bytes; legal-hold metadata has no separately permissioned, audited operator workflow; retryable deletion and backup-expiry coordination are not implemented; key rotation compatibility exists but re-encryption/restore rehearsal remains; maintainer acceptance is pending.
- Automated test work: existing evidence unit tests cover encryption, key-ID compatibility, private filesystem behavior and scanner framing/fail-closed behavior. New PostgreSQL-backed HTTP regression coverage is in progress on branch `test/trust-002-evidence-http-integration`: reporter/reviewer upload/list/download, unrelated reporter and support-role denial, scanner failure/rejection, per-report quota, retention expiry and audit outcomes. The branch has not yet passed CI or merged; do not claim this coverage is verified.
- TRUST-002 remains incomplete. ADMIN-001, Deployment/Core QA, Analytics/Support and Event Compatibility retain their existing operational evidence gates. #110/#137 remain blocked on external consumer confirmation.
- maintainer acceptance remains `0/93`; no `passes: true` flags changed.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


## Latest delivery — 2026-11-29 (TRUST-002 evidence lifecycle administration)

- PR #249 adds a separate tenant-scoped `incident:evidence:manage` grant and a reason-required API for explicit evidence expiry/legal-hold changes. Lifecycle mutation and before/after audit snapshots share one transaction; reviewer and Support permissions do not imply management authority.
- Migration 037 extends permission and evidence-audit contracts. No default retention period or byte deletion is introduced by this slice.
- PR #249 was refreshed onto current `main` without rewriting its original branch history. Exact-head CI, Security and Work Item Guard must pass on the refreshed merge commit before merge.
- Issue #318 remains responsible for retryable byte deletion, tombstones, orphan inventory, key re-encryption and coordinated restore evidence. No feature acceptance flag is changed.


## Latest delivery — 2026-11-30 (TRUST-002 reconciliation)

- PR #550 merged as `d79fda50f5abb84e9c5b5d7960d8a7001b1c9fff`; migration 037 is the separately authorized evidence lifecycle API. Issue #217 is closed.
- The full deletion/recovery source is PR #351, based on the historical #217 branch. Do not retarget that stacked PR. A current-main extraction is underway as PR replacement branch `feature/issue-318-retryable-evidence-deletion-current-main-v2`, assigning migration 038 to deletion/tombstones and 039 to orphan inventory.
- The replacement includes retryable deletion, row locks/leases/claim tokens, permanent tombstones, append-only outcomes, fingerprint-only orphan inventory, atomic offline key re-encryption, and tests. It has not yet passed exact-head checks.
- No automatic deletion may be enabled without explicit expiry and legal-hold state. Backup expiry and coordinated restore remain adopter-operated; historical keys must remain available until the coordinated restore rehearsal is recorded.
- #502 remains open for adopter-approved retention/deletion/backup/key policy evidence. #318 remains open; no feature acceptance fields changed.


## Coordinator refresh — 2026-12-01 (post #639)

- PR #683 merged the 53-commit current-main replay for tenant membership lifecycle at `e587c4a5d37066a1a0669dced20965a35e827951`; exact-head CI, Security, Work Item Guard and Commit identity passed. Issue #639 is closed completed. Migration 052 is registered.
- #654 is the next security-oriented integration candidate. Its signed recovery design is merged; Draft PR #682 contains only the pure verifier. Runtime command, persistent replay protection, append-only recovery audit and PostgreSQL concurrency/replay tests remain. Migration 053 is allocated exclusively to #654 after #232 revalidated the live runner, migration 052, bootstrap schema and recovery contract; no 054+ number is allocated.
- PR #681's previous queue snapshot predates #639's merge and must not be merged unchanged. The refreshed queue is recorded in `docs/integration/shared-contract-integration-queue.md` on the current-main coordinator branch.
- PRs #266/#276 remain blocked on adopter-owned consumer compatibility evidence #626. Internal CI is not external consumer proof.
- No production configuration, credentials, feature acceptance flags or real user data were changed.


## Coordinator refresh — 2026-12-01 (post #654)

- Main is `2f894a7ccb22754aa8a97ed7ede729fe967d1c6d`; migrations 001–053 are registered.
- PR #685 completed signed permission-manager recovery and migration 053. No live tenant, grant, private key or production credential was changed.
- PR #686 is a Draft module-private #536 credential persistence implementation. It also corrects the identity-less authorization resolver interface; shared migration 054, action grant, routes and OpenAPI remain coordinator-owned and unallocated.
- #537 durable webhook persistence and #631 finance exposure are candidates for the next serialized integration slot; do not allocate 054 until the live registry and dependencies are revalidated.
- PR #684 is the current-main coordinator documentation refresh; PR #681 was closed as superseded.


## Coordinator refresh — 2026-12-01 (FIN-007 priority)

- Main at refresh: `6bffc6a2fde446b6c80bb98e99134b94ab6a7921`; migrations 001–053 are merged and registered.
- Product-priority decision: migration 054 is allocated exclusively to #631 because the cumulative source-capture exposure invariant is the highest-priority financial safety gate before any future live provider execution or available-balance use.
- Draft PR #689 locks the immutable capture attribution row, resolves idempotency before reservation, enforces the aggregate in the same PostgreSQL transaction, and adds a covering index only. Pending/unknown cases stay reserved; failed payout/refund releases require authenticated no-effect evidence; chargebacks remain reserved because the current model cannot represent authoritative withdrawal/win evidence; only a reconciled exact payout reversal offsets its original payout.
- #536 / Draft PR #686 and #537 / Draft PR #688 module-private repositories can continue in parallel. Their shared schemas/routes/outbox remain later coordinator slots; migration 055+ is unallocated.
- No provider submission, production credential, available-balance feature, feature acceptance flag or live financial data was changed.


## Latest delivery — 2026-12-12 (IDENT-008/009 shared integration in progress)

- Issue #273 now reserves the exact worker branch `feature/issue-273-address-book-identity-providers-current-main` with base `main`. Draft PR #781 is the current implementation line; the historical recovery branch remains unchanged.
- PR #781 proposes migration 064 and migration-runner registration for tenant/market/locale-scoped saved addresses, unique provider-subject links, SHA-256-only one-time nonces, and immutable order-address snapshots.
- The API implementation adds customer address CRUD/default selection, capability-gated provider nonce/link/login routes, optional injected geocoder adapters, saved-address selection during order creation, and exact order-address retrieval for only the owning customer or currently assigned professional.
- Default address uniqueness is per identity/tenant/market across locales. Order address snapshots are immutable and excluded from general order lists and event payloads. Address deletion is restricted while referenced by order history.
- Provider verifiers, market capability matrices and geocoder adapters remain explicit injected configuration. No live credentials, live provider clients, or production provider activation are included; missing configuration fails closed.
- Exact-head CI, PostgreSQL migration/integration tests, Security/CodeQL, Work Item Guard and Commit Identity must pass before merge. The PR remains Draft and no maintainer acceptance or feature pass flag is claimed.
- PRs #266/#276 remain blocked on external consumer compatibility evidence #626; internal CI is not a substitute. Keep their branches and do not merge them without the adopter-owned evidence.
- The shared integration queue document is still an older snapshot and must be reconciled by coordinator Issue #232 against the live migration registry and current default-branch SHA before allocating any later shared migration. Migration 064 is already allocated to #273; do not allocate 065+ from the stale queue snapshot.
- No `feature_list.json` acceptance fields changed.


## Branch lifecycle reconciliation — 2026-12-12

- Completed a paginated inventory: 257 branches remain after cleanup, 3 open pull requests, and 100 open issues. Branch, PR, and issue pagination was checked through empty terminal pages.
- Resolved all three open PR head refs to their exact current commits; no open PR branch was treated as a deletion candidate.
- Deleted `test/issue-326-finance-concurrency` through Gateway capability GH-005 using expected SHA `7242a99a34f410ccce2ea5cedb18f5bc7123c300`. Gateway returned `status=ok` with the expected-SHA guard satisfied. The branch's two changed test files are already represented on `main` by merged PR #411; issue #326 is closed and its earlier PR #348 was closed unmerged.
- `test/issue-326-outbox-isolation` points to the same SHA and has no active workflow or open PR; its separate guarded deletion is pending a dedicated Gateway request.


## Latest delivery — 2026-12-12 (post-migration-064 reconciliation)

- Current main at refresh: `d032e4c45a61e8b3d52d0bea325035606b5052b6`. The ordered migration runner lists migrations 001–064, and all 64 migration files are present.
- PR #781 merged as `b56e42bf09161e9734a938d65c07ba7c80d103fd`; migration 064 adds tenant/market/locale-scoped saved addresses, unique provider-subject links, hashed one-time nonces and immutable order-address snapshots. Exact-head CI, PostgreSQL/browser integration, production API image, Security/CodeQL, Work Item Guard and Commit Identity passed. External provider/geocoder activation remains fail-closed; no live credentials or production activation are claimed.
- Shared integrations after the previous queue snapshot: PR #725 merged the exact-key public Growth resolver route; PR #748 merged the gated B2B outbox worker; PR #758 merged tenant-scoped Growth editorial queue/history; PR #780 merged customer-approved order variation commands; PR #781 merged identity address book/provider links.
- Migrations 054–064 and their owner Issues/merged PRs are reconciled in `docs/integration/shared-contract-integration-queue.md`. No migration 065+ is allocated.
- Current `feature_list.json` contains 95 entries and 0 accepted pass flags. This is an acceptance count, not an implementation count. No acceptance flags changed.
- Mainline check-runs on this SHA include successful `verify`, PostgreSQL/browser integration, production container image builds, CodeQL Go/Python/JavaScript, and repository verification. `dependency-review` was skipped; it is not reported as a pass.

## Branch lifecycle reconciliation — 2026-12-12 (live inventory refresh)

- Complete branch inventory at this refresh: 248 refs across 3 pages. Complete open-PR inventory: 3 PRs across 1 page. Direct ref lookups for all three open PR heads match their exact PR head SHAs; all reconcile as `MATCHED`. The 229 PR-associated refs comprise 3 open heads and 226 closed-PR-only heads; 18 refs have no PR-head association.
- Open PR #276 remains Draft at `5873af1015a0e04978303782997ec5f3d5e5a96a` (13 ahead / 0 behind); internal checks are green, but external consumer evidence #626 is absent. Do not merge or mark Ready for review.
- Open PR #266 remains Draft at `3c41223acf1c9fb886f04f4332ec73188f116b6d` (26 ahead / 947 behind); its exact-head `guard` check failed on 2026-12-05, while other checks are older. External consumer evidence #626 is also absent. Do not force-update or rebase while that gate remains unresolved.
- The 18 branch refs without a PR-head association were reviewed against their linked Issues, history and current main. Active reservations, historical recovery refs and unresolved unique work remain preserved. The other 229 refs have PR-head associations: 3 are the open PR heads (including this docs PR) and 226 have closed-PR history only. They are not treated as deletion candidates merely because a PR is closed. Their complete per-branch dispositions remain unfinished; this is not a claim that every non-default branch is resolved.
- `test/issue-326-outbox-isolation` is already absent; the earlier note that its deletion was pending is stale.
- A guarded Gateway GH-005 deletion request for `test/issue-326-finance-concurrency-latest` at `83c24976630eeea959f2d33edd417f5bfd7fadde` failed closed because the branch has unique tree content not present on `main`. No ref was deleted. Although the relevant test function bodies are present on main via merged PR #411, the branch is advanced/unmerged and is retained; do not retry or bypass the Gateway/branch-lifecycle guard.
- Other advanced/unmerged historical branches remain preserved. No default-branch rewrite, force-push, required-check bypass, or direct write to `main` occurred.
- Documentation reconciliation is tracked in Issue #786 and non-draft PR #787. Its worker branch `docs/issue-786-refresh-shared-integration-queue-through-migration-064` was created from the exact main SHA above with no base divergence; its exact-head checks are the merge gate.

## Live branch-lifecycle and roadmap reconciliation — 2026-12-12

Source snapshot: `main` at `155e7caf3a70f92b62a9afd360624c0a07d28c1a`. The live GraphQL count query reports **234 branch refs** (including this documentation refresh branch) and **2 open PRs**. The open-PR inventory is complete; both implementation PR heads match their direct branch refs. This documentation PR is separate from those two implementation PRs.

### Open implementation PRs

| PR | Exact head | Current relation to main | Exact-head checks | Disposition |
|---|---|---|---|---|
| #276 | `7db0e63cf773c7bb50a9b9226cbd8a0cb8d3e7c9` | Draft; 14 ahead / 0 behind; mergeable | CI, Security and Commit identity passed | Keep Draft. External consumer compatibility evidence #626 is still absent. |
| #266 | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Draft; 26 ahead / 948 behind; diverged | CI, Security and Work Item Guard passed on the exact head | Keep Draft. Do not rebase/update or merge while #626 remains unresolved. The 2026-12-05 Work Item Guard failure was superseded by the passing exact-head rerun on 2026-12-12. |

### Guarded branch cleanup

Three superseded issue-233 refs were deleted through Gateway GH-005 after exact-SHA, default-branch-SHA, open-PR, workflow and tree-content checks:

- `feature/issue-233-device-security-privacy` — `fabd68d434d2d07e85566d13e9c89577953e1e83`; zero commits ahead and zero changed paths.
- `feature/issue-233-privacy-orchestration-contracts` — `1cb3ec550c234c0e87c64dfd254654d78f53f9ab`; history-only, with both changed tree entries matching main.
- `feature/issue-233-privacy-orchestration-mainline` — `c97ba2d21f119090fc4ef6dcd9f63d9123e0f773`; history-only, with both changed tree entries matching main.

Seven annotated archive tags were created and read back against their exact source heads:

- `archive-issue-217-legacy-branch-20261212` → `0a7080ded95162e9298cf1f417e536cca6c59699`
- `archive-issue-318-stacked-source-20261212` → `5b86f58aa9706a5f97efaf23104fe4a10b0c8dcc`
- `archive-issue-318-worker-contract-20261212` → `5eb4ad098002b03c1e1eda6c690dd6a349271065`
- `archive-issue-318-current-main-v2-20261212` → `234655943dd3b21e11d1eeb34e83df722b79cab8`
- `archive-issue-261-analytics-event-fact-projection-head-20261212` → `df726ebccb0074b871c68627ed2293450bf7ec94`
- `archive-issue-233-privacy-orchestration-mainline-20261212` → `c97ba2d21f119090fc4ef6dcd9f63d9123e0f773`
- `archive-issue-233-device-privacy-policy-mainline-20261212` → `b1f3ef076d6b17d08ef345769cb124b6435ede0f`

### Historical refs intentionally retained

- #217/#318 source branches retain unique historical tree content; their archive tags preserve the exact heads. The current implementation is represented by merged PRs #550/#566; #318 still has adopter-owned retention/key/restore gates.
- #261's current head is 13 commits beyond its earlier archive tag and contains the superseded projector/summary implementation and obsolete migration 025. Its current head is now separately tagged; do not merge it or reintroduce migration 025.
- #312's refresh branch and #326's concurrency test variants differ from current main, even where they match earlier merged PR heads. Preserve them; do not retry deletion.
- #522 v3-v5 match the older PR #594 tree, but current main changed those files in PR #647. GH-005 refused the v3 deletion because its tree content is not present on current main; the prior eligibility note was corrected. Preserve v3-v5.
- The two issue-233 policy-document refs remain because their spec text differs from current main; the mainline documentation head is tagged. Other branches explicitly marked historical by issues #273, #282, #296, #308, #337, #373, #374, #598, #627, #709 and #719 remain untouched.
- Active issue reservations with no unique commits remain preserved. No force-push, branch rewrite, direct push to main, or CI bypass was used.

### Remaining roadmap gates

- **#626:** real adopter/external outbox consumer inventory, version, schema and migration-window evidence is still required. Internal CI and placeholder receivers do not satisfy this gate.
- **#502:** adopter retention, backup expiry, coordinated restore and key-retirement policy/evidence remain required; automatic destructive cleanup stays disabled.
- **#503:** adopter tax configuration is required before invoice issuance.
- **#314 / #87:** event-time finality remains dependent on canonical event provenance and metric-family contracts; migration 036 is already occupied.
- **#57 / #653:** public deployment/restore evidence and deployment-owned key provisioning remain outstanding.
- **#562 / #623:** owner-side ruleset required-check update and verification remain outstanding.

Acceptance boundary is unchanged: 95 feature entries, 0 accepted pass flags, migrations 001–065 only, no migration 066+, no production credentials/data/activation and no feature acceptance mutation.


## Current-main reconciliation — 2026-12-12 (after PR #790)

Source snapshot: protected `main` at `a049b7e80552432dba293f795be45200229d73bc`.

### Integrated since the prior snapshot

- **PR #790** — merged as `a049b7e80552432dba293f795be45200229d73bc` (merge method: squash). Adds the authenticated inspection-quote HTTP lifecycle, customer/professional quote history and decisions, durable tenant/actor-scoped idempotency ledger (migration 065), OpenAPI and PostgreSQL/browser integration coverage. The exact PR head was `f3666d516820586ba1f380bfabf52dcb400aab75`. Exact-head CI, PostgreSQL/browser integration, production image builds, Security/CodeQL, dependency review, repository verification, Work Item Guard and Commit Identity passed. Bootstrap guard was skipped because no bootstrap-managed files changed. The genuine Gateway update-branch commit was permitted by the existing `allow-automation-commits` policy label.
- The merged PR implements the scoped quote API work tracked by #789. It does **not** by itself mark the parent PRICE feature #243 accepted; maintainer feature acceptance remains separate and `feature_list.json` pass fields remain unchanged.
- Migration 065 is now present on main and registered in the migration runner. #232 must re-read the live migration registry and shared-path queue before assigning migration 066.

### Open implementation PRs and hard dependencies

| PR | Head | Current base relationship | Disposition |
|---|---|---|---|
| #276 — canonical cancellation producers | `b9d947472c32e9198fbc95ef8c579ac45fedd055` | Was synchronized to pre-#790 main; now requires re-evaluation against `a049b7e80552432dba293f795be45200229d73bc` | Keep Draft. Do not merge until #626 records adopter-owned external consumer compatibility evidence or an explicitly approved migration/rollback window. |
| #266 — canonical scheduled-order producers | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | Remains substantially behind/diverged from main | Keep Draft and preserve. Do not replay, update or merge while #626 is unresolved; older exact-head CI is not evidence for a refreshed head. |

Issue #626 remains open. The repository still has no adopter-owned inventory identifying actual configured external sinks, accountable owners, deployed consumer versions/schemas or consumer-owned acceptance evidence. The checked-in `events.example.test` receiver remains a CI placeholder. No production sink was contacted and no test event was sent. Internal tests do not satisfy this gate.

### Merge metadata follow-up

The GitHub-generated squash commit message for PR #790 contains a `Co-authored-by: mojtaba-repository-automation[bot]` trailer. This is an observed GitHub squash-message artifact and conflicts with the repository's stated no-bot-co-author-trailer policy, even though the PR's genuine update-branch bot author was explicitly allowed and the Commit Identity workflow passed. The protected main history is not rewritten. Future PRs containing allowed automation merge commits should use a merge strategy that does not synthesize a prohibited bot co-author trailer, or the policy/merge workflow should be revised through a separate reviewed change.

### Branch-lifecycle snapshot

- The post-merge branch inventory is complete: **236 refs across three pages (100 + 100 + 36), including protected main**. PR #790's feature branch is authoritatively absent after merge. The current open-PR inventory is complete: **3 PRs (#266, #276 and this docs PR #795)**; all three exact head refs resolve and match the branch inventory.
- Current comparisons against main at `a049b7e80552432dba293f795be45200229d73bc`: PR #276 is 17 ahead / 1 behind; PR #266 is 26 ahead / 954 behind. PR #795 is the documentation refresh branch itself, so its self-referential ahead count is intentionally omitted.
- Of the 235 non-default refs, 3 are open-PR heads and 232 have no open PR. Their complete per-branch disposition audit is still unfinished; this is not a claim that every branch is resolved. Preserve branches whose unique content, historical evidence, workflow or issue dependency has not been reconciled.
- Historical branches are not deleted based on age, name suffix, or closed-PR history. Exact-SHA comparison, active workflow/checkpoint/dependency review and the configured Gateway GH-005 guarded-delete route remain mandatory. Unique historical tree content must be retained or integrated before deletion; archive tags alone do not satisfy the current GH-005 tree-content guard.

### Remaining roadmap gates (unchanged unless explicitly evidenced)

- **#626 / #87:** adopter-owned external outbox consumer inventory, version/schema and compatibility or approved migration/rollback evidence.
- **#502:** adopter retention, backup expiry, coordinated restore and key-retirement policy/evidence; destructive cleanup remains disabled.
- **#503:** adopter tax configuration before invoice issuance.
- **#314 / #87:** event-time finality and metric-family contracts; revalidate migration allocation after 065.
- **#57 / #653:** public deployment/restore evidence and deployment-owned key provisioning.
- **#562 / #623:** owner-side ruleset required-check update and live verification.
- **#243 / PRICE:** reconcile the remaining parent-feature scope and acceptance evidence after the quote API merge; do not infer acceptance from this PR alone.

No feature acceptance flags, production credentials/data/activation, real-money operations, protected-main history or required CI controls were changed by this documentation update.


## Current-main reconciliation — after PR #800 (2026-12-12)

Source snapshot: protected `main` at `72b628158623d6886966de1b2e77294cdf5d1f4f`.

### Integrated and allocated

- **PR #800** merged as `72b628158623d6886966de1b2e77294cdf5d1f4f`. It refreshes `docs/integration/shared-contract-integration-queue.md` against current `main`, records migration 065 as merged, and mirrors the coordinator's exclusive migration-066 allocation to #340 / PRICE-004. The authoritative allocation is issue #232 comment #7655206503.
- The main migration registry remains **001–065**; migration 066 and its runner registration exist only on Draft PR #801. Migration 067+ remains unallocated.
- The merged PR #800 documentation branch is absent after merge. No branch deletion was requested or reported for that ref.

### PRICE-004 implementation candidate

- **PR #801** is the sole current implementation line for #340, remains Draft, and is based on the exact current main SHA above.
- The candidate includes module-private versioned packages, immutable published versions, command-scoped idempotency, exact price-version snapshots, customer approval, tenant-scoped lifecycle and entitlements, append-only audit, disabled billing intent/outcome handling, migration 066 and PostgreSQL coverage.
- Exact-head CI is still the merge gate. An earlier exact-head PostgreSQL run exposed an ambiguous `command_type` reference; the migration lookup was qualified and the new exact-head run is in progress. Do not mark PRICE-004 accepted from a Draft PR or from a successful subset of checks.
- The design contract is reconciled in `docs/specs/versioned-packages-and-subscriptions.md`; no public HTTP/OpenAPI or downstream event contract is added by this implementation.

### Remaining open implementation PRs and blockers

| PR | Exact head | Relation to current main | Disposition |
|---|---|---|---|
| #276 — canonical cancellation producers | `390a66b23960d3609de7659eff8ffedbba141d59` | 18 ahead / 0 behind; clean/mergeable | Keep Draft. External adopter compatibility evidence #626 is still absent; do not merge or activate. |
| #266 — canonical scheduled-order producers | `3c41223acf1c9fb886f04f4332ec73188f116b6d` | 26 ahead / 955 behind; diverged | Keep Draft and preserve. Do not update/rebase or merge while #626 is unresolved. |
| #803 — branch lifecycle audit | `436546209a56d7a14bc3e3d92146bd15f2000a72` at inventory time | Documentation-only audit branch | Refreshing this document and `docs/progress.md`; exact-head checks must pass before merge. |

Issue #626 remains open. Internal CI and the checked-in placeholder receiver are not adopter-owned consumer evidence.

### Branch-lifecycle snapshot — 2026-12-13

- Branch inventory is complete: **17 refs across 1 page, including protected main**; direct matching refs independently return the same 17 names and SHAs.
- Open-PR inventory is complete: **3 PRs (#266, #276 and #803)**. Direct branch refs match all three current PR heads; the pure reconciliation contract reports all three as MATCHED.
- Six terminal/superseded refs were deleted with Gateway GH-005 after exact-SHA, workflow/dependency and tree-content review; each exact ref was verified absent. See `docs/branch-lifecycle-audit.md` for refs, SHAs and Gateway records.
- The remaining 16 non-default refs have explicit PRESERVE_ACTIVE or PRESERVE_HISTORICAL dispositions. No deletion was inferred from age or closed-PR state alone.
- No default-branch rewrite, force-push, direct push to `main`, required-check bypass or CI weakening occurred. Gateway's expected-SHA guard was verified as non-atomic and is reported as such.

### Acceptance boundary

- `feature_list.json`: **95 entries, 0 accepted pass flags**.
- Protected `main`: **65 migrations**, latest 065; migration 066 is not merged.
- No production credentials/data/activation, real-money operations, feature acceptance mutation, or public subscription API was introduced.

## Branch lifecycle audit snapshot — 2026-12-12

This detailed snapshot supersedes the older high-level branch-lifecycle snapshot earlier in this file.

The full branch and PR inventories have been reconciled independently and recorded in [`docs/branch-lifecycle-audit.md`](branch-lifecycle-audit.md).

- Snapshot main: `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf`.
- 239 branch refs and 239 direct Git refs; 610 PR records across 7 pages; 585 distinct PR head refs.
- PR-level reconciliation: 220 matched, 379 absent direct refs, 11 stale head observations. These are PR-record counts, not unique branch counts.
- 16 current refs have no PR-head association; all 16 existing active/historical refs have explicit preservation dispositions. The Issue #802 audit branch is now associated with open PR #803.
- The 3 open PRs are #266, #276 and #803. #800 merged at `72b628158623d6886966de1b2e77294cdf5d1f4f`; #801 merged at `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf`.
- The issue-337 prior empty reservation is explicitly preserved by Issue #337. A temporary GH-005 deletion was reversed by GH-003; the original ref/SHA is restored. Do not retry deletion or rewrite it.
- Full per-branch disposition review of 217 matched closed/unmerged PR records and 11 stale PR-head observations remains in progress. Closed PRs alone are not deletion evidence.


## Post-merge PRICE-004 verification — 2026-12-12

PR #801 merged at `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf` from exact head `1062bbe8f46610217ee36fac5aa7059ad9fb5c92`. Exact-head CI, Security, Work Item Guard and Commit Identity checks passed; post-merge CI run `49000061197` and Security run `48999479503` also passed. Migration 066 is now on protected main and is registered exactly once. Migration 067+ remains unallocated.

Issue #340 remains open for separate maintainer acceptance. `feature_list.json` acceptance flags were not changed; PRICE-004 remains unaccepted. The direct active/paused subscription INSERT regression and cross-tenant test are present. The previously raised `service_price_menus.category_id` / `service_code` identity-immutability concern remains a post-merge review item; resolve it or record an explicit maintainer decision before treating PRICE-004 as accepted.
## Latest status after PR #805 — 2026-12-12

Protected `main` is now `d4116a38a468b999c09c81eb1a01d868e9309184` after PR #805 merged from exact head `c78f12fafd4ea654de1fb240ee13501bea1d7dd5`.

- **PR #805** merged a documentation-only PRICE-004 specification update. It records that `service_price_menus.category_id` and `service_code` become immutable after either a `service_price_versions` or `service_packages` reference, and specifies the PostgreSQL locking/concurrency regression contract. No migration, runner, runtime or feature-acceptance change was made.
- **Issue #804** owns the post-merge identity-immutability guard. Exclusive migration 067 has been requested through coordinator #232 comments #7655993371 and #7656013440, but allocation is still pending. Do not create migration 067 or edit the shared migration runner before #232 records approval; migration 068+ remains unallocated.
- **PR #800** remains the shared integration queue source of truth; migration 066 is allocated to #340 and is registered on `main` exactly once. Migration 001–066 is the current registered range.
- **Issue #340 / PRICE-004 remains unaccepted.** The merged implementation and passing CI do not change `feature_list.json`; it still contains 95 entries with 0 accepted pass flags. Maintainer acceptance and the separate #804 guard remain outstanding.
- **Open PRs:** #266 and #276 remain Draft pending adopter-owned #626 compatibility evidence; #803 remains Draft for the branch-lifecycle audit. Do not merge the event-producer PRs without #626 evidence.
- **Branch #803** was updated from exact previous head `d714104eef89143ce3e9ca1b66a4b84b04157642` to `c1485f54609a7fe76883084e5869ec5142e3ab05` by Gateway GH-020, incorporating base `d4116a38a468b999c09c81eb1a01d868e9309184` without rewriting history. The audit remains incomplete; this is not a merge or acceptance claim.
- **Fresh branch/PR inventory after verified retirements:** 235 branch refs (234 non-default), 235 direct Git refs, 611 PR records, 586 distinct PR head refs, 218 current refs with PR associations and 17 without (16 non-default). PR records reconcile as 215 matched (3 open + 212 closed/unmerged), 11 stale across 9 refs (9 closed/unmerged + 2 merged), and 385 absent (134 closed/unmerged + 251 merged).
- **Verified GH-005 retirements:** archived and deleted the superseded #731/PR #745, #641/PR #651, #619-v1/PR #701, and #792/PR #792 refs. Each exact original head remains recoverable through its annotated archive tag; each working ref was tree-reconciled and independently read back as absent after deletion.
- **Explicitly preserved history:** #308 v2 remains because Issue #308 preserves its branch/history; #712 and #719 remain because their replacement PRs explicitly preserve the original branches/history. The #308 deletion request was closed before execution. The remaining stale/closed PR heads are not bulk-delete candidates.
- **Audit remaining:** 212 matched closed/unmerged PR records still need issue-level and tree-level disposition review; 9 stale branch refs / 11 stale PR-head records remain. The no-PR inventory has 16 non-default refs, all individually preserved under their linked issue/history contracts.


## Branch lifecycle execution update — 2026-12-13

- Re-read protected `main` at `d4116a38a468b999c09c81eb1a01d868e9309184`; branch inventory is complete at 235 refs (100 + 100 + 35), independent Git refs contain 235 unique refs, and all 611 PR records were paginated across seven pages.
- Reviewed ten exact matched closed/unmerged PR-head records and recorded their individual dispositions in `docs/branch-lifecycle-audit.md`. Nine are preserved as historical snapshots; the #700 B2B repository branch remains unresolved pending file-level comparison with merged PR #721. No branch met deletion preconditions.
- Gateway GH-022 qualification succeeded for this public target using the repository-pinned Gateway `4e860a14efc0376661e05930d1394481d61162fd`, Skill `0.1.0-dev.19`, App installation `189590100`, and the verified `contents:write`, `administration:read`, `pull_requests:read` permission set.
- PR #803 commit-identity failure was traced to its genuine Gateway GH-020 merge commit. The PR now documents the automation provenance and carries `allow-automation-commits`; exact-head Commit Identity, CI and Security checks pass at the reviewed head before this report refresh.
- No default-branch writes, force pushes, protection bypasses, acceptance-flag edits, or destructive ref mutations were performed.


## Branch lifecycle follow-up — 2026-12-13

- Extended the evidence-backed disposition pass from 10 to 13 matched closed/unmerged PR records; 199 matched records remain for review, plus 11 stale PR-head observations.
- Confirmed #436's module-private feature-flag domain was superseded by merged PR #437; #375's design spec was superseded by merged PR #400 and current ADMIN-002 documentation; #696 is an older commit-identity policy snapshot for closed Issue #282.
- Compared #700's B2B repository code with current main after PR #721: the old branch lacks canonical outbox fan-out, expired receiver-claim reclamation, and the stricter lease-expiry completion predicate. Reclassified it as historical; do not merge older code over the stronger mainline implementation.
- All 13 reviewed branch refs exactly match their associated closed/unmerged PR head SHAs. No push-event workflow runs were returned for these exact heads. No delete request was submitted because each reviewed branch still has unique tree content or unresolved archive reconciliation.


## Current roadmap gates — 2026-12-13

The repository has no root `ROADMAP.md`; the active feature inventory is `feature_list.json` (95 entries, 0 accepted pass flags), with implementation and dependency status tracked in Issues and this progress log. This section reconciles the currently authoritative open gates without changing feature acceptance.

| Workstream | Current state | Remaining gate / next safe action |
|---|---|---|
| PRICE-004 / #340 | Implementation merged in PR #801; migration 066 is on main and registered once. Issue #340 remains open; `feature_list.json` still has 0 accepted pass flags. | Maintainer acceptance remains separate. Do not set `passes=true` from merge/CI alone. |
| PRICE-004 identity integrity / #804 | Open post-merge finding: referenced `service_price_menus.category_id` / `service_code` can still be changed. | Migration 067 must first be exclusively allocated by #232. Then implement the database guard and concurrent insert/update tests; do not write migration 067 or alter the runner before allocation. |
| ADMIN-002 / #313 | Domain model merged in PR #437; design spec merged through PR #400. Production flag registry remains empty; no persistence, migration, Go route registry or management API is complete. | Continue module-private work only where safe. Shared route, permission allowlist, migration and OpenAPI integration remain #232-owned; do not invent production flag keys or migration numbers. |
| Canonical events / #87, #626 | #626 remains open and explicitly BLOCKED / needs-human. No adopter-owned inventory of configured sinks, owner, deployed consumer version/schema or consumer acceptance evidence exists. | Adopter must provide non-secret sink/consumer evidence or an approved versioned migration/rollback window. Do not send test events or activate external sinks. Keep #266/#276 Draft and do not merge. |
| Evidence retention / #502 | Open; adopter/legal policy is absent. | Obtain approved evidence classes, retention start/interval, legal-hold authority, deletion approval, backup expiry and key-retirement provenance. Do not invent durations or enable destructive cleanup. |
| Invoice/tax configuration / #503 | Open; approved issuer and jurisdiction/tax inputs are absent. | Obtain adopter/product/legal-approved issuer, tax, rounding, numbering and effective-date configuration. Invoice issuance stays fail-closed. |
| Analytics event-time / #314 | Open; depends on canonical event provenance #87. Migration 036 is already allocated to another feature and must not be reused. | Reconcile producer provenance and metric-family contracts first; any persistence work requires a fresh #232 allocation. |
| Deployment and recovery / #57, #653 | Open; production deployment/restore evidence and deployment-owned offline-sync key provisioning are absent. | Human deployment owner must identify target and secret owner, provision through the actual secret manager, and document backup/rotation/restore evidence. No credentials are requested or stored here. |
| Commit identity governance / #562, #623 | #562 is closed under its fallback criterion, but its own checkpoint confirms the active `protect main` ruleset still does not require `commit-identity`. #623 remains open and blocks removal of bootstrap exceptions until owner-side ruleset read-back verifies the context is required. | The target Gateway installation currently qualifies with `administration:read`, not `administration:write`; GH-014 ruleset mutation is therefore not authorized by the current installation grant. Do not remove bootstrap exceptions or bypass protections. |

The protected default branch remains `main` at `d4116a38a468b999c09c81eb1a01d868e9309184`. No feature acceptance flag, migration allocation, external sink, production secret, tax policy, retention policy or branch protection was changed in this roadmap reconciliation.


## Branch lifecycle follow-up — finance and admin slices (2026-12-13)

- Reviewed seven additional exact matched closed/unmerged PR heads; total reviewed is now 20 of 212, leaving 192 matched records plus 11 stale observations.
- FIN-008 domain evaluator branches #530/#540 are superseded by merged PR #548. The old #350 branch includes a conflicting migration-036 proposal; current main's migration 036 is `036_ledger_truncate_guard.sql`, and #232 remains the exclusive migration allocator.
- ADMIN-002 shell/UX branches #432/#433/#434 are superseded by merged PR #435. The older feature-flag domain and spec branches are likewise superseded by #437/#400.
- #314 remains an active issue branch at exact head `014af4915784334888b1ee1fcf4d260d7cdec041` (104 ahead / 936 behind, 17 paths). Its migration-036 proposal conflicts with the already occupied mainline migration 036; preserve it and do not merge until #232 resolves shared ownership and producer-provenance gates.
- All seven branch refs exactly match their associated closed/unmerged PR head SHAs; no push-event runs were returned for those heads. No destructive operation was attempted.


## Branch lifecycle follow-up — FIN-008 / ADMIN-002 / analytics (2026-12-13)

- Revalidated the seven FIN-008 / ADMIN-002 / analytics records already included in the disposition table; total reviewed remains 20 of 212, leaving 192 matched records plus 11 stale observations.
- FIN-008 evaluator branches #530/#540 are superseded by merged PR #548; #350's proposed finance migration 036 conflicts with the current mainline migration 036 and remains historical.
- ADMIN-002 shell/UX branches #432/#433/#434 are superseded by merged PR #435. Their unique snapshots remain historical; do not merge duplicates.
- #314 remains an active issue branch at exact head `014af4915784334888b1ee1fcf4d260d7cdec041` (104 ahead / 936 behind, 17 paths). Its proposed migration 036 conflicts with current mainline migration 036; #232 must resolve shared ownership/provenance before integration.
- All seven reviewed branch refs exactly match their associated PR head SHAs; no push-event runs were returned. No branch met deletion preconditions.


## Branch lifecycle follow-up — CI and ADMIN-002 historical paths (2026-12-13)

- Reviewed three additional exact matched closed/unmerged PR heads; total reviewed is now 23 of 212, leaving 189 matched records plus 11 stale observations.
- #670's protected `.github/workflows/ci.yml` approach was not merged; the supported clean-cache Playwright fix was implemented in script scope and merged through #671. Preserve the old workflow branch as history; do not merge its protected-path change.
- ADMIN-002 docs branches #391/#426 are superseded by #400 and the final #435 shell/UX implementation. Preserve their snapshots; no duplicate spec merge is needed.
- All three branch refs exactly match their associated PR head SHAs; no push-event runs were returned. No deletion was authorized by the tree-content guard.


## Branch lifecycle follow-up — identity and retention branches (2026-12-13)

- Reviewed eight additional exact matched closed/unmerged PR heads; total reviewed is now 31 of 212, leaving 181 matched records plus 11 stale observations.
- #639's original 52-commit implementation branch is superseded by merged current-main replay #683; preserve the original history, do not merge the stale-base branch.
- #654's old recovery-manifest branch #682 is superseded by merged #685 and already has a verified annotated archive tag pointing to its exact head. GH-005 previously refused deletion because the branch tree differs from main; do not retry.
- #657's old key-ring branch #675 contains unique but stale snapshots; Issue #657's own comparison says replay would regress main's stricter migration-051 and key-ID protections. Keep it historical; production key provisioning/rotation remains #653-owned.
- #661 telemetry branches #668/#672 are superseded by merged #673. #662 retention design branches #669/#674/#677 are superseded by merged #678, while Issue #662 remains open for adopter policy and runtime work.
- All eight branch refs exactly match their associated PR head SHAs; no push-event runs were returned. No branch was deleted or force-updated.


## Branch lifecycle follow-up — ADMIN-001 / web verification (2026-12-13)

- Reviewed six additional exact matched closed/unmerged PR heads; total reviewed is now 37 of 212, leaving 175 matched records plus 11 stale observations.
- ADMIN-003 audit-read permission branch #604 is superseded by merged #605. ADMIN-002 UX/shell branches #383/#427/#430 are superseded by the merged #400/#435 documentation and shell/UX path.
- ADMIN-001 dispatch branch #384 has the same implementation blob as main; its test fixture is older than main (missing migration 064) and its documentation is superseded. Issue #312 is closed through #389; preserve the stale branch because its history is referenced by open parent #14, but do not merge its stale test/docs.
- Workspace-loading branch #370 is historical: its E2E test file is byte-identical to main and main already contains the loading states; its page snapshot is older. Issue #55 is closed.
- All six PR head SHAs match their current branch refs. No push-event workflow runs were returned. No deletion or force update was attempted.


## Deterministic branch/PR inventory reconciliation — 2026-12-13

- Ran the canonical pure `reconcile_inventory(snapshot)` from Bootstrap commit `fbf48d14ce377ff484311d9ca6a8e72b22de9fea` after validating the v1 snapshot structure.
- Complete branch pages 100 + 100 + 35 and independent direct refs both resolve to 235 unique refs (234 non-default); the paginated and direct-ref sets match.
- The complete open-PR page contains #266, #276 and #803; each of their exact head refs was directly resolved and the helper returned `MATCHED` for all three. 231 non-default refs are not current open-PR heads.
- The helper and schema referenced by the target's branch-lifecycle skill are absent from this consumer repository; the canonical source was used from Bootstrap. This packaging/reference gap is recorded for follow-up.
- This is not deletion authorization: closed-PR history, open-issue mentions, tree differences, archive tags and workflow dependencies still govern each branch's disposition.


## Branch lifecycle follow-up — coordinator queue and identity policy (2026-12-13)

- Reviewed four additional exact matched closed/unmerged PR heads; total reviewed is now 41 of 212, leaving 171 matched records plus 11 stale observations.
- Queue snapshots #587/#603 are superseded by later coordinator refreshes and current main's #800 queue state. Do not merge stale queue text over the current migration-066/067 allocation ledger.
- Commit-identity policy snapshots #589/#602 are older revisions; Issue #282 is closed and main carries the current policy. Preserve history, do not merge older verifier/workflow versions.
- All four branch refs exactly match their associated PR head SHAs; no push-event runs were returned.


## Branch lifecycle follow-up — workspace loading chain (2026-12-13)

- Reviewed four additional exact matched closed/unmerged PR heads; total reviewed is now 45 of 212, leaving 167 matched records plus 11 stale observations.
- Workspace-loading branches #606/#613/#618/#620 are superseded by merged PR #622. Issue #612 explicitly records the final branch contract as merged to main with no active branch; preserve the earlier replay history and avoid duplicate UI/test changes.
- All four branch refs exactly match their associated PR head SHAs; no push-event runs were returned.


## Branch lifecycle follow-up — auth telemetry and deployment keys (2026-12-13)

- Reviewed four additional exact matched closed/unmerged PR heads; total reviewed is now 49 of 212, leaving 163 matched records plus 11 stale observations.
- Auth-abuse telemetry PR #664 is superseded by the merged #673 replay; retention-policy draft #667 is superseded by merged #678.
- Offline-sync deployment-key branches #658/#660 are superseded by merged #666. Issue #653 remains open for owner-controlled production secret provisioning and recovery evidence; no secret was provisioned or changed.
- All four branch refs exactly match their associated PR head SHAs; no push-event runs were returned.


## Shared-tree active branch finding — 2026-12-13

- The first complete GraphQL tree page found that the active #286 and #289 issue branches share the exact same commit SHA `fabd68d434d2d07e85566d13e9c89577953e1e83` and tree SHA `321a3cfd567dcda2d0088b57d74a6357049420f5`.
- Both issues remain open and neither branch has a PR; preserve both issue reservations rather than deleting one as a duplicate.


## Active ancestor branch clarification — 2026-12-13

- #286 and #289 share one exact head/tree, and both refs compare to main as 0 ahead / 880 behind with no changed paths. Their commit is already in main; there is no unique diff to merge.
- Both issues remain open and neither has a PR, so retain both issue reservations rather than deleting an active branch alias. The shared old head is not evidence that either feature's acceptance criteria are complete.


## Branch lifecycle follow-up — FIN-004 and AI-008 (2026-12-13)

- Reviewed 12 additional exact matched closed/unmerged PR heads; total reviewed is now 61 of 212, leaving 151 matched records plus 11 stale observations.
- FIN-004 payment webhook branches #453/#457 are historical; their four-file module-private implementation was merged through current-main PR #461. The old two-parent branch was not rewritten.
- AI-008 fraud-signal branches #385/#458/#463/#472/#490/#505/#528/#533/#541/#549 are historical. The current-main-v6 implementation merged via PR #551; the v6 branch ref is absent after merge.
- Rechecked all eight `apps/api/internal/fraudsignals` files at v5 head versus main: all eight blob SHAs match. Added a correction comment to closed Issue #374 because its previous statement that three files were still missing from main had become stale. Cross-module attribution/case wiring remains #415/#232; AI-008 acceptance remains separate.
- No push-event workflow runs were returned for the 12 old heads. No old branch was merged or deleted.


## Branch lifecycle follow-up — ADMIN-003 authorization prerequisite (2026-12-13)

- Reviewed five additional exact matched closed/unmerged PR heads; total reviewed is now 66 of 212, leaving 146 matched records plus 11 stale observations.
- ADMIN-003 permission branches #396/#448/#450/#466/#475 are historical replays. The module-private guard and migration 041/OpenAPI/PostgreSQL integration are already on main through merged PR #605.
- The stale PR #387 head remains separately recorded among the 11 stale observations; it must not be double-counted as a matched branch record.
- Issue #386 is closed; the current mainline permission prerequisite is present. ADMIN-003's audit-search route/query work remains separately owned by #315.
- No push-event runs were returned for these five old heads.


## Branch lifecycle follow-up — GROW-003 publication service (2026-12-13)

- Reviewed five additional exact matched closed/unmerged PR heads; total reviewed is now 71 of 212, leaving 141 matched records plus 11 stale observations.
- GROW-003 module-private lifecycle branches #556/#570/#578/#583/#585 are superseded by merged PR #594; shared persistence, grants, audit, eligibility transaction and routes merged separately in #647.
- The issue's previous GH-005 deletion attempt for v3 was rejected because its tree differs from current main. The issue explicitly forbids retrying v3-v5 deletion; preserve all historical snapshots.
- Issue #522 is closed. Web rendering/editorial UI and sitemap consumption remain #523-owned; no SEO indexing/deployment claim is made.
- No push-event workflow runs were returned for these five old heads.


## Branch lifecycle follow-up — B2B durable webhook delivery (2026-12-13)

- Reviewed six additional exact matched closed/unmerged PR heads; total reviewed is now 77 of 212, leaving 135 matched records plus 11 stale observations.
- B2B module-private delivery orchestration and PostgreSQL repository branches #564/#565/#688/#695/#698/#700 are superseded by merged PR #721. Migration 059, tenant-scoped delivery state, attempts, replay evidence, receiver claims and ordered migration registration are on main.
- PR #702's v6 head is no longer a live ref; its unique history was preserved in the consolidated branch through merge commit `47d8f7c3f73489b4989b1b0b30f8dd9825e2eb8f`, then PR #721 merged. Do not recreate or delete the absent ref.
- Issue #537 remains open for #718 canonical outbox publisher/worker/process/HTTP integration; #87/#626 adopter compatibility and #703 credential-owner/recovery evidence remain hard activation gates. No live endpoint or real secret is enabled.
- No push-event runs were returned for the six superseded heads.


## Branch lifecycle follow-up — FIN-008 rule lifecycle routes (2026-12-13)

- Reviewed one additional exact matched closed/unmerged PR head; total reviewed is now 78 of 212, leaving 134 matched records plus 11 stale observations.
- PR #636's v2 branch is historical; its route handler and HTTP test blobs already match main. The issue-reserved v3 route/OpenAPI implementation merged through #638, while the separate #635 effective-window guard merged through #637.
- The v3 ref was removed after merge. The original and current-main no-PR branches are stale historical snapshots; no active #598 worker branch remains. Corrected the stale branch-contract note on Issue #598.


## Branch lifecycle follow-up — B2B credential persistence (2026-12-13)

- Reviewed two additional exact matched closed/unmerged PR heads; total reviewed is now 80 of 212, leaving 132 matched records plus 11 stale observations.
- B2B credential service branch #567 is superseded by merged #569. PostgreSQL credential repository/current-state authorization branch #686 is superseded by merged current-main PR #694 with migration 055.
- Corrected Issue #536: PR #694 is the credential merge; PR #695 belongs to the separate #537 webhook repository work. Issue #536 is closed; no active implementation branch or production credential is enabled.
- No push-event runs were returned for the two superseded heads.


## Branch lifecycle follow-up — B2B-005 integration primitives (2026-12-13)

- Reviewed eight additional exact matched closed/unmerged PR heads; total reviewed is now 88 of 212, leaving 124 matched records plus 11 stale observations.
- B2B-005 module-private token/HMAC/tenant-property resolver branches #382/#487/#501/#516/#538/#544/#552/#559 are superseded by merged PR #560. The merged primitives are on main.
- Issue #296 remains open for #232 route/UI/shared registration. Financial reporting, billing and property-level order attribution remain disabled until #57, #10, #87 and explicit attribution evidence are independently satisfied; do not treat these historical branches as permission to enable them.
- No push-event runs were returned for these eight superseded heads.


## Branch lifecycle follow-up — IDENT-009 external identity (2026-12-13)

- Reviewed three additional exact matched closed/unmerged PR heads; total reviewed is now 91 of 212, leaving 121 matched records plus 11 stale observations.
- External identity verifier/linking branches #272/#498/#513 are superseded by merged PR #518; address-book integration later merged through #781.
- Compared #513 to main: token verifier, verifier tests and identity test are identical; its only code delta is an older SQL variant without the quoted `provider` identifiers now present on main. Do not replay.
- Corrected Issue #271. Shared nonce/link tables, callback routes and OpenAPI remain #232-owned; no live provider credentials are enabled.
- No push-event runs were returned for these three superseded heads.


## Branch lifecycle follow-up — GROW-003 localized content resolver (2026-12-13)

- Reviewed five additional exact matched closed/unmerged PR heads; total reviewed is now 96 of 212, leaving 116 matched records plus 11 stale observations.
- GROW-003 module-private resolver/spec branches #381/#486/#500/#515/#524 are superseded by merged PR #526. The resolver, exact market/locale/service/region matching and deterministic canonical/sitemap contract are on main.
- Issue #288 remains open for persistence-backed publication lifecycle (#522), web editorial/public rendering (#523), and shared migration/HTTP/OpenAPI registration (#232). Do not treat resolver merge as complete feature acceptance.
- No push-event runs were returned for these five superseded heads.


## Branch lifecycle follow-up — PRO-002 CRM/reporting (2026-12-13)

- Reviewed five additional exact matched closed/unmerged PR heads; total reviewed is now 101 of 212, leaving 111 matched records plus 11 stale observations.
- CRM/reporting domain branches #360/#469/#478/#494/#509 are historical. The current main CRM code/tests are newer than #509; Finance-backed professional income reconciliation merged through #711, with exact-head CI/Security/Guard/Commit Identity evidence recorded on that PR.
- Issue #342 remains open for Finance-owned invoice integration #611, dependent on #712/#720 and shared contract coordination #232. No CRM-owned invoice persistence or journal writes are introduced.
- No push-event runs were returned for these five superseded heads.


## Branch lifecycle follow-up — FIN-007 invoice/tax domain (2026-12-13)

- Reviewed three additional exact matched closed/unmerged PR heads; total reviewed is now 104 of 212, leaving 108 matched records plus 11 stale observations.
- Invoice/tax module-private domain branches #352/#456/#462 are superseded by merged PR #471. Main's `invoices.go` and `invoices_test.go` blobs match the former issue branch.
- Issue #310 remains open for durable persistence, append-only constraints, tenant-scoped issue/correction/export operations and authoritative source attribution. Child #712 and #232 own shared migration/HTTP/OpenAPI work; #503 owns adopter-approved issuer/tax inputs; #308 owns payment attribution. No tax/legal defaults are inferred.
- No push-event runs were returned for these three superseded heads.


## Branch lifecycle follow-up — FIN-008 rule evaluator and application (2026-12-13)

- Reviewed six additional exact matched closed/unmerged PR heads; total reviewed is now 110 of 212, leaving 102 matched records plus 11 stale observations.
- FIN-008 pure evaluator branches #350/#485/#499/#514/#530/#540 are superseded by merged #548. Rule application/idempotency merged via #576, persistence/reversals via #624, and explicit non-cash expiry via #704.
- Corrected Issue #311. Migration 036 in the original branch must not be replayed; main already owns it. Issue #311 remains open for shared migration/grant/ledger/outbox/HTTP/OpenAPI and cross-feature integration via #232, #308 and #310. No policy rates are invented.
- No push-event runs were returned for these six superseded heads.


## Branch lifecycle follow-up — ADMIN-003 and TRUST-002 (2026-12-13)

- Reviewed seven additional exact matched closed/unmerged PR heads; total reviewed is now 117 of 212, leaving 95 matched records plus 11 stale observations.
- ADMIN-003 documentation branches #388/#397/#402/#405 are superseded by merged docs-only PR #408. Issue #315 remains blocked on #313's route registry, #386's persisted `operator:audit:read` grant and #232 shared registration; no runtime search endpoint/UI was added.
- TRUST-002 branches #351/#555/#561 are historical and archived. Independently dereferenced all three annotated tags and verified each resolves to the exact recorded commit. Their unique tree/history means no branch deletion is authorized; #566 merged the current-main worker implementation.
- Issue #318 remains open for adopter-approved policy #502 and coordinated DB/evidence-volume/key-ring restore evidence. Automatic deletion remains disabled without the approved policy bundle.
- No push-event runs were returned for these seven old heads.


## Branch lifecycle follow-up — ADMIN-002 shell and feature flags (2026-12-13)

- Reviewed eight additional exact matched closed/unmerged PR heads; total reviewed is now 125 of 212, leaving 87 matched records plus 11 stale observations.
- Admin shell/UX branches #432/#434/#426/#433 are superseded by merged #435. Feature-flag spec branches #375/#394/#391 are superseded by merged docs #400/#426; module-private domain branch #436 is superseded by merged #437.
- Issue #313 remains open and unaccepted: the production registry is empty pending capability-owner approval; shared persistence/migration/grant/HTTP/OpenAPI and route registry remain #232-owned. The admin npm build/typecheck remains an explicit CI verification gap; green repository checks are not admin build evidence.
- No push-event runs were returned for these eight superseded heads.


## Branch lifecycle follow-up — evidence lifecycle authorization (2026-12-13)

- Reviewed one additional exact matched closed/unmerged PR head; total reviewed is now 126 of 212, leaving 86 matched records plus 11 stale observations.
- The legacy #217 branch is retained with a verified annotated archive tag pointing to exact SHA `0a7080ded95162e9298cf1f417e536cca6c59699`; the current-main implementation merged through #550. Preserve the legacy tree; do not retry deletion.
- Issue #217 is closed. Separate `incident:evidence:manage` authorization remains distinct from #318's retryable byte-deletion workflow and does not imply any automatic deletion policy.


## Branch lifecycle follow-up — Analytics and order reservations (2026-12-13)

- Reviewed one additional exact matched closed/unmerged PR head; total reviewed is now 127 of 212, leaving 85 matched records plus 11 stale observations.
- Analytics PR #354 remains historical/Draft: 104 ahead / 936 behind, migration 036 conflicts with main's existing ledger guard, and #87/#297/#299/#301 plus a fresh #232 migration allocation are prerequisites. Do not merge or replay it.
- Active order issues #335 and #336 share the exact same ancestor commit/tree, 0 ahead / 961 behind, with no changed paths and no PRs. Preserve both issue reservations; no unique code is available to merge.


## Branch lifecycle follow-up — ADMIN-004 step-up approval (2026-12-13)

- Reviewed one additional exact matched closed/unmerged PR head; total reviewed is now 128 of 212, leaving 84 matched records plus 11 stale observations.
- ADMIN-004 docs-only branch #378 is superseded by merged contract PR #395. Issue #316 remains open for runtime second-approver proof, atomic one-time consumption, route/UI implementation and #232 migration/route allocation; no step-up runtime is claimed.


## Branch lifecycle follow-up — release verification (#57) (2026-12-13)

- Reviewed four additional exact matched closed/unmerged PR heads; total reviewed is now 132 of 212, leaving 80 matched records plus 11 stale observations.
- Release-verification branches #452/#468/#545/#554 are historical. The OTP-unavailable regression is already byte-identical on main; the branch v3 release-evidence doc is older (82 lines) than main's current 119-line version.
- Issue #57 remains open only for adopter-side evidence: real non-test OTP delivery, deployed SHA/HTTPS smoke, and off-host backup/restore. Repository CI success does not satisfy those external gates.
- No push-event runs were returned for these four superseded heads.


## Shared-tree order and B2B branch refinement — 2026-12-13

- Expanded the shared active-order head group: #335/#336/#337/#338/#339 all point to commit `efd320e45da6438eca91dae0ccd408324979f079` and tree `0e6a6d79eba6622fc4452ab6805a645e13d1aff2`. #335/#336/#338/#339 remain open; #337 is closed; none has a PR. Preserve all five refs because active issues share the exact ancestor head and the tree is not main's tree.
- The B2B delivery branches #564/#565 share tree `6f603173d7693dfef46f6b7980c9418caeb65499` but have distinct commit histories; both are superseded by merged #721.


## Professional academy branch reservation — PRO-001 (2026-12-13)

- `feature/issue-341-professional-academy-assessments` is an empty ancestor reservation (0 ahead / 936 behind, no changed paths, no PR); preserve it because Issue #341 remains open.
- The module-private academy/assessment implementation already merged through PR #713 at `0944092fa4368805bfe952c48fc3f35064bad7c8`; its implementation branch auto-deleted. The remaining work is child #714: durable persistence, concurrency, Trust qualification evidence, and shared API integration. No qualification or dispatch eligibility is claimed.


## Complete branch tree inventory — 2026-12-13

- Completed all three GraphQL pages: 235 unique refs (100 + 100 + 35), 229 distinct tree OIDs.
- Main SHA `d4116a38a468b999c09c81eb1a01d868e9309184` has tree `c98bcc98e6444147ed38783812304ed650f66896`; no non-default branch has an identical tree.
- Duplicate-tree groups: #286/#289; #335–#339; and B2B delivery #564/#565. All are separately preserved based on issue/PR ownership.
- No current branch qualifies for GH-005 tree-equality deletion. Do not retry deletion for stale/ancestor branches; the #318 GH-005 rejection is consistent with the full inventory.


## Branch lifecycle follow-up — M14 AI safety evaluation (#89) (2026-12-13)

- Reviewed ten additional exact matched closed/unmerged PR heads; total reviewed is now 142 of 212, leaving 70 matched records plus 11 stale observations.
- M14 product-wide offline evaluation branches #346/#459/#464/#473/#489/#504/#519/#521/#525/#532 are superseded by merged PR #539 at `6a4051fc29c8fb376528f0051150f4a85d566891`. Main contains the seven-capability deterministic evaluation, prompt/dataset governance and redaction-before-inference tests.
- Compared all 15 v4 paths against main: 13 blobs are identical; the two differing docs/verify files are older and main contains later project/B2B/identity verification content. No unique implementation remains.
- Issue #89 is closed. No live model provider, paid inference, production AI behavior or model-quality claim is enabled by these synthetic offline fixtures.
- No push-event runs were returned for these ten superseded heads.


## Branch lifecycle correction — 2026-12-13

- Audit snapshot anchored to main d4116a38a468b999c09c81eb1a01d868e9309184 before PR #806 branch creation: 235 refs (234 non-default), 611 PR records, 215 exact matched PR heads (3 open, 212 closed/unmerged), 11 stale PR-head observations, 385 absent PR-head records, and 16 no-PR refs. After creating the migration-067 coordinator branch and PR #806, current live inventory is 236 refs / 612 PR records / 216 exact matches (4 open PR heads, 212 closed/unmerged); #806 is a post-snapshot active branch.
- Corrected the previous 142/70 disposition arithmetic: 126 unique PR numbers were in the first-pass table, but one head was stale; the 16 no-PR reservations must not be counted as PR records. Thus 125 current matched closed/unmerged PR records were covered and 87 remained.
- Reviewed all 87 remaining closed/unmerged exact-head branches. Compared each against current main and fetched each branch commit tree: 0/87 trees equal main. No queued or in-progress Actions runs were present.
- All 212 exact matched closed/unmerged PR records now have a branch-level disposition. The 87 new historical branches are retained as UNRESOLVED for deletion because GH-005 tree eligibility and per-ref non-atomic race acknowledgement are not satisfied. No branch was force-pushed or deleted.
- feature_list.json still contains 95 records with 0 accepted (passes=true) and 0 verified_by attestations. Issue Tracker currently has 98 open and 95 closed issues. Branch cleanup is not product-feature acceptance.

## Post-snapshot coordinator branch — 2026-12-13

After the audit snapshot at base main d4116a38a468b999c09c81eb1a01d868e9309184 (235 refs / 611 PR records), the migration-067 coordinator task created branch docs/issue-232-migration-067-allocation and draft PR #806 from that same base. This 236-ref / 612-PR count was an interim 2026-12-13 snapshot before the subsequent six-ref cleanup. It is superseded by the latest live inventory at the top of this file: 17 refs including main and 3 open PRs (#266, #276 and #803). PR #806 is not an open PR or live branch in the current inventory.


## Event-time policy foundation and branch lifecycle — 2026-12-14 (Issue #834)

- PR #833 merged to protected main at `12f654f0ff105661b7a10600f57a002a1999addf` from exact head `1a68ab5b54e91899f906c9f23bff439edaf0d94e`.
- The merged Analytics slice adds versioned order-funnel/provider-supply lateness policy, deterministic event-time classification, database-clock watermark and period maturity helpers, and unit tests. Exact-head CI #49262466255, Security/CodeQL/dependency review #49262466158 and Commit Identity #49262466126 passed.
- Post-merge CI #49265539088 and Security #49265539106 were queued at snapshot time; verify their terminal conclusions before treating the merge as fully post-merge verified.
- #314 remains open and unaccepted. Its historical branch `feature/issue-314-analytics-event-time-finality` remains preserved because it contains additional unique projector/rebuild/summary work. Do not merge it wholesale or replay its conflicting migration 036. Continue only after #232 allocates a fresh migration and #87/#297/#299/#301 prerequisites are met.
- #266/#276 remain Draft and gated by adopter-owned compatibility evidence in #626; do not update or merge them. #337 remains an explicit no-delete/no-rewrite/no-reuse reservation.
- Complete branch inventory after creating the Issue #834 audit branch: 6 refs total (main + 5 non-default); open PR inventory before opening this documentation PR: #266 and #276 only.
- `feature_list.json` remains 95/95 unaccepted; no `passes` or `verified_by` fields were changed.
- No implementation branch was deleted or rewritten. PR #833's source branch was auto-deleted after merge.



## Branch lifecycle and analytics execution — 2026-12-14

- Main snapshot: `6989b27660d14c6b71a17d61fa001673d2c56426`; 9 refs total, 3 open PRs (#839, #276, #266).
- PR #840 merged the exact #825 protected-path authorization contract; PR #844 merged the read-only Branch Maintenance workflow. Issue #825 is closed. Scheduled maintenance no longer rebases or force-pushes branches; it reports lifecycle dispositions only.
- Provider-supply, service-quality and finance metric contracts merged through PRs #836, #841 and #843. No feature acceptance flags changed.
- PR #839 is the current-main implementation for event-time finality and migration 068; pending exact-head CI/PostgreSQL/browser verification. The old migration-036 branch remains preserved until this extraction merges.
- External compatibility #626 remains open; internal envelope tests are not consumer-owned evidence.
- Gateway deletion requests #5849–#5851 cover three obsolete documentation branches whose content is already merged. #266/#276 and reserved #337 are preserved.



## Current branch-lifecycle snapshot — 2026-12-14 (supersedes prior post-merge snapshot)

- Protected `main`: `5e2187997de04021a5a354b2b827c446fe4e43d0`.
- Complete branch inventory after GH-005 read-back: 5 refs total / 4 non-default. Page 1 returned all five refs; page 2 returned zero refs and terminal cursor `null`.
- Open PRs: Draft #266, Draft #276, and documentation PR #846. The #232 documentation branch is active under PR #846; its pre-refresh snapshot head was `9b255c59c38889aa956a3e20d58b151360fb6513`.
- PR #839 merged event-time finality and migration 068. Issue #314 is closed completed, and its historical branch has now been deleted through Gateway GH-005 request #5889 after exact content review. The previous request #5856 correctly refused DELETE; the new request used the user's explicit standing authorization and `lifecycle_disposition=DISCARD`.
- GH-005 #5889 verified exact old branch SHA `014af4915784334888b1ee1fcf4d260d7cdec041`, expected default SHA `5e2187997de04021a5a354b2b827c446fe4e43d0`, complete branch/open-issue/active-workflow inventories, and post-delete ref absence. It reported 12 discarded unique paths; `expected_sha_guard=true`, `atomic_sha_guard=false`, and no archive tag was used. Discarded paths are listed in the branch-lifecycle audit.
- PR #836/#841/#843 merged provider-supply, service-quality and finance metric contracts. These are contract deliverables, not feature acceptance; no `feature_list.json` acceptance fields changed.
- PRs #840/#844 completed exact protected-path authorization and the read-only Branch Maintenance workflow. Issue #825 is closed; Branch Maintenance no longer rebases or force-pushes open PR branches.
- #266/#276 remain Draft and gated by adopter-owned compatibility evidence in #626. Preserve both branches without updates or merge until that external evidence is recorded.
- #337 remains an explicit no-delete / no-rewrite / no-reuse reservation. #275 remains preserved under #626.
- PRICE-004 implementation PR #801 is merged and post-merge CI/Security/PostgreSQL/browser/image checks passed; Issue #340 is closed as implementation-complete. This does not mark the feature accepted and does not change `feature_list.json`.
- No feature acceptance fields, protected settings, migration history, production configuration, or real-money behavior were changed by this cleanup.



---

## Live progress update — 2026-12-22 (after PR #1004/#1001/#1006 activity)

**Protected default:** `main` at `4e9a4bc91c322f243256d230177cb784d6c5aa5b`. This section supersedes earlier inventory counts and PR references above; historical entries are intentionally preserved.

### Complete live inventory

- **Branches:** 13 refs total / 12 non-default. The single branch-list page (100 items maximum) was exhausted.
- **Open PRs:** exactly #1001, #1004 and #1006. The single PR-list page was exhausted.
- **Open Issues:** 94 (GitHub repository metadata reports 97 open issues including the three PRs).
- **Feature inventory:** 95 records; 0 accepted (`passes=true`). No acceptance fields were changed.
- **Active documentation task:** Issue #1007, branch `docs/issue-1007-reconcile-live-progress-2026-12-22`, based on the exact current main SHA above.

| Ref | Exact head | Lifecycle |
|---|---|---|
| `main` | `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | Protected default |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Active PR #1006; protected workflow change blocked by trusted Guard |
| `feature/issue-943-professional-availability-ui-linear7` | `1753770d1a6f0cd437b058bf93eb75b40636fc8b` | Active PR #1004; replacement implementation |
| `work/issue-306-execution` | `1a092abe9166404d2b4ff8f18a507a6de8e6d457` | Active PR #1001; migration order and maintainer review gate |
| `docs/issue-1007-reconcile-live-progress-2026-12-22` | `4e9a4bc91c322f243256d230177cb784d6c5aa5b` | This documentation task, Issue #1007 |
| `feature/issue-306-order-escrow-holds` | `97be343539c76cc5e3dc1267215e015d9edc1b44` | Duplicate alias; preserve until PR #1001 is terminal and exact content parity is verified |
| `feature/issue-943-professional-availability-ui` | `ba51f4525649c9b9a59110aa7a3a58a8d16cba24` | Superseded #943 attempt; preserve for GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear` | `9412eb81a4b2c99ecbff9e84bb46c0431fc79583` | Superseded #943 attempt; preserve for GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear2` | `bb307bc263ac59d1c2b25febe4a89572ac9bf6cc` | Superseded #943 attempt; preserve for GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear3` | `6ed7f1f45e1f9826eb40490dba6c64e035bae1e3` | Superseded #943 attempt; preserve for GH-005 unique-content review |
| `feature/issue-943-professional-availability-ui-linear5` | `f106f7eea0be762e36c0600d4a1debe4b7fcd3c1` | Transfer source for #943; preserve until exact replacement parity and lifecycle review |
| `feature/issue-943-professional-availability-ui-linear6` | `585205bf1681ecfd564c3693a0f8d8d630c2274a` | Superseded #943 attempt; preserve until replacement PR #1004 merges and GH-005 preflight completes |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical template-update branch; preserve until the new v0.2.11 GH-021 transaction is complete |

No non-default branch is deleted in this snapshot. Stale #943 refs, the #306 alias, and the historical #962 branch require exact content/PR/workflow reconciliation and Gateway GH-005 before deletion. Do not use direct branch-delete APIs.

### Active PRs and exact-head evidence

- **PR #1004 — professional availability and service areas.** Head `1753770d1a6f0cd437b058bf93eb75b40636fc8b`, base `4e9a4bc91c322f243256d230177cb784d6c5aa5b`; squash Auto-merge is enabled.
  - CI run [#50981894826](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50981894826) is in progress, attempt 2. Attempt 1 failed only in the Professional Android debug APK lane because Maven Central returned HTTP 429 for Kotlin artifacts; the single Gradle retry also received 429. The Android job was retried once after the aggregate run became terminal and is now in progress.
  - In attempt 2, Repository Verification and Professional iOS Simulator build passed; Flutter formatting and analysis passed, but the Flutter test step was cancelled. The Android retry is still running. No aggregate CI pass is claimed. If the run reaches terminal with Flutter tests still cancelled, rerun that exact job and wait for a terminal result.
  - Security [#50981894758](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50981894758), Work Item Guard [#50981890335](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50981890335), and Commit Identity [#50982806283](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982806283) passed on the exact head.
  - Do not merge until the current-head Android build and Flutter tests pass and the aggregate CI run is successful. No old-head result substitutes for current-head evidence.

- **PR #1001 — order-scoped escrow hold lifecycle.** Head `1a092abe9166404d2b4ff8f18a507a6de8e6d457`, base `4e9a4bc91c322f243256d230177cb784d6c5aa5b`; no Auto-merge.
  - Exact-head CI [#50977745400](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50977745400), Security [#50977745419](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50977745419), Work Item Guard [#50977739120](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50977739120), and Commit Identity [#50980224352](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50980224352) passed.
  - Merge remains blocked by the explicit migration-order gate: migration 078 (#306) cannot enter the deployable sequence before migration 076 (#297) and 077 (#966) merge and the migration registry is reconciled. The required maintainer review for the financial-ledger migration also remains outstanding. Do not enable Auto-merge or merge around either gate.

- **PR #1006 — closed-PR validation cleanup.** Head `fa2130042d8a301b5b4119b8027afc6fa8e78a63`, base `4e9a4bc91c322f243256d230177cb784d6c5aa5b`; no Auto-merge.
  - CI [#50982605860](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605860), Security [#50982605888](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605888), and Commit Identity [#50982605830](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605830) passed.
  - Required Work Item Guard [#50982605849](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/50982605849) failed at protected-path enforcement because the PR modifies `.github/workflows/bootstrap-cancel-closed-pr-runs.yml`. The current trusted authorization helper has no exact authorization for Issue #1005 / PR #1006 / this path. This is a deliberate fail-closed policy result, not a workflow test failure.
  - Issue #1005 is marked `needs-human` and the precise evidence/blocker is recorded in its Issue thread. Do not broaden the `.github/**` allowlist, modify the trusted guard from this ordinary branch, simulate a check, or merge around the required Guard. A separately reviewed, maintainer-authorized exact-path authorization path is required.

### Dependency graph and human decisions

- **#297 / migration 076:** Issue remains open. Its provider-supply reducer foundation merged in PR #883, but authoritative producer coverage and market/traffic metadata remain incomplete. #947 owns the required provider lifecycle event producer and its unresolved decisions.
- **#966 / migration 077:** Issue remains open and is labeled `needs-human`. It depends on #970's explicit saved-address command-result retention, erasure, encryption and replay policy. Do not persist sensitive response snapshots or invent a retention period before that decision.
- **#306 / migration 078:** PR #1001 has green exact-head CI/Security/Guard/Commit Identity, but merge is blocked until 076/#297 and 077/#966 are resolved and the migration registry is reconciled. A maintainer financial-ledger migration review is separately required.
- **#245 / migration 079:** remains sequenced after #306/078; do not renumber or reorder migrations.
- **#947:** owner decisions are still required for the authoritative persisted source of `traffic_class`, global-versus-market provider lifecycle semantics, and re-verification/reactivation event ordering. No production classification or provider lifecycle event contract may be guessed.
- **#970:** owner decision is still required on whether replay snapshots containing saved-address PII may be stored, their retention/erasure conditions, encryption ownership, or whether replay may return a non-PII/current-resource outcome.

### Gateway and branch lifecycle

- Target Gateway config remains pinned to `mojtaba-arvin/github-agent-gateway` commit `3a4c433942f0f35d253efb3114a7ec351d3f075b`, Skill version `0.2.0`. This task did not change protected Gateway configuration.
- Gateway GH-005 remains the required route for deletion of superseded branch refs. No branch deletion was performed because active replacement PRs and preservation checks are still in progress.
- Bootstrap Template Update #962 remains a separate follow-up; the historical branch is preserved. Requalify the configured Gateway and current deployed runtime before any new GH-021 Preview/Apply request. Do not reuse stale preview digests or historical runtime evidence.

### Verification boundary

This update changes only `docs/progress.md`. It does not modify production code, migrations, `feature_list.json`, Gateway pins, or CI protections. Exact-head PR checks remain the authoritative verification for this documentation PR; no local `make verify` execution is claimed here.

## Live execution reconciliation — 2026-12-25 (after migrations 077 and 078 branch update)

- Protected `main`: `221dcd34b9f877ef93b5303f4f3ebca7c846e45e`. PR #1056 / Issue #966 completed migration 077. Exact-head CI, PostgreSQL/browser integration, production image builds, Full Compose, Security, Work Item Guard and Commit Identity passed; post-merge CI and Security passed. Issue #966 is closed. GitHub automatically deleted `work/issue-966-execution` after merge; no remaining #966 alias branch was present in the live branch inventory.
- PR #1001 / Issue #306 remains open for migration 078. Existing branch `work/issue-306-execution` was updated without force-push to current `main` using merge commit `c214bb820d52378a957f1f79473fe3bdc114ecf2`. The migration registry now orders 077 before 078; the branch compare is up to date with `main`.
- Current #306 head: `44517c37ea83cf7eff29ee93b814d6c8e8889428`; base: `221dcd34b9f877ef93b5303f4f3ebca7c846e45e`. Work Item Guard and Commit Identity passed on this head. The preceding head `c214bb820d52378a957f1f79473fe3bdc114ecf2` exposed two incorrect test error-sentinel references; these were corrected to `ErrPaymentIdempotencyConflict`. Fresh exact-head CI and Security are running; no Auto-merge is enabled until they pass.
- #306 now includes durable `requested`-hold retry recovery after process interruption, fail-closed handling if an order becomes ineligible before retry, active-membership release authorization, PostgreSQL state-transition/journal constraints, event replay comparison, policy snapshot consistency checks, tenant/order/amount/currency replay tests, and a Go fuzz test for double-entry balance/overflow.
- The non-production financial migration review was completed under the maintainer's explicit delegation and recorded on PR #1001. This does not waive CI, branch protection, or human review for destructive migrations or production money-movement/provider activation. No production provider, Capture, transfer, settlement, HTTP endpoint or worker is introduced.
- #245 / migration 079 remains the next shared-path allocation after #306 merges. Its branch reservation is `feature/issue-245-notification-delivery-preferences`; no branch or migration-runner change is made before 078 merges.
- #330 / migration 080 remains sequenced after #245/079. Existing draft PR #1047 and branch `feature/issue-330-regional-capacity-and-supply-forecasts` are preserved; migration 080 is not registered or merged ahead of 079.
- #1026's protected-path authorization audit is recorded in its Issue thread. Maintainer authorization is not the blocker; no existing base/Gateway route can bootstrap the new exact-path authorizer without reusing a one-time exception or bypassing checks. No protected files were changed and no branch was created. Independent work continues.
- The #943 and historical #962 refs listed in earlier snapshots are not treated as current inventory without a fresh live branch/PR comparison. The machine-maintained pending-work Issue #873 remains untouched.


---

## Live execution reconciliation — 2026-12-25 (PR #1074 and remaining branch inventory)

**Protected `main`:** `c1f4739fcca531aa9c835ed19cef9e185f32b3cd`. This section supersedes earlier live-inventory counts; prior snapshots remain historical.

### Completed dispatch-forecast consumer

- PR [#1074](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/1074) merged to `main` at `c1f4739fcca531aa9c835ed19cef9e185f32b3cd`; Issue #1063 closed automatically.
- Exact PR head: `dacef082f3eea4b0197077ea9ee6715a38379e5f`.
- Exact-head CI [#51775080506](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51775080506), Security [#51775080486](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51775080486), Work Item Guard [#51775076611](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51775076611), and Commit Identity [#51775080545](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51775080545) passed.
- Post-merge main CI [#51775633732](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51775633732) and Security [#51775633641](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51775633641) passed.
- Gateway GH-001 dispatched the full verification workflow on the exact merged main SHA. Run [#51776399733](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51776399733) completed successfully: Repository Verification, PostgreSQL/browser integration, production container images, Full Compose verification and aggregate `verify` all passed. Android/iOS/Flutter lanes were skipped by path classification and are not claimed as executed.
- GitHub automatically removed `feature/issue-1063-regional-supply-forecast-consumer` after merge. The exact ref lookup returned 404; no direct-delete API or GH-005 delete request was used because the ref was already absent.
- The implementation is read-only and advisory. It reads Analytics projections, uses the persisted market timezone and fixed production cohort, and fails closed on missing or incomplete source/geography evidence.
- `DISP-005` remains `passes=false` and `verified_by=null`. The current `feature_list.json` has 95 records and 4 accepted features; this work did not modify any feature acceptance field.

### Live branch and PR inventory

The live branch search returned 8 refs total / 7 non-default refs (including this temporary documentation branch). The first page was exhausted and page 2 returned zero refs with a terminal cursor. The machine-maintained pending-work Issue #873 was refreshed at 2026-12-25 11:17 UTC; it reports complete branch/issue/PR coverage and `unlinked_branches=[]`.

| Ref | Exact head | Current relationship and disposition |
|---|---|---|
| `chore/issue-962-template-update-0-2-20` | `a525301381c027d70ea82544a2c13386e9b2a504` | Historical #962 attempt. Preserve until replacement PR #1029 merges and content is reconciled. |
| `chore/issue-962-template-update-0-2-23` | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Active Draft PR #1029 for Issue #962; blocked by #1072. |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical #962 branch associated with closed PR #963; preserve until the existing replacement transaction completes. |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Draft PR #1006; protected `.github/workflows/bootstrap-cancel-closed-pr-runs.yml` change blocked by #1072. |
| `docs/issue-1019-accept-price-004` | `709721c770ef6fd493ff922397d64be082c58b3e` | Draft PR #1024; protected `feature_list.json` acceptance change blocked by #1072. |
| `chore/issue-1030-template-update-5ee42534d48b` | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Draft PR #1031; managed Gateway/template paths blocked by #1072. |


The temporary `docs/issue-1075-live-branch-merge-reconciliation` ref is this documentation PR's own worker branch; its live head is tracked by PR #1076 rather than duplicated here in a self-referential file. State Issue #873 is the machine-maintained ownership index generated at 11:17 UTC; that snapshot predates PR #1076 and later documentation commits, so its temporary-branch SHA and open-PR list are historical for this ref. The temporary branch is excluded from the six pre-existing project branches and will be checked for 404 after merge.

The four pre-existing open PRs are Draft #1006, #1024, #1029 and #1031. All four report `mergeable=false` against older base SHAs and have no Auto-merge enabled. This documentation task is tracked separately by Issue #1075 and its temporary PR. Reconcile their exact base/head state and rerun checks only after the trusted protected-path authorization blocker is resolved. Do not force-push or merge around the guard.

### Remaining blockers and ordering

1. **#1072 — trusted protected-path bootstrap.** This is a technical root-trust gap, not an ordinary maintainer preference or missing owner decision. The base Work Item Guard requires an owner-authenticated trust anchor for protected-path changes; Gateway GH-001 dispatch executes as the Gateway App, not as the repository owner, and no signed receipt/trust-anchor path is recognized by the current base workflow. Consequently #1006, #1024, #1029 and #1031 remain fail-closed. Do not self-apply `needs-human`, broaden the allowlist from an ordinary branch, simulate an owner actor, or bypass the guard.
2. **#962 — ambiguous branch ownership.** The state index correctly marks the claim and relationship as `ambiguous` because three refs are associated with the Issue while only PR #1029 is open. The Issue body explicitly preserves the historical refs until the replacement transaction is complete. Do not select one branch arbitrarily or delete any of the three refs.
3. **#1070 — authoritative Oman geography.** The nationwide area-level catalog and canonical BlockNumberCode crosswalk are not available as a complete authoritative public dataset. The documented government data-request route requires a named requester and contact details. Do not fabricate geography or submit a request using invented identity details. The forecast remains unavailable until this evidence is supplied.
4. **After #1072 is resolved:** reconcile the four protected PRs against current `main`, refresh their exact branches without force-push, rerun Guard/Commit Identity/Security/CI, then complete each PR and its Gateway branch lifecycle in dependency order. Only after PR #1029 is merged and its content verified may the three #962 refs be reconsidered.

### Merge-attribution audit

- PR #1074 carried the `allow-automation-commits` label and contained a genuine `mojtaba-repository-automation[bot]` update-branch merge commit (`eae0d2ef`). That commit met the narrow author exception in `COMMIT_IDENTITY.md`.
- GitHub's squash merge generated a `Co-authored-by: mojtaba-repository-automation[bot]` trailer in the final merge commit. The repository policy prohibits bot/AI co-author trailers. This generated trailer was not present in the individual PR commit messages checked before merge; no history rewrite was attempted after the merge.
- The evidence-gated merge playbook now requires the merge-commit method (rather than squash) when a PR contains a policy-permitted bot-authored update-branch merge commit, and requires inspection of the final main commit metadata. This is a forward-looking correction; it does not rewrite the historical PR #1074 merge.

### Gateway execution evidence

- Target Gateway configuration remains pinned to `mojtaba-arvin/github-agent-gateway` commit `3a4c433942f0f35d253efb3114a7ec351d3f075b`, Skill version `0.2.0`.
- Gateway qualification request #16080 returned `qualified=true` for the target installation, with App ID 6081322 and Actions:write / Contents:read permissions.
- Full verification dispatch request #16082 used GH-001 against `main`; the target run was independently read back and completed successfully on the exact merge SHA. Gateway dispatch acceptance alone was not treated as test success.

This snapshot changes documentation only. It does not modify protected policy, production configuration, migration history, `feature_list.json`, or any remaining implementation branch.


---

## Final post-merge branch reconciliation — 2026-12-25

This addendum records the final state after the temporary documentation PR #1076 was merged. The earlier 11:17 inventory remains a historical pre-merge snapshot.

- PR [#1076](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/1076) merged at `85b7cf75e725ae5f2e35160e73c0b4327a5a200f`; Issue #1075 closed. The final merge commit has the maintainer author and GitHub committer identities and no bot/AI co-author trailer.
- GitHub automatically removed `docs/issue-1075-live-branch-merge-reconciliation`; the exact branch-ref lookup returned 404.
- Post-merge main CI [#51777603704](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51777603704) and Security [#51777603768](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51777603768) passed. The two pending-work refresh runs [#51777605031](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51777605031) and [#51777605295](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51777605295) also passed.
- Final live branch search: **7 refs total / 6 non-default refs**. The first page contained all seven refs (including `main`); the follow-up page returned zero refs and a terminal cursor.
- The machine-maintained Issue #873 was regenerated at `2026-12-25T11:26:29.399317Z`. It lists the six remaining branches under Issues #962, #1005, #1019 and #1030, four corresponding open PRs (#1006, #1024, #1029 and #1031), complete branch/issue/PR coverage, and `unlinked_branches=[]`.
- The temporary documentation branch is absent from the final inventory. No branch was manually deleted; both documentation/implementation PR branches were already absent after GitHub's automatic delete-on-merge behavior.
- The six remaining project refs are still preserved: three #962 refs (ambiguous/historical), one #1005 ref, one #1019 ref and one #1030 ref. Their blockers and dependency order are recorded in the preceding reconciliation section. No protected-path guard was bypassed, no branch ownership was guessed, and no feature acceptance status was changed.

The final branch inventory is therefore stable and fully linked. Remaining work is blocked by #1072 (protected-path root trust) and #1070 (authoritative Oman geography data), with the #962 branch set intentionally preserved as ambiguous until its existing replacement transaction completes.


## Engineering execution checkpoint — 2026-12-25

### Branch lifecycle and trust boundary

- PRs #1006, #1024 and #1029 remain blocked by the trusted-base Work Item Guard; PR #1031 additionally has a Bootstrap source-manifest/version mismatch. No protected workflow, authorization helper, branch rule or required check was bypassed.
- Issue #1072 records the missing independently trusted bootstrap route. The current GitHub connector identity is the repository owner, but it does not expose an Actions workflow-dispatch operation; ordinary owner-authored Issue/PR mutations do not create an authorization route in the trusted-base helper.
- The three #962 branches were reviewed separately. The 0.2.20 branch is superseded by open PR #1029 and cannot be retired until linked work is terminal. The 8d648c91 branch has 29 changed paths with unproven semantic preservation and is retained. No branch was deleted without GH-005 preflight and content-preservation evidence.
- CI queue recheck for PR #1054 showed immediate run admission on that exact head; the evidence is recorded in Issue #958. This is not a claim that historical queue delays are permanently resolved.

### GROW-001 / Issue #286

- Migration 081 is reserved after the completed migrations 076–080.
- Branch: `feature/issue-286-attribute-eligible-first-orders`.
- PR: #1080 (ready for review; squash auto-merge enabled). Exact-head Work Item Guard, CI and Security validation are pending.
- Initial implementation adds opaque, hashed tenant-scoped tokens; explicit expiry; owner disable; append-only audit; immutable attribution and unique reward-eligibility claim rows; an Orders-owned transaction boundary; order-idempotency token fingerprints; authenticated token endpoints; and OpenAPI/spec documentation.
- No reward amount, Finance ledger posting, payout, analytics dependency, or feature acceptance mutation is included.


## Engineering remediation — 2026-12-26

The first exact-head CI run exposed two implementation defects: the Growth package imported the Orders/marketplace package (creating a Go test import cycle), and the advisory-lock key contained a NUL byte rejected by PostgreSQL text parameters. Both were corrected on the reserved branch:

- Growth now owns its referral actor/order value types and errors; Orders adapts its authenticated principal through an explicit public application adapter. Growth no longer imports marketplace internals.
- The customer advisory-lock key is unambiguous length-prefixed UTF-8 text. First-order eligibility is checked inside the same Orders transaction after idempotent replay resolution and while holding the customer lock.
- The referral repository is configured for production, development and test handlers.
- Auto-merge is enabled for PR #1080; it remains gated on exact-head required checks.
- New CI, Security and Commit Identity runs are queued for head `59615ab33c8f6d8a0919604b1ca4b7649fbed528`. GROW-001 remains unaccepted until those checks complete; no `feature_list.json` acceptance field was changed.


---

## Current live snapshot — 2026-12-26 (after GROW-001 merge)

### Default branch and completed work

- Default branch: `main`
- Current main SHA: `ee9e77cf273cbfff18e22b2b963fc11f1c0c1bf9`
- GROW-001 implementation issue #286 merged through PR #1080. Merge commit: `ee9e77cf273cbfff18e22b2b963fc11f1c0c1bf9`; exact PR head: `e6f2dba374b0b60a16a6919bac604e13af0fb57d`.
- Exact-head Work Item Guard #51854018544, CI #51854019073, Security #51854019052 and Commit Identity #51854018998 all succeeded. PostgreSQL/browser integration, production container builds, full Compose verification, repository verification and changed-path classification passed.
- Issue #286 is closed. `docs/specs/referral-attribution.md` now records implementation merged. Product/feature acceptance remains separate; `feature_list.json` was not changed.
- The feature branch for PR #1080 was automatically deleted after merge and verified absent.

### Complete current branch inventory

The branch listing was paged to completion. There are 8 refs total: `main` plus 7 non-default branches.

| Non-default branch | Head SHA | Current disposition |
|---|---|---|
| `chore/issue-962-template-update-0-2-23` | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Open PR #1029; preparatory template-authorization update; Work Item Guard blocked. |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical template branch; closed PRs #963/#974/#988; 29 changed paths remain unique and unmerged, so preserve. |
| `chore/issue-1030-template-update-5ee42534d48b` | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Open PR #1031; Work Item Guard blocked on Gateway-owned child files and unapproved source pin. |
| `chore/issue-1081` | `bb393a3bb73c8b6edaeea38dcaf9acfb9c983928` | Open PR #1082; preserve pending branch-policy/source reconciliation. |
| `docs/issue-1019-accept-price-004` | `709721c770ef6fd493ff922397d64be082c58b3e` | Open PR #1024; existing feature acceptance record rejected by registration-only validation. |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Open PR #1006; legacy work prefix and protected workflow change rejected by Work Item Guard. |
| `docs/issue-1083-refresh-live-snapshot` | this PR head (see live PR metadata) | This documentation reconciliation branch. |

The superseded branch `chore/issue-962-template-update-0-2-20` at `a525301381c027d70ea82544a2c13386e9b2a504` was deleted through Gateway GH-005 request #16629. Gateway verified the expected ref SHA, complete branch/PR/Issue/workflow inventories, and post-delete read-back (404). It intentionally discarded only the two obsolete adapter/test-fixture paths; no merge to main was implied. The Gateway result reports `expected_sha_guard=true` and `atomic_sha_guard=false`.

### Open pull requests and exact-head checks

All five open PRs (#1006, #1024, #1029, #1031, #1082) have successful CI, Security and Commit Identity runs on their current heads. Each has a failed Work Item Guard run, so none is eligible for Auto Merge. Their recorded base SHAs predate the current main SHA and must be reconciled after the guard issue is resolved.

| PR | Exact head SHA | Work Item Guard result |
|---|---|---|
| #1006 | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Failed: legacy `work/` branch and protected `.github/workflows/bootstrap-cancel-closed-pr-runs.yml`. |
| #1024 | `709721c770ef6fd493ff922397d64be082c58b3e` | Failed: registration-only validation rejects modification of existing PRICE-004 record. |
| #1029 | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Failed: protected `scripts/template_update_authorization.py` cannot authorize its own source-pin change. |
| #1031 | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Failed: protected Gateway child files `.github/agent-gateway-skill.json` and `.github/agent-gateway.json`; source pin `5ee42534d48b` is not in the qualified Gateway v0.4.0 Bootstrap allowlist. |
| #1082 | `bb393a3bb73c8b6edaeea38dcaf9acfb9c983928` | Failed: branch `chore/issue-1081` violates the target-local slugged branch contract; new no-slug policy conflicts with the trusted-base guard. Branch-name enforcement create run #51853762573 also failed during initial installation because its helper was not present on main. |

PR #1082 additionally uses Bootstrap source `876d8c1164c1`, which is not an accepted source commit in the qualified Gateway v0.4.0 catalog. Its PR base is stale after GROW-001 merged. The branch and useful changes remain preserved; do not merge or delete until the target-local branch policy and source provenance are reconciled.

### Gateway qualification and branch lifecycle

- The target's existing Gateway v0.2.0 pin `3a4c433942f0f35d253efb3114a7ec351d3f075b` was qualified by Gateway request #16620 for repository ID 1463819374 and installation ID 189590100.
- Proposed Gateway v0.4.0 pin `1adf15e1a814099b07c9430b4a83ce0162de8e26` was independently qualified by request #16631. Attestation digest: `08aebc3dcd3539d787c10acd242d0b45089d2026bf0c49826c0f8b852d38bde1`. Verified installation permissions include `contents:write`, `issues:write`, `pull_requests:write`, `workflows:write`, `actions:read` and `administration:read`.
- The target remains pinned to Gateway v0.2.0 on main. Qualification of v0.4.0 does not itself authorize a protected Gateway-child update; the trusted-base Work Item Guard has no generic Gateway-child authorization route.
- Gateway GH-005 request #16629 completed successfully and its read-back confirmed the old v0.2.20 branch ref is absent. PR #1080's feature branch was also confirmed absent after merge.
- The old v0.2.20 branch was retired only after comparing both changed files with active PR #1029 and confirming that the only differences were the obsolete source pin and transaction-specific fixture identifiers. The separate 8d648c91 historical branch remains because its 29-path content has not been merged or proven superseded.

### Root blockers and external dependencies

- Issue #1072 remains open. The trusted-base authorization helper has no non-self-referential path for the protected workflow/guard/template-authorization changes. The manual owner workflow-dispatch path references missing `scripts/verify_protected_path_dispatch.py`; the current GitHub connector exposes no workflow-dispatch action, and a Gateway App dispatch would not have the repository-owner actor identity. No guard, required-check, ruleset or direct-to-main bypass was used.
- Issue #1070 remains dependent on authoritative Oman administrative-geography data. Do not substitute OpenStreetMap/Nominatim or non-authoritative boundaries; the required external data request needs a real data custodian/contact.
- Independent repository work is not declared complete while these open PRs and dependencies remain. Keep blocked branches intact, continue only with work that has a valid trusted-base route, and re-read GitHub state before each subsequent operation.


---

## Current live snapshot — 2026-12-26 (after GROW-002 merge)

### GROW-002 / Issue #287

- PR [#1086](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/1086) merged to protected `main` at `5af69142d7bd2b5a59cdcb4331ced629da0268be`; exact PR head: `2c6a4e658db9c51a709ba2c4deac5b22247ac21e`.
- Issue #287 closed automatically after merge. The exact branch ref `feature/issue-287-manage-recurring-service-plan-lifecycle` returned 404 after merge; repository `delete_branch_on_merge=true` handled deletion, so no manual deletion was needed.
- Exact-head Work Item Guard #51873161833, CI #51873164837, Security #51873164814 and Commit Identity #51873164812 all succeeded. CI included Go race tests, PostgreSQL/browser integration, full Compose verification, production image builds and backup/restore E2E.
- The first exact-head CI attempts exposed a nullable `lease_owner` scan in the cancellation path and test fixtures that used a different idempotency key from the claimed occurrence. Both were corrected; the final exact-head test proves cancellation fails closed and stale fulfillment context is reported at the intended boundary.
- Merge commit author is the maintainer; GitHub is the committer. The final message contains no bot/AI co-author trailer.
- GROW-002 remains `passes=false` / `verified_by=null` in `feature_list.json`; this PR did not change feature acceptance. The implementation is merged, but maintainer acceptance remains separate.
- The dedicated worker remains disabled by default. Its Compose profile is opt-in and requires a valid approved consent-policy registry and market geography catalog; missing/invalid inputs fail closed. No recurring payment collection, ledger posting or production worker activation occurred.

### Complete post-merge branch inventory

The live branch listing returned 7 refs total: `main` plus 6 non-default refs. The list is complete; no additional branch page contained refs.

| Non-default branch | Head SHA | Live disposition |
|---|---|---|
| `chore/issue-962-template-update-0-2-23` | `e220a556ee4c4ae703d283087e6bf6679348c61a` | Open PR #1029; protected template-authorization helper update rejected by trusted-base Work Item Guard. Preserve. |
| `chore/issue-962-template-update-8d648c91cca2` | `410850536d65d65512e14c9bb813beffd6e21a35` | Historical #962 branch; 29-path content remains unmerged and not proven superseded. Preserve. |
| `chore/issue-1030-template-update-5ee42534d48b` | `fc9f7b65bc8d15a8a0abd8e1e3478bf7d7cba360` | Open PR #1031; protected Gateway child files and source qualification mismatch. Preserve. |
| `chore/issue-1081` | `bb393a3bb73c8b6edaeea38dcaf9acfb9c983928` | Open PR #1082; target-local branch-name contract and non-allowlisted Bootstrap source conflict. Preserve. |
| `docs/issue-1019-accept-price-004` | `709721c770ef6fd493ff922397d64be082c58b3e` | Open PR #1024; registration-only Work Item Guard rejects changing the existing PRICE-004 acceptance record. Preserve. |
| `work/issue-1005-execution` | `fa2130042d8a301b5b4119b8027afc6fa8e78a63` | Open PR #1006; protected closed-PR workflow path has no trusted-base authorization. Preserve. |

### Open PRs and blockers

The five open PRs at this snapshot are #1006, #1024, #1029, #1031 and #1082. Their recorded base SHAs predate current `main` and must be reconciled only after the trusted policy route is available. Do not treat older green checks as evidence for a new head/base.

- **#1072 — protected-path root of trust:** the trusted base Work Item Guard has no non-self-referential authorization for the protected helper/workflow/Gateway-child changes. The owner-dispatch workflow references missing `scripts/verify_protected_path_dispatch.py`; a PR cannot authorize its own verifier. Gateway v0.4.0 qualification does not itself authorize a target protected-path change. No guard, required-check, ruleset or direct-to-main bypass was used.
- **#1070 — authoritative Oman geography data:** a complete nationwide Block polygon dataset and canonical `BlockNumberCode` crosswalk with parent codes, bilingual labels, effective status, provenance and usage terms has not been verified as publicly available. Do not synthesize `OM.json` or substitute Muscat-only/third-party boundaries. The Ministry dataset request requires the data requester's real contact details; no identity or contact information was invented or submitted.
- **#962 historical branch:** retain until its 29-path content is merged or proven superseded and the linked issue/PR lifecycle is terminal. Do not use GH-005 to discard it while its unique content remains unproven.
- **#1082 branch policy:** the no-slug `chore/issue-1081` ref fails the target-local slugged branch contract; the candidate Bootstrap source is not in the qualified allowlist. Renaming/re-previewing alone would not resolve #1072's protected-path authorization gap.

### Machine-maintained state and completion boundary

- Issue #873 remains machine-maintained; do not edit it manually. Post-merge refresh runs #51873754760 and #51873808516 completed successfully. Read-back generated at `2026-12-26T00:54:42.229117Z` confirms #287 is absent, #1087 is present, all branch/issue/PR coverage flags are true, `unlinked_branches=[]`, and the six non-default branch inventory matches the GitHub listing. This read-back predates creation of PR #1088 at 00:54:59Z; a subsequent canonical refresh must capture #1088 before the index is called fully current.
- Post-merge main CI #51873753548 and Security #51873753555 were still running at this read-back; verify their terminal conclusions before claiming post-merge main validation.
- This snapshot records the completed #287 implementation and the remaining branch dispositions; it is not a declaration that the entire M1–M14 product backlog is complete. Open roadmap, integration and adopter-policy Issues remain separately dependency-ordered. No feature acceptance, external data approval or production activation is inferred.


## Current repository state — 2026-12-27

This section supersedes the older inventory snapshot above; the older snapshot is retained as historical evidence.

- **ADMIN-002 / #313:** implementation merged in PR #1116 (main commit `15806a87ee85198f19a52d5341b67b1e13ee75d7`). PR-head Repository Verification, Full Compose, PostgreSQL/browser integration, production-image and Security checks passed. Feature acceptance remains false until #1119 adds the exact-head admin-console build lane and the lockfile-backed `npm ci` / `npm run build` evidence is recorded.
- **Bootstrap manifest:** issue #1114 merged in PR #1118. Earlier PR attempts #1115 and #1117 were closed as superseded; their branch refs contain no unique content and are awaiting Gateway GH-005 batch cleanup.
- **DISP-004 reassignment guard:** exact-head testing exposed a stale migration-017 trigger function when migration-085 tables already exist. Issue #1120 adds idempotent migration 087 to reinstall the durable release-record condition; no database guard or test was bypassed.
- **DISP-006 / #331:** PR #1113 remains Draft. It must include main's migration 086, #1120's migration 087, and its own ranking migration 088 before exact-head CI and merge.
- **Gateway:** the target repository was qualified through its pinned Gateway v0.4.0 GH-022 flow. Required permissions for GH-005 branch deletion were verified: contents write; administration, pull_requests, issues and actions read. Batch cleanup is deferred until every replacement PR and linked issue is terminal.
- **Remaining external data gate:** #1070 still requires an authoritative nationwide Oman Block polygon dataset and canonical BlockNumberCode crosswalk with provenance and usage terms. No geography was fabricated and no contact details were invented.
- This is not a declaration that the 95-feature roadmap is complete. Remaining open issues and feature dependencies must continue to be reconciled in dependency order; `feature_list.json` acceptance remains evidence-driven.


## 2026-12-27 — IDENT-010 implementation closure

- Parent #640 acceptance is implemented by #661/#673 (privacy-safe abuse telemetry), #662/#880/#881/#882/#929 (adopter-governed retention preview and bounded resumable cleanup), #233/#1096 (device security and privacy lifecycle), and #226 (authentication/session foundation).
- Migration 071 is registered for the cleanup claim/lease and append-only outcome evidence. Destructive cleanup requires explicit adopter policy plus one-shot execution opt-in; no universal retention duration or production scheduler is enabled.
- Exact-head evidence: #673 merge commit abc3966d49510562325c04717e12afe3883b3ad4 passed Repository Verification, PostgreSQL/browser integration, production image builds and CodeQL; #929 merge commit 8cb63050966ea63bb9c3662808c0c242091e1472 passed the documented exact-head gates; #1096 merge commit 742cad748aa4c2fc1602e4feddcafd504c0b0d71 passed verify and PostgreSQL/browser integration.
- Implementation issue #640 is closed after child and dependency reconciliation. feature_list.json remains unchanged; maintainer feature acceptance is a separate evidence-based step.


## 2026-12-28 — Professional Academy integration complete

- PR #1129 was squash-merged to `main` as `a8c5928976f8617e30e96fe46fb791b57ebee33c`; implementation issue #714 is closed.
- The implementation adds immutable tenant-scoped module and assessment versions, publisher provenance and explicit `academy:publish` grants, authenticated professional reads/submissions, bounded and idempotent attempt allocation, answer-key/raw-answer privacy, market/locale-bound Trust evidence, OpenAPI routes, migration assertions and PostgreSQL integration tests.
- Passing attempts create Trust review-required evidence only. Trust remains the authority for consent, review, expiry and revocation; restricted-category candidate selection, offer creation and offer acceptance all revalidate Trust eligibility. No Academy pass directly grants a skill or dispatch authorization.
- Exact PR-head CI #52174833286 and post-merge main CI #52175411791 both passed Repository Verification (including Go race tests), PostgreSQL/browser/backup-restore E2E, production API image builds, Full Compose and aggregate `verify`. Security runs #52174833395 and #52175411634 passed CodeQL (Go/JS/Python) and dependency review. Work Item Guard, Commit Identity and branch-name checks also passed on the PR head.
- The source implementation branch was automatically removed during merge because repository setting `delete_branch_on_merge=true`; a fresh branch inventory confirmed only `main` remained before this acceptance branch was created. No direct branch deletion bypass was used.
- The branch-policy consistency fix PR #1131 merged at main SHA `4e88ca1401d0a2ade90cc867edcd107b38ffdb31`; the validator now accepts the narrowly scoped `docs/issue-N-acceptance` refs required by Work Item Guard. Its exact-head CI #52176535065 and Security #52176535094 passed.
- PRO-001 acceptance is recorded in `feature_list.json` on the dedicated `docs/issue-341-acceptance` branch, preserving the original notes and appending exact PR/main CI evidence. Parent #341 remains open until this acceptance PR merges.
- Gateway GH-022 was requalified against current Gateway main SHA `20a0bc5c631aaefdae73c22352028cab4b0e4545` (runtime 0.8.3); the target's pinned 0.4.0 consumer contract and App installation permissions were verified. The implementation source ref was already absent after merge.
- No production provider, real-world credential issuance, jurisdictional policy, tax default or external adopter configuration was enabled or inferred.

## PRO-001 acceptance closeout and FIN-007 invoice HTTP implementation — 2026-12-28

### PRO-001 / issue #341
- PR #1130 merged into `main` at `f4be4b09de5d5308aaca99b0b7523878158b6429`; the acceptance issue #341 closed through the PR's close reference.
- Source branch `docs/issue-341-acceptance` was automatically deleted by repository merge policy; the live branch inventory returned only `main`.
- The merge commit's exact-head Actions checks were still running at the initial post-merge inspection. Do not treat the documentation merge as final verification until the main checks conclude successfully.

### FIN-007 / issue #753
- Coordinator issue #232 re-read the live base, migration directory/runner, route registry, OpenAPI and open-PR/branch inventory. Main contained migrations 001–092, all registered exactly once; there was no active shared-path PR.
- #232 recorded the exclusive shared HTTP/OpenAPI allocation in comment 8131851590. No new migration or permission identifier was allocated.
- Implementation branch: `work/issue-753-execution`, based on `f4be4b09de5d5308aaca99b0b7523878158b6429`.
- PR #1132 adds tenant-scoped issue/read/correction/export routes, derives source values from the immutable order/price/payment attribution records, appends corrections, bounds export, and returns a privacy-safe projection.
- The API requires an injected adopter-approved `InvoicePolicyResolver`. Without it, issuance/correction remain unavailable; no issuer, jurisdiction, category, tax rate or legal default is invented. Adopter configuration #503 remains a hard release gate.
- PostgreSQL/HTTP regression tests, OpenAPI and Finance/integration documentation are included. Exact-head PR checks and review are pending; do not close #753 or delete the implementation branch before merge and successful main verification.


## 2026-12-28 — Catalog acceptance and branch reconciliation

- PR #1146 (`docs(acceptance): verify CAT-001 through CAT-006`) merged to protected `main` at `5f696fd12f37f1d31b7c7498dd4fe351ee09f2c8`.
- The acceptance transaction changed only `passes`, `verified_by` and appended `notes` for CAT-001–CAT-006 in `feature_list.json`. All 95 feature records remained present and in their original order; every other feature record was unchanged.
- Exact PR-head checks passed on `b59f62507ae2976e2e664881e336e60a7072e88b`: CI #52281954423, Security #52281954711, Work Item Guard #52288017569, Commit Identity #52288017005 and Branch Name Enforcement #52281954506.
- Exact post-merge `main` verification passed on `5f696fd12f37f1d31b7c7498dd4fe351ee09f2c8`: CI #52288206237 and Security #52288206195. Repository Verification (including Go race detection and Compose configuration), required CodeQL languages and repository detection checks passed. Platform-specific mobile lanes and dependency review were correctly skipped for this documentation-only change.
- The protected-path guard initially failed closed because the issue/PR authorization markers did not match the exact PR/base/head. The exact markers were reconciled in Issue #6 and PR #1146; the repository's `needs-human` authorization label was re-applied by the maintainer after those updates. The subsequent Work Item Guard passed. No policy or protection was bypassed.
- The source branch `docs/issue-6-acceptance` was automatically deleted after merge. The live branch inventory at final verification contains `main` and this progress-log execution branch only; no other open PR exists.
- Issue #6 remains open for its separately tracked ORDER-004 order-history presentation follow-up. CAT-001–CAT-006 acceptance does not claim that follow-up is complete.
- AI-007 / Issue #309 was also completed: PR #1145 merged at `d89f532df234589acc749ec9ab4c374787b2b5f3`, Issue #309 closed, and its execution branch was automatically deleted.


## 2026-12-28 — Identity, pricing and trust acceptance closeouts

### Merged implementation and acceptance transactions

- **AI-007 Support Copilot:** PR #1145 merged at `d89f532df234589acc749ec9ab4c374787b2b5f3`; Issue #309 closed. The API-only advisory service, strict provider adapter, tenant/market/locale authorization, redaction, audit, abstention and no-mutation boundary are on `main`. Exact PR-head Security/CodeQL and Work Item Guard passed; the final PR state was merged only after the required checks were green.
- **Catalog:** PR #1146 merged at `5f696fd12f37f1d31b7c7498dd4fe351ee09f2c8`; CAT-001–CAT-006 acceptance changed only `passes`, `verified_by` and appended `notes`. Post-merge main CI #52288206237 and Security #52288206195 passed. Progress reconciliation PR #1148 merged at `db6680144a569298b259c6fd9f6a705a5fc7e3d4`; main CI #52289106375 and Security #52289106356 passed. Issue #6 remains open for the separately tracked ORDER-004 order-history presentation follow-up.
- **Identity, first tranche:** PR #1149 merged at `db0390560449dac28bdd463f5ef90fa40ceaeaf8`; IDENT-001–IDENT-004 accepted. Post-merge main CI #52289799806 and Security #52289799863 passed.
- **Identity, second tranche:** PR #1151 merged at `956ac2f4c46904d86ee7f4dd9e21f486ed1df8a4`; IDENT-005, IDENT-008 and IDENT-009 accepted. Exact PR-head CI #52290940151 and Security #52290940136 passed; Work Item Guard #52291143131 passed. Post-merge main CI #52291433598 and Security #52291433751 passed. Parent #234 is closed after integration PR #781 and acceptance; parent #5 remains open for IDENT-006/IDENT-007.
- **Trust dispatch regression:** PR #1152 merged at `f2277f3472e77fcde81a7ff92ccd81b7f82cad78`. PostgreSQL tests prove an otherwise eligible active-but-unverified provider is excluded from candidates and cannot receive an offer; a previously issued offer cannot be accepted after verification revocation, with no order assignment, dispatch assignment, booking, offer consumption or order-assignment outbox event. Exact PR-head CI #52293927335, Security #52293927400, PostgreSQL/browser integration, Work Item Guard and Commit Identity passed.
- **Pricing:** PR #1153 merged at `c70cde2e00813f92ae4ff0276be3673f3153ad66`; PRICE-001–PRICE-003 accepted from merged implementation PR #58. Exact PR-head CI #52294742684, Security #52294742603 and Work Item Guard #52294782396 passed. Post-merge main CI #52295201848 and Security #52295202108 passed. Issue #7 remains open for PRICE-004 (packages/subscriptions and policy-governed billing).
- **Trust acceptance:** PR #1154 merged at `f5a3d9b51ba5c3e884dc15d8be687225a03a4227`; TRUST-001 accepted after the dispatch regression tests. Exact PR-head CI #52295580358, Security #52295580375, Work Item Guard #52295837703 and Commit Identity #52295596281 passed. Post-merge main CI #52296056794 and Security #52296056914 passed. Issue #11 remains open for TRUST-002–TRUST-004.

### Final reconciliation and remaining gates

- Every completed source/acceptance branch was deleted automatically after merge. The live branch inventory after the above closeouts was protected `main` only; no open PR remained. No branch protection or ruleset was weakened.
- Issue #232 records the shared-path allocations and their closeout. No shared migration, route, OpenAPI, event or permission allocation remains active.
- Still unaccepted: IDENT-006/007 (adopter-controlled retention/deletion and production backup/storage evidence; configured attestation provider and action-specific step-up policy), PRICE-004 (packages/subscriptions/billing), TRUST-002–004 (remaining trust workflows), and AN-001/AN-002 (production rebuild/handoff/load/finality and consumer evidence).
- External gates remain explicit rather than being fabricated: #503 adopter invoice/tax policy; #626 external B2B sink/consumer activation evidence; #1070 authoritative nationwide Oman BlockNumberCode polygons/crosswalk and reuse terms. These do not block unrelated repository-owned software work.
- Issue #87 remains a parent for analytics/event operational acceptance; repository-owned producers/consumers already merged must not be reimplemented. Production rebuild, live-worker handoff, load rehearsal and event-time finality evidence are still absent.
- This entry records only verified repository state. It does not claim production activation, live provider credentials, external consumer acceptance or completion of the remaining parent issues.


## 2026-12-28 — Exact CI/Security run ledger and acceptance backlog snapshot

The preceding closeout summary records the merge SHAs. This table supplies the exact PR-head and post-merge CI/Security run IDs for each requested transaction; every listed run completed with `success`.

| PR | PR head SHA | Merge SHA | PR-head CI | PR-head Security | Post-merge main CI | Post-merge main Security |
|---|---|---|---|---|---|---|
| #1145 AI-007 | `5f2fcf15050097a61c7f3944032064754738767d` | `d89f532df234589acc749ec9ab4c374787b2b5f3` | #52276740047 | #52276739880 | #52277448287 | #52277448388 |
| #1146 Catalog | `b59f62507ae2976e2e664881e336e60a7072e88b` | `5f696fd12f37f1d31b7c7498dd4fe351ee09f2c8` | #52281954423 | #52281954711 | #52288206237 | #52288206195 |
| #1148 Progress | `d7fe22d25f44fda19b9715b6bc3eee672da648ff` | `db6680144a569298b259c6fd9f6a705a5fc7e3d4` | #52288668616 | #52288668743 | #52289106375 | #52289106356 |
| #1149 Identity 1 | `96892c38a61ed29e7ef30fa861b730e07f059c77` | `db0390560449dac28bdd463f5ef90fa40ceaeaf8` | #52289343600 | #52289343629 | #52289799806 | #52289799863 |
| #1151 Identity 2 | `6dcce91b2c7971484804fc177cc9acf15ee7f843` | `956ac2f4c46904d86ee7f4dd9e21f486ed1df8a4` | #52290940151 | #52290940136 | #52291433598 | #52291433751 |
| #1152 Trust regression | `6719edb32321204f91b7d46e2693a497b16c492c` | `f2277f3472e77fcde81a7ff92ccd81b7f82cad78` | #52293927335 | #52293927400 | #52294536576 | #52294536590 |
| #1153 Pricing | `5f545831cc4a01460a26bfc1e25a4e502dd4a3e6` | `c70cde2e00813f92ae4ff0276be3673f3153ad66` | #52294742684 | #52294742603 | #52295201848 | #52295202108 |
| #1154 Trust acceptance | `5445703f5f1326116403c7ca6aff654ef8039c8c` | `f5a3d9b51ba5c3e884dc15d8be687225a03a4227` | #52295580358 | #52295580375 | #52296056794 | #52296056914 |

### Remaining acceptance and policy state

At this snapshot, `feature_list.json` contains 95 records: 30 accepted (`passes=true`) and 65 still unaccepted. The ledger remains authoritative; this summary does not convert implementation completion into acceptance.

- **Implemented and ready for maintainer acceptance:** DISP-001 provider availability calendar (PR #61); ORDER-001 order request aggregate (PR #61); SUP-003 tenant-scoped support knowledge base (PR #1136). Their code and PostgreSQL/HTTP tests are merged, but their feature records still have `passes=false`.
- **Implemented but dependency-gated:** AI-007 Support Copilot (PR #1145 / Issue #309) is merged and advisory-only; its feature acceptance remains pending SUP-003 acceptance.
- **Still unaccepted:** IDENT-006/007 (privacy export/deletion and trusted-device attestation/step-up policy); PRICE-004 (packages/subscriptions and policy-governed billing); TRUST-002–004 (incident intake, dispute workflow and privacy-preserving contact policy); ORDER-002–004 (full lifecycle state machine, cancellation outcomes and history); DISP-002 onward (candidate eligibility, offers and subsequent dispatch policies); and the remaining messaging, finance, admin, B2B, client and analytics capabilities listed in `feature_list.json`.
- **External or adopter-controlled gates:** #503 invoice/tax policy; #626 external B2B sink/consumer activation evidence (does not block internal software implementation); #1070 authoritative Oman BlockNumberCode polygons/crosswalk and reuse terms; AN-001/AN-002 production rebuild, handoff, load/finality and consumer evidence.
- The earlier blanket downstream compatibility gate in #110/#266 is superseded by merged PRs #284 and #877. Preserve the legacy outbox payload; do not activate the optional B2B delivery worker or publish new external status values until the corresponding consumer contract is verified.
- ORDER-002 remains unaccepted because the full internal lifecycle and transition audit are not yet implemented. This is repository-owned work, not an owner-approval blocker.

### Branch inventory for this reconciliation

All implementation and acceptance branches listed above were deleted automatically after merge. The only temporary non-default branch for this final progress reconciliation is `docs/issue-1155-execution`, linked to Issue #1155; it contains only this `docs/progress.md` append and is expected to be deleted automatically when its PR merges. No unlinked branch or unrelated open PR is part of this closeout.

## 2026-12-29 — Order lifecycle and M3 acceptance evidence

- PR #1164 was squash-merged to `main` as `7dd8a0a3a0a7eb9f95ac617f50c1cf5328494e0a`.
- Exact-main CI run `52443984337` and Security run `52443984290` passed on that SHA, including Repository Verification, Full Compose, production image builds, PostgreSQL/browser E2E, and Go/Python/JavaScript CodeQL.
- ORDER-002: guarded internal lifecycle, role/state graph, tenant-scoped immutable audit, deterministic migration/backfill, and creation/dispatch/reassignment/cancellation/completion/variation integration verified.
- ORDER-003: versioned cancellation policy, actor permissions, and idempotent cancellation verified by `TestVersionedCancellationPolicyAndIdempotencyPostgres`.
- ORDER-004: paginated, tenant/identity-authorized order history and event compatibility verified by `TestAuthorizedPaginatedOrderHistoryPostgres` and `TestNormalizeOrderHistoryEventCompatibility`.
- The implementation branch `work/issue-1161-execution` and protected acceptance branches were automatically deleted after their merges. The documentation reconciliation from temporary refs is carried forward in the ORDER-006 execution branch; those refs will be retired after the content is reconciled.
- Feature-ledger acceptance for ORDER-002, ORDER-003, and ORDER-004 was recorded under parent issue #8 in PR #1165; only `passes`, `verified_by`, and appended `notes` evidence were changed for those IDs.

## 2026-12-29 — Order acceptance follow-up

- ORDER-002, ORDER-003 and ORDER-004 were accepted in PR #1165; the acceptance record is on main commit c640ffb5d59c0bed169c9bcbec0fbd4326061f18.
- ORDER-005 completion approval and safe reorder were accepted in PR #1166, merged as main commit f0a28b7706008dbfdfd73af64a360f421612c4ef. PR-head CI #52445534796 and Security #52445534791 passed on b7222965127fa2844340e796496dd06945cd4ea0; exact-main CI #52454532194 and Security #52446274053 also passed on f0a28b7706008dbfdfd73af64a360f421612c4ef.
- ORDER-006 implementation merged automatically in PR #1170 as main SHA `54700d0c2e27b18afca3b2a76702893adcb311be`; exact-main verification run #52538032635 passed Repository Verification, PostgreSQL/browser integration, Full Compose, production image builds and `verify`. PR-head CodeQL checks passed on `4298ab43de9168bba110409d07ab466e3b35129d`. Maintainer acceptance is recorded through child Issue #1182 / its current-main acceptance PR; the implementation branch `work/issue-335-execution` was automatically deleted.


## ORDER-006 bilateral review acceptance — 2026-12-30

- Implementation: PR #1170 merged to main as `54700d0c2e27b18afca3b2a76702893adcb311be`.
- Exact-main verification: run #52538032635 passed Repository Verification, PostgreSQL/browser integration, Full Compose verification, production container image builds and `verify` on the merge SHA.
- Security: PR-head `4298ab43de9168bba110409d07ab466e3b35129d` passed CodeQL, Python CodeQL, Go CodeQL and JavaScript/TypeScript CodeQL.
- Regression evidence and scope boundary are recorded in `docs/qa/issue-335-order-reviews.md`.
- The original docs acceptance PR #1172 was closed without merge because its head included a genuine two-parent GitHub App update-branch commit under the linear-history ruleset. The verified content is ported in child Issue #1182 from current main without rewriting that history.


## 2026-12-31 — TRUST-007 generic moderation and independent appeals

- Implementation PR #1188 merged to protected `main` as `c821e53e9a8758f76e82d48d381e648f3326d6af` from exact PR head `6e8dbff6f1b953dc41185f63ca0c691cbb33c2e7`. Its source branch was automatically deleted; a complete live branch read-back showed only `main`.
- Exact PR-head CI #52966657174 and Security #52966657120 passed. Exact post-merge main CI #52967168489 and Security #52967168501 passed, including Repository Verification, Go race detection, PostgreSQL/browser integration, production container builds, Full Compose and applicable CodeQL languages.
- The generic Trust-owned engine resolves source records through trusted module adapters, records immutable source snapshots and policy versions, applies only human moderator actions, and supports independently assigned appeal reviewers with versioned appeal decisions. PostgreSQL tests cover tenant isolation, source provenance, immutable audit/state, independent reviewer separation, concurrent stale-appeal supersession and reversal/restore behavior.
- Migration 099 is registered in the production migration runner. No default content taxonomy, jurisdiction rule, retention duration, appeal-count limit, provider activation or AI final-action path is introduced.
- This acceptance transaction sets only TRUST-007 `passes`, `verified_by` and appended `notes` in `feature_list.json`; all other feature records and acceptance fields remain unchanged. TRUST-002–004 and other trust capabilities remain separate backlog items.


## 2026-12-31 — B2B-001 and B2B-002 organization/property acceptance

- PRs #106 and #108 deliver the tenant-scoped organization/membership/property lifecycle, invitation and revocation behavior, property delegation and stale-grant prevention. PR #1171 adds same-tenant cross-organization regression coverage and merged at `fb692207ce77dd129ceaa40ae4f8b7479687b32b` (exact head `107113f323c7e815a2f45bd607e33f1a53fb4026`).
- PR #1171 exact-head CI #52534746073 and Security #52534746178 passed; exact-main CI #52535919680 and Security #52535919698 passed. Current main Repository Verification/PostgreSQL race tests, PostgreSQL/browser integration, production container builds, Full Compose and applicable CodeQL passed in CI #52967168489 / Security #52967168501.
- Current main retains identical blobs to the reviewed #1171 main snapshot for the organization access implementation/tests and migration 024. The evidence includes same-tenant cross-organization read/list/write denial, own-organization positive access, invitation/revocation lifecycle, property delegation visibility, role changes, archive, tenant constraints, append-only audit and transactional outbox.
- This acceptance transaction sets only B2B-001 and B2B-002 `passes`, `verified_by` and appended `notes` in `feature_list.json`; all 95 records and every other feature's acceptance fields are preserved.
- B2B-003 and dependent B2B order/property attribution, reporting and consolidated billing remain unaccepted and gated by #57 (order tenant boundary/release QA), #10 (finance invariants) and #87 (canonical event adoption). No financial attribution or real-money behavior is inferred from the organization/property registry.


## 2026-12-31 — Finance feature acceptance (FIN-003, FIN-005–008)

- FIN-003's evidence note is corrected: the atomic verified webhook-to-operation application boundary merged through #373 / PR #461 at `dc57e9378b761d01817d91d8d353af0c5c5e8c31`; exact-head CI #46376319408, Security #46376319424 and Work Item Guard #46376319415 passed.
- FIN-005 escrow holds: PR #1001 / #1061 merged; exact-head CI/Security/Commit Identity passed (#51725934207/#51725934200/#51725934212 and #51733838409/#51733838410/#51733838388). Explicit policy/version snapshots, idempotency, unknown outcomes, approval-gated release, expiry and compensating reversals are covered. No live provider or real funds.
- FIN-006 payout/refund/chargeback case tracking: PR #628 merged; PR #699 settlement mappings and PR #691 cumulative exposure cap merged. Exact-head CI/Security/Guard passed (#46498452351/#46498452956/#46498452315; #46736724135/#46736724032/#46736723989; #46712748531/#46712748500/#46712748737). No provider submission or money movement.
- FIN-007 invoice/tax records: Finance-owned persistence and professional request/read contracts merged through #712/#720 and PR #726; operator issue/read/correction/export routes merged in PR #1132. Exact-head CI/Security/Guard passed (#46882192313/#46882192177/#46882192061 and #52182532104/#52182532078). Professional CRM integration #611 is closed. #503 remains the adopter-owned issuer/numbering/tax-policy release gate; missing policy fails closed.
- FIN-008 versioned commission/reward/penalty/coupon/credit rules: implementation merged through PRs #548/#571/#576/#624/#638 and explicit non-cash expiry PR #704. Exact-head CI #46828221785, Security #46828221776, Work Item Guard #46828221757 and Commit Identity #46828221803 passed. No defaults or real-money movement.
- The acceptance transaction changes only FIN-005–008 `passes`, `verified_by` and appended `notes` in `feature_list.json`; all 95 feature records and all other acceptance fields are preserved. FIN-003's corrected webhook evidence is documented here and in the Finance spec, but the already-accepted FIN-003 feature-ledger record remains unchanged because the current guard permits only unaccepted-to-accepted transitions. The exact acceptance branch is subject to its own required CI/Security/Work Item Guard and Auto Merge.


## 2026-12-31 — Canonical events and provider-supply analytics acceptance

- AN-001 canonical event schema/validator CI contract was accepted after PR #1050 merged at `8740698dee2793fab96dbd7601dbb0a691dc3f09`; exact-head CI #51448187831, Security #51448187766, Work Item Guard #51448179614 and Commit Identity #51448187796 passed.
- Provider lifecycle event production merged in PR #1054 at `09cada3a10c9a0f7ee7ff26fa9164729ae83b9b2`; exact-head CI #51675596111, Security #51675596239 and Commit Identity #51675596294 passed.
- AN-002 provider-supply snapshot/query merged in PR #1055 at `641148c7c913e48e10d564ff06e7e813baebf82e`; exact-head CI #51677836407, Security #51677836384 and Commit Identity #51678480736 passed. The query uses immutable event facts, tenant/generation scope, persisted market timezone and event-time policy 068; missing, untrusted, late or quarantined sources are never presented as zero.
- Canonical scheduled-order/cancellation producers (#877/#276), additive compatibility (#284), provider lifecycle (#1054), provider-supply query (#1055), and regional service-area event/projection children (#1058/#1059) are merged/closed. AN-001 and AN-002 are maintainer-accepted in `feature_list.json`.
- AN-003 replayable projections and warehouse export remains a separate unaccepted feature. #626 remains an adopter-owned activation gate for the opt-in B2B webhook worker; no production sink was contacted or activated.


## 2027-01-01 — CLIENT-001 customer mobile workflow acceptance

- Customer mobile foundation PR #889 merged at `5e98db43cc335cd2b346f4f5d296b2aa9794f40e`; its exact-head Flutter/repository/security checks and post-merge main CI #50007977278 / Security #50007977260 passed.
- Market-scoped geography selection (Issue #955 / PR #978) and saved-address CRUD/picker with order-composer integration (Issue #956 / PR #983) are merged. Their exact-head customer Flutter verification, Android debug APK, iOS Simulator builds, Repository Verification, CodeQL, Dependency Review, Work Item Guard and Commit Identity checks passed; the merge SHAs are `f1644932c3fab5c3e22f24bb5c66f2bc24bbfb0b` and `b9a7f3c51680eb033901363a8570df5bb84d69cf`.
- Native lifecycle integration Issue #1175 was completed by PR #1178, merged at `1a769b473b8fcfb572a4404cdcffbe5916a4c3e9` from exact head `3121a0c270018b156ce43918c67d1951d2479961`. Exact-head CI #52690047010 passed Android emulator and iOS Simulator lifecycle tests, Flutter customer verification, Repository Verification/Go race tests, PostgreSQL/browser and Full Compose checks, and Android/iOS builds. Security #52690047027, Work Item Guard #52690082972 and Commit Identity #52690082886 passed. Post-merge main CI #52693656880 and Security #52693656890 passed.
- The client uses server-issued market-scoped geography codes and opaque saved-address IDs. Raw address/coordinate data is excluded from offline payloads. Offline mutations use stable idempotency keys, server revalidation and explicit conflict handling; queued work is not represented as a confirmed order.
- IDENT-004 and ORDER-001 dependencies are accepted. Accessibility/loading/empty/expired-session/validation/network/conflict widget coverage is included through PR #916. Physical-device smoke testing is optional software-release validation, not a CLIENT-001 acceptance gate.
- This acceptance transaction sets only CLIENT-001 `passes`, `verified_by` and appended `notes` in `feature_list.json`; all other feature records and acceptance fields remain unchanged. No production API credentials or external provider activation is implied.


## 2027-01-01 — SUP-003, SUP-004 and AI-007 support acceptance

- SUP-003 approved tenant-scoped knowledge base: PR #1136 merged at `9351530c55228b1b041b1c13e43b670658b0d2c7` from exact head `fd6ef314a2a4bef14338eba605b3440c598ca21c`. Exact-head CI #52246946115 / Security #52246946143 and post-merge main CI #52247465059 / Security #52247464996 passed. Tenant/platform scope isolation, distinct author/reviewer/publisher grants, immutable published revisions, exact market/locale retrieval, provenance, append-only audit, atomic publication and concurrency/rollback tests passed.
- SUP-004 operator-approved escalation: PR #1141 merged at `2b330ec471d630f6d903f6567c76378ae11bf441` from exact head `6d4ead539b0a0f76ba358d9ac0438d0d24b3b10e`. Exact-head required checks, PostgreSQL/browser integration, Full Compose, production images, CodeQL, Work Item Guard, branch-name enforcement and Commit Identity passed; post-merge main CI #52265458695 / Security #52265458926 passed. The dedicated request grant and idempotent request endpoint create pending candidates with immutable reasons and transactional audit only; no case mutation, assignment, priority change or notification occurs before explicit approval.
- MSG-001, the additional SUP-004 dependency, was accepted through PR #1194: exact-head CI #52973312909 / Security #52973312886 and post-merge main CI #52973844991 / Security #52973845026 passed.
- AI-007 Support Copilot: PR #1145 merged at `d89f532df234589acc749ec9ab4c374787b2b5f3` from exact head `5f2fcf15050097a61c7f3944032064754738767d`. Exact-head and post-merge main required CI, PostgreSQL/browser integration, Full Compose, production images and Go/Python/JavaScript CodeQL passed. The service is advisory-only, validates exact published knowledge citations, redacts before optional inference, records metadata-only append-only audit and abstains on unsafe/unavailable paths. External inference is disabled unless exact data-processing policy, redactor and server-side provider configuration are explicitly supplied; there are no write/action tools.
- Dependencies: SUP-001/SUP-002, PLAT-001, PLAT-003, PLAT-004 and MSG-001 are accepted. SUP-003/SUP-004/AI-007 are now accepted; parent Issue #13 closes with PR #1200. No production provider credentials, external inference activation, autonomous escalation or case mutation is implied.
- This acceptance transaction changes only `passes`, `verified_by` and appended `notes` for AI-007, SUP-003 and SUP-004 in `feature_list.json`; all other feature records and acceptance fields remain unchanged.


---

## 2027-01-01 — MSG-004 per-order chat rate limits (#1210)

- Implemented atomic PostgreSQL fixed-window quotas for sends and history/SSE reads, scoped independently by tenant, order, identity and operation.
- Successful message writes and authorized reads consume quota in their existing transaction; idempotent send replays, authorization failures and rolled-back operations do not consume quota.
- Added explicit validated send/read count and window configuration. No rate-limit defaults are inferred; incomplete configuration disables order chat.
- HTTP returns stable 429 with Retry-After; an SSE poll that reaches its limit emits a rate-limited event and retry delay.
- Expired counters are reclaimed in bounded FOR UPDATE SKIP LOCKED batches. Retention cleanup remains #1211.
- PR #1212 is merged at `5b7fc9ecdedfaf77a7cec670920e53bba7470201`; exact-head required checks and post-merge `main` CI passed, including Go tests with race detection, PostgreSQL/Browser integration, Full Compose, production image build and CodeQL. Issue #1210 is closed. This child completion does not by itself mark MSG-004 accepted.


## 2027-01-01 — MSG-004 policy-bound order-chat retention cleanup (#1211)

- Implemented a bounded cleanup transaction that selects only rows with persisted `expires_at <= clock_timestamp()` and an explicitly configured `retention_policy_version` allowlist.
- Destructive cleanup sets the required transaction-local `app.order_chat_retention_cleanup=enabled` context and claims rows with `FOR UPDATE SKIP LOCKED`; concurrent workers cannot claim the same row.
- Added dry-run and one-shot modes, a disabled-by-default command, required explicit policy-version and batch-limit configuration, and no inferred retention duration.
- Added append-only `order_chat_retention_cleanup_runs` evidence with run ID, policy versions and bounded counts only; no message IDs, bodies or contact values. Deletion and run evidence commit atomically.
- Added Docker image and opt-in Compose profiles; default profile is disabled and defaults to dry-run. Audit and metadata-only outbox rows remain untouched.
- PR #1213 merged at `d1b24309a6518429817102ddde67876f25200a2f`; Issue #1211 is closed. Exact-head required checks and post-merge main CI passed: PostgreSQL expiry/policy/batch/concurrency/retry/deletion-guard/evidence-preservation tests, command fail-closed tests, Go race tests, PostgreSQL/Browser E2E, Full Compose, production image build and CodeQL. The cleanup command remains disabled by default and does not infer a retention duration.


## 2027-01-01 — MSG-004 Support rate-limit isolation regression (#1214)

- PR #1215 merged to protected `main` at `64dcf1310b8c38c8c0666b0a8c4af43fb76d38e0`; Issue #1214 is closed completed.
- The test-only regression configures a one-read Support quota, verifies the second Support history read returns the typed rate-limit result with bounded Retry-After, and confirms Customer and Professional identities can independently read the same tenant/order.
- After Support grant revocation, history and send must return `ErrChatForbidden` before quota evaluation. Persisted counters remain exactly one for Support, Customer and Professional.
- Exact-head CI #53131797357 / Security #53131797450 passed. Post-merge main CI #53132204825 / Security #53132204789 passed. GitHub automatically deleted `work/issue-1214-execution`.
- This remains test-only: no production code, migration, route, OpenAPI contract or feature acceptance field changed. MSG-004 remains unaccepted.


## 2027-01-01 — B2B-004A maintenance contract management (#292) — implementation in progress

- Post-merge main for the preceding trust/relay slice is verified at `0eaa2caa15159978ca640e2992c990ae2b78006c`; all post-merge CI/Security checks passed. Issue #322 remains open for real provider and adopter-approved policy prerequisites.
- Allocated the next shared migration slot through coordinator #232: migration `105_maintenance_contracts.sql`, runner registration, OpenAPI contract and B2B specification. Branch `work/issue-292-execution`, base `main` at the verified SHA above.
- Added tenant/organization-scoped contract, immutable revision, property snapshot, approval, audit and idempotency-command tables with deferred version/property guards and append-only history triggers.
- Implemented the first service/store and HTTP API slice. Owners/admins are the only mutation roles; managers are read-only; active tenant and organization memberships are revalidated on every request.
- Terms are explicit: service scope, frequency, entitlements, limits, approval requirements, fixed or published-package-version price basis, cancellation clause and renewal clause. No legal, tax, pricing, renewal or approval defaults are inferred. Package-based pricing snapshots the immutable published package version.
- No recurring order scheduling, payment capture, invoicing or ledger posting is part of this slice. CI and PostgreSQL contract tests remain pending before PR completion or feature acceptance.
