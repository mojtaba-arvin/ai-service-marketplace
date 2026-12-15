# Branch Lifecycle — repository customization

This repository uses a stricter target-local branch contract than the generic Bootstrap-managed Branch Lifecycle Skill.

## Authoritative branch selection

1. Read `docs/AGENTS.md` and the complete GitHub Issue before creating or changing a branch.
2. Use the exact `Branch:` and `Base:` values reserved in that Issue. The branch must be `<type>/issue-<number>-<slug>` and the base is `main`.
3. The Issue creator/supervisor owns the branch name. Do not invent, rename, substitute or stack a worker branch.
4. Do not create new `work/*` or `agent/*` branches. They are legacy-only. The generic Skill's `work/issue-N-execution` example does not apply here and must never override the Issue contract.
5. Parent/epic Issues are tracking-only; each implementation child Issue owns exactly one reserved branch.

## Lifecycle disposition

- Inspect live refs, PRs, issue links, ahead/behind state, unique commits and unique tree content before disposition.
- Preserve active, externally gated or explicitly reserved branches; do not treat an evidence gap as permission to delete.
- Convert useful unique work into a normal PR against protected `main`; update only through authorized GitHub operations and merge only after exact-head checks and review-thread resolution.
- Delete a superseded or obsolete branch only after its useful content is merged or deliberately discarded with explicit user authorization and exact-SHA evidence.
- Do not archive or create provenance branches by default. Keep or delete: changes are either used or no longer useful.
- Use the repository's authorized GitHub Gateway path for privileged branch deletion. Never push directly to `main`, force-push, or weaken branch protections.

## Conflict handling

If the Issue lacks exact Branch/Base values, the branch conflicts with another Issue, or a generic Skill instruction disagrees with `docs/AGENTS.md`, stop before writing and reconcile the Issue or target-local policy. Stronger repository governance always wins; this extension does not weaken the canonical Skill's authorization, evidence or safety requirements.
