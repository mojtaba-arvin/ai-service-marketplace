# Full Product Engineering Roadmap

This roadmap delivers the complete open-source home-services marketplace defined in [Product Scope](product-scope.md). It is not an MVP definition, commercial launch calendar or restriction of product scope. Stages order dependencies and risk; every capability remains part of the intended product.

The issue tracker and feature_list.json are execution/acceptance sources of truth. This document groups work into outcomes.

## Outcomes

1. Adopters can configure, self-host, operate and extend the platform without mandatory vendor lock-in.
2. Customers and professionals complete the service lifecycle across web and mobile.
3. Operators, support and finance teams manage the marketplace safely and audibly.
4. The platform supports B2B/property maintenance and multiple markets through configuration/adapters.
5. AI improves intake, professional execution, support, trust and forecasting without taking consequential authority.
6. Data, security, privacy, reliability and operations are production-grade and verifiable.

## Workstreams

### W0 — Open-source engineering factory
Reproducible local environment; deterministic verification and full integration suite; module boundaries/ADRs/playbooks; OpenAPI/JSON Schema validation and client generation; test fixtures/fakes/migration tooling; CI/security/dependency/secret checks; issue/PR templates and release automation.
**Exit:** a new contributor can clone, bootstrap, verify and run the platform from documented steps.

### W1 — Identity, access and privacy (M1)
OTP and replaceable delivery adapters; optional email/Apple/Google identity; customer/pro/admin/support/finance/B2B roles; profiles, addresses, devices, sessions, trusted devices and abuse controls; consent, export, deletion/anonymization and audited access.
**Gate:** tenant isolation, session rotation/revocation, abuse tests and privacy lifecycle verified by automated tests and maintainer review.

### W2 — Catalog, service design and pricing (M2)
Admin-defined taxonomy/services; dynamic questionnaires; versioned price menus, multipliers and rules; immutable order price snapshots; packages/subscriptions; localized service×region SEO with reviewable AI drafting.
**Gate:** published versions immutable; historical orders retain price basis; forms are schema-validated.

### W3 — Customer and professional experiences (M3–M4)
Conversation/form/photo intake; structured extraction and clarifying questions; scheduling/urgency/estimates; tracking/ETA/masked communication; completion/variations/invoices/reviews/history/reorder/cancellation; professional onboarding/KYC/skills/academy/calendar/areas/offers/quotes/earnings/CRM/reports/offline workflows.
**Gate:** customer and professional web/mobile journeys, permissions, retries, offline sync and negative paths pass E2E.

**CLIENT-001 accepted (2027-01-01):** customer mobile authentication, visible catalog/questionnaire, scheduled orders, server-authoritative history/timeline, market-scoped geography, saved-address selection and encrypted idempotent offline queue are implemented. PR #1178 verifies Android emulator and iOS Simulator native secure-storage lifecycle; physical-device smoke testing remains optional.

**Order lifecycle status (2026-12-30):** ORDER-002 guarded internal lifecycle, ORDER-003 versioned cancellation outcomes, ORDER-004 authorized order history and ORDER-005 completion approval/safe reorder are implemented and accepted. ORDER-006 bilateral reviews are implemented in PR #1170, merged automatically to `main` as `54700d0c2e27b18afca3b2a76702893adcb311be`; exact-main verification run #52538032635 passed, and PR-head CodeQL checks passed. The maintainer acceptance record is being reconciled through child Issue #1182. Reviews remain tenant-scoped and abuse-resistant; no payment, settlement, paid inference, production provider or real-money behavior is enabled.

### W4 — Matching, dispatch and capacity (M5)
Explainable eligibility/ranking; broadcast/sequential/customer-choice; expiry/timeout/reassignment; cancellation recovery; capacity controls; demand/supply shortage forecasts.
**Gate:** concurrency, fairness policy, stale offers, reassignment and capacity invariants pass workload tests.

**DISP-004 status (2026-12-27):** core strategies and transactional reassignment shipped in merged PR #1112. The durable release-guard sequence is now on `main` in migrations 087–090. DISP-006 ranking in #331 remains Draft in PR #1113 and uses migration 091 after the merged 086–090 migrations; exact-head validation is pending.

