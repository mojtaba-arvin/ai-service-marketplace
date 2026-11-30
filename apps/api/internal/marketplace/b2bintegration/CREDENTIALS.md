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
