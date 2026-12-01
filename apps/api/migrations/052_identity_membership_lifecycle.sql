-- Identity membership lifecycle, idempotent administration and immutable audit.
ALTER TABLE identity_memberships
    ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'suspended', 'revoked')),
    ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1
        CHECK (version > 0),
    ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS suspended_at timestamptz,
    ADD COLUMN IF NOT EXISTS revoked_at timestamptz,
    ADD COLUMN IF NOT EXISTS created_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    ADD COLUMN IF NOT EXISTS updated_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'identity_memberships_lifecycle_timestamps_check'
          AND conrelid = 'identity_memberships'::regclass
    ) THEN
        ALTER TABLE identity_memberships
            ADD CONSTRAINT identity_memberships_lifecycle_timestamps_check CHECK (
                (status = 'active' AND suspended_at IS NULL AND revoked_at IS NULL)
                OR (status = 'suspended' AND suspended_at IS NOT NULL AND revoked_at IS NULL)
                OR (status = 'revoked' AND suspended_at IS NULL AND revoked_at IS NOT NULL)
            );
    END IF;
END $$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'identity_memberships_id_identity_tenant_unique'
          AND conrelid = 'identity_memberships'::regclass
    ) THEN
        ALTER TABLE identity_memberships
            ADD CONSTRAINT identity_memberships_id_identity_tenant_unique
            UNIQUE (id, identity_id, tenant_id);
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS identity_memberships_tenant_status_role_idx
    ON identity_memberships(tenant_id, status, role, created_at, id);
CREATE INDEX IF NOT EXISTS identity_memberships_identity_status_idx
    ON identity_memberships(identity_id, tenant_id, status);

CREATE TABLE IF NOT EXISTS identity_membership_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    action text NOT NULL CHECK (action IN ('grant', 'suspend', 'reactivate', 'revoke', 'change_role')),
    target_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    target_role text NOT NULL CHECK (target_role IN ('customer', 'professional', 'support', 'operator')),
    target_membership_id text NOT NULL REFERENCES identity_memberships(id) ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED,
    expected_version bigint NOT NULL CHECK (expected_version >= 0),
    target_expected_version bigint NOT NULL DEFAULT 0 CHECK (target_expected_version >= 0),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, actor_identity_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS identity_membership_commands_target_idx
    ON identity_membership_commands(tenant_id, target_identity_id, created_at DESC);

