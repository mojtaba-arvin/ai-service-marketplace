# AI-006 — Dispute Triage Copilot Integration Contract

**Status:** contract-only. Runtime integration is blocked on the dispute and private-evidence dependencies below. This document does not claim AI-006 acceptance.

## Existing foundation

PR #177 merged an advisory backend boundary that produces a case summary, evidence-cited facts, missing information and possible next steps. It redacts before inference, requires citations, rejects decision-authority fields and exposes no persistence, order mutation or payment operations. This issue must integrate that boundary; it must not duplicate it.

## Dependency gates

1. **TRUST-003:** #320 must provide the human-reviewed dispute aggregate, authorized read boundary, evidence references, adjudicator assignment and immutable decision audit.
2. **TRUST-002:** #217 and #318 must provide the separately authorized private-evidence reference/access boundary. The copilot must not bypass it.
3. **PLAT-004:** existing prompt/evaluation governance from PR #46 remains authoritative.
4. **Evaluation:** #89 owns adversarial, privacy and prompt-version gates.
5. **Shared integration:** coordinate route, schema and OpenAPI changes through #232 where those shared paths are owned there.

Until the dependencies are ready, this branch is limited to contracts and offline boundary tests. Do not add a parallel dispute table, evidence store, adjudication API or premature UI route.

## Authorized context boundary

- Derive tenant and actor from the authenticated request; never accept caller-selected tenant scope as authority.
- Read dispute data only through the TRUST-003 public application boundary. The caller must be an active, currently assigned and authorized adjudicator for that dispute.
- Revalidate tenant, assignment, case state and permissions on every request. Revoked, stale, cross-tenant or unassigned access fails closed.
- Resolve citations through the TRUST-002 evidence authorization boundary. A citation is an opaque reference plus the minimum safe excerpt/metadata permitted by policy; never pass raw evidence bytes, object keys, filesystem paths, signed URLs or storage credentials to the model.
- Apply redaction before model invocation and before logging. Model/provider errors must not echo raw sensitive payloads.

## Advisory output contract

The only allowed output concepts are:

- summary: concise, provenance-preserving summary of the dispute record.
- established_facts: bounded statements, each with one or more citations to references retrieved for this exact dispute.
- missing_information: explicit gaps; do not infer missing facts.
- possible_next_steps: non-binding procedural suggestions grounded in the configured workflow.

Reject unknown fields and any output that attempts to express or imply a final verdict, liability, fault, coverage, refund, settlement, compensation, payout, order-state change, moderation action or adjudicator instruction. No tools or mutation capabilities are supplied to the model.

A citation is valid only if it resolves to an authorized reference returned for this dispute in the current request. Fabricated, stale, cross-case, inaccessible or untrusted references invalidate the output. Facts and suggestions remain distinguishable; a suggestion is never represented as an established fact.

## Human decision boundary

The copilot is read-only. It cannot assign an adjudicator, change dispute status, accept/reject evidence, determine liability, approve a refund or settle a claim. Any consequential action is a separate TRUST-003 command requiring current authorization, a bounded reason and same-transaction append-only audit. AI output alone is never sufficient authority.

## Failure behavior

- Missing dispute policy, missing evidence authorization, stale assignment, unavailable provider, timeout, malformed JSON, prompt-injection signal or invalid citation returns an explicit unavailable/abstain result.
- Failure never changes dispute state, order state or ledger state.
- No default dispute deadline, evidence standard, liability rule, refund entitlement, jurisdictional rule or retention period is invented.
- No paid/live model or provider execution is required for CI; deterministic offline fakes are mandatory.

## Required verification after dependencies merge

- Cross-tenant, non-adjudicator, revoked reviewer, stale assignment and unauthorized evidence denial.
- Redaction before inference and proof that raw evidence, contact details, credentials and storage paths are absent from prompts/logs.
- Prompt injection in dispute text and evidence cannot add tools, instructions or decision fields.
- Citation fabrication, stale/cross-case citations, missing references and reordered evidence are rejected deterministically.
- Unknown fields including verdict/liability/refund/settlement/claim/order mutation are rejected.
- Timeout, provider outage, missing policy and malformed output produce abstention without state mutation.
- Golden/adversarial evaluation, PostgreSQL integration and browser E2E cover the integrated path.

## Acceptance boundary

This document does not change feature_list.json, passes or verified_by. AI-006 remains unaccepted until the dependency-backed integration and exact-head evidence are reviewed by the project maintainer.
