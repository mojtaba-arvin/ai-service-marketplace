BEGIN;

-- FIN-007 durable invoice/tax snapshots (coordinator allocation: #232 / migration 060).
-- Runs after B2B webhook persistence 059; preserve all existing operator actions.
-- Only explicitly approved adopter policy revisions may be referenced; no tax defaults.

CREATE TABLE IF NOT EXISTS finance_invoice_tax_rule_revisions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    jurisdiction_code text NOT NULL CHECK (length(btrim(jurisdiction_code)) BETWEEN 1 AND 80),
    tax_category text NOT NULL CHECK (length(btrim(tax_category)) BETWEEN 1 AND 120),
    component_code text NOT NULL CHECK (length(btrim(component_code)) BETWEEN 1 AND 120),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    version integer NOT NULL CHECK (version > 0),
    rate_numerator bigint NOT NULL CHECK (rate_numerator >= 0),
    rate_denominator bigint NOT NULL CHECK (rate_denominator > 0),
    rounding_mode text NOT NULL CHECK (rounding_mode IN ('half_up','half_even','down','up')),
    effective_from timestamptz NOT NULL,
    effective_until timestamptz,
    approved_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    approval_reference text NOT NULL CHECK (length(btrim(approval_reference)) BETWEEN 1 AND 500),
    approved_at timestamptz NOT NULL,
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,version),
    UNIQUE (id,tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,version),
    CHECK (effective_until IS NULL OR effective_until>effective_from),
    CHECK (approved_by<>created_by)
);
CREATE INDEX IF NOT EXISTS finance_invoice_tax_rule_resolve_idx
    ON finance_invoice_tax_rule_revisions
       (tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,effective_from DESC);

CREATE OR REPLACE FUNCTION guard_finance_invoice_tax_rule_overlap()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    lock_key text;
    market_currency char(3);
    latest_version integer;
BEGIN
    SELECT currency INTO market_currency FROM markets WHERE code=NEW.market_code FOR SHARE;
    IF NOT FOUND OR market_currency<>NEW.currency THEN
        RAISE EXCEPTION 'invoice tax rule market currency mismatch';
    END IF;
    lock_key := concat_ws('|',NEW.tenant_id,NEW.market_code,NEW.jurisdiction_code,
        NEW.tax_category,NEW.component_code,NEW.currency);
    PERFORM pg_advisory_xact_lock(hashtext(lock_key));
    SELECT COALESCE(MAX(version),0) INTO latest_version
    FROM finance_invoice_tax_rule_revisions
    WHERE tenant_id=NEW.tenant_id
      AND market_code=NEW.market_code
      AND jurisdiction_code=NEW.jurisdiction_code
      AND tax_category=NEW.tax_category
      AND component_code=NEW.component_code
      AND currency=NEW.currency;
    IF NEW.version<>latest_version+1 THEN
        RAISE EXCEPTION 'invoice tax rule revisions must be sequential';
    END IF;
    IF EXISTS (
        SELECT 1
        FROM finance_invoice_tax_rule_revisions r
        WHERE r.tenant_id=NEW.tenant_id
          AND r.market_code=NEW.market_code
          AND r.jurisdiction_code=NEW.jurisdiction_code
          AND r.tax_category=NEW.tax_category
          AND r.component_code=NEW.component_code
          AND r.currency=NEW.currency
          AND tstzrange(r.effective_from,r.effective_until,'[)')
              && tstzrange(NEW.effective_from,NEW.effective_until,'[)')
    ) THEN
        RAISE EXCEPTION 'overlapping approved invoice tax rule revisions are not allowed';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION reject_finance_invoice_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance invoice and tax snapshot records are append-only';
END $$;

