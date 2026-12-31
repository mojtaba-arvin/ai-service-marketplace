-- TRUST-007: tenant-scoped, adopter-governed moderation cases and independent appeals.
-- No default policy, taxonomy, response deadline, appeal limit, jurisdiction rule,
-- retention duration, automated final action, or source-record mutation is introduced.

CREATE TABLE IF NOT EXISTS trust_moderation_policies (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    version text NOT NULL CHECK (length(btrim(version)) BETWEEN 1 AND 64),
    policy_document jsonb NOT NULL CHECK (jsonb_typeof(policy_document)='object'),
    policy_sha256 text NOT NULL CHECK (policy_sha256 ~ '^[0-9a-f]{64}$'),
    status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved','retired')),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    approved_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    approved_at timestamptz,
    retired_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    retired_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id,version),
    UNIQUE (id,tenant_id),
    CHECK (
        (status='draft' AND approved_by_identity_id IS NULL AND approved_at IS NULL
            AND retired_by_identity_id IS NULL AND retired_at IS NULL) OR
        (status='approved' AND approved_by_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND retired_by_identity_id IS NULL AND retired_at IS NULL) OR
        (status='retired' AND approved_by_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND retired_by_identity_id IS NOT NULL AND retired_at IS NOT NULL)
    )
);

