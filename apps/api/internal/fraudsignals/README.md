# Fraud and leakage signal boundary (AI-008)

This package defines a tenant/order-scoped, evidence-grounded advisory contract. It validates deterministic feature contributions and can optionally attach a confidence assessment from an explicitly configured model. It does not retrieve operational records, calculate a fraud score, move money, block payments, suspend accounts, resolve disputes or take any consequential action.

## Trust and source boundaries

- Every evidence reference is bound to the same tenant and order as the signal, has a source version/hash and observation window, and carries an explicit validity deadline. Expired, future, malformed or cross-tenant evidence is rejected.
- Payment-operation and ledger-journal evidence additionally requires verified source attribution. The service requires an EvidenceVerifier that resolves each source through its owning module and checks tenant/order attribution, source version/hash and validity; the caller-supplied `AttributionVerified` flag is never accepted as proof by itself. ADR 0006 documents that current payment operations and ledger journals do not yet carry tenant/order attribution; do not infer it from approximate matching, amount, description, customer identity or timestamps. Until an authoritative source contract exists, such records cannot be used as evidence.
- Only bounded, minimized evidence metadata and deterministic feature contributions enter the model boundary. Context and feature explanations are redacted before inference; redaction failure prevents invocation.
- Model output is strict JSON containing confidence only. Unknown fields (including actions, risk labels, amounts and decision fields) are rejected. The model cannot create features, evidence references or decisions.
- Provider inference is disabled unless provider, model, exact model version, prompt version and schema version are all explicitly configured. Disabled inference returns a deterministic-only signal and never invokes a model.
- Every signal requires human review. The type has no action or mutation capability.

## Evaluation governance

`golden/v1/dataset.json` is a synthetic, versioned contract fixture. It contains no customer/payment records and does not establish model accuracy or real-world fraud performance. The offline evaluator reports precision/recall, lists every false-positive case for review and fails closed on false positives, false negatives or critical regressions. `false_positive_review_version` versions the review contract; it is not evidence that a human has reviewed a production false positive.

Run from `apps/api`:

```sh
go test ./internal/fraudsignals
```

Tests are deterministic and offline. No live provider credentials, paid models, production data or network access are required.

## Explicitly not complete

This is an initial contract/evaluation slice, not a production fraud detector. It does not supply production deterministic rules, source adapters, thresholds, policy decisions, a real-world labeled dataset, operator review UI or a provider integration. Those require the TRUST-003 and finance source contracts, maintainer-approved policy, and separate exact-head evaluation evidence. No feature acceptance flag is changed by this package.


## Integration rule

Consumers must resolve evidence through the owning module's verifier before treating a signal as reviewable. A caller-provided attribution flag, amount match, customer match or timestamp similarity is not evidence. Until an authoritative tenant/order attribution source exists for a payment operation or ledger journal, that source is ineligible for a fraud signal. The package exports advisory data only; it has no route, persistence, payment mutation or account-action capability.
