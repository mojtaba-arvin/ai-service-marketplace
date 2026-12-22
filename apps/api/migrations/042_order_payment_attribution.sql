-- FIN-009: bind successful payment captures to explicit tenant-scoped orders.
-- Legacy and non-order payment operations remain unattributed; no heuristic backfill.
ALTER TABLE payment_operations
    ADD COLUMN IF NOT EXISTS tenant_id text,
    ADD COLUMN IF NOT EXISTS order_id text;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='payment_operations_order_tenant_pair_check' AND conrelid='payment_operations'::regclass) THEN
        ALTER TABLE payment_operations ADD CONSTRAINT payment_operations_order_tenant_pair_check
            CHECK ((tenant_id IS NULL) = (order_id IS NULL));
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='payment_operations_order_tenant_fk' AND conrelid='payment_operations'::regclass) THEN
        ALTER TABLE payment_operations ADD CONSTRAINT payment_operations_order_tenant_fk
            FOREIGN KEY (order_id,tenant_id) REFERENCES orders(id,tenant_id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='payment_operations_order_identity_unique' AND conrelid='payment_operations'::regclass) THEN
        ALTER TABLE payment_operations ADD CONSTRAINT payment_operations_order_identity_unique
            UNIQUE (id,order_id,tenant_id);
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS payment_operations_order_idx
    ON payment_operations(tenant_id,order_id,created_at DESC)
    WHERE order_id IS NOT NULL;

-- Do not allow a second capture while an earlier capture is pending, unknown,
-- or successful. Failed captures may be retried with a new idempotency key.
CREATE UNIQUE INDEX IF NOT EXISTS payment_operations_one_live_capture_per_order_idx
    ON payment_operations(tenant_id,order_id)
    WHERE order_id IS NOT NULL AND operation_type='capture'
      AND status IN ('pending','unknown','succeeded');

-- The individual UNIQUE columns from migration 012 do not satisfy a
-- composite foreign key; this exact pair index makes the link auditable as a tuple.
CREATE UNIQUE INDEX IF NOT EXISTS payment_ledger_links_operation_journal_unique
    ON payment_ledger_links(operation_id,journal_id);

-- Once assigned, order/tenant attribution is immutable along with the original
-- payment request fields. Status/outcome transitions remain governed by 011.
CREATE OR REPLACE FUNCTION enforce_payment_operation_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.provider_code IS DISTINCT FROM OLD.provider_code
       OR NEW.operation_type IS DISTINCT FROM OLD.operation_type
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
       OR NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'payment operation request and order attribution fields are immutable';
    END IF;
    IF OLD.status='pending' AND NEW.status IN ('pending','succeeded','failed','unknown') THEN
        RETURN NEW;
    END IF;
    IF OLD.status='unknown' AND NEW.status IN ('succeeded','failed') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid payment operation status transition';
END $$;

