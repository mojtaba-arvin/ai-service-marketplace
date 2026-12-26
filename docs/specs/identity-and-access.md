# M1 — Identity and Access Specification

**Feature IDs:** IDENT-001–IDENT-009  
**Status:** core identity implementation exists. IDENT-006/007 persistence, provider-neutral service ports and authenticated privacy HTTP/OpenAPI are in Draft PR #1092; production policy/provider configuration and feature acceptance remain pending. The IDENT-008/009 module-private slices are on `main` through merged PRs #518 and #520; their shared persistence/API integration is in Draft PR #781.

## Ownership

The Identity module owns phone normalization, OTP challenge issuance/verification, session lifecycle, identity-to-tenant memberships, and role resolution. Other modules receive an `Actor` resolved from a verified session and an explicit tenant/role membership; they must not parse bearer tokens or infer authorization from client-supplied identifiers.

Primary integrated implementation:
- `apps/api/internal/marketplace/identity.go`
- `apps/api/internal/marketplace/sessions.go`
- `apps/api/internal/marketplace/memberships.go`
- `apps/api/internal/marketplace/policy.go`
- `apps/api/internal/marketplace/http.go`
- migrations `002_identity.sql`, `003_sessions.sql`, `022_identity_memberships.sql`

## Data ownership

- `phone_identities`: canonical E.164 identity.
- `otp_challenges`: keyed OTP digest, expiry, attempts, consumption and supersession state.
- `auth_sessions`: opaque access/refresh token digests, expiry, rotation-family and revocation state.
- `identity_memberships`: identity, tenant and role membership. A phone identity can have distinct memberships; a membership is not global authorization.
- `auth_devices`: user-labeled device registrations associated with authenticated sessions; revocation invalidates every session bound to that device.

## Public boundary

The integrated HTTP authentication surface includes OTP request/verification, session refresh/revoke, `/v1/auth/me`, and authenticated device registration/list/revocation at `/v1/auth/devices`. Draft PR #1092 adds authenticated `/v1/auth/privacy/exports`, `/v1/auth/privacy/deletions`, `/v1/auth/privacy/requests/{request_id}` and `/v1/auth/privacy/exports/{request_id}` routes; they derive the subject only from the verified principal and fail closed unless explicit policy, module adapters and private encrypted storage are injected. Internal module callers use `Store.ResolveActor` / `Store.ListIdentityRoles` and pass an `Actor` into module operations.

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

Relevant integrated tests:
- `identity_test.go`, `sessions_test.go`, `memberships_test.go`
- `http_auth_test.go`, `session_cookies_test.go`, `devices_test.go`
- `mvp_http_test.go` for role-scoped workflow access

Required negatives for existing identity foundation: invalid/expired/replayed OTP, exhausted attempts, OTP delivery failure, refresh replay, revoked session, missing role membership, cross-tenant actor, and CSRF/Origin failure.

Additional required privacy tests: multi-tenant subject scope, shared-record minimization, secret exclusion, missing adapter/policy, export artifact access by another identity, audit failure, partial deletion retry, immutable-record preservation, backup/restore behavior and no false completion.

Additional required device trust/step-up tests: client-claim spoofing, missing policy/provider, invalid or replayed proof, expiry, wrong identity/session/device/action/policy version, provider outage and device-revocation race. PostgreSQL tests must exercise production transaction/locking boundaries. No live provider credentials in CI.

## Open gaps

- Session-bound device inventory and revocation were delivered by PR #175. Registration binds to the authenticated session and identity; refresh rotation preserves binding; revocation invalidates bound sessions. This is not hardware attestation or trusted-device proof. IDENT-005 remains unaccepted until maintainer evidence review.
- IDENT-006 has a provider-neutral implementation slice in Draft PR #1092: subject-scoped idempotent request persistence, per-class outcomes, append-only audit, encrypted-storage port, authenticated HTTP/OpenAPI, bounded deterministic export and retryable deletion. It is not production-ready or accepted: module adapters, explicit adopter policy, a real private encrypted storage provider, expiry cleanup and backup/restore coordination remain unconfigured; routes fail closed when dependencies are absent.
- IDENT-007 has provider-neutral proof verification, one-use nonce persistence, transaction-aware `ConsumeDeviceProofTx`, device-revocation invalidation and a deterministic offline verifier test in Draft PR #1092. It is not production-ready or accepted: no attestation provider, action-specific adopter policy, sensitive-action declarations, step-up factor, risk threshold or assurance level is supplied. Missing verifier/policy remains NOT-VERIFIED and fail-closed.

