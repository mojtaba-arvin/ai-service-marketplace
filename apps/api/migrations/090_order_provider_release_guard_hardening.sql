-- DISP-004: harden release-backed unassignment against stale release evidence.
-- A release authorizes clearing only its exact released assignment, and never
-- while a newer active assignment for the same order/provider exists.
CREATE OR REPLACE FUNCTION guard_order_provider_assignment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.assigned_provider_id IS NOT NULL
       AND NEW.assigned_provider_id IS DISTINCT FROM OLD.assigned_provider_id THEN
        IF NEW.assigned_provider_id IS NULL
           AND EXISTS (
               SELECT 1 FROM dispatch_assignment_releases rel
               JOIN dispatch_assignments released ON released.id=rel.assignment_id
               WHERE rel.order_id=OLD.id
                 AND rel.tenant_id=OLD.tenant_id
                 AND rel.provider_id=OLD.assigned_provider_id
                 AND released.order_id=OLD.id
                 AND released.provider_id=OLD.assigned_provider_id
                 AND released.released_at=rel.released_at
                 AND NOT EXISTS (
                     SELECT 1 FROM dispatch_assignments active
                     WHERE active.order_id=OLD.id
                       AND active.provider_id=OLD.assigned_provider_id
                       AND active.released_at IS NULL
                 )
           ) THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'provider assignment is immutable once accepted without a matching current durable release';
    END IF;
    IF NEW.assigned_provider_id IS DISTINCT FROM OLD.assigned_provider_id
       AND NEW.assigned_provider_id IS NOT NULL
       AND NOT EXISTS (
           SELECT 1 FROM dispatch_assignments a
           WHERE a.order_id=OLD.id AND a.provider_id=NEW.assigned_provider_id
             AND a.released_at IS NULL
       ) THEN
        RAISE EXCEPTION 'order provider assignment requires an active dispatch assignment';
    END IF;
    RETURN NEW;
END $$;
