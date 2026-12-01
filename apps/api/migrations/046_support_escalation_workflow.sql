-- SUP- escalation persistence. No existing support-agent receives grants by default.
ALTER TABLE support_cases
    ADD COLUMN IF NOT EXISTS market_code text,
    ADD COLUMN IF NOT EXISTS locale text;

DO $
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='support_cases_market_locale_pair_check'
          AND conrelid='support_cases'::regclass
    ) THEN
        ALTER TABLE support_cases
            ADD CONSTRAINT support_cases_market_locale_pair_check
            CHECK ((market_code IS NULL AND locale IS NULL) OR
                   (market_code IS NOT NULL AND locale IS NOT NULL));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='support_cases_market_locale_fk'
          AND conrelid='support_cases'::regclass
    ) THEN
        ALTER TABLE support_cases
            ADD CONSTRAINT support_cases_market_locale_fk
            FOREIGN KEY (market_code, locale)
            REFERENCES market_locales(market_code, locale)
            ON DELETE RESTRICT;
    END IF;
END $;

CREATE UNIQUE INDEX IF NOT EXISTS support_cases_tenant_id_unique
    ON support_cases(tenant_id, id);

CREATE TABLE IF NOT EXISTS support_agent_action_grants (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    identity_id text NOT NULL,
    action text NOT NULL CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve'
    )),
    granted_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    grant_reason text NOT NULL CHECK (length(btrim(grant_reason)) BETWEEN 1 AND 500),
    granted_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    revoked_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    revoke_reason text NOT NULL DEFAULT '',
    FOREIGN KEY (tenant_id, identity_id)
        REFERENCES support_agents(tenant_id, identity_id) ON DELETE RESTRICT,
    CHECK (
        (revoked_at IS NULL AND revoked_by_identity_id IS NULL AND revoke_reason = '')
        OR (revoked_at IS NOT NULL AND revoked_by_identity_id IS NOT NULL
            AND length(btrim(revoke_reason)) BETWEEN 1 AND 500)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS support_agent_action_grants_active_unique
    ON support_agent_action_grants(tenant_id, identity_id, action)
    WHERE revoked_at IS NULL;
CREATE INDEX IF NOT EXISTS support_agent_action_grants_lookup_idx
    ON support_agent_action_grants(tenant_id, identity_id, action)
    WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS support_agent_permission_events (
    id bigserial PRIMARY KEY,
    grant_id text NOT NULL REFERENCES support_agent_action_grants(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve'
    )),
    event_type text NOT NULL CHECK (event_type IN ('granted','revoked')),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    after_state jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS support_agent_permission_events_tenant_idx
    ON support_agent_permission_events(tenant_id, identity_id, created_at, id);

CREATE OR REPLACE FUNCTION reject_support_agent_permission_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'support agent permission events are append-only';
END $$;
DROP TRIGGER IF EXISTS support_agent_permission_events_immutable
    ON support_agent_permission_events;
CREATE TRIGGER support_agent_permission_events_immutable
BEFORE UPDATE OR DELETE ON support_agent_permission_events
FOR EACH ROW EXECUTE FUNCTION reject_support_agent_permission_event_mutation();

CREATE OR REPLACE FUNCTION guard_support_agent_action_grant_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'support agent grants cannot be deleted; revoke them';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.identity_id IS DISTINCT FROM NEW.identity_id
       OR OLD.action IS DISTINCT FROM NEW.action
       OR OLD.granted_by_identity_id IS DISTINCT FROM NEW.granted_by_identity_id
       OR OLD.grant_reason IS DISTINCT FROM NEW.grant_reason
       OR OLD.granted_at IS DISTINCT FROM NEW.granted_at
       OR OLD.revoked_at IS NOT NULL
       OR NEW.revoked_at IS NULL
       OR NEW.revoked_by_identity_id IS NULL
       OR length(btrim(NEW.revoke_reason)) NOT BETWEEN 1 AND 500 THEN
        RAISE EXCEPTION 'support agent grants are immutable except for one-way revocation';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS support_agent_action_grants_guard
    ON support_agent_action_grants;
CREATE TRIGGER support_agent_action_grants_guard
BEFORE UPDATE OR DELETE ON support_agent_action_grants
FOR EACH ROW EXECUTE FUNCTION guard_support_agent_action_grant_mutation();

CREATE TABLE IF NOT EXISTS support_escalation_policy_versions (
    id text NOT NULL,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    version integer NOT NULL CHECK (version > 0),
    effective_from timestamptz NOT NULL,
    effective_until timestamptz,
    steps jsonb NOT NULL CHECK (jsonb_typeof(steps) = 'array'
        AND jsonb_array_length(steps) BETWEEN 1 AND 10),
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id, version),
    CHECK (effective_until IS NULL OR effective_until > effective_from)
);
CREATE INDEX IF NOT EXISTS support_escalation_policy_effective_idx
    ON support_escalation_policy_versions(tenant_id, effective_from, effective_until);

