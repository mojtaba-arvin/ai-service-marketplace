-- FIN-008: immutable tenant-scoped Finance rule versions and lifecycle audit.
-- Application effects, source attribution and cash account mappings are separate workstreams.
ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read','finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire'
    ));

CREATE TABLE IF NOT EXISTS finance_rule_lifecycle_events (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    rule_id text NOT NULL CHECK (length(btrim(rule_id)) BETWEEN 1 AND 120),
    version integer NOT NULL CHECK (version > 0),
    event_type text NOT NULL CHECK (event_type IN ('created','approved','scheduled','activated','retired')),
    actor_id text NOT NULL CHECK (length(btrim(actor_id)) BETWEEN 1 AND 200),
    from_status text CHECK (from_status IN ('draft','preview','approved','scheduled','active','retired')),
    to_status text NOT NULL CHECK (to_status IN ('draft','preview','approved','scheduled','active','retired')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL,
    UNIQUE (tenant_id,rule_id,version,id),
    CHECK (
        (event_type='created' AND from_status IS NULL AND to_status IN ('draft','preview'))
        OR (event_type<>'created' AND from_status IS NOT NULL AND from_status<>to_status)
    )
);

CREATE TABLE IF NOT EXISTS finance_rule_versions (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    rule_id text NOT NULL CHECK (length(btrim(rule_id)) BETWEEN 1 AND 120),
    version integer NOT NULL CHECK (version > 0),
    market_id text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    kind text NOT NULL CHECK (kind IN ('commission','reward','penalty','coupon','credit')),
    value_class text NOT NULL CHECK (value_class IN ('cash','non_cash_entitlement')),
    status text NOT NULL CHECK (status IN ('draft','preview','approved','scheduled','active','retired')),
    basis text NOT NULL CHECK (basis IN ('fixed_minor','percentage')),
    rate bigint NOT NULL CHECK (rate >= 0),
    rounding text NOT NULL CHECK (rounding IN ('half_up','down','up')),
    effective_from timestamptz NOT NULL,
    effective_until timestamptz,
    priority integer NOT NULL DEFAULT 0,
    minimum_minor bigint CHECK (minimum_minor IS NULL OR minimum_minor >= 0),
    maximum_minor bigint CHECK (maximum_minor IS NULL OR maximum_minor >= 0),
    provenance text NOT NULL CHECK (length(btrim(provenance)) BETWEEN 1 AND 2000),
    approval_id text,
    approved_at timestamptz,
    approved_by text,
    scheduled_for timestamptz,
    activated_at timestamptz,
    published_by text,
    retired_at timestamptz,
    created_by text NOT NULL CHECK (length(btrim(created_by)) BETWEEN 1 AND 200),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    last_reason text NOT NULL CHECK (length(btrim(last_reason)) BETWEEN 1 AND 500),
    last_event_id text NOT NULL,
    PRIMARY KEY (tenant_id,rule_id,version),
    CHECK (effective_until IS NULL OR effective_until>effective_from),
    CHECK (maximum_minor IS NULL OR minimum_minor IS NULL OR maximum_minor>=minimum_minor),
    CHECK (
        (status IN ('draft','preview') AND approval_id IS NULL AND approved_at IS NULL AND approved_by IS NULL)
        OR
        (status IN ('approved','scheduled','active','retired')
            AND length(btrim(COALESCE(approval_id,''))) BETWEEN 1 AND 200
            AND approved_at IS NOT NULL AND length(btrim(COALESCE(approved_by,''))) BETWEEN 1 AND 200)
    ),
    CHECK (status<>'scheduled' OR scheduled_for IS NOT NULL),
    CHECK (status<>'active' OR (activated_at IS NOT NULL AND published_by IS NOT NULL AND scheduled_for IS NOT NULL)),
    CHECK (status<>'retired' OR retired_at IS NOT NULL),
    CHECK (status NOT IN ('draft','preview') OR
        (scheduled_for IS NULL AND activated_at IS NULL AND published_by IS NULL AND retired_at IS NULL)),
    CHECK (status<>'approved' OR
        (scheduled_for IS NULL AND activated_at IS NULL AND published_by IS NULL AND retired_at IS NULL)),
    CHECK (status<>'scheduled' OR
        (activated_at IS NULL AND published_by IS NULL AND retired_at IS NULL)),
    CHECK (status<>'active' OR retired_at IS NULL),
    CHECK (status<>'retired' OR ((activated_at IS NULL) = (published_by IS NULL))),
    CHECK (approved_at IS NULL OR approved_at<=effective_from),
    CHECK (scheduled_for IS NULL OR scheduled_for>=effective_from),
    CHECK (activated_at IS NULL OR (scheduled_for IS NOT NULL AND activated_at>=scheduled_for)),
    CHECK (status NOT IN ('active','retired') OR scheduled_for IS NOT NULL),
    CHECK (approved_by IS NULL OR approved_by<>created_by),
    CHECK (published_by IS NULL OR (published_by<>created_by AND published_by<>approved_by)),
    FOREIGN KEY (tenant_id,rule_id,version,last_event_id)
        REFERENCES finance_rule_lifecycle_events(tenant_id,rule_id,version,id)
        DEFERRABLE INITIALLY DEFERRED
);

ALTER TABLE finance_rule_lifecycle_events
    DROP CONSTRAINT IF EXISTS finance_rule_lifecycle_events_version_fk;
ALTER TABLE finance_rule_lifecycle_events
    ADD CONSTRAINT finance_rule_lifecycle_events_version_fk
    FOREIGN KEY (tenant_id,rule_id,version)
    REFERENCES finance_rule_versions(tenant_id,rule_id,version)
    ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;

CREATE UNIQUE INDEX IF NOT EXISTS finance_rule_one_active_version_idx
    ON finance_rule_versions(tenant_id,rule_id) WHERE status='active';
CREATE INDEX IF NOT EXISTS finance_rule_versions_market_status_idx
    ON finance_rule_versions(tenant_id,market_id,currency,status,effective_from DESC);
CREATE INDEX IF NOT EXISTS finance_rule_versions_due_idx
    ON finance_rule_versions(scheduled_for,tenant_id,market_id,rule_id,version)
    WHERE status='scheduled';
CREATE INDEX IF NOT EXISTS finance_rule_lifecycle_events_tenant_idx
    ON finance_rule_lifecycle_events(tenant_id,rule_id,version,created_at DESC);

CREATE OR REPLACE FUNCTION guard_finance_rule_version_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'finance rule versions are immutable; create a new version or retire';
    END IF;
    IF OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.rule_id IS DISTINCT FROM NEW.rule_id
       OR OLD.version IS DISTINCT FROM NEW.version
       OR OLD.market_id IS DISTINCT FROM NEW.market_id
       OR OLD.currency IS DISTINCT FROM NEW.currency
       OR OLD.kind IS DISTINCT FROM NEW.kind
       OR OLD.value_class IS DISTINCT FROM NEW.value_class
       OR OLD.basis IS DISTINCT FROM NEW.basis
       OR OLD.rate IS DISTINCT FROM NEW.rate
       OR OLD.rounding IS DISTINCT FROM NEW.rounding
       OR OLD.effective_from IS DISTINCT FROM NEW.effective_from
       OR OLD.effective_until IS DISTINCT FROM NEW.effective_until
       OR OLD.priority IS DISTINCT FROM NEW.priority
       OR OLD.minimum_minor IS DISTINCT FROM NEW.minimum_minor
       OR OLD.maximum_minor IS DISTINCT FROM NEW.maximum_minor
       OR OLD.provenance IS DISTINCT FROM NEW.provenance
       OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'finance rule calculation fields are immutable';
    END IF;
    IF OLD.status IN ('approved','scheduled','active','retired')
       AND (OLD.approval_id IS DISTINCT FROM NEW.approval_id
         OR OLD.approved_at IS DISTINCT FROM NEW.approved_at
         OR OLD.approved_by IS DISTINCT FROM NEW.approved_by) THEN
        RAISE EXCEPTION 'finance rule approval provenance is immutable';
    END IF;
    IF OLD.status IN ('scheduled','active','retired')
       AND OLD.scheduled_for IS DISTINCT FROM NEW.scheduled_for THEN
        RAISE EXCEPTION 'finance rule schedule is immutable after scheduling';
    END IF;
    IF OLD.status IN ('active','retired')
       AND (OLD.activated_at IS DISTINCT FROM NEW.activated_at
         OR OLD.published_by IS DISTINCT FROM NEW.published_by) THEN
        RAISE EXCEPTION 'finance rule publication provenance is immutable';
    END IF;
    IF NEW.status='approved' AND NEW.approved_by=NEW.created_by THEN
        RAISE EXCEPTION 'finance rule author cannot approve their own rule';
    END IF;
    IF NEW.status='active' AND NEW.published_by IN (NEW.created_by,NEW.approved_by) THEN
        RAISE EXCEPTION 'finance rule author or approver cannot publish their own rule';
    END IF;
    IF (OLD.status='draft' AND NEW.status='approved')
       OR (OLD.status='preview' AND NEW.status='approved')
       OR (OLD.status='approved' AND NEW.status='scheduled')
       OR (OLD.status='scheduled' AND NEW.status IN ('active','retired'))
       OR (OLD.status='active' AND NEW.status='retired') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid finance rule lifecycle transition: % -> %',OLD.status,NEW.status;
END $$;

DROP TRIGGER IF EXISTS finance_rule_versions_guard ON finance_rule_versions;
CREATE TRIGGER finance_rule_versions_guard
BEFORE UPDATE OR DELETE ON finance_rule_versions
FOR EACH ROW EXECUTE FUNCTION guard_finance_rule_version_mutation();


CREATE OR REPLACE FUNCTION ensure_finance_rule_lifecycle_event_matches() RETURNS trigger LANGUAGE plpgsql AS $finance$
DECLARE
    event_record finance_rule_lifecycle_events%ROWTYPE;
    expected_event text;
BEGIN
    SELECT * INTO event_record
    FROM finance_rule_lifecycle_events
    WHERE id=NEW.last_event_id
      AND tenant_id=NEW.tenant_id
      AND rule_id=NEW.rule_id
      AND version=NEW.version;
    IF NOT FOUND OR event_record.to_status<>NEW.status THEN
        RAISE EXCEPTION 'finance rule state must reference its matching lifecycle event';
    END IF;
    IF TG_OP='INSERT' THEN
        IF event_record.event_type<>'created' OR event_record.from_status IS NOT NULL THEN
            RAISE EXCEPTION 'new finance rule version requires a created event';
        END IF;
    ELSE
        expected_event := CASE NEW.status
            WHEN 'approved' THEN 'approved'
            WHEN 'scheduled' THEN 'scheduled'
            WHEN 'active' THEN 'activated'
            WHEN 'retired' THEN 'retired'
            ELSE ''
        END;
        IF event_record.event_type<>expected_event OR event_record.from_status IS DISTINCT FROM OLD.status THEN
            RAISE EXCEPTION 'finance rule transition requires a matching lifecycle event';
        END IF;
    END IF;
    RETURN NULL;
END $finance$;

DROP TRIGGER IF EXISTS finance_rule_lifecycle_event_matches ON finance_rule_versions;
CREATE CONSTRAINT TRIGGER finance_rule_lifecycle_event_matches
AFTER INSERT OR UPDATE ON finance_rule_versions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION ensure_finance_rule_lifecycle_event_matches();

CREATE OR REPLACE FUNCTION reject_finance_rule_truncate() RETURNS trigger LANGUAGE plpgsql AS $finance$
BEGIN
    RAISE EXCEPTION 'finance rule versions and lifecycle events cannot be truncated';
END $finance$;

DROP TRIGGER IF EXISTS finance_rule_versions_no_truncate ON finance_rule_versions;
CREATE TRIGGER finance_rule_versions_no_truncate
BEFORE TRUNCATE ON finance_rule_versions
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_rule_truncate();

CREATE OR REPLACE FUNCTION reject_finance_rule_lifecycle_event_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance rule lifecycle events are append-only';
END $$;

DROP TRIGGER IF EXISTS finance_rule_lifecycle_events_immutable ON finance_rule_lifecycle_events;
CREATE TRIGGER finance_rule_lifecycle_events_immutable
BEFORE UPDATE OR DELETE ON finance_rule_lifecycle_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_rule_lifecycle_event_mutation();

DROP TRIGGER IF EXISTS finance_rule_lifecycle_events_no_truncate ON finance_rule_lifecycle_events;
CREATE TRIGGER finance_rule_lifecycle_events_no_truncate
BEFORE TRUNCATE ON finance_rule_lifecycle_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_rule_lifecycle_event_mutation();
