BEGIN;

-- Add a dedicated, explicit inverse mapping for chargeback terminal outcomes.
-- No account defaults or existing mapping rows are backfilled.

DO $$
DECLARE
    constraint_row record;
BEGIN
    FOR constraint_row IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid='finance_case_settlement_mappings'::regclass
          AND contype='c'
          AND pg_get_constraintdef(oid) LIKE '%payout_reversal%'
    LOOP
        EXECUTE format(
            'ALTER TABLE finance_case_settlement_mappings DROP CONSTRAINT %I',
            constraint_row.conname
        );
    END LOOP;
END $$;

ALTER TABLE finance_case_settlement_mappings
    DROP CONSTRAINT IF EXISTS finance_case_settlement_mappings_credit_account_role_check;

ALTER TABLE finance_case_settlement_mappings
    ADD CONSTRAINT finance_case_settlement_mappings_case_type_check
    CHECK (case_type IN (
        'payout','refund','chargeback','payout_reversal','chargeback_terminal_reversal'
    ));

ALTER TABLE finance_case_settlement_mappings
    ADD CONSTRAINT finance_case_settlement_mappings_credit_account_role_check
    CHECK (credit_account_role IN (
        'professional_payable_liability','cash_processor_clearing_asset','chargeback_expense'
    ));

ALTER TABLE finance_case_settlement_mappings
    ADD CONSTRAINT finance_case_settlement_mappings_case_type_roles_check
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
        OR
        (case_type='chargeback_terminal_reversal' AND reverses_mapping_id IS NOT NULL
            AND debit_account_role='cash_processor_clearing_asset'
            AND credit_account_role='chargeback_expense')
    );

DROP INDEX IF EXISTS finance_case_settlement_mapping_one_active_key_idx;
CREATE UNIQUE INDEX finance_case_settlement_mapping_one_active_key_idx
    ON finance_case_settlement_mappings(tenant_id,market_id,currency,case_type)
    WHERE status='active'
      AND case_type NOT IN ('payout_reversal','chargeback_terminal_reversal');

DROP INDEX IF EXISTS finance_case_settlement_mapping_one_active_reversal_idx;
CREATE UNIQUE INDEX finance_case_settlement_mapping_one_active_reversal_idx
    ON finance_case_settlement_mappings(tenant_id,market_id,currency,case_type,reverses_mapping_id)
    WHERE status='active'
      AND case_type IN ('payout_reversal','chargeback_terminal_reversal');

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
        WHEN 'chargeback_terminal_reversal' THEN
            expected_debit_normal := 'debit';
            expected_credit_normal := 'debit';
        ELSE
            RAISE EXCEPTION 'unsupported finance case settlement type';
    END CASE;

    IF debit_normal_balance<>expected_debit_normal OR credit_normal_balance<>expected_credit_normal THEN
        RAISE EXCEPTION 'finance case settlement account normal-balance role mismatch';
    END IF;

    IF NEW.case_type IN ('payout_reversal','chargeback_terminal_reversal') THEN
        SELECT * INTO original
          FROM finance_case_settlement_mappings
         WHERE id=NEW.reverses_mapping_id AND tenant_id=NEW.tenant_id
         FOR SHARE;
        IF NOT FOUND
           OR original.market_id<>NEW.market_id
           OR original.currency<>NEW.currency
           OR NEW.debit_account_id<>original.credit_account_id
           OR NEW.credit_account_id<>original.debit_account_id
           OR NEW.debit_account_role<>original.credit_account_role
           OR NEW.credit_account_role<>original.debit_account_role
           OR (NEW.case_type='payout_reversal' AND original.case_type<>'payout')
           OR (NEW.case_type='chargeback_terminal_reversal' AND original.case_type<>'chargeback') THEN
            RAISE EXCEPTION 'finance case reversal mapping must exactly invert its same-tenant original mapping';
        END IF;
    ELSIF NEW.reverses_mapping_id IS NOT NULL THEN
        RAISE EXCEPTION 'only finance case reversal mappings may reference an original mapping';
    END IF;

    RETURN NEW;
END $$;

COMMIT;
