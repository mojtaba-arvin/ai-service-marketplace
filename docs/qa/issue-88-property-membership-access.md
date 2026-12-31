# Issue #88 — property membership implementation evidence

Status: B2B-001 and B2B-002 implementation and maintainer acceptance are complete on `main` (2026-12-31). B2B-003 and later order/finance capabilities remain separate and gated.

## Reconciliation

The reserved branch originally carried the property-delegation implementation submitted in PR #105. That PR was closed without merge. The implementation was subsequently reconciled into the current `main` architecture through the organization/property lifecycle work recorded in PRs #106 and #108; the current source of truth is the implementation on `main`, not the superseded branch-only `property_membership.go` copy.

This branch is reconciled to the current `main` tree without carrying a second implementation of the same routes or store operations.

## Data and authorization model

- A tenant is the security/data boundary. An organization is a business grouping inside one tenant; neither membership nor a shared user identity grants access across tenants or organizations.
- Organizations, organization memberships, properties, property delegations and audit events are tenant-scoped in migration `024_organizations_properties.sql`.
- Composite foreign keys bind organization/property/member/delegate/creator/audit-actor references to the same tenant and organization.
- Every read and mutation resolves the authenticated identity against the selected tenant and current active organization membership in PostgreSQL. `X-Tenant-ID` selects context only; it is not authorization evidence.
- Owners/admins/managers have the documented inherited property visibility. Members/viewers see only explicitly delegated active properties. Property delegation grants visibility only, not order creation or property-write authority.
- Invitation acceptance is identity-bound; revocation immediately removes organization access and revokes property delegations transactionally. Membership mutations preserve append-only audit history and transactional outbox events.
- Organization/property archive is soft and non-destructive. It retains source rows and does not delete orders, journals, entries, or historical audit records.

## Financial and order boundary

No organization balance, order attribution, consolidated billing write path, payment capture, settlement, refund execution or real-money movement is introduced here.

ADR 0006 remains the governing staged design: future organization statements must be rebuildable read models over explicitly attributed immutable ledger postings, partitioned by tenant, organization, property, currency and period. Legacy orders/journals stay unattributed absent explicit audited reconciliation. Property visibility is not the future `service_order.create` capability.

## Migration and rollback

Migration 024 is additive and retains organizations, properties, memberships, delegations and audit rows through soft archive/revocation. Rollback is application-first: disable organization/property routes and consumers, retain schema and historical rows, and do not drop populated references or mutate audit/ledger history. Any physical schema removal requires a separately reviewed migration after proving there are no dependent records. The future order/finance attribution rollout and rollback sequence is specified in ADR 0006; it is not enabled by this issue.

## PostgreSQL and exact-head evidence

Current main baseline: `8f07fca2116818c4b79673b10cdf71446b2c157e`. The current-main tree was exercised by PR #440's exact-head CI run [46361834821](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/46361834821), whose `verify` job completed successfully and whose repository-verification job provisions PostgreSQL 17, sets `TEST_DATABASE_URL`, and runs `go test -race ./...`. PR #440 changed only the market-configuration README; the organization/property implementation under this evidence review was unchanged from its base. The PostgreSQL suite includes:

- `TestOrganizationPropertySchemaEnforcesTenantBoundariesPostgres`
- `TestOrganizationMembershipLifecycleAndInvitationInboxPostgres`
- `TestOrganizationPropertyLifecycleAndDelegationsPostgres`

The suite also runs the tenant-scoped order/API integration coverage. This is repository CI evidence, not proof that the broader #57 release/tenant-isolation QA gate is accepted. The #57 issue remains open; its broader cross-resource/release evidence must not be inferred from this B2B suite.

This evidence is a repository CI record, not maintainer acceptance. If this documentation is later changed in a way that affects the evidence claims, rerun the relevant exact-head CI, including the PostgreSQL-backed race test job. No feature acceptance fields are changed by this document.


## 2026-12-31 — Same-tenant cross-organization regression and maintainer acceptance

- PR #1171 adds `TestOrganizationReadsRequireActiveMembershipAndPropertyDelegationPostgres`: a member of organization B can read their own organization but cannot read organization A, list its properties or write its properties. The test also retains positive delegated-property visibility and revoked-membership denial cases.
- PR #1171 merged to main as `fb692207ce77dd129ceaa40ae4f8b7479687b32b` from exact head `107113f323c7e815a2f45bd607e33f1a53fb4026`. Exact PR-head CI #52534746073, Security #52534746178, Branch Name Enforcement #52534746101 and Commit Identity #52534746026 passed. Exact-main CI #52535919680 and Security #52535919698 passed.
- Current main implementation baseline before this acceptance transaction was `c821e53e9a8758f76e82d48d381e648f3326d6af`; Repository Verification (including `go test -race ./...`), PostgreSQL/browser integration, production container builds, Full Compose and applicable CodeQL passed in CI #52967168489 / Security #52967168501.
- The current main tree preserves exact blob identity with the reviewed #1171 main snapshot for `organization_access.go` (`277c3f40c7c82c84332fbc0872b2788434e359b1`), `organization_access_test.go` (`ba0402dda0b7f772a2146aa4d78c57d5c9086a9e`), `organization_membership_integration_test.go` (`c59f30129fd30355efc0b6bdd19771f37a0b3dfa`) and migration 024 (`edbbb5832f619c4348b971c7b891b7f0a912b08d`).
- Maintainer acceptance is limited to B2B-001 (organization and membership model) and B2B-002 (property/location registry). It does not enable B2B order/property attribution, consolidated billing, payment capture or ledger attribution. Those remain governed by ADR 0006 and the #57/#10/#87 gates.
