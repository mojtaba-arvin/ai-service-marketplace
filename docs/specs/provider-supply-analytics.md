# Provider supply analytics snapshot

**Maintainer acceptance (2026-12-31):** AN-002 funnel/provider-supply metrics are accepted on the bounded, provider-neutral source contract. Provider lifecycle events are produced by PR #1054; the event-derived market-level snapshot/query merged in PR #1055 at `641148c7c913e48e10d564ff06e7e813baebf82e` from exact head `eac274a8b1166f3653bba6a9492c348da2e61aca`. Exact-head CI #51677836407, Security #51677836384 and Commit Identity #51678480736 passed. The source remains active-generation immutable event facts with event-time policy 068; empty/missing/untrusted/late sources are unavailable, incomplete or correction-required, never zero. No Provider/Trust operational-table joins, production sink activation or inferred market/traffic metadata are allowed. External B2B activation #626 remains separate and default-off.

Issue: #297  
Producer contract: #947  
Source: Analytics projection generation, migration 030 and event-time policy 068  
Policy: `provider-supply-event-time-v1` (72-hour allowed lateness)

## Query model

Provider supply is a stock metric derived from canonical lifecycle events, not from Provider/Trust operational tables. The Analytics package reads only the active generation's immutable `analytics_event_facts`, its quarantine/duplicate provenance, the outbox pending state and the existing consumer processing records.

`QueryProviderSupplySnapshot` computes an on-demand snapshot. No second snapshot table or scheduled snapshot worker is required: the immutable event facts plus the deterministic reducer are the source of truth. This avoids duplicate derived state and keeps replay/rebuild semantics tied to an explicit generation.

The caller supplies the tenant, two-letter market code, market-local calendar date and timezone loaded from persisted market configuration. `MarketLocalDayBounds` uses IANA timezone rules and returns an exclusive [start,end) interval; DST days may be 23 or 25 hours. The snapshot cutoff is the final nanosecond before the next local midnight. Server timezone and client-provided timezone are never used.

## Lifecycle facts

Only these events contribute to the verified-and-active stock count:

- `provider.verified`
- `provider.activated`
- `provider.deactivated`
- `provider.revoked`

Provider booking events belong to the same event-time family but are not stock transitions and do not affect this count. Only `traffic_class=production` is eligible. Demo/test events are excluded; missing market or traffic classification makes source completeness unavailable rather than being inferred as production.

The reducer applies verification and active state per provider within one tenant and market. It returns only an aggregate count and provenance/status metadata; provider IDs and personal data never leave the query boundary.

## Completeness and finality

The query reads one active projection generation in a read-only repeatable-read transaction and reports:

- `incomplete`: pending lifecycle events, relevant quarantine, untrusted ingestion provenance, or missing market/traffic metadata.
- `correction_required`: late facts excluded from the active generation or duplicate re-order conflicts requiring a correction generation.
- `immature`: the local day has eligible source events but its exclusive end is newer than the database-clock 72-hour watermark.
- `corrected`: late events were included by an explicitly authorized correction generation and the period is mature.
- `finalized`: complete production source, no pending/quarantine/untrusted/excluded facts, no unresolved late/duplicate correction, at least one eligible event, and the period is mature.
- `unavailable`: no eligible production lifecycle events exist for that market/day. This is not a zero-supply claim.

A missing active generation is `incomplete`, never an available zero. The watermark comes from database wall clock, not the maximum observed event time or outbox sequence.

## Privacy and ownership

- No reads from Provider/Trust profiles, credentials, service areas, availability, dispatch, booking or order tables.
- No names, phone numbers, addresses, coordinates, verification evidence or provider IDs are returned.
- Tenant and market filters are applied to every source/provenance query.
- Existing append-only event facts, quarantine, duplicates and generation rebuild behavior are reused.
- No migration, shared route, API/OpenAPI change, external sink or scheduler is allocated to #297.
