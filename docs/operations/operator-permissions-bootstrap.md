# One-time operator permission bootstrap

ADMIN-001 deliberately separates an operator's eligibility membership from the actions that identity may perform. Existing operator memberships receive **no implicit grants**.

This command is a deployment-time trust-root operation, not an HTTP endpoint and not part of OTP login. Run it only after all repository migrations are applied (including 036 when provisioning evidence lifecycle management), after verifying the target identity out of band, and using a privileged deployment database credential. The bootstrap marker is unique per tenant; a second run for the same tenant is rejected even if the requested manifest is identical.

Build/run from the repository root:

```sh
cd apps/api
DATABASE_URL='postgres://…' \
BOOTSTRAP_TENANT_ID='market-om' \
BOOTSTRAP_OPERATOR_IDENTITY_ID='verified-phone-identity-id' \
BOOTSTRAP_OPERATOR_ACTIONS='order:read,order:assign,provider:verify' \
BOOTSTRAP_REASON='Initial least-privilege operator grant approved by deployment owner' \
go run ./cmd/operator-permissions-bootstrap
```

The production API image also packages this command at `/app/operator-permissions-bootstrap`. Run that binary as a one-off deployment task with the environment above and the privileged deployment database credential; do not add it to API, worker, or OTP startup.

The identity must already have an `operator` row in `identity_memberships` for exactly the supplied tenant. Actions are allowlisted, sorted for a stable manifest hash, and granted in one serializable transaction with a `system_bootstrap` audit event for every grant. `incident:review` grants reviewer access only; `incident:evidence:manage` is a separate, higher-impact permission for setting or clearing evidence retention and legal hold. Do not grant it to ordinary reviewers or Support operators. A failed transaction leaves no marker or partial grants.

Start with the smallest action set needed by the initial operator. Do not include `operator:permissions:manage` unless a separately approved permission administrator is intentionally being provisioned. Do not include `incident:evidence:manage` unless a separately approved evidence lifecycle manager is intentionally being provisioned. Never run this command from a web request, OTP flow, CI job, or with a developer's routine application credential.

This command only provisions grants. Runtime enforcement at every operator Store boundary and the human grant/revoke workflow are separate ADMIN-001 implementation gates; do not treat this bootstrap foundation as completion of ADMIN-001.

## Bootstrap the first support permission manager

Support-agent action grants have a separate, default-deny table. No existing support agent receives an implicit action grant. The first operator allowed to administer support-agent grants must be deliberately provisioned with the existing operator:permissions:manage action in the tenant's one-time bootstrap manifest.

For a tenant that has not yet been bootstrapped, include the manager action in the initial least-privilege manifest (combine it with any other explicitly approved operator actions in the same one-time run):

```sh
cd apps/api
DATABASE_URL='postgres://…' \
BOOTSTRAP_TENANT_ID='market-om' \
BOOTSTRAP_OPERATOR_IDENTITY_ID='verified-existing-operator-identity-id' \
BOOTSTRAP_OPERATOR_ACTIONS='operator:permissions:manage' \
BOOTSTRAP_REASON='Initial support permission manager approved by deployment owner' \
go run ./cmd/operator-permissions-bootstrap
```

The target must already have an operator membership in the exact tenant. Verify the identity out of band and use the privileged deployment database credential in a one-off deployment task; never run bootstrap from HTTP, OTP login, CI or routine application startup. The bootstrap marker is one-time per tenant, so include this action during the initial manifest rather than expecting to rerun the command later.

After bootstrap, use the authenticated operator endpoints:
- GET /v1/operator/support-agent-permissions to list grant history.
- POST /v1/operator/support-agent-permissions/grants to grant one exact support action.
- POST /v1/operator/support-agent-permissions/grants/{grant_id}/revoke to revoke an active grant.
- Use the exact action support:team:manage to provision a support team manager; this action is not granted by default.

Support team managers use the authenticated /v1/support/teams endpoints to create/rename/archive teams and add/remove active same-tenant support agents. Membership changes are versioned and audited. Team managers cannot add or remove themselves; a different authorized manager must perform the change.

Runtime changes require the manager's current same-tenant operator membership and explicit operator:permissions:manage grant. The manager cannot grant or revoke their own support-agent permissions. Grant/revocation evidence is committed atomically with the permission change. If a tenant's one-time bootstrap has already run without a permission manager, do not edit the database manually or rerun bootstrap; use a separately reviewed recovery procedure.


## Bootstrap the first identity membership manager

Tenant membership administration is a separate capability from operator action administration. To enable the authenticated `/v1/operator/identity-memberships` endpoints, include `identity:membership:manage` in the initial one-time bootstrap manifest only after the deployment owner explicitly approves the operator:

```sh
cd apps/api
DATABASE_URL='postgres://…' \
BOOTSTRAP_TENANT_ID='market-om' \
BOOTSTRAP_OPERATOR_IDENTITY_ID='verified-existing-operator-identity-id' \
BOOTSTRAP_OPERATOR_ACTIONS='identity:membership:manage' \
BOOTSTRAP_REASON='Identity membership manager approved by deployment owner' \
go run ./cmd/operator-permissions-bootstrap
```

This action is not implied by an operator role or by `operator:permissions:manage`. It allows listing memberships and granting, suspending, reactivating, revoking or changing the role of customer, professional and support memberships in that exact tenant. It never allows a tenant membership manager to create, reactivate or target an operator membership, and managers cannot target their own identity. Every transition requires an expected version, unique idempotency key and bounded reason, and writes append-only audit evidence.

Use `GET /v1/operator/identity-memberships`, `POST /v1/operator/identity-memberships/grants`, and the membership-specific `/suspend`, `/reactivate`, `/revoke` and `/change-role` POST routes. A tenant that has already consumed its one-time bootstrap marker must not rerun or edit bootstrap; use the separately approved recovery path tracked by #654.
