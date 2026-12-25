-- Order-scoped escrow hold lifecycle. This is application/ledger workflow
-- state only; it does not activate a production payment provider or move funds.

ALTER TABLE finance_ledger_account_mappings
    DROP CONSTRAINT IF EXISTS finance_ledger_account_mappings_kind_check;

ALTER TABLE finance_ledger_account_mappings
    ADD CONSTRAINT finance_ledger_account_mappings_kind_check
    CHECK (kind IN ('commission', 'reward', 'penalty', 'coupon', 'credit', 'escrow'));

CREATE TABLE escrow_holds (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    order_id text NOT NULL,
    payment_operation_id text NOT NULL UNIQUE,
    market_code text NOT NULL REFERENCES markets(code),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 200),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    policy_version text NOT NULL CHECK (length(policy_version) BETWEEN 1 AND 120),
    policy_snapshot jsonb NOT NULL CHECK (jsonb_typeof(policy_snapshot) = 'object'),
    expires_at timestamptz,
    status text NOT NULL CHECK (status IN ('requested', 'held', 'unknown', 'failed', 'released', 'expired')),
    provider_reference text,
    hold_journal_id text UNIQUE REFERENCES ledger_journals(id),
    reversal_journal_id text UNIQUE REFERENCES ledger_journals(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, tenant_id),
    UNIQUE (tenant_id, idempotency_key),
    FOREIGN KEY (order_id, tenant_id) REFERENCES orders(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (payment_operation_id, order_id, tenant_id) REFERENCES payment_operations(id, order_id, tenant_id) ON DELETE RESTRICT,
    CHECK (COALESCE(policy_snapshot->>'version' = policy_version, false)),
    CHECK (COALESCE(policy_snapshot->>'market_code' = market_code, false)),
    CHECK (COALESCE(policy_snapshot->>'currency' = currency::text, false)),
    CHECK (COALESCE(length(policy_snapshot->>'ledger_mapping_id') BETWEEN 1 AND 200, false)),
    CHECK (COALESCE(length(policy_snapshot->>'debit_account_code') BETWEEN 2 AND 64, false)),
    CHECK (COALESCE(length(policy_snapshot->>'credit_account_code') BETWEEN 2 AND 64, false)),
    CHECK (COALESCE(policy_snapshot->>'value_class' = 'cash', false)),
    CHECK (
        (expires_at IS NULL AND policy_snapshot->>'expires_at' IS NULL) OR
        (expires_at IS NOT NULL AND policy_snapshot->>'expires_at' IS NOT NULL
            AND (policy_snapshot->>'expires_at')::timestamptz = expires_at)
    ),
    CHECK (expires_at IS NULL OR expires_at > created_at),
    CHECK (status NOT IN ('held','released','expired') OR (hold_journal_id IS NOT NULL AND provider_reference IS NOT NULL)),
    CHECK (status NOT IN ('requested','unknown','failed') OR hold_journal_id IS NULL),
    CHECK (status NOT IN ('released','expired') OR reversal_journal_id IS NOT NULL),
    CHECK (status NOT IN ('requested','unknown','failed','held') OR reversal_journal_id IS NULL),
    CHECK (status <> 'requested' OR provider_reference IS NULL)
);

CREATE FUNCTION prevent_escrow_hold_identity_mutation() RETURNS trigger
LANGUAGE plpgsql AS $function$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.payment_operation_id IS DISTINCT FROM OLD.payment_operation_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.amount_minor IS DISTINCT FROM OLD.amount_minor
       OR NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.request_hash IS DISTINCT FROM OLD.request_hash
       OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
       OR NEW.policy_snapshot IS DISTINCT FROM OLD.policy_snapshot
       OR NEW.expires_at IS DISTINCT FROM OLD.expires_at
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'escrow hold identity and policy snapshot are immutable';
    END IF;
    RETURN NEW;
END;
$function$;

CREATE TRIGGER escrow_holds_immutable_identity
    BEFORE UPDATE ON escrow_holds
    FOR EACH ROW EXECUTE FUNCTION prevent_escrow_hold_identity_mutation();

CREATE UNIQUE INDEX escrow_holds_one_active_per_order_idx
    ON escrow_holds (tenant_id, order_id)
    WHERE status IN ('requested', 'held', 'unknown');

