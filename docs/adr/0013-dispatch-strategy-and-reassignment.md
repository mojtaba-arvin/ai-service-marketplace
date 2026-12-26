# ADR 0013: Versioned dispatch strategies and transactional reassignment

- Status: Accepted
- Date: 2026-12-27
- Related issue: #329
- Implementation: PR #1112

## Context

Dispatch must support three operator-configurable policies without weakening the existing tenant, provider eligibility, availability, capacity, and single-winner guarantees. Accepted assignments also need a safe recovery path when a provider times out, cancels, or is delayed. Reassignment must not leave an old booking active, create duplicate assignments, or silently imply a refund or movement of funds.

## Decision

1. Store strategy configuration as immutable, versioned records scoped to tenant + market + service category. Each change supersedes the prior version and writes an append-only audit record. A dispatch round pins the exact configuration ID, strategy type, and version.
2. Persist candidate evidence for every provider included in a round. After hard eligibility gates, rank candidates by oldest last-booking timestamp (never-booked providers first), then the number of bookings created in the previous 30 days (ascending), then stable provider ID. The age-first ordering provides an explicit starvation guardrail; recent load breaks ties. Persist the ranking-policy version and its load inputs with each candidate. Candidate order and strategy position are durable; provider eligibility and trust are rechecked when a pending sequential or customer-choice candidate becomes active.
3. Support three bounded policies:
   - **Broadcast:** all eligible candidates receive active offers within the configured fan-out.
   - **Sequential:** only the first candidate is active and notified. Decline or expiry activates the next still-eligible pending candidate. A round has a fixed upper expiry.
   - **Customer choice:** candidates remain pending and are visible only to the authenticated order owner. One append-only selection per round activates one provider offer; all other choices are superseded.
4. Keep offer transitions explicit: pending → offered → accepted/declined/expired, or pending/offered → superseded/expired. Candidate identity and evidence remain immutable. A pending offer's expiry may be shortened exactly once when it is activated.
5. Release an accepted assignment by inserting an immutable release record, cancelling its booked slot, marking the assignment released, superseding outstanding offers, and clearing the order's provider binding in one transaction. Reassignment attempts are bounded to three per order.
6. Accepting a replacement offer creates the new booking and assignment and binds the order to the new provider in one transaction. Existing partial unique indexes enforce at most one active booking and assignment.
7. Reassignment is operational recovery only. It does not create refunds, credits, ledger postings, or any other financial movement. Financial adjustments remain owned by the finance module and its explicit policies.

## Consequences

- Concurrent acceptance remains single-winner; a released historical assignment is retained for audit but is no longer active.
- Sequential progression is serialized by order/round locks and revalidates availability, capacity, membership, and trust before activating the next candidate.
- Customer choice is owner-authorized and immutable for each round; a new round is required if the selected provider declines or expires.
- The outbox records release, selection, offer activation, and round exhaustion events transactionally with their state changes.
- A release leaves the order accepted but unassigned until a new provider accepts. No host-side or human approval is required for ordinary timeout/cancellation/delay recovery.

## Alternatives considered

- **Mutable strategy rows:** rejected because historical rounds would silently change policy after dispatch.
- **Notify all providers for sequential/customer-choice:** rejected because it violates the strategy semantics and creates unnecessary provider load.
- **Delete old assignment/booking rows:** rejected because it destroys audit evidence and weakens recovery.
- **Clear assignment without a release record:** rejected because the database cannot prove why a booked provider was detached.
- **Issue an automatic refund on provider release:** rejected because provider reassignment is not a financial decision and must not imply a customer refund.
