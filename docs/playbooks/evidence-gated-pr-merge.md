# Evidence-gated pull request review and merge

## Authority

The repository does not require a second human reviewer or a QA operator by default. An implementer who is authorized to act for the project maintainer may inspect the complete PR diff and merge that PR after every applicable gate passes.

GitHub does not allow a pull-request author to submit a formal approval of their own PR. Do not simulate, forge, or work around such an approval. The current `main` ruleset requires zero approving reviews, so an author approval is neither possible nor necessary. Self-review means a documented technical review by the implementer, not a GitHub APPROVE review event.

## Mandatory merge gates

Before merging, the implementer must verify all of the following against the exact current PR head and current base:

1. All required CI, security, dependency, CodeQL and repository guard checks are successful.
2. Required review threads are resolved; every actionable finding is fixed or explicitly documented as non-blocking with rationale.
3. The PR is not draft, the diff is within the linked issue scope, and the base branch has not introduced unreviewed conflicts.
4. The implementer has reviewed the full diff, tests, authorization boundaries, failure/retry/concurrency behavior, privacy/security impact, migrations/rollback and documentation.
5. The selected merge method is allowed by the active ruleset. Never force-push, bypass a ruleset, dismiss a required check, or merge a stale head.
6. The PR description records exact test commands, outcomes, CI run links, limitations and any skipped checks. A skipped check is not a pass.

The `merge-method-guard` workflow independently inspects every PR commit's author, committer, parent count and message whenever the PR is opened, synchronized, reopened, edited, or its Auto-merge setting is enabled/disabled. It fails closed when commit inventory or metadata cannot be read. If an active Auto-merge request uses `squash` while a bot-authored or bot-committed base-branch synchronization merge commit is present, disable that Auto-merge request and select the history-preserving `merge` method. Ordinary PRs and compatible `merge`/`rebase` settings remain unrestricted. The `merge-method-guard` context is required by the active `protect main` ruleset; Gateway GH-014 request #19661 added it and verified the complete ruleset read-back.

If a check becomes stale or the head changes, re-run/re-check the affected gates before merging.

## Merge method and generated attribution

Inspect every PR commit's author, committer, parent list and message before selecting the merge method. The `allow-automation-commits` exception is narrow: it permits only a genuine GitHub App update-branch merge commit that satisfies `COMMIT_IDENTITY.md`; it never permits a bot/AI co-author trailer.

When a PR contains that permitted bot-authored update-branch merge commit, do **not** use GitHub's squash merge. GitHub may synthesize a `Co-authored-by` trailer for the bot in the generated squash commit even when no individual PR commit message contains that trailer. Prefer the allowed merge-commit method so the verified update-branch commit remains a distinct commit and the generated merge commit uses GitHub's `web-flow` identity. Re-check the final main commit's author, committer and complete message after merge.

If the only available merge method would generate a prohibited bot/AI co-author trailer, do not merge until an authorized history-preserving path is available. Never rewrite an already merged main commit to remove generated attribution; record the deviation and track a forward-looking correction instead.

## Risk-based additional evidence

Use additional automated evidence proportional to risk; do not substitute a different person's identity for evidence:

- Financial, ledger, payout/refund, authorization, tenant-isolation, privacy/evidence, security, migration and concurrency changes require targeted negative-path, race/failure-injection, replay/idempotency and recovery tests as applicable.
- AI changes affecting consequential workflows require deterministic policy enforcement and versioned adversarial evaluation. AI remains advisory where the product policy says so.
- Production deployment, real provider activation, legal/regulatory decisions and external consumer compatibility require the actual adopter/provider/legal/consumer evidence. A second repository reviewer cannot manufacture or waive that evidence.
- If a requirement is genuinely underspecified in a security, financial, legal or destructive-migration decision, use the stop conditions in `AGENTS.md`. Ordinary engineering uncertainty and fixable CI failures are not reasons to wait for a human reviewer.

## Feature acceptance is separate

A merged PR is not, by itself, feature acceptance. The authorized maintainer records feature acceptance only after reviewing the implementation, relevant automated tests/evaluations, exact-head required checks, operational evidence where applicable, known limitations and the feature's acceptance criteria. The maintainer may be the implementation author. Never set `passes: true` or `verified_by` merely because a PR merged or CI is green.

## Audit record

For each merge, retain the PR URL, issue, merge commit SHA, exact head SHA, required workflow run URLs, test commands/results, self-review summary, unresolved limitations and the reason any optional check was skipped.