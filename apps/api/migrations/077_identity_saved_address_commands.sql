-- Issue #966: privacy-minimizing durable idempotency receipts for saved-address mutations.
-- The ledger stores only opaque identifiers and digests; it never duplicates address,
-- coordinate, formatted-address, or geocoder response data.
CREATE TABLE IF NOT EXISTS saved_address_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE CASCADE,
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2}$'),
    locale text NOT NULL CHECK (length(btrim(locale)) BETWEEN 1 AND 40),
    operation text NOT NULL CHECK (operation IN ('create','update','delete','default')),
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash)=32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash)=32),
    address_id text NOT NULL CHECK (length(btrim(address_id)) BETWEEN 1 AND 160),
    result_code integer NOT NULL CHECK (result_code IN (200,201,204)),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (market_code, locale)
        REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT,
    UNIQUE (tenant_id,actor_identity_id,market_code,locale,operation,idempotency_key_hash)
);

CREATE INDEX IF NOT EXISTS saved_address_commands_identity_idx
    ON saved_address_commands(actor_identity_id,created_at);

-- Identity erasure removes the non-PII receipts with their owning identity.
-- Address deletion intentionally does not delete the receipt: it contains only
-- the opaque address ID and is needed to make retries deterministic.

CREATE OR REPLACE FUNCTION reject_saved_address_command_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'saved-address command receipts are immutable';
END;
$$;

DROP TRIGGER IF EXISTS saved_address_commands_no_update ON saved_address_commands;
CREATE TRIGGER saved_address_commands_no_update
BEFORE UPDATE ON saved_address_commands
FOR EACH ROW EXECUTE FUNCTION reject_saved_address_command_mutation();

DROP TRIGGER IF EXISTS saved_address_commands_no_truncate ON saved_address_commands;
CREATE TRIGGER saved_address_commands_no_truncate
BEFORE TRUNCATE ON saved_address_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_saved_address_command_mutation();

-- Receipts are append-only during normal operation. Identity erasure may still
-- remove them through the actor_identity_id ON DELETE CASCADE relationship.
CREATE OR REPLACE FUNCTION reject_saved_address_command_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'saved address command receipts are immutable';
END $$;

DROP TRIGGER IF EXISTS saved_address_commands_immutable ON saved_address_commands;
CREATE TRIGGER saved_address_commands_immutable
BEFORE UPDATE ON saved_address_commands
FOR EACH ROW EXECUTE FUNCTION reject_saved_address_command_mutation();

DROP TRIGGER IF EXISTS saved_address_commands_no_truncate ON saved_address_commands;
CREATE TRIGGER saved_address_commands_no_truncate
BEFORE TRUNCATE ON saved_address_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_saved_address_command_mutation();
