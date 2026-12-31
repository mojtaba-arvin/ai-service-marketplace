# ADR-0016: Tenant-scoped generic moderation and independent appeals

- Status: Accepted
- Date: 2026-12-30
- Owners: Trust domain
- Related: TRUST-007 (#327), ORDER-006 (#335), ADR-0002, ADR-0004, ADR-0005, ADR-0007, ADR-0015

## Context

The marketplace contains user-generated content beyond bilateral order reviews. Reusing the order-review workflow for every source would couple Trust to each source schema and make source modules surrender ownership of their records. A generic moderation boundary is needed for report intake, human review, non-destructive visibility controls, author notices and independent appeals. ORDER-006 is already implemented and accepted as a source of review records, but its submission, eligibility, pair-publication and reputation rules must remain unchanged.

The platform must not invent a prohibited-content taxonomy, response deadline, appeal-count limit, jurisdiction-specific speech rule or retention duration. A moderation action must not rewrite or erase the source record. AI may not make or execute final moderation decisions.

## Decision

1. **Source modules own content and provenance.** A trusted `ModerationSourceResolver` returns the tenant, source type/id/version, author identity and source snapshot. The reporting client cannot provide or override the author, tenant, snapshot or digest. The first adapter reads ORDER-006 order-review records; other modules can register additional adapters.
2. **Trust owns the moderation overlay.** Trust persists the immutable canonical source snapshot and SHA-256 digest, reports, case state, visibility disposition, appeals and append-only audit events. The source record remains owned and unchanged by its source module. `unchanged`, `limited` and `hidden` are non-destructive visibility overlays, not source-record mutations.
3. **Policy is adopter-authored and versioned.** A tenant operator with `policy:manage` creates a draft and explicitly approves it. Every new report names an approved policy version. The immutable document supplies reason codes, action codes and an explicit appeals-enabled value. Draft and retired versions cannot open new cases; existing cases continue to use their retained policy version. No default policy or policy values are supplied.
4. **Human review is mandatory.** A moderator with `trust:reviews:moderate` chooses policy-defined action and reason codes. There is no automated final-action endpoint or AI decision path. Every state transition has a before/after event in the same transaction.
5. **Appeals are independent and versioned.** Only the affected source author may appeal an adverse action when the policy enables appeals. There is no platform-defined appeal-count limit. Each appeal captures the case decision version. Assignment requires an active same-tenant operator with `trust:reviews:appeal`; the assigned reviewer must differ from the appellant and original moderator. Only that reviewer can decide. A decision advances the case version; other appeals against the old version are superseded, and a later upheld decision may be appealed again.
6. **Evidence and audit are append-only.** Policy events, reports, case events and appeal history cannot be updated or deleted. Database triggers protect immutable source provenance and require matching before/after events for case, appeal and policy lifecycle updates. Transactional outbox events expose report, notice, appeal, assignment, decision and supersession changes without publishing source snapshots.
7. **Retention is not inferred.** No expiry or retention deletion is performed. A separate adopter-defined retention policy and verified lifecycle are required before deletion or expiry can be introduced.

## Consequences

- Generic UGC modules can use the same moderation and appeal lifecycle without transferring ownership of their source records.
- Operators see tenant-scoped immutable evidence; authors see only their own notices and appeal outcomes.
- The initial order-review adapter demonstrates reuse without changing ORDER-006 submission, eligibility, publication, withdrawal or reputation behavior.
- Tenant policy configuration is a prerequisite for new cases. A missing, draft, retired or invalid policy fails closed.
- Independent appeal review and case decision-versioning prevent self-review and stale concurrent appeal decisions.
- No universal content taxonomy, SLA, appeal limit, jurisdiction rule or retention period is silently introduced.

## Alternatives considered

- **Move source content into Trust:** rejected because each source module must remain authoritative for its records and schema.
- **Let clients submit snapshots and author identities:** rejected because callers could forge provenance or report across tenants.
- **Reuse ORDER-006 moderation as the generic engine:** rejected because order-review eligibility and pair-publication are source-specific.
- **Apply a built-in global moderation policy:** rejected because prohibited-content rules, action mappings and appeal availability require adopter approval.
- **Use AI as the final moderator or appeal reviewer:** rejected because consequential moderation decisions require an authorized human.
- **Delete or rewrite source content after a moderation decision:** rejected because moderation is a visibility overlay and the source record remains immutable.
- **Invent default deadlines, appeal limits or retention periods:** rejected because no approved adopter policy supplies those values.
