# Professional Academy — PRO-ACADEMY

**Owner:** Professional Academy module  
**Integration issue:** #714  
**Shared-path coordinator:** #232  
**Migrations:** 074 (Academy persistence), 092 (dedicated `academy:publish` grant)  
**Status:** PR #1129 merged as `a8c5928976f8617e30e96fe46fb791b57ebee33c`; exact PR-head and post-merge main CI passed Repository Verification, Go race tests, PostgreSQL/browser/backup-restore E2E, production image builds, Full Compose, aggregate `verify`, CodeQL and dependency review. PR #1131 merged the branch-policy consistency fix at main SHA `4e88ca1401d0a2ade90cc867edcd107b38ffdb31`, enabling the required `docs/issue-N-acceptance` pattern. PRO-001 acceptance is recorded on the dedicated `docs/issue-341-acceptance` branch; parent #341 closes after that documentation PR merges.

## Purpose and boundaries

Professional Academy publishes immutable, localized learning modules and versioned assessments for professionals. It records attempts and produces evidence that Trust may review. An Academy score is not a credential approval, legal screening result, provider verification, or dispatch authorization.

- Module content is immutable after publication. Corrections create a new version for the same module and locale.
- Assessment versions pin one exact module version, a list of Catalog `service_categories.id` values, explicit pass threshold and attempt limit, and immutable question/option content.
- Correct-option identifiers remain in the private scoring boundary and are never included in learner assessment responses.
- Learner submissions persist answer and request digests only; raw answers and correct options are not stored in attempt rows.
- Attempts are tenant/professional/assessment-version scoped. A transaction-scoped advisory lock serializes attempt allocation and idempotent replay. Identical retries return the original result; changed content or market/locale conflicts.
- Passing evidence is submitted through the existing Trust credential/evidence lifecycle. It creates a `review_required` credential only. Trust owns consent, policy, expiry, review, revocation and dispatch eligibility. Missing Trust policy/evidence configuration fails closed.
- Dispatch never reads Academy attempt rows. Restricted categories require the matching active, reviewed Trust credential; unrestricted categories retain the existing verified-skill gate. A passing Academy attempt does not mutate provider skills or feature acceptance.

## Authorization

Publisher operations require an active same-tenant operator membership and the explicit `academy:publish` action grant, checked in the same PostgreSQL transaction as the write. Operator membership, Catalog management, or a generic role does not imply Academy publishing permission. Migration 092 preserves the dedicated least-privilege action after migration 084's action constraint.

Learner reads and submissions derive tenant and professional identity from the authenticated active membership. Client-supplied tenant/professional identifiers are not accepted.

## HTTP surface

| Method | Route | Purpose |
|---|---|---|
| POST | `/v1/operator/academy/modules` | Publish a module version; omit `module_id` to create a module, or supply an existing module ID to publish its next locale version. |
| POST | `/v1/operator/academy/assessments` | Publish an assessment version pinned to a published module version and Catalog categories. |
| GET | `/v1/professional/academy/assessments/{assessment_id}/{version}` | Read module content and learner-safe assessment questions/options. |
| POST | `/v1/professional/academy/assessments/{assessment_id}/{version}/attempts` | Submit answers with `Idempotency-Key`, market and locale. |

All responses are private/no-store. Request bodies reject unknown fields and are limited to 1 MiB. Attempt creation returns 201; an identical retry returns the original result with 200. Changed payloads conflict with 409. Correct-option identifiers are excluded from all learner DTOs.

## Persistence and evidence

Migration 074 owns immutable module, module-version, assessment, skill mapping, question/answer-key, and attempt records. Unique constraints protect version identity, per-professional idempotency, and attempt numbering. Mutation triggers reject updates/deletes. Attempt records include the exact market and locale used for subsequent Trust evidence; the adapter verifies these fields before reading a passed attempt.

Trust evidence contains only provenance and digests: assessment/module versions and content hashes, publisher identity references, attempt number, score/threshold, answer/request digests, submission time, and exact Trust policy scope. It contains no raw learner answers or answer key. Trust evidence must pass through the existing private evidence store and human review lifecycle.

## Acceptance checks

- Publisher grant required; no self-grant or cross-tenant access.
- New module creation and immutable successor versions.
- Assessment pins a real module version and valid Catalog category IDs.
- Learner response never serializes correct-option IDs.
- Invalid, missing, duplicate, or foreign answers are rejected.
- Concurrent submissions allocate one attempt number per idempotency request and respect max attempts.
- Identical retries replay; changed answers, assessment version, market or locale conflict.
- Raw answers are absent from persistence and Trust evidence.
- Passing evidence becomes review-required only; missing Trust policy or evidence storage cannot make a provider dispatchable.
- Dispatch continues to use Trust-reviewed credentials for restricted categories and does not query Academy attempts.
- Exact-head Repository Verification, PostgreSQL/browser integration, production image builds, Full Compose, Security, Work Item Guard and post-merge main checks pass before closing #714.
- PRO-001 acceptance is recorded in `feature_list.json` on the dedicated `docs/issue-341-acceptance` branch after exact-main validation; it becomes canonical when that PR merges.
