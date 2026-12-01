# Non-cash entitlement expiry policy

## Policy

Every newly authored `non_cash_entitlement` finance rule version must explicitly choose one immutable policy:

- `none`: the issued entitlement has no expiry.
- `after_duration`: the entitlement expires after the configured positive number of seconds from its issuance timestamp.

`after_duration` requires `entitlement_expiry_duration_seconds` in the range 1 through 9,223,372,036 seconds (the maximum representable Go `time.Duration` in whole seconds). `none` must not carry a duration. Cash rules must omit both fields.

## Compatibility

Existing rule versions whose policy is NULL are legacy versions and retain their previous no-expiry behavior. Migration 057 does not backfill or mutate existing rule versions or entitlements. New non-cash rule-version inserts cannot omit the policy. A legacy NULL policy is accepted only when reading/calculating an already-persisted version; authoring a new version requires an explicit policy.

## Issuance and evidence

The database clock is read immediately before the application and entitlement inserts, inside the same transaction. The application timestamp, entitlement `issued_at`, and `expires_at` are derived atomically from that timestamp. The expiry policy and duration are part of the immutable rule version, rule snapshot, and application fingerprint.

Expiry remains a one-way `issued -> expired` transition. An entitlement cannot expire before its configured boundary; the exact boundary is eligible. No caller-supplied timestamp or entitlement input can override the rule policy.

## Scope

This adds fields to the existing finance-rule contract and persists expiry metadata; it does not add a public route, UI, provider integration, or retroactive expiry job.
