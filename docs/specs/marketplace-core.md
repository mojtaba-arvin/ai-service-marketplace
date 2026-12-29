# M2–M5 — Catalog/Pricing, Customer Experience, Professional Workspace and Matching Specification

**Feature IDs:** CAT-001–CAT-006, PRICE-001–PRICE-004, ORDER-001–ORDER-007, DISP-001–DISP-006, PRO-001–PRO-003, CLIENT-001–CLIENT-002  
**Status:** repository contains foundational slices; full module scope and maintainer acceptance remain pending.

## Ownership and boundaries

- **Catalog and pricing (M2):** taxonomy, admin-defined services, versioned dynamic forms, service eligibility, immutable price versions, quotes, variations and market visibility. Sources: `catalog.go`, `providers.go`, `catalog_localization.go`, `pricing.go`, `quotes.go`, `variations.go`, and the `serviceforms` package.
- **Customer experience (M3):** customer-owned order aggregate, schedule/price snapshots, intake, state/timeline, cancellation, completion approval, reviews and reorder. Current sources include `scheduled_orders.go`, `store.go`, `cancellation.go` and `order_history.go`.
- **Professional workspace (M4):** professional profile, skills, availability, offers and fulfillment workflows. Current sources include `providers.go`, `availability.go` and `dispatch_offers.go`.
- **Matching and dispatch (M5):** deterministic candidate eligibility, bounded offer rounds, acceptance, booking and capacity foundations. Sources: `availability.go`, `dispatch_candidates.go`, `dispatch_offers.go`.

## Bilateral order reviews (ORDER-006)

Order participation and review-data ownership are separate boundaries:

- Orders owns order identity, tenant scope, customer identity, assigned professional identity, terminal completion eligibility, and the current dispute lifecycle state. Reviews consumes this information through a public application contract; it does not read or mutate private Orders tables or lifecycle internals.
- Trust/Reviews owns review records, moderation status, publication state, withdrawal, appeals, and reputation projections. The provider/customer experience may expose review entry points, but it does not own the underlying records.
- Only the customer and the professional assigned to the same tenant-scoped order may submit, one review per direction. The order must have reached a completed state; a disputed completed order may accept private submissions but cannot expose either side publicly while its lifecycle state is `DISPUTED`.
- Submission is idempotent by tenant, reviewer, order and idempotency key. A repeated key with the same normalized payload replays the original result; a changed payload conflicts. A unique tenant/order/direction constraint is the final concurrency guard.
- Reviews start pending moderation. Publication is bilateral: both sides must have submitted and passed moderation. Neither side sees the counterpart's content before the pair is eligible for release. If either review is withdrawn, hidden, or rejected, the pair remains unavailable publicly.
- An active `DISPUTED` order state suppresses public review visibility and reputation contribution, including for previously published reviews. `RESOLVED` removes that hold; the review projection is reconciled on the next participant/public read. This feature does not implement dispute adjudication.
- Reputation summaries include only published, moderation-approved pairs whose order is not currently disputed. The public provider view omits reviewer identity and all private evidence references; customer-side reviews are not publicly enumerable.
- V1 policy: overall rating 1–5; optional text up to 4,000 Unicode code points; up to five opaque private evidence references (8–200 characters); no additional dimensions unless explicitly configured by policy; no review expiry unless a positive review-window policy is explicitly configured.
- Moderation and appeal decisions require separate tenant-scoped operator grants, prohibit self-review, and append immutable audit events. Appeals are decided by an operator different from the appellant, reviewee, and original moderator. No AI-generated ratings or automatic punitive actions are permitted.
- Review audit records are internal trust records, not order-state events. This feature emits no new order-state or analytics/outbox events and does not change existing event payloads; analytics-facing review events remain gated by the canonical #87 contract.

## Data ownership

The owning module is responsible for its tables and migrations:
- Catalog: `service_categories`, `service_price_menus` relationships, provider skills/service areas, market visibility and translations.
- Pricing: `service_price_versions`, quote/variation and order-price revision tables.
- Orders: `orders`, cancellation policy/outcome and order history records.
- Dispatch: provider availability/bookings, dispatch rounds/offers/assignments.

The schema is PostgreSQL-first. Other modules must use application interfaces or versioned events rather than importing persistence internals.

## Public HTTP surface

