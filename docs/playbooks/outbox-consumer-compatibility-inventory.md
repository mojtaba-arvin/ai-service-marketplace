# External outbox consumer compatibility inventory

Issue: #480  
Parent: #87  
Inspection baseline: `main` at `7e76b16055cbf204d2a00efa7969133cbe0fcfd1` (2026-11-30)

## Decision

**Status: INCOMPLETE — external compatibility is not established.**

The repository contains one configurable outbound consumer boundary: an optional HTTPS sink selected by the adopter through `OUTBOX_PUBLISH_URL`. The checked-in repository does not identify a production endpoint, deployed consumer, schema/version, accountable external owner, or consumer-owned contract test. The default production Compose profile does not start the outbox worker. No production sink was contacted and no test event was sent.

Internal CI, the local HTTP test receiver, and placeholder URLs are not evidence that an adopter's external consumer accepts additive event metadata.

## Consumer inventory

| Boundary | Classification | Contract observed in repository | Owner / deployed version | Compatibility evidence | Result |
|---|---|---|---|---|---|
| `OUTBOX_PUBLISH_URL` | Optional adopter-configured external HTTPS sink; the only current outbound outbox transport | POST JSON with `id`, `aggregate_type`, `aggregate_id`, `event_type`, legacy business `payload`, and optional canonical `domain_event`; bearer authorization; `Idempotency-Key` equals the immutable outbox row ID. Delivery is at-least-once, so the receiver must durably deduplicate the key. | **Unknown.** Endpoint, operator, vendor, deployed version and schema are not present in the repository. | Internal publisher tests verify request construction against a local test receiver only. No consumer-owned test, owner confirmation, deployed schema, or approved migration/rollback window is recorded. | **UNRESOLVED — blocks producer migration.** |
| Analytics projector | Repository-owned internal consumer; not an external sink | Consumes outbox events through the analytics projection path. Canonical envelopes are validated; unsupported versions and malformed envelopes are quarantined. | Owned by this repository's Analytics module. Deployed runtime/version is not evidenced here. | Repository source and automated tests cover the in-process projection contract. This does not establish external sink compatibility. | Internal contract only; not evidence for the external sink. |
| Customer order timeline | Repository-owned read API; not an outbound sink | Preserves legacy `events[].payload` and exposes canonical metadata separately as `events[].domain_event`; envelope identity is bound to the authorized order context. | Owned by this repository's Marketplace API. External client versions are unknown. | OpenAPI and repository regression tests cover the additive read contract. No inventory of deployed third-party/mobile clients or client-owned contract results is attached. | Internal contract only; deployed-client compatibility remains unverified. |
| CI / E2E HTTP receiver | Test fixture; not a production consumer | The backup/restore E2E script uses `https://events.example.test/v1/events` and a CI-only token. | Test-only. | Automated test fixture only. | **EXCLUDED** from production consumer inventory. |
| NATS JetStream | Documented possible future adapter; not currently configured | `apps/api/internal/outbox/worker.md` says another publisher could implement the interface. No current NATS publisher or deployment configuration is identified. | Not applicable; no deployed consumer evidence. | None. | **NOT A CURRENT CONSUMER.** |

## Evidence references

- `apps/api/internal/outbox/http_publisher.go`: HTTPS-only endpoint validation, redirects disabled, bounded response-body draining, bearer token, idempotency header, and additive `domain_event` serialization while retaining legacy `payload`.
- `apps/api/internal/outbox/worker.md`: required environment variables, at-least-once delivery, retry classification and receiver deduplication requirement.
- `apps/api/internal/outbox/README.md`: transactional outbox write contract, leased publication, and consumer-side transactional deduplication.
- `infra/compose.production.yml`: outbox worker is under the optional `outbox` profile; `OUTBOX_PUBLISH_URL` and token default to empty.
- `infra/DEPLOYMENT.md`: default profile stores events in PostgreSQL without external delivery; enabling the worker is conditional on an HTTPS sink whose contract and idempotency behavior have been verified.
- `scripts/e2e-backup-restore.sh`: uses the placeholder `events.example.test` endpoint and CI-only token; this is not production evidence.
- `apps/api/internal/analytics/projector.go` and `apps/api/internal/marketplace/order_history.go`: repository-owned analytics and timeline consumer boundaries.
- `packages/contracts/openapi.v1.json`: documents the additive timeline event contract.

## Required external evidence (not available from repository state)

For each actual adopter-configured sink or strict-schema consumer, the adopter must supply:

1. Endpoint/consumer identifier and endpoint class (do not publish credentials).
2. Accountable owner/contact or an auditable approval identity.
3. Deployed consumer version and accepted schema/version.
4. Consumer-owned contract-test evidence showing legacy payload preservation and acceptance of optional `domain_event`, including `service_form_version_id` where present; **or** an approved, versioned migration window with rollback steps and named ownership.
5. The evidence link and date of confirmation.

Unknown or unreachable consumers must remain unresolved. Do not infer acceptance from a 2xx response, permissive test receiver, repository CI, or the absence of an observed failure.

## Merge policy

- Keep #275 cancellation-producer migration and #263/#266 scheduled-order producer migration blocked until #232 records the evidence-backed compatibility decision.
- This inventory does not authorize a producer/schema/payload/configuration change, a production test event, or a feature acceptance update.
- Revisit this document only when an adopter provides verifiable external evidence. Preserve unknown consumers as blockers rather than marking them PASS.