CREATE TABLE IF NOT EXISTS support_escalation_policy_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL,
    policy_id text NOT NULL,
    policy_version integer NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type = 'created'),
    after_state jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, policy_id, policy_version)
        REFERENCES support_escalation_policy_versions(tenant_id, id, version)
        ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS support_escalation_policy_events_tenant_idx
    ON support_escalation_policy_events(tenant_id, policy_id, policy_version, id);

CREATE OR REPLACE FUNCTION reject_support_escalation_policy_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'support escalation policy versions are immutable';
END $$;
DROP TRIGGER IF EXISTS support_escalation_policy_versions_immutable
    ON support_escalation_policy_versions;
CREATE TRIGGER support_escalation_policy_versions_immutable
BEFORE UPDATE OR DELETE ON support_escalation_policy_versions
FOR EACH ROW EXECUTE FUNCTION reject_support_escalation_policy_mutation();

CREATE OR REPLACE FUNCTION reject_support_escalation_policy_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'support escalation policy events are append-only';
END $$;
DROP TRIGGER IF EXISTS support_escalation_policy_events_immutable
    ON support_escalation_policy_events;
CREATE TRIGGER support_escalation_policy_events_immutable
BEFORE UPDATE OR DELETE ON support_escalation_policy_events
FOR EACH ROW EXECUTE FUNCTION reject_support_escalation_policy_event_mutation();

CREATE TABLE IF NOT EXISTS support_escalation_candidates (
    id text PRIMARY KEY,
    idempotency_key char(64) NOT NULL UNIQUE CHECK (idempotency_key ~ '^[0-9a-f]{64}$'),
    tenant_id text NOT NULL,
    case_id text NOT NULL,
    market_code text NOT NULL,
    locale text NOT NULL,
    policy_id text NOT NULL,
    policy_version integer NOT NULL,
    level integer NOT NULL CHECK (level BETWEEN 1 AND 10),
    offset_from_due_seconds bigint NOT NULL CHECK (offset_from_due_seconds BETWEEN -31536000 AND 31536000),
    trigger_at timestamptz NOT NULL,
    sla_due_at timestamptz NOT NULL,
    observed_at timestamptz NOT NULL,
    case_updated_at timestamptz NOT NULL,
    case_status text NOT NULL,
    case_priority text NOT NULL CHECK (case_priority IN ('low','normal','high','urgent')),
    current_assignee_id text,
    target_team_id text,
    target_support_identity_id text,
    target_priority text CHECK (target_priority IS NULL OR target_priority IN ('low','normal','high','urgent')),
    status text NOT NULL CHECK (status IN ('pending','approved','rejected','stale')),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, case_id) REFERENCES support_cases(tenant_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (market_code, locale) REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT,
    FOREIGN KEY (tenant_id, policy_id, policy_version)
        REFERENCES support_escalation_policy_versions(tenant_id, id, version) ON DELETE RESTRICT,
    FOREIGN KEY (tenant_id, target_support_identity_id)
        REFERENCES support_agents(tenant_id, identity_id) ON DELETE RESTRICT,
    CHECK ((target_team_id IS NULL) <> (target_support_identity_id IS NULL)),
    CHECK (status <> 'approved' OR target_support_identity_id IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS support_escalation_candidates_queue_idx
    ON support_escalation_candidates(tenant_id, market_code, status, sla_due_at, case_priority, created_at);

CREATE TABLE IF NOT EXISTS support_escalation_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL,
    candidate_id text NOT NULL REFERENCES support_escalation_candidates(id) ON DELETE RESTRICT,
    case_id text NOT NULL REFERENCES support_cases(id) ON DELETE RESTRICT,
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type IN ('candidate_created','approved','rejected','stale')),
    actor_kind text NOT NULL CHECK (actor_kind IN ('system','operator')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL,
    after_state jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((actor_kind='system' AND actor_identity_id IS NULL) OR
           (actor_kind='operator' AND actor_identity_id IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS support_escalation_events_tenant_idx
    ON support_escalation_events(tenant_id, candidate_id, id);

CREATE OR REPLACE FUNCTION reject_support_escalation_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'support escalation events are append-only';
END $$;
DROP TRIGGER IF EXISTS support_escalation_events_immutable
    ON support_escalation_events;
CREATE TRIGGER support_escalation_events_immutable
BEFORE UPDATE OR DELETE ON support_escalation_events
FOR EACH ROW EXECUTE FUNCTION reject_support_escalation_event_mutation();
