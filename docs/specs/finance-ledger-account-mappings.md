# Finance ledger account mappings

- Status: implemented and merged; Issue #596 is closed and migration 043 is registered in the production migration runner
- Migration: `043_finance_ledger_account_mappings.sql`
- Related: #232, #009, #031, #032, #040, #041, #042, #043, #044, #596, #597

## Mapping contract

A mapping is exact and tenant-scoped by `(tenant_id, market_id, currency, kind, value_class)`. Supported rule kinds are the explicit Finance rule kinds: commission, reward, penalty, coupon and credit. The ledger mapping value class is `cash` only. Non-cash entitlements are not represented by ledger accounts and remain outside this contract.

Every mapping names two different, existing ledger accounts. The debit account must be enabled, use the exact currency and have debit normal balance; the credit account must be enabled, use the exact currency and have credit normal balance. Both account references are composite foreign keys to the global chart of accounts. The mapping row supplies the tenant scope; no tenant or account code is inferred.

There are no defaults, wildcards, fallback keys or market-wide shared mappings. A unique partial index permits only one active mapping per exact key. Concurrent creation is serialized by the database uniqueness constraint.

## Authorization and lifecycle

Create and disable require an active same-tenant operator membership plus the separate explicit `finance:accounts:manage` grant, checked in the same transaction as the protected write. Creation records the actor and reason. A mapping definition is immutable; the only allowed update is a one-way active-to-disabled transition with actor, timestamp and reason. A replacement receives a new opaque ID. Mapping and audit rows cannot be deleted or truncated.

The append-only event table records created/disabled before/after state. The migration's database trigger validates market currency and both account states at insert time. Resolution rechecks the exact market/currency and both accounts' enabled state and normal balances while holding `FOR SHARE` locks. A missing, disabled, stale or ambiguous mapping fails closed.

A market may be disabled after existing obligations were created. Existing settlement may still use an explicit mapping as long as the market row remains and its currency matches; market disablement is not used as a retroactive settlement block.

## Integration boundary

`ResolveFinanceLedgerAccountMappingTx` is the transaction-bound resolver for #597 to call in the same transaction as cash application and journal posting. This issue does not select account codes, define tax/commission policy, move funds, create applications, or add HTTP routes. #232 owns the shared OpenAPI grant-action enum update for `finance:accounts:manage`; #598 owns Finance route/OpenAPI operations. No feature acceptance flag is changed.

## Rollback

Migration 043 is additive and forward-only. Rollback is application-first: disable mapping creation and consumers, retain mappings and immutable audit events, and do not rewrite historical ledger journals. Physical table removal requires a separate reviewed retirement migration after proving no application, settlement or audit dependencies remain.
