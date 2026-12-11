-- Immutable idempotency and audit record for customer-approved order variations.
-- Each command and its resulting pricing decision commit in the same transaction.
CREATE TABLE IF NOT EXISTS order_variation_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    command_type text NOT NULL CHECK (command_type IN ('proposal','approval','rejection')),
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash)=32),
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    quote_id text NOT NULL REFERENCES inspection_quotes(id) ON DELETE RESTRICT,
    variation_id text NOT NULL REFERENCES quote_variations(id) ON DELETE RESTRICT,
    decision_id text REFERENCES quote_variation_decisions(id) ON DELETE RESTRICT,
    reason text NOT NULL DEFAULT '' CHECK (length(reason)<=1000),
    before_snapshot jsonb NOT NULL CHECK (jsonb_typeof(before_snapshot)='object'),
    after_snapshot jsonb NOT NULL CHECK (jsonb_typeof(after_snapshot)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id,actor_identity_id,idempotency_key),
    CHECK (
        (command_type='proposal' AND decision_id IS NULL AND length(btrim(reason)) BETWEEN 1 AND 1000)
        OR (command_type='approval' AND decision_id IS NOT NULL AND reason='')
        OR (command_type='rejection' AND decision_id IS NOT NULL AND length(btrim(reason)) BETWEEN 1 AND 1000)
    )
);

CREATE INDEX IF NOT EXISTS order_variation_commands_order_idx
    ON order_variation_commands(order_id,created_at);
CREATE INDEX IF NOT EXISTS order_variation_commands_variation_idx
    ON order_variation_commands(variation_id,command_type,created_at);

CREATE OR REPLACE FUNCTION validate_order_variation_command() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    current_tenant text;
    current_customer text;
    assigned_provider text;
    quote_order text;
    quote_provider text;
    variation_quote text;
    variation_creator text;
    decision_variation text;
    decision_actor text;
    decision_role text;
    decision_action text;
    decision_reason text;
BEGIN
    SELECT o.tenant_id,o.customer_id,o.assigned_provider_id,q.order_id,q.provider_id
    INTO current_tenant,current_customer,assigned_provider,quote_order,quote_provider
    FROM orders o
    JOIN inspection_quotes q ON q.id=NEW.quote_id
    WHERE o.id=NEW.order_id
    FOR UPDATE OF o,q;

    IF current_tenant IS NULL OR current_tenant<>NEW.tenant_id OR quote_order<>NEW.order_id THEN
        RAISE EXCEPTION 'variation command must reference a quote on an order in its tenant';
    END IF;

    SELECT quote_id,created_by_identity_id
    INTO variation_quote,variation_creator
    FROM quote_variations WHERE id=NEW.variation_id;
    IF variation_quote IS NULL OR variation_quote<>NEW.quote_id THEN
        RAISE EXCEPTION 'variation command must reference a variation on its quote';
    END IF;

    IF NEW.command_type='proposal' THEN
        IF NEW.decision_id IS NOT NULL OR NEW.actor_identity_id<>variation_creator
           OR assigned_provider IS NULL OR assigned_provider<>quote_provider THEN
            RAISE EXCEPTION 'proposal command must be recorded by the currently assigned quote provider';
        END IF;
    ELSE
        SELECT variation_id,actor_identity_id,actor_role,action,reason
        INTO decision_variation,decision_actor,decision_role,decision_action,decision_reason
        FROM quote_variation_decisions WHERE id=NEW.decision_id;
        IF decision_variation IS NULL OR decision_variation<>NEW.variation_id
           OR decision_actor<>NEW.actor_identity_id OR decision_role<>'customer'
           OR decision_reason<>NEW.reason
           OR (NEW.command_type='approval' AND decision_action<>'approved')
           OR (NEW.command_type='rejection' AND decision_action<>'rejected')
           OR NEW.actor_identity_id<>current_customer THEN
            RAISE EXCEPTION 'decision command must match the owning customer decision';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS order_variation_command_snapshot_guard ON order_variation_commands;
CREATE TRIGGER order_variation_command_snapshot_guard
BEFORE INSERT ON order_variation_commands
FOR EACH ROW EXECUTE FUNCTION validate_order_variation_command();

CREATE OR REPLACE FUNCTION reject_order_variation_command_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order variation command history is immutable';
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS order_variation_commands_immutable ON order_variation_commands;
CREATE TRIGGER order_variation_commands_immutable
BEFORE UPDATE OR DELETE ON order_variation_commands
FOR EACH ROW EXECUTE FUNCTION reject_order_variation_command_mutation();

DROP TRIGGER IF EXISTS order_variation_commands_no_truncate ON order_variation_commands;
CREATE TRIGGER order_variation_commands_no_truncate
BEFORE TRUNCATE ON order_variation_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_order_variation_command_mutation();
