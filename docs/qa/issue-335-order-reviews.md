# ORDER-006 bilateral review workflow — acceptance evidence

## Verified main revision

- Implementation PR: #1170 (squash-merged automatically).
- Main SHA: `54700d0c2e27b18afca3b2a76702893adcb311be`.
- Exact-main verification: [GitHub Actions run #52538032635](https://github.com/mojtaba-arvin/ai-service-marketplace/actions/runs/52538032635) — passed.
- The exact-main run completed Repository Verification, PostgreSQL/browser integration, Full Compose verification, production API/worker image builds, and Python, JavaScript/TypeScript, and Go CodeQL.

## Regression coverage

PostgreSQL integration:
- `TestOrderReviewsBilateralIdempotencyModerationAppealAndDisputeReleasePostgres`

Policy and deterministic projection:
- `TestDefaultPolicyValidation`
- `TestPolicyValidatesTextAndPrivateEvidenceBounds`
- `TestPolicyRejectsUnconfiguredDimensionsAndAcceptsConfiguredOnes`
- `TestExplicitReviewWindowIsEnforced`
- `TestPairPublicationRequiresBothApprovedAndNoActiveDispute`
- `TestCompletedOrderStates`
- `TestNormalizeStrictRejectsDuplicateNormalizedDimensions`
- `TestNormalizeStrictCanonicalizesTextAndEvidenceOrder`

The PostgreSQL suite covers completed-order eligibility, tenant/participant authorization, one review per direction, idempotent replay and changed-payload conflict, concurrent submission, immutable review content, moderation and withdrawal, appeal authorization/decision, append-only audit events, conflict-of-interest rejection, bilateral publication, dispute suppression/release, and public reputation projection. Migration 097 is registered in the production migration runner and guarded by migration tests.

## Acceptance boundary

- Reviews are limited to eligible participants of completed orders, with one review per direction.
- Moderation and appeals are auditable; reputation publication follows deterministic policy and suppresses disputed/withdrawn reviews.
- No payment, settlement, production provider, paid inference, or real-money behavior is enabled.
- No legal or market-specific policy defaults are inferred; unconfigured review dimensions fail closed.