DROP TRIGGER IF EXISTS finance_invoice_tax_rule_overlap ON finance_invoice_tax_rule_revisions;
CREATE TRIGGER finance_invoice_tax_rule_overlap
BEFORE INSERT ON finance_invoice_tax_rule_revisions
FOR EACH ROW EXECUTE FUNCTION guard_finance_invoice_tax_rule_overlap();
DROP TRIGGER IF EXISTS finance_invoice_tax_rules_immutable ON finance_invoice_tax_rule_revisions;
CREATE TRIGGER finance_invoice_tax_rules_immutable
BEFORE UPDATE OR DELETE ON finance_invoice_tax_rule_revisions
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoice_tax_rules_no_truncate ON finance_invoice_tax_rule_revisions;
CREATE TRIGGER finance_invoice_tax_rules_no_truncate
BEFORE TRUNCATE ON finance_invoice_tax_rule_revisions
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_mutation();

CREATE TABLE IF NOT EXISTS finance_invoices (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL,
    customer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    price_version_id text NOT NULL REFERENCES service_price_versions(id) ON DELETE RESTRICT,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    source_attribution_id text NOT NULL,
    source_payment_operation_id text NOT NULL,
    source_journal_id text NOT NULL,
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    version integer NOT NULL CHECK (version > 0),
    status text NOT NULL DEFAULT 'snapshot' CHECK (status='snapshot'),
    issuer_reference text NOT NULL CHECK (length(btrim(issuer_reference)) BETWEEN 1 AND 200),
    subtotal_minor bigint NOT NULL CHECK (subtotal_minor > 0),
    tax_total_minor bigint NOT NULL CHECK (tax_total_minor >= 0),
    total_minor bigint NOT NULL CHECK (total_minor > 0),
    ledger_semantics text NOT NULL CHECK (ledger_semantics='verified_order_capture_billable'),
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash)=32),
    correction_of_id text,
    correction_reason text NOT NULL DEFAULT '',
    financial_correction boolean NOT NULL DEFAULT false,
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    issued_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id,tenant_id),
    UNIQUE (tenant_id,order_id,version),
    UNIQUE (tenant_id,issuer_reference,idempotency_key),
    FOREIGN KEY (order_id,tenant_id) REFERENCES orders(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (source_attribution_id,tenant_id,order_id,source_payment_operation_id,source_journal_id)
        REFERENCES payment_order_attributions(id,tenant_id,order_id,operation_id,journal_id) ON DELETE RESTRICT,
    FOREIGN KEY (correction_of_id,tenant_id) REFERENCES finance_invoices(id,tenant_id) ON DELETE RESTRICT,
    CHECK (total_minor::numeric = subtotal_minor::numeric + tax_total_minor::numeric),
    CHECK (
        (correction_of_id IS NULL AND correction_reason='' AND financial_correction=false AND version=1)
        OR
        (correction_of_id IS NOT NULL AND correction_of_id<>id
            AND length(btrim(correction_reason)) BETWEEN 1 AND 500)
    ),
    CHECK (NOT financial_correction OR correction_of_id IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS finance_invoices_tenant_order_idx
    ON finance_invoices(tenant_id,order_id,version DESC);
CREATE INDEX IF NOT EXISTS finance_invoices_tenant_created_idx
    ON finance_invoices(tenant_id,created_at DESC,id);

CREATE OR REPLACE FUNCTION validate_finance_invoice_source()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    source_order orders%ROWTYPE;
    source_price service_price_versions%ROWTYPE;
    source_attribution payment_order_attributions%ROWTYPE;
    original_invoice finance_invoices%ROWTYPE;
BEGIN
    SELECT * INTO source_order
    FROM orders
    WHERE id=NEW.order_id AND tenant_id=NEW.tenant_id
    FOR SHARE;
    IF NOT FOUND OR source_order.tenant_id IS NULL
       OR source_order.customer_id<>NEW.customer_identity_id
       OR source_order.price_version_id IS DISTINCT FROM NEW.price_version_id
       OR source_order.amount_minor<>NEW.subtotal_minor
       OR source_order.currency<>NEW.currency
       OR source_order.country_code::text<>NEW.market_code THEN
        RAISE EXCEPTION 'invoice order, customer, price, amount, currency or market source mismatch';
    END IF;

    SELECT * INTO source_price
    FROM service_price_versions
    WHERE id=NEW.price_version_id
    FOR SHARE;
    IF NOT FOUND OR source_price.amount_minor<>NEW.subtotal_minor
       OR source_price.currency<>NEW.currency THEN
        RAISE EXCEPTION 'invoice must reference the exact immutable order price version';
    END IF;

    SELECT * INTO source_attribution
    FROM payment_order_attributions
    WHERE id=NEW.source_attribution_id
      AND tenant_id=NEW.tenant_id
      AND order_id=NEW.order_id
      AND operation_id=NEW.source_payment_operation_id
      AND journal_id=NEW.source_journal_id
    FOR SHARE;
    IF NOT FOUND OR source_attribution.market_code<>NEW.market_code
       OR source_attribution.amount_minor<>NEW.subtotal_minor
       OR source_attribution.currency<>NEW.currency THEN
        RAISE EXCEPTION 'invoice requires exact successful order payment attribution and source journal';
    END IF;

    IF NEW.correction_of_id IS NULL THEN
        IF NEW.version<>1 THEN
            RAISE EXCEPTION 'initial invoice snapshot must be version one';
        END IF;
    ELSE
        SELECT * INTO original_invoice
        FROM finance_invoices
        WHERE id=NEW.correction_of_id AND tenant_id=NEW.tenant_id
        FOR SHARE;
        IF NOT FOUND OR original_invoice.order_id<>NEW.order_id
           OR original_invoice.currency<>NEW.currency
           OR original_invoice.price_version_id<>NEW.price_version_id
           OR NEW.version<>original_invoice.version+1 THEN
            RAISE EXCEPTION 'invoice correction must append the next version of the same order and price snapshot';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS finance_invoices_source_guard ON finance_invoices;
CREATE TRIGGER finance_invoices_source_guard
BEFORE INSERT ON finance_invoices
FOR EACH ROW EXECUTE FUNCTION validate_finance_invoice_source();
DROP TRIGGER IF EXISTS finance_invoices_immutable ON finance_invoices;
CREATE TRIGGER finance_invoices_immutable
BEFORE UPDATE OR DELETE ON finance_invoices
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoices_no_truncate ON finance_invoices;
CREATE TRIGGER finance_invoices_no_truncate
BEFORE TRUNCATE ON finance_invoices
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_mutation();

CREATE TABLE IF NOT EXISTS finance_invoice_source_journals (
    id text PRIMARY KEY,
    invoice_id text NOT NULL,
    tenant_id text NOT NULL,
    journal_id text NOT NULL REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    is_attribution_source boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (invoice_id,journal_id),
    FOREIGN KEY (invoice_id,tenant_id) REFERENCES finance_invoices(id,tenant_id) ON DELETE RESTRICT
);
CREATE UNIQUE INDEX IF NOT EXISTS finance_invoice_source_journals_primary_idx
    ON finance_invoice_source_journals(invoice_id) WHERE is_attribution_source;
CREATE OR REPLACE FUNCTION validate_finance_invoice_source_journal()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    invoice_record finance_invoices%ROWTYPE;
    journal_currency char(3);
BEGIN
    SELECT * INTO invoice_record
    FROM finance_invoices
    WHERE id=NEW.invoice_id AND tenant_id=NEW.tenant_id
    FOR SHARE;
    IF NOT FOUND OR NEW.is_attribution_source<>(NEW.journal_id=invoice_record.source_journal_id) THEN
        RAISE EXCEPTION 'invoice source journal must preserve the exact payment-attribution journal';
    END IF;
    SELECT currency INTO journal_currency FROM ledger_journals WHERE id=NEW.journal_id FOR SHARE;
    IF NOT FOUND OR journal_currency<>invoice_record.currency THEN
        RAISE EXCEPTION 'invoice source journal currency mismatch';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_invoice_source_journal_validate ON finance_invoice_source_journals;
CREATE TRIGGER finance_invoice_source_journal_validate
BEFORE INSERT ON finance_invoice_source_journals
FOR EACH ROW EXECUTE FUNCTION validate_finance_invoice_source_journal();
DROP TRIGGER IF EXISTS finance_invoice_source_journals_immutable ON finance_invoice_source_journals;
CREATE TRIGGER finance_invoice_source_journals_immutable
BEFORE UPDATE OR DELETE ON finance_invoice_source_journals
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoice_source_journals_no_truncate ON finance_invoice_source_journals;
CREATE TRIGGER finance_invoice_source_journals_no_truncate
BEFORE TRUNCATE ON finance_invoice_source_journals
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_mutation();

CREATE TABLE IF NOT EXISTS finance_invoice_lines (
    id text PRIMARY KEY,
    invoice_id text NOT NULL,
    tenant_id text NOT NULL,
    source_line_id text NOT NULL CHECK (length(btrim(source_line_id)) BETWEEN 1 AND 200),
    position integer NOT NULL CHECK (position >= 0),
    description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 2000),
    quantity bigint NOT NULL CHECK (quantity > 0),
    unit_minor bigint NOT NULL CHECK (unit_minor > 0),
    line_minor bigint NOT NULL CHECK (line_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (invoice_id,position),
    UNIQUE (invoice_id,source_line_id),
    FOREIGN KEY (invoice_id,tenant_id) REFERENCES finance_invoices(id,tenant_id) ON DELETE RESTRICT,
    CHECK (line_minor::numeric=quantity::numeric*unit_minor::numeric)
);
CREATE INDEX IF NOT EXISTS finance_invoice_lines_tenant_invoice_idx
    ON finance_invoice_lines(tenant_id,invoice_id,position);

CREATE TABLE IF NOT EXISTS finance_invoice_tax_components (
    id text PRIMARY KEY,
    invoice_id text NOT NULL,
    tenant_id text NOT NULL,
    tax_rule_revision_id text NOT NULL,
    market_code text NOT NULL,
    jurisdiction_code text NOT NULL,
    tax_category text NOT NULL,
    component_code text NOT NULL,
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    rule_version integer NOT NULL CHECK (rule_version > 0),
    taxable_minor bigint NOT NULL CHECK (taxable_minor >= 0),
    rate_numerator bigint NOT NULL CHECK (rate_numerator >= 0),
    rate_denominator bigint NOT NULL CHECK (rate_denominator > 0),
    rounding_mode text NOT NULL CHECK (rounding_mode IN ('half_up','half_even','down','up')),
    effective_from timestamptz NOT NULL,
    effective_until timestamptz,
    approved_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    approval_reference text NOT NULL CHECK (length(btrim(approval_reference)) BETWEEN 1 AND 500),
    approved_at timestamptz NOT NULL,
    tax_minor bigint NOT NULL CHECK (tax_minor >= 0),
    calculated_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (invoice_id,component_code),
    FOREIGN KEY (invoice_id,tenant_id) REFERENCES finance_invoices(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (tax_rule_revision_id,tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,rule_version)
        REFERENCES finance_invoice_tax_rule_revisions(id,tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,version)
        ON DELETE RESTRICT,
    CHECK (effective_until IS NULL OR effective_until>effective_from)
);
CREATE INDEX IF NOT EXISTS finance_invoice_tax_components_tenant_invoice_idx
    ON finance_invoice_tax_components(tenant_id,invoice_id,component_code);

CREATE OR REPLACE FUNCTION validate_finance_invoice_tax_component()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    invoice_record finance_invoices%ROWTYPE;
    rule_record finance_invoice_tax_rule_revisions%ROWTYPE;
    tax_numerator numeric;
    expected_tax numeric;
    quotient numeric;
    remainder numeric;
BEGIN
    SELECT * INTO invoice_record
    FROM finance_invoices
    WHERE id=NEW.invoice_id AND tenant_id=NEW.tenant_id
    FOR SHARE;
    IF NOT FOUND OR invoice_record.market_code<>NEW.market_code
       OR invoice_record.currency<>NEW.currency
       OR NEW.taxable_minor>invoice_record.subtotal_minor THEN
        RAISE EXCEPTION 'invoice tax component does not match invoice market, currency or taxable base';
    END IF;

    SELECT * INTO rule_record
    FROM finance_invoice_tax_rule_revisions
    WHERE id=NEW.tax_rule_revision_id
      AND tenant_id=NEW.tenant_id
      AND market_code=NEW.market_code
      AND jurisdiction_code=NEW.jurisdiction_code
      AND tax_category=NEW.tax_category
      AND component_code=NEW.component_code
      AND currency=NEW.currency
      AND version=NEW.rule_version
    FOR SHARE;
    IF NOT FOUND OR rule_record.rate_numerator<>NEW.rate_numerator
       OR rule_record.rate_denominator<>NEW.rate_denominator
       OR rule_record.rounding_mode<>NEW.rounding_mode
       OR rule_record.effective_from<>NEW.effective_from
       OR rule_record.effective_until IS DISTINCT FROM NEW.effective_until
       OR rule_record.approved_by<>NEW.approved_by
       OR rule_record.approval_reference<>NEW.approval_reference
       OR rule_record.approved_at<>NEW.approved_at
       OR NEW.calculated_at<NEW.effective_from
       OR (NEW.effective_until IS NOT NULL AND NEW.calculated_at>=NEW.effective_until)
       OR NEW.approved_at>NEW.calculated_at THEN
        RAISE EXCEPTION 'invoice tax component must preserve an approved effective tax-rule revision';
    END IF;

    tax_numerator := NEW.taxable_minor::numeric * NEW.rate_numerator::numeric;
    quotient := trunc(tax_numerator / NEW.rate_denominator::numeric);
    remainder := mod(tax_numerator,NEW.rate_denominator::numeric);
    expected_tax := quotient;
    IF remainder<>0 THEN
        CASE NEW.rounding_mode
            WHEN 'down' THEN NULL;
            WHEN 'up' THEN expected_tax := quotient + 1;
            WHEN 'half_up' THEN
                IF remainder*2>=NEW.rate_denominator::numeric THEN
                    expected_tax := quotient + 1;
                END IF;
            WHEN 'half_even' THEN
                IF remainder*2>NEW.rate_denominator::numeric
                   OR (remainder*2=NEW.rate_denominator::numeric AND mod(quotient,2)=1) THEN
                    expected_tax := quotient + 1;
                END IF;
        END CASE;
    END IF;
    IF expected_tax<>NEW.tax_minor::numeric THEN
        RAISE EXCEPTION 'invoice tax amount does not match exact approved rate and rounding mode';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS finance_invoice_tax_component_validate ON finance_invoice_tax_components;
CREATE TRIGGER finance_invoice_tax_component_validate
BEFORE INSERT ON finance_invoice_tax_components
FOR EACH ROW EXECUTE FUNCTION validate_finance_invoice_tax_component();
DROP TRIGGER IF EXISTS finance_invoice_lines_immutable ON finance_invoice_lines;
CREATE TRIGGER finance_invoice_lines_immutable
BEFORE UPDATE OR DELETE ON finance_invoice_lines
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoice_lines_no_truncate ON finance_invoice_lines;
CREATE TRIGGER finance_invoice_lines_no_truncate
BEFORE TRUNCATE ON finance_invoice_lines
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoice_tax_components_immutable ON finance_invoice_tax_components;
CREATE TRIGGER finance_invoice_tax_components_immutable
BEFORE UPDATE OR DELETE ON finance_invoice_tax_components
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoice_tax_components_no_truncate ON finance_invoice_tax_components;
CREATE TRIGGER finance_invoice_tax_components_no_truncate
BEFORE TRUNCATE ON finance_invoice_tax_components
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_mutation();

CREATE TABLE IF NOT EXISTS finance_invoice_correction_journals (
    id text PRIMARY KEY,
    invoice_id text NOT NULL,
    tenant_id text NOT NULL,
    journal_id text NOT NULL REFERENCES ledger_journals(id) ON DELETE RESTRICT,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (invoice_id,journal_id),
    UNIQUE (journal_id),
    FOREIGN KEY (invoice_id,tenant_id) REFERENCES finance_invoices(id,tenant_id) ON DELETE RESTRICT
);
CREATE OR REPLACE FUNCTION validate_finance_invoice_correction_journal()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    invoice_record finance_invoices%ROWTYPE;
    journal_currency char(3);
    journal_debits numeric;
    journal_credits numeric;
BEGIN
    SELECT * INTO invoice_record
    FROM finance_invoices
    WHERE id=NEW.invoice_id AND tenant_id=NEW.tenant_id
    FOR SHARE;
    IF NOT FOUND OR NOT invoice_record.financial_correction
       OR invoice_record.correction_of_id IS NULL
       OR NEW.currency<>invoice_record.currency THEN
        RAISE EXCEPTION 'compensating journals are permitted only for financial invoice corrections in the same currency';
    END IF;
    SELECT currency INTO journal_currency FROM ledger_journals
    WHERE id=NEW.journal_id FOR SHARE;
    IF NOT FOUND OR journal_currency<>NEW.currency THEN
        RAISE EXCEPTION 'invoice correction journal currency mismatch';
    END IF;
    SELECT COALESCE(SUM(amount_minor) FILTER(WHERE side='debit'),0),
           COALESCE(SUM(amount_minor) FILTER(WHERE side='credit'),0)
      INTO journal_debits,journal_credits
      FROM ledger_entries WHERE journal_id=NEW.journal_id;
    IF journal_debits<>NEW.amount_minor OR journal_credits<>NEW.amount_minor THEN
        RAISE EXCEPTION 'invoice correction journal must balance exactly to its declared amount and currency';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_invoice_correction_journal_validate ON finance_invoice_correction_journals;
CREATE TRIGGER finance_invoice_correction_journal_validate
BEFORE INSERT ON finance_invoice_correction_journals
FOR EACH ROW EXECUTE FUNCTION validate_finance_invoice_correction_journal();
DROP TRIGGER IF EXISTS finance_invoice_correction_journals_immutable ON finance_invoice_correction_journals;
CREATE TRIGGER finance_invoice_correction_journals_immutable
BEFORE UPDATE OR DELETE ON finance_invoice_correction_journals
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_mutation();
DROP TRIGGER IF EXISTS finance_invoice_correction_journals_no_truncate ON finance_invoice_correction_journals;
CREATE TRIGGER finance_invoice_correction_journals_no_truncate
BEFORE TRUNCATE ON finance_invoice_correction_journals
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_mutation();

CREATE TABLE IF NOT EXISTS finance_invoice_events (
    id text PRIMARY KEY,
    invoice_id text NOT NULL,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type IN ('snapshot_created','correction_created')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (invoice_id,event_type),
    FOREIGN KEY (invoice_id,tenant_id) REFERENCES finance_invoices(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS finance_invoice_events_tenant_invoice_idx
    ON finance_invoice_events(tenant_id,invoice_id,created_at,id);

CREATE OR REPLACE FUNCTION append_finance_invoice_event()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO finance_invoice_events
        (id,invoice_id,tenant_id,actor_identity_id,event_type,reason,after_state)
    VALUES (
        gen_random_uuid()::text,NEW.id,NEW.tenant_id,NEW.created_by,
        CASE WHEN NEW.correction_of_id IS NULL THEN 'snapshot_created' ELSE 'correction_created' END,
        CASE WHEN NEW.correction_of_id IS NULL THEN 'Immutable invoice snapshot created' ELSE NEW.correction_reason END,
        to_jsonb(NEW)
    );
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS finance_invoices_audit ON finance_invoices;
CREATE TRIGGER finance_invoices_audit
AFTER INSERT ON finance_invoices
FOR EACH ROW EXECUTE FUNCTION append_finance_invoice_event();

CREATE OR REPLACE FUNCTION reject_finance_invoice_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'finance invoice audit events are append-only';
END $$;
DROP TRIGGER IF EXISTS finance_invoice_events_immutable ON finance_invoice_events;
CREATE TRIGGER finance_invoice_events_immutable
BEFORE UPDATE OR DELETE ON finance_invoice_events
FOR EACH ROW EXECUTE FUNCTION reject_finance_invoice_event_mutation();
DROP TRIGGER IF EXISTS finance_invoice_events_no_truncate ON finance_invoice_events;
CREATE TRIGGER finance_invoice_events_no_truncate
BEFORE TRUNCATE ON finance_invoice_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_finance_invoice_event_mutation();

CREATE OR REPLACE FUNCTION assert_finance_invoice_snapshot_complete(target_invoice_id text)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    invoice_record finance_invoices%ROWTYPE;
    line_count bigint;
    line_total numeric;
    tax_count bigint;
    tax_total numeric;
    correction_count bigint;
    correction_total numeric;
    original_invoice finance_invoices%ROWTYPE;
    wrong_line_currency_count bigint;
    source_journal_count bigint;
    primary_source_journal_count bigint;
BEGIN
    SELECT * INTO invoice_record FROM finance_invoices WHERE id=target_invoice_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'finance invoice snapshot is missing';
    END IF;
    SELECT COUNT(*),COALESCE(SUM(line_minor),0),
           COUNT(*) FILTER(WHERE currency<>invoice_record.currency)
      INTO line_count,line_total,wrong_line_currency_count
      FROM finance_invoice_lines WHERE invoice_id=target_invoice_id;
    SELECT COUNT(*),COALESCE(SUM(tax_minor),0)
      INTO tax_count,tax_total
      FROM finance_invoice_tax_components WHERE invoice_id=target_invoice_id;
    SELECT COUNT(*),COALESCE(SUM(amount_minor),0)
      INTO correction_count,correction_total
      FROM finance_invoice_correction_journals WHERE invoice_id=target_invoice_id;
    SELECT COUNT(*),COUNT(*) FILTER(WHERE is_attribution_source)
      INTO source_journal_count,primary_source_journal_count
      FROM finance_invoice_source_journals WHERE invoice_id=target_invoice_id;
    IF line_count<1 OR line_count>100 OR line_total<>invoice_record.subtotal_minor
       OR wrong_line_currency_count<>0 THEN
        RAISE EXCEPTION 'finance invoice lines do not reconcile to the immutable subtotal';
    END IF;
    IF source_journal_count<>1 OR primary_source_journal_count<>1 THEN
        RAISE EXCEPTION 'invoice requires bounded source-journal evidence with exactly one payment-attribution journal';
    END IF;
    IF tax_count<1 OR tax_count>100 OR tax_total<>invoice_record.tax_total_minor THEN
        RAISE EXCEPTION 'finance invoice tax components do not reconcile to the immutable tax total';
    END IF;
    IF invoice_record.total_minor::numeric<>invoice_record.subtotal_minor::numeric+tax_total THEN
        RAISE EXCEPTION 'finance invoice total does not reconcile to subtotal and tax';
    END IF;
    IF invoice_record.correction_of_id IS NOT NULL THEN
        SELECT * INTO original_invoice
        FROM finance_invoices
        WHERE id=invoice_record.correction_of_id AND tenant_id=invoice_record.tenant_id;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'invoice correction source snapshot is missing';
        END IF;
        IF invoice_record.financial_correction THEN
            IF correction_count<1
               OR correction_total<>abs(original_invoice.total_minor::numeric-invoice_record.total_minor::numeric) THEN
                RAISE EXCEPTION 'financial invoice correction requires compensating journals equal to the exact invoice total delta';
            END IF;
        ELSIF correction_count<>0
           OR original_invoice.subtotal_minor<>invoice_record.subtotal_minor
           OR original_invoice.tax_total_minor<>invoice_record.tax_total_minor
           OR original_invoice.total_minor<>invoice_record.total_minor THEN
            RAISE EXCEPTION 'non-financial invoice correction cannot change financial amounts or reference compensating journals';
        END IF;
    END IF;
    IF NOT invoice_record.financial_correction AND correction_count<>0 THEN
        RAISE EXCEPTION 'non-financial invoice snapshot cannot reference compensating journals';
    END IF;
END $$;

CREATE OR REPLACE FUNCTION check_finance_invoice_header_complete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assert_finance_invoice_snapshot_complete(NEW.id);
    RETURN NULL;
END $$;
CREATE OR REPLACE FUNCTION check_finance_invoice_child_complete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM assert_finance_invoice_snapshot_complete(NEW.invoice_id);
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS finance_invoice_header_complete ON finance_invoices;
CREATE CONSTRAINT TRIGGER finance_invoice_header_complete
AFTER INSERT ON finance_invoices
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_finance_invoice_header_complete();
DROP TRIGGER IF EXISTS finance_invoice_lines_complete ON finance_invoice_lines;
CREATE CONSTRAINT TRIGGER finance_invoice_lines_complete
AFTER INSERT ON finance_invoice_lines
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_finance_invoice_child_complete();
DROP TRIGGER IF EXISTS finance_invoice_tax_components_complete ON finance_invoice_tax_components;
CREATE CONSTRAINT TRIGGER finance_invoice_tax_components_complete
AFTER INSERT ON finance_invoice_tax_components
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_finance_invoice_child_complete();
DROP TRIGGER IF EXISTS finance_invoice_correction_journals_complete ON finance_invoice_correction_journals;
CREATE CONSTRAINT TRIGGER finance_invoice_correction_journals_complete
AFTER INSERT ON finance_invoice_correction_journals
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_finance_invoice_child_complete();
DROP TRIGGER IF EXISTS finance_invoice_source_journals_complete ON finance_invoice_source_journals;
CREATE CONSTRAINT TRIGGER finance_invoice_source_journals_complete
AFTER INSERT ON finance_invoice_source_journals
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION check_finance_invoice_child_complete();

-- Explicit least-privilege actions; existing operators receive no implicit grants.
ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read',
        'order:assign',
        'provider:verify',
        'case:read',
        'incident:review',
        'incident:evidence:manage',
        'operator:audit:read',
        'market:configure',
        'catalog:manage',
        'policy:manage',
        'analytics:read',
        'operator:permissions:manage',
        'identity:membership:manage',
        'finance:rules:read',
        'finance:rules:author',
        'finance:rules:approve',
        'finance:rules:publish',
        'finance:rules:retire',
        'finance:accounts:manage',
        'finance:rules:apply',
        'finance:rules:reverse',
        'finance:entitlements:redeem',
        'finance:entitlements:expire',
        'finance:entitlements:revoke',
        'finance:case:manage',
        'finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage',
        'growth:content:author',
        'growth:content:review',
        'growth:content:publish',
        'finance:invoice:issue',
        'finance:invoice:read',
        'finance:invoice:correct',
        'finance:invoice:export',
        'finance:tax-config:manage','finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage'
    ));
ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check
    CHECK (action IN (
        'order:read',
        'order:assign',
        'provider:verify',
        'case:read',
        'incident:review',
        'incident:evidence:manage',
        'operator:audit:read',
        'market:configure',
        'catalog:manage',
        'policy:manage',
        'analytics:read',
        'operator:permissions:manage',
        'identity:membership:manage',
        'finance:rules:read',
        'finance:rules:author',
        'finance:rules:approve',
        'finance:rules:publish',
        'finance:rules:retire',
        'finance:accounts:manage',
        'finance:rules:apply',
        'finance:rules:reverse',
        'finance:entitlements:redeem',
        'finance:entitlements:expire',
        'finance:entitlements:revoke',
        'finance:case:manage',
        'finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage',
        'growth:content:author',
        'growth:content:review',
        'growth:content:publish',
        'finance:invoice:issue',
        'finance:invoice:read',
        'finance:invoice:correct',
        'finance:invoice:export',
        'finance:tax-config:manage','finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage'
    ));

COMMIT;
