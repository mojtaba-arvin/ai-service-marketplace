CREATE TABLE IF NOT EXISTS provider_availability_schedules (
    provider_id text PRIMARY KEY REFERENCES provider_profiles(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    timezone text NOT NULL CHECK (length(btrim(timezone)) BETWEEN 1 AND 80),
    enabled boolean NOT NULL DEFAULT true,
    weekly_windows jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(weekly_windows)='array'),
    exceptions jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(exceptions)='array'),
    version integer NOT NULL DEFAULT 1 CHECK (version>0),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id),
    updated_by_identity_id text NOT NULL REFERENCES phone_identities(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS provider_availability_schedules_tenant_enabled_idx
    ON provider_availability_schedules(tenant_id,enabled,provider_id);

CREATE TABLE IF NOT EXISTS provider_availability_schedule_audit (
    id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES provider_profiles(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id),
    action text NOT NULL CHECK (action IN ('created','replaced','paused','resumed')),
    previous_version integer,
    new_version integer NOT NULL CHECK (new_version>0),
    previous_snapshot jsonb,
    new_snapshot jsonb NOT NULL CHECK (jsonb_typeof(new_snapshot)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(provider_id,new_version),
    CHECK (previous_version IS NULL OR previous_version<new_version)
);

CREATE INDEX IF NOT EXISTS provider_availability_schedule_audit_provider_idx
    ON provider_availability_schedule_audit(provider_id,new_version DESC);

CREATE OR REPLACE FUNCTION reject_provider_availability_schedule_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'provider availability schedule audit is append-only';
END $$;

DROP TRIGGER IF EXISTS provider_availability_schedule_audit_immutable
    ON provider_availability_schedule_audit;
CREATE TRIGGER provider_availability_schedule_audit_immutable
    BEFORE UPDATE OR DELETE ON provider_availability_schedule_audit
    FOR EACH ROW EXECUTE FUNCTION reject_provider_availability_schedule_audit_mutation();

CREATE OR REPLACE FUNCTION reject_provider_availability_schedule_audit_truncate()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'provider availability schedule audit is append-only';
END $$;

DROP TRIGGER IF EXISTS provider_availability_schedule_audit_no_truncate
    ON provider_availability_schedule_audit;
CREATE TRIGGER provider_availability_schedule_audit_no_truncate
    BEFORE TRUNCATE ON provider_availability_schedule_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_provider_availability_schedule_audit_truncate();

REVOKE UPDATE, DELETE, TRUNCATE ON provider_availability_schedule_audit FROM PUBLIC;
