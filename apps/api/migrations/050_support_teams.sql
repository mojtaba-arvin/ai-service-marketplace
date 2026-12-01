-- SUPPORT-TEAM-001: tenant-scoped support teams, immutable membership history,
-- audited lifecycle, and approval-time team-resolution provenance.

ALTER TABLE support_agent_action_grants
    DROP CONSTRAINT IF EXISTS support_agent_action_grants_action_check;
ALTER TABLE support_agent_action_grants
    ADD CONSTRAINT support_agent_action_grants_action_check
    CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:team:manage'
    ));

ALTER TABLE support_agent_permission_events
    DROP CONSTRAINT IF EXISTS support_agent_permission_events_action_check;
ALTER TABLE support_agent_permission_events
    ADD CONSTRAINT support_agent_permission_events_action_check
    CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:team:manage'
    ));

CREATE TABLE IF NOT EXISTS support_teams (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    updated_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    archived_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    archive_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    archived_at timestamptz,
    UNIQUE (tenant_id,id),
    CHECK (
        (status='active' AND archived_at IS NULL AND archived_by_identity_id IS NULL AND archive_reason='')
        OR (status='archived' AND archived_at IS NOT NULL AND archived_by_identity_id IS NOT NULL
            AND length(btrim(archive_reason)) BETWEEN 1 AND 500)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS support_teams_active_name_unique
    ON support_teams(tenant_id,lower(name)) WHERE status='active';
CREATE INDEX IF NOT EXISTS support_teams_tenant_status_idx
    ON support_teams(tenant_id,status,lower(name),id);

CREATE TABLE IF NOT EXISTS support_team_memberships (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    team_id text NOT NULL,
    identity_id text NOT NULL,
    added_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    added_at timestamptz NOT NULL DEFAULT now(),
    removed_at timestamptz,
    removed_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    remove_reason text NOT NULL DEFAULT '',
    FOREIGN KEY (tenant_id,team_id) REFERENCES support_teams(tenant_id,id) ON DELETE RESTRICT,
    FOREIGN KEY (tenant_id,identity_id) REFERENCES support_agents(tenant_id,identity_id) ON DELETE RESTRICT,
    CHECK (added_by_identity_id <> identity_id),
    CHECK (removed_by_identity_id IS NULL OR removed_by_identity_id <> identity_id),
    CHECK (
        (removed_at IS NULL AND removed_by_identity_id IS NULL AND remove_reason='')
        OR (removed_at IS NOT NULL AND removed_by_identity_id IS NOT NULL
            AND length(btrim(remove_reason)) BETWEEN 1 AND 500)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS support_team_memberships_active_unique
    ON support_team_memberships(tenant_id,team_id,identity_id)
    WHERE removed_at IS NULL;
CREATE INDEX IF NOT EXISTS support_team_memberships_history_idx
    ON support_team_memberships(tenant_id,team_id,added_at,id);

CREATE TABLE IF NOT EXISTS support_team_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL,
    team_id text NOT NULL,
    membership_id text,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    target_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type IN (
        'created','renamed','archived','member_added','member_removed'
    )),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id,team_id) REFERENCES support_teams(tenant_id,id) ON DELETE RESTRICT,
    FOREIGN KEY (membership_id) REFERENCES support_team_memberships(id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS support_team_events_tenant_idx
    ON support_team_events(tenant_id,team_id,created_at,id);

CREATE OR REPLACE FUNCTION reject_support_team_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'support team events cannot be truncated';
    END IF;
    RAISE EXCEPTION 'support team events are append-only';
END $$;
DROP TRIGGER IF EXISTS support_team_events_guard ON support_team_events;
CREATE TRIGGER support_team_events_guard
BEFORE UPDATE OR DELETE ON support_team_events
FOR EACH ROW EXECUTE FUNCTION reject_support_team_event_mutation();
DROP TRIGGER IF EXISTS support_team_events_no_truncate ON support_team_events;
CREATE TRIGGER support_team_events_no_truncate
BEFORE TRUNCATE ON support_team_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_support_team_event_mutation();

CREATE OR REPLACE FUNCTION guard_support_team_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'support teams cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'support teams cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.created_by_identity_id IS DISTINCT FROM NEW.created_by_identity_id
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR NEW.version <> OLD.version + 1
       OR OLD.status='archived'
       OR NEW.status NOT IN ('active','archived')
       OR (OLD.status='active' AND NEW.status='active' AND
           (NEW.archived_at IS NOT NULL OR NEW.archived_by_identity_id IS NOT NULL OR NEW.archive_reason<>''))
       OR (OLD.status='active' AND NEW.status='archived' AND
           (NEW.archived_at IS NULL OR NEW.archived_by_identity_id IS NULL OR length(btrim(NEW.archive_reason)) NOT BETWEEN 1 AND 500)) THEN
        RAISE EXCEPTION 'support team identity is immutable; only versioned rename or one-way archive is allowed';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS support_teams_guard ON support_teams;
CREATE TRIGGER support_teams_guard
BEFORE UPDATE OR DELETE ON support_teams
FOR EACH ROW EXECUTE FUNCTION guard_support_team_mutation();
DROP TRIGGER IF EXISTS support_teams_no_truncate ON support_teams;
CREATE TRIGGER support_teams_no_truncate
BEFORE TRUNCATE ON support_teams
FOR EACH STATEMENT EXECUTE FUNCTION guard_support_team_mutation();

CREATE OR REPLACE FUNCTION guard_support_team_membership_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'support team memberships cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'support team memberships are historical records';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.team_id IS DISTINCT FROM NEW.team_id
       OR OLD.identity_id IS DISTINCT FROM NEW.identity_id
       OR OLD.added_by_identity_id IS DISTINCT FROM NEW.added_by_identity_id
       OR OLD.added_at IS DISTINCT FROM NEW.added_at
       OR OLD.removed_at IS NOT NULL
       OR NEW.removed_at IS NULL
       OR NEW.removed_by_identity_id IS NULL
       OR length(btrim(NEW.remove_reason)) NOT BETWEEN 1 AND 500 THEN
        RAISE EXCEPTION 'support team membership is immutable; only one-way removal is allowed';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS support_team_memberships_guard ON support_team_memberships;
CREATE TRIGGER support_team_memberships_guard
BEFORE UPDATE OR DELETE ON support_team_memberships
FOR EACH ROW EXECUTE FUNCTION guard_support_team_membership_mutation();
DROP TRIGGER IF EXISTS support_team_memberships_no_truncate ON support_team_memberships;
CREATE TRIGGER support_team_memberships_no_truncate
BEFORE TRUNCATE ON support_team_memberships
FOR EACH STATEMENT EXECUTE FUNCTION guard_support_team_membership_mutation();

ALTER TABLE support_escalation_candidates
    ADD COLUMN IF NOT EXISTS resolved_support_identity_id text,
    ADD COLUMN IF NOT EXISTS resolved_team_version bigint,
    ADD COLUMN IF NOT EXISTS team_resolution_snapshot jsonb;
-- target_team_id intentionally remains a historical policy reference without an FK:
-- pre-registry candidates may exist; approval resolves it tenant-scoped and fails closed if absent.

ALTER TABLE support_escalation_candidates
    DROP CONSTRAINT IF EXISTS support_escalation_candidates_resolved_agent_fk;
ALTER TABLE support_escalation_candidates
    ADD CONSTRAINT support_escalation_candidates_resolved_agent_fk
    FOREIGN KEY (tenant_id,resolved_support_identity_id)
    REFERENCES support_agents(tenant_id,identity_id) ON DELETE RESTRICT;
ALTER TABLE support_escalation_candidates
    DROP CONSTRAINT IF EXISTS support_escalation_candidates_team_resolution_check;
ALTER TABLE support_escalation_candidates
    ADD CONSTRAINT support_escalation_candidates_team_resolution_check
    CHECK (
        (resolved_support_identity_id IS NULL AND resolved_team_version IS NULL AND team_resolution_snapshot IS NULL)
        OR (target_team_id IS NOT NULL AND resolved_support_identity_id IS NOT NULL
            AND resolved_team_version IS NOT NULL AND resolved_team_version > 0
            AND team_resolution_snapshot IS NOT NULL AND jsonb_typeof(team_resolution_snapshot)='object')
    );

DO $migration$
DECLARE
    item record;
BEGIN
    FOR item IN
        SELECT conname FROM pg_constraint
        WHERE conrelid='support_escalation_candidates'::regclass
          AND contype='c'
          AND pg_get_constraintdef(oid) LIKE '%target_support_identity_id IS NOT NULL%'
    LOOP
        EXECUTE format('ALTER TABLE support_escalation_candidates DROP CONSTRAINT %I',item.conname);
    END LOOP;
END $migration$;
ALTER TABLE support_escalation_candidates
    DROP CONSTRAINT IF EXISTS support_escalation_candidates_approved_target_check;
ALTER TABLE support_escalation_candidates
    ADD CONSTRAINT support_escalation_candidates_approved_target_check
    CHECK (status <> 'approved' OR COALESCE(target_support_identity_id,resolved_support_identity_id) IS NOT NULL);

CREATE OR REPLACE FUNCTION guard_support_escalation_candidate_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    team_resolution_changed boolean;
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'support escalation candidates cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'support escalation candidates cannot be deleted';
    END IF;
    team_resolution_changed :=
        OLD.resolved_support_identity_id IS DISTINCT FROM NEW.resolved_support_identity_id
        OR OLD.resolved_team_version IS DISTINCT FROM NEW.resolved_team_version
        OR OLD.team_resolution_snapshot IS DISTINCT FROM NEW.team_resolution_snapshot;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.idempotency_key IS DISTINCT FROM NEW.idempotency_key
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.case_id IS DISTINCT FROM NEW.case_id
       OR OLD.market_code IS DISTINCT FROM NEW.market_code
       OR OLD.locale IS DISTINCT FROM NEW.locale
       OR OLD.policy_id IS DISTINCT FROM NEW.policy_id
       OR OLD.policy_version IS DISTINCT FROM NEW.policy_version
       OR OLD.level IS DISTINCT FROM NEW.level
       OR OLD.offset_from_due_seconds IS DISTINCT FROM NEW.offset_from_due_seconds
       OR OLD.trigger_at IS DISTINCT FROM NEW.trigger_at
       OR OLD.sla_due_at IS DISTINCT FROM NEW.sla_due_at
       OR OLD.observed_at IS DISTINCT FROM NEW.observed_at
       OR OLD.case_updated_at IS DISTINCT FROM NEW.case_updated_at
       OR OLD.case_status IS DISTINCT FROM NEW.case_status
       OR OLD.case_priority IS DISTINCT FROM NEW.case_priority
       OR OLD.current_assignee_id IS DISTINCT FROM NEW.current_assignee_id
       OR OLD.target_team_id IS DISTINCT FROM NEW.target_team_id
       OR OLD.target_support_identity_id IS DISTINCT FROM NEW.target_support_identity_id
       OR OLD.target_priority IS DISTINCT FROM NEW.target_priority
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.status <> 'pending'
       OR NEW.status NOT IN ('approved','rejected','stale')
       OR (team_resolution_changed AND NOT (
            OLD.status='pending' AND NEW.status='approved'
            AND OLD.target_team_id IS NOT NULL AND OLD.target_support_identity_id IS NULL
            AND NEW.resolved_support_identity_id IS NOT NULL
            AND NEW.resolved_team_version IS NOT NULL
            AND jsonb_typeof(NEW.team_resolution_snapshot)='object'
       )) THEN
        RAISE EXCEPTION 'support escalation candidate facts are immutable; only pending terminal decision and approval-time team resolution are allowed';
    END IF;
    RETURN NEW;
END $$;
