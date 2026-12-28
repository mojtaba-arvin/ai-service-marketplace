# Internal order lifecycle state machine

## Compatibility boundary

The internal lifecycle is stored in `orders.internal_state` and is not part of the public `orders.status` contract. Existing response JSON, OpenAPI schemas, the legacy status enum, and `order.state_changed` outbox payloads remain unchanged. Internal transitions do not emit new lifecycle events and do not initiate payment capture, settlement, refunds, escrow release, or provider-side actions.

## States

| State | Meaning |
| --- | --- |
| `DRAFT` | Unsubmitted order draft; the current creation API begins at `REQUESTED`. |
| `REQUESTED` | Customer submitted the order. |
| `MATCHING` | Dispatch is selecting or replacing a professional. |
| `OFFERED` | One or more dispatch offers are available. |
| `ACCEPTED` | A professional accepted the assignment. |
| `EN_ROUTE` | Professional has started travel; no current public command emits this state. |
| `ARRIVED` | Professional arrival; no current public command emits this state. |
| `IN_PROGRESS` | Work has started. |
| `VARIATION_PENDING` | A professional-proposed quote variation awaits customer decision. |
| `COMPLETED_BY_PRO` | Professional marked work complete. |
| `CONFIRMED` | Customer approved completion. |
| `AUTO_CONFIRMED` | A future policy-controlled auto-confirmation; no timer is inferred by this migration. |
| `SETTLED` | A future explicit finance settlement state; an internal escrow-hold reversal is not settlement. |
| `DISPUTED` | A dispute is open. |
| `RESOLVED` | A dispute was explicitly resolved. |
| `CANCELLED_CUSTOMER` | Customer cancellation. |
| `CANCELLED_PROFESSIONAL` | Professional cancellation. |
| `CANCELLED_OPERATOR` | Operator cancellation. |
| `CANCELLED_SYSTEM` | System cancellation or legacy cancellation with no actor evidence. |

## Role-checked transition graph

- Customer: `DRAFT → REQUESTED`; `COMPLETED_BY_PRO → CONFIRMED`; resolve a pending variation back to its prior `ACCEPTED` or `IN_PROGRESS` state; customer cancellation from pre-completion states.
- Operator/system: `REQUESTED → MATCHING → OFFERED`; `OFFERED → MATCHING` when an expired/rejected round is retried; `ACCEPTED → MATCHING` for reassignment; explicit finance settlement from `CONFIRMED` or `AUTO_CONFIRMED`; dispute resolution from `DISPUTED`.
- Professional or dispatch system: `OFFERED → ACCEPTED`; professional: `ACCEPTED → EN_ROUTE → ARRIVED → IN_PROGRESS` (the current contract also permits the existing direct `ACCEPTED → IN_PROGRESS` path); `ACCEPTED/IN_PROGRESS → VARIATION_PENDING`; `IN_PROGRESS → COMPLETED_BY_PRO`.
- System: `COMPLETED_BY_PRO → AUTO_CONFIRMED` only when an explicit system policy path exists.
- Customer/operator/system can open a dispute from `ACCEPTED` through `SETTLED` states. A dispute then moves only to `RESOLVED` through operator/system action.
- Pre-completion states support distinct customer, professional, operator, and system cancellation terminal states. The current implemented cancellation command is customer-owned; other typed outcomes are represented in the graph without inventing commands.

The transition helper locks the order row, verifies tenant ownership, checks the current state and actor role, then updates `internal_state` and inserts the audit record in the same transaction. A repeated/stale transition fails closed.

## Audit contract

`order_lifecycle_audit` is tenant-scoped and append-only. Each committed transition records:

- tenant and order IDs;
- nullable `from_state` for initial creation/backfill and a required `to_state`;
- actor identity (nullable only for explicitly system/backfill records);
- actor role;
- stable reason code;
- database timestamp.

Update, delete, and truncate are rejected. The database guard only permits application state/audit writes through the transaction helper's local transaction context. Initial tenant-scoped order creation appends exactly one `NULL → REQUESTED` record.

## Legacy backfill

Migration `096_order_lifecycle_state_machine.sql` derives state from legacy `orders.status` and available evidence:

- `requested`, `accepted`, and `in_progress` map directly;
- completed orders with a completion approval become `CONFIRMED`, otherwise `COMPLETED_BY_PRO`;
- cancelled orders with customer cancellation evidence become `CANCELLED_CUSTOMER`, otherwise `CANCELLED_SYSTEM`;
- disputed orders become `DISPUTED`;
- pending quote variations, active dispatch offers, and released assignments refine the legacy projection where their records exist.

Historical actor identity and reason are not guessed. Where evidence identifies the prior state, the audit records it (completion from `COMPLETED_BY_PRO`, cancellation from the cancellation record's `from_status`, pending variation from legacy `accepted`/`in_progress`, active offers from `MATCHING`, and released assignments from `ACCEPTED`). Otherwise `from_state` is null. Backfill rows use a null actor, role `system`, reason `legacy_backfill`, and the order's original creation timestamp; completion, cancellation, and pending-variation rows retain the real actor and evidence timestamp where available. Orders without a tenant receive the deterministic internal projection but no tenant-scoped audit row; their tenant is not inferred.

## Current integration points

Initial scheduled-order creation; dispatch matching/offers/acceptance/reassignment; professional start/completion (including offline start); customer cancellation/completion approval; and quote-variation proposal/decision use the guarded helper. `EN_ROUTE`, `ARRIVED`, `AUTO_CONFIRMED`, `SETTLED`, and dispute resolution remain explicit graph states until an existing product/finance contract can legitimately trigger them. The lifecycle layer never fabricates those events.
