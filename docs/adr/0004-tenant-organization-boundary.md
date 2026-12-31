# ADR 0004: Keep Tenant and Organization as Separate Concepts

- Status: Accepted
- Date: 2026-11-22

## Context

The platform needs strict data isolation for customers, professionals, operators and support agents, while future B2B workflows may let one organization manage several properties, members or service locations. Treating an organization as the security tenant would incorrectly assume a one-to-one relationship and could either fragment legitimate organizations or broaden access across unrelated data.

## Decision

- A **tenant** is a security and data-isolation boundary. Every authenticated operation resolves an explicit identity + tenant + role membership.
- An **organization** is a business grouping inside a tenant-scoped authorization model. It is not an authorization bypass and does not automatically grant access to every record in the tenant.
- Organization memberships and property delegations are explicit, role-scoped, revocable and auditable.
- Orders, support cases, evidence and financial records retain their tenant ownership independently of organization membership.
- Consolidated billing is a read model over immutable ledger postings; it is not a mutable organization balance.
- Cross-tenant organization/property references must be rejected by database constraints and service authorization.

## Consequences

- B2B membership and property models require explicit authorization and revocation semantics.
- A user may belong to multiple organizations, and an organization may relate to multiple properties without changing the tenant boundary.
- Analytics and finance must preserve tenant attribution even when aggregating organization views.
- Migration `024_organizations_properties.sql` and the tenant-scoped organization/property API implement organization reads/writes, invitation acceptance, role changes, revocation, organization/property update and archive, and property delegation management. The authenticated invitation inbox exposes only pending invitations for the current identity and selected tenant. These operations do not make the organization a tenant or grant implicit access to tenant records.
- Membership and lifecycle mutations serialize on the organization row; final-owner protection, property-delegation revocation, append-only audit and transactional outbox behavior are enforced in service/database transactions.
- Organization and property archival are soft, non-destructive operations. Organization archive is owner-only and terminal in the API; it archives child properties and revokes all memberships/delegations. Property archive is available to owner/admin/manager and revokes that property's delegations. Historical organization/property rows and downstream order/ledger records are retained.
- Property delegation targets must be active member/viewer organization memberships. Owners/admins may grant manager/viewer and change either delegation role; organization managers may grant/revoke viewer only. Delegation roles currently control property visibility, not property-write or organization-management authority. When an organization role crosses into or out of the member/viewer eligibility set, active property delegations are revoked atomically; member<->viewer changes preserve grants, and demotion never reactivates a revoked grant.
- The order and financial attribution design is specified in [ADR 0006](0006-b2b-order-finance-attribution.md). It is deliberately not implemented until order tenant ownership, finance invariants and canonical event adoption are verified through automated tests and maintainer review.
- B2B-001 and B2B-002 are maintainer-accepted after the same-tenant cross-organization regression and exact-main PostgreSQL evidence recorded in Issue #17 / the Issue #88 QA record. B2B-003 and order/finance attribution remain gated by ADR 0006 and #57/#10/#87; this foundation does not enable billing or money movement.

## Alternatives considered

- Organization equals tenant: rejected because business grouping and security isolation are different concerns.
- Global organization membership across tenants: rejected because it creates implicit cross-tenant access.
- Store organization IDs on every record before B2B scope is defined: rejected; use the staged, tenant-preserving attribution contract in ADR 0006.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.
