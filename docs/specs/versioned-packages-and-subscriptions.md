# Versioned Packages and Customer-Authorized Subscriptions

**Feature:** PRICE-004  
**Implementation tracking:** [Issue #340](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/340)  
**Acceptance record:** [Issue #1019](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/1019)  
**Status:** PRICE-004 module-private package/subscription lifecycle and migration-067 identity guard are implemented, verified and maintainer-accepted via Issue #1019 (2026-12-26). Public HTTP/OpenAPI/event integration, live payment execution and production activation remain deferred.  
**Dependencies:** [#228](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/228), [#243](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/243), Finance specification and [#10](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/10)

This document remains the design contract. The module-private implementation and migration 066 are merged in [PR #801](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/801) at protected `main` SHA `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf`. Dependencies #228 and #243 are merged and reconciled against current `main`; coordinator approval for migration 066 is recorded in [issue #232 comment #7655206503](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-7655206503), and the shared queue reconciliation is merged in [PR #800](https://github.com/mojtaba-arvin/ai-service-marketplace/pull/800). PR #801's merge did not constitute maintainer acceptance; the separate evidence-based acceptance decision is recorded in Issue #1019. The post-merge referenced-price-menu identity gap is tracked separately by [Issue #804](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/804); migration 067 is allocated exclusively to #804 by the coordinator decision in #232, merged through PR #806 at `4b9e3d272390d0de6b31e9bb02183da5e14ff556`. PR #817 merged the migration-067 identity guard and its single runner registration. Migration 068 is allocated to #314 through PR #839; migration 069 is allocated to #850 through PR #851; migration 070 is reserved exclusively for Growth recurrence work in Issue #287 by coordinator Issue #232; migration 071+ remains unallocated.

## 1. Goals and non-goals

Deliver immutable, versioned service packages; customer-authorized subscriptions whose commercial terms are immutable snapshots; guarded and idempotent lifecycle transitions; append-only audit; and tenant-scoped entitlements derived from the approved snapshot.

Billing remains disabled. This feature does not implement payment collection, charges, captures, refunds, ledger postings, production PSP integration, automatic renewals by charge, or real-money movement. A fake adapter is test-only and must never be treated as a production capability.

Do not duplicate PRICE-001–003 price menus, immutable price versions, quotes, or approved variations. Reuse their published contracts. Finance remains the sole owner of payment operations and ledger semantics. Shared HTTP/OpenAPI registration and downstream event contracts remain owned by the shared integration process (#232).

## 2. Ownership and integration boundaries

| Concern | Owner | PRICE-004 rule |
|---|---|---|
| Catalog identity, category lifecycle and market visibility | Catalog / #228 | Reference canonical IDs; re-check current availability when publishing/enrolling |
| Price menu, immutable price version, quote and variation | Pricing / #243 (PRICE-001–003) | Reference exact immutable version; do not copy pricing logic or create another price catalog |
| Package definitions and subscription commercial snapshot | Pricing / PRICE-004 / #340 | Own package versions and subscription snapshot |
| Recurring service occurrence generation | Growth / #287 (GROW-002) | Growth owns recurrence cursor and scheduled-order generation; consume PRICE-004 package/subscription contracts |
| Orders and scheduled-order lifecycle | Orders / #8 and #244 | Use the Orders application contract; do not create orders in this module |
| Payment operation, provider adapter, ledger and reconciliation | Finance / #10 | No direct ledger/payment implementation in PRICE-004 |
| Shared HTTP, OpenAPI, public schemas, shared store and event integration | #232 | Submit a bounded integration proposal; do not modify shared paths without explicit ownership |
| Identity and authorization | Identity / existing actor contracts | Derive actor from authenticated context; enforce tenant and ownership in the transaction |

The existing Growth issue #287 already assigns package/plan definitions and immutable commercial snapshots to PRICE-004, while Growth owns recurrence scheduling. Keep this boundary explicit to avoid a second subscription or pricing model.

## 3. Domain model

The following logical records are implemented in the module-private PRICE-004 implementation merged in PR #801. Migration 066 and its runner registration use the coordinator-approved exclusive allocation. This section does not authorize shared HTTP/OpenAPI or downstream event changes.

### 3.1 Service package

A package has a stable identity and one or more immutable versions.

A published package version pins:
- package ID and monotonically increasing version number;
- canonical catalog category/service identity and market scope;
- exact immutable price-version reference from PRICE-001;
- integer `amount_minor` and explicit ISO currency copied for reproducibility;
- billing interval as a bounded, validated value (not a charge instruction);
- entitlement rules, quantities, units and any explicit limits;
- publication actor and timestamp, plus canonical content fingerprint.

Drafts may be edited only before publication. Publication is one-way. A published version and its entitlement rules cannot be updated or deleted. A change creates a new version. Version allocation must be serialized per package and protected by a database uniqueness constraint.

The copied amount/currency fields are a snapshot of the referenced price version, not a second price source. Validate that the reference and copied values match at publication and enrollment. Currency must be explicit and valid for the selected market configuration; do not invent conversion or rounding policy.

### 3.2 Subscription enrollment snapshot

Enrollment starts in `pending_approval`. Before asking for consent, build a canonical immutable enrollment snapshot containing:
- customer, tenant and market scope from trusted server-side identity/context;
- package ID and exact published package-version ID;
- exact PRICE-001 price-version ID;
- integer amount minor units, explicit currency and billing interval;
- canonical entitlement snapshot;
- snapshot schema version and cryptographic content fingerprint;
- creation time and approval expiry.

Persist the exact terms shown to the customer. A later package publication, price change, market configuration change, or entitlement rule change must not mutate an existing snapshot.

### 3.3 Customer approval

Approval is a distinct, authenticated customer command. It must bind to the exact snapshot fingerprint and version IDs shown at enrollment. Approval and the transition to `active` occur atomically with the immutable approval record and audit event.

Reject stale, expired, changed, or mismatched approval payloads. A customer must re-enroll and explicitly approve new terms. Prior orders, quotes, saved payment methods, provider state, marketing consent, or silence are not approval.

### 3.4 Subscription and audit records

A subscription stores its current lifecycle state and immutable snapshot reference. Each accepted transition appends an immutable record with:
- subscription ID, previous state and new state;
- command type and canonical command fingerprint;
- authenticated actor identity, role and tenant;
- reason/provenance when required by policy;
- idempotency key and stable result reference;
- timestamp and correlation/causation references where available.

State update, transition record, idempotency outcome and audit event commit in one database transaction. Enforce append-only behavior in the database, not only in application code. Do not update/delete historical snapshots, approvals or audit rows.

### 3.5 Derived entitlements

Entitlements are a projection of the exact approved subscription snapshot plus lifecycle state. They are not independently editable grants and must never be read from the latest package version.

- `active`: expose only entitlements in the approved snapshot, within its tenant/customer scope.
- `pending_approval`, `paused`, `cancelled`, `rejected`, `expired`: expose no active entitlement.
- Every entitlement lookup enforces tenant and customer authorization.
- Projection must be deterministic and safe under replay; no cross-tenant joins or fallback to current package rules.

## 4. Lifecycle state graph

```mermaid
stateDiagram-v2
    [*] --> pending_approval: Create enrollment
    pending_approval --> active: Explicit current customer approval
    pending_approval --> rejected: Customer rejects
    pending_approval --> expired: Approval window expires
    pending_approval --> cancelled: Authorized cancellation
    active --> paused: Authorized pause
    active --> cancelled: Authorized cancellation
    paused --> active: Authorized resume
    paused --> cancelled: Authorized cancellation
    rejected --> [*]
    expired --> [*]
    cancelled --> [*]
```

Terminal states are `rejected`, `expired` and `cancelled`. No implicit transition from a terminal state is permitted. A new enrollment creates a new subscription identity.

Repeated commands must have deterministic semantics. Exact idempotent replay returns the original outcome. A new idempotency key for an already-satisfied transition may return a typed no-op/conflict according to the final API contract, but must not fabricate another transition event. Resume restores only the existing approved snapshot; it does not fetch current package terms or trigger billing.

## 5. Authorization, idempotency and concurrency

- Obtain actor identity, role and tenant from the authenticated request context; never trust client-supplied ownership fields.
- Package publication requires the existing platform catalog-management capability, checked in the same transaction as the write.
- Enrollment and customer approval require the authenticated customer to own the target customer/tenant scope.
- Pause/resume/cancel require the subscription owner or a narrowly scoped operator capability; operator actions require provenance/reason where policy specifies.
- Scope idempotency keys by actor/tenant and command aggregate. Store a canonical payload fingerprint and durable outcome.
- Same key + same canonical payload replays the original result. Same key + different payload returns conflict.
- Serialize package version allocation and subscription transitions with row-level locks or an equivalent database serialization strategy. Back this with unique constraints.
- Ensure stale approval is checked while holding the relevant locks and in the same transaction as activation.
- Avoid holding database locks across external calls. PRICE-004 has no external side effect.

## 6. Billing boundary

Persist only auditable schedule/attempt intent needed by the product contract: subscription, period identity, integer minor-unit amount, explicit currency, due/eligibility metadata, idempotency identity and outcome provenance. A schedule is not authorization to charge.

Billing attempt execution must fail closed unless a separately approved and explicitly enabled production payment adapter exists. This feature must not supply that approval or enablement. The local fake adapter is deterministic, offline and test-only. It must not read live credentials, make network calls, create Finance payment operations, post ledger entries, or move money.

Preserve `unknown` when an adapter outcome is indeterminate. Never interpret timeout as decline/failure and never retry with a new idempotency key. No automatic charge is implied by enrollment, activation, pause/resume, renewal schedule creation or entitlement evaluation. Finance owns any future payment operation and ledger integration.

## 7. Persistence and migration requirements

Implementation may add module-private package/subscription tables and narrowly scoped indexes/constraints after inspecting current migrations and #232's queue. Do not modify shared migration ownership or create duplicate shared tables.

### 7.1 Referenced price-menu identity — follow-up #804

The stable identity of a referenced `service_price_menus` row is part of every immutable price/package/subscription record that resolves through it. Once either `service_price_versions.menu_id` or `service_packages.price_menu_id` references a menu, its `category_id` and `service_code` must not change. A different category/service identity requires a new price menu; it must not rewrite the identity returned for historical price versions, package versions or subscriptions.

Issue #804 owns this bounded integrity follow-up. The intended database contract is:

- Reject `UPDATE` of `service_price_menus.category_id` or `service_code` when either `service_price_versions` or `service_packages` already references that menu.
- Serialize the reference-creation race: `BEFORE INSERT` guards on both `service_price_versions` and `service_packages` acquire a `FOR SHARE` lock on the referenced menu row. The menu identity update takes the conflicting row lock before checking references, so an insert and identity change cannot both commit based on an empty-reference observation.
- Leave unrelated menu updates, including `active_version_id`, unaffected unless a separate invariant requires otherwise.
- Test both reference paths, both identity columns, unchanged-identity updates, and both concurrent orderings (reference insert first and identity update first) using real PostgreSQL.
- Prefer the database guard over duplicate snapshot columns. Add snapshot columns only if tests prove the trigger/locking contract cannot preserve historical identity; do not implement both without evidence.

Migration `067_service_package_menu_identity_guard.sql` was requested exclusively for #804 in [coordinator issue #232 comment #7655993371](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-7655993371), with the concurrency clarification in [comment #7656013440](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/232#issuecomment-7656013440). **Allocation complete**: PR #806 merged the #232 coordinator decision, reserving migration 067 exclusively for #804. **Implementation is now merged on protected `main` through PR #817** at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`; the migration is registered exactly once in `apps/api/cmd/migrate/main.go` and referenced exactly once by the PostgreSQL test fixture. The implementation is on protected main. Migration 068 is allocated to #314/PR #839; migration 069 is allocated to #850/PR #851; migration 070 is reserved exclusively for Growth recurrence work in Issue #287 by coordinator Issue #232; migration 071+ remains unallocated.


### Implementation status — merged on main

- PR #817 merged the bounded identity guard by squash at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`; its four-file diff added the migration, one runner registration, PostgreSQL fixture application and dedicated concurrency/immutability tests.
- The migration prevents changing a referenced `service_price_menus.category_id/service_code` identity after either `service_price_versions` or `service_packages` references the menu. Reference INSERT guards acquire `FOR SHARE`; the identity UPDATE takes the conflicting row lock before checking both reference tables.
- PostgreSQL tests cover both reference tables, both concurrent insert/update orderings, identity immutability, unchanged-identity updates and the unrelated `active_version_id` update. The migration runner and test fixture each reference migration 067 exactly once.
- Exact-head PR CI [#49137434420](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49137434420), Gateway GH-001 `workflow_dispatch.verify_full=true` [#49137702777](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49137702777), and post-merge main CI/Security [#49138109325](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138109325) / [#49138109310](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/49138109310) passed.
- Migration 067 is one of 69 SQL migrations on main. It remains exclusively allocated to #804; migration 068 is allocated to #314/PR #839, migration 069 to #850/PR #851, and migration 070 is reserved exclusively for Growth recurrence work in Issue #287 by coordinator Issue #232; migration 071+ remains unallocated.
- PRICE-004 maintainer acceptance is recorded separately in Issue #1019 on 2026-12-26 after current-main review. `feature_list.json` contains 95 entries and five accepted pass flags (FIN-001–004 and PRICE-004). No live PSP, charge/capture/refund/payout, ledger posting, automatic renewal collection, or production activation is implied.
Required database invariants:
- unique (package_id, version_number);
- published package version immutable;
- unique and immutable enrollment snapshot per subscription;
- unique approval for the exact approval attempt/snapshot as appropriate;
- append-only transition/audit and billing-intent history;
- unique idempotency scope/key and persisted request fingerprint;
- valid positive integer minor units and explicit currency;
- valid state values and tenant/customer foreign-key consistency;
- no entitlement materialization that can outlive a non-active state.

Use restrictive foreign keys and database immutability triggers/permissions where supported. Migrations must be additive and reversible without destructive historical rewrite. Any shared schema/API/event need must be proposed to #232 before implementation.

## 8. Verification plan

Run real PostgreSQL integration tests (not SQLite substitutes) and deterministic offline fake-adapter contract tests.

| Area | Required cases |
|---|---|
| Package versions | create/draft/publish, monotonic version allocation under concurrency, immutable published rows, invalid market/currency |
| Pricing integration | exact PRICE-001 version reference, copied amount/currency equality, stale/inactive reference rejection, no duplicated pricing behavior |
| Snapshot and consent | exact terms fingerprint, explicit approval, stale/expired/changed approval rejection, prior order/payment method does not imply consent |
| Authorization | wrong customer, wrong tenant, unprivileged operator, missing capability, cross-tenant reads |
| Lifecycle | every allowed/denied edge, terminal-state behavior, repeated transition semantics |
| Idempotency | exact replay, changed-payload conflict, concurrent same-key enrollment and transition |
| Concurrency | approval vs expiry/cancel, pause vs resume, cancel vs resume, concurrent package publication |
| Audit and immutability | atomic state+audit commit, rollback on audit failure, direct UPDATE/DELETE rejected |
| Entitlements | active snapshot only; no access while pending/paused/terminal; no cross-tenant leakage; package changes do not reprice |
| Billing | disabled-by-default, fake adapter offline, no credential/network/ledger/PSP side effect, unknown outcome preserved, stable idempotency |

Required commands after implementation:
- `make verify`
- `make verify-full` when migrations or integration behavior change
- targeted PostgreSQL tests with the repository's `TEST_DATABASE_URL` harness
- fake-adapter contract tests with network access and live credentials absent

Record exact commit SHA and exact-head CI, Security and Work Item Guard results. A merged PR is not feature acceptance. Do not change any other `feature_list.json` acceptance fields; PRICE-004 acceptance is recorded separately through Issue #1019.

## 9. Implementation sequence and gates

1. **Dependency gate — complete:** #255 for #228 and #243 PRICE-001–003 are merged; catalog visibility and immutable price-version contracts were reconciled against current `main` before implementation.
2. **Contract gate — complete for module-private scope:** #232 approved migration 066 exclusively for #340 (comment #7655206503); PR #800 merged the shared queue reconciliation. No public API/OpenAPI/event surface is added by PRICE-004.
3. **Package versions — merged in PR #801:** package draft/publication, immutable versions, command idempotency, authorization and PostgreSQL tests.
4. **Enrollment and approval — merged in PR #801:** canonical snapshot, explicit customer approval, stale approval rejection and idempotency.
5. **Lifecycle and audit — merged in PR #801:** guarded transitions, serialization, append-only records and concurrency/rollback tests.
6. **Entitlements — merged in PR #801:** tenant-scoped derived projection and consistency tests.
7. **Billing intent boundary — merged in PR #801:** disabled-by-default intent/outcome boundary, source-scoped unknown outcomes and offline fake tests; no real payment integration.
8. **Post-merge verification and maintainer acceptance — complete:** the separate #804 identity guard is merged through PR #817 under the migration-067 allocation; exact-head/Gateway/post-merge CI and Security evidence passed. The maintainer rechecked current-main code and PostgreSQL evidence; the PRICE-004 acceptance decision is recorded separately in Issue #1019. A merged PR alone was not treated as acceptance.

Steps 1 and 2 were satisfied before implementation began. PR #801 merged at `1c66b3d4bb6bd3fcede27c00db5cdc2768defcdf`; its merge is not feature acceptance. Issue #340 is closed as implementation-complete; PRICE-004 maintainer acceptance is recorded separately in Issue #1019. The separate #804 integrity follow-up is implemented on main through PR #817 at `96e94bf6f2c871372e596e7cdda3fdbf5de23291`; PR #804/#813 remain closed historical records and child Issue #812 is closed. Migration 067 remains exclusively allocated to #804 by PR #806; migration 068 is allocated to #314/PR #839, migration 069 to #850/PR #851, and migration 070 is reserved exclusively for Growth recurrence work in Issue #287 by coordinator Issue #232; migration 071+ remains unallocated. This acceptance update changes only PRICE-004; all other feature acceptance fields remain unchanged.

## 10. Explicitly deferred

- Production payment adapter approval or activation.
- Live PSP credentials, charges, captures, refunds, payouts or ledger postings.
- Automatic recurring charges or autonomous renewal collection.
- Shared HTTP/OpenAPI registration and downstream event changes without #232 coordination.
- Recurrence occurrence generation and scheduled-order creation, which belong to Growth #287 and Orders.
- Invented tax, legal, retention, refund, cancellation-fee or billing retry policy.
- Further `feature_list.json` acceptance changes outside PRICE-004 require a separate maintainer evidence review.
