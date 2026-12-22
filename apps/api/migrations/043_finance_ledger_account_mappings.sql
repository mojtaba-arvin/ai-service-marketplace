-- FIN-010: explicit tenant-scoped cash ledger mappings. No default accounts.
ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read',
        'finance:rules:read','finance:rules:author','finance:rules:approve',
        'finance:rules:publish','finance:rules:retire','finance:accounts:manage'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read',
        'finance:rules:read','finance:rules:author','finance:rules:approve',
        'finance:rules:publish','finance:rules:retire','finance:accounts:manage'
    ));

CREATE TABLE IF NOT EXISTS finance_ledger_account_mappings (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_id text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    kind text NOT NULL CHECK (kind IN ('commission','reward','penalty','coupon','credit')),
    value_class text NOT NULL CHECK (value_class='cash'),
    debit_account_code text NOT NULL,
    credit_account_code text NOT NULL,
    status text NOT NULL CHECK (status IN ('active','disabled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT CHECK (length(btrim(created_by)) BETWEEN 1 AND 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    disabled_at timestamptz,
    disabled_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    disable_reason text,
    UNIQUE (id,tenant_id),
    FOREIGN KEY (debit_account_code,currency)
        REFERENCES ledger_accounts(account_code,currency) ON DELETE RESTRICT,
    FOREIGN KEY (credit_account_code,currency)
        REFERENCES ledger_accounts(account_code,currency) ON DELETE RESTRICT,
    CHECK (debit_account_code<>credit_account_code),
    CHECK (
        (status='active' AND disabled_at IS NULL AND disabled_by IS NULL AND disable_reason IS NULL)
        OR
        (status='disabled' AND disabled_at IS NOT NULL
            AND length(btrim(COALESCE(disabled_by,''))) BETWEEN 1 AND 200
            AND length(btrim(COALESCE(disable_reason,''))) BETWEEN 1 AND 500)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS finance_ledger_account_mapping_one_active_key_idx
    ON finance_ledger_account_mappings(tenant_id,market_id,currency,kind,value_class)
    WHERE status='active';
CREATE INDEX IF NOT EXISTS finance_ledger_account_mapping_resolve_idx
    ON finance_ledger_account_mappings(tenant_id,market_id,currency,kind,value_class,status);

CREATE TABLE IF NOT EXISTS finance_ledger_account_mapping_events (
    id text PRIMARY KEY,
    mapping_id text NOT NULL,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT CHECK (length(btrim(actor_identity_id)) BETWEEN 1 AND 200),
    event_type text NOT NULL CHECK (event_type IN ('created','disabled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(mapping_id,event_type),
    FOREIGN KEY (mapping_id,tenant_id)
        REFERENCES finance_ledger_account_mappings(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_ledger_account_mapping_events_tenant_idx
    ON finance_ledger_account_mapping_events(tenant_id,mapping_id,created_at,id);

-- Audit evidence is emitted by the database in the same transaction as the
-- mapping mutation; callers cannot create or disable a mapping without evidence.
CREATE OR REPLACE FUNCTION append_finance_ledger_account_mapping_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_id text := gen_random_uuid()::text;
    actor_id text;
    event_kind text;
    event_reason text;
    before_snapshot jsonb;
    after_snapshot jsonb;
BEGIN
    IF TG_OP='INSERT' THEN
        actor_id := NEW.created_by;
        event_kind := 'created';
        event_reason := NEW.reason;
        before_snapshot := '{}'::jsonb;
        after_snapshot := to_jsonb(NEW);
    ELSE
        actor_id := NEW.disabled_by;
        event_kind := 'disabled';
        event_reason := NEW.disable_reason;
        before_snapshot := to_jsonb(OLD);
        after_snapshot := to_jsonb(NEW);
    END IF;
    INSERT INTO finance_ledger_account_mapping_events
        (id,mapping_id,tenant_id,actor_identity_id,event_type,reason,before_state,after_state)
    VALUES(event_id,NEW.id,NEW.tenant_id,actor_id,event_kind,event_reason,before_snapshot,after_snapshot);
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_ledger_account_mapping_audit ON finance_ledger_account_mappings;
CREATE TRIGGER finance_ledger_account_mapping_audit
AFTER INSERT OR UPDATE ON finance_ledger_account_mappings
FOR EACH ROW EXECUTE FUNCTION append_finance_ledger_account_mapping_event();

CREATE OR REPLACE FUNCTION validate_finance_ledger_account_mapping() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    market_currency char(3);
    debit_currency char(3);
    debit_normal_balance text;
    debit_enabled boolean;
    credit_currency char(3);
    credit_normal_balance text;
    credit_enabled boolean;
BEGIN
    SELECT currency INTO market_currency FROM markets WHERE code=NEW.market_id FOR SHARE;
    IF NOT FOUND OR market_currency<>NEW.currency THEN
        RAISE EXCEPTION 'finance ledger mapping market currency mismatch';
    END IF;
    SELECT currency,normal_balance,enabled
      INTO debit_currency,debit_normal_balance,debit_enabled
      FROM ledger_accounts WHERE account_code=NEW.debit_account_code AND currency=NEW.currency FOR SHARE;
    IF NOT FOUND OR NOT debit_enabled OR debit_currency<>NEW.currency OR debit_normal_balance<>'debit' THEN
        RAISE EXCEPTION 'finance ledger debit account is missing, disabled or has the wrong currency/normal balance';
    END IF;
    SELECT currency,normal_balance,enabled
      INTO credit_currency,credit_normal_balance,credit_enabled
      FROM ledger_accounts WHERE account_code=NEW.credit_account_code AND currency=NEW.currency FOR SHARE;
    IF NOT FOUND OR NOT credit_enabled OR credit_currency<>NEW.currency OR credit_normal_balance<>'credit' THEN
        RAISE EXCEPTION 'finance ledger credit account is missing, disabled or has the wrong currency/normal balance';
    END IF;
    IF NEW.debit_account_code=NEW.credit_account_code THEN
        RAISE EXCEPTION 'finance ledger debit and credit accounts must differ';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_ledger_account_mapping_source_guard ON finance_ledger_account_mappings;
CREATE TRIGGER finance_ledger_account_mapping_source_guard
BEFORE INSERT ON finance_ledger_account_mappings
FOR EACH ROW EXECUTE FUNCTION validate_finance_ledger_account_mapping();

CREATE OR REPLACE FUNCTION guard_finance_ledger_account_mapping_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'finance ledger mappings are immutable; disable and create a replacement';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.market_id IS DISTINCT FROM NEW.market_id
       OR OLD.currency IS DISTINCT FROM NEW.currency
       OR OLD.kind IS DISTINCT FROM NEW.kind
       OR OLD.value_class IS DISTINCT FROM NEW.value_class
       OR OLD.debit_account_code IS DISTINCT FROM NEW.debit_account_code
       OR OLD.credit_account_code IS DISTINCT FROM NEW.credit_account_code
       OR OLD.reason IS DISTINCT FROM NEW.reason
       OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'finance ledger mapping definition is immutable';
    END IF;
    IF OLD.status<>'active' OR NEW.status<>'disabled'
       OR NEW.disabled_at IS NULL OR length(btrim(COALESCE(NEW.disabled_by,'')))=0
       OR length(btrim(COALESCE(NEW.disable_reason,'')))=0 THEN
        RAISE EXCEPTION 'finance ledger mapping may only be disabled once';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_ledger_account_mapping_immutable ON finance_ledger_account_mappings;
CREATE TRIGGER finance_ledger_account_mapping_immutable
BEFORE UPDATE OR DELETE ON finance_ledger_account_mappings
FOR EACH ROW EXECUTE FUNCTION guard_finance_ledger_account_mapping_mutation();

CREATE OR REPLACE FUNCTION reject_finance_ledger_mapping_event_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance ledger mapping events are append-only';
END $$;

CREATE OR REPLACE FUNCTION reject_finance_ledger_mapping_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance ledger mapping history cannot be truncated';
END $$;
DROP TRIGGER IF EXISTS finance_ledger_account_mapping_events_immutable ON finance_ledger_account_mapping_events;
CREATE TRIGGER finance_ledger_account_mapping_events_immutable
BEFORE UPDATE OR DELETE ON finance_ledger_account_mapping_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_ledger_mapping_event_mutation();
DROP TRIGGER IF EXISTS finance_ledger_account_mapping_events_no_truncate ON finance_ledger_account_mapping_events;
CREATE TRIGGER finance_ledger_account_mapping_events_no_truncate
BEFORE TRUNCATE ON finance_ledger_account_mapping_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_ledger_mapping_truncate();
DROP TRIGGER IF EXISTS finance_ledger_account_mappings_no_truncate ON finance_ledger_account_mappings;
CREATE TRIGGER finance_ledger_account_mappings_no_truncate
BEFORE TRUNCATE ON finance_ledger_account_mappings
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_ledger_mapping_truncate();
