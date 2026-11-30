# M10 Growth — localized service-region content contract

**Feature:** GROW-003  
**Implementation issue:** #288  
**Status:** implementation in progress; this document does not assert acceptance.

## Ownership

Growth owns editorial records, immutable content versions, author/reviewer/publisher lifecycle, rendered metadata and sitemap eligibility. Catalog remains authoritative for service identity and market visibility. Platform market configuration remains authoritative for enabled markets, locales, locale direction and policy version. Growth must resolve those public boundaries; it must not copy catalog tables into a second catalog or infer market availability.

## Authorization

Role membership is eligibility, not authority. Every sensitive operation is enforced in the Growth Store transaction against an active same-tenant operator membership and a persisted grant for the exact action.

The action vocabulary is intentionally disjoint:

- `growth:content:author`: create and edit draft versions.
- `growth:content:review`: approve or reject a submitted version.
- `growth:content:publish`: publish an approved version, schedule it, or unpublish it.

A principal may hold more than one grant only when explicitly provisioned. The author of a version cannot review or publish that same version, even if they hold those grants. A reviewer cannot publish unless separately granted. Publisher authority does not imply author or reviewer authority. Support membership, generic operator membership, catalog management, market configuration and permissions-management grants do not imply any Growth action. Public reads require no operator authority and return only the currently published immutable version.

Grant/revoke operations remain within the existing operator-permission administration trust boundary and are not exposed as self-service Growth actions. Unknown action strings fail closed. Grant and revoke events must be auditable; no bootstrap or automatic role-to-grant migration is introduced here.

## Content lifecycle and provenance

A content record is keyed by service, canonical region, market and locale. Draft edits create a new monotonically versioned row; they never overwrite an existing version. Lifecycle is:

`draft → submitted → approved | rejected`

`approved → scheduled | published → unpublished | retired`

`scheduled → published | cancelled`

Rejected drafts may be edited only by creating a new version. Approved versions are immutable. Publication records publisher identity, approval reference, timestamps and the exact source provenance. Unpublish is an explicit, audited action that removes sitemap eligibility and public resolution without deleting historical versions. Scheduled publication is not public until its due time and must re-check current service/region/market visibility and approval before activation.

AI output is an untrusted draft. Persist provenance (origin kind, provider/model identifier where available, prompt/template version, generation timestamp and source references) separately from the public content body. AI cannot submit, approve, schedule or publish. Human-authored content also requires the configured review policy; author/reviewer separation is mandatory for this feature.

## Public resolution and SEO

The public resolver accepts exact market, locale, service and canonical region identifiers. It must fail closed for unknown or disabled market/locale, hidden or disabled service/category, unavailable region, missing translation, non-published state, not-yet-due schedule or unpublished content. No cross-market or implicit locale fallback is permitted.

Canonical path generation is deterministic and derived from configured market/locale plus stable service and region slugs. Canonical URLs are absolute only from an explicitly configured public origin; request Host headers are never trusted. Locale alternates include only published, independently eligible translations. Title, description and structured data are derived from the same immutable version. Draft/rejected/scheduled/unpublished rows and editorial metadata are never exposed publicly.

Sitemap output includes only currently published, eligible canonical URLs. Ordering and serialization are deterministic. Thin or duplicate pages must be rejected by an explicit substantive-content policy before review; this contract does not invent search-engine ranking or indexing claims.

## Data and integration constraints

- Use the catalog public application boundary for service identity and market visibility; never query another module's private tables.
- Use the immutable market configuration registry for exact market/locale/policy resolution; no default market, locale or policy fallback.
- Keep author/reviewer/publisher identity and editorial provenance out of public DTOs.
- Do not expose customer, professional, order, review or operational data in public content.
- Public responses should be cacheable only by immutable published version identity; publication, unpublication and visibility changes must invalidate or version the affected route/sitemap cache.
- Shared OpenAPI, event, migration registry or route registration changes require coordination with the integration owner identified by repository workflow rules.

## Required verification

Test author/reviewer/publisher separation, author self-review denial, reviewer-without-publisher denial, catalog/market permission non-inheritance, revoked grant denial, cross-tenant denial, immutable approved/published versions, AI provenance and non-publication, schedule boundary behavior, disabled service/region/market/locale fail-closed behavior, canonical stability, locale isolation, alternates, public DTO privacy, sitemap exclusion and deterministic ordering.

No live search-engine submission, analytics credential, ranking, indexing or production deployment claim is implied by repository tests.
