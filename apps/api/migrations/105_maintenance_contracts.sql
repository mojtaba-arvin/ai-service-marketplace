-- B2B-004A: immutable maintenance-contract revisions and guarded lifecycle.
-- Contract management records commercial terms only; it does not create orders,
-- payment operations, invoices, ledger postings or recurring execution.

CREATE TABLE IF NOT EXISTS maintenance_contracts (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    organization_id text NOT NULL,
    contract_code text NOT NULL CHECK (length(btrim(contract_code)) BETWEEN 1 AND 80),
    state text NOT NULL CHECK (state IN ('draft','pending_approval','active','suspended','terminated')),
    current_version_id text,
    created_by_identity_id text NOT NULL,
    created_by_identity_role text NOT NULL CHECK (created_by_identity_role IN ('customer','professional','operator','support')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    suspended_at timestamptz,
    terminated_at timestamptz,
    UNIQUE (id, tenant_id, organization_id),
    UNIQUE (tenant_id, organization_id, contract_code),
    FOREIGN KEY (organization_id, tenant_id)
        REFERENCES organizations(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, tenant_id, created_by_identity_id, created_by_identity_role)
        REFERENCES organization_memberships(organization_id, tenant_id, identity_id, identity_role) ON DELETE RESTRICT,
    CHECK ((state = 'suspended') = (suspended_at IS NOT NULL)),
    CHECK ((state = 'terminated') = (terminated_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS maintenance_contracts_org_state_idx
    ON maintenance_contracts(tenant_id, organization_id, state, created_at DESC);

CREATE TABLE IF NOT EXISTS maintenance_contract_versions (
    id text PRIMARY KEY,
    contract_id text NOT NULL,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    version_no integer NOT NULL CHECK (version_no > 0),
    effective_from timestamptz NOT NULL,
    effective_until timestamptz,
    service_scope jsonb NOT NULL CHECK (
        jsonb_typeof(service_scope) = 'array'
        AND jsonb_array_length(service_scope) BETWEEN 1 AND 50
        AND octet_length(service_scope::text) <= 16384
    ),
    frequency jsonb NOT NULL CHECK (
        jsonb_typeof(frequency) = 'object'
        AND octet_length(frequency::text) <= 4096
    ),
    entitlements jsonb NOT NULL CHECK (
        jsonb_typeof(entitlements) = 'array'
        AND octet_length(entitlements::text) <= 16384
    ),
    limits jsonb NOT NULL CHECK (
        jsonb_typeof(limits) = 'array'
        AND octet_length(limits::text) <= 16384
    ),
    approval_requirements jsonb NOT NULL CHECK (
        jsonb_typeof(approval_requirements) = 'object'
        AND octet_length(approval_requirements::text) <= 4096
    ),
    price_basis jsonb NOT NULL CHECK (
        jsonb_typeof(price_basis) = 'object'
        AND octet_length(price_basis::text) <= 4096
    ),
    cancellation_terms jsonb NOT NULL CHECK (
        jsonb_typeof(cancellation_terms) = 'object'
        AND octet_length(cancellation_terms::text) BETWEEN 2 AND 8192
    ),
    renewal_terms jsonb NOT NULL CHECK (
        jsonb_typeof(renewal_terms) = 'object'
        AND octet_length(renewal_terms::text) BETWEEN 2 AND 8192
    ),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256) = 32),
    created_by_identity_id text NOT NULL,
    created_by_identity_role text NOT NULL CHECK (created_by_identity_role IN ('customer','professional','operator','support')),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (contract_id, version_no),
    UNIQUE (id, contract_id, tenant_id, organization_id),
    FOREIGN KEY (contract_id, tenant_id, organization_id)
        REFERENCES maintenance_contracts(id, tenant_id, organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, tenant_id, created_by_identity_id, created_by_identity_role)
        REFERENCES organization_memberships(organization_id, tenant_id, identity_id, identity_role) ON DELETE RESTRICT,
    CHECK (effective_until IS NULL OR effective_until > effective_from)
);

CREATE INDEX IF NOT EXISTS maintenance_contract_versions_effective_idx
    ON maintenance_contract_versions(contract_id, effective_from DESC, version_no DESC);

ALTER TABLE maintenance_contracts
    ADD CONSTRAINT maintenance_contracts_current_version_fk
    FOREIGN KEY (current_version_id, id, tenant_id, organization_id)
    REFERENCES maintenance_contract_versions(id, contract_id, tenant_id, organization_id)
    ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE IF NOT EXISTS maintenance_contract_version_properties (
    version_id text NOT NULL,
    contract_id text NOT NULL,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    property_id text NOT NULL,
    property_code_snapshot text NOT NULL,
    property_name_snapshot text NOT NULL,
    country_code_snapshot text NOT NULL CHECK (country_code_snapshot ~ '^[A-Z]{2}$'),
    region_code_snapshot text NOT NULL,
    city_code_snapshot text NOT NULL,
    area_code_snapshot text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (version_id, property_id),
    FOREIGN KEY (version_id, contract_id, tenant_id, organization_id)
        REFERENCES maintenance_contract_versions(id, contract_id, tenant_id, organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (property_id, tenant_id, organization_id)
        REFERENCES properties(id, tenant_id, organization_id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS maintenance_contract_version_properties_property_idx
    ON maintenance_contract_version_properties(tenant_id, organization_id, property_id, version_id);

CREATE TABLE IF NOT EXISTS maintenance_contract_approvals (
    id text PRIMARY KEY,
    contract_id text NOT NULL,
    version_id text NOT NULL,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    approved_by_identity_id text NOT NULL,
    approved_by_identity_role text NOT NULL CHECK (approved_by_identity_role IN ('customer','professional','operator','support')),
    approved_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id),
    FOREIGN KEY (version_id, contract_id, tenant_id, organization_id)
        REFERENCES maintenance_contract_versions(id, contract_id, tenant_id, organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, tenant_id, approved_by_identity_id, approved_by_identity_role)
        REFERENCES organization_memberships(organization_id, tenant_id, identity_id, identity_role) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS maintenance_contract_audit_events (
    id text PRIMARY KEY,
    contract_id text NOT NULL,
    version_id text NOT NULL,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    actor_identity_id text NOT NULL,
    actor_identity_role text NOT NULL CHECK (actor_identity_role IN ('customer','professional','operator','support')),
    action text NOT NULL CHECK (action IN ('created','revised','approved','suspended','terminated')),
    reason_code text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (
        jsonb_typeof(details) = 'object'
        AND octet_length(details::text) <= 8192
    ),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (version_id, contract_id, tenant_id, organization_id)
        REFERENCES maintenance_contract_versions(id, contract_id, tenant_id, organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, tenant_id, actor_identity_id, actor_identity_role)
        REFERENCES organization_memberships(organization_id, tenant_id, identity_id, identity_role) ON DELETE RESTRICT,
    CHECK ((action IN ('suspended','terminated')) = (reason_code IS NOT NULL)),
    CHECK (reason_code IS NULL OR reason_code ~ '^[a-z0-9][a-z0-9._-]{0,79}$')
);

CREATE INDEX IF NOT EXISTS maintenance_contract_audit_scope_idx
    ON maintenance_contract_audit_events(tenant_id, organization_id, contract_id, created_at DESC);

CREATE TABLE IF NOT EXISTS maintenance_contract_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    actor_identity_id text NOT NULL,
    actor_identity_role text NOT NULL CHECK (actor_identity_role IN ('customer','professional','operator','support')),
    command_type text NOT NULL CHECK (command_type IN ('create','revise','approve','suspend','terminate')),
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash) = 32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    contract_id text NOT NULL,
    version_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (contract_id, tenant_id, organization_id)
        REFERENCES maintenance_contracts(id, tenant_id, organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (version_id, contract_id, tenant_id, organization_id)
        REFERENCES maintenance_contract_versions(id, contract_id, tenant_id, organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, tenant_id, actor_identity_id, actor_identity_role)
        REFERENCES organization_memberships(organization_id, tenant_id, identity_id, identity_role) ON DELETE RESTRICT,
    UNIQUE (tenant_id, organization_id, actor_identity_id, command_type, idempotency_key_hash)
);

CREATE INDEX IF NOT EXISTS maintenance_contract_commands_contract_idx
    ON maintenance_contract_commands(tenant_id, organization_id, contract_id, created_at DESC);

CREATE OR REPLACE FUNCTION reject_maintenance_contract_immutable_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'maintenance contract history is append-only';
END;
$$;

CREATE OR REPLACE FUNCTION require_maintenance_contract_current_version()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    current_id text;
BEGIN
    SELECT current_version_id INTO current_id
      FROM maintenance_contracts
     WHERE id = NEW.id AND tenant_id = NEW.tenant_id AND organization_id = NEW.organization_id;
    IF current_id IS NULL THEN
        RAISE EXCEPTION 'maintenance contract requires a current version';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER maintenance_contract_current_version_required
AFTER INSERT OR UPDATE ON maintenance_contracts
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION require_maintenance_contract_current_version();

CREATE OR REPLACE FUNCTION guard_maintenance_contract_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state <> 'draft' OR NEW.current_version_id IS NOT NULL
       OR NEW.suspended_at IS NOT NULL OR NEW.terminated_at IS NOT NULL THEN
        RAISE EXCEPTION 'maintenance contracts must be created as draft without a version pointer';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS maintenance_contracts_initial_state_guard ON maintenance_contracts;
CREATE TRIGGER maintenance_contracts_initial_state_guard
BEFORE INSERT ON maintenance_contracts
FOR EACH ROW EXECUTE FUNCTION guard_maintenance_contract_insert();

CREATE OR REPLACE FUNCTION require_maintenance_contract_version_properties()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    property_count integer;
BEGIN
    SELECT count(*) INTO property_count
      FROM maintenance_contract_version_properties
     WHERE version_id = NEW.id;
    IF property_count < 1 THEN
        RAISE EXCEPTION 'maintenance contract versions require at least one property';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER maintenance_contract_version_properties_required
AFTER INSERT ON maintenance_contract_versions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION require_maintenance_contract_version_properties();

CREATE OR REPLACE FUNCTION guard_maintenance_contract_update()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    transition_enabled text;
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.organization_id IS DISTINCT FROM OLD.organization_id
       OR NEW.contract_code IS DISTINCT FROM OLD.contract_code
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_by_identity_role IS DISTINCT FROM OLD.created_by_identity_role
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'maintenance contract identity is immutable';
    END IF;

    IF NEW.state IS DISTINCT FROM OLD.state
       OR NEW.current_version_id IS DISTINCT FROM OLD.current_version_id
       OR NEW.suspended_at IS DISTINCT FROM OLD.suspended_at
       OR NEW.terminated_at IS DISTINCT FROM OLD.terminated_at
       OR NEW.updated_at IS DISTINCT FROM OLD.updated_at THEN
        transition_enabled := current_setting('app.maintenance_contract_transition', true);
        IF transition_enabled IS DISTINCT FROM 'enabled' THEN
            RAISE EXCEPTION 'maintenance contract transitions require the guarded helper';
        END IF;

        IF NEW.state IS DISTINCT FROM OLD.state AND NOT (
            (OLD.state = 'draft' AND NEW.state IN ('pending_approval','active','terminated'))
            OR (OLD.state = 'pending_approval' AND NEW.state IN ('active','terminated'))
            OR (OLD.state = 'active' AND NEW.state IN ('pending_approval','suspended','terminated'))
            OR (OLD.state = 'suspended' AND NEW.state IN ('active','pending_approval','terminated'))
        ) THEN
            RAISE EXCEPTION 'invalid maintenance contract state transition';
        END IF;
    END IF;

    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS maintenance_contracts_guard ON maintenance_contracts;
CREATE TRIGGER maintenance_contracts_guard
BEFORE UPDATE ON maintenance_contracts
FOR EACH ROW EXECUTE FUNCTION guard_maintenance_contract_update();

CREATE OR REPLACE FUNCTION reject_maintenance_contract_root_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'maintenance contract identities cannot be deleted';
END;
$$;

DROP TRIGGER IF EXISTS maintenance_contracts_no_delete ON maintenance_contracts;
CREATE TRIGGER maintenance_contracts_no_delete
BEFORE DELETE ON maintenance_contracts
FOR EACH ROW EXECUTE FUNCTION reject_maintenance_contract_root_delete();

DROP TRIGGER IF EXISTS maintenance_contract_versions_immutable ON maintenance_contract_versions;
CREATE TRIGGER maintenance_contract_versions_immutable
BEFORE UPDATE OR DELETE ON maintenance_contract_versions
FOR EACH ROW EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_version_properties_immutable ON maintenance_contract_version_properties;
CREATE TRIGGER maintenance_contract_version_properties_immutable
BEFORE UPDATE OR DELETE ON maintenance_contract_version_properties
FOR EACH ROW EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_approvals_immutable ON maintenance_contract_approvals;
CREATE TRIGGER maintenance_contract_approvals_immutable
BEFORE UPDATE OR DELETE ON maintenance_contract_approvals
FOR EACH ROW EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_audit_events_immutable ON maintenance_contract_audit_events;
CREATE TRIGGER maintenance_contract_audit_events_immutable
BEFORE UPDATE OR DELETE ON maintenance_contract_audit_events
FOR EACH ROW EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_commands_immutable ON maintenance_contract_commands;
CREATE TRIGGER maintenance_contract_commands_immutable
BEFORE UPDATE OR DELETE ON maintenance_contract_commands
FOR EACH ROW EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_versions_no_truncate ON maintenance_contract_versions;
CREATE TRIGGER maintenance_contract_versions_no_truncate
BEFORE TRUNCATE ON maintenance_contract_versions
FOR EACH STATEMENT EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_version_properties_no_truncate ON maintenance_contract_version_properties;
CREATE TRIGGER maintenance_contract_version_properties_no_truncate
BEFORE TRUNCATE ON maintenance_contract_version_properties
FOR EACH STATEMENT EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_approvals_no_truncate ON maintenance_contract_approvals;
CREATE TRIGGER maintenance_contract_approvals_no_truncate
BEFORE TRUNCATE ON maintenance_contract_approvals
FOR EACH STATEMENT EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_audit_events_no_truncate ON maintenance_contract_audit_events;
CREATE TRIGGER maintenance_contract_audit_events_no_truncate
BEFORE TRUNCATE ON maintenance_contract_audit_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contract_commands_no_truncate ON maintenance_contract_commands;
CREATE TRIGGER maintenance_contract_commands_no_truncate
BEFORE TRUNCATE ON maintenance_contract_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_maintenance_contract_immutable_mutation();

DROP TRIGGER IF EXISTS maintenance_contracts_no_truncate ON maintenance_contracts;
CREATE TRIGGER maintenance_contracts_no_truncate
BEFORE TRUNCATE ON maintenance_contracts
FOR EACH STATEMENT EXECUTE FUNCTION reject_maintenance_contract_root_delete();
