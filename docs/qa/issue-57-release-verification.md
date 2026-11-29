# Issue #57 — Core workflow and deployment verification

**Tracking issue:** https://github.com/mojtaba-arvin/ai-service-marketplace/issues/57  
**Evidence snapshot:** 2026-11-29  
**Repository baseline inspected:** `main` at PR creation: `fabd68d434d2d07e85566d13e9c89577953e1e83`  
**Decision:** repository foundations and automated evidence exist; public/deployed release acceptance is not established. This is an evidence index and owner execution checklist, not a QA sign-off.

## 1. Existing merged foundations

| Area | Evidence | Established | Not established |
|---|---|---|---|
| Customer/professional/operator workflows | PRs #62 and #74 | Role-aware web flows and browser customer → operator → professional → customer journey in CI | Live host or real OTP provider |
| Browser session security | PR #64 and #74 | Secure HttpOnly cookies, CSRF/Origin checks, refresh and sign-out coverage | Public ingress configuration |
| Deployment topology | PR #60 | Compose topology with API, web, worker, PostgreSQL and Caddy; secret-driven startup | Provisioned host, DNS, production secrets |
| Migration runner | PRs #66 and #68 | PostgreSQL migration history, locking, legacy-schema bootstrap, replay, rollback/retry and concurrency coverage | Migration against an adopter's production database |
| Browser E2E and backup/restore | PR #74 | Production-mode browser E2E through local same-origin HTTPS; disposable PostgreSQL backup/restore rehearsal | Public smoke, off-host production restore |
| Tenant ownership | PR #86; migration 023 | Scheduled-order tenant ownership, tenant-scoped operator queue and PostgreSQL cross-tenant operator regression | Complete tenant isolation across every resource and deployed authorization |
| Operational fail-closed behavior | PR #345 (open, Issue #56); this PR's OTP regression | PR #345 separates liveness `/healthz` from PostgreSQL readiness `/readyz` and adds deployment preflight/smoke coverage; this PR asserts OTP returns 503 without a delivery adapter | PR #345 exact-head checks and deployed provider/fault-injection evidence remain pending |

## 2. Required scenario matrix

| Requirement | Existing automated evidence | Remaining release verification |
|---|---|---|
| Customer sign-in and active catalog/price | Auth/catalog API tests and browser E2E | Sign in with the configured real OTP provider and verify the approved seeded market/catalog on deployed build |
| Scheduled order and idempotency | PostgreSQL API integration tests; same-key replay and changed-payload conflict | Repeat against deployed PostgreSQL and retain sanitized outcomes |
| Eligibility, capacity and professional offer | Dispatch candidate/offer tests and browser E2E | Verify actual market seed, verified professional and capacity on deployed environment |
| Competing, stale and expired offers | Dispatch tests cover single winner, wrong-provider denial and expiry | Repeat with two deployed professional sessions; retain both outcomes |
| Customer/operator order state and timeline | API history tests and browser E2E | Compare both authorized views for the same deployed order |
| Cross-customer and cross-tenant access | PR #86 tenant-scoped operator queue regression; scheduled-order ownership migration; policy and order tests | Exercise customer, professional and operator identities in two tenants across all in-scope read/write endpoints; verify denial and absence of leakage |
| Legacy orders | Migration 023 intentionally leaves legacy orders with ambiguous customer membership unassigned | Verify representative legacy rows remain unassigned and inaccessible across tenants after migration; never infer/backfill tenant ownership |
| PostgreSQL integration | Existing API/migration integration suites use PostgreSQL in CI | Confirm exact-head PostgreSQL job passes; run controlled staging outage/recovery and migration-failure tests |
| Missing secrets and OTP outage | Production startup validates required config; auth tests cover provider failure; this PR adds missing-adapter 503 regression | Validate missing/invalid secrets fail closed in staging and perform one real non-production OTP delivery |
| Browser/API E2E | PR #74 browser journey through local Caddy HTTPS | Repeat the end-to-end journey against the deployed SHA |
| Deployment and recovery | Compose validation, production image builds and CI backup/restore rehearsal | Record deployed image digests and Git SHA; public HTTPS smoke; off-host backup and isolated restore rehearsal |

## 3. Exact-main and exact-PR evidence

- The PR was opened against current `main` SHA `fabd68d434d2d07e85566d13e9c89577953e1e83`; GitHub's PR base SHA confirms this exact commit.
- Current-main CI run [#46296878479](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46296878479) was queued when inspected; current-main Security run [#46296878472](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46296878472) was in progress. No conclusion is claimed yet.
- This PR head is `9c6af2fca9ae8b91ed39c2a89ee24172e2c6a0ae`. Its CI [#46296898523](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46296898523) and Security [#46296898576](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46296898576) were queued when inspected; Work Item Guard [#46296898509](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46296898509) completed successfully.
- The original supplied branch was 65 commits behind and diverged from main. This clean branch was created from main at the PR base SHA; the old branch was not force-pushed or overwritten.
- Deployment readiness/liveness hardening is already owned by open PR #345 under Issue #56. This PR deliberately does not duplicate that implementation or preserve an obsolete `/healthz`-database-down assertion that conflicts with the new liveness/readiness split. Re-evaluate `/readyz` outage coverage after #345 is merged.
- Earlier successful checks on the previous branch head and prior main SHAs are historical only. They are not evidence for the current PR head or the current main SHA.
- Even after CI/Security complete, repository checks do not prove a deployed build, real OTP delivery, public service or production restore.

## 4. Important compatibility and security boundaries

- Migration 023 intentionally does not assign a tenant to legacy orders when ownership is ambiguous. Preserve that fail-closed behavior; no guessed tenant or bulk backfill is acceptable.
- A tenant-scoped operator queue regression is not proof that every endpoint/resource is tenant-isolated. Cross-tenant authorization must be checked for each relevant access path.
- PR #74's OTP capture endpoint is E2E-only and loopback-bound; it is not a production OTP provider.
- The example seed is not an adopter-approved market decision. Do not assume its country, currency, locale or phone prefix is the production market.
- CI's disposable PostgreSQL backup/restore is not evidence of an off-host production backup or restore.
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
10. Record sanitized evidence: exact Git SHA, image digests, CI/Security run URLs, migration result, scenario IDs/outcomes, public smoke timestamp/results, backup checksum/restore result and residual limitations. No secrets or personal OTP data.

## 6. Release decision

**Not accepted / release verification incomplete.** Current main CI and Security are green, and the repository has meaningful PostgreSQL/browser/migration/tenant foundations. However, the exact refreshed PR head still needs its own checks, cross-tenant coverage remains bounded rather than universal, and no public host, real OTP delivery, deployed SHA, public smoke or production restore evidence is recorded.

Keep Issue #57 open until the maintainer has reviewed the exact release commit's required checks and the applicable deployment evidence. If no public deployment is provisioned, explicitly record public smoke/deployed-SHA as not run rather than fabricating them.
