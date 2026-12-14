# Ledger-backed finance metric contract v1

Status: reporting contract definition; source-event coverage, projection and finance-specific authorization tests remain pending.

Parent: #87 and ADR 0006. Analytics owns a read-only projection; Finance owns ledger source events and account classification.

## Global invariants

- Analytics consumes immutable, tenant-scoped journal-posted and journal-reversed facts. It never writes, posts, settles, reconciles or mutates money.
- The authoritative source is the posted journal/entry identity and explicit order/payment attribution. Do not count both a payment representation and its journal representation as separate financial facts.
- Use integer minor units and explicit ISO currency. Never aggregate unlike currencies.
- Every amount must map to an explicitly classified ledger account and posting semantic. Unknown account classes, unattributed journals and mismatched tenant/order/currency/amount are excluded with visible counts and reasons.
- Tenant and organization/property attribution follows validated order -> organization/property -> payment/journal references only. Never infer attribution from identity, amount, timestamp or descriptions.
- Reversals are signed compensating facts linked to original journal/entry IDs. Never rewrite historical postings.

## Metric contracts

### Gross customer-billable amount
- Value: sum of eligible posted customer receivable/billable journal entry amounts under the approved account-class mapping, net of linked compensating reversals.
- Denominator: none; report as a currency-specific amount, not a rate.
- Cohort: accounting period of the source journal posting/effective date as defined by Finance's ledger contract.
- Exclude unposted drafts, unknown account classes, ambiguous order/payment attribution and cross-tenant references.

### Marketplace fee/revenue
- Value: sum of posted marketplace-fee revenue entries from explicitly mapped fee accounts, net of linked reversals.
- Denominator: none. Do not derive fees by applying a current percentage to historical gross amounts.
- Report gross and reversed components separately so netting is auditable.

### Refunds and reversals
- Value: sum of posted refund/compensating entries, linked to their original payment/journal source and represented with signed minor units.
- Denominator: none. Refunds are not inferred from payment status or mutable balance tables.
- A reversal must reference the original journal/entry and preserve original currency, tenant and attribution; mismatches are quarantined.

### Provider payable
- Value: sum of posted provider-payable liability entries under the explicit account mapping, net of linked compensating reversals.
- Denominator: none. Do not infer payable from order price, provider assignment or payment capture.

### Net settlement
- Value: sum of posted settlement journal entries for the specified settlement account and currency, linked to their source obligations and settlement identifiers.
- Denominator: none. Do not conflate provider payable, cash movement and marketplace revenue.

## Period and late-posting policy

- Use the ledger's authoritative posting/effective timestamp and accounting-period assignment; preserve both source occurred_at and ingestion provenance.
- Finance does not inherit the 72-hour order_funnel/provider_supply watermark. A late journal posting or reversal is an auditable fact in its authoritative accounting period and must trigger deterministic recomputation of every affected period.
- A period is not certified closed by analytics. If Finance supplies an explicit close/freeze event and a controlled adjustment-period contract, analytics may report that status; until then the period remains revisable.
- Never rewrite prior facts or silently backdate a correction. Corrections are new linked journal facts. Do not claim financial close, tax compliance or reconciliation certification.

## Acceptance evidence

PostgreSQL/property tests: balanced source journals, idempotent duplicates, linked reversals, late postings, currency separation, missing/ambiguous attribution and tenant isolation. Reconcile every aggregate to deterministic eligible journal/entry IDs and exact minor-unit totals. Prove no operational payment or mutable balance table is queried. Add finance-specific authorization and no-store API tests.

## Hard dependencies

FIN-001/FIN-002 ledger invariants; FIN-003/FIN-004 payment/reconciliation contracts; #10 finance/ledger verification; #57 order/tenant verification; ADR 0006; #87 canonical tenant-scoped ledger events. Organization/property reporting additionally requires #88 B2B attribution. No invoice issuance, payment execution, tax inference or financial-close certification is included.