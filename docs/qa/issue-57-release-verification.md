# Issue #57 — Core workflow and deployment verification

**Tracking issue:** https://github.com/mojtaba-arvin/ai-service-marketplace/issues/57  
**Evidence snapshot:** 2026-11-30  
**Repository baseline:** `main` at `e2f29f13dd4b92cf4f0fd1bedfa98f9f96cce709` for this current-main refresh.  
**Decision:** repository-side foundations are present; deployed/public release acceptance is not established. This document is an evidence index and owner execution checklist, not a QA sign-off.

## 1. Repository evidence and limits

| Area | Repository evidence | Established | Not established |
|---|---|---|---|
| Customer/professional/operator workflows | Merged workflow and browser E2E work, including PRs #62 and #74 | CI exercises the customer → operator → professional → customer journey | A live host, real OTP provider or public user journey |
| Browser session security | PRs #64 and #74 | Secure HttpOnly cookies, CSRF/Origin checks, refresh and sign-out coverage in repository tests | Public ingress and deployed configuration |
| Deployment topology | `infra/DEPLOYMENT.md`, production Compose and Caddy configuration | Self-hosting procedure, private PostgreSQL topology, HTTPS ingress and secret-driven configuration | Provisioned host, DNS, production secrets or deployed image |
| Migration runner | PRs #66 and #68 | PostgreSQL migration history, advisory locking, legacy bootstrap, replay, rollback/retry and concurrency coverage | Migration against an adopter's production database |
| Browser E2E and backup/restore | PR #74 | Production-mode browser E2E through local same-origin HTTPS and disposable PostgreSQL backup/restore rehearsal | Public smoke or off-host production restore |
| Tenant ownership | PR #86; migration 023 | Scheduled-order tenant ownership and a tenant-scoped operator queue regression | Complete tenant isolation across every resource and deployed authorization |
| Liveness/readiness | `apps/api/internal/marketplace/http.go`, `infra/DEPLOYMENT.md`, production Compose and deployment smoke script | `/healthz` reports process liveness; `/readyz` checks PostgreSQL and fails closed; deployment health gates use readiness | Staging outage/recovery evidence or a deployed fault-injection result |
| Missing OTP adapter | This refresh adds `http_otp_unavailable_test.go`; handler implementation is in `http.go` | OTP request returns HTTP 503 with a bounded configuration error when delivery adapter is absent | Real provider delivery, provider outage exercise or production fault injection |

## 2. Required scenario matrix

| Requirement | Existing automated evidence | Remaining release verification |
|---|---|---|
| Customer sign-in and active catalog/price | Auth/catalog API tests and browser E2E | Sign in with the configured non-test OTP provider and verify the approved seeded market/catalog on the deployed build |
| Scheduled order and idempotency | PostgreSQL API integration tests; same-key replay and changed-payload conflict | Repeat against deployed PostgreSQL and retain sanitized outcomes |
| Eligibility, capacity and professional offer | Dispatch candidate/offer tests and browser E2E | Verify the actual market seed, verified professional and capacity in the deployed environment |
| Competing, stale and expired offers | Dispatch tests cover single winner, wrong-provider denial and expiry | Repeat with two deployed professional sessions; retain both outcomes |
| Customer/operator order state and timeline | API history tests and browser E2E | Compare both authorized views for the same deployed order |
| Cross-customer and cross-tenant access | PR #86 tenant-scoped operator regression; scheduled-order ownership migration; policy/order tests | Exercise customer, professional and operator identities in two tenants across all in-scope read/write endpoints; verify denial and absence of leakage |
| Legacy orders | Migration 023 intentionally leaves legacy orders with ambiguous customer membership unassigned | Verify representative legacy rows remain unassigned and inaccessible across tenants after migration; never infer or backfill tenant ownership |
| PostgreSQL integration | API and migration integration suites use PostgreSQL in CI | Confirm exact-head PostgreSQL job passes; run controlled staging outage/recovery and migration-failure tests |
| Missing secrets and OTP outage | Production startup validates required configuration; auth tests cover provider failure; this refresh adds missing-adapter 503 regression | Validate missing/invalid secrets fail closed in staging and perform one real non-production OTP delivery |
| Browser/API E2E | PR #74 browser journey through local Caddy HTTPS | Repeat the complete journey against the deployed SHA |
| Deployment and recovery | Compose validation, production image build and CI backup/restore rehearsal | Record deployed image digests and Git SHA; public HTTPS smoke; off-host backup and isolated restore rehearsal |

## 3. Exact-head evidence policy

