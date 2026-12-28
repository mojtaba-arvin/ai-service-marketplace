-- AI-007: metadata-only, append-only Support Copilot suggestion audit.
-- Raw case text, prompts, model output and customer data are intentionally absent.
CREATE TABLE IF NOT EXISTS support_copilot_suggestion_audits (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    case_id text NOT NULL REFERENCES support_cases(id) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    prompt_id text NOT NULL CHECK (length(btrim(prompt_id)) BETWEEN 1 AND 120),
    prompt_version text NOT NULL CHECK (length(btrim(prompt_version)) BETWEEN 1 AND 120),
    schema_version text NOT NULL CHECK (length(btrim(schema_version)) BETWEEN 1 AND 120),
    policy_decision text NOT NULL CHECK (length(btrim(policy_decision)) BETWEEN 1 AND 160),
    provider text NOT NULL DEFAULT '' CHECK (length(provider) <= 128),
    model_name text NOT NULL DEFAULT '' CHECK (length(model_name) <= 128),
    model_version text NOT NULL DEFAULT '' CHECK (length(model_version) <= 128),
    redaction_outcome text NOT NULL CHECK (redaction_outcome IN ('not_run','succeeded','failed')),
    redaction_policy_version text NOT NULL DEFAULT '' CHECK (length(redaction_policy_version) <= 128),
    input_sha256 text NOT NULL DEFAULT '' CHECK (input_sha256 = '' OR input_sha256 ~ '^[0-9a-f]{64}$'),
    evidence_refs jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(evidence_refs) = 'array'),
    result_sha256 text NOT NULL DEFAULT '' CHECK (result_sha256 = '' OR result_sha256 ~ '^[0-9a-f]{64}$'),
    confidence double precision CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)),
    abstained boolean NOT NULL,
    outcome text NOT NULL CHECK (outcome IN (
        'inference_disabled','policy_unavailable','inference_unavailable','redaction_failed',
        'retrieval_failed','retrieval_forbidden','evidence_verification_failed','no_grounding',
        'input_hash_failed','model_failed','invalid_output','result_hash_failed','generated','abstained'
    )),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS support_copilot_audits_tenant_created_idx
    ON support_copilot_suggestion_audits (tenant_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS support_copilot_audits_case_created_idx
    ON support_copilot_suggestion_audits (tenant_id, case_id, created_at DESC, id DESC);

CREATE OR REPLACE FUNCTION prevent_support_copilot_audit_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'support copilot suggestion audits are append-only' USING ERRCODE='23514';
END $$;

DROP TRIGGER IF EXISTS support_copilot_audits_immutable ON support_copilot_suggestion_audits;
CREATE TRIGGER support_copilot_audits_immutable
BEFORE UPDATE OR DELETE ON support_copilot_suggestion_audits
FOR EACH ROW EXECUTE FUNCTION prevent_support_copilot_audit_mutation();

DROP TRIGGER IF EXISTS support_copilot_audits_no_truncate ON support_copilot_suggestion_audits;
CREATE TRIGGER support_copilot_audits_no_truncate
BEFORE TRUNCATE ON support_copilot_suggestion_audits
FOR EACH STATEMENT EXECUTE FUNCTION prevent_support_copilot_audit_mutation();

COMMENT ON TABLE support_copilot_suggestion_audits IS
    'Append-only metadata-only provenance for advisory support copilot suggestions; never stores prompts, case text, generated content, PII or secrets.';
