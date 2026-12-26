# GROW-001 — Referral tokens and first-order attribution

**Implementation issue:** #286  
**Migration:** 081  
**Status:** implementation merged to `main` at `ee9e77cf273cbfff18e22b2b963fc11f1c0c1bf9`; product/feature acceptance remains separate and has not been changed by this implementation.

## Ownership and boundary

Growth owns referral-token issuance, validation, disabling, token hashing, attribution provenance and unique reward-eligibility claims. Orders owns order creation, first-order eligibility, idempotency and the transaction that binds an eligible order to Growth attribution. Growth receives the Orders transaction only to append Growth-owned rows; it does not read or write Orders tables.

Finance owns money movement. This feature records eligibility only: it does not calculate reward amounts, issue credits, create ledger entries, or initiate payouts. Analytics consumes events later and is not on the order-creation path.

## Token lifecycle

- Tokens are tenant-scoped, opaque 256-bit random values encoded as canonical unpadded base64url.
- Only a SHA-256 digest is persisted. The raw token is returned once to its authenticated customer-owner and is never logged.
- Creation requires an explicit future `expires_at`; no implicit expiry or reward policy is invented.
- A token can be shared with multiple invitees in the same tenant. Each invitee can receive at most one first-order attribution.
- The owner can disable a token once. Expired, disabled, malformed, unknown, cross-tenant and self-referral tokens fail closed.
- Validation responses do not disclose inviter identity or distinguish unknown from expired/disabled tokens.

## First-order semantics

A first order is the first order row ever created for the customer in the tenant. A previous order remains disqualifying even if it is later cancelled or otherwise not completed; the feature does not reinterpret order history as successful-order history.

Orders locks the customer's active tenant membership row before the first-order check and order insert. This serializes concurrent order creation for that customer. If a referral token is supplied and any prior order exists, the referral order request is rejected; the caller can retry without a referral token. The referral attribution and reward-eligibility claim are inserted in the same database transaction as the order. A failure to validate or persist attribution rolls back the order.

The order idempotency payload includes a SHA-256 fingerprint of the optional referral token. An exact replay returns the original order; changing or removing the token on replay conflicts. Raw token material is not stored in the Orders table.

## Attribution and claim uniqueness

Each attribution records tenant, token, inviter, invitee, order, rule version and creation time. Unique constraints enforce one attribution per invitee and one attribution per order. A separate append-only reward-eligibility claim row is unique per attribution and claim key. It is not a payment or ledger instruction.

The rule version is `referral-first-order-v1`. Self-referral and cross-tenant attribution are rejected. Attribution and claim evidence are append-only; token rows may only transition once from enabled to disabled.

## HTTP surface

- `POST /v1/growth/referrals/tokens`: authenticated customer; requires explicit `expires_at`; returns token ID, raw token once and expiry.
- `POST /v1/growth/referrals/validate`: authenticated customer; returns a generic validity result.
- `DELETE /v1/growth/referrals/tokens/{token_id}`: authenticated token owner disables the token.
- `POST /v1/orders`: accepts optional `referral_token`; the Orders transaction owns first-order eligibility and calls Growth to persist attribution.

All routes require an active same-tenant customer principal. No client-supplied inviter or invitee identity is trusted.
