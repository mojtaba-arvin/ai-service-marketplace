# ADMIN-002 — operator console UX contract

Tracking: [Issue #313](https://github.com/mojtaba-arvin/ai-service-marketplace/issues/313)

Status: UX contract for the initial admin shell now present on main via PR #435. The Feature Flags screen remains an unavailable placeholder until persisted flag API, authorization, migration and shared route integration are complete. This document does not claim feature acceptance.

## Operator task

An authorized operator must be able to answer four questions before changing a flag:

1. What capability does this registered flag control?
2. What is its effective value for this tenant, market, and optional category?
3. Which scope supplied that value, and which more-specific overrides exist?
4. What will change, which version is being edited, and why is the change being made?

The page is an operational view of server-authoritative state. It is not a policy editor and cannot grant permissions.

## Information architecture

- **Flag inventory:** closed registry keys only; show owner, description, safe default, supported scopes, and whether the key is currently configured.
- **Effective state:** choose market and optional category; show effective value, inherited/explicit source, source version, and any disabled parent market/category state.
- **Overrides:** list tenant default, market override, and category override separately. Never present an override as if it were the tenant default.
- **Audit history:** newest first, bounded and paginated; show actor, target scope, reason, before/after value, version transition, and timestamp. Never expose another tenant's rows.
- **Change review:** preview the target scope, current value/version, proposed value, and impact boundary before submit.

## Safe interaction rules

- The UI displays only server-returned registered keys and validated values; no free-form key creation or arbitrary JSON editor.
- A missing, unknown, disabled, or failed state is never rendered as enabled. Use an explicit unavailable/unknown state.
- Market and category selectors are populated from authoritative API data. A category is selectable only under its valid enabled market.
- Every mutation requires a reason and carries the version last read by the UI.
- On version conflict, preserve the operator's draft locally, refresh authoritative state, show the competing version/value, and require an explicit resubmission. Never auto-retry a stale write.
- On authorization denial, do not reveal whether a target exists. Do not offer a client-side workaround or hide the server denial.
- A successful response refreshes effective state and audit history from the server; optimistic state must not be treated as committed.
- Destructive or broad-scope changes receive a clear scope confirmation. No bulk mutation is included in v1.

## Accessibility and operational quality

- All controls are keyboard reachable and have visible focus.
- Effective value and inheritance source are conveyed in text, not color alone.
- Loading, empty, unavailable, unauthorized, conflict, and server-error states have distinct labels and recovery guidance.
- Audit timestamps use an explicit timezone and retain the server's canonical timestamp.
- The UI shows the last successful refresh time and does not imply real-time consistency beyond the API's documented direct-read contract.

## Integration and authorization boundaries

The initial client shell and navigation registry are present on main via PR #435. The separate Go operator API route registry and single dispatch hook remain pending #232 shared-path allocation. #312 is merged through PR #389. Implement feature pages inside the existing shell; do not create a standalone console, duplicate router, or independent dispatch path.

Every read and write is authorized server-side using the authenticated actor's tenant and persisted operator grant. Hiding controls is not authorization. Flag values cannot change access policy or bypass authentication, tenant isolation, finance, trust, or safety rules.

## Verification checklist

- Keyboard-only navigation and accessible status announcements.
- No unknown/missing/error state renders as enabled.
- Tenant/market/category context remains visible throughout edit and audit flows.
- Stale version conflict preserves draft but requires explicit operator resubmission.
- Unauthorized and cross-tenant states do not disclose target existence or audit data.
- Audit rows expose the required provenance and no unrelated tenant data.
- UI cannot create arbitrary keys, values, scopes, or permissions.