Current browser/API surfaces provide initial catalog, customer order, professional offer and operator workflows. They are not the full customer/professional product surfaces described in Product Scope. The route surface is registered by `Handler.ServeHTTP` in `http.go`, with the existing MVP handlers in `mvp_http.go` and dedicated dispatch handlers in their owning files. Contract changes must update the OpenAPI artifact and E2E coverage together.

### Bilateral order review API (ORDER-006)

The source-aligned contract is `packages/contracts/openapi.v1.json`. The current HTTP surface is:

- `GET/POST /v1/customer/orders/{order_id}/reviews` — customer-owned review submission and pair visibility.
- `GET/POST /v1/professional/orders/{order_id}/reviews` — assigned professional's review submission and pair visibility.
- `POST /v1/customer/reviews/{review_id}/withdraw` and `POST /v1/professional/reviews/{review_id}/withdraw` — withdraw only the caller's own review.
- `POST /v1/customer/reviews/{review_id}/appeal` and `POST /v1/professional/reviews/{review_id}/appeal` — appeal only the caller's own hidden/rejected review.
- `GET /v1/operator/order-reviews` and `POST /v1/operator/order-reviews/{review_id}/moderation` — tenant-scoped moderation queue and approve/hide/reject decisions. Requires the explicit `trust:reviews:moderate` grant.
- `GET /v1/operator/order-review-appeals` and `POST /v1/operator/order-review-appeals/{appeal_id}/decision` — appeal queue and uphold/reverse decisions. Requires the separate `trust:reviews:appeal` grant; the deciding operator must differ from the appellant, reviewee, and original moderator.
- `GET /v1/providers/{provider_id}/reviews` — public provider projection. It contains customer-to-professional reviews only, with no reviewer identity or private evidence references.

Review submission requires `Idempotency-Key`; its uniqueness scope is tenant + order + reviewer + key. The normalized request hash rejects changed-payload replays, while a separate tenant/order/direction unique constraint enforces one review per side under concurrency. Each submission pins policy version `order-review-v1`; v1 accepts ratings 1–5, up to 4,000 Unicode code points of text and at most five opaque private evidence references. No dimensions or expiry window are enabled by default.

Both reviews remain private until both sides pass moderation. An active dispute allows private submissions but blocks pair publication and public reputation. A resolved dispute is reconciled on the next participant or public-provider read. Hiding or withdrawing either side suppresses the bilateral pair. The public projection includes only published, approved customer-to-professional reviews whose counterpart is also approved and published and whose current Orders context is completed and not disputed.

Trust/Reviews owns the append-only `order_review_events` history and appeal records. Orders supplies participant identity, tenant scope and current lifecycle state only through the narrow review-context application contract. Review operations do not mutate order state, emit order lifecycle events, or publish analytics/outbox events.


### Professional assigned-order projection (PRO-001 / DISP-003)

`GET /v1/professional/orders` returns accepted/in-progress orders assigned to the authenticated professional in the active tenant. Each order includes the existing order, schedule and service-area fields plus optional `assignment_id` and `offer_id` values read from the matching `dispatch_assignments` row. The join is constrained by both order ID and the order's currently assigned provider; the assignment table's unique order constraint prevents duplicate order rows.

Legacy assigned orders without a dispatch-assignment row remain visible, but omit both identifiers. Clients must not enqueue offline assignment mutations for those rows because no authoritative assignment context is available. The endpoint never accepts provider or tenant identity from the request; active membership, provider identity and tenant scope remain server-derived. The response schema is `ProfessionalOrderList` in `packages/contracts/openapi.v1.json`.

### Dispatch strategy, customer choice and reassignment (DISP-004)

- Operator strategy configuration is immutable and versioned per tenant + market + service category. Each replacement writes a supersede audit record; each dispatch round pins its exact configuration ID, strategy type and version.
- `POST /v1/operator/orders/{order_id}/dispatch` applies hard eligibility gates first, ranks the remaining candidates by oldest last-booking timestamp (never-booked providers first), then 30-day booking load and stable provider ID, and snapshots the ranking-policy version and load inputs as immutable evidence before creating a bounded round:
  - **broadcast** activates and notifies all selected candidates;
  - **sequential** activates only the first candidate; later candidates remain pending and are revalidated for eligibility, availability, capacity and trust before activation after a decline or expiry;
  - **customer_choice** keeps all candidates pending and exposes them only to the authenticated order owner.
