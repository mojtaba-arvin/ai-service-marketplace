# Support knowledge base (SUP-003)

The support knowledge base is a versioned, market- and locale-scoped source of approved guidance. It is owned by the support domain and exposed through the `SupportKnowledgeRetriever` interface; callers do not read knowledge tables directly.

## Scope and authorization

- Tenant support routes resolve the authenticated identity against the configured tenant's active support membership. The tenant ID is never accepted from a request body or query string.
- Tenant article operations require an explicit support-agent grant:
  - `support:knowledge:read`
  - `support:knowledge:write`
  - `support:knowledge:review`
  - `support:knowledge:publish`
- Platform article operations use the platform tenant and require the dedicated operator grant `support:knowledge:platform:manage`.
- Tenant retrieval returns published platform articles plus published articles belonging to the authenticated tenant. It never returns another tenant's content.
- Platform management routes return platform-scoped content only. Platform content is visible to tenant support agents only after publication and only with the tenant read grant.
- A read-only support agent can read only the published revision; agents with write/review/publish grants can inspect the current working revision. Cross-tenant article IDs return not-found so article existence is not disclosed.

## Article lifecycle

1. A writer creates a draft or creates a new revision.
2. The writer submits the current draft for review.
3. A separately authorized reviewer approves or rejects it. The author cannot review their own revision.
4. A separately authorized publisher publishes an approved revision.
5. An authorized publisher may retire the article.

Published revisions are immutable. Corrections create a new revision; the previous published revision remains the retrieval target until the new revision is successfully published. Revision creation requires the caller's expected current revision number; stale concurrent edits fail with a conflict instead of superseding a newer revision. Publication pointer changes and append-only audit events occur in one transaction. Article and revision rows cannot be deleted; audit events cannot be updated, deleted or truncated.

## Retrieval

- Search uses PostgreSQL full-text search with the deterministic `simple` configuration.
- Market and locale must match an enabled market's supported locale exactly. No default-locale fallback is performed.
- Only the article's active published revision is returned. Draft, in-review, rejected, superseded and retired content is never a fallback.
- Results include article ID, revision, scope, market, locale, category, policy version, approval timestamp and publication timestamp.
- Search is bounded (query length and result limit) and has no external search provider or cache. Storage/configuration failure is reported as unavailable; stale cached or draft content is not returned.

## Audit and privacy

Lifecycle mutation events (including explicit draft-revision supersession) record actor, scope, revision, reason, before/after state and timestamps. Content bodies are not copied into audit events; the revision content hash provides integrity provenance. Read/export auditing is not enabled because no repository policy currently defines its scope or retention. No read/export endpoint is exposed by this module.

The module does not mutate support cases, send messages, invoke AI actions, provision provider credentials or claim production-market readiness.
