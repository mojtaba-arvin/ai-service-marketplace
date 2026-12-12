# B2B integration credential service boundary

This module-private service builds on the token digest and authorization primitives from #296.

- Plaintext high-entropy `b2bi_` tokens are returned only once. The repository receives only a peppered HMAC digest.
- Credential issuance validates a closed scope set, a non-empty explicit property set, tenant/organization selectors and optional explicit expiry; no default expiry is inferred.
- The concrete repository must re-check current creator membership and tenant/organization/property relationships inside the issuance transaction and append the issuance audit.
- Every authentication resolves the digest, rejects expiry/revocation, then calls the current server-side membership/delegation/property resolver and feature gates. Caller-supplied authorization booleans are not accepted.
- Revocation is tenant-scoped, reasoned and audited transactionally; authentication observes the revoked state on the next request.
- Last-used metadata is updated only after successful authorization.

## Persistence contract for #232

The coordinator-owned migration proposal requires a unique credential digest, tenant/organization scope, creator identity, explicit expiry/revocation/last-used timestamps, separate property and scope relation rows, and append-only issue/revoke audit. Digest lookup must be indexed and globally unique; plaintext tokens must never be stored. Revocation and audit must commit atomically.

The concrete PostgreSQL repository and organization/property resolver use the #88 membership/delegation schema now present on main. The module-private repository does not register an HTTP route/OpenAPI operation, and no real credential is issued.


## Current-main persistence and resolver implementation

The current-main repository implementation is in `postgres_credentials.go`. It stores only the 64-character peppered HMAC digest, scopes and property bindings. Issuance rechecks the actor's active tenant identity and organization membership, the active organization, every requested active property and current property visibility inside one SERIALIZABLE transaction. It writes the credential, bindings and issuance audit atomically. Revocation locks the credential, rechecks the manager grant and active organization membership, then writes revocation and audit atomically. Last-used is updated only after the service's current-identity authorization succeeds.

**Important security correction:** the original `AuthorizationResolver.ResolveCurrent` signature did not accept the authenticated identity ID. It could not prove which identity held the active organization membership or property delegation. The interface and `CredentialService.Authenticate` now require the authenticated identity ID and pass it to the PostgreSQL resolver on every use. The resolver checks current identity membership, organization membership and property delegation; it deliberately returns no order-command capability. B2B-006 must separately establish that authority.

## Migration 055 — allocated by #232

Migration 055 is allocated exclusively to #536 after migration 054/#631 merged. It creates:

- `b2b_integration_credentials`: credential ID, tenant, organization, unique peppered digest, creator identity, creation/expiry/revocation/last-used timestamps and revocation actor/reason. Composite unique keys and tenant-scoped foreign keys.
- `b2b_integration_credential_properties`: exact property bindings with composite foreign keys to both the credential and (property, tenant, organization); unique (credential, property).
- `b2b_integration_credential_scopes`: closed scope values, unique (credential, scope); no wildcard.
- `b2b_integration_credential_events`: append-only issued/revoked evidence with tenant, credential, actor, bounded reason, minimized before/after state and timestamp. Reject UPDATE, DELETE and TRUNCATE.
- The explicit `b2b:integrations:credentials:manage` action in operator grant/event constraints and the bootstrap allowlist. This is allowlist-only; it creates no grant.

The migration also preserves `finance:case:manage` in the operator grant/event constraints. The latest membership migration 052 accidentally omitted that action when rebuilding the constraints; restoring it here prevents an unrelated finance permission regression.

The migration does not add HTTP routes or OpenAPI operations. Until route wiring, migration-backed PostgreSQL tests and exact-head CI pass, no real credential should be issued. The `TEST_DATABASE_URL` fixture must apply migration 055.

Migration 055 extends both operator grant/event action constraints and the bootstrap allowlist with `b2b:integrations:credentials:manage`. This is an allowlist addition only: no grant is created or activated automatically. Credential identity, digest, property bindings, scopes and evidence are tenant-scoped; credential scope/binding/evidence rows are append-only, and credential revocation is irreversible.


## HTTP integration

The API exposes `POST /v1/operator/b2b-credentials` and `DELETE /v1/operator/b2b-credentials/{credential_id}`. Both derive identity from the authenticated session; the issue request accepts an organization selector but no tenant ID. The repository resolves the tenant from the identity's active operator membership and rechecks the explicit manager grant and current property delegation under row locks. Responses are `Cache-Control: no-store`; the issue response returns the plaintext token once.

Production wiring is disabled by default. It requires both `B2B_CREDENTIALS_ENABLED=true` and `B2B_CREDENTIAL_PEPPER` set to a base64-encoded 32-byte secret. No pepper is committed or provisioned by this change. The default feature-gate adapter denies all feature-gated scopes; only non-gated property-read authorization is available until the entitlement adapters are explicitly wired. This does not enable B2B order creation, external webhook delivery or any live provider action.