- `GET /v1/orders/{order_id}/dispatch/choices` returns active customer-choice candidates to the order owner. `POST` on the same path records one immutable selection per round, activates only the selected provider offer, and supersedes the other choices. The selection is tenant-scoped and the database trigger verifies the order owner and pending candidate.
- `POST /v1/operator/orders/{order_id}/reassign` handles timeout, cancellation or delay. It inserts a durable release record, cancels the previous provider booking, releases the old assignment, supersedes outstanding offers and clears the order's provider binding in one transaction. Reassignment is bounded to three releases per order.
- A replacement provider's acceptance creates its booking and assignment and binds the order in one transaction. Historical assignments and release records are retained; partial unique indexes permit at most one active booking and assignment.
- Reassignment is not a financial action: it never creates a refund, credit or ledger posting. Any financial adjustment remains a separate, explicit finance workflow.
- Outbox events for selection, offer activation, release and round exhaustion are committed with their corresponding state transitions. The OpenAPI artifact defines the customer-choice, operator dispatch and reassignment contracts.
### Inspection quote HTTP lifecycle (PRICE-002 / PRICE-003)

- `POST /v1/professional/orders/{order_id}/quotes` creates an immutable inspection quote only for the active, verified professional currently assigned to the order, with a verified skill for the order's service category. The request requires an `Idempotency-Key`, bounded scope, an expiry 1 minute to 7 days in the future, 1–50 validated line items and up to 10 opaque evidence references.
- Idempotency is scoped to tenant + actor + key. The raw key is never persisted; migration 065 stores its SHA-256 digest, a normalized request hash, tenant, actor, order and quote references in an immutable command ledger. Concurrent identical requests serialize and create one quote. Same-key/same-request retries return the original quote (HTTP 200); same-key/different-request attempts conflict (HTTP 409). New quotes return HTTP 201.
- `GET /v1/orders/{order_id}/quotes` exposes the immutable quote history only to the owning customer. `GET /v1/professional/orders/{order_id}/quotes` exposes the history only to the professional currently assigned to that order. Both responses include line items, opaque evidence references and decision history; they never expose evidence bytes or storage credentials.
- `POST /v1/orders/{order_id}/quotes/{quote_id}/approve` and `/reject` are customer-only decisions. Rejection requires a reason. `POST /v1/professional/orders/{order_id}/quotes/{quote_id}/accept` is available only to the currently assigned professional and only after customer approval. Existing immutable decision/replay rules remain authoritative.
- All quote routes are authenticated, tenant/order scoped and return `Cache-Control: private, no-store`; cookie-authenticated mutations retain the shared CSRF requirement. The API contract is defined in `packages/contracts/openapi.v1.json`. Existing quote-variation routes remain separate and unchanged.

### Incident and safety report intake (TRUST-002)

The initial incident surface exposes `POST /v1/incidents` and reporter-only `GET /v1/incidents/{report_id}`. The caller supplies an order reference, reporter role, category, bounded narrative, optional occurrence time/severity hint, and up to five opaque private evidence references. The API never accepts tenant identity; the Store locks the persisted order, derives its tenant, verifies the customer's ownership or the professional's assignment, and checks the corresponding membership in that tenant.

A submitted report is created with an append-only `submitted` audit event in the same transaction. A reporter can read only their own report; unrelated identities and tenant contexts receive a not-found response. Reporter identity, order binding, narrative, occurrence time and evidence references remain immutable.

The reviewer surface exposes `GET /v1/operator/incidents`, `GET /v1/operator/incidents/{report_id}` and `POST /v1/operator/incidents/{report_id}/transition`. Access requires an active same-tenant operator membership and an explicit `incident:review` grant. Operator membership or the support role alone is insufficient. Assignment targets must be active same-tenant operators with the same explicit grant. Each assignment, severity change or status transition requires a reason and an append-only audit event inserted in the same transaction before the report update; the database trigger rejects unmatched updates. Status transitions are forward-only: `submitted → triaged → investigating → resolved → closed`. Closed reports cannot be changed or reopened. Severity remains a human triage hint and causes no automatic order, payment, provider or emergency action.

Evidence bytes and public URLs are not accepted or stored. Opaque evidence references are visible only to authorized reporters/reviewers and are not download URLs. Private evidence storage/retrieval, access auditing, retention/legal-hold controls and maintainer acceptance remain separate gates. Every intake response includes the explicit notice that this service is not monitored as an emergency service and that immediate danger requires contacting local emergency services directly. The API contract is in `packages/contracts/openapi.v1.json`.


