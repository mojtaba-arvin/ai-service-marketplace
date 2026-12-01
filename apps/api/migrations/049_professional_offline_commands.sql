-- PRO-003: tenant/session-bound offline command idempotency journal.
-- Command payloads are encrypted by the API before they reach this table.

CREATE UNIQUE INDEX IF NOT EXISTS auth_sessions_id_identity_unique
    ON auth_sessions(id,phone_identity_id);
CREATE UNIQUE INDEX IF NOT EXISTS orders_tenant_id_id_unique
    ON orders(tenant_id,id);
CREATE UNIQUE INDEX IF NOT EXISTS dispatch_offers_id_order_unique
    ON dispatch_offers(id,order_id);
CREATE UNIQUE INDEX IF NOT EXISTS dispatch_assignments_id_order_offer_unique
    ON dispatch_assignments(id,order_id,offer_id);

CREATE TABLE IF NOT EXISTS professional_offline_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    session_id text NOT NULL,
    order_id text NOT NULL,
    assignment_id text NOT NULL,
    offer_id text NOT NULL,
    idempotency_key text NOT NULL CHECK (idempotency_key ~ '^[A-Za-z0-9_-]{40,64}$'),
    payload_hash char(64) NOT NULL CHECK (payload_hash ~ '^[0-9a-f]{64}$'),
    sequence bigint NOT NULL CHECK (sequence > 0),
    depends_on text CHECK (depends_on IS NULL OR depends_on ~ '^[A-Za-z0-9_-]{40,64}$'),
    command_kind text NOT NULL CHECK (command_kind IN ('checklist','note','status_intent')),
    payload_ciphertext bytea NOT NULL CHECK (octet_length(payload_ciphertext) BETWEEN 29 AND 16384),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','synced','conflict','rejected')),
    result jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(result)='object'),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    UNIQUE (tenant_id,identity_id,idempotency_key),
    CONSTRAINT professional_offline_commands_order_sequence_unique
        UNIQUE (tenant_id,identity_id,order_id,sequence),
    FOREIGN KEY (session_id,identity_id)
        REFERENCES auth_sessions(id,phone_identity_id) ON DELETE RESTRICT,
    FOREIGN KEY (tenant_id,order_id)
        REFERENCES orders(tenant_id,id) ON DELETE RESTRICT,
    FOREIGN KEY (offer_id,order_id)
        REFERENCES dispatch_offers(id,order_id) ON DELETE RESTRICT,
    FOREIGN KEY (assignment_id,order_id,offer_id)
        REFERENCES dispatch_assignments(id,order_id,offer_id) ON DELETE RESTRICT,
    CHECK (
        (state='pending' AND completed_at IS NULL)
        OR (state IN ('synced','conflict','rejected') AND completed_at IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS professional_offline_commands_order_state_idx
    ON professional_offline_commands(tenant_id,identity_id,order_id,state,sequence);
CREATE INDEX IF NOT EXISTS professional_offline_commands_session_idx
    ON professional_offline_commands(session_id,created_at DESC);

CREATE OR REPLACE FUNCTION guard_professional_offline_command_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'professional offline command journal cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'professional offline command journal is append-only';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.identity_id IS DISTINCT FROM NEW.identity_id
       OR OLD.session_id IS DISTINCT FROM NEW.session_id
       OR OLD.order_id IS DISTINCT FROM NEW.order_id
       OR OLD.assignment_id IS DISTINCT FROM NEW.assignment_id
       OR OLD.offer_id IS DISTINCT FROM NEW.offer_id
       OR OLD.idempotency_key IS DISTINCT FROM NEW.idempotency_key
       OR OLD.payload_hash IS DISTINCT FROM NEW.payload_hash
       OR OLD.sequence IS DISTINCT FROM NEW.sequence
       OR OLD.depends_on IS DISTINCT FROM NEW.depends_on
       OR OLD.command_kind IS DISTINCT FROM NEW.command_kind
       OR OLD.payload_ciphertext IS DISTINCT FROM NEW.payload_ciphertext
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.state<>'pending'
       OR NEW.state NOT IN ('synced','conflict','rejected')
       OR NEW.completed_at IS NULL THEN
        RAISE EXCEPTION 'offline command identity/payload is immutable; only pending-to-terminal state is allowed';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS professional_offline_commands_guard ON professional_offline_commands;
CREATE TRIGGER professional_offline_commands_guard
BEFORE UPDATE OR DELETE ON professional_offline_commands
FOR EACH ROW EXECUTE FUNCTION guard_professional_offline_command_mutation();
DROP TRIGGER IF EXISTS professional_offline_commands_no_truncate ON professional_offline_commands;
CREATE TRIGGER professional_offline_commands_no_truncate
BEFORE TRUNCATE ON professional_offline_commands
FOR EACH STATEMENT EXECUTE FUNCTION guard_professional_offline_command_mutation();
