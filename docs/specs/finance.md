# M6 — Finance and Payment Specification

**Feature IDs:** FIN-001–FIN-004  
**Status:** FIN-001–004 ledger, payment-operation and reconciliation foundations are implemented and maintainer-accepted (2026-12-23). No production payment provider, capture, escrow movement, refund execution or settlement integration is enabled.

## Ownership

Finance owns ledger accounts, immutable journals and entries, payment operation state, webhook receipts, payment-to-ledger links and settlement reconciliation. Implementation:
- `ledger.go`, `payment.go`, `reconciliation.go`
- migrations `009_ledger_accounts.sql` through `012_settlement_reconciliation.sql`

## Invariants

1. Amounts are positive integer minor units and every amount has an explicit ISO currency.
2. A journal contains at least two entries; debit and credit totals balance per currency.
3. Journal idempotency keys are unique; same key + same canonical payload replays; changed payload conflicts.
4. Journal and entry records are append-only. Corrections use one compensating reversal; a journal cannot be reversed twice.
5. Payment operations have durable idempotency keys and explicit states. Unknown provider outcomes remain unknown until reconciled; timeout is not proof of failure.
6. Webhook signatures are verified before processing. Event IDs are deduplicated; same event ID with changed payload conflicts.
7. A successful payment operation can link to only one ledger journal, and currency/debit/credit totals must match the operation amount.
8. Reconciliation reports differences; it must not silently mutate the ledger or invent adjustments.
9. Test/fake adapters are not production providers and must not be presented as real payment capability.

## Provider boundary

All real providers implement the provider-neutral contract through an adapter. Provider-specific credentials, webhook secrets and remote references are secret material. Retries reuse the exact same idempotency key. Unknown outcomes require provider query/reconciliation before any new operation.

## Verification

- `ledger_test.go`: balance, replay, changed payload, reversal, disabled/unknown accounts and database immutability.
- `payment_test.go`: fake provider idempotency, timeouts, declines, webhook signature and persistence.
- `reconciliation_test.go`: matched/unmatched, amount/currency differences, statement replay and no ledger auto-adjustment.

## Commission, incentive and credit rules

FIN-008 adds versioned market-scoped commission, reward, penalty, coupon and customer-credit rules. Each applied adjustment must be traceable to its rule version and represented by balanced immutable ledger postings or an explicit non-cash entitlement. Historical postings are reversed through compensating entries, never edited. The feature remains planned until implementation and maintainer review of automated finance evidence.

## Release gates and open gaps

- No production provider adapter or funds movement is enabled in the currently implemented API.
- Add independent tests for concurrent same-key operation creation, duplicate/out-of-order webhooks, unknown-outcome recovery and concurrent journal reversal.
- Define accounting policy, charge/refund lifecycle and reconciliation ownership before any real-money workflow.
- Production enablement requires explicit provider/security/legal review and human approval; a market configuration entry is not authorization.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


## Invoice and market tax record boundary (FIN-007)

Invoice snapshots preserve the source order, immutable price-version reference, explicit currency, source line ordering and amounts, classified billable-ledger semantics, journal/payment references, and each tax component's exact market/jurisdiction/category/configuration revision, effective interval, rational rate, rounding method, approval provenance and calculated result. Monetary calculations use integer minor units and overflow-safe integer arithmetic only.

Tax resolution is exact on market, jurisdiction, category, component, currency and effective time. Missing or overlapping active rules fail closed. There is no inferred rate, tax category, jurisdiction, legal entity, currency conversion, fallback market, compounding order, invoice wording/numbering rule, filing rule or retention period. Taxable bases must be supplied explicitly by the reviewed policy boundary. Approval metadata in a tax-rule snapshot is evidence, not authorization; the persistence/application boundary must verify the authorized tax-config revision before the domain calculator receives it.

Issued snapshots are append-only. A correction is a new linked snapshot with a reason; a financial correction must reference compensating journal postings. Existing invoices, source price snapshots, tax rule revisions and ledger postings are never rewritten. Same-key/same-content requests replay; changed content conflicts.

The current module-private domain implementation in `internal/marketplace/invoices.go` supplies deterministic tax arithmetic and snapshot validation only. Durable invoice/tax tables, immutable database triggers, tenant-scoped read/issue/correction/export authorization, source Order→Payment→Journal attribution, HTTP/OpenAPI and PostgreSQL concurrency/immutability tests remain shared integration work coordinated by #232. Do not issue invoices from sources lacking explicit validated attribution. No real invoice, production tax submission or funds movement is enabled.


