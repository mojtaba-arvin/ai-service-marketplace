-- FIN-008 application effects: immutable idempotency, cash journal and non-cash entitlement lifecycle.
-- This migration consumes verified order-payment attribution (042) and explicit cash mappings (043).
ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read','finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire',
        'finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke'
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
        'finance:rules:approve','finance:rules:publish','finance:rules:retire',
        'finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke'
    ));

CREATE UNIQUE INDEX IF NOT EXISTS payment_order_attributions_id_tenant_order_unique
    ON payment_order_attributions(id,tenant_id,order_id);

CREATE UNIQUE INDEX IF NOT EXISTS ledger_journals_id_currency_unique ON ledger_journals(id,currency);

CREATE TABLE IF NOT EXISTS finance_rule_applications (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    fingerprint char(64) NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    actor_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    source_order_id text NOT NULL,
    source_attribution_id text NOT NULL,
    rule_id text NOT NULL,
    rule_version integer NOT NULL CHECK (rule_version > 0),
    market_id text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount_minor bigint NOT NULL CHECK (amount_minor >= 0),
    effect_kind text NOT NULL CHECK (effect_kind IN ('no_effect','cash_journal','non_cash_entitlement')),
    journal_id text UNIQUE,
    entitlement_id text UNIQUE,
    input_hash char(64) NOT NULL CHECK (input_hash ~ '^[0-9a-f]{64}$'),
    application_hash char(64) NOT NULL CHECK (application_hash ~ '^[0-9a-f]{64}$'),
    rule_snapshot jsonb NOT NULL CHECK (jsonb_typeof(rule_snapshot)='object'),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    applied_at timestamptz NOT NULL,
    UNIQUE (tenant_id,idempotency_key),
    UNIQUE (id,tenant_id),
    FOREIGN KEY (tenant_id,rule_id,rule_version)
        REFERENCES finance_rule_versions(tenant_id,rule_id,version) ON DELETE RESTRICT,
    FOREIGN KEY (source_attribution_id,tenant_id,source_order_id)
        REFERENCES payment_order_attributions(id,tenant_id,order_id) ON DELETE RESTRICT,
    FOREIGN KEY (journal_id,currency) REFERENCES ledger_journals(id,currency) ON DELETE RESTRICT,
    CHECK (
        (effect_kind='no_effect' AND journal_id IS NULL AND entitlement_id IS NULL)
        OR (effect_kind='cash_journal' AND journal_id IS NOT NULL AND entitlement_id IS NULL)
        OR (effect_kind='non_cash_entitlement' AND journal_id IS NULL AND entitlement_id IS NOT NULL)
    )
);
CREATE INDEX IF NOT EXISTS finance_rule_applications_source_idx
    ON finance_rule_applications(tenant_id,source_order_id,applied_at DESC);
