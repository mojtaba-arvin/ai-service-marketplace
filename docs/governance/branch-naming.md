# Consumer branch naming policy

This policy is specific to ai-service-marketplace. It is consumed by scripts/branch_name_policy.py together with scripts/validate_branch_name.py. The Bootstrap default no-slug pattern is not the consumer policy.

## New issue-backed execution

Use the repository branch-lifecycle contract exactly:

- Primary execution ref: work/issue-N-execution
- Recovery ref: work/issue-N-recovery-K, only when the primary ref is demonstrably unrecoverable and the recovery is recorded against the same issue.

The issue number is the stable identity. Do not add title, agent, date, session or task slugs to ordinary execution refs.

Before creating a ref, the implementation Issue must reserve the exact `Branch: work/issue-N-execution` and `Base: main` values. Recovery reservations must use the exact unused `work/issue-N-recovery-K` value on the same Issue and include evidence that the primary ref is unrecoverable. The Issue title's Conventional Commit type is not encoded in the ordinary execution ref.

## Dependabot-generated maintenance refs

Dependabot uses generated refs such as `dependabot/go_modules/apps/api/golang.org/x/text-0.39.0`. These refs are not valid human execution branches and are not accepted by the local syntax validator. The read-only GitHub branch detector has one narrow automation exception: it accepts this safe path shape only when the pull-request author or branch-create event sender is exactly `dependabot[bot]`; create events also require exact ref/SHA read-back. A human or unrelated bot cannot claim the exception. Commit authorship remains separately gated by the existing `allow-automation-commits` label and the commit-identity allowlist.

## Feature acceptance documentation refs

Use `docs/issue-N-acceptance` only for a feature-inventory acceptance update after the implementation PR is merged and exact-main validation evidence exists. The branch must be linked to the parent issue and limited to `feature_list.json` plus the corresponding progress, roadmap and specification evidence. Work Item Guard remains mandatory; this pattern does not authorize application-code or migration changes and does not permit general-purpose documentation branches.

## Generated Bootstrap transaction refs

The Bootstrap template/adoption workflows create source-addressed branches. Accept only these exact generated shapes:

- chore/issue-N-bootstrap-update-SOURCE_SHA12
- chore/issue-N-template-update-SOURCE_SHA12
- feat/issue-N-bootstrap-adoption-SOURCE_SHA12

SOURCE_SHA12 is exactly the first 12 lowercase hexadecimal characters of the source commit. These patterns permit naming only; they do not authorize protected-path changes. The Work Item Guard and the repository's trusted authorization helpers remain the sole protected-path gate.

## Reserved guard-bootstrap ref

The exact ref `ci/issue-581-maintainer-authorized-workflow-change-path` is reserved for the one-time trusted-base Work Item Guard bootstrap described by Issue #581. It is not a general branch type and must not be reused for ordinary work.

## Existing legacy refs

The following historical refs remain accepted only until their linked PRs are merged, closed or otherwise retired. Do not create new refs using their legacy suffix forms:

- chore/issue-962-template-update-0-2-23
- docs/issue-1019-accept-price-004

Do not create new refs using these legacy suffix forms.

## Validation boundary

Validate a proposed ref locally with:

```sh
python3 scripts/validate_branch_name.py work/issue-123-execution
```

The same executable validator is resolved by the host pre-tool hook and the read-only create/PR detector. The detector validates the actual PR head ref after branch creation; it does not prevent arbitrary ref creation at the GitHub API boundary.

The local validator checks syntax only. Issue linkage, source provenance, protected paths, owner authorization, merge policy and branch deletion are validated separately. An accepted branch name never grants write authority or bypasses Gateway GH-005 for deletion.