- The earlier PR #369 branch was 78 commits behind the then-current `main` and diverged. PR #572's branch was subsequently two commits behind the latest `main`; this current-main replacement is based directly on the SHA recorded above. Successful checks on either earlier head are historical evidence only.
- CI, Security and Work Item Guard must complete successfully on the exact final PR head before merge. A successful check on an earlier SHA does not qualify.
- The readiness contract is taken from current `main`: `/healthz` is process liveness and `/readyz` is PostgreSQL readiness. Do not restore the obsolete assertion that database outage makes `/healthz` fail.
- Repository tests and disposable CI restore rehearsals do not prove a deployed build, real OTP delivery, public service or production restore.

## 4. Security and compatibility boundaries

- Migration 023 deliberately does not assign a tenant to legacy orders when ownership is ambiguous. Preserve this fail-closed behavior; no guessed tenant or bulk backfill is acceptable.
- A tenant-scoped operator queue regression is not proof that every endpoint/resource is tenant-isolated. Cross-tenant authorization must be checked for each relevant access path.
- The PR #74 OTP capture endpoint is E2E-only and loopback-bound; it is not a production OTP provider.
- The example seed is not an adopter-approved market decision. Do not assume its country, currency, locale or phone prefix is the production market.
- CI backup/restore against disposable PostgreSQL is not evidence of an off-host production backup or restore.
- A green workflow, merged PR or passing fixture is not maintainer release acceptance.

## 5. Owner-only deployment actions

These require the adopter/owner's infrastructure, DNS, provider accounts and production secrets; repository access cannot supply them.

1. Select and provision a target host and owner-approved DNS name. Record provider/region and environment identity.
2. Configure DNS and firewall for the selected HTTPS ingress; verify public resolution.
3. Create production secrets outside Git: database credentials/URL, OTP delivery endpoint/token, independent OTP/session peppers, tenant/market settings, operator identity and evidence encryption/media-scanning configuration required by production startup. Never post credentials or OTP codes in GitHub.
4. Validate the real OTP provider contract and outage behavior using non-production credentials and destination.
5. Deploy a pinned reviewed Git SHA. Record source SHA, API/web image digests, migration result, health and deployment timestamp.
6. Seed only the explicitly approved market and verify active catalog/price and an explicitly verified professional.
7. Run `scripts/smoke-deployment.sh` against the real HTTPS origin, then perform the complete customer → operator → professional → customer flow and negative authorization/idempotency/offer scenarios.
8. In staging, exercise PostgreSQL outage/recovery and migration failure/retry. Do not inject destructive failures into production.
9. Take a PostgreSQL backup, copy it off-host, restore to an isolated database and verify representative order/dispatch/outbox records. Preserve evidence bytes and encryption keys separately.
10. Record sanitized evidence: exact Git SHA, image digests, CI/Security run URLs, migration result, scenario IDs/outcomes, public smoke timestamp/results, backup checksum/restore result and operator. Do not record secrets or personal OTP data.

## 6. Release decision

**Not accepted / release verification incomplete.** Current `main` contains meaningful PostgreSQL, browser, migration, tenant-ownership and deployment foundations. The refreshed branch adds a focused missing-OTP-adapter regression and an evidence matrix aligned to the current liveness/readiness contract. Exact-head CI/Security/Work Item Guard must pass before merge. Cross-tenant coverage remains bounded rather than universal, and no public host, real OTP delivery, deployed SHA, public smoke or production restore evidence is recorded.

Keep Issue #57 open until the maintainer has reviewed the exact release commit's required checks and applicable deployment evidence. If no public deployment is provisioned, explicitly record deployed-SHA/public-smoke/production-restore as not run rather than fabricating them.


## Current-main reconciliation — 2026-11-30

