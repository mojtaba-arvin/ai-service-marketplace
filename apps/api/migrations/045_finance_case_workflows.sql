-- FIN-006: durable payout/refund/chargeback case evidence.
-- Cases reference only the canonical immutable order-payment attribution from 042.
CREATE TABLE IF NOT EXISTS finance_cases (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    case_type text NOT NULL CHECK (case_type IN ('payout','refund','chargeback','payout_reversal')),
    order_id text NOT NULL,
    source_payment_operation_id text NOT NULL,
    source_attribution_id text NOT NULL,
    source_journal_id text NOT NULL,
    provider_code text NOT NULL CHECK (length(btrim(provider_code)) BETWEEN 2 AND 41),
    provider_idempotency_key text NOT NULL CHECK (length(btrim(provider_idempotency_key)) BETWEEN 1 AND 200),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    status text NOT NULL DEFAULT 'requested'
        CHECK (status IN ('requested','accepted','provider_confirmed','failed','reconciled')),
    provider_outcome text NOT NULL DEFAULT 'pending'
        CHECK (provider_outcome IN ('pending','unknown','confirmed','failed')),
    requested_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    accepted_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    acceptance_reason text NOT NULL DEFAULT '',
    request_reason text NOT NULL CHECK (length(btrim(request_reason)) BETWEEN 1 AND 500),
    failure_code text NOT NULL DEFAULT '',
    reversal_of_case_id text,
    reconciled_journal_id text REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id,tenant_id),
    UNIQUE (provider_code,provider_idempotency_key),
    FOREIGN KEY (order_id,tenant_id) REFERENCES orders(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (source_attribution_id,tenant_id,order_id,source_payment_operation_id,source_journal_id)
        REFERENCES payment_order_attributions(id,tenant_id,order_id,operation_id,journal_id) ON DELETE RESTRICT,
    FOREIGN KEY (reversal_of_case_id,tenant_id) REFERENCES finance_cases(id,tenant_id) ON DELETE RESTRICT,
    CHECK ((case_type='payout_reversal') = (reversal_of_case_id IS NOT NULL)),
    CHECK ((status='reconciled') = (reconciled_journal_id IS NOT NULL)),
    CHECK ((status='requested') = (accepted_by_identity_id IS NULL)),
    CHECK ((accepted_by_identity_id IS NULL) = (acceptance_reason='')),
    CHECK ((status='failed') = (failure_code <> '')),
    CHECK (
        (status='requested' AND provider_outcome='pending')
        OR (status='accepted' AND provider_outcome IN ('pending','unknown'))
        OR (status='provider_confirmed' AND provider_outcome='confirmed')
        OR (status='failed' AND provider_outcome='failed')
        OR (status='reconciled' AND provider_outcome='confirmed')
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS finance_cases_one_payout_reversal_idx
    ON finance_cases(tenant_id,reversal_of_case_id)
    WHERE case_type='payout_reversal';
CREATE INDEX IF NOT EXISTS finance_cases_tenant_status_created_idx
    ON finance_cases(tenant_id,status,created_at DESC,id);
CREATE INDEX IF NOT EXISTS finance_cases_tenant_order_idx
    ON finance_cases(tenant_id,order_id,created_at DESC,id);

-- Enforce source amount/currency and payout-reversal provenance at the database
-- boundary as well as in Store methods.
CREATE OR REPLACE FUNCTION validate_finance_case_source() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    source_amount bigint;
    source_currency char(3);
    source_operation_type text;
    source_operation_status text;
    original_type text;
    original_status text;
    original_order_id text;
    original_operation_id text;
    original_journal_id text;
    original_amount bigint;
BEGIN
    SELECT a.amount_minor,a.currency,p.operation_type,p.status
      INTO source_amount,source_currency,source_operation_type,source_operation_status
      FROM payment_order_attributions a
      JOIN payment_operations p ON p.id=a.operation_id
      WHERE a.id=NEW.source_attribution_id
        AND a.tenant_id=NEW.tenant_id
        AND a.order_id=NEW.order_id
        AND a.operation_id=NEW.source_payment_operation_id
        AND a.journal_id=NEW.source_journal_id
      FOR SHARE OF a,p;
    IF NOT FOUND OR source_operation_type<>'capture' OR source_operation_status<>'succeeded'
       OR NEW.amount_minor>source_amount OR NEW.currency<>source_currency THEN
        RAISE EXCEPTION 'finance case must fit the exact successful capture attribution';
    END IF;

    IF NEW.case_type='payout_reversal' THEN
        SELECT case_type,status,order_id,source_payment_operation_id,source_journal_id,amount_minor
          INTO original_type,original_status,original_order_id,original_operation_id,original_journal_id,original_amount
          FROM finance_cases
          WHERE id=NEW.reversal_of_case_id AND tenant_id=NEW.tenant_id
          FOR SHARE;
        IF NOT FOUND OR original_type<>'payout' OR original_status<>'reconciled'
           OR original_order_id<>NEW.order_id
           OR original_operation_id<>NEW.source_payment_operation_id
           OR original_journal_id<>NEW.source_journal_id
           OR original_amount<>NEW.amount_minor THEN
            RAISE EXCEPTION 'payout reversal must reference the matching reconciled payout';
        END IF;
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_cases_source_guard ON finance_cases;
CREATE TRIGGER finance_cases_source_guard
BEFORE INSERT ON finance_cases
FOR EACH ROW EXECUTE FUNCTION validate_finance_case_source();

CREATE TABLE IF NOT EXISTS finance_case_events (
    id text PRIMARY KEY,
    case_id text NOT NULL,
    tenant_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type IN (
        'requested','accepted','provider_unknown','provider_confirmed','failed','reconciled'
    )),
    from_status text,
    to_status text NOT NULL,
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    details jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (case_id,tenant_id) REFERENCES finance_cases(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_case_events_tenant_case_created_idx
    ON finance_case_events(tenant_id,case_id,created_at,id);

CREATE TABLE IF NOT EXISTS finance_case_webhook_receipts (
    id text PRIMARY KEY,
    provider_code text NOT NULL CHECK (length(btrim(provider_code)) BETWEEN 2 AND 41),
    event_id text NOT NULL CHECK (length(btrim(event_id)) BETWEEN 1 AND 200),
    case_id text NOT NULL,
    tenant_id text NOT NULL,
    payload_hash bytea NOT NULL CHECK (octet_length(payload_hash)=32),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider_code,event_id),
    FOREIGN KEY (case_id,tenant_id) REFERENCES finance_cases(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_case_webhook_receipts_case_idx
    ON finance_case_webhook_receipts(tenant_id,case_id,created_at,id);

CREATE TABLE IF NOT EXISTS finance_case_reconciliation_checks (
    id text PRIMARY KEY,
    case_id text NOT NULL,
    tenant_id text NOT NULL,
    journal_id text REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    outcome text NOT NULL CHECK (outcome IN (
        'missing_journal','amount_mismatch','currency_mismatch','reversal_mismatch','matched'
    )),
    expected_amount_minor bigint NOT NULL CHECK (expected_amount_minor > 0),
    expected_currency char(3) NOT NULL CHECK (expected_currency ~ '^[A-Z]{3}$'),
    actual_debit_minor bigint NOT NULL CHECK (actual_debit_minor >= 0),
    actual_credit_minor bigint NOT NULL CHECK (actual_credit_minor >= 0),
    actual_currency char(3),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (case_id,tenant_id) REFERENCES finance_cases(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_case_reconciliation_checks_tenant_case_idx
    ON finance_case_reconciliation_checks(tenant_id,case_id,created_at,id);

CREATE TABLE IF NOT EXISTS finance_case_ledger_links (
    id text PRIMARY KEY,
    case_id text NOT NULL,
    tenant_id text NOT NULL,
    journal_id text NOT NULL REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (case_id,journal_id),
    FOREIGN KEY (case_id,tenant_id) REFERENCES finance_cases(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_case_ledger_links_tenant_case_idx
    ON finance_case_ledger_links(tenant_id,case_id,created_at,id);

-- A case can only link a balanced exact-amount journal. Ordinary cases cannot
-- claim a compensating journal; payout reversals must reverse their payout.
CREATE OR REPLACE FUNCTION validate_finance_case_ledger_link() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    case_type_value text;
    case_status text;
    case_amount bigint;
    case_currency char(3);
    reversal_case_id text;
    journal_reversal_id text;
    journal_currency char(3);
    original_journal_id text;
    debit_total bigint;
    credit_total bigint;
BEGIN
    SELECT case_type,status,amount_minor,currency,reversal_of_case_id
      INTO case_type_value,case_status,case_amount,case_currency,reversal_case_id
      FROM finance_cases
      WHERE id=NEW.case_id AND tenant_id=NEW.tenant_id
      FOR SHARE;
    IF NOT FOUND OR case_status<>'provider_confirmed'
       OR NEW.amount_minor<>case_amount OR NEW.currency<>case_currency THEN
        RAISE EXCEPTION 'finance case ledger link must match a provider-confirmed case';
    END IF;

    SELECT reversal_of_id,currency INTO journal_reversal_id,journal_currency
      FROM ledger_journals WHERE id=NEW.journal_id FOR SHARE;
    IF NOT FOUND OR journal_currency<>case_currency THEN
        RAISE EXCEPTION 'finance case ledger journal currency mismatch';
    END IF;
    SELECT COALESCE(SUM(amount_minor) FILTER(WHERE side='debit'),0)::bigint,
           COALESCE(SUM(amount_minor) FILTER(WHERE side='credit'),0)::bigint
      INTO debit_total,credit_total
      FROM ledger_entries WHERE journal_id=NEW.journal_id;
    IF debit_total<>case_amount OR credit_total<>case_amount THEN
        RAISE EXCEPTION 'finance case ledger journal must balance to the exact case amount';
    END IF;

    IF case_type_value='payout_reversal' THEN
        SELECT reconciled_journal_id INTO original_journal_id
          FROM finance_cases
          WHERE id=reversal_case_id AND tenant_id=NEW.tenant_id
            AND case_type='payout' AND status='reconciled'
          FOR SHARE;
        IF NOT FOUND OR journal_reversal_id IS DISTINCT FROM original_journal_id THEN
            RAISE EXCEPTION 'payout reversal ledger link must reverse the reconciled payout journal';
        END IF;
    ELSIF journal_reversal_id IS NOT NULL THEN
        RAISE EXCEPTION 'ordinary finance cases cannot link a compensating journal';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_case_ledger_link_guard ON finance_case_ledger_links;
CREATE TRIGGER finance_case_ledger_link_guard
BEFORE INSERT ON finance_case_ledger_links
FOR EACH ROW EXECUTE FUNCTION validate_finance_case_ledger_link();

-- Only the documented one-way workflow transitions may update a case row.
CREATE OR REPLACE FUNCTION guard_finance_case_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'finance cases cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.case_type IS DISTINCT FROM OLD.case_type
       OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.source_payment_operation_id IS DISTINCT FROM OLD.source_payment_operation_id
       OR NEW.source_attribution_id IS DISTINCT FROM OLD.source_attribution_id
       OR NEW.source_journal_id IS DISTINCT FROM OLD.source_journal_id
       OR NEW.provider_code IS DISTINCT FROM OLD.provider_code
       OR NEW.provider_idempotency_key IS DISTINCT FROM OLD.provider_idempotency_key
       OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
       OR NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.requested_by_identity_id IS DISTINCT FROM OLD.requested_by_identity_id
       OR NEW.request_reason IS DISTINCT FROM OLD.request_reason
       OR NEW.reversal_of_case_id IS DISTINCT FROM OLD.reversal_of_case_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'finance case source and request fields are immutable';
    END IF;

    IF OLD.status='requested' AND NEW.status='accepted'
       AND OLD.provider_outcome='pending' AND NEW.provider_outcome='pending'
       AND OLD.accepted_by_identity_id IS NULL AND NEW.accepted_by_identity_id IS NOT NULL
       AND OLD.acceptance_reason='' AND NEW.acceptance_reason<>''
       AND OLD.failure_code='' AND NEW.failure_code=''
       AND OLD.reconciled_journal_id IS NULL AND NEW.reconciled_journal_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='accepted' AND NEW.status='accepted'
       AND OLD.provider_outcome='pending' AND NEW.provider_outcome='unknown'
       AND NEW.accepted_by_identity_id IS NOT DISTINCT FROM OLD.accepted_by_identity_id
       AND NEW.acceptance_reason IS NOT DISTINCT FROM OLD.acceptance_reason
       AND NEW.failure_code='' AND NEW.reconciled_journal_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='accepted' AND NEW.status='provider_confirmed'
       AND OLD.provider_outcome IN ('pending','unknown') AND NEW.provider_outcome='confirmed'
       AND NEW.accepted_by_identity_id IS NOT DISTINCT FROM OLD.accepted_by_identity_id
       AND NEW.acceptance_reason IS NOT DISTINCT FROM OLD.acceptance_reason
       AND NEW.failure_code='' AND NEW.reconciled_journal_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='accepted' AND NEW.status='failed'
       AND OLD.provider_outcome IN ('pending','unknown') AND NEW.provider_outcome='failed'
       AND NEW.accepted_by_identity_id IS NOT DISTINCT FROM OLD.accepted_by_identity_id
       AND NEW.acceptance_reason IS NOT DISTINCT FROM OLD.acceptance_reason
       AND NEW.failure_code<>'' AND NEW.reconciled_journal_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='provider_confirmed' AND NEW.status='reconciled'
       AND OLD.provider_outcome='confirmed' AND NEW.provider_outcome='confirmed'
       AND NEW.accepted_by_identity_id IS NOT DISTINCT FROM OLD.accepted_by_identity_id
       AND NEW.acceptance_reason IS NOT DISTINCT FROM OLD.acceptance_reason
       AND NEW.failure_code='' AND OLD.reconciled_journal_id IS NULL
       AND NEW.reconciled_journal_id IS NOT NULL THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid finance case transition';
END $$;
DROP TRIGGER IF EXISTS finance_cases_transition_guard ON finance_cases;
CREATE TRIGGER finance_cases_transition_guard
BEFORE UPDATE OR DELETE ON finance_cases
FOR EACH ROW EXECUTE FUNCTION guard_finance_case_transition();

CREATE OR REPLACE FUNCTION reject_finance_case_evidence_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance case evidence is append-only';
END $$;
DROP TRIGGER IF EXISTS finance_case_events_immutable ON finance_case_events;
CREATE TRIGGER finance_case_events_immutable BEFORE UPDATE OR DELETE ON finance_case_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_webhook_receipts_immutable ON finance_case_webhook_receipts;
CREATE TRIGGER finance_case_webhook_receipts_immutable BEFORE UPDATE OR DELETE ON finance_case_webhook_receipts
FOR EACH ROW EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_reconciliation_checks_immutable ON finance_case_reconciliation_checks;
CREATE TRIGGER finance_case_reconciliation_checks_immutable BEFORE UPDATE OR DELETE ON finance_case_reconciliation_checks
FOR EACH ROW EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_ledger_links_immutable ON finance_case_ledger_links;
CREATE TRIGGER finance_case_ledger_links_immutable BEFORE UPDATE OR DELETE ON finance_case_ledger_links
FOR EACH ROW EXECUTE FUNCTION reject_finance_case_evidence_mutation();

DROP TRIGGER IF EXISTS finance_cases_no_truncate ON finance_cases;
CREATE TRIGGER finance_cases_no_truncate BEFORE TRUNCATE ON finance_cases
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_events_no_truncate ON finance_case_events;
CREATE TRIGGER finance_case_events_no_truncate BEFORE TRUNCATE ON finance_case_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_webhook_receipts_no_truncate ON finance_case_webhook_receipts;
CREATE TRIGGER finance_case_webhook_receipts_no_truncate BEFORE TRUNCATE ON finance_case_webhook_receipts
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_reconciliation_checks_no_truncate ON finance_case_reconciliation_checks;
CREATE TRIGGER finance_case_reconciliation_checks_no_truncate BEFORE TRUNCATE ON finance_case_reconciliation_checks
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_evidence_mutation();
DROP TRIGGER IF EXISTS finance_case_ledger_links_no_truncate ON finance_case_ledger_links;
CREATE TRIGGER finance_case_ledger_links_no_truncate BEFORE TRUNCATE ON finance_case_ledger_links
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_case_evidence_mutation();

ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read',
        'finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire',
        'finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage'
    ));
ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read',
        'finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire',
        'finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage'
    ));