- IDENT-008 saved-address/geocoding and IDENT-009 external-identity provider flows are not integrated end-to-end on `main`; the shared integration is in progress in PR #781.
- Define explicit membership administration and revocation lifecycle.
- Add abuse/rate-limit observability and retention/deletion controls for identity records.
- Keep production OTP provider behavior behind a contract-tested adapter; test OTP capture remains test-only.


## IDENT-008 / IDENT-009 module-private implementations (PRs #518 and #520)

The module-private address and external identity implementations are now present on `main` through merged PRs #518 (external identity) and #520 (address book/geocoding). Their presence does not mean that the shared persistence, HTTP/OpenAPI, or order-address integration is complete.

- **Saved addresses:** `apps/api/internal/marketplace/addresses.go` defines customer-Actor validation, exact market/locale registry validation, identity- and tenant-scoped create/list/update/default/delete operations, serialized default selection, and a typed conflict for referenced-address deletion. These operations require the shared `customer_addresses` table, which is proposed in migration 064 in PR #781.
- **Geocoding:** `apps/api/internal/adapters/geocoding.go` defines a provider-neutral `Geocoder`, bounded market/locale request validation, stable idempotency-key execution through the adapter runner, result/coordinate validation, and deterministic offline `FakeGeocoder`. The caller must resolve the exact adapter and its `geocode` capability through a version-bound market matrix. No production geocoder client or live credentials are supplied.
- **External identity:** `apps/api/internal/adapters/identity_token.go` and `apps/api/internal/marketplace/addresses_identity.go` define provider-neutral verification and linking/login orchestration. The JWT verifier supports configured Apple, Google, and email-provider profiles using an injected `SigningKeyResolver`; it checks issuer, audience, allowed algorithm/key ID, signature, expiry, issued-at, optional not-before, nonce, and authorized party for multi-audience tokens. A non-JWT email proof provider may implement `IdentityTokenVerifier` separately. The key resolver owns signing-key discovery/rotation; no live JWKS client or provider credentials are included. Linking requires an existing authenticated identity, market capability, a verified assertion, and one-time nonce consumption in the same transaction as the unique provider-subject link. Login resolves an existing link only and does not create or merge phone identities.
- **Persistence dependency:** the module-private operations refer to `customer_addresses`, `external_identity_links`, and `external_identity_link_nonces`. PR #781 proposes the shared migration, migration-runner registration, routes, OpenAPI contracts, and order-address snapshot integration. Until that PR is merged and verified, these SQL-backed operations are not end-to-end production capabilities.

### Address and provider privacy requirements

- Address operations require a server-derived customer `Actor` and the exact configured market/locale. Reads and mutations are scoped by identity, tenant, market, and locale; exact coordinates are returned only through the owner's saved-address operations.
- Raw address payloads must not be included in provider errors or application logs. Provider failures, unavailable capabilities, and invalid results fail closed.
- Raw external-provider assertions and tokens are not persisted. One-time nonce persistence stores only SHA-256 digests. Account linking must not rely on matching email addresses; it requires proof through the configured provider flow and an already authenticated identity.
- Do not expose customer address-book reads as a substitute for assignment-authorized order-address access. Historical order addresses must be immutable snapshots.
- Provider verifiers, market capability matrices, and geocoder adapters are injected. Missing configuration fails closed; no live provider credentials or automatic provider activation are included.

## Shared integration boundary

Issue #232 owns serialized integration of additive migrations, migration-runner registration, OpenAPI/JSON Schema, shared HTTP route registration and shared store/domain wiring. Issue #233 may prepare module-private policy/adapters and proposals, but must not modify those shared paths until #232 allocates the exact files and migration slot. Module adapters own their data classes and must not expose raw cross-module table access.

### IDENT-008 / IDENT-009 application integration still outstanding

For these two feature slices, Issue #232 owns the shared paths. It has allocated migration 064 exclusively to Issue #273; the implementation is in Draft PR #781. The coordinator must revalidate the live runner and dependencies before any further shared allocation. Required integration work includes:

- Additive shared migrations for saved addresses, external identity links, and one-time link nonces, including ownership constraints and indexes.
- OpenAPI schemas and public HTTP route registration for address operations and provider link/login start/callback flows.
- Order-creation wiring that persists an immutable address snapshot and the required saved-address foreign-key/reference semantics; later address edits must not rewrite historical order addresses.
- Assignment-authorized retrieval of the exact order address, with server-side tenant, order, and assignment checks.
- PostgreSQL integration coverage for migration application, transactional order snapshots, authorization boundaries, concurrent default selection, nonce consumption/replay, and provider-subject uniqueness.

On the inspected current `main`, migrations 001–063 are registered; migration 064 and its runner entry are proposed in PR #781. The current default branch still lacks address-book/external-identity HTTP routes and their OpenAPI paths; PR #781 adds those contracts and route handlers, immutable order-address snapshots, and authorization-checked retrieval. Do not describe IDENT-008/009 as integrated or accepted until PR #781 is merged and its required exact-head verification is complete.


ADR 0011 defines the proposed identity device trust and privacy request lifecycle. It is an architecture boundary, not evidence that IDENT-006/007 are implemented.

## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


### Explicit operator audit-read grant (Issue #386)

The module-private action identifier is `operator:audit:read` and is included in the closed grantable-action allowlist. Wildcard audit actions remain invalid, and pure policy authorization remains deny-by-default without a persisted grant. This code constant does not make the action grantable in the database: the shared operator-grant action constraint, migration 041, OpenAPI enum and bootstrap integration remain unimplemented until Issue #232 accepts the complete migration evidence. Do not seed or infer a grant from operator role membership.


## Authentication abuse telemetry (Issue #661)

The API records a closed set of aggregate authentication/security outcomes: OTP issuance and verification, session refresh (including refresh-token replay), session revocation, device revocation, and authorization denials. Counters use only fixed category/outcome labels; phone numbers, identities, tenants, IP addresses, tokens, request paths/IDs, provider messages and request bodies are never metric labels.

The in-process counters are exposed at GET /internal/metrics only to loopback callers inside the API container. The endpoint is not a public monitoring API and returns 404 to non-loopback callers. Operators may inspect it through a local container exec/session; an external metrics exporter or monitoring service is not configured by this change. Telemetry is best-effort and must never alter authentication or authorization outcomes. Existing structured HTTP request logs continue to omit raw paths, query strings, headers and bodies.


## IDENT-006 / IDENT-007 implementation slice — Draft PR #1092

The #232 coordinator allocated migration 083 and the exact shared route/OpenAPI paths to #233. Draft PR #1092 now contains:

- Migration 083, migration-runner registration and isolated PostgreSQL coverage for subject-scoped privacy requests, class outcomes, legal-basis references, encrypted-artifact metadata, one-use device-proof nonce hashes and append-only privacy audit events.
- Idempotency keys are hashed before persistence; request fingerprints bind request type, inventory version, policy version and class dispositions. Raw export payloads, assertions, access tokens and encryption key material are not stored in these tables.
- Export bundles are bounded, deterministically ordered, subject-scoped and reject nested credential-bearing payload fields. Private storage is an injected encrypted-storage port; public/presigned URLs are rejected and downloads verify the stored plaintext digest before recording a retrieval event.
- Deletion applies an explicit versioned policy through owning module adapters. Blocked classes remain retryable; retention requires an opaque legal-basis reference. No legal basis, retention period or default policy is invented.
- Device proof is bound to identity, active session, registered device, action, policy version, provider and expiry. Nonces are one-use; protected writes can consume proof in their own transaction. Tests use a deterministic offline verifier, never live provider credentials.
- The production Handler is not wired to a default policy, attestation provider or object store. The optional service dependency must be explicitly injected; missing configuration fails closed. Draft PR status and green CI do not constitute feature acceptance.

Remaining production acceptance evidence includes real adopter-owned data adapters and minimization tests, configured deletion/retention policy, a private encrypted storage implementation with expiry cleanup and backup/restore handling, owning-module step-up action integration, and exact-head required CI/security checks. Do not modify feature_list.json acceptance fields in this implementation slice.