- Exact current-main snapshot for this refresh: `e2f29f13dd4b92cf4f0fd1bedfa98f9f96cce709`.
- Additional module-private foundations now merged include catalog lifecycle/visibility (#228 / PR #511), external identity verification/linking (#271 / PR #518), customer address/geocoding (#269 / PR #520), localized Growth content resolution (#288 / PR #526) and operator audit-read action definition (#386 / PR #531).
- These merges are module-private slices with shared migrations, routes, OpenAPI and production grants still owned by #232. They do not prove the full deployed customer-to-professional workflow, external OTP delivery, cross-tenant coverage across every endpoint, public smoke, or off-host restore.
- The current main baseline includes no claim of real OTP provider configuration, public DNS/host, deployed image digest, live order journey or production backup/restore. Keep all owner-only evidence marked not run until the adopter performs it.
- The new missing-OTP-adapter regression remains a repository test only. It does not substitute for a real non-production OTP delivery/outage exercise.
- Current-main CI run [46406255354](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46406255354) passed repository verification (including Go race tests), PostgreSQL/browser integration and the applicable API image build. Security run [46406255378](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46406255378) passed language detection and all three CodeQL analyses; dependency review was skipped on the push event. These are baseline evidence, not a substitute for exact-head checks on this PR.


## Current-main refresh after PR #576 — 2026-11-30

- Current main now includes the merged Finance application/entitlement module-private slice at `e2f29f13dd4b92cf4f0fd1bedfa98f9f96cce709`.
- PR #576 exact head `1e3ed89eafb68357d6f28f3f02f727864e5c89d8` passed the seven required contexts, PostgreSQL/browser integration and production API/Web image builds before its rebase merge. Its branch was automatically deleted. This is repository CI evidence only, not public deployment, OTP-provider, restore or production-smoke evidence.
- The previous main CI/Security runs #46406255354/#46406255378 are retained as historical baseline evidence for main `3eb5ece1a5801024be64e9c74621782cc3aa0378`; they are not relabeled as runs on the newer main SHA.
- The missing-OTP-adapter regression remains in this PR's diff and does not become a release acceptance flag until exact-head CI and maintainer review pass.


## Current-main refresh after PR #582 — 2026-11-30

- Current main is `e2f29f13dd4b92cf4f0fd1bedfa98f9f96cce709`, including the Support escalation module-private slice.
- PR #582 exact head `12b6f2e186d842e453c2f098104ad80ccfbd0932` passed all required checks, PostgreSQL/browser integration and production API/Web image builds before merge. It did not perform a public deployment, real OTP-provider exercise, public smoke or off-host production restore.
- PR #584 was closed without merge because main advanced after its base. This current-main replacement carries the same OTP regression and release evidence; no historical check result is reused.


## Security and data-integrity acceptance expansion — 2026-12-08

The issue-scoped PostgreSQL/API regression suite now explicitly covers the following repository-side negative and concurrency cases. These are automated test definitions; they become verified evidence only when the exact PR head's PostgreSQL and full CI/Security jobs pass.

| Security invariant | PostgreSQL/API evidence |
|---|---|
| Customer and tenant isolation | `order_history_test.go` checks cross-customer reads, same-identity cross-tenant timeline/read and mutation denial; `mvp_http_test.go` checks customer HTTP denial and tenant-scoped operator queues; dispatch tests reject cross-tenant operator creation and professional acceptance |
| Professional ownership | `dispatch_offers_test.go` rejects acceptance by a different professional in the same tenant and by a professional in another tenant |
| Operator least privilege | `operator_permissions_test.go` checks missing, cross-tenant, unknown, self-grant, non-operator-target, action-specific, revoked and lock-serialized authorization; API workflow checks customer denial for operator endpoints |
| Concurrent offer acceptance | `dispatch_offers_test.go` releases two distinct professional sessions simultaneously and requires exactly one assignment, one booked slot and a superseded losing offer |
| Expired offers | The test now attempts acceptance after the database expiry timestamp but before the expiry worker runs; it requires `ErrDispatchOfferExpired` and an unchanged requested order, then verifies expiry processing |
| Idempotency | `scheduled_orders_test.go` checks exact replay, changed-payload conflict, concurrent exact replay (one create/one replay), and concurrent changed-payload conflict (one create/one conflict); `mvp_http_test.go` checks the HTTP conflict and one persisted order/create event |
| Invalid transitions | `mvp_http_test.go` attempts a backward transition after completion and verifies HTTP conflict, unchanged order state and no extra state-change event |
| Audit and timeline | `order_history_test.go` verifies tenant-scoped timeline content and rejects UPDATE/DELETE/TRUNCATE of outbox history; `mvp_http_test.go` verifies exact tenant/aggregate/from/to state-change envelopes; `operator_permissions_test.go` verifies grant/revoke reasons and before/after state plus UPDATE/DELETE/TRUNCATE rejection |
| Database guard | New migration `062_immutable_order_audit_outbox.sql` freezes outbox event identity/payload while allowing delivery metadata updates, and closes the TRUNCATE bypass for operator permission audit events |

The test suite deliberately distinguishes business-event immutability from delivery-worker metadata: lease, retry and publication columns remain writable; event identity, aggregate, type, payload and creation time do not.

**Not claimed:** these tests do not establish a deployed environment, real OTP provider behavior, a production database restore, or external event-consumer compatibility. Those remain separate adopter/release evidence. No feature inventory acceptance flags are changed by adding tests.
