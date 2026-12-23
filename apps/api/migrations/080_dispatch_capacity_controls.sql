-- Tenant-scoped, time-bounded dispatch capacity controls.
-- A closed matching scope blocks candidate selection and offer creation.
CREATE TABLE IF NOT EXISTS dispatch_capacity_scopes (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    category_id text NOT NULL REFERENCES service_categories(id) ON DELETE RESTRICT,
    region_code text NOT NULL CHECK (length(btrim(region_code)) BETWEEN 1 AND 120),
    city_code text NOT NULL CHECK (length(btrim(city_code)) BETWEEN 1 AND 120),
    area_code text NOT NULL CHECK (length(btrim(area_code)) BETWEEN 1 AND 120),
    status text NOT NULL CHECK (status IN ('open','closed')),
    effective_from timestamptz NOT NULL,
    effective_until timestamptz NOT NULL,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    updated_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (effective_until > effective_from),
    UNIQUE (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from)
);

CREATE INDEX IF NOT EXISTS dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE IF NOT EXISTS dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('opened','closed','window_updated')),
    previous_version integer,
    new_version integer NOT NULL CHECK (new_version > 0),
    previous_snapshot jsonb,
    new_snapshot jsonb NOT NULL CHECK (jsonb_typeof(new_snapshot) = 'object'),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (scope_id, new_version),
    CHECK (previous_version IS NULL OR previous_version < new_version)
);

CREATE INDEX IF NOT EXISTS dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE OR REPLACE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

DROP TRIGGER IF EXISTS dispatch_capacity_scope_audit_immutable
    ON dispatch_capacity_scope_audit;
CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

DROP TRIGGER IF EXISTS dispatch_capacity_scope_audit_no_truncate
    ON dispatch_capacity_scope_audit;
CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
