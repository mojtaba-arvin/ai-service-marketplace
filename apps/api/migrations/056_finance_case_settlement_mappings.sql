-- FIN-006: explicit, tenant-scoped settlement account mappings.
-- This contract is separate from FIN-010 cash rule-effect mappings.
-- It configures journal reconciliation only; it does not submit or move money.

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
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'growth:content:author','growth:content:review','growth:content:publish',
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
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'growth:content:author','growth:content:review','growth:content:publish',
        'identity:membership:manage','b2b:integrations:credentials:manage'
    ));

CREATE TABLE IF NOT EXISTS finance_case_settlement_mappings (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_id text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    case_type text NOT NULL CHECK (case_type IN ('payout','refund','chargeback','payout_reversal')),
    debit_account_id text NOT NULL REFERENCES ledger_accounts(id) ON DELETE RESTRICT,
    credit_account_id text NOT NULL REFERENCES ledger_accounts(id) ON DELETE RESTRICT,
    debit_account_role text NOT NULL CHECK (debit_account_role IN (
        'professional_payable_liability','sales_returns_contra_revenue','refund_expense',
        'chargeback_expense','cash_processor_clearing_asset'
    )),
    credit_account_role text NOT NULL CHECK (credit_account_role IN (
        'professional_payable_liability','cash_processor_clearing_asset'
    )),
    reverses_mapping_id text,
    status text NOT NULL CHECK (status IN ('active','disabled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT
        CHECK (length(btrim(created_by)) BETWEEN 1 AND 200),
    created_at timestamptz NOT NULL DEFAULT now(),
    disabled_at timestamptz,
    disabled_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    disable_reason text,
    UNIQUE (id,tenant_id),
    FOREIGN KEY (reverses_mapping_id,tenant_id)
        REFERENCES finance_case_settlement_mappings(id,tenant_id) ON DELETE RESTRICT,
    CHECK (debit_account_id<>credit_account_id),
    CHECK (
        (case_type='payout' AND reverses_mapping_id IS NULL
            AND debit_account_role='professional_payable_liability'
            AND credit_account_role='cash_processor_clearing_asset')
        OR
        (case_type='refund' AND reverses_mapping_id IS NULL
            AND debit_account_role IN ('sales_returns_contra_revenue','refund_expense')
            AND credit_account_role='cash_processor_clearing_asset')
        OR
        (case_type='chargeback' AND reverses_mapping_id IS NULL
            AND debit_account_role='chargeback_expense'
            AND credit_account_role='cash_processor_clearing_asset')
        OR
        (case_type='payout_reversal' AND reverses_mapping_id IS NOT NULL
            AND debit_account_role='cash_processor_clearing_asset'
            AND credit_account_role='professional_payable_liability')
    ),
    CHECK (
        (status='active' AND disabled_at IS NULL AND disabled_by IS NULL AND disable_reason IS NULL)
        OR
        (status='disabled' AND disabled_at IS NOT NULL
            AND length(btrim(COALESCE(disabled_by,''))) BETWEEN 1 AND 200
            AND length(btrim(COALESCE(disable_reason,''))) BETWEEN 1 AND 500)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS finance_case_settlement_mapping_one_active_key_idx
    ON finance_case_settlement_mappings(tenant_id,market_id,currency,case_type)
    WHERE status='active' AND case_type<>'payout_reversal';
CREATE UNIQUE INDEX IF NOT EXISTS finance_case_settlement_mapping_one_active_reversal_idx
    ON finance_case_settlement_mappings(tenant_id,market_id,currency,case_type,reverses_mapping_id)
    WHERE status='active' AND case_type='payout_reversal';
CREATE INDEX IF NOT EXISTS finance_case_settlement_mapping_resolve_idx
    ON finance_case_settlement_mappings(tenant_id,market_id,currency,case_type,status);

CREATE TABLE IF NOT EXISTS finance_case_settlement_mapping_events (
    id text PRIMARY KEY,
    mapping_id text NOT NULL,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT
        CHECK (length(btrim(actor_identity_id)) BETWEEN 1 AND 200),
    event_type text NOT NULL CHECK (event_type IN ('created','disabled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(mapping_id,event_type),
    FOREIGN KEY (mapping_id,tenant_id)
        REFERENCES finance_case_settlement_mappings(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_case_settlement_mapping_events_tenant_idx
    ON finance_case_settlement_mapping_events(tenant_id,mapping_id,created_at,id);

ALTER TABLE finance_case_ledger_links
    ADD COLUMN IF NOT EXISTS settlement_mapping_id text;
ALTER TABLE finance_case_ledger_links
    DROP CONSTRAINT IF EXISTS finance_case_ledger_links_settlement_mapping_fk;
ALTER TABLE finance_case_ledger_links
    ADD CONSTRAINT finance_case_ledger_links_settlement_mapping_fk
    FOREIGN KEY (settlement_mapping_id,tenant_id)
    REFERENCES finance_case_settlement_mappings(id,tenant_id) ON DELETE RESTRICT;

ALTER TABLE finance_case_reconciliation_checks
    ADD COLUMN IF NOT EXISTS settlement_mapping_id text;
ALTER TABLE finance_case_reconciliation_checks
    ADD COLUMN IF NOT EXISTS requested_journal_id text NOT NULL DEFAULT '';
ALTER TABLE finance_case_reconciliation_checks
    ADD COLUMN IF NOT EXISTS expected_debit_account_id text NOT NULL DEFAULT '';
ALTER TABLE finance_case_reconciliation_checks
    ADD COLUMN IF NOT EXISTS expected_credit_account_id text NOT NULL DEFAULT '';
ALTER TABLE finance_case_reconciliation_checks
    ADD COLUMN IF NOT EXISTS actual_debit_account_code text NOT NULL DEFAULT '';
ALTER TABLE finance_case_reconciliation_checks
    ADD COLUMN IF NOT EXISTS actual_credit_account_code text NOT NULL DEFAULT '';
ALTER TABLE finance_case_reconciliation_checks
    DROP CONSTRAINT IF EXISTS finance_case_reconciliation_checks_settlement_mapping_fk;
ALTER TABLE finance_case_reconciliation_checks
    ADD CONSTRAINT finance_case_reconciliation_checks_settlement_mapping_fk
    FOREIGN KEY (settlement_mapping_id,tenant_id)
    REFERENCES finance_case_settlement_mappings(id,tenant_id) ON DELETE RESTRICT;
ALTER TABLE finance_case_reconciliation_checks
    DROP CONSTRAINT IF EXISTS finance_case_reconciliation_checks_outcome_check;
ALTER TABLE finance_case_reconciliation_checks
    ADD CONSTRAINT finance_case_reconciliation_checks_outcome_check CHECK (outcome IN (
        'missing_journal','amount_mismatch','currency_mismatch','reversal_mismatch','matched',
        'mapping_unavailable','account_mismatch','journal_line_mismatch'
    ));

CREATE OR REPLACE FUNCTION validate_finance_case_settlement_mapping()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    market_currency char(3);
    debit_currency char(3);
    debit_normal_balance text;
    debit_enabled boolean;
    credit_currency char(3);
    credit_normal_balance text;
    credit_enabled boolean;
    original finance_case_settlement_mappings%ROWTYPE;
    expected_debit_normal text;
    expected_credit_normal text;
BEGIN
    IF NEW.status<>'active' OR NEW.disabled_at IS NOT NULL
       OR NEW.disabled_by IS NOT NULL OR NEW.disable_reason IS NOT NULL THEN
        RAISE EXCEPTION 'finance case settlement mappings must be created active';
    END IF;
    SELECT currency INTO market_currency FROM markets WHERE code=NEW.market_id FOR SHARE;
    IF NOT FOUND OR market_currency<>NEW.currency THEN
        RAISE EXCEPTION 'finance case settlement mapping market currency mismatch';
    END IF;

    SELECT currency,normal_balance,enabled
      INTO debit_currency,debit_normal_balance,debit_enabled
      FROM ledger_accounts WHERE id=NEW.debit_account_id FOR SHARE;
    IF NOT FOUND OR debit_currency<>NEW.currency OR NOT debit_enabled THEN
        RAISE EXCEPTION 'finance case settlement debit account is missing, disabled or currency-mismatched';
    END IF;

    SELECT currency,normal_balance,enabled
      INTO credit_currency,credit_normal_balance,credit_enabled
      FROM ledger_accounts WHERE id=NEW.credit_account_id FOR SHARE;
    IF NOT FOUND OR credit_currency<>NEW.currency OR NOT credit_enabled THEN
        RAISE EXCEPTION 'finance case settlement credit account is missing, disabled or currency-mismatched';
    END IF;

    CASE NEW.case_type
        WHEN 'payout' THEN
            expected_debit_normal := 'credit';
            expected_credit_normal := 'debit';
        WHEN 'refund' THEN
            expected_debit_normal := 'debit';
            expected_credit_normal := 'debit';
        WHEN 'chargeback' THEN
            expected_debit_normal := 'debit';
            expected_credit_normal := 'debit';
        WHEN 'payout_reversal' THEN
            expected_debit_normal := 'debit';
            expected_credit_normal := 'credit';
        ELSE
            RAISE EXCEPTION 'unsupported finance case settlement type';
    END CASE;

    IF debit_normal_balance<>expected_debit_normal OR credit_normal_balance<>expected_credit_normal THEN
        RAISE EXCEPTION 'finance case settlement account normal-balance role mismatch';
    END IF;

    IF NEW.case_type='payout_reversal' THEN
        SELECT * INTO original
          FROM finance_case_settlement_mappings
         WHERE id=NEW.reverses_mapping_id AND tenant_id=NEW.tenant_id
         FOR SHARE;
        IF NOT FOUND OR original.case_type<>'payout'
           OR original.market_id<>NEW.market_id OR original.currency<>NEW.currency
           OR NEW.debit_account_id<>original.credit_account_id
           OR NEW.credit_account_id<>original.debit_account_id
           OR NEW.debit_account_role<>original.credit_account_role
           OR NEW.credit_account_role<>original.debit_account_role THEN
            RAISE EXCEPTION 'payout reversal mapping must exactly invert its original payout mapping';
        END IF;
    ELSIF NEW.reverses_mapping_id IS NOT NULL THEN
        RAISE EXCEPTION 'only payout reversal mappings may reference an original mapping';
    END IF;

    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION guard_finance_case_settlement_mapping()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'finance case settlement mappings cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.market_id IS DISTINCT FROM NEW.market_id
       OR OLD.currency IS DISTINCT FROM NEW.currency
       OR OLD.case_type IS DISTINCT FROM NEW.case_type
       OR OLD.debit_account_id IS DISTINCT FROM NEW.debit_account_id
       OR OLD.credit_account_id IS DISTINCT FROM NEW.credit_account_id
       OR OLD.debit_account_role IS DISTINCT FROM NEW.debit_account_role
       OR OLD.credit_account_role IS DISTINCT FROM NEW.credit_account_role
       OR OLD.reverses_mapping_id IS DISTINCT FROM NEW.reverses_mapping_id
       OR OLD.reason IS DISTINCT FROM NEW.reason
       OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'finance case settlement mapping definition is immutable';
    END IF;
    IF OLD.status='disabled'
       OR NEW.status<>'disabled'
       OR NEW.disabled_at IS NULL
       OR NEW.disabled_at<OLD.created_at
       OR NEW.disabled_by IS NULL
       OR length(btrim(COALESCE(NEW.disable_reason,''))) NOT BETWEEN 1 AND 500
       OR OLD.disabled_at IS NOT NULL
       OR OLD.disabled_by IS NOT NULL
       OR OLD.disable_reason IS NOT NULL THEN
        RAISE EXCEPTION 'finance case settlement mapping permits only one-way disable';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION append_finance_case_settlement_mapping_event()
RETURNS trigger LANGUAGE plpgsql AS $$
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
    INSERT INTO finance_case_settlement_mapping_events
        (id,mapping_id,tenant_id,actor_identity_id,event_type,reason,before_state,after_state)
    VALUES(event_id,NEW.id,NEW.tenant_id,actor_id,event_kind,event_reason,before_snapshot,after_snapshot);
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION reject_finance_case_settlement_mapping_evidence_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance case settlement mapping evidence is append-only';
END $$;

DROP TRIGGER IF EXISTS finance_case_settlement_mapping_validate ON finance_case_settlement_mappings;
CREATE TRIGGER finance_case_settlement_mapping_validate
BEFORE INSERT ON finance_case_settlement_mappings
FOR EACH ROW EXECUTE FUNCTION validate_finance_case_settlement_mapping();
DROP TRIGGER IF EXISTS finance_case_settlement_mapping_guard ON finance_case_settlement_mappings;
CREATE TRIGGER finance_case_settlement_mapping_guard
BEFORE UPDATE OR DELETE ON finance_case_settlement_mappings
FOR EACH ROW EXECUTE FUNCTION guard_finance_case_settlement_mapping();
DROP TRIGGER IF EXISTS finance_case_settlement_mapping_audit ON finance_case_settlement_mappings;
CREATE TRIGGER finance_case_settlement_mapping_audit
AFTER INSERT OR UPDATE ON finance_case_settlement_mappings
FOR EACH ROW EXECUTE FUNCTION append_finance_case_settlement_mapping_event();
DROP TRIGGER IF EXISTS finance_case_settlement_mapping_no_truncate ON finance_case_settlement_mappings;
CREATE TRIGGER finance_case_settlement_mapping_no_truncate
BEFORE TRUNCATE ON finance_case_settlement_mappings
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_settlement_mapping_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_settlement_mapping_events_immutable ON finance_case_settlement_mapping_events;
CREATE TRIGGER finance_case_settlement_mapping_events_immutable
BEFORE UPDATE OR DELETE ON finance_case_settlement_mapping_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_case_settlement_mapping_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_settlement_mapping_events_no_truncate ON finance_case_settlement_mapping_events;
CREATE TRIGGER finance_case_settlement_mapping_events_no_truncate
BEFORE TRUNCATE ON finance_case_settlement_mapping_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_settlement_mapping_evidence_mutation();
