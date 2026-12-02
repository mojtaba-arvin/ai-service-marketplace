# Finance case settlement mappings

This contract is separate from the finance rule-effect cash mappings. It selects the exact ledger accounts used to reconcile a provider-confirmed finance case; it does not submit payouts, refunds or chargebacks and does not move money.

## Mapping identity

Ordinary mappings are tenant-scoped and keyed by the exact tuple:

`(tenant_id, market_id, currency, case_type)`

There is at most one active mapping for that tuple. A mapping is immutable after creation and can only be disabled once. Replacements receive a new ID; historical links keep the old mapping ID.

Payout-reversal mappings are the deliberate exception to the ordinary key: they are keyed by the same tuple plus `reverses_mapping_id`, because each reversal must reference the exact original payout mapping. Their debit and credit account IDs and semantic roles must be the exact inverse of that original payout mapping. This prevents a later payout mapping from silently changing the accounts used to reverse an older payout.

## Case-type account semantics

The adopter supplies explicit `ledger_accounts.id` values and explicit semantic roles. Account codes are not inferred from names, prefixes or defaults. The resolver locks the mapping, market and both ledger accounts in the reconciliation transaction and revalidates enabled state, currency and normal balance.

| Case type | Debit role / normal balance | Credit role / normal balance |
|---|---|---|
| `payout` | Professional payable liability / credit | Cash or processor-clearing asset / debit |
| `refund` | Sales returns/contra-revenue or approved refund expense / debit | Cash or processor-clearing asset / debit |
| `chargeback` | Chargeback expense / debit | Cash or processor-clearing asset / debit |
| `payout_reversal` | Exact original cash/clearing account / debit | Exact original professional-payable account / credit |

The semantic role is an explicit operator-approved mapping assertion; the resolver additionally verifies the referenced account's enabled state, currency and expected normal balance. No fallback or wildcard mapping exists.

## Authorization and lifecycle

Create and disable require the dedicated `finance:case:settlement-mappings:manage` operator grant. It is distinct from `finance:accounts:manage` and `finance:case:manage`, and is never auto-granted. Disabling is one-way. Mapping definitions and mapping events are append-only; create/disable events are written by database triggers.

## Reconciliation

Reconciliation derives the market from the persisted order's country/market attribution, resolves the exact tenant/market/currency/case-type mapping, and locks it and its accounts in the same transaction that checks the journal. The journal must contain exactly two lines: one debit to the configured debit account and one credit to the configured credit account, each for the exact case amount and currency.

For payout reversal, the original payout case must already be reconciled with a recorded settlement mapping. The reversal mapping must reference that exact mapping, use its exact accounts in reverse, and the compensating journal must reference the original payout journal. Historical payout links without mapping provenance fail closed; there is no guessed backfill.

Missing, disabled, stale, cross-tenant, account-role, account-currency, amount, journal-line or reversal mismatches are recorded as durable reconciliation evidence and do not create a ledger link or reconcile the case.

No provider submission, payout/refund/chargeback execution, real-money movement, or external network action is enabled by this contract.


## Chargeback terminal reversal

A chargeback that is later withdrawn or won requires a separate explicit `chargeback_terminal_reversal` mapping. It is not the same as the original chargeback mapping and does not create a payment or move money.

The terminal reversal must:
- reference the exact original `chargeback` mapping through `reverses_mapping_id`;
- use the exact inverse account pair and roles: debit the original cash/clearing account and credit the original chargeback-expense account;
- match the original mapping's tenant, market and currency;
- use the corresponding normal-balance rules (both accounts have debit normal balances);
- be unique as the active terminal reversal for that original mapping;
- remain auditable and immutable after creation; replacement requires disabling the prior mapping and creating a new mapping ID.

The original mapping may be disabled for new chargebacks and still be referenced by a historical terminal reversal. The database trigger and repository resolver validate the original mapping under the same tenant and lock it while the reversal mapping is created/resolved.

A terminal outcome never releases reserved exposure by itself. #693 requires authenticated provider evidence and a separately reconciled journal linked to this mapping before exposure can be released. Migration 058 adds the mapping type and constraints; it does not backfill mappings or choose accounts.
