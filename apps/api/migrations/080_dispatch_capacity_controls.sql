-- DISP-005: audited, tenant-scoped, time-bounded regional capacity controls.
-- Ordered after notification preferences migration 079.

-- Dedicated operator grant for capacity controls. Preserve the existing
-- explicit allowlist; never infer authority from the operator role.
ALTER TABLE operator_action_grants
    DROP CONSTRAINT operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read','incident:review',
        'incident:evidence:manage','operator:audit:read','market:configure','catalog:manage',
        'policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage',
        'finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish',
        'finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage','growth:content:author','growth:content:review',
        'growth:content:publish','finance:invoice:issue','finance:invoice:read',
        'finance:invoice:correct','finance:invoice:export','finance:tax-config:manage',
        'finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage',
        'dispatch:capacity:manage'
    ));
ALTER TABLE operator_permission_events
    DROP CONSTRAINT operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read','incident:review',
        'incident:evidence:manage','operator:audit:read','market:configure','catalog:manage',
        'policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage',
        'finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish',
        'finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage','growth:content:author','growth:content:review',
        'growth:content:publish','finance:invoice:issue','finance:invoice:read',
        'finance:invoice:correct','finance:invoice:export','finance:tax-config:manage',
        'finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage',
        'dispatch:capacity:manage'
    ));

-- Tenant-scoped, time-bounded dispatch capacity controls.
-- A closed matching scope blocks candidate selection and offer creation.
CREATE TABLE dispatch_capacity_scopes (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT CHECK (market_code ~ '^[A-Z]{2,8}
    category_id text NOT NULL REFERENCES service_categories(id) ON DELETE RESTRICT CHECK (length(btrim(category_id)) BETWEEN 1 AND 120),
    region_code text NOT NULL CHECK (region_code ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,79}
    city_code text NOT NULL CHECK (city_code ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,79}
    area_code text NOT NULL CHECK (area_code ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,79}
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
),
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

CREATE INDEX dispatch_capacity_scopes_lookup_idx
    ON dispatch_capacity_scopes
       (tenant_id, market_code, category_id, region_code, city_code, area_code, effective_from, effective_until)
    WHERE status = 'closed';

CREATE TABLE dispatch_capacity_scope_audit (
    id text PRIMARY KEY,
    scope_id text NOT NULL REFERENCES dispatch_capacity_scopes(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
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

CREATE INDEX dispatch_capacity_scope_audit_tenant_created_idx
    ON dispatch_capacity_scope_audit (tenant_id, created_at, id);

CREATE FUNCTION reject_dispatch_capacity_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch capacity audit is append-only';
END $$;

CREATE TRIGGER dispatch_capacity_scope_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_capacity_scope_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

CREATE TRIGGER dispatch_capacity_scope_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_capacity_scope_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_capacity_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_capacity_scope_audit FROM PUBLIC;