CREATE TABLE IF NOT EXISTS trust_moderation_cases (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    source_type text NOT NULL CHECK (source_type ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    source_id text NOT NULL CHECK (length(btrim(source_id)) BETWEEN 1 AND 200),
    source_version text NOT NULL CHECK (length(btrim(source_version)) BETWEEN 1 AND 200),
    source_hash text NOT NULL CHECK (source_hash ~ '^[0-9a-f]{64}$'),
    source_snapshot jsonb NOT NULL CHECK (jsonb_typeof(source_snapshot)='object'),
    source_author_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reporter_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    policy_version text NOT NULL,
    status text NOT NULL DEFAULT 'reported' CHECK (status IN ('reported','under_review','actioned','dismissed')),
    action_code text NOT NULL DEFAULT '',
    disposition text NOT NULL DEFAULT 'unchanged' CHECK (disposition IN ('unchanged','limited','hidden')),
    moderator_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason_code text NOT NULL DEFAULT '',
    reason_detail text NOT NULL DEFAULT '',
    decision_version bigint NOT NULL DEFAULT 0 CHECK (decision_version >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id,policy_version)
        REFERENCES trust_moderation_policies(tenant_id,version) ON DELETE RESTRICT,
    UNIQUE (id,tenant_id),
    UNIQUE (id,tenant_id,source_author_identity_id),
    UNIQUE (id,tenant_id,moderator_identity_id)
);

CREATE INDEX IF NOT EXISTS trust_moderation_cases_queue_idx
    ON trust_moderation_cases(tenant_id,status,created_at,id)
    WHERE status IN ('reported','under_review');
CREATE INDEX IF NOT EXISTS trust_moderation_cases_author_idx
    ON trust_moderation_cases(tenant_id,source_author_identity_id,updated_at DESC);
CREATE INDEX IF NOT EXISTS trust_moderation_cases_source_idx
    ON trust_moderation_cases(tenant_id,source_type,source_id,source_version,created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS trust_moderation_cases_one_active_source_version_idx
    ON trust_moderation_cases(tenant_id,source_type,source_id,source_version)
    WHERE status IN ('reported','under_review');

CREATE TABLE IF NOT EXISTS trust_moderation_reports (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    case_id text NOT NULL,
    reporter_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason_code text NOT NULL CHECK (length(btrim(reason_code)) BETWEEN 1 AND 64),
    reason_detail text NOT NULL DEFAULT '',
    evidence_refs jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(evidence_refs)='array'),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (case_id,tenant_id) REFERENCES trust_moderation_cases(id,tenant_id) ON DELETE RESTRICT,
    UNIQUE (id,tenant_id)
);

CREATE INDEX IF NOT EXISTS trust_moderation_reports_case_idx
    ON trust_moderation_reports(tenant_id,case_id,created_at,id);

CREATE TABLE IF NOT EXISTS trust_moderation_appeals (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    case_id text NOT NULL,
    case_decision_version bigint NOT NULL CHECK (case_decision_version>=0),
    appellant_identity_id text NOT NULL,
    original_moderator_identity_id text NOT NULL,
    assigned_reviewer_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','assigned','upheld','reversed','superseded')),
    reason_code text NOT NULL CHECK (length(btrim(reason_code)) BETWEEN 1 AND 64),
    reason text NOT NULL,
    decision text NOT NULL DEFAULT '' CHECK (decision IN ('','uphold','reverse')),
    decision_reason_code text NOT NULL DEFAULT '',
    decision_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    assigned_at timestamptz,
    decided_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (case_id,tenant_id,appellant_identity_id)
        REFERENCES trust_moderation_cases(id,tenant_id,source_author_identity_id) ON DELETE RESTRICT,
    FOREIGN KEY (case_id,tenant_id,original_moderator_identity_id)
        REFERENCES trust_moderation_cases(id,tenant_id,moderator_identity_id) ON DELETE RESTRICT,
    UNIQUE (id,tenant_id),
    CHECK (
        (status='pending' AND assigned_reviewer_identity_id IS NULL AND assigned_at IS NULL
            AND decision='' AND decision_reason_code='' AND decision_reason='' AND decided_at IS NULL) OR
        (status='assigned' AND assigned_reviewer_identity_id IS NOT NULL AND assigned_at IS NOT NULL
            AND decision='' AND decision_reason_code='' AND decision_reason='' AND decided_at IS NULL) OR
        (status IN ('upheld','reversed') AND assigned_reviewer_identity_id IS NOT NULL AND assigned_at IS NOT NULL
            AND decision IN ('uphold','reverse') AND decision_reason_code<>'' AND length(btrim(decision_reason))>0
            AND decided_at IS NOT NULL) OR
        (status='superseded' AND decided_at IS NOT NULL AND decision='' AND decision_reason_code='' AND decision_reason='')
    ),
    CHECK (
        (status='upheld' AND decision='uphold') OR
        (status='reversed' AND decision='reverse') OR
        status IN ('pending','assigned','superseded')
    ),
    CHECK (
        assigned_reviewer_identity_id IS NULL OR
        (assigned_reviewer_identity_id<>appellant_identity_id
            AND assigned_reviewer_identity_id<>original_moderator_identity_id)
    )
);

CREATE INDEX IF NOT EXISTS trust_moderation_appeals_queue_idx
    ON trust_moderation_appeals(tenant_id,status,created_at,id)
    WHERE status IN ('pending','assigned');

CREATE TABLE IF NOT EXISTS trust_moderation_case_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    case_id text NOT NULL,
    appeal_id text,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_role text NOT NULL CHECK (actor_role IN ('customer','professional','operator','support','system')),
    event_type text NOT NULL CHECK (length(btrim(event_type)) BETWEEN 1 AND 80),
    reason_code text NOT NULL DEFAULT '',
    reason_detail text NOT NULL DEFAULT '',
    before_state jsonb NOT NULL CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (case_id,tenant_id) REFERENCES trust_moderation_cases(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (appeal_id,tenant_id) REFERENCES trust_moderation_appeals(id,tenant_id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS trust_moderation_case_events_idx
    ON trust_moderation_case_events(tenant_id,case_id,id);

CREATE TABLE IF NOT EXISTS trust_moderation_policy_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    policy_version text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created','approved','retired')),
    from_status text NOT NULL DEFAULT '',
    to_status text NOT NULL CHECK (to_status IN ('draft','approved','retired')),
    policy_sha256 text NOT NULL CHECK (policy_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id,policy_version)
        REFERENCES trust_moderation_policies(tenant_id,version) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS trust_moderation_policy_events_idx
    ON trust_moderation_policy_events(tenant_id,policy_version,id);

CREATE OR REPLACE FUNCTION reject_trust_moderation_append_only_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'trust moderation evidence is append-only';
END $$;

CREATE OR REPLACE FUNCTION guard_trust_moderation_policy_update()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.version IS DISTINCT FROM OLD.version
       OR NEW.policy_document IS DISTINCT FROM OLD.policy_document
       OR NEW.policy_sha256 IS DISTINCT FROM OLD.policy_sha256
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'approved moderation policy identity and document are immutable';
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status THEN
        IF NOT ((OLD.status='draft' AND NEW.status='approved') OR
                (OLD.status='approved' AND NEW.status='retired')) THEN
            RAISE EXCEPTION 'moderation policy status transition is not permitted';
        END IF;
        IF NOT EXISTS (
            SELECT 1 FROM trust_moderation_policy_events e
            WHERE e.tenant_id=OLD.tenant_id AND e.policy_version=OLD.version
              AND e.created_at=NEW.updated_at
              AND e.from_status=OLD.status AND e.to_status=NEW.status
              AND e.policy_sha256=OLD.policy_sha256
        ) THEN
            RAISE EXCEPTION 'moderation policy status change requires append-only approval evidence';
        END IF;
    ELSIF NEW.approved_by_identity_id IS DISTINCT FROM OLD.approved_by_identity_id
       OR NEW.approved_at IS DISTINCT FROM OLD.approved_at
       OR NEW.retired_by_identity_id IS DISTINCT FROM OLD.retired_by_identity_id
       OR NEW.retired_at IS DISTINCT FROM OLD.retired_at
       OR NEW.updated_at IS DISTINCT FROM OLD.updated_at THEN
        RAISE EXCEPTION 'moderation policy approval fields require a status transition';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION guard_trust_moderation_case_update()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_before_state jsonb;
    v_after_state jsonb;
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.source_type IS DISTINCT FROM OLD.source_type
       OR NEW.source_id IS DISTINCT FROM OLD.source_id
       OR NEW.source_version IS DISTINCT FROM OLD.source_version
       OR NEW.source_hash IS DISTINCT FROM OLD.source_hash
       OR NEW.source_snapshot IS DISTINCT FROM OLD.source_snapshot
       OR NEW.source_author_identity_id IS DISTINCT FROM OLD.source_author_identity_id
       OR NEW.reporter_identity_id IS DISTINCT FROM OLD.reporter_identity_id
       OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'moderation case source snapshot and provenance are immutable';
    END IF;
    v_before_state := jsonb_build_object(
        'status',OLD.status,'action_code',OLD.action_code,'disposition',OLD.disposition,
        'moderator_identity_id',COALESCE(OLD.moderator_identity_id,''),
        'reason_code',OLD.reason_code,'reason_detail',OLD.reason_detail,
        'decision_version',OLD.decision_version
    );
    v_after_state := jsonb_build_object(
        'status',NEW.status,'action_code',NEW.action_code,'disposition',NEW.disposition,
        'moderator_identity_id',COALESCE(NEW.moderator_identity_id,''),
        'reason_code',NEW.reason_code,'reason_detail',NEW.reason_detail,
        'decision_version',NEW.decision_version
    );
    IF v_before_state IS NOT DISTINCT FROM v_after_state AND NEW.updated_at IS DISTINCT FROM OLD.updated_at THEN
        RAISE EXCEPTION 'moderation case timestamp cannot change without a state transition';
    END IF;
    IF v_before_state IS DISTINCT FROM v_after_state THEN
        IF NOT EXISTS (
            SELECT 1 FROM trust_moderation_case_events e
            WHERE e.case_id=OLD.id AND e.tenant_id=OLD.tenant_id
              AND e.created_at=NEW.updated_at
              AND e.before_state=v_before_state AND e.after_state=v_after_state
        ) THEN
            RAISE EXCEPTION 'moderation case state change requires append-only before/after evidence';
        END IF;
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION guard_trust_moderation_appeal_update()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_before_state jsonb;
    v_after_state jsonb;
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.case_id IS DISTINCT FROM OLD.case_id
       OR NEW.appellant_identity_id IS DISTINCT FROM OLD.appellant_identity_id
       OR NEW.original_moderator_identity_id IS DISTINCT FROM OLD.original_moderator_identity_id
       OR NEW.case_decision_version IS DISTINCT FROM OLD.case_decision_version
       OR NEW.reason_code IS DISTINCT FROM OLD.reason_code
       OR NEW.reason IS DISTINCT FROM OLD.reason
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'moderation appeal identity is immutable';
    END IF;
    v_before_state := jsonb_build_object(
        'status',OLD.status,'assigned_reviewer_identity_id',COALESCE(OLD.assigned_reviewer_identity_id,''),
        'decision',OLD.decision,'decision_reason_code',OLD.decision_reason_code,
        'decision_reason',OLD.decision_reason
    );
    v_after_state := jsonb_build_object(
        'status',NEW.status,'assigned_reviewer_identity_id',COALESCE(NEW.assigned_reviewer_identity_id,''),
        'decision',NEW.decision,'decision_reason_code',NEW.decision_reason_code,
        'decision_reason',NEW.decision_reason
    );
    IF v_before_state IS NOT DISTINCT FROM v_after_state AND NEW.updated_at IS DISTINCT FROM OLD.updated_at THEN
        RAISE EXCEPTION 'moderation appeal timestamp cannot change without a state transition';
    END IF;
    IF NEW.status IS NOT DISTINCT FROM OLD.status AND
       (NEW.assigned_at IS DISTINCT FROM OLD.assigned_at OR NEW.decided_at IS DISTINCT FROM OLD.decided_at) THEN
        RAISE EXCEPTION 'moderation appeal lifecycle timestamps require a state transition';
    END IF;
    IF v_before_state IS DISTINCT FROM v_after_state THEN
        IF NOT EXISTS (
            SELECT 1 FROM trust_moderation_case_events e
            WHERE e.appeal_id=OLD.id AND e.tenant_id=OLD.tenant_id
              AND e.created_at=NEW.updated_at
              AND e.before_state=v_before_state AND e.after_state=v_after_state
        ) THEN
            RAISE EXCEPTION 'moderation appeal change requires append-only before/after evidence';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS trust_moderation_policy_update_guard ON trust_moderation_policies;
CREATE TRIGGER trust_moderation_policy_update_guard
    BEFORE UPDATE ON trust_moderation_policies
    FOR EACH ROW EXECUTE FUNCTION guard_trust_moderation_policy_update();
DROP TRIGGER IF EXISTS trust_moderation_policy_events_immutable ON trust_moderation_policy_events;
CREATE TRIGGER trust_moderation_policy_events_immutable
    BEFORE UPDATE OR DELETE ON trust_moderation_policy_events
    FOR EACH ROW EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
DROP TRIGGER IF EXISTS trust_moderation_policy_events_no_truncate ON trust_moderation_policy_events;
CREATE TRIGGER trust_moderation_policy_events_no_truncate
    BEFORE TRUNCATE ON trust_moderation_policy_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();

DROP TRIGGER IF EXISTS trust_moderation_case_update_guard ON trust_moderation_cases;
CREATE TRIGGER trust_moderation_case_update_guard
    BEFORE UPDATE ON trust_moderation_cases
    FOR EACH ROW EXECUTE FUNCTION guard_trust_moderation_case_update();
DROP TRIGGER IF EXISTS trust_moderation_cases_no_delete ON trust_moderation_cases;
CREATE TRIGGER trust_moderation_cases_no_delete
    BEFORE DELETE ON trust_moderation_cases
    FOR EACH ROW EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
DROP TRIGGER IF EXISTS trust_moderation_cases_no_truncate ON trust_moderation_cases;
CREATE TRIGGER trust_moderation_cases_no_truncate
    BEFORE TRUNCATE ON trust_moderation_cases
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();

DROP TRIGGER IF EXISTS trust_moderation_appeal_update_guard ON trust_moderation_appeals;
CREATE TRIGGER trust_moderation_appeal_update_guard
    BEFORE UPDATE ON trust_moderation_appeals
    FOR EACH ROW EXECUTE FUNCTION guard_trust_moderation_appeal_update();
DROP TRIGGER IF EXISTS trust_moderation_appeals_no_delete ON trust_moderation_appeals;
CREATE TRIGGER trust_moderation_appeals_no_delete
    BEFORE DELETE ON trust_moderation_appeals
    FOR EACH ROW EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
DROP TRIGGER IF EXISTS trust_moderation_appeals_no_truncate ON trust_moderation_appeals;
CREATE TRIGGER trust_moderation_appeals_no_truncate
    BEFORE TRUNCATE ON trust_moderation_appeals
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();

DROP TRIGGER IF EXISTS trust_moderation_reports_immutable ON trust_moderation_reports;
CREATE TRIGGER trust_moderation_reports_immutable
    BEFORE UPDATE OR DELETE ON trust_moderation_reports
    FOR EACH ROW EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
DROP TRIGGER IF EXISTS trust_moderation_reports_no_truncate ON trust_moderation_reports;
CREATE TRIGGER trust_moderation_reports_no_truncate
    BEFORE TRUNCATE ON trust_moderation_reports
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();

DROP TRIGGER IF EXISTS trust_moderation_case_events_immutable ON trust_moderation_case_events;
CREATE TRIGGER trust_moderation_case_events_immutable
    BEFORE UPDATE OR DELETE ON trust_moderation_case_events
    FOR EACH ROW EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
DROP TRIGGER IF EXISTS trust_moderation_case_events_no_truncate ON trust_moderation_case_events;
CREATE TRIGGER trust_moderation_case_events_no_truncate
    BEFORE TRUNCATE ON trust_moderation_case_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();

DROP TRIGGER IF EXISTS trust_moderation_policies_no_delete ON trust_moderation_policies;
CREATE TRIGGER trust_moderation_policies_no_delete
    BEFORE DELETE ON trust_moderation_policies
    FOR EACH ROW EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
DROP TRIGGER IF EXISTS trust_moderation_policies_no_truncate ON trust_moderation_policies;
CREATE TRIGGER trust_moderation_policies_no_truncate
    BEFORE TRUNCATE ON trust_moderation_policies
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_moderation_append_only_mutation();
