-- DISP-004: reapply the durable reassignment release guard for databases
-- where the strategy tables already exist but the migration-017 trigger body
-- predates the durable dispatch_assignment_releases condition.
CREATE OR REPLACE FUNCTION guard_provider_booking_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'provider bookings cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id OR NEW.start_at IS DISTINCT FROM OLD.start_at
       OR NEW.end_at IS DISTINCT FROM OLD.end_at OR NEW.timezone IS DISTINCT FROM OLD.timezone
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'provider booking reservation fields are immutable';
    END IF;
    IF OLD.status='booked' AND NEW.status='cancelled'
       AND (
           EXISTS(SELECT 1 FROM order_cancellations c WHERE c.order_id=OLD.order_id)
           OR EXISTS(
               SELECT 1 FROM dispatch_assignment_releases r
               WHERE r.booking_id=OLD.id AND r.order_id=OLD.order_id AND r.provider_id=OLD.provider_id
           )
       ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'provider booking may only be released by cancellation or a durable dispatch release';
END $$;
