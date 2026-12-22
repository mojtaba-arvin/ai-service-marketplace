# ADMIN-003 — tenant-scoped operational audit search

## Status and scope

This specification defines a read-only, bounded search surface over existing
immutable audit sources. It does not create a new mutable audit source, rewrite
audit writers, or claim runtime/API/UI implementation. Keep
`ADMIN-003.passes=false` until the implementation, security tests and
exact-head CI evidence are reviewed.

## Authorization and scope

- Require the dedicated persisted `operator:audit:read` grant defined by
  prerequisite issue #386. Do not substitute `operator:permissions:manage`,
  `case:read`, `analytics:read` or operator membership.
- Evaluate the grant at the Store/application boundary in the same transaction
  as the protected query using the authenticated server-side Actor.
- Derive tenant exclusively from the authenticated Actor and validate it
  against every source row or owning-module query boundary.
- Market scope is selected only from markets the authenticated actor is
  authorized to inspect; a market filter narrows the authorized tenant scope
  and cannot widen it. Platform-owned global events require platform-tenant
  audit-read authority.
- Request parameters never supply actor identity, tenant identity, role or
  permission. Cross-tenant and unauthorized market access fail closed.

## Source ownership and event model

Search only existing immutable audit/event sources. Use an owning-module public
read interface where available; otherwise use a narrowly scoped, documented
read-only SQL projection with an explicit owner and source contract.

The source inventory must record, for each source: owner, immutable event ID,
event timestamp, actor reference, tenant/market scope, event/action type,
resource/aggregate reference, outcome, reason and the safe before/after fields
that may be exposed. Do not query arbitrary operational tables or construct a
second mutable audit log. A source that cannot prove tenant attribution or
stable event identity is excluded and surfaced as unavailable, not guessed.

Normalize source records into a read-only response envelope while preserving
source name, source event ID and source timestamp. Do not rewrite or synthesize
historical audit events.

## Bounded filtering and pagination

Support the issue-defined filters: bounded time range, actor, action/event type,
aggregate/resource and outcome. Validate combinations and strict configured
limits before querying. Reject missing/unbounded time ranges, oversized filter
lists, malformed identifiers and unsupported source/action combinations.

Use deterministic ordering and an opaque stable cursor. The cursor must be bound
to the authenticated tenant, authorized market scope, normalized filter digest,
sort direction and last source position; reject tampering, expiry, filter
changes and cross-tenant reuse. Pagination must neither duplicate nor skip
events under concurrent inserts within the documented snapshot semantics.

Do not expose an offset-only pagination contract for potentially growing audit
streams. Do not claim a globally consistent snapshot across sources unless the
implementation actually provides one.

## Redaction and privacy

Redact before serialization using an allowlist of safe fields, not a denylist
applied to arbitrary payloads. Never return credentials, tokens, session data,
private evidence bytes or URLs, raw identity documents, private contact details,
precise location, or unredacted sensitive narratives.

Expose only safe summaries and opaque references where policy permits. Keep
redaction classification visible in each response and in the UI. Do not log raw
filters, sensitive payloads or cursor secrets. Search results and cursors are
private/no-store and subject to bounded response size and rate limits.

## Audit integrity and failure behavior

This feature is read-only and must not mutate source audit tables. It must not
repair, normalize in place, delete or backfill audit history. Preserve original
event identity, actor, scope, reason, timestamp and permitted before/after
summaries. If a source is unavailable or cannot establish its scope, omit it
with explicit completeness metadata rather than returning misleading empty
results.

Audit-search access itself may be recorded through an existing approved access
audit boundary; do not create a duplicate event source merely for this UI.

## Admin UI contract

The UI displays the active tenant and market scope, time range, applied filters,
source completeness and redaction state. It renders only fields returned by the
authorized server query. Hidden controls, route guards and disabled buttons are
not authorization. No mutation, replay, raw payload inspection or evidence
download is included.

## Required verification

- Explicit `operator:audit:read` grant succeeds; missing/revoked grant,
  permission-manager-only, case-read-only, analytics-read-only, support-only,
  non-operator and cross-tenant access deny.
- Cross-market and platform-scope tests prove filters cannot widen authority.
- Bounded time range, malformed/oversized filters and invalid combinations
  reject before unbounded query execution.
- Cursor tampering, expiry, filter mismatch, cross-tenant reuse, concurrent
  inserts and stable pagination are covered.
- Redaction tests prove credentials, tokens, private evidence references/URLs,
  identity documents, contact details, precise location and raw narratives
  never reach responses or logs.
- Source-unavailable and unattributed events are surfaced as incomplete or
  excluded, never fabricated as zero activity.
- Existing source audit tables remain unchanged and immutable.

## Dependency gate

Runtime implementation waits for all of the following to be merged:

- #312: complete ADMIN-001 transaction-bound dispatch authorization follow-up;
- #386: explicit `operator:audit:read` persisted grant;
- #313: shared operator route registry and initial admin shell;
- merged SUP-002 immutable support audit foundation and ADMIN-001 runtime
  authorization foundation.

No feature acceptance field is changed by this specification.
