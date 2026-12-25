# Add a Database Migration

## When
A schema change is required.

## Steps
1. Identify the owning module and data owner.
2. Prefer additive, backward-compatible expand/contract migrations.
3. Define indexes and constraints from query and integrity requirements.
4. Estimate lock and table-rewrite risk for production-sized data.
5. Include rollback/recovery notes; never assume destructive rollback is safe.
6. Update schema contracts and integration tests.
7. Require independent human review for destructive or data-loss migrations and for any financial-ledger migration that enables production provider wiring, capture, refund, settlement, or other real-money movement. For a non-production financial-ledger schema change that explicitly does not enable a production provider or move funds, the maintainer may delegate the technical migration review to the AI operator in the task. Record that delegation in the PR, require a documented independent review of schema invariants, lock/rollback risk, migration ordering, and exact-head test evidence, and keep all required CI and branch protections. Delegated review is not permission to self-approve, bypass checks, or enable production money movement.

## Verify
Run migration tests against the supported PostgreSQL version and `make verify-full`. Record execution and rollback considerations in the PR.