CREATE TABLE IF NOT EXISTS payment_order_attributions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL,
    operation_id text NOT NULL,
    journal_id text NOT NULL,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id,order_id),
    UNIQUE (operation_id),
    UNIQUE (journal_id),
    UNIQUE (id,tenant_id,order_id,operation_id,journal_id),
    FOREIGN KEY (order_id,tenant_id)
        REFERENCES orders(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (operation_id,order_id,tenant_id)
        REFERENCES payment_operations(id,order_id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (operation_id,journal_id)
        REFERENCES payment_ledger_links(operation_id,journal_id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS payment_order_attribution_events (
    id text PRIMARY KEY,
    attribution_id text NOT NULL,
    tenant_id text NOT NULL,
    order_id text NOT NULL,
    operation_id text NOT NULL,
    journal_id text NOT NULL,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    event_type text NOT NULL CHECK (event_type='attributed'),
    reason text NOT NULL CHECK (reason='successful_capture_verified'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (attribution_id,event_type),
    FOREIGN KEY (attribution_id,tenant_id,order_id,operation_id,journal_id)
        REFERENCES payment_order_attributions(id,tenant_id,order_id,operation_id,journal_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS payment_order_attribution_events_tenant_idx
    ON payment_order_attribution_events(tenant_id,order_id,created_at,id);

-- Enforce the financial and market source invariants even if a future caller
-- bypasses the Store method and attempts a direct INSERT.
CREATE OR REPLACE FUNCTION validate_payment_order_attribution() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    op_type text;
    op_status text;
    op_amount bigint;
    op_currency char(3);
    op_order_id text;
    op_tenant_id text;
    order_amount bigint;
    order_currency char(3);
    order_status text;
    order_country char(2);
    market_currency char(3);
    linked_journal text;
    journal_currency char(3);
    debit_total bigint;
    credit_total bigint;
BEGIN
    SELECT operation_type,status,amount_minor,currency,order_id,tenant_id
      INTO op_type,op_status,op_amount,op_currency,op_order_id,op_tenant_id
      FROM payment_operations WHERE id=NEW.operation_id FOR SHARE;
    IF NOT FOUND OR op_type<>'capture' OR op_status<>'succeeded'
       OR op_order_id IS DISTINCT FROM NEW.order_id
       OR op_tenant_id IS DISTINCT FROM NEW.tenant_id THEN
        RAISE EXCEPTION 'order attribution requires the matching successful capture operation';
    END IF;

    SELECT amount_minor,currency,status,country_code
      INTO order_amount,order_currency,order_status,order_country
      FROM orders WHERE id=NEW.order_id AND tenant_id=NEW.tenant_id FOR SHARE;
    IF NOT FOUND OR order_status NOT IN ('requested','accepted','in_progress','completed')
       OR order_amount<>op_amount OR order_currency<>op_currency
       OR NEW.amount_minor<>order_amount OR NEW.currency<>order_currency THEN
        RAISE EXCEPTION 'order and capture amount, currency or state are not eligible for attribution';
    END IF;
    IF order_country IS NULL OR btrim(order_country::text)='' OR btrim(order_country::text)<>NEW.market_code THEN
        RAISE EXCEPTION 'order country does not match the attributed market';
    END IF;

    SELECT currency INTO market_currency FROM markets WHERE code=NEW.market_code FOR SHARE;
    IF NOT FOUND OR market_currency<>order_currency THEN
        RAISE EXCEPTION 'market currency does not match the order';
    END IF;

    SELECT journal_id INTO linked_journal FROM payment_ledger_links
      WHERE operation_id=NEW.operation_id FOR SHARE;
    IF NOT FOUND OR linked_journal IS DISTINCT FROM NEW.journal_id THEN
        RAISE EXCEPTION 'attribution requires the exact immutable payment ledger link';
    END IF;

    SELECT j.currency,
           COALESCE(SUM(e.amount_minor) FILTER(WHERE e.side='debit'),0)::bigint,
           COALESCE(SUM(e.amount_minor) FILTER(WHERE e.side='credit'),0)::bigint
      INTO journal_currency,debit_total,credit_total
      FROM ledger_journals j LEFT JOIN ledger_entries e ON e.journal_id=j.id
      WHERE j.id=NEW.journal_id GROUP BY j.id,j.currency;
    IF NOT FOUND OR journal_currency<>order_currency
       OR debit_total<>order_amount OR credit_total<>order_amount THEN
        RAISE EXCEPTION 'linked journal must balance exactly to the order amount and currency';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS payment_order_attribution_source_guard ON payment_order_attributions;
CREATE TRIGGER payment_order_attribution_source_guard
BEFORE INSERT ON payment_order_attributions
FOR EACH ROW EXECUTE FUNCTION validate_payment_order_attribution();

CREATE OR REPLACE FUNCTION reject_payment_order_attribution_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'payment order attribution and evidence are append-only';
END $$;
DROP TRIGGER IF EXISTS payment_order_attributions_immutable ON payment_order_attributions;
CREATE TRIGGER payment_order_attributions_immutable
BEFORE UPDATE OR DELETE ON payment_order_attributions
FOR EACH ROW EXECUTE FUNCTION reject_payment_order_attribution_mutation();
DROP TRIGGER IF EXISTS payment_order_attributions_no_truncate ON payment_order_attributions;
CREATE TRIGGER payment_order_attributions_no_truncate
BEFORE TRUNCATE ON payment_order_attributions
FOR EACH STATEMENT EXECUTE FUNCTION reject_payment_order_attribution_mutation();
DROP TRIGGER IF EXISTS payment_order_attribution_events_immutable ON payment_order_attribution_events;
CREATE TRIGGER payment_order_attribution_events_immutable
BEFORE UPDATE OR DELETE ON payment_order_attribution_events
FOR EACH ROW EXECUTE FUNCTION reject_payment_order_attribution_mutation();
DROP TRIGGER IF EXISTS payment_order_attribution_events_no_truncate ON payment_order_attribution_events;
CREATE TRIGGER payment_order_attribution_events_no_truncate
BEFORE TRUNCATE ON payment_order_attribution_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_payment_order_attribution_mutation();
