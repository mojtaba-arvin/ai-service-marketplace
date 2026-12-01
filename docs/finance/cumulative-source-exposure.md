# Cumulative source-capture exposure (FIN-007)

This is a pre-provider financial safety invariant for FIN-006 case tracking. It does not submit money operations, authorize provider execution, or make finance cases an available-balance ledger.

## One gross budget per immutable capture

For each immutable successful-capture row in `payment_order_attributions`, the maximum cumulative exposure is that row's authoritative `amount_minor` in its exact currency. Payout, refund and chargeback cases share this one gross cap. Partial cases aggregate by their actual minor-unit amount. No fee, commission, tax or lower net-available policy is inferred.

## Reservation rules

- A requested, accepted, pending, unknown, provider-confirmed or reconciled payout/refund/chargeback reserves its full case amount.
- A provider timeout or ambiguous result remains reserved until authenticated provider evidence or an authoritative read-only query resolves it.
- A payout/refund case in `failed` status releases its reservation only after authenticated provider evidence proves the operation failed without an external effect.
- Chargebacks remain reserved even when the generic case status is `failed`: the current case model cannot distinguish authoritative withdrawal/win/reversal evidence with its required journal. Do not infer release from a generic failed outcome.
- A payout reversal does not create positive exposure and offsets only its exact original reconciled payout amount. It frees capacity only after the reversal itself is authoritatively confirmed and reconciled to a compensating journal linked to that original payout/journal. Pending/unknown/failed reversals free no capacity. A reversal cannot offset refund or chargeback exposure.
- Same provider code/idempotency key plus identical request fingerprint returns the original case without reserving twice; changed request data conflicts.

## Transactional enforcement

`CreateFinanceCase` locks the immutable `payment_order_attributions` source row `FOR UPDATE`, resolves idempotency before reservation, and calculates the existing aggregate in the same PostgreSQL transaction. It rejects a request when the current reservation plus the new payout/refund/chargeback amount would exceed the captured amount. This serializes distinct provider idempotency keys against one source capture. Migration 054 adds only a covering index for the source-attribution/case-type/status aggregate; it adds no case columns or money-movement capability.

The exposure calculation is:

- Add payout and refund amounts unless their case status is `failed`.
- Add every chargeback amount, regardless of status, until the case model can represent the required authoritative release evidence.
- Subtract only reconciled payout-reversal amounts.
- Do not count a payout-reversal request as a positive exposure or as an offset before reconciliation.

## Operational boundary

FIN-006 remains case tracking, approval, read-only provider query, authenticated outcome recording and human journal reconciliation. This policy is required before any future live provider execution or available-balance calculation. It does not authorize either. Production provider credentials, external submissions and feature acceptance are unchanged.
