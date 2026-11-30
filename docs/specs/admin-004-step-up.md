# ADMIN-004 — step-up approval for sensitive operations

## Status and scope

This document specifies the security contract for ADMIN-004. It does not claim
that step-up runtime code, a database migration, HTTP routes or admin UI exist.
Keep `ADMIN-004.passes=false` until implementation, PostgreSQL regressions and
exact-head CI/security evidence have been reviewed by the maintainer.

This capability supplements ADMIN-001. It must not replace, weaken or infer
persisted action grants, tenant isolation, immutable audit or the protected
operation's own authorization.

## Policy model

- A code-validated, versioned policy maps an exact consequential action to its
  required step-up mode, eligible approval scope, expiry bound and whether a
  distinct second approver is mandatory.
- Unknown actions and unconfigured high-impact operations fail closed. No
  global permissive default, role-based fallback or UI-only override exists.
- Policy values and approval thresholds are explicit adopter configuration.
  Do not invent market, legal, financial or risk thresholds.
- Policy changes are themselves authorized, versioned and immutably audited;
  the policy version used is frozen into each approval request.
- A policy cannot disable the independent ADMIN-001 action grant, tenant
  boundary, database invariants or immutable audit requirements.

## Request and proof binding

The server constructs a canonical request digest after parsing and validating
the protected operation. Client-supplied digests, actor identifiers, tenant IDs,
market scope, permissions and approval outcomes are never trusted.

A step-up approval is bound to all of the following:

- authenticated requester identity and tenant;
- exact market and resource/aggregate identity where applicable;
- exact action identifier;
- server-computed canonical request digest;
- immutable policy version;
- bounded expiry and a cryptographically unpredictable one-time nonce;
- required approval mode and approver constraints.

The proof is server-issued and server-validated. A role claim, session age,
static flag, UI confirmation, reusable bearer token or arbitrary request-body
field is not proof. The concrete factor/provider mechanism must be selected by
an explicit adopter security configuration; no live identity provider or
factor is assumed by this specification.

## Two-person approval

When policy requires a second approver:

- The approver must be a different authenticated identity from the requester.
- The approver must have an explicit, currently active permission appropriate
  to approve that exact action and scope. A generic operator role, UI access or
  `operator:permissions:manage` is not a substitute.
- The approval decision is bound to the same tenant, market/resource, action,
  request digest, policy version, expiry and nonce as the request.
- Self-approval, cross-tenant approval, scope substitution and approval after
  expiry fail closed.
- The policy must make the required approval authority explicit. If the
  existing persisted grant vocabulary cannot express it, extend that
  authorization contract through its owning issue before enabling the policy;
  do not bypass the grant allowlist or silently reuse an unrelated grant.

## Atomic consumption and replay safety

The protected operation must validate and consume the proof in the same
PostgreSQL transaction as its own persisted action-grant check and mutation.
The transaction must retain the necessary row locks until commit or rollback.

The proof is one-use. Replay, expiry, altered payload, wrong actor, wrong
tenant, wrong market/resource, wrong action, stale policy version, revoked
approval authority and concurrent reuse all fail. Two concurrent requests
cannot both consume the same nonce. A failed protected mutation rolls back
proof consumption; a committed protected mutation cannot leave the proof
reusable.

No route-only authorization or preflight transaction is sufficient. The
protected Store/application boundary remains authoritative.

## Immutable audit

Append-only audit evidence records the request, approval and terminal outcome
with, as applicable:

- requester and approver identities;
- tenant and market/resource scope;
- action and canonical request digest;
- policy version and required approval mode;
- reason, creation/approval/expiry/consumption timestamps;
- nonce/proof reference (never a reusable secret);
- outcome and protected aggregate reference.

Audit writes are transactional with the state transition they describe.
Database controls reject UPDATE, DELETE and TRUNCATE. Do not copy sensitive
request payloads, credentials or private evidence into the audit record.
Record bounded reason and safe before/after references only.

## Operational recovery

- Expired and abandoned requests remain non-executable and are handled by a
  bounded, auditable expiry/reconciliation path.
- Recovery must not reset nonce consumption, rewrite audit history, mint
  approval for a different payload or replay a previously consumed proof.
- If the proof service, policy store or audit append is unavailable, the
  consequential operation fails closed.
- Operational recovery and any administrative override require a separately
  authorized, reasoned and audited path; no emergency bypass is implied.

## Required verification

PostgreSQL-backed tests must cover valid approval, missing proof, invalid
factor/proof, unconfigured policy, expiry, replay, altered digest, wrong
actor/tenant/market/resource/action, stale policy version, revoked approval
authority, self-approval, concurrent nonce reuse, protected-operation rollback
and immutable audit. Tests must verify that proof consumption and the protected
mutation commit or roll back together.

HTTP/OpenAPI and UI tests must prove that request fields and hidden controls
cannot assert identity, tenant, approval or permission. No real provider
integration or production factor enrollment is claimed by fake-adapter tests.

## Dependency gate

ADMIN-004 depends on merged ADMIN-001 persisted action authorization,
SUP-002 append-only audit foundations and ADMIN-002's shared operator route
registry/admin shell from #313. Runtime implementation must wait for these
dependencies. Any missing action-specific approval grant authority must be
resolved in the authorization-owning scope before enabling two-person policy.

No `feature_list.json` acceptance field is changed by this specification.