## Dynamic service questionnaires

The new `internal/serviceforms` package validates versioned, admin-defined questionnaire definitions and submitted answers. It supports a bounded JSON Schema subset: typed objects, strings, integers/numbers, booleans and arrays; required fields; closed objects; enums; string length; numeric bounds; array item bounds; and nested schemas. Unsupported schema keywords are rejected rather than silently ignored.

Resource limits are explicit: 32 KiB schema definitions, 16 KiB answer payloads, nesting depth 8, 64 properties per object, 128 total fields, 100 array items and 32 enum values. Answers are type-checked and unknown object properties are rejected. Definition identity includes service code, version and locale.

The validation boundary is implemented; migration 027 and draft/publish/read APIs provide the market/locale version lifecycle. Migration 028 and scheduled-order creation now validate customer answers against the active published schema and persist the exact form version plus canonical answer JSON in an immutable order snapshot. Customer web questionnaire rendering and structured submission are in PR #183; order-history presentation and maintainer acceptance remain open and must not be marked complete.


### Bounded conditional questionnaire contract (CAT-004 follow-up #344)

Published schema properties may declare `visibleWhen` and/or `requiredWhen`. Both use the same version-1 condition tree: a leaf is `{version:1,field,op,value}` and groups compose leaves with `all`, `any`, or `not`. Operators are `eq`, `ne`, `in`, and `not_in`; values are typed scalars (or 1–16 typed scalars for membership). Nested nodes may omit `version` or use `0`/`null` (treated as unspecified). Groups contain 1–8 children, the tree is at most four levels deep and 32 nodes, and only unconditional top-level scalar properties may be referenced. A condition reference must match the source field's type and enum. Missing source answers make a leaf predicate false; enclosing `all`, `any` and `not` apply ordinary Boolean composition to that result (so `not` of a missing leaf is true). Conditions on array items, unknown fields/operators/keys, unsupported versions, malformed groups, mismatched values and conditional/cyclic references are rejected at schema-definition validation.

Visibility defaults to true. A hidden property is neither required nor accepted in the submitted answer object; the API rejects a value for an inactive field, including stale browser state. Static `required` remains supported, and `requiredWhen` adds conditional requiredness only while the field is visible. Nested object properties use the same root-answer context and semantics. The customer renderer uses the same predicate operators and group rules, hides inactive controls, marks conditionally required controls, and prunes hidden values before submission; server validation remains authoritative.

The contract is deliberately not general JSON Schema evaluation: no `$ref`, dynamic keyword execution, expression strings, scripts, or arbitrary predicates are accepted. Conditions are stored in the existing immutable published schema JSON; no migration is required. Existing published versions and order snapshots remain unchanged and continue to bind to their exact form version. Shared OpenAPI/JSON Schema updates are coordinated by #232 and are not owned by this module-private implementation.

### Service form version lifecycle and publication

Migration 027 adds market/locale-specific form versions keyed by menu, market, locale and version number. Draft versions can be authored only by a platform-tenant operator with catalog-management authority. Publishing is serialized per menu, atomically retires the previous published version, and emits a canonical tenant-scoped `catalog.service_form.published` v1 outbox event. A partial unique index allows only one published version per menu/market/locale. Published and retired schemas are immutable and cannot be deleted; replacement requires a new draft version.

The new authenticated operator endpoints create drafts and publish versions; the public catalog endpoint resolves the published form for a menu/market/locale without exposing operator actor identifiers. The validator from `internal/serviceforms` is used before persistence.

The order API accepts an optional `answers` object. If a published form exists for the service, market and default locale, answers are mandatory and schema-validated before the order is inserted. The exact form version and canonical answers are written in the same transaction as the order; answer snapshots reject UPDATE, DELETE and TRUNCATE. Idempotent replay compares semantic JSON content and returns the original order without switching to a newer published form. Raw answers are deliberately excluded from outbox events. The backend implementation merged in PR #181 and customer web rendering/structured submission merged in PR #183. Order-history presentation and maintainer acceptance remain open.

## Customer completion approval

