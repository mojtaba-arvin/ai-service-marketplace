# M6 — Finance and Payment Specification

**Feature IDs:** FIN-001–FIN-008  
**Status:** ledger, payment-operation and reconciliation foundations exist. No production payment provider, capture, escrow movement, refund execution or settlement integration is enabled.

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

- `ledger_test.go`: balanced/overflow/cross-currency validation, same-key replay and concurrent changed-payload conflict, reversal replay and competing/shared-key reversal races, disabled/unknown accounts, UPDATE/DELETE immutability and TRUNCATE rejection.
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


## Complete M6 feature inventory and delivery boundaries

The complete Finance lifecycle is tracked by parent issue [#10](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/10). Implementation is split into feature-sized child issues; this specification is the cross-feature invariant and dependency index.

| Feature | Capability | Implementation issue / PR | Dependencies |
|---|---|---|---|
| FIN-001 | Double-entry ledger primitives | #30 (merged) | None |
| FIN-002 | Ledger idempotency and immutability | #31 (merged) | FIN-001 |
| FIN-003 | Provider-neutral payment adapter contract | #32 (merged) | FIN-001 |
| FIN-004 | Settlement reconciliation | #33 (merged) | FIN-002, FIN-003 |
| FIN-005 | Order-scoped escrow and payment holds | [#306](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/306) | FIN-001, ORDER-002 |
| FIN-006 | Payouts, refunds, chargebacks and explainable fraud controls | [#308](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/308) | FIN-002, FIN-003 |
| FIN-007 | Immutable invoices and market tax records | [#310](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/310) | FIN-002, PLAT-001 |
| FIN-008 | Versioned commissions, rewards, penalties, coupons and credits | [#311](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/311) | FIN-001, FIN-002, PRICE-001, PLAT-001; FIN-005/006/007 integrations are staged |

The Dependencies column mirrors each feature's `depends_on` field in `feature_list.json`, which is the authoritative feature-level graph. Child issues add narrower implementation prerequisites without silently rewriting that inventory: #306 additionally requires FIN-002 and FIN-003; #308 additionally requires FIN-004 and stages FIN-005 / TRUST-003 integrations where applicable; #310 additionally requires PRICE-001 and FIN-004 source reconciliation. ORDER-002, PRICE-001 and PLAT-001 are existing implementation foundations, but their feature records remain unaccepted until their own evidence review. TRUST-003 is not yet available; FIN-006 must keep its dispute/evidence integration staged until that dependency is delivered. FIN-008 must not absorb or duplicate the implementation responsibilities of FIN-005/006/007.

### Existing-foundation verification gap

The production behavior gap exposed during that test review is separately tracked by [#373](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/373): verified provider webhooks must atomically persist/deduplicate the receipt and apply the matching payment-operation transition with one immutable audit event. #326 remains test-only; it must not simulate or implement this missing handler.

The test-only concurrency/replay evidence tracked by [#326](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/326) was merged in [PR #411](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/411) (merge commit `85a236c2d7b17b62f7c33e08cd7ebfc59b42c2ee`). It covers concurrent journal reversal, same-key and changed-payload journal posting, commit rollback, payment-operation idempotency races, duplicate/changed-payload webhook receipt races, terminal outcome protection, timeout-after-effect recovery and reconciliation non-mutation. This closes the tracked test-only gap; maintainer review of the evidence is still required. Keep FIN-001–004 `passes=false` until that review and all required acceptance evidence are recorded. PR #411 explicitly does not implement the production webhook-to-payment application handler; that remains #373.

### Financial and operational safety gates

- Every financial amount remains an integer minor-unit value with explicit ISO currency; no floating-point money.
- Journal/entry history is immutable and balanced per currency. Never edit a posted journal; use a linked compensating reversal.
- Idempotency is enforced at each business/provider boundary. Same key and canonical payload replays; changed payload conflicts. Unknown external outcomes remain unknown until authoritative reconciliation.
- Reconciliation reports discrepancies and never silently creates or changes ledger postings.
- Provider adapters remain deterministic fakes/offline contracts in this delivery. No live credentials, provider activation, capture, transfer, refund submission or real-money movement is enabled by these feature issues.
- Escrow/hold transitions require the owning order/application service's completion and approval guard plus explicit versioned adopter policy. No default expiry, legal escrow rule or client-supplied policy is permitted.
- Tax rates/classifications, invoice legal wording, commission/reward/penalty/coupon values, expiry periods, fraud thresholds and adverse-decision policies are adopter-supplied decisions. Missing or ambiguous policy fails closed.
- Fraud signals are explainable decision support. Consequential holds, payout denials, refund liability and chargeback outcomes require authorized human review and auditable reasons.
- Production enablement is a separate adopter/provider/security/legal readiness decision; a merged fake adapter or market configuration is not authorization to move funds.
