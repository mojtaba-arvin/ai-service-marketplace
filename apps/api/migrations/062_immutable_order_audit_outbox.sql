-- Preserve the immutable identity and payload of every transactional outbox event.
-- Delivery workers may update lease/retry/publication metadata only.
CREATE OR REPLACE FUNCTION guard_outbox_event_immutability() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'outbox events cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.aggregate_type IS DISTINCT FROM NEW.aggregate_type
       OR OLD.aggregate_id IS DISTINCT FROM NEW.aggregate_id
       OR OLD.event_type IS DISTINCT FROM NEW.event_type
       OR OLD.payload IS DISTINCT FROM NEW.payload
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'outbox event identity and payload are immutable';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS outbox_events_immutable ON outbox_events;
CREATE TRIGGER outbox_events_immutable
BEFORE UPDATE OR DELETE ON outbox_events
FOR EACH ROW EXECUTE FUNCTION guard_outbox_event_immutability();

CREATE OR REPLACE FUNCTION reject_outbox_event_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'outbox event history cannot be truncated';
END $$;

DROP TRIGGER IF EXISTS outbox_events_no_truncate ON outbox_events;
CREATE TRIGGER outbox_events_no_truncate
BEFORE TRUNCATE ON outbox_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_outbox_event_truncate();

-- Row-level UPDATE/DELETE triggers do not protect against TRUNCATE.
CREATE OR REPLACE FUNCTION reject_operator_permission_event_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'operator permission event history cannot be truncated';
END $$;

DROP TRIGGER IF EXISTS operator_permission_events_no_truncate ON operator_permission_events;
CREATE TRIGGER operator_permission_events_no_truncate
BEFORE TRUNCATE ON operator_permission_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_operator_permission_event_truncate();
