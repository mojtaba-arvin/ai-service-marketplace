# Tenant membership lifecycle contract

**Status:** design contract for Issue #639. This document does not claim that membership administration is implemented or accepted.

## Ownership and security boundary

The identity_memberships relation remains the authoritative tenant-scoped identity-to-role relation. A membership is not a global role, and organization/property membership never grants an identity role. The authenticated principal supplies an identity; the server resolves the tenant and role from persisted membership state.

Membership administration is a separate capability from ordinary operator membership. An active same-tenant operator must hold an explicit identity:membership:manage grant for the requested operation. The operator role alone is insufficient. Grant/revoke of that management capability remains governed by the existing scoped operator-permission administration boundary; no self-grant is permitted.

The request body must not choose the acting identity, tenant, or acting role. A target identity must already exist as a verified phone identity. The target tenant is selected only as a context and must be independently authorized by the persisted management grant.

## Membership state model

Keep one durable row per (identity_id, tenant_id, role) so existing composite foreign-key references remain stable. Do not delete membership rows or mutate their identity, tenant, or role columns.

Add a bounded lifecycle state:
- active: eligible for role resolution and authorization.
- suspended: temporarily ineligible; may be reactivated by an authorized manager.
- revoked: ineligible; a later explicit grant may reactivate the same durable row, with a new immutable audit event.

A role change is one transaction: deactivate the old role row and activate (or create) the target role row. It is not an in-place role-column update. Existing references to the old role remain historically attributable. A re-grant of an existing role reuses its durable row and increments its version.

Each row has a monotonically increasing version and lifecycle timestamps/actor references. Every mutation uses an expected version to reject stale administrative forms and concurrent updates.

## Authorized actions

The initial action vocabulary is closed:
- grant: activate an existing inactive membership or create a new membership.
- suspend: make an active membership ineligible without deleting it.
- reactivate: restore a suspended membership after revalidation.
- revoke: make a membership permanently ineligible until a later explicit grant.
- change_role: atomically deactivate one role and activate another role for the same identity and tenant.

All actions require a bounded non-empty reason. Unknown action names, implicit grants from login, client-selected roles without policy validation, cross-tenant targets, and wildcard authority fail closed.

The first implementation should not let a tenant manager grant or change a target to operator unless a separately approved platform bootstrap/owner policy explicitly authorizes that transition. Do not infer an owner/admin hierarchy that is absent from the current product model.

## Locking and immediate revocation

Protected operations must re-read and lock the exact active membership in the same PostgreSQL transaction as the protected mutation. Authorization checks outside the transaction or role values cached in an HTTP/session object are insufficient.

Membership administration locks the target membership row FOR UPDATE; protected operations lock the same row FOR SHARE. This creates a serialization point: an operation that wins the lock may finish before revocation; once revocation commits, later operations must fail. Do not claim that an already-committed operation is rolled back by a later revocation.

For grant/change-role/revoke sequences, serialize tenant-level operator-membership transitions using a transaction-scoped advisory lock derived from the tenant ID, then count active operators. Do not suspend or revoke the last active operator through the normal tenant manager path. If recovery from a tenant with no active operator is needed, it must be a separate explicit platform-owner recovery procedure, not a public self-service endpoint.

Session tokens remain identity/session credentials, not membership snapshots. Revoking one tenant-role membership must not revoke unrelated memberships or sessions for other tenants. Every protected operation must nevertheless revalidate its required membership at its authoritative boundary. Device revocation and session revocation remain separate identity lifecycle operations.

## Immutable audit

Add a separate append-only identity_membership_events table. Each event records:
- stable event and membership IDs;
- tenant, target identity, and actor identity;
- closed action name and bounded reason;
- before/after state and version;
- database timestamp.

Insert the audit event in the same transaction as the membership mutation. A failed audit insert rolls back the membership change. PostgreSQL must reject UPDATE, DELETE and TRUNCATE of audit rows. Do not put phone numbers, OTPs, access/refresh tokens, request bodies, or unrelated profile data in audit records.

## Shared integration ownership

Issue #232 owns migration numbering, migration-runner registration, shared route registration, OpenAPI and shared contract wiring. Issue #639 owns membership lifecycle semantics, authorization, persistence behavior and PostgreSQL evidence. Do not allocate a migration number or modify the migration runner/OpenAPI/central HTTP router from this documentation branch.

Before shared integration begins, #232 must assign the exact migration and shared file ownership. The integration must audit every current read of identity_memberships, not only Store.ResolveActor and ListIdentityRoles; all authorization-sensitive queries must exclude suspended/revoked rows. Organization/property foreign keys and historical audit attribution must continue to work.

## Required verification

- Grant, suspend, reactivate, revoke and role-change success paths.
- Stale expected-version rejection and same-key/idempotent administrative retry behavior.
- Cross-tenant, nonexistent target, inactive manager, missing grant, self-escalation and forbidden operator-grant negatives.
- Last-active-operator protection under concurrent revoke/suspend requests.
- Revocation race against a protected order/support/finance operation using the same membership row lock.
- Audit insert rollback, append-only trigger enforcement, and before/after/version correctness.
- Session/device behavior across multiple tenants and roles.
- Full migration-runner, PostgreSQL integration, API contract, CI, Security and Work Item Guard checks at the exact PR head.

No feature_list.json acceptance field may be changed by this work. A merged design document or implementation PR is not feature acceptance.
