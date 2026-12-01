# Support team registry and escalation resolution

## Permission boundary

Support teams are tenant-owned operational targets, not roles. A support agent receives no team-management authority by default. Team mutations require an active support-agent identity with the explicit, separately granted `support:team:manage` action. The action is provisioned through the operator permission manager; it is not implied by `support:case:read`, escalation management or escalation approval.

The team manager cannot add or remove their own membership. This prevents a manager from placing themselves into an escalation assignment pool or silently removing themselves from one. A different authorized manager must perform those changes.

## Lifecycle and history

- Team names are unique case-insensitively within a tenant while active.
- Teams move from active to archived once. Archived teams cannot be renamed, receive new members or receive new escalation approvals.
- Every team mutation increments its version.
- Membership additions create new immutable membership rows. Removal is a one-way timestamped transition; re-adding the same identity creates a new row.
- A membership must reference an existing support agent in the same tenant. Inactive agents cannot be added.
- If a support agent is later deactivated or loses its support-role membership, the historical team membership row is retained; approval-time resolution excludes that identity until eligibility is restored.
- Team, membership and append-only team-event rows are retained; there is no delete or truncate path.
- Create, rename, archive, add and remove require a bounded non-empty reason and append before/after audit state in the same transaction.

## Approval-time team target resolution

Candidate generation records the tenant-scoped team ID, but does not freeze its membership. Approval re-reads the current team, memberships and support-agent rows in one transaction:

1. Lock the candidate and support case and verify the candidate's captured case version/status/priority.
2. Lock the active team row.
3. Lock current non-removed membership rows and the corresponding support-agent rows.
4. Fail closed if the team is archived/missing, has no active members, contains a cross-tenant or ambiguous membership, or any current member is inactive/missing.
5. Sort the current active member set by identity ID. Select one assignee deterministically using SHA-256(case ID) modulo the sorted member count.
6. Assign the case and persist the team version, full membership-ID/identity-ID snapshot, selected membership, selected identity and algorithm identifier on the immutable escalation candidate and approval audit in the same transaction.

This means membership changes between candidate creation and approval are honored: additions/removals before approval are reflected in the snapshot. Team mutation and approval serialize on the team row, so no membership change can slip between resolution and assignment. After approval, the case remains assigned to the selected individual; later team changes do not silently reassign an already approved case.

The selection algorithm is deterministic and auditable, not a workload-balancing scheduler. A future load-aware/round-robin strategy requires a separately versioned policy decision; do not silently change this algorithm.

## HTTP surface

All endpoints require an authenticated active support membership and the explicit support:team:manage action. Cookie-authenticated mutations also require the standard CSRF token.

- GET /v1/support/teams
- POST /v1/support/teams
- PATCH /v1/support/teams/{team_id}
- POST /v1/support/teams/{team_id}/archive
- GET /v1/support/teams/{team_id}/members
- POST /v1/support/teams/{team_id}/members
- POST /v1/support/teams/{team_id}/members/{identity_id}/remove

Migration 050 owns the support-team registry, membership history, audit events, support:team:manage grant action and approval-time resolution provenance. No default team, membership or team-manager grant is seeded.
