# Adopter dispute policy bundle — contract draft

**Status:** contract skeleton only; no adopter-specific policy values are approved or configured.

**Owner:** Trust & Safety (TRUST-003 / #320), with Finance and adopter/product/legal review.

## Purpose

Dispute workflows require explicit, versioned adopter policy. The application must not invent dispute windows, evidence standards, liability rules, refund entitlements, jurisdictional rules, adjudicator hierarchy, appeal deadlines or retention periods.

This document defines the minimum provenance and fail-closed contract for collecting those inputs. It does not choose any policy value and does not authorize production disputes, refunds or settlements.

## Bundle identity and provenance

An approved bundle is scoped to exactly one market and service-risk profile and is immutable after approval.

Required metadata:

- `schema_version`: schema version identifier.
- `market_id` and `service_risk_profile`: exact marketconfig identifiers.
- `policy_version`: adopter-assigned immutable version.
- `status`: `NOT_CONFIGURED`, `APPROVED`, `EXPIRED` or `SUPERSEDED`.
- `source_reference`: opaque reference to the adopter-approved source document; not a public URL or raw document.
- `approver_reference`: opaque identity reference for the authorized approver.
- `approved_at`, `effective_from`, `effective_until`: explicit timestamps.
- `supersedes_policy_version`: optional reference to the prior version.

A bundle cannot be `APPROVED` without a source reference, approver, approval timestamp and effective interval. The approval and effective timestamps must be coherent. An expired or superseded bundle cannot authorize new transitions. Historical decisions retain the exact policy version used.

## Decision groups

Each decision group has its own status and provenance. Until an adopter supplies and approves its value, the group is `NOT_CONFIGURED` and its value is absent.

| Decision group | Required adopter input (no default) |
|---|---|
| Dispute window | Duration, unit, triggering event and clock semantics |
| Appeal window | Duration, unit, triggering event and clock semantics |
| Evidence policy | Accepted categories, minimum requirements, freshness and any prohibited evidence |
| Liability/outcome policy | Permitted outcome categories, decision criteria source and authority |
| Adjudicator policy | Authorized roles, assignment hierarchy, conflict/self-review rules and appeal independence |
| Remedy policy | Permitted remedy categories and the separate financial authorization boundary |
| Jurisdiction policy | Applicable jurisdictions, legal-entity constraints and required disclosures |
| Retention policy | Record classes, retention source and deletion/legal-hold constraints |

The table is a list of decision inputs, not a recommendation or default. The values and legal meaning must come from the adopter's authorized source.

## Fail-closed validation contract

1. A missing bundle, missing decision group, expired approval, invalid effective interval, unknown market/service-risk profile or mismatched scope yields `NOT_CONFIGURED` / blocked.
2. A decision group marked `APPROVED` must include its value and complete source/approver/effective provenance.
3. A decision group marked `NOT_CONFIGURED` must not contain a value that could be interpreted as a default.
4. Unknown fields, duplicate policy versions, cross-market references and supersession cycles are rejected.
5. A policy change creates a new immutable version; historical decisions are never reinterpreted under the latest policy.
6. No dispute deadline, evidence threshold, liability result, refund/credit entitlement, adjudicator authority or retention duration may be inferred from code, fixtures, model output or neighboring markets.
7. Policy configuration authorizes workflow rules only. It does not authorize a payment movement, ledger mutation, refund or settlement.

## Integration boundaries

- #320 consumes this contract for human-reviewed dispute workflow transitions.
- #217/#318 own private evidence storage, access authorization, deletion and recovery. This policy bundle never grants evidence-byte access.
- #308 owns separate financial case and remedy commands. A dispute decision is not a payment/refund command.
- #415 may consume only an authorized, redacted, read-only dispute context after #320 and TRUST-002 exist; AI cannot determine liability or invoke remedies.
- #232 owns shared persistence, API/OpenAPI and cross-module schema registration where required.

## Acceptance evidence still required

This draft is not an approved policy bundle. Before any market can enable TRUST-003, an adopter/product/legal authority must supply:

- approved source documents and explicit values for every required decision group;
- approver identity and approval timestamp;
- effective intervals and supersession plan;
- jurisdiction and financial-command ownership confirmation;
- tests proving every missing/expired/inconsistent input blocks safely.

Until then, no production dispute workflow is enabled and no policy values are inferred.
