# ADMIN-002 — market-scoped feature-flag configuration

## Status and scope

This specification defines the contract for ADMIN-002. It does not claim that the
feature-flag implementation, migration, API, shared route registry or admin UI
exists. The implementation must keep `ADMIN-002.passes=false` until the
maintainer has reviewed exact-head tests and CI/security evidence.

Existing market configuration remains owned by `markets.go` and migration 026.
Do not duplicate or rewrite market settings or `market_config_audit`.

## Authorization boundary

- Every flag write is an operator-sensitive configuration operation.
- Authorize with the existing persisted `market:configure` grant, evaluated
  against the platform tenant using `authorizeOperatorTx` in the same
  PostgreSQL transaction as the flag mutation and audit append.
- Operator membership alone is not authority. Missing, revoked, malformed or
  cross-tenant grants deny by default.
- Derive actor identity and tenant only from the authenticated server-side
  `Actor`; never accept an actor, tenant or permission from request input.
- Read APIs must still require an explicit read permission if one is introduced;
  do not infer read authority from UI visibility or from a write grant.
- A flag must never bypass authentication, tenant isolation, persisted operator
  grants, step-up policy, finance invariants, trust/safety controls, audit
  immutability or other security boundaries. These controls are enforced
  independently of flag evaluation.

## Closed typed vocabulary

The implementation must use a code-owned, closed registry. Each registered key
has one immutable value type, validation rule, documented owner and safe default.
Unknown keys, duplicate registry definitions, type mismatches and invalid values
are rejected. Arbitrary caller-defined keys and untyped JSON configuration are
not supported.

The initial registry must contain only keys explicitly approved by their owning
product feature. This preparation does not invent rollout switches or silently
make existing capabilities conditional. Adding a key requires an owning-feature
decision, tests for its default and all supported values, and an explicit
statement that the key cannot weaken a security or financial invariant.

## Targeting and resolution

- A registered key has a required global default.
- Optional overrides may target one enabled market or one category within an
  enabled market.
- Resolution order is category override, then market override, then global
  default. Missing overrides fall through; disabled/unknown markets and
  unavailable categories fail closed rather than activating an override.
- The effective-value response must explain the selected value, source scope,
  key type, registry/default version and configuration version without
  disclosing unrelated tenant or operator data.
- Category identifiers are validated against the canonical catalog. The caller
  cannot use a category override to expose a disabled category or bypass
  ancestor visibility.

## Persistence, versioning and immutable audit

The implementation proposal must use additive storage, separate from
`markets` and `market_config_audit`. Each scoped value is versioned and has a
stable unique key/scope tuple. A write supplies the expected current version;
stale writes return a conflict and never silently overwrite newer state.

Within one transaction:

1. Acquire a deterministic lock for the exact flag/scope tuple.
2. Recheck the expected version and validate market/category state.
3. Authorize the operator grant under the same transaction.
4. Persist the new value/version.
5. Append an immutable audit event containing actor, platform authorization
   scope, flag key/type, target scope, reason, timestamp, prior/new versions and
   before/after values.
6. Commit the configuration and audit together.

Audit events are append-only at the database boundary (UPDATE, DELETE and
TRUNCATE rejected). Failed validation, stale versions, authorization denial or
transaction rollback must leave neither a configuration change nor an audit
event. No existing audit writer or permission schema may be rewritten.

## Read consistency and cache policy

Do not introduce a cache in this slice. Resolve flags from the authoritative
database on each request and document the resulting read-after-commit behavior.
This avoids inventing a cache-staleness window or invalidation protocol before
there is measured need. If a cache is proposed later, it requires a separate
decision with a numeric maximum staleness bound, version-aware invalidation,
restart behavior and tests for stale reads and concurrent writes.

## HTTP and admin UI contract

- Register routes through the shared operator admin route registry owned by
  this issue; do not add ad-hoc routes beside it.
- Validate request size, key, typed value, scope and expected version before
  mutation; use stable conflict/validation/forbidden responses.
- OpenAPI must describe the closed key/value contract, target scope, version
  precondition, effective-value explanation and audit history.
- The UI displays key/type, effective value, target scope, version and audit
  history. It must not treat hidden/disabled controls as authorization.
- Every mutation requires a bounded non-empty reason. No bulk import, wildcard
  targeting, arbitrary scripts, remote evaluation or client-side policy engine
  is included.

## Required verification

- Valid global, market and category values; deterministic precedence and
  effective-value explanation.
- Unknown key, malformed typed value, duplicate/invalid scope, disabled market,
  disabled/hidden category and invalid category ancestry fail closed.
- Missing/revoked grant, wrong tenant, non-operator and request-supplied actor
  or tenant are denied.
- Concurrent writes serialize; stale expected versions conflict; failed writes
  create no audit event.
- Audit actor/scope/reason/before-after/version fields are correct and
  UPDATE/DELETE/TRUNCATE are rejected.
- Reads observe committed writes without an application cache; no stale cache
  behavior is claimed.
- OpenAPI, route registration and admin UI contract tests verify that UI state
  does not grant authority.

## Dependency gate

The feature implementation must not proceed until ADMIN-001's transaction-bound
authorization follow-up in issue #312 is merged and the shared admin route
registry can be added without normalizing an unresolved authorization gap.
The existing ADMIN-001 grant, bootstrap and immutable permission-audit
foundations are prerequisites, not a reason to duplicate them.

No `feature_list.json` acceptance field is changed by this specification.
