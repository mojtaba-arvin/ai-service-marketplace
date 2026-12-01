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

The concrete PostgreSQL repository and organization/property resolver depend on the accepted #88 membership/delegation schema. This PR supplies the service boundary and fake repository tests only. No migration number is allocated, no HTTP route/OpenAPI is registered, and no real credential is issued.


## Current-main persistence and resolver implementation

The current-main repository implementation is in `postgres_credentials.go`. It stores only the 64-character peppered HMAC digest, scopes and property bindings. Issuance rechecks the actor's active tenant identity and organization membership, the active organization, every requested active property and current property visibility inside one SERIALIZABLE transaction. It writes the credential, bindings and issuance audit atomically. Revocation locks the credential, rechecks the manager grant and active organization membership, then writes revocation and audit atomically. Last-used is updated only after the service's current-identity authorization succeeds.

**Important security correction:** the original `AuthorizationResolver.ResolveCurrent` signature did not accept the authenticated identity ID. It could not prove which identity held the active organization membership or property delegation. The interface and `CredentialService.Authenticate` now require the authenticated identity ID and pass it to the PostgreSQL resolver on every use. The resolver checks current identity membership, organization membership and property delegation; it deliberately returns no order-command capability. B2B-006 must separately establish that authority.

## Coordinator-owned schema proposal (no migration number reserved here)

Issue #232 owns the next shared migration after the active #654 / migration 053 integration. The proposed #536 schema requires:

- `b2b_integration_credentials`: credential ID, tenant, organization, unique peppered digest, creator identity, creation/expiry/revocation/last-used timestamps and revocation actor/reason. Add a composite unique key on (id, tenant, organization) and tenant-scoped foreign keys.
- `b2b_integration_credential_properties`: exact property bindings with composite foreign keys to both the credential and (property, tenant, organization); unique (credential, property).
- `b2b_integration_credential_scopes`: closed scope values, unique (credential, scope); no wildcard.
- `b2b_integration_credential_events`: append-only issued/revoked evidence with tenant, credential, actor, bounded reason, minimized before/after state and timestamp. Reject UPDATE, DELETE and TRUNCATE.
- Extend the operator action allowlist and grant/event constraints for `b2b:integrations:credentials:manage`; do not infer or bootstrap this grant automatically.

The credential repository intentionally contains no migration or shared runner changes. Until the coordinator migration and HTTP/OpenAPI integration are merged, this repository is not deployable and no real credential should be issued. The `TEST_DATABASE_URL` integration fixture must apply the coordinator migration when it becomes available; unit/fake-repository tests alone are not production acceptance.


Migration 055 extends both operator grant/event action constraints and the bootstrap allowlist with `b2b:integrations:credentials:manage`. This is an allowlist addition only: no grant is created or activated automatically. Credential identity, digest, property bindings, scopes and evidence are tenant-scoped; credential scope/binding/evidence rows are append-only, and credential revocation is irreversible.
