-- Durable request idempotency for inspection quote creation.
-- The raw Idempotency-Key is never stored; only its SHA-256 digest is persisted.
CREATE TABLE IF NOT EXISTS inspection_quote_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 200),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash)=32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash)=32),
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    quote_id text NOT NULL REFERENCES inspection_quotes(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id,actor_identity_id,idempotency_key_hash),
    UNIQUE (quote_id)
);

CREATE INDEX IF NOT EXISTS inspection_quote_commands_order_idx
    ON inspection_quote_commands(order_id,created_at);

CREATE OR REPLACE FUNCTION validate_inspection_quote_command() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    order_tenant text;
    quote_order text;
    quote_creator text;
BEGIN
    SELECT o.tenant_id,q.order_id,q.created_by_identity_id
    INTO order_tenant,quote_order,quote_creator
    FROM orders o
    JOIN inspection_quotes q ON q.id=NEW.quote_id
    WHERE o.id=NEW.order_id;

    IF order_tenant IS NULL OR order_tenant<>NEW.tenant_id
       OR quote_order IS DISTINCT FROM NEW.order_id
       OR quote_creator IS DISTINCT FROM NEW.actor_identity_id THEN
        RAISE EXCEPTION 'quote command must match the creating actor, tenant, order and quote';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS inspection_quote_command_integrity ON inspection_quote_commands;
CREATE TRIGGER inspection_quote_command_integrity
BEFORE INSERT ON inspection_quote_commands
FOR EACH ROW EXECUTE FUNCTION validate_inspection_quote_command();

CREATE OR REPLACE FUNCTION reject_inspection_quote_command_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'inspection quote command idempotency records are immutable';
END $$;

DROP TRIGGER IF EXISTS inspection_quote_commands_immutable ON inspection_quote_commands;
CREATE TRIGGER inspection_quote_commands_immutable
BEFORE UPDATE OR DELETE ON inspection_quote_commands
FOR EACH ROW EXECUTE FUNCTION reject_inspection_quote_command_mutation();

DROP TRIGGER IF EXISTS inspection_quote_commands_no_truncate ON inspection_quote_commands;
CREATE TRIGGER inspection_quote_commands_no_truncate
BEFORE TRUNCATE ON inspection_quote_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_inspection_quote_command_mutation();
