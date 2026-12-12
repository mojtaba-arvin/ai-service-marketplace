-- B2B-003: tenant-scoped property credentials with digest-only storage and immutable evidence.
-- This migration adds persistence and an explicit allowlisted action; it grants no operator authority.

ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage','operator:audit:read',
        'finance:rules:read','finance:rules:author','finance:rules:approve',
        'finance:rules:publish','finance:rules:retire','finance:accounts:manage',
        'finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','growth:content:author','growth:content:review','growth:content:publish',
        'identity:membership:manage','b2b:integrations:credentials:manage'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage','operator:audit:read',
        'finance:rules:read','finance:rules:author','finance:rules:approve',
        'finance:rules:publish','finance:rules:retire','finance:accounts:manage',
        'finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','growth:content:author','growth:content:review','growth:content:publish',
        'identity:membership:manage','b2b:integrations:credentials:manage'
    ));

CREATE TABLE IF NOT EXISTS b2b_integration_credentials (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    organization_id text NOT NULL,
    digest char(64) NOT NULL UNIQUE CHECK (digest ~ '^[0-9a-f]{64}$'),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL,
    expires_at timestamptz,
    revoked_at timestamptz,
    revoked_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    revoke_reason text NOT NULL DEFAULT '',
    last_used_at timestamptz,
    UNIQUE (id,tenant_id),
    UNIQUE (id,tenant_id,organization_id),
    FOREIGN KEY (organization_id,tenant_id)
        REFERENCES organizations(id,tenant_id) ON DELETE RESTRICT,
    CHECK (expires_at IS NULL OR expires_at>created_at),
    CHECK (revoked_at IS NULL OR revoked_at>=created_at),
    CHECK (last_used_at IS NULL OR last_used_at>=created_at),
    CHECK (
        (revoked_at IS NULL AND revoked_by_identity_id IS NULL AND revoke_reason='')
        OR (revoked_at IS NOT NULL AND revoked_by_identity_id IS NOT NULL
            AND length(btrim(revoke_reason)) BETWEEN 1 AND 500)
    )
);

CREATE TABLE IF NOT EXISTS b2b_integration_credential_properties (
    credential_id text NOT NULL,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    property_id text NOT NULL,
    PRIMARY KEY (credential_id,property_id),
    FOREIGN KEY (credential_id,tenant_id,organization_id)
        REFERENCES b2b_integration_credentials(id,tenant_id,organization_id) ON DELETE RESTRICT,
    FOREIGN KEY (property_id,tenant_id,organization_id)
        REFERENCES properties(id,tenant_id,organization_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS b2b_integration_credential_properties_scope_idx
    ON b2b_integration_credential_properties(tenant_id,organization_id,property_id);

CREATE TABLE IF NOT EXISTS b2b_integration_credential_scopes (
    credential_id text NOT NULL,
    tenant_id text NOT NULL,
    organization_id text NOT NULL,
    scope text NOT NULL CHECK (scope IN (
        'properties:read','orders:read','orders:create','financial_reports:read',
        'billing:read','webhooks:manage','webhooks:deliver'
    )),
    PRIMARY KEY (credential_id,scope),
    FOREIGN KEY (credential_id,tenant_id,organization_id)
        REFERENCES b2b_integration_credentials(id,tenant_id,organization_id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS b2b_integration_credential_events (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 160),
    credential_id text NOT NULL,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type IN ('issued','revoked')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL,
    FOREIGN KEY (credential_id,tenant_id)
        REFERENCES b2b_integration_credentials(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS b2b_integration_credential_events_tenant_idx
    ON b2b_integration_credential_events(tenant_id,created_at,id);

CREATE OR REPLACE FUNCTION guard_b2b_integration_credential()
RETURNS trigger LANGUAGE plpgsql
AS '
BEGIN
    IF TG_OP = ''DELETE'' THEN
        RAISE EXCEPTION ''integration credentials cannot be deleted'';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.organization_id IS DISTINCT FROM NEW.organization_id
       OR OLD.digest IS DISTINCT FROM NEW.digest
       OR OLD.created_by_identity_id IS DISTINCT FROM NEW.created_by_identity_id
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.expires_at IS DISTINCT FROM NEW.expires_at THEN
        RAISE EXCEPTION ''integration credential identity and scope are immutable'';
    END IF;
    IF OLD.revoked_at IS NOT NULL AND
       (OLD.revoked_at IS DISTINCT FROM NEW.revoked_at
        OR OLD.revoked_by_identity_id IS DISTINCT FROM NEW.revoked_by_identity_id
        OR OLD.revoke_reason IS DISTINCT FROM NEW.revoke_reason) THEN
        RAISE EXCEPTION ''integration credential revocation is irreversible'';
    END IF;
    IF OLD.last_used_at IS NOT NULL
       AND (NEW.last_used_at IS NULL OR NEW.last_used_at < OLD.last_used_at) THEN
        RAISE EXCEPTION ''integration credential last-used timestamp cannot move backwards or be cleared'';
    END IF;
    RETURN NEW;
END;
';
DROP TRIGGER IF EXISTS b2b_integration_credentials_guard ON b2b_integration_credentials;
CREATE TRIGGER b2b_integration_credentials_guard
BEFORE UPDATE OR DELETE ON b2b_integration_credentials
FOR EACH ROW EXECUTE FUNCTION guard_b2b_integration_credential();

CREATE OR REPLACE FUNCTION reject_b2b_integration_credential_evidence_mutation()
RETURNS trigger LANGUAGE plpgsql
AS '
BEGIN
    RAISE EXCEPTION ''integration credential bindings and evidence are append-only'';
END;
';
DROP TRIGGER IF EXISTS b2b_integration_credentials_no_truncate ON b2b_integration_credentials;
CREATE TRIGGER b2b_integration_credentials_no_truncate
BEFORE TRUNCATE ON b2b_integration_credentials
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();

DROP TRIGGER IF EXISTS b2b_integration_credential_properties_no_mutation ON b2b_integration_credential_properties;
CREATE TRIGGER b2b_integration_credential_properties_no_mutation
BEFORE UPDATE OR DELETE ON b2b_integration_credential_properties
FOR EACH ROW EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();
DROP TRIGGER IF EXISTS b2b_integration_credential_properties_no_truncate ON b2b_integration_credential_properties;
CREATE TRIGGER b2b_integration_credential_properties_no_truncate
BEFORE TRUNCATE ON b2b_integration_credential_properties
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();

DROP TRIGGER IF EXISTS b2b_integration_credential_scopes_no_mutation ON b2b_integration_credential_scopes;
CREATE TRIGGER b2b_integration_credential_scopes_no_mutation
BEFORE UPDATE OR DELETE ON b2b_integration_credential_scopes
FOR EACH ROW EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();
DROP TRIGGER IF EXISTS b2b_integration_credential_scopes_no_truncate ON b2b_integration_credential_scopes;
CREATE TRIGGER b2b_integration_credential_scopes_no_truncate
BEFORE TRUNCATE ON b2b_integration_credential_scopes
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();

DROP TRIGGER IF EXISTS b2b_integration_credential_events_no_mutation ON b2b_integration_credential_events;
CREATE TRIGGER b2b_integration_credential_events_no_mutation
BEFORE UPDATE OR DELETE ON b2b_integration_credential_events
FOR EACH ROW EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();
DROP TRIGGER IF EXISTS b2b_integration_credential_events_no_truncate ON b2b_integration_credential_events;
CREATE TRIGGER b2b_integration_credential_events_no_truncate
BEFORE TRUNCATE ON b2b_integration_credential_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_integration_credential_evidence_mutation();