CREATE INDEX escrow_holds_tenant_status_idx
    ON escrow_holds (tenant_id, status, updated_at DESC);


CREATE FUNCTION guard_escrow_hold_transition() RETURNS trigger
LANGUAGE plpgsql AS $function$
BEGIN
    IF NEW.status IS DISTINCT FROM OLD.status AND NOT (
        (OLD.status = 'requested' AND NEW.status IN ('held','unknown','failed')) OR
        (OLD.status = 'unknown' AND NEW.status IN ('held','failed')) OR
        (OLD.status = 'held' AND NEW.status IN ('released','expired'))
    ) THEN
        RAISE EXCEPTION 'invalid escrow hold state transition';
    END IF;

    IF OLD.provider_reference IS NOT NULL
       AND NEW.provider_reference IS DISTINCT FROM OLD.provider_reference THEN
        RAISE EXCEPTION 'escrow provider reference is immutable once recorded';
    END IF;
    IF OLD.status IN ('failed','released','expired')
       AND NEW.provider_reference IS DISTINCT FROM OLD.provider_reference THEN
        RAISE EXCEPTION 'terminal escrow provider reference is immutable';
    END IF;
    IF OLD.hold_journal_id IS NOT NULL
       AND NEW.hold_journal_id IS DISTINCT FROM OLD.hold_journal_id THEN
        RAISE EXCEPTION 'escrow hold journal reference is immutable';
    END IF;
    IF OLD.reversal_journal_id IS NOT NULL
       AND NEW.reversal_journal_id IS DISTINCT FROM OLD.reversal_journal_id THEN
        RAISE EXCEPTION 'escrow reversal journal reference is immutable';
    END IF;
    IF NEW.status = 'held' AND (NEW.hold_journal_id IS NULL OR NEW.provider_reference IS NULL) THEN
        RAISE EXCEPTION 'held escrow requires a provider reference and balanced hold journal';
    END IF;
    IF NEW.status IN ('released','expired')
       AND (NEW.hold_journal_id IS NULL OR NEW.reversal_journal_id IS NULL) THEN
        RAISE EXCEPTION 'terminal escrow release requires hold and reversal journals';
    END IF;
    RETURN NEW;
END;
$function$;

CREATE TRIGGER escrow_holds_state_transition_guard
    BEFORE UPDATE ON escrow_holds
    FOR EACH ROW EXECUTE FUNCTION guard_escrow_hold_transition();

CREATE TABLE escrow_hold_events (
    id text PRIMARY KEY,
    hold_id text NOT NULL,
    tenant_id text NOT NULL,
    event_key text NOT NULL CHECK (length(event_key) BETWEEN 1 AND 200),
    event_type text NOT NULL CHECK (event_type IN (
        'requested', 'authorized', 'held', 'unknown', 'failed',
        'release_requested', 'released', 'expiry_requested', 'expired'
    )),
    from_status text,
    to_status text,
    details jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(details) = 'object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (hold_id, event_key),
    FOREIGN KEY (hold_id, tenant_id) REFERENCES escrow_holds(id, tenant_id)
);

CREATE INDEX escrow_hold_events_tenant_hold_idx
    ON escrow_hold_events (tenant_id, hold_id, created_at);

CREATE FUNCTION prevent_escrow_hold_event_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'escrow hold events are append-only';
    RETURN NULL;
END;
$$;

CREATE TRIGGER escrow_hold_events_no_update_delete
    BEFORE UPDATE OR DELETE ON escrow_hold_events
    FOR EACH ROW EXECUTE FUNCTION prevent_escrow_hold_event_mutation();

CREATE TRIGGER escrow_hold_events_no_truncate
    BEFORE TRUNCATE ON escrow_hold_events
    FOR EACH STATEMENT EXECUTE FUNCTION prevent_escrow_hold_event_mutation();

CREATE FUNCTION prevent_escrow_hold_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'escrow hold identities cannot be deleted';
    RETURN NULL;
END;
$$;

CREATE TRIGGER escrow_holds_no_delete
    BEFORE DELETE ON escrow_holds
    FOR EACH ROW EXECUTE FUNCTION prevent_escrow_hold_delete();

CREATE TRIGGER escrow_holds_no_truncate
    BEFORE TRUNCATE ON escrow_holds
    FOR EACH STATEMENT EXECUTE FUNCTION prevent_escrow_hold_delete();