The customer can approve a professional-completed order through `POST /v1/orders/{order_id}/completion-approval`. The operation locks the order, verifies customer/tenant ownership and the completed state, then records one immutable approval per order. Repeated requests return the original approval; another customer cannot approve it. The approval is exposed in the customer order timeline. A completed order can also be reordered with `POST /v1/orders/{order_id}/reorder` and a new `scheduled_at`: the service, service-area and prior answer snapshot are reused, while current provider availability, active catalog/price and published questionnaire are revalidated. An optional `answers` object lets the customer update answers when the active form changes. Availability is a preflight rather than a reservation; dispatch and booking recheck it before assignment. This is a workflow acknowledgement only: it does not authorize payment capture, escrow release or settlement, which remain behind the Finance gate.

## Additional customer and professional capabilities

- ORDER-007 owns privacy-scoped live professional location and ETA presentation for assigned orders. Location freshness and uncertainty must be explicit; no stale coordinate is represented as live.
- PRO-001 owns versioned academy content, skill assessments and qualification expiry linked to TRUST verification.
- PRO-002 owns professional CRM, invoices and income reporting; reports reconcile to immutable order/ledger references and cannot mutate financial records.
- PRO-003 owns offline-first professional work capture and idempotent sync. Reconnection always revalidates assignment, expiry, order state and all financial/safety guards.
- DISP-006 ranks only candidates that have passed deterministic eligibility gates and records ranking/fairness inputs for audit.


## Invariants

1. Disabled categories and market-invisible services cannot receive new orders.
2. Price versions are immutable; an order keeps the exact version and amount used.
3. Money is integer minor units with an explicit ISO currency; no floating-point arithmetic.
4. Order creation requires an idempotency key; replay with changed request dimensions conflicts.
5. Internal lifecycle transitions use a guarded state machine and append an immutable tenant-scoped audit record in the same transaction; existing public outbox payloads remain unchanged.
6. A customer can read only their own order; a professional sees only work assigned to their profile; operator access is tenant- and market-scoped.
7. Candidate selection is deterministic and excludes unverified, inactive, unavailable, wrong-area, or wrong-tenant providers.
8. Offer fan-out is bounded and expiring; concurrent acceptance has exactly one winner.
9. Booking and dispatch changes are transactional; outbox events are committed with the aggregate.
10. Cancellation is an audited policy outcome; it does not imply a refund or funds movement.

## Failure and observability

Invalid transitions, changed idempotency payloads, unavailable market/catalog entries, stale/expired offers and conflicting acceptance fail without partial state. Log correlation IDs and aggregate IDs, but do not log bearer tokens, full addresses beyond operational need, or sensitive identity data.

## Verification matrix

- Catalog: `catalog_test.go`, `catalog_localization_test.go`, `internal/serviceforms/serviceforms_test.go`
- Pricing/quotes: `pricing_test.go`, `quotes_test.go`, `variations_test.go`
- Orders: `scheduled_orders_test.go`, `cancellation_test.go`, `order_history_test.go`
- Dispatch: `availability_test.go`, `dispatch_candidates_test.go`, `dispatch_offers_test.go`
- End-to-end: `apps/web/e2e/marketplace.spec.ts`, `mvp_http_test.go`

Required negatives include cross-customer reads, cross-tenant operator reads, disabled catalog, stale price version, idempotency conflict, invalid state transition, duplicate cancellation, unavailable provider, offer expiry, wrong-provider response, and concurrent acceptance.

## Tenant ownership note

Scheduled orders are being bound to `tenant_id` by migration `023_order_tenant_scope.sql` in the associated hardening PR. Legacy rows without an unambiguous membership remain unassigned and must not be guessed into a tenant. Do not describe tenant isolation as fully accepted until the migration and cross-tenant regression test pass in CI and maintainer verification.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.


## Catalog market visibility and localization

Category create, move, enable and disable operations exposed to application handlers must use the actor-authorized `CreateCategoryForActor`, `MoveCategoryForActor` and `SetCategoryEnabledForActor` methods. They require a platform-tenant operator membership and an active `catalog:manage` grant in the same transaction as the write. A transaction-scoped hierarchy lock serializes parent-state validation with category mutations. The older low-level Store helpers are for trusted internal setup only and must not be wired directly to HTTP handlers.

Market visibility is inherited through the full category ancestry. A category is resolvable or listable only when the category and every ancestor are enabled and explicitly visible in the selected market. A visible child beneath a hidden or unconfigured ancestor is not independently discoverable. Locale resolution uses the requested locale only when it is configured for the market; otherwise it falls back to that market's configured default locale. Category visibility and translations are managed through the platform catalog-management authorization boundary. Public route and OpenAPI integration remains owned by CMD-1754.

## Invariants

