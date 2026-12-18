-- Explicit professional-to-market association. Tenant and market remain separate dimensions.
CREATE UNIQUE INDEX IF NOT EXISTS provider_profiles_id_tenant_uidx
    ON provider_profiles (id, tenant_id);

CREATE TABLE IF NOT EXISTS provider_market_memberships (
    id text PRIMARY KEY,
    provider_id text NOT NULL,
    tenant_id text NOT NULL,
    market_code text NOT NULL,
    active boolean NOT NULL DEFAULT true,
    version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    created_by_identity_id text NOT NULL,
    updated_by_identity_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT provider_market_memberships_provider_market_key UNIQUE (provider_id, market_code),
    CONSTRAINT provider_market_memberships_id_provider_tenant_market_key UNIQUE (id, provider_id, tenant_id, market_code),
    CONSTRAINT provider_market_memberships_provider_tenant_fk
        FOREIGN KEY (provider_id, tenant_id) REFERENCES provider_profiles(id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT provider_market_memberships_market_fk
        FOREIGN KEY (market_code) REFERENCES markets(code) ON DELETE RESTRICT,
    CONSTRAINT provider_market_memberships_created_by_fk
        FOREIGN KEY (created_by_identity_id) REFERENCES phone_identities(id) ON DELETE RESTRICT,
    CONSTRAINT provider_market_memberships_updated_by_fk
        FOREIGN KEY (updated_by_identity_id) REFERENCES phone_identities(id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS provider_market_memberships_tenant_provider_active_market_idx
    ON provider_market_memberships (tenant_id, provider_id, active, market_code);

CREATE TABLE IF NOT EXISTS provider_market_membership_audit (
    id text PRIMARY KEY,
    membership_id text NOT NULL,
    provider_id text NOT NULL,
    tenant_id text NOT NULL,
    market_code text NOT NULL,
    actor_identity_id text NOT NULL,
    action text NOT NULL CHECK (action IN ('enrolled', 'reactivated', 'deactivated')),
    previous_active boolean,
    new_active boolean NOT NULL,
    previous_version integer,
    new_version integer NOT NULL CHECK (new_version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT provider_market_membership_audit_version_key UNIQUE (membership_id, new_version),
    CONSTRAINT provider_market_membership_audit_membership_fk
        FOREIGN KEY (membership_id, provider_id, tenant_id, market_code)
        REFERENCES provider_market_memberships(id, provider_id, tenant_id, market_code) ON DELETE RESTRICT,
    CONSTRAINT provider_market_membership_audit_actor_fk
        FOREIGN KEY (actor_identity_id) REFERENCES phone_identities(id) ON DELETE RESTRICT,
    CONSTRAINT provider_market_membership_audit_transition_check CHECK (
        (action = 'enrolled' AND previous_active IS NULL AND previous_version IS NULL
            AND new_active = true AND new_version = 1)
        OR
        (action = 'reactivated' AND previous_active = false AND previous_version IS NOT NULL
            AND new_active = true AND new_version = previous_version + 1)
        OR
        (action = 'deactivated' AND previous_active = true AND previous_version IS NOT NULL
            AND new_active = false AND new_version = previous_version + 1)
    )
);

CREATE INDEX IF NOT EXISTS provider_market_membership_audit_tenant_provider_market_created_idx
    ON provider_market_membership_audit (tenant_id, provider_id, market_code, created_at, id);

CREATE OR REPLACE FUNCTION prevent_provider_market_membership_reassignment()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'provider market membership identity is immutable' USING ERRCODE = '55000';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS provider_market_memberships_identity_immutable ON provider_market_memberships;
CREATE TRIGGER provider_market_memberships_identity_immutable
BEFORE UPDATE ON provider_market_memberships
FOR EACH ROW EXECUTE FUNCTION prevent_provider_market_membership_reassignment();

CREATE OR REPLACE FUNCTION prevent_provider_market_membership_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'provider market membership audit is append-only' USING ERRCODE = '55000';
END;
$$;

DROP TRIGGER IF EXISTS provider_market_membership_audit_no_update_delete ON provider_market_membership_audit;
CREATE TRIGGER provider_market_membership_audit_no_update_delete
BEFORE UPDATE OR DELETE ON provider_market_membership_audit
FOR EACH ROW EXECUTE FUNCTION prevent_provider_market_membership_audit_mutation();

DROP TRIGGER IF EXISTS provider_market_membership_audit_no_truncate ON provider_market_membership_audit;
CREATE TRIGGER provider_market_membership_audit_no_truncate
BEFORE TRUNCATE ON provider_market_membership_audit
FOR EACH STATEMENT EXECUTE FUNCTION prevent_provider_market_membership_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON provider_market_membership_audit FROM PUBLIC;
