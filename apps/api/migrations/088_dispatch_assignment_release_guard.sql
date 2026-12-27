-- DISP-004: keep assignment facts immutable while allowing one durable release timestamp.
-- Migration 018's original trigger rejected every UPDATE. Migration 085 adds
-- released_at and the durable release table; this is the only permitted update.
CREATE OR REPLACE FUNCTION reject_dispatch_assignment_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'dispatch assignments cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.offer_id IS DISTINCT FROM OLD.offer_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'dispatch assignment facts are immutable';
    END IF;
    IF OLD.released_at IS NULL
       AND NEW.released_at IS NOT NULL
       AND EXISTS (
           SELECT 1 FROM dispatch_assignment_releases r
           WHERE r.assignment_id=OLD.id
             AND r.order_id=OLD.order_id
             AND r.provider_id=OLD.provider_id
             AND r.released_at=NEW.released_at
       ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'dispatch assignments are immutable except a matching durable release';
END $$;
