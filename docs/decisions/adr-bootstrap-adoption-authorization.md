# ADR: Maintainer-authorized Bootstrap adoption

- Status: Accepted design; implementation is gated by a separately authorized protected-policy change
- Date: 2026-12-09
- Tracking issue: [#764](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/764)

## Context

The repository's Work Item Guard protects every path under `.github/` and `tests/spec/`, as well as:

- `scripts/work_item_guard.py`
- `scripts/work_item_guard_authorization.py`

This is intentional: ordinary feature branches must not change CI, repository governance, policy tests, or the code that decides whether those changes are permitted. The current path exceptions are bound to specific historical branches (and, in one case, a specific PR number). They are not a reusable authorization mechanism.

Bootstrap adoption necessarily adds selected governance and workflow files under `.github/`. Treating those files as ordinary changes would be rejected. Broadly exempting `.github/`, allowing an adoption branch to self-authorize, or adding a generic exception to the branch guard would undermine the existing boundary.

## Decision

Preserve the general protected-path policy. Introduce a dedicated Bootstrap Adoption authorization path only through a separately authorized change to trusted policy.

The adoption path must be **narrower than a general protected-path exception** and must fail closed.

### Authorization contract

An adoption PR is eligible only when all of the following are true:

1. It targets the repository's canonical `main` branch and comes from the same repository.
2. It references one dedicated, open adoption issue and declares the adoption intent in a machine-checkable way.
3. Its complete changed-path set is a subset of a versioned, exact-path allowlist derived from the pinned Bootstrap manifest plus the explicitly approved Gateway integration files.
4. The authorization is granted by a current repository Admin/Maintainer, verified through GitHub's API. The PR author, branch contents, PR body, or a label added by an untrusted actor cannot authorize the change.
5. The authorization evidence is auditable in GitHub and bound to the exact PR number, base SHA, head SHA, issue number, and normalized changed-path set.
6. Any head update, base change, path-set change, removal of authorization, loss of the actor's required permission, or API uncertainty invalidates authorization and requires fresh verification.

The workflow must load policy code from the trusted base revision, not from the PR head. Authorization checks must run on `pull_request_target` with read-only permissions and must never execute PR-controlled code or scripts.

### Explicitly forbidden paths

The adoption authorization must never permit changes to:

- `scripts/work_item_guard.py`
- `scripts/work_item_guard_authorization.py`
- `tests/spec/**`
- the adoption authorization implementation, its trusted workflow, or its allowlist definition

Changes to those policy roots require their own independently authorized protected-policy process. Bootstrap adoption must not bootstrap its own authority.

### Preview and content integrity

Before an adoption PR is opened:

- Pin the source repository and commit SHA.
- Select only manifest entries explicitly owned by the Bootstrap-managed owner class.
- Exclude source-template initialization and privileged bootstrap-authoring files unless separately approved by a distinct policy decision.
- Detect exact path collisions and file/directory ancestor conflicts against the target tree.
- Verify every selected source file against the pinned manifest using an independent, standard SHA-256 implementation; do not trust a Preview implementation's own digest report as its sole validator.
- Preserve existing target files such as `AGENTS.md` by applying a documented append/merge operation rather than replacing them.
- Keep Gateway integration files separately enumerated and validated.

### Failure behavior

The guard must reject or return an explicit indeterminate failure for missing issue linkage, unknown paths, malformed metadata, stale approval, changed SHAs, insufficient permissions, pagination/API errors, digest mismatch, collision, or any unrecognized state. It must not silently fall back to ordinary branch exceptions.

## Consequences

- Ordinary feature branches remain unable to change protected paths.
- Bootstrap adoption remains blocked until the trusted authorization path itself is safely introduced.
- No trusted actor is added by default and no repository branch-protection rule is weakened.
- Adoption becomes repeatable and auditable without maintaining a growing list of one-off branch exceptions.
- The initial adoption Preview can be reused only after revalidating the pinned source commit and current target base.

## Alternatives rejected

| Alternative | Reason rejected |
|---|---|
| Remove `.github/` from protected prefixes | Broadly exposes workflows and governance to ordinary branches. |
| Add a wildcard exception for Bootstrap branches | Branch names are not authorization and can be self-selected. |
| Reuse a historical branch/PR exception | Those exceptions are intentionally one-off and bound to old identifiers. |
| Add the adoption files to the trusted actor list | Expands standing authority rather than authorizing one exact change. |
| Let the adoption PR modify the guard and its authorization code | Self-authorizing policy change; violates separation of duties. |
| Trust Preview's own digest output | Does not independently validate the implementation producing the output. |

## Rollout sequence

1. Merge this decision record without touching protected paths.
2. Implement the authorization mechanism through a separately authorized protected-policy change, with adversarial tests.
3. Validate that ordinary protected-path denials still work and the dedicated authorization is limited to the exact adoption file set.
4. Re-run Preview against the pinned Bootstrap source and current target main; independently verify all content and collisions.
5. Open the adoption PR and merge only after all exact-head required checks pass.