CREATE TABLE IF NOT EXISTS identity_membership_events (
    id text PRIMARY KEY,
    command_id text REFERENCES identity_membership_commands(id) ON DELETE RESTRICT,
    membership_id text NOT NULL,
    identity_id text NOT NULL,
    tenant_id text NOT NULL,
    actor_kind text NOT NULL CHECK (actor_kind IN ('system', 'operator')),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('grant', 'suspend', 'reactivate', 'revoke', 'change_role')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL,
    after_state jsonb NOT NULL,
    before_version bigint NOT NULL CHECK (before_version >= 0),
    after_version bigint NOT NULL CHECK (after_version = before_version + 1),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (membership_id, identity_id, tenant_id)
        REFERENCES identity_memberships(id, identity_id, tenant_id) ON DELETE RESTRICT,
    UNIQUE (membership_id, after_version),
    CHECK (
        (actor_kind = 'system' AND actor_identity_id IS NULL AND command_id IS NULL)
        OR (actor_kind = 'operator' AND actor_identity_id IS NOT NULL AND command_id IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS identity_membership_events_tenant_created_idx
    ON identity_membership_events(tenant_id, created_at DESC, id);
CREATE INDEX IF NOT EXISTS identity_membership_events_identity_created_idx
    ON identity_membership_events(identity_id, created_at DESC, id);
CREATE INDEX IF NOT EXISTS identity_membership_events_command_idx
    ON identity_membership_events(command_id, created_at, id);

-- Backfill a system-origin event for every pre-lifecycle membership.
INSERT INTO identity_membership_events
    (id, command_id, membership_id, identity_id, tenant_id, actor_kind, actor_identity_id,
     action, reason, before_state, after_state, before_version, after_version, created_at)
SELECT
    md5('identity-membership-backfill:' || m.id),
    NULL, m.id, m.identity_id, m.tenant_id, 'system', NULL,
    'grant', 'migration_backfill', '{}'::jsonb,
    jsonb_build_object(
        'id', m.id, 'identity_id', m.identity_id, 'tenant_id', m.tenant_id,
        'role', m.role, 'status', m.status, 'version', m.version,
        'created_at', m.created_at, 'updated_at', m.updated_at,
        'suspended_at', m.suspended_at, 'revoked_at', m.revoked_at
    ),
    0, m.version, m.created_at
FROM identity_memberships m
WHERE NOT EXISTS (
    SELECT 1 FROM identity_membership_events e
    WHERE e.membership_id = m.id AND e.after_version = m.version
);

CREATE OR REPLACE FUNCTION guard_identity_membership_command_append_only()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'TRUNCATE' THEN
        RAISE EXCEPTION 'identity membership commands are append-only';
    END IF;
    IF TG_OP = 'UPDATE' OR TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'identity membership commands are append-only';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS identity_membership_commands_append_only
    ON identity_membership_commands;
CREATE TRIGGER identity_membership_commands_append_only
BEFORE UPDATE OR DELETE ON identity_membership_commands
FOR EACH ROW EXECUTE FUNCTION guard_identity_membership_command_append_only();
DROP TRIGGER IF EXISTS identity_membership_commands_no_truncate
    ON identity_membership_commands;
CREATE TRIGGER identity_membership_commands_no_truncate
BEFORE TRUNCATE ON identity_membership_commands
FOR EACH STATEMENT EXECUTE FUNCTION guard_identity_membership_command_append_only();

CREATE OR REPLACE FUNCTION guard_identity_membership_event_append_only()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'TRUNCATE' THEN
        RAISE EXCEPTION 'identity membership events are append-only';
    END IF;
    IF TG_OP = 'UPDATE' OR TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'identity membership events are append-only';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS identity_membership_events_append_only
    ON identity_membership_events;
CREATE TRIGGER identity_membership_events_append_only
BEFORE UPDATE OR DELETE ON identity_membership_events
FOR EACH ROW EXECUTE FUNCTION guard_identity_membership_event_append_only();
DROP TRIGGER IF EXISTS identity_membership_events_no_truncate
    ON identity_membership_events;
CREATE TRIGGER identity_membership_events_no_truncate
BEFORE TRUNCATE ON identity_membership_events
FOR EACH STATEMENT EXECUTE FUNCTION guard_identity_membership_event_append_only();

CREATE OR REPLACE FUNCTION record_identity_membership_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    actor_id text := nullif(current_setting('app.identity_membership_actor_id', true), '');
    command_id text := nullif(current_setting('app.identity_membership_command_id', true), '');
    event_action text := nullif(current_setting('app.identity_membership_action', true), '');
    event_reason text := nullif(current_setting('app.identity_membership_reason', true), '');
    event_actor_kind text;
BEGIN
    IF NEW.version <> 1 OR NEW.status <> 'active'
       OR NEW.suspended_at IS NOT NULL OR NEW.revoked_at IS NOT NULL THEN
        RAISE EXCEPTION 'new identity memberships must begin active at version 1';
    END IF;

    IF actor_id IS NULL AND command_id IS NULL THEN
        event_actor_kind := 'system';
        event_action := 'grant';
        event_reason := 'system_provisioned';
        IF NEW.created_by_identity_id IS NOT NULL OR NEW.updated_by_identity_id IS NOT NULL THEN
            RAISE EXCEPTION 'system-provisioned memberships cannot claim an operator actor';
        END IF;
    ELSE
        IF actor_id IS NULL OR command_id IS NULL OR event_action IS NULL OR event_reason IS NULL
           OR NEW.created_by_identity_id IS DISTINCT FROM actor_id
           OR NEW.updated_by_identity_id IS DISTINCT FROM actor_id THEN
            RAISE EXCEPTION 'operator membership insert requires matching command and actor evidence';
        END IF;
        event_actor_kind := 'operator';
    END IF;

    INSERT INTO identity_membership_events
        (id, command_id, membership_id, identity_id, tenant_id, actor_kind, actor_identity_id,
         action, reason, before_state, after_state, before_version, after_version, created_at)
    VALUES (
        md5('identity-membership-insert:' || NEW.id || ':' || txid_current()::text),
        command_id, NEW.id, NEW.identity_id, NEW.tenant_id, event_actor_kind, actor_id,
        event_action, event_reason, '{}'::jsonb,
        jsonb_build_object(
            'id', NEW.id, 'identity_id', NEW.identity_id, 'tenant_id', NEW.tenant_id,
            'role', NEW.role, 'status', NEW.status, 'version', NEW.version,
            'created_at', NEW.created_at, 'updated_at', NEW.updated_at,
            'suspended_at', NEW.suspended_at, 'revoked_at', NEW.revoked_at,
            'created_by_identity_id', NEW.created_by_identity_id, 'updated_by_identity_id', NEW.updated_by_identity_id
        ),
        0, NEW.version, NEW.created_at
    );
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS identity_memberships_record_insert
    ON identity_memberships;
CREATE TRIGGER identity_memberships_record_insert
AFTER INSERT ON identity_memberships
FOR EACH ROW EXECUTE FUNCTION record_identity_membership_insert();

CREATE OR REPLACE FUNCTION guard_identity_membership_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    allowed_actions text[];
BEGIN
    IF TG_OP = 'TRUNCATE' THEN
        RAISE EXCEPTION 'identity membership history cannot be truncated';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'identity membership history cannot be deleted';
    END IF;

    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.identity_id IS DISTINCT FROM NEW.identity_id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.role IS DISTINCT FROM NEW.role
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.created_by_identity_id IS DISTINCT FROM NEW.created_by_identity_id THEN
        RAISE EXCEPTION 'identity membership identity, tenant, role and creation history are immutable';
    END IF;

    IF NEW.version <> OLD.version + 1 THEN
        RAISE EXCEPTION 'identity membership version must increment exactly once';
    END IF;

    IF OLD.status = 'active' AND NEW.status = 'suspended' THEN
        allowed_actions := ARRAY['suspend'];
    ELSIF OLD.status = 'active' AND NEW.status = 'revoked' THEN
        allowed_actions := ARRAY['revoke', 'change_role'];
    ELSIF OLD.status = 'suspended' AND NEW.status = 'active' THEN
        allowed_actions := ARRAY['reactivate', 'change_role'];
    ELSIF OLD.status = 'suspended' AND NEW.status = 'revoked' THEN
        allowed_actions := ARRAY['revoke', 'change_role'];
    ELSIF OLD.status = 'revoked' AND NEW.status = 'active' THEN
        allowed_actions := ARRAY['grant', 'change_role'];
    ELSE
        RAISE EXCEPTION 'invalid identity membership state transition: % -> %', OLD.status, NEW.status;
    END IF;

    IF (NEW.status = 'active' AND (NEW.suspended_at IS NOT NULL OR NEW.revoked_at IS NOT NULL))
       OR (NEW.status = 'suspended' AND (NEW.suspended_at IS NULL OR NEW.revoked_at IS NOT NULL))
       OR (NEW.status = 'revoked' AND (NEW.suspended_at IS NOT NULL OR NEW.revoked_at IS NULL)) THEN
        RAISE EXCEPTION 'identity membership lifecycle timestamps do not match status';
    END IF;

    IF NEW.updated_by_identity_id IS NULL OR NEW.updated_at <= OLD.updated_at
       OR NOT EXISTS (
            SELECT 1
            FROM identity_membership_events e
            JOIN identity_membership_commands c ON c.id = e.command_id
            WHERE e.membership_id = OLD.id
              AND e.tenant_id = OLD.tenant_id
              AND e.identity_id = OLD.identity_id
              AND e.actor_kind = 'operator'
              AND e.actor_identity_id = NEW.updated_by_identity_id
              AND e.action = ANY(allowed_actions)
              AND e.before_version = OLD.version
              AND e.after_version = NEW.version
              AND e.before_state->>'status' = OLD.status
              AND e.before_state->>'version' = OLD.version::text
              AND e.before_state->>'role' = OLD.role
              AND e.after_state->>'status' = NEW.status
              AND e.after_state->>'version' = NEW.version::text
              AND e.after_state->>'role' = NEW.role
              AND c.tenant_id = OLD.tenant_id
              AND c.actor_identity_id = e.actor_identity_id
              AND c.action = e.action
              AND c.reason = e.reason
       ) THEN
        RAISE EXCEPTION 'identity membership state changes require matching append-only command and event evidence';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS identity_memberships_guard_update
    ON identity_memberships;
CREATE TRIGGER identity_memberships_guard_update
BEFORE UPDATE ON identity_memberships
FOR EACH ROW EXECUTE FUNCTION guard_identity_membership_mutation();
DROP TRIGGER IF EXISTS identity_memberships_guard_delete
    ON identity_memberships;
CREATE TRIGGER identity_memberships_guard_delete
BEFORE DELETE ON identity_memberships
FOR EACH ROW EXECUTE FUNCTION guard_identity_membership_mutation();
DROP TRIGGER IF EXISTS identity_memberships_guard_truncate
    ON identity_memberships;
CREATE TRIGGER identity_memberships_guard_truncate
BEFORE TRUNCATE ON identity_memberships
FOR EACH STATEMENT EXECUTE FUNCTION guard_identity_membership_mutation();


CREATE OR REPLACE FUNCTION guard_active_incident_reviewer_membership()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.assigned_reviewer_identity_id IS NOT NULL
       AND NEW.assigned_reviewer_identity_id IS DISTINCT FROM OLD.assigned_reviewer_identity_id
       AND NOT EXISTS (
            SELECT 1 FROM identity_memberships membership
            WHERE membership.identity_id = NEW.assigned_reviewer_identity_id
              AND membership.tenant_id = NEW.tenant_id
              AND membership.role = 'operator'
              AND membership.status = 'active'
       ) THEN
        RAISE EXCEPTION 'incident reviewer must have an active operator membership in the same tenant';
    END IF;
    RETURN NEW;
END $$;

DO $$
BEGIN
    IF to_regclass('incident_reports') IS NOT NULL
       AND EXISTS (
            SELECT 1 FROM information_schema.columns
            WHERE table_schema = current_schema()
              AND table_name = 'incident_reports'
              AND column_name = 'assigned_reviewer_identity_id'
       )
       AND EXISTS (
            SELECT 1 FROM information_schema.columns
            WHERE table_schema = current_schema()
              AND table_name = 'incident_reports'
              AND column_name = 'tenant_id'
       ) THEN
        DROP TRIGGER IF EXISTS incident_reports_active_reviewer_membership_guard
            ON incident_reports;
        CREATE TRIGGER incident_reports_active_reviewer_membership_guard
        BEFORE UPDATE OF assigned_reviewer_identity_id ON incident_reports
        FOR EACH ROW EXECUTE FUNCTION guard_active_incident_reviewer_membership();
    END IF;
END $$;

-- Membership-management capability is deliberately grantable only through
-- the existing scoped operator-permission administration boundary.
DO $$
BEGIN
    IF to_regclass('operator_action_grants') IS NOT NULL THEN
        ALTER TABLE operator_action_grants
            DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
        ALTER TABLE operator_action_grants
            ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
                'order:read', 'order:assign', 'provider:verify', 'case:read',
                'market:configure', 'catalog:manage', 'policy:manage',
                'analytics:read', 'operator:permissions:manage',
                'incident:review', 'incident:evidence:manage', 'operator:audit:read',
                'finance:rules:read', 'finance:rules:author', 'finance:rules:approve',
                'finance:rules:publish', 'finance:rules:retire', 'finance:accounts:manage',
                'finance:rules:apply', 'finance:rules:reverse',
                'finance:entitlements:redeem', 'finance:entitlements:expire',
                'finance:entitlements:revoke', 'growth:content:author',
                'growth:content:review', 'growth:content:publish',
                'identity:membership:manage'
            ));
    END IF;
    IF to_regclass('operator_permission_events') IS NOT NULL THEN
        ALTER TABLE operator_permission_events
            DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
        ALTER TABLE operator_permission_events
            ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
                'order:read', 'order:assign', 'provider:verify', 'case:read',
                'market:configure', 'catalog:manage', 'policy:manage',
                'analytics:read', 'operator:permissions:manage',
                'incident:review', 'incident:evidence:manage', 'operator:audit:read',
                'finance:rules:read', 'finance:rules:author', 'finance:rules:approve',
                'finance:rules:publish', 'finance:rules:retire', 'finance:accounts:manage',
                'finance:rules:apply', 'finance:rules:reverse',
                'finance:entitlements:redeem', 'finance:entitlements:expire',
                'finance:entitlements:revoke', 'growth:content:author',
                'growth:content:review', 'growth:content:publish',
                'identity:membership:manage'
            ));
    END IF;
END $$;
