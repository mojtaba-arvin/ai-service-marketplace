-- MSG-004 persistence foundation.
-- No default contact channels, retention duration, support grant or transport provider
-- is introduced. Application writes require an explicit transaction-local context.
CREATE TABLE IF NOT EXISTS order_chat_messages (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    order_state_version text NOT NULL CHECK (length(btrim(order_state_version)) BETWEEN 1 AND 120),
    sender_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    sender_role text NOT NULL CHECK (sender_role IN ('customer','professional')),
    client_message_id text NOT NULL CHECK (client_message_id ~ '^[A-Za-z0-9._:-]{8,128}$'),
    payload_sha256 text NOT NULL CHECK (payload_sha256 ~ '^[0-9a-f]{64}$'),
    body text NOT NULL CHECK (
        length(btrim(body)) BETWEEN 1 AND 4000
        AND octet_length(body) <= 16384
    ),
    contact_redacted boolean NOT NULL DEFAULT false,
    redaction_reasons text[] NOT NULL DEFAULT '{}',
    retention_policy_version text NOT NULL CHECK (length(btrim(retention_policy_version)) BETWEEN 1 AND 120),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at),
    UNIQUE (tenant_id, order_id, sender_identity_id, client_message_id)
);

CREATE INDEX IF NOT EXISTS order_chat_messages_history_idx
    ON order_chat_messages (tenant_id, order_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS order_chat_messages_expiry_idx
    ON order_chat_messages (expires_at);

CREATE TABLE IF NOT EXISTS order_chat_audit_events (
    event_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    order_state_version text NOT NULL CHECK (length(btrim(order_state_version)) BETWEEN 1 AND 120),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_role text NOT NULL CHECK (actor_role IN ('customer','professional')),
    message_id text,
    action text NOT NULL CHECK (action IN ('message_send','message_history_read')),
    outcome text NOT NULL CHECK (outcome IN ('accepted','redacted','replayed','conflict','success')),
    reason_code text NOT NULL CHECK (reason_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS order_chat_audit_scope_idx
    ON order_chat_audit_events (tenant_id, order_id, created_at DESC, event_id DESC);
CREATE INDEX IF NOT EXISTS order_chat_audit_actor_idx
    ON order_chat_audit_events (tenant_id, actor_identity_id, created_at DESC, event_id DESC);

CREATE OR REPLACE FUNCTION guard_order_chat_message_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('app.order_chat_write', true) IS DISTINCT FROM 'enabled' THEN
        RAISE EXCEPTION 'order chat message insert requires the chat service write context';
    END IF;
    IF current_setting('app.order_chat_tenant_id', true) IS DISTINCT FROM NEW.tenant_id
       OR current_setting('app.order_chat_actor_id', true) IS DISTINCT FROM NEW.sender_identity_id
       OR current_setting('app.order_chat_actor_role', true) IS DISTINCT FROM NEW.sender_role THEN
        RAISE EXCEPTION 'order chat message does not match the authenticated transaction context';
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION guard_order_chat_message_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE'
       AND current_setting('app.order_chat_retention_cleanup', true) = 'enabled' THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'order chat messages are immutable outside approved retention cleanup';
END;
$$;

CREATE OR REPLACE FUNCTION guard_order_chat_audit_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('app.order_chat_audit_write', true) IS DISTINCT FROM 'enabled' THEN
        RAISE EXCEPTION 'order chat audit insert requires the chat service audit context';
    END IF;
    IF current_setting('app.order_chat_tenant_id', true) IS DISTINCT FROM NEW.tenant_id
       OR current_setting('app.order_chat_actor_id', true) IS DISTINCT FROM NEW.actor_identity_id
       OR current_setting('app.order_chat_actor_role', true) IS DISTINCT FROM NEW.actor_role THEN
        RAISE EXCEPTION 'order chat audit event does not match the authenticated transaction context';
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION reject_order_chat_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order chat audit events are append-only';
END;
$$;

DROP TRIGGER IF EXISTS order_chat_messages_insert_guard ON order_chat_messages;
CREATE TRIGGER order_chat_messages_insert_guard
    BEFORE INSERT ON order_chat_messages
    FOR EACH ROW EXECUTE FUNCTION guard_order_chat_message_insert();
DROP TRIGGER IF EXISTS order_chat_messages_immutable ON order_chat_messages;
CREATE TRIGGER order_chat_messages_immutable
    BEFORE UPDATE OR DELETE ON order_chat_messages
    FOR EACH ROW EXECUTE FUNCTION guard_order_chat_message_mutation();
DROP TRIGGER IF EXISTS order_chat_messages_no_truncate ON order_chat_messages;
CREATE TRIGGER order_chat_messages_no_truncate
    BEFORE TRUNCATE ON order_chat_messages
    FOR EACH STATEMENT EXECUTE FUNCTION guard_order_chat_message_mutation();

DROP TRIGGER IF EXISTS order_chat_audit_insert_guard ON order_chat_audit_events;
CREATE TRIGGER order_chat_audit_insert_guard
    BEFORE INSERT ON order_chat_audit_events
    FOR EACH ROW EXECUTE FUNCTION guard_order_chat_audit_insert();
DROP TRIGGER IF EXISTS order_chat_audit_events_immutable ON order_chat_audit_events;
CREATE TRIGGER order_chat_audit_events_immutable
    BEFORE UPDATE OR DELETE ON order_chat_audit_events
    FOR EACH ROW EXECUTE FUNCTION reject_order_chat_audit_mutation();
DROP TRIGGER IF EXISTS order_chat_audit_events_no_truncate ON order_chat_audit_events;
CREATE TRIGGER order_chat_audit_events_no_truncate
    BEFORE TRUNCATE ON order_chat_audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_chat_audit_mutation();

COMMENT ON TABLE order_chat_messages IS
    'Tenant/order-scoped immutable message records. Contact filtering and retention policy are explicit application inputs.';
COMMENT ON TABLE order_chat_audit_events IS
    'Append-only metadata-only order chat access/send audit; message bodies and raw contact values are never stored here.';
