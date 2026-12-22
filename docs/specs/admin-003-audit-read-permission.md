# ADMIN-003 prerequisite — explicit operator audit-read permission

## Purpose

ADMIN-003 needs a read-only permission dedicated to unified operational audit
search. The existing permission-manager grant controls grant/revoke/list of
operator permissions; it must not double as permission to inspect operational
audit data. Likewise, case-read, analytics-read and operator membership are not
substitutes for an audit-read grant.

This contract adds only the exact action key `operator:audit:read` to the
existing ADMIN-001 persisted grant vocabulary. It does not implement audit
search or create a new audit source.

## Authorization semantics

- A grant is bound to the exact `(identity_id, tenant_id, action)` tuple.
- The actor must have an active operator membership in the same tenant and an
  active explicit `operator:audit:read` grant for that tenant.
- Tenant identity is derived from the authenticated server-side Actor. Request
  input cannot choose or widen the tenant, actor or permission.
- The existing `operator:permissions:manage` grant remains the authority to
  grant/revoke this new action. Grant/revoke remains same-tenant, reasoned,
  audited and non-self-service.
- A platform-tenant grant is required to search platform-owned/global audit
  events. A tenant grant authorizes only that tenant's audit scope. Market
  filters further narrow an already authorized tenant scope; they never widen
  it.
- This is read-only. It grants no mutation, export, permission-management,
  evidence-retrieval or financial authority.

## Persistence and audit

Add the action to the existing database allowlists using forward-only
migration 041 (`041_operator_audit_read_grant.sql`). Do not rewrite migrations 031/032 or existing audit rows. Preserve
the composite grant-to-audit tuple integrity, immutable permission events,
one-way revocation and database rejection of UPDATE/DELETE/TRUNCATE on audit.

Grant and revoke events continue to record the exact action, identity, tenant,
actor, reason and before/after state in the existing append-only permission
audit. Missing, revoked, malformed and cross-tenant grants deny by default.

## Implementation boundary

The action constant and grant allowlist are updated in the authorization-owned
module. Pure `Authorize` remains deny-by-default for operators; all protected
audit reads must call `authorizeOperatorTx` in the same transaction as the
bounded query. Do not introduce a role-only or route-only fallback.

The ADMIN-003 feature implementation remains owned by #315 and must not edit
the grant schema. This prerequisite must merge first.

## Verification

PostgreSQL tests cover explicit grant, revoke, no grant, wrong tenant,
non-operator, self-grant denial, audit tuple provenance and immutable audit.
The ADMIN-003 query layer must separately test bounded filters, pagination,
redaction and tenant/market isolation. Neither this permission addition nor
its CI changes feature acceptance flags.
