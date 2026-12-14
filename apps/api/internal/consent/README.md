# Purpose-specific consent module

This package defines the platform-owned consent domain contract for PLAT-007 and GROW-002.

- Policies are explicit adopter configuration. The registry has no default market, locale, purpose, policy version, wording, legal basis, or retention duration.
- Grants bind the authenticated customer to one tenant, market, locale, purpose, exact published policy version, and SHA-256 fingerprint of the presented document.
- Revocation is customer-controlled and remains available even if the policy is later retired.
- `Service.Require` re-reads the current record on every call. Consumers must invoke it immediately before each purpose-limited action; a prior successful check is not a durable authorization.
- Marketing, transactional delivery, credential verification, and recurring-service scheduling are distinct purposes.
- The repository interface requires append-only grant/revocation events and transactionally persisted idempotency outcomes. A PostgreSQL implementation, migration, HTTP/OpenAPI registration, and shared wiring are intentionally pending the explicit #232 allocation requested by #850. Do not bypass that coordinator gate or claim this package is production-wired.