### W5 — Payments, ledger and finance (M6)
**Feature acceptance status (2026-12-31):** FIN-001–008 are maintainer-accepted for their provider-neutral repository capabilities. Escrow holds, payout/refund/chargeback case tracking, invoice/tax records and commission/credit rules are implemented and tested; no production provider or real-money movement is enabled. #503 remains the adopter-owned issuer/numbering/tax-policy release gate.
Immutable balanced ledger; idempotent posting/replay/reversals; escrow/holds; commissions/rewards/penalties/credits; PSP adapters; payouts/refunds/chargebacks; invoices/tax/reconciliation; explainable payment fraud.
**Gate:** property-based balance tests, duplicate/timeout/replay recovery, reconciliation and maintainer review of automated finance evidence. Real funds remain disabled until adopter/provider/legal approvals.

### W6 — Trust, safety and communications (M7–M8)
KYC/credentials/background checks; periodic review/blocklists; SOS/trip sharing/emergency; insurance/claims; disputes/evidence/AI triage/human adjudication; moderation/audit; push/SMS/email/channels/preferences/consent/chat; support tickets/knowledge/AI suggestions.
**Gate:** least privilege, human escalation, audit and failure-safe notification behavior.

- **TRUST-004 — Privacy-preserving order contact relay (#322):** provider-neutral service, order-scoped resolver, purpose-specific customer/professional consent, transactional revalidation, metadata-only audit, revocation and retention cleanup are implemented in PR #1223. Production remains disabled until a real masked-relay provider adapter and approved consent policies are configured; no raw-contact fallback is permitted.

**Support acceptance (2027-01-01):** SUP-001–SUP-004 are maintainer-accepted. SUP-003's tenant-scoped approved knowledge base and SUP-004's operator-approved escalation workflow passed exact-head and post-merge CI/Security. The escalation request grant is separate, and request creation alone cannot mutate cases or notify customers.

- **Messaging acceptance:** MSG-001, MSG-002, MSG-003 and MSG-005 are maintainer-accepted after PostgreSQL outbox/consumer tests, notification adapter and preference integration, and current-consent enforcement. Notification delivery remains default-off with no production endpoint/credential or marketing producer. MSG-004 remains unaccepted. PR #1202 merged #1201's migration-100 durable message store, idempotency, bounded history, state-version binding and metadata-only audit; exact-head and post-merge CI/Security passed and the worker branch was deleted. Child #1203 / PR #1205 is terminal: transaction-bound Orders authorization, authenticated send/history routes, SSE reconnect and metadata-only outbox event are merged into protected `main`; exact-head and post-merge CI/Security passed, Issue #1203 is closed and its branch is deleted. Child #1208 / PR #1209 is terminal: migration 101 provides explicit reason-coded, expiring, idempotent per-order Support grants and append-only grant/revoke evidence. Support reads require the global `support:order_chat:read` action plus an active same-tenant order grant; sending additionally requires `support:order_chat:send` and `read_send`. The operator grant action is `order_chat:support:grant`. Support access preserves participant/lifecycle checks and is not role-only; Issue #1208 is closed and its branch is absent. Child #1210 / PR #1212 is terminal: PostgreSQL atomically enforces separately configured send and history/SSE-read quotas scoped by tenant, order, identity and operation; exact-head required checks and post-merge main CI passed, Issue #1210 is closed and its execution ref is absent. Child #1211 / PR #1213 is terminal: policy-bound order-chat cleanup uses persisted expiry and an explicit policy-version allowlist, bounded `FOR UPDATE SKIP LOCKED` deletion, transaction-local authorization, append-only metadata-only run evidence, dry-run/one-shot operation and disabled-by-default deployment. It merged into protected `main` at `d1b24309a6518429817102ddde67876f25200a2f`; Issue #1211 is closed and exact-head/post-merge checks passed. Child #1214 / PR #1215 is terminal: the PostgreSQL regression proves Support read-quota isolation from Customer and Professional identities and verifies authorization-before-quota after Support grant revocation. PR #1215 merged at `64dcf1310b8c38c8c0666b0a8c4af43fb76d38e0`; Issue #1214 is closed, exact-head CI #53131797357 / Security #53131797450 and post-merge CI #53132204825 / Security #53132204789 passed, and the execution branch was automatically deleted. MSG-004 feature acceptance and production provider activation remain separate gates. PR #1207 completed the Dependabot-only branch enforcement fix and passed post-merge CI/Security; PR #1204's dependency update is also merged. PR #1185 merged the #336 tracking slice, but #336 and AI-010 remain open for authoritative ETA/source and evaluation evidence. MSG-006 masked voice (#300) remains separate and unaccepted.

### W7 — Admin, operations and growth (M9–M10)
Guarded internal order state machine (ORDER-002), cancellation policy (ORDER-003), order history (ORDER-004) and work queues; people/market/finance/dispute management; pricing/campaign/policy/feature flags; step-up approvals; operations/supply/finance dashboards; SEO/content/referral/coupons/attribution/A-B/lifecycle.
**Gate:** operator actions are permissioned, auditable and measurable. ADMIN-002's exact-head lockfile-backed admin build lane passed in PR #1122; its feature acceptance remains blocked by ADMIN-001's required one-time deployment/operator bootstrap evidence, not by build-lane verification.

### W8 — B2B and subscriptions (M11)
**Foundation status (2026-12-31):** B2B-001 and B2B-002 organization/membership/property registry are maintainer-accepted. B2B-003 and consolidated billing remain gated on explicit order/property attribution, finance invariants and canonical event adoption; see ADR 0006 and Issues #57/#10/#87.
Organizations/memberships/properties; maintenance contracts/recurring work; consumption reporting/consolidated invoices; building-manager APIs/webhooks.
**Gate:** order/property attribution and finance/ledger gates pass before consolidated billing is enabled.

### W9 — Data and analytics (M12)
**Foundation status (2026-12-31):** AN-001 canonical event schema/validator CI and AN-002 funnel/provider-supply metrics are maintainer-accepted. Canonical order/cancellation/provider lifecycle producers and event-derived provider-supply projection are merged and tested. AN-003 replayable projections/warehouse export remains a separate unaccepted feature. External B2B webhook sink activation #626 remains adopter-owned and default-off; it does not block internal analytics software completion.
Canonical event taxonomy; compatibility policy; idempotent replayable projections; warehouse/export; funnel/supply/operations/finance/quality/experiment dashboards; leakage monitoring.
**Gate:** each metric has source, denominator, time window, privacy class and reproducible projection.

### W10 — Multi-market platform and compliance (M13)
Country/language/locale/currency/tax/timezone/RTL/address/hours/policy config; provider adapters; consent/privacy; secrets/KMS; observability; backup/restore/DR; audited feature flags and market activation.
**Gate:** configuration matrix, adapter contracts, privacy/security review and recovery rehearsal.

- **PLAT-005 accepted:** immutable exact market/locale/adapter capability matrix, typed fail-closed unknown-capability handling, and fixtures for currency, locale, IANA timezone, RTL direction and adapter availability. No provider is implicitly enabled.

### W11 — AI product capabilities (M14)
Intake Copilot; Pro Copilot; Dispute Triage; Support Copilot; explainable Leakage/Fraud Detector; Quality Score/coaching; Demand/ETA/Price Forecast.
**Gate:** per-capability golden evaluations, privacy redaction, provenance, cost limits, safe fallback and deterministic/human authority controls.

**AI-007 accepted (2027-01-01):** Support Copilot is API-only and advisory, with tenant/market/locale-scoped retrieval, exact citations, redaction, abstention and metadata-only audit. External inference remains disabled by default; no action-execution tools or autonomous case changes are available.

## Parallel execution

Split work into small issues/PRs by module and file ownership. Independent workstreams proceed concurrently; shared contracts, migrations and high-risk state machines use explicit dependency gates. CI is asynchronous: while one PR checks, work proceeds on independent tasks. A PR opening or workflow start is never completion evidence.

## Acceptance rules

- Every capability maps to a feature ID, module spec, tests/evaluation and dependencies.
- Required checks pass on exact PR head and after rebase on current main.
- Security, finance, identity, privacy, B2B attribution and safety require negative-path and maintainer review.
- Do not invent policy/retention periods, legal rules, fairness thresholds or regulated providers.
- The project maintainer sets `passes=true` and `verified_by` after reviewing implementation evidence, relevant automated tests, and exact-head required CI/security checks. No independent QA operator or external sign-off is required.
- progress.md records evidence/blockers; roadmap records intended outcomes, not optimistic completion.

## Current baseline

The repository has a Go/PostgreSQL modular-monolith foundation, customer/professional/operator web workflows, transactional events/outbox, ledger primitives, market configuration, B2B organization/property foundations and deployment/CI assets. These foundations do not mean the full product is complete. See [progress](progress.md), [feature inventory](../feature_list.json), [module specs](specs/README.md) and [GitHub Issues](https://github.com/mojtaba-arvin/ai-service-marketplace).

## Project acceptance policy

This project has no separate independent QA or acceptance role. The maintainer performs acceptance using code/implementation review, automated tests and evaluations, exact-head required CI/security checks, and recorded evidence. Do not create blockers or dependencies for an independent operator. This policy does not waive required tests, security gates, branch protection, or explicit adopter/legal/provider decisions.


## Identity & privacy — IDENT-010 implementation status (2026-12-27)

Implementation scope for parent Issue #640 is complete across the identity foundation and its child work:

- **Authentication abuse telemetry (#661):** merged PR #673. Finite-label in-process counters cover OTP/session/device/authz outcomes and refresh-token replay; the Prometheus endpoint is loopback-only. No PII/high-cardinality labels, raw tokens, phone numbers, request bodies or authentication-decision changes.
- **Adopter-governed retention and cleanup (#662):** merged PRs #880, #881, #882 and #929; migration 071 is registered. Policy evaluation fails closed without an explicit adopter policy. Preview is bounded/read-only/aggregate-only; the one-shot cleanup command requires explicit execution opt-in, uses bounded claims/leases and append-only outcomes, and rechecks dependencies under row locks.
- **Device security and privacy lifecycle (#233):** merged PR #1096 for session-bound device inventory/revocation, privacy export/deletion and provider-neutral attestation/step-up contracts. Missing production policy/provider configuration remains NOT-VERIFIED and fail-closed.
- **Identity/session foundation (#226):** closed and integrated.

No universal retention duration, jurisdictional policy, production scheduler, external monitoring provider, or feature acceptance state is inferred. The implementation is complete; production cleanup remains explicitly adopter-controlled.


### Professional Academy (PRO-ACADEMY / #714)

Implementation is merged and verified. PR #1129 delivered coordinator-allocated migrations 074 and 092, immutable localized module/assessment versions, publisher grants, tenant-bound learner routes, idempotent attempt persistence, private answer digests and Trust evidence submission. Passing attempts create review-required evidence only; Trust remains the sole authority for consent, review, expiry, revocation and dispatch eligibility. Restricted-category candidate selection, offer creation and offer acceptance all revalidate Trust eligibility.

Exact PR-head CI #52174833286 and post-merge main CI #52175411791 passed Repository Verification, Go race tests, PostgreSQL/browser/backup-restore E2E, production image builds, Full Compose and aggregate `verify`. Security runs #52174833395 and #52175411634 passed CodeQL and dependency review. Implementation issue #714 is closed.

The branch-policy consistency fix PR #1131 merged at main SHA `4e88ca1401d0a2ade90cc867edcd107b38ffdb31`, aligning the validator with Work Item Guard's narrowly scoped `docs/issue-N-acceptance` pattern. PRO-001 acceptance is recorded as `passes=true` in `feature_list.json` by protected-path PR #1130, based on the verified #714 implementation and exact main evidence; issue #341 is closed. No real-world credential issuance or external provider configuration is claimed. See [Professional Academy specification](specs/professional-academy.md) and [progress](progress.md).


### Finance invoice lifecycle (FIN-007 / #310)

The Finance-owned invoice snapshot and tax-rule persistence contracts (#712/#720) are merged. The operator invoice HTTP boundary (#753 / PR #1132) is merged and verified on main at `817f6c2210b351e64564d9f18bbaeb6954540e61`, including PostgreSQL/browser/backup-restore E2E, Go Race Detection, production API image and CodeQL checks.

Professional CRM request/read integration (#611) merged through PR #726 at `0952bfb6105cf7ef3614adf7452bc1dac47ddd66`; Issue #611 is closed. It reuses Finance-owned request persistence, limits professional access to the active, verified provider currently assigned to the exact order, and exposes immutable invoice snapshots/corrections as read-only. No tenant-wide Finance operator grants, migration or new permission identifiers were introduced.

**Release gate:** adopter-approved issuer/numbering/tax policy #503 remains absent. Missing policy or successful source attribution fails closed; this roadmap item does not authorize legal invoice issuance, tax defaults, production billing or real-money movement.

