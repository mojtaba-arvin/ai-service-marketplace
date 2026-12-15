# Purpose-specific consent module

This package is the platform source of truth for purpose-specific customer consent grants and revocations.

## Implemented contract

- Migration `069_purpose_specific_consent.sql` provides the tenant/subject/purpose-scoped PostgreSQL projection, immutable grant/revocation events and idempotency records.
- `PostgresRepository` persists and reads current consent state; `Service` exposes the purpose-specific grant, revoke and `Require` operations.
- The API application wires `consent.Service` with the PostgreSQL repository in `apps/api/cmd/api/main.go`.
- `Require` checks the exact tenant, subject, market, locale and purpose against the configured current policy and current grant. Missing, revoked, stale, mismatched or unconfigured policy state fails closed.
- Growth and other consumers must call `consent.Service.Require` immediately before each protected operation. They must not cache authorization or create a parallel consent/marketing-preference store.

## Policy registry configuration

The application reads `CONSENT_POLICIES_JSON` as a JSON array of versioned `consent.Policy` values. Policy content, version identifiers, legal wording and jurisdiction decisions are deployment/maintainer-owned; this repository does not ship a permissive default policy.

Production Compose passes the deployment-supplied `CONSENT_POLICIES_JSON` value to the API as a required environment variable. Missing configuration fails Compose interpolation; an explicit empty array (`[]`) is syntactically valid but leaves consent-protected operations fail-closed. The API also fails closed when the registry is absent or unconfigured. Do not add a default policy or silently infer one from market/locale.

## Boundaries

- This module owns consent policy resolution, grants, revocations and their audit/idempotency history.
- Consumers own their business action and must call `Require` for the exact purpose immediately before it.
- Marketing opt-in is not a substitute for transactional/service-fulfillment consent.
- No default retention duration, legal basis, jurisdiction text or policy content is invented here.
- Consent does not authorize payment collection, ledger posting, messaging-provider delivery or unrelated processing.

## Verification

PostgreSQL integration tests cover tenant/subject isolation, immutable event history, exact-scope policy matching, grant/revoke idempotency and concurrent operations. The migration is registered in the production migration runner as version 069.
