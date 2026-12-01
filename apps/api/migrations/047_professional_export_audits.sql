CREATE TABLE IF NOT EXISTS professional_export_audits (
    export_id char(64) PRIMARY KEY CHECK (export_id ~ '^[0-9a-f]{64}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    content_sha256 char(64) NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    row_count integer NOT NULL CHECK (row_count BETWEEN 0 AND 500),
    format text NOT NULL CHECK (format = 'csv'),
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, actor_identity_id, export_id),
    CHECK (period_end > period_start),
    CHECK (period_end <= period_start + interval '366 days')
);

CREATE INDEX IF NOT EXISTS professional_export_audits_tenant_actor_created_idx
    ON professional_export_audits(tenant_id, actor_identity_id, created_at DESC, export_id);

CREATE OR REPLACE FUNCTION reject_professional_export_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'professional export audit records are append-only';
END $$;

DROP TRIGGER IF EXISTS professional_export_audits_immutable
    ON professional_export_audits;
CREATE TRIGGER professional_export_audits_immutable
BEFORE UPDATE OR DELETE ON professional_export_audits
FOR EACH ROW EXECUTE FUNCTION reject_professional_export_audit_mutation();

DROP TRIGGER IF EXISTS professional_export_audits_no_truncate
    ON professional_export_audits;
CREATE TRIGGER professional_export_audits_no_truncate
BEFORE TRUNCATE ON professional_export_audits
FOR EACH STATEMENT EXECUTE FUNCTION reject_professional_export_audit_mutation();
