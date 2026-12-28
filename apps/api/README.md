# Core API — Walking Skeleton

This is an isolated **development/test harness**, not a production identity or payment implementation.

## Run locally

From the repository root:

```sh
docker compose up -d postgres
cd apps/api
export APP_ENV=test
export DATABASE_URL='postgres://marketplace:marketplace@localhost:5432/marketplace?sslmode=disable'
go run ./cmd/api
```

The server applies the initial SQL schema on startup. It refuses to start with `APP_ENV=production` because the only identity adapter is deliberately fake.

## Test-only workflow

1. `POST /v1/test/otp/verify` with `{"phone":"+96890000000","code":"000000"}` returns a test bearer token. Override the code with `TEST_OTP_CODE`.
2. `POST /v1/orders` with `Authorization: Bearer test-session`, a unique `Idempotency-Key`, and `{"amount_minor":1200,"currency":"OMR"}` creates an order.
3. Repeating the same request returns the original order. Reusing the key with a different amount/currency is rejected.
4. `POST /v1/orders/{id}/transition` with `{"to":"accepted"}` advances the guarded state machine. Invalid transitions return conflict.
5. Order, simulated ledger journal/entries, and outbox event are committed in one PostgreSQL transaction.

The ledger posting is simulated test data. It does not authorize, capture, hold, transfer, or settle real funds. There is no live SMS, payment, KYC, or production auth integration.

## Integrity boundaries

- Money uses positive integer minor units and an explicit three-letter currency.
- A deferred PostgreSQL constraint trigger checks journal debit/credit balance at commit.
- Ledger journals and entries are append-only; corrections require compensating journals.
- Order idempotency is enforced by a database unique constraint scoped to customer.
- Outbox records are inserted in the same transaction as order state changes.
- `processed_events` provides a unique consumer/event key for a future idempotent consumer; publisher/consumer worker and end-to-end harness remain outstanding.


## Purpose-specific consent configuration

The API accepts an optional `CONSENT_POLICIES_JSON` environment variable containing an explicit JSON array of published consent policies. Each entry must include `tenant_id`, `market_id`, `locale`, `purpose`, `version`, `document_sha256`, `status`, `current`, and `published_at` (RFC 3339 timestamp). The document hash must identify the exact customer-facing policy text presented by the client.

There are no built-in policy versions, default consent text, legal bases, locale fallbacks, or automatic opt-ins. If the variable is absent or contains an empty array, the service starts with no current policies and all grants fail closed. A new policy revision must use a new version and an explicit publication timestamp. Keep policy text and jurisdictional decisions under the adopter's governance; this configuration stores only the version and content fingerprint.

The authenticated endpoints are:

- `GET /v1/consents/policy?market_id=...&locale=...&purpose=...`
- `GET /v1/consents/current?market_id=...&locale=...&purpose=...`
- `POST /v1/consents` with `Idempotency-Key`
- `POST /v1/consents/{consent_id}/revoke` with `Idempotency-Key`

Tenant scope is selected by the authenticated membership context (or the configured default tenant), never by a request-body `tenant_id`. Revocation remains available to the authenticated subject after market or membership deactivation. Downstream modules must re-read current consent immediately before each purpose-limited operation.


## Support Copilot (AI-007)

Support Copilot is an API-only advisory capability. It never changes case status, assignment, priority or SLA, publishes knowledge, approves escalation, or sends notifications. Suggestions always require human review. The route is:

`POST /v1/support/cases/{case_id}/copilot/suggestion`

The client supplies only the case ID. Tenant, market and locale are derived from the authenticated support case and cannot be widened by client input. Retrieval is limited to published support-knowledge revisions and citations are rechecked against the current published revision before inference.

External inference is **disabled by default**. The API returns unavailable and writes a metadata-only audit unless all three server-side controls are explicitly configured:

1. `SUPPORT_COPILOT_DATA_PROCESSING_POLICIES_JSON` contains an exact tenant/market/locale policy entry with `external_inference_allowed: true` and a non-empty policy version. There are no wildcard, tenant-wide, locale or market fallbacks.
2. `SUPPORT_COPILOT_REDACTOR=regex-v1` explicitly selects the built-in deterministic redactor. It masks common email, phone, bearer-token, credential-assignment, IBAN and payment-card patterns. This is a conservative baseline, not a guarantee that every sensitive attribute is detected; deployments must assess their data and legal requirements before enabling external inference.
3. A server-side OpenAI-compatible endpoint, model name and model version are configured. Client requests cannot choose the provider, endpoint, model, credentials or prompt.

Example policy configuration (replace the values with the deployment's approved tenant, market, locale and policy version):

```json
[
  {
    "tenant_id": "tenant-example",
    "market_code": "OM",
    "locale": "en",
    "version": "support-data-processing-v1",
    "external_inference_allowed": true
  }
]
```

Supported model settings:

- `SUPPORT_COPILOT_MODEL_ENDPOINT`: HTTPS OpenAI-compatible `/chat/completions` endpoint (HTTP is permitted only for an explicitly enabled non-production loopback endpoint).
- `SUPPORT_COPILOT_MODEL_PROVIDER`, `SUPPORT_COPILOT_MODEL_NAME`, `SUPPORT_COPILOT_MODEL_VERSION`: required provider provenance.
- `SUPPORT_COPILOT_MODEL_AUTH_MODE`: `bearer` (default) or `none`.
- `SUPPORT_COPILOT_MODEL_API_KEY`: server-side bearer credential; never expose it to clients or logs.
- `SUPPORT_COPILOT_TIMEOUT`: bounded request timeout, default `8s`, maximum `2m`.
- `SUPPORT_COPILOT_MIN_CONFIDENCE`: confidence threshold in `(0,1]`, default `0.6`; lower-confidence drafts are withheld and returned as abstentions.
- `SUPPORT_COPILOT_REDACTOR`: must be explicitly set to `regex-v1`; unset means inference remains unavailable even if a policy and model are configured.
- `SUPPORT_COPILOT_ALLOW_INSECURE_LOOPBACK`: development-only; production always rejects HTTP endpoints.

The audit stores actor/case IDs, policy and prompt/model/schema versions, redaction outcome, evidence revision references, hashes, confidence/abstention and timestamp. It does not store raw prompts, case descriptions, PII, model output or generated response text. Audit writes are append-only and must succeed before a suggestion is returned. CI uses local fake providers and does not require live credentials or paid inference.
