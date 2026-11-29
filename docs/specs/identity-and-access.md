# M1 — Identity and Access Specification

**Feature IDs:** IDENT-001–IDENT-009  
**Status:** implementation exists; maintainer feature acceptance remains pending.

## Ownership

The Identity module owns phone normalization, OTP challenge issuance/verification, session lifecycle, identity-to-tenant memberships, and role resolution. Other modules receive an Actor resolved from a verified session and an explicit tenant/role membership; they must not parse bearer tokens or infer authorization from client-supplied identifiers.

Primary implementation:
- apps/api/internal/marketplace/identity.go
- apps/api/internal/marketplace/sessions.go
- apps/api/internal/marketplace/memberships.go
- apps/api/internal/marketplace/policy.go
- apps/api/internal/marketplace/http.go
- migrations 002_identity.sql, 003_sessions.sql, 022_identity_memberships.sql

## Data ownership

- phone_identities: canonical E.164 identity.
- otp_challenges: keyed OTP digest, expiry, attempts, consumption and supersession state.
- auth_sessions: opaque access/refresh token digests, expiry, rotation-family and revocation state.
- identity_memberships: identity, tenant and role membership. A phone identity can have distinct memberships; a membership is not global authorization.
- auth_devices: user-labeled device registrations associated with authenticated sessions; revocation invalidates every session bound to that device.

## Public boundary

The HTTP authentication surface includes OTP request/verification, session refresh/revoke, /v1/auth/me, and authenticated device registration/list/revocation at /v1/auth/devices. Internal module callers use Store.ResolveActor / Store.ListIdentityRoles and pass an Actor into module operations.

No endpoint may accept a tenant or role from an untrusted request and use it without resolving a matching membership. Test-only OTP endpoints must remain unreachable outside test mode.

## Invariants

1. Normalize phone numbers before persistence; enforce uniqueness on normalized E.164 values.
2. Store OTP and session token digests only; never persist raw credentials.
3. OTP challenges expire, have bounded attempts, and become unusable after success, supersession, delivery failure, or expiry.
4. Refresh rotation invalidates the old token; replay revokes the token family.
5. Role resolution requires an explicit identity + tenant + role membership.
6. Authorization is server-side and deny-by-default; tenant equality is checked before role policy.
7. Cookie-authenticated mutations enforce same-origin CSRF/Origin protections; auth responses are non-cacheable.
8. A device registration can only be attached to the caller's active session and identity; client-supplied identity/device IDs are never trusted.
9. Revoking a device revokes all sessions bound to it; refresh rotation preserves the device binding.
10. Device labels are bounded user-visible metadata. A registration is not, by itself, proof of hardware identity or a step-up authentication policy.
11. A self-service privacy request derives its subject exclusively from the authenticated principal. Client-supplied identity, tenant, role or record IDs never grant access.
12. Cross-module privacy operations use module-owned adapters. No identity handler may query or mutate another module's private tables directly.
13. Missing export/deletion adapters or missing adopter policy must never be treated as successful completion.
14. Trusted-device status requires server-verified provider proof bound to the exact identity, session, registered device, nonce, action/policy version and expiry.
15. Step-up proof is one-use and action-bound. Verification occurs at the owning authorization/mutation boundary; device revocation invalidates trusted status and outstanding proofs.

## Events and failure behavior

Authentication failures return generic client-facing errors and must not disclose whether an arbitrary phone identity exists. OTP delivery failures invalidate the challenge. Database/provider failures fail closed; no fallback test token is permitted in production mode.

Privacy export/deletion and device trust/step-up policy failures also fail closed. No request is reported complete when a module adapter is missing, a policy disposition is absent, or a provider verifier is unavailable. Audit records contain bounded provenance and outcome metadata, never exported payloads, credentials, raw assertions, encryption keys, provider secrets or raw provider errors.

## Verification

Relevant existing tests:
- identity_test.go, sessions_test.go, memberships_test.go
- http_auth_test.go, session_cookies_test.go, devices_test.go
- mvp_http_test.go for role-scoped workflow access
- devices_test.go for device registration, identity scoping, refresh binding and session revocation

Required negatives for existing identity foundation: invalid/expired/replayed OTP, exhausted attempts, OTP delivery failure, refresh replay, revoked session, missing role membership, cross-tenant actor, and CSRF/Origin failure.

Additional required privacy tests: multi-tenant subject scope, shared-record minimization, secret exclusion, missing adapter/policy, export artifact access by another identity, audit failure, partial deletion retry, immutable-record preservation, backup/restore behavior and no false completion.

Additional required device trust/step-up tests: client-claim spoofing, missing policy/provider, invalid or replayed proof, expiry, wrong identity/session/device/action/policy version, provider outage and device-revocation race. PostgreSQL tests must exercise production transaction/locking boundaries. No live provider credentials in CI.

## Open gaps

- Session-bound device inventory and revocation were delivered by PR #175. Registration binds to the authenticated session and identity; refresh rotation preserves binding; revocation invalidates bound sessions. This is not hardware attestation or trusted-device proof. IDENT-005 remains unaccepted until maintainer evidence review.
- IDENT-006 privacy export/deletion orchestration is not implemented. It requires module-owned export/deletion adapters, explicit adopter policy, private encrypted export artifacts, auditable resumable outcomes and backup/restore coordination.
- IDENT-007 trusted-device/step-up enforcement is not implemented. It requires an explicit provider-neutral verifier contract, adopter policy and action declarations from owning modules. No attestation method, factor, risk threshold, assurance level or universal timeout is assumed.
- Add abuse/rate-limit observability and retention/deletion controls for identity records.
- Multi-address profiles resolve through a market-specific geocoding adapter; exact coordinates remain order- and role-scoped.
- Optional email/Apple/Google login is enabled only by market capability configuration; linking requires proof of control of both identities.
- Define explicit membership administration and revocation lifecycle.
- Keep production OTP provider behavior behind a contract-tested adapter; test OTP capture remains test-only.

## Shared integration boundary

Issue #232 owns serialized integration of additive migrations, migration-runner registration, OpenAPI/JSON Schema, shared HTTP route registration and shared store/domain wiring. Issue #233 may prepare module-private policy/adapters and proposals, but must not modify those shared paths until #232 allocates the exact files and migration slot. Module adapters own their data classes and must not expose raw cross-module table access.

ADR 0011 defines the proposed identity device trust and privacy request lifecycle. It is an architecture boundary, not evidence that IDENT-006/007 are implemented.

## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.