## FIN-007 validation boundary

The module-private calculator rejects source-reference IDs that are empty, overlong, duplicated or changed by trimming; references are treated as exact identifiers, not normalized guesses. The domain package does not issue an invoice, persist a tax decision, authorize a tenant, or infer missing Order→Payment→Journal attribution. Until the coordinator integrates durable storage and approved source attribution, the production invoice path remains unavailable.


## Maintainer acceptance evidence — FIN-001–004 — 2026-12-23

The project maintainer reviewed the implementation, persistence invariants, automated tests, race/replay regression coverage, and exact-head CI/security evidence. `feature_list.json` records FIN-001 through FIN-004 as accepted by `mojtaba-arvin`.

- **FIN-001:** balanced integer-minor-unit journals, explicit currency, overflow protection and database constraints; implementation PR #30.
- **FIN-002:** canonical idempotency, changed-payload conflict, immutable postings, compensating reversals and coordinated concurrency coverage; implementation PR #31.
- **FIN-003:** provider-neutral authorize/capture/refund and webhook primitives, deterministic fake, unknown outcomes and webhook receipt idempotency; implementation PR #32. This acceptance does not enable a live provider or claim an end-to-end webhook application handler; that application boundary remains in #373.
- **FIN-004:** statement reconciliation, deterministic replay and mismatch reporting without automatic ledger mutation; implementation PR #33.
- **Regression coverage:** PR #411 merged as `85a236c2d7b17b62f7c33e08cd7ebfc59b42c2ee` from exact head `e4bc3a7f14feef70093a06ff0df00af12fd99a86`. It added the missing changed-payload journal race, concurrent operation idempotency, webhook receipt races, terminal-state protection and timeout-after-effect unknown-outcome recovery. Exact-head CI/Security/Guard and PostgreSQL/browser integration passed.
- **Current main verification:** `9ad6a39f7c34c9976dd7b106b660d18783b8f08a`; CI [#51298797079](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51298797079) passed repository verification including `go test -race ./...`; Security [#51298796939](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/51298796939) passed.

Acceptance remains limited to FIN-001–004. FIN-005, FIN-006 and FIN-008 remain unaccepted. FIN-007's operator invoice HTTP boundary (#753 / PR #1132) is merged and main-verified; its Professional CRM request/read integration (#611) is in progress. This implementation evidence does not set feature_list acceptance. The no-live-provider/no-real-funds boundary remains unchanged.

## FIN-005 — Order-scoped escrow authorization holds

The application exposes a provider-neutral escrow hold workflow that reuses the existing tenant/order-attributed `authorize` payment operation. It is intentionally not a production payment integration: no Capture, transfer, settlement, or real-money movement is performed, and no production provider is wired.

A hold can be created only when an injected adopter/market `EscrowPolicyResolver` returns an explicit non-empty policy version matching the persisted order market and currency, and an operator has configured an active `escrow` cash ledger-account mapping. The exact policy and ledger-account mapping identifiers/account codes are snapshotted immutably with the hold. Missing policy or mapping fails closed; no account codes, legal release rules, or expiry durations are defaulted by application code. Expiry is driven only by the explicit timestamp in the policy snapshot; a nil timestamp means no expiry is configured. A configured timestamp is normalized to UTC microsecond precision before policy hashing, snapshot serialization, and persistence so the JSON snapshot and PostgreSQL `timestamptz` column represent the same instant.

Provider authorization outcomes update the payment operation and escrow projection in one database transaction. A successful authorization creates a balanced immutable hold journal; failed and unknown outcomes create no journal. Unknown outcomes remain blocked from release/expiry until a verified webhook or explicit reconciliation resolves them. Duplicate and out-of-order webhooks cannot create duplicate journals or reverse terminal outcomes. A same-key retry resumes a hold left in `requested` if the process stopped after the durable transaction but before the provider call; if the order becomes ineligible before that retry, the pending operation and hold are failed without contacting the provider.

PostgreSQL constraints and transition triggers enforce the allowed state graph, immutable provider/journal references, and the requirement for a hold journal before `held` and a compensating reversal before `released` or `expired`. Replaying an event key also verifies its event type, from/to states and details.

Release requires an active customer membership, the existing order-completion state and the customer's persisted completion approval. Release and expiry serialize on the order and hold rows and create an immutable compensating journal reversal in the same transaction as the terminal hold-state update. `released` and `expired` describe application/ledger workflow state only; they do not assert that a payment provider released funds. Hold event history is append-only, and hold identities cannot be deleted.

The escrow service is not wired to an HTTP endpoint, worker, or production provider in this increment. An adopter must explicitly inject the versioned policy resolver and provider before any authorization can be attempted.

## FIN-007 authenticated invoice HTTP boundary (#753)

The operator API exposes the immutable invoice lifecycle through:

- `POST /v1/operator/invoices` — create from an order with a stable idempotency key.
- `GET /v1/operator/invoices/{invoice_id}` — read one tenant-scoped snapshot.
- `GET /v1/operator/invoices?limit=...` — bounded export (1–100 records).
- `POST /v1/operator/invoices/{invoice_id}/corrections` — append the next immutable version.

The API derives tenant, customer, order amount/currency, immutable price version, service line, successful capture attribution, payment operation and source journal from persisted records. It requires exactly one unambiguous successful capture attribution for the order; missing or multiple attributions fail closed rather than selecting an arbitrary payment. It rejects client-supplied tenant/source identifiers in the body and does not accept caller-supplied invoice totals or line amounts. Optional `X-Tenant-ID` selects tenant context only; the authenticated identity must still resolve to an active operator membership in that tenant, and the store verifies the exact Finance issue/read/correct/export grant. Corrections resolve the latest version for the same tenant/order; originals are never changed. Financial corrections additionally require an injected trusted evidence resolver that validates the exact compensating journals; without it, financial corrections fail closed.

The HTTP response is a privacy-safe projection: it omits raw tax rates, rule approval references, approver identities, payment/journal IDs, idempotency internals and request hashes. Export is bounded and every response is marked no-store.

Issuer identity, tax classification and taxable bases remain adopter-owned. The handler requires an injected `InvoicePolicyResolver` that receives the persisted order/price/payment source snapshot and returns an explicit issuer reference plus jurisdiction/category/component and taxable basis; the handler supplies the verified market, currency and calculation timestamp. When the resolver is absent or returns incomplete/out-of-range policy, issue/correction fails closed. It does not invent an issuer reference, tax category, jurisdiction, rate, taxable basis, invoice numbering rule or legal wording. Approved tax rules are resolved through the existing Finance store. This is intentionally not production issuance and does not enable tax filing, payment capture or funds movement. #503 remains a release gate.

Automated PostgreSQL/HTTP coverage exercises authentication, exact grants, source derivation, immutable correction versioning, exact idempotent replay, bounded export, missing policy and privacy-safe responses. The OpenAPI artifact describes the same request/response contract.


### Professional CRM invoice request/read integration (#611 — in progress)

The Professional CRM uses the existing Finance-owned `CreateProfessionalInvoiceRequest` store contract; it does not write invoice, tax, journal or ledger tables directly. The request route is `POST /v1/professional/invoice-requests`; read routes are `GET /v1/professional/invoices` and `GET /v1/professional/invoices/{invoice_id}`.

Professional access is limited to an active, verified provider profile currently assigned to the exact source order in the configured tenant. The Finance store revalidates the professional membership and assignment inside its transaction, derives the order/customer/price and successful payment attribution from persisted records, and returns only a privacy-safe invoice snapshot projection. The list includes immutable versions and linked Finance correction/credit-note snapshots for currently assigned orders; those corrections are read-only to professionals. Finance operator issue/read/correct/export continue to require explicit Finance action grants. No tenant-wide Finance operator permission is granted to professionals.

Issuer identity and tax classification/basis are provided only by the injected `InvoicePolicyResolver`; the Finance store resolves the corresponding approved tax rules. Missing policy, missing approved tax configuration, inactive/unverified assignment or missing successful capture attribution fails closed. The professional request snapshot is not legal invoice issuance and does not invent invoice numbering, tax jurisdiction, rate, legal wording or a production issuer. #503 remains the adopter-owned release gate.

All professional invoice responses are marked `Cache-Control: no-store`, including cookie-CSRF rejection paths. The OpenAPI contract reuses the privacy-safe Finance snapshot schema and does not expose raw tax rates, approval references, approver identities, payment/journal IDs or request hashes. No new migration, permission identifier or grant allowlist change is introduced.