1. Disabled categories and market-invisible services cannot receive new orders.
2. Price versions are immutable; an order keeps the exact version and amount used.
3. Money is integer minor units with an explicit ISO currency; no floating-point arithmetic.
4. Order creation requires an idempotency key; replay with changed request dimensions conflicts.
5. Internal lifecycle transitions use a guarded state machine and append an immutable tenant-scoped audit record in the same transaction; existing public outbox payloads remain unchanged.
6. A customer can read only their own order; a professional sees only work assigned to their profile; operator access is tenant- and market-scoped.
7. Candidate selection is deterministic and excludes unverified, inactive, unavailable, wrong-area, or wrong-tenant providers.
8. Offer fan-out is bounded and expiring; concurrent acceptance has exactly one winner.
9. Booking and dispatch changes are transactional; outbox events are committed with the aggregate.
10. Cancellation is an audited policy outcome; it does not imply a refund or funds movement.

## Failure and observability

Invalid transitions, changed idempotency payloads, unavailable market/catalog entries, stale/expired offers and conflicting acceptance fail without partial state. Log correlation IDs and aggregate IDs, but do not log bearer tokens, full addresses beyond operational need, or sensitive identity data.

## Verification matrix

- Catalog: `catalog_test.go`, `catalog_localization_test.go`, `internal/serviceforms/serviceforms_test.go`
- Pricing/quotes: `pricing_test.go`, `quotes_test.go`, `variations_test.go`
- Orders: `scheduled_orders_test.go`, `cancellation_test.go`, `order_history_test.go`
- Dispatch: `availability_test.go`, `dispatch_candidates_test.go`, `dispatch_offers_test.go`
- End-to-end: `apps/web/e2e/marketplace.spec.ts`, `mvp_http_test.go`

Required negatives include cross-customer reads, cross-tenant operator reads, disabled catalog, stale price version, idempotency conflict, invalid state transition, duplicate cancellation, unavailable provider, offer expiry, wrong-provider response, and concurrent acceptance.

## Tenant ownership note

Scheduled orders are being bound to `tenant_id` by migration `023_order_tenant_scope.sql` in the associated hardening PR. Legacy rows without an unambiguous membership remain unassigned and must not be guessed into a tenant. Do not describe tenant isolation as fully accepted until the migration and cross-tenant regression test pass in CI and maintainer verification.


## Project acceptance policy

No separate independent QA operator, acceptance worker, or external sign-off is required. The project maintainer accepts work after reviewing implementation, automated tests/evaluations, exact-head required CI/security checks, and recorded evidence. Technical gates remain mandatory; merge alone is not acceptance.



## Explicit professional market membership (PRO-004)

A professional's market membership is a persisted provider-to-market relation, separate from both the provider's tenant and individual service-area rows. The market code is explicitly selected by the authenticated professional and must reference an enabled row in `markets`; it is never inferred from a service-area tuple, a tenant identifier, or a deployment default.

- `GET /v1/professional/markets` lists only the authenticated professional's memberships, including inactive rows and whether each market is currently enabled.
- `PUT /v1/professional/markets/{market_code}` creates or reactivates the caller's membership. Repeating an active enrollment is idempotent. Provider and tenant IDs are derived from the active professional membership and persisted provider profile.
- `DELETE /v1/professional/markets/{market_code}` deactivates the caller's membership. An active transition requires the current `If-Match` version; a stale version returns conflict. Repeating DELETE for an already inactive membership is a no-op.
- Membership state and actor-attributed audit events commit in one transaction. Audit records include tenant, provider, market, actor, old/new state, version and timestamp and are protected against UPDATE, DELETE and TRUNCATE.
- All responses are `Cache-Control: private, no-store`; cookie-authenticated mutations use the shared CSRF protection. The public contract is defined in `packages/contracts/openapi.v1.json`.
- Service-area CRUD consumes this relation in #910. Analytics may consume it in #297. Neither consumer may reconstruct provider-market association from service-area rows.


## Professional service-area lifecycle