CREATE INDEX IF NOT EXISTS finance_rule_applications_rule_idx
    ON finance_rule_applications(tenant_id,rule_id,rule_version,applied_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS finance_rule_applications_one_rule_version_per_order_idx
    ON finance_rule_applications(tenant_id,source_order_id,rule_id,rule_version);

CREATE TABLE IF NOT EXISTS finance_rule_application_events (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    application_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type='applied'),
    actor_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL,
    UNIQUE(application_id,event_type),
    FOREIGN KEY (application_id,tenant_id)
        REFERENCES finance_rule_applications(id,tenant_id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS finance_entitlements (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    application_id text NOT NULL UNIQUE,
    kind text NOT NULL CHECK (kind IN ('commission','reward','penalty','coupon','credit')),
    value_class text NOT NULL CHECK (value_class='non_cash_entitlement'),
    value_minor bigint NOT NULL CHECK (value_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    rule_id text NOT NULL,
    rule_version integer NOT NULL CHECK (rule_version > 0),
    source_order_id text NOT NULL,
    source_attribution_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('issued','redeemed','expired','revoked')),
    expires_at timestamptz,
    issued_at timestamptz NOT NULL,
    redeemed_at timestamptz,
    expired_at timestamptz,
    revoked_at timestamptz,
    last_actor_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    last_reason text NOT NULL CHECK (length(btrim(last_reason)) BETWEEN 1 AND 500),
    updated_at timestamptz NOT NULL,
    UNIQUE (id,tenant_id),
    FOREIGN KEY (application_id,tenant_id)
        REFERENCES finance_rule_applications(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (tenant_id,rule_id,rule_version)
        REFERENCES finance_rule_versions(tenant_id,rule_id,version) ON DELETE RESTRICT,
    FOREIGN KEY (source_attribution_id,tenant_id,source_order_id)
        REFERENCES payment_order_attributions(id,tenant_id,order_id) ON DELETE RESTRICT,
    CHECK (
        (state='issued' AND redeemed_at IS NULL AND expired_at IS NULL AND revoked_at IS NULL)
        OR (state='redeemed' AND redeemed_at IS NOT NULL AND expired_at IS NULL AND revoked_at IS NULL)
        OR (state='expired' AND redeemed_at IS NULL AND expired_at IS NOT NULL AND revoked_at IS NULL)
        OR (state='revoked' AND redeemed_at IS NULL AND expired_at IS NULL AND revoked_at IS NOT NULL)
    )
);

DO $
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='finance_rule_applications_entitlement_fk'
          AND conrelid='finance_rule_applications'::regclass
    ) THEN
        ALTER TABLE finance_rule_applications
            ADD CONSTRAINT finance_rule_applications_entitlement_fk
            FOREIGN KEY (entitlement_id,tenant_id) REFERENCES finance_entitlements(id,tenant_id)
            ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;
    END IF;
END $;

CREATE TABLE IF NOT EXISTS finance_entitlement_events (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    entitlement_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type IN ('issued','redeemed','expired','revoked')),
    actor_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    from_state text CHECK (from_state IN ('issued','redeemed','expired','revoked')),
    to_state text NOT NULL CHECK (to_state IN ('issued','redeemed','expired','revoked')),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL,
    UNIQUE(entitlement_id,event_type),
    FOREIGN KEY (entitlement_id,tenant_id)
        REFERENCES finance_entitlements(id,tenant_id) ON DELETE RESTRICT,
    CHECK (
        (event_type='issued' AND from_state IS NULL AND to_state='issued')
        OR (event_type<>'issued' AND from_state='issued' AND to_state=event_type)
    )
);

CREATE TABLE IF NOT EXISTS finance_rule_application_reversals (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    application_id text NOT NULL UNIQUE,
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    fingerprint char(64) NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    actor_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    reversal_journal_id text UNIQUE REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    revoked_entitlement_id text UNIQUE,
    created_at timestamptz NOT NULL,
    UNIQUE (tenant_id,idempotency_key),
    UNIQUE (id,tenant_id),
    FOREIGN KEY (application_id,tenant_id)
        REFERENCES finance_rule_applications(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (revoked_entitlement_id,tenant_id)
        REFERENCES finance_entitlements(id,tenant_id) ON DELETE RESTRICT,
    CHECK (
        (reversal_journal_id IS NOT NULL AND revoked_entitlement_id IS NULL)
        OR (reversal_journal_id IS NULL AND revoked_entitlement_id IS NOT NULL)
    )
);
CREATE INDEX IF NOT EXISTS finance_rule_application_reversals_tenant_created_idx
    ON finance_rule_application_reversals(tenant_id,created_at DESC);

CREATE TABLE IF NOT EXISTS finance_rule_application_reversal_events (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    reversal_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type='reversed'),
    actor_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL,
    UNIQUE(reversal_id,event_type),
    FOREIGN KEY (reversal_id,tenant_id)
        REFERENCES finance_rule_application_reversals(id,tenant_id) ON DELETE RESTRICT
);

CREATE OR REPLACE FUNCTION reject_finance_application_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance rule applications, reversals and audit events are immutable';
END $$;

CREATE OR REPLACE FUNCTION guard_finance_entitlement_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'finance entitlements cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.application_id IS DISTINCT FROM OLD.application_id
       OR NEW.kind IS DISTINCT FROM OLD.kind
       OR NEW.value_class IS DISTINCT FROM OLD.value_class
       OR NEW.value_minor IS DISTINCT FROM OLD.value_minor
       OR NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.rule_id IS DISTINCT FROM OLD.rule_id
       OR NEW.rule_version IS DISTINCT FROM OLD.rule_version
       OR NEW.source_order_id IS DISTINCT FROM OLD.source_order_id
       OR NEW.source_attribution_id IS DISTINCT FROM OLD.source_attribution_id
       OR NEW.expires_at IS DISTINCT FROM OLD.expires_at
       OR NEW.issued_at IS DISTINCT FROM OLD.issued_at
       OR OLD.state<>'issued'
       OR NEW.state NOT IN ('redeemed','expired','revoked')
       OR NEW.updated_at<OLD.updated_at
       OR length(btrim(NEW.last_actor_id))=0
       OR length(btrim(NEW.last_reason)) NOT BETWEEN 1 AND 500 THEN
        RAISE EXCEPTION 'finance entitlement permits only one-way issued-state transitions';
    END IF;
    IF NEW.state='redeemed' AND (NEW.redeemed_at IS NULL OR NEW.expired_at IS NOT NULL OR NEW.revoked_at IS NOT NULL) THEN
        RAISE EXCEPTION 'invalid redeemed entitlement state';
    END IF;
    IF NEW.state='expired' AND (NEW.expired_at IS NULL OR NEW.redeemed_at IS NOT NULL OR NEW.revoked_at IS NOT NULL
        OR OLD.expires_at IS NULL OR NEW.expired_at<OLD.expires_at) THEN
        RAISE EXCEPTION 'invalid expired entitlement state';
    END IF;
    IF NEW.state='revoked' AND (NEW.revoked_at IS NULL OR NEW.redeemed_at IS NOT NULL OR NEW.expired_at IS NOT NULL) THEN
        RAISE EXCEPTION 'invalid revoked entitlement state';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION append_finance_application_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finance_rule_application_events(
        id,tenant_id,application_id,event_type,actor_id,reason,before_state,after_state,created_at
    ) VALUES(
        md5(random()::text || clock_timestamp()::text),NEW.tenant_id,NEW.id,'applied',
        NEW.actor_id,NEW.reason,'{}'::jsonb,to_jsonb(NEW),NEW.applied_at
    );
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION append_finance_entitlement_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_name text;
    previous_state text;
    previous jsonb;
BEGIN
    IF TG_OP='INSERT' THEN
        event_name:='issued';
        previous_state:=NULL;
        previous:='{}'::jsonb;
    ELSE
        event_name:=NEW.state;
        previous_state:=OLD.state;
        previous:=to_jsonb(OLD);
    END IF;
    INSERT INTO finance_entitlement_events(
        id,tenant_id,entitlement_id,event_type,actor_id,reason,from_state,to_state,
        before_state,after_state,created_at
    ) VALUES(
        md5(random()::text || clock_timestamp()::text),NEW.tenant_id,NEW.id,event_name,
        NEW.last_actor_id,NEW.last_reason,previous_state,NEW.state,previous,to_jsonb(NEW),NEW.updated_at
    );
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION append_finance_reversal_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finance_rule_application_reversal_events(
        id,tenant_id,reversal_id,event_type,actor_id,reason,before_state,after_state,created_at
    ) VALUES(
        md5(random()::text || clock_timestamp()::text),NEW.tenant_id,NEW.id,'reversed',
        NEW.actor_id,NEW.reason,'{}'::jsonb,to_jsonb(NEW),NEW.created_at
    );
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS finance_rule_applications_audit ON finance_rule_applications;
CREATE TRIGGER finance_rule_applications_audit AFTER INSERT ON finance_rule_applications
FOR EACH ROW EXECUTE FUNCTION append_finance_application_event();
DROP TRIGGER IF EXISTS finance_entitlements_guard ON finance_entitlements;
CREATE TRIGGER finance_entitlements_guard BEFORE UPDATE OR DELETE ON finance_entitlements
FOR EACH ROW EXECUTE FUNCTION guard_finance_entitlement_transition();
DROP TRIGGER IF EXISTS finance_entitlements_audit ON finance_entitlements;
CREATE TRIGGER finance_entitlements_audit AFTER INSERT OR UPDATE ON finance_entitlements
FOR EACH ROW EXECUTE FUNCTION append_finance_entitlement_event();
DROP TRIGGER IF EXISTS finance_rule_application_reversals_audit ON finance_rule_application_reversals;
CREATE TRIGGER finance_rule_application_reversals_audit AFTER INSERT ON finance_rule_application_reversals
FOR EACH ROW EXECUTE FUNCTION append_finance_reversal_event();

DROP TRIGGER IF EXISTS finance_rule_applications_immutable ON finance_rule_applications;
CREATE TRIGGER finance_rule_applications_immutable BEFORE UPDATE OR DELETE ON finance_rule_applications
FOR EACH ROW EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_rule_application_events_immutable ON finance_rule_application_events;
CREATE TRIGGER finance_rule_application_events_immutable BEFORE UPDATE OR DELETE ON finance_rule_application_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_entitlement_events_immutable ON finance_entitlement_events;
CREATE TRIGGER finance_entitlement_events_immutable BEFORE UPDATE OR DELETE ON finance_entitlement_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_rule_application_reversals_immutable ON finance_rule_application_reversals;
CREATE TRIGGER finance_rule_application_reversals_immutable BEFORE UPDATE OR DELETE ON finance_rule_application_reversals
FOR EACH ROW EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_rule_application_reversal_events_immutable ON finance_rule_application_reversal_events;
CREATE TRIGGER finance_rule_application_reversal_events_immutable BEFORE UPDATE OR DELETE ON finance_rule_application_reversal_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_application_mutation();

DROP TRIGGER IF EXISTS finance_rule_applications_no_truncate ON finance_rule_applications;
CREATE TRIGGER finance_rule_applications_no_truncate BEFORE TRUNCATE ON finance_rule_applications
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_rule_application_events_no_truncate ON finance_rule_application_events;
CREATE TRIGGER finance_rule_application_events_no_truncate BEFORE TRUNCATE ON finance_rule_application_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_entitlements_no_truncate ON finance_entitlements;
CREATE TRIGGER finance_entitlements_no_truncate BEFORE TRUNCATE ON finance_entitlements
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_entitlement_events_no_truncate ON finance_entitlement_events;
CREATE TRIGGER finance_entitlement_events_no_truncate BEFORE TRUNCATE ON finance_entitlement_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_rule_application_reversals_no_truncate ON finance_rule_application_reversals;
CREATE TRIGGER finance_rule_application_reversals_no_truncate BEFORE TRUNCATE ON finance_rule_application_reversals
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_application_mutation();
DROP TRIGGER IF EXISTS finance_rule_application_reversal_events_no_truncate ON finance_rule_application_reversal_events;
CREATE TRIGGER finance_rule_application_reversal_events_no_truncate BEFORE TRUNCATE ON finance_rule_application_reversal_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_application_mutation();
