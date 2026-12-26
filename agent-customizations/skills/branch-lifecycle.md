# Branch Lifecycle — repository customization

This repository uses a stricter target-local branch contract than the generic Bootstrap-managed Branch Lifecycle Skill.

## Authoritative branch selection

1. Read `docs/AGENTS.md`, `docs/governance/branch-naming.md`, and the complete GitHub Issue before creating or changing a branch.
2. Use the exact `Branch:` and `Base:` values reserved in that Issue. Ordinary execution uses `work/issue-N-execution`; recovery uses `work/issue-N-recovery-K` only when the primary ref is demonstrably unrecoverable. The base is `main`.
3. The Issue creator/supervisor owns the branch reservation. Do not invent, rename, substitute or stack a worker branch.
4. The Issue title's Conventional Commit type is not copied into the stable execution ref. Bootstrap-generated source-addressed refs, the exact reserved governance ref, and named legacy refs are separate, narrow exceptions; see `docs/governance/branch-naming.md`.
5. The executable consumer validator in `scripts/validate_branch_name.py` is the syntax source of truth. Do not create a new branch unless both the Issue reservation and that validator agree.
6. Parent/epic Issues are tracking-only; each implementation child Issue owns exactly one reserved Branch/Base pair.

## Lifecycle disposition

- Inspect live refs, PRs, issue links, ahead/behind state, unique commits and unique tree content before disposition.
- Preserve active, externally gated or explicitly reserved branches; do not treat an evidence gap as permission to delete.
- Convert useful unique work into a normal PR against protected `main`; update only through authorized GitHub operations and merge only after exact-head checks and review-thread resolution.
- Delete a superseded or obsolete branch only after its useful content is merged or deliberately discarded with explicit user authorization and exact-SHA evidence.
- Do not archive or create provenance branches by default. Keep or delete: changes are either used or no longer useful.
- Use the repository's authorized GitHub Gateway path for privileged branch deletion. Never push directly to `main`, force-push, or weaken branch protections.

## Conflict handling

If the Issue lacks exact Branch/Base values, the branch conflicts with another Issue, or a generic Skill instruction disagrees with `docs/AGENTS.md`, stop before writing and reconcile the Issue or target-local policy. Stronger repository governance always wins; this extension does not weaken the canonical Skill's authorization, evidence or safety requirements.