- `GET /v1/professional/service-areas` lists only the authenticated professional's own service areas, including inactive rows and legacy rows that have no explicit market association.
- `POST /v1/professional/service-areas` creates or reactivates an area only when the professional has active membership in the explicitly supplied enabled market and the region → city → area path is active and selectable in that market's adopter-managed geography catalog.
- `PATCH /v1/professional/service-areas/{service_area_id}` updates an owned row using its current `If-Match` ETag. The market association is immutable; stale versions return 409.
- `DELETE /v1/professional/service-areas/{service_area_id}` deactivates an owned row. Active transitions require the current `If-Match` ETag; repeated deletion of an inactive row is idempotent.
- Provider and tenant scope are derived from the authenticated professional membership and persisted profile. No client-supplied provider, tenant or owner ID is authorization input.
- Each transition and its actor-attributed append-only audit event commit atomically. Audit UPDATE, DELETE and TRUNCATE are rejected. Responses use `Cache-Control: private, no-store` and writes return a quoted version ETag.
- Dispatch candidate and offer eligibility require both an active service area and active provider-market membership in an enabled market. Deactivation changes future eligibility only; historical orders, assignments and bookings are not rewritten.
- Migration 073 deliberately does not infer a market for legacy service-area rows. Such rows remain visible but are excluded from market-aware dispatch until the professional creates an explicit market-scoped area; they can be deactivated with an audit record whose market is null.
- See [professional service-area operations](../operations/provider-service-areas.md).


## Professional availability schedule authority

Professional availability is managed through a provider-owned, versioned schedule with IANA timezone, weekly service-area windows, and local-date exceptions. The schedule API uses ETag/If-Match optimistic concurrency, idempotent identical retries, and append-only before/after audit snapshots. Active service-area ownership, enabled market, and provider market membership are checked on write and again when a new booking is created. Once a schedule exists it is authoritative; legacy one-off windows remain a compatibility fallback only for providers without a schedule. Pausing availability affects future bookings only and never mutates existing bookings. See `docs/operations/provider-availability.md` for the HTTP contract and DST policy.


### Explainable ranking and fair offer distribution (DISP-006)

- Operator configuration is exposed at GET/POST /v1/operator/dispatch/ranking. GET requires market_code and category_id; POST publishes a new immutable version under the authenticated tenant and existing order:assign grant. The public OpenAPI contract is in packages/contracts/openapi.v1.json.

- Ranking runs only after the tenant, market, category ancestry, provider membership/verification, verified skill, exact service-area, availability, capacity, trust and authorization filters. It never expands the eligible candidate set.
- Ranking policy is explicitly configured and versioned per tenant + market + service category. Each dispatch round and candidate evidence record pins the exact configuration ID/version.
- With no active ranking configuration, candidates retain stable provider-ID order; no implicit weights or fairness thresholds are applied.
- Current ranking signals are availability-window slack, booking load and offer exposure. Verified skill is a hard eligibility gate, not a score: the current provider_skills model contains only binary verification, so skill-fit weight remains zero alongside distance and quality until differentiated skill evidence and canonical data sources exist.
- Fairness evidence records separate exposure-count and starvation-history completeness, concentration, booking/offer counts, starvation priority and bounded deterministic exploration. Missing legacy exposure timestamps disable the relevant concentration, starvation and exploration inference and are surfaced explicitly.
- Ranking remains advisory. It cannot bypass hard eligibility, safety, authorization or capacity gates, and cannot perform punitive or financial actions.
- Configuration replacement is audited and emits a tenant-scoped outbox event. Published versions are immutable; historical rounds retain their original ranking version.
- See ADR 0014 and Issue #331 for the decision and acceptance contract.

## Internal order lifecycle (ORDER-002)

The order lifecycle is an internal, tenant-scoped state machine stored separately from public `orders.status`. Every successful transition is authorized against the documented role/state graph and appends an immutable audit record in the same transaction. The internal state is not exposed in public order JSON, and lifecycle transitions do not introduce new outbox event types or payment side effects.

The state graph, role edges, migration/backfill behavior, cancellation and quote-variation integration, and unsupported transitions are documented in [Order lifecycle state machine](../order-lifecycle-state-machine.md).

### Completion approval and safe reorder (ORDER-005)

Only the owning customer may approve an order after the professional has completed it. Approval is persisted once, is immutable and idempotent, and advances the internal lifecycle to `CONFIRMED`; it is a workflow acknowledgement, not authorization for payment capture, escrow release, or settlement.

A reorder requires a new schedule and a completed source order owned by the requesting customer. It preserves the source service/area and canonical form answers, scopes idempotency to the source order, checks current provider availability, and revalidates the active catalog, current price, market visibility, and published form through the normal order-creation transaction. Reorder availability is a preflight rather than a reservation; dispatch and booking still revalidate before assignment.
