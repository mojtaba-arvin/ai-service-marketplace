-- Internal order lifecycle is deliberately separate from the public orders.status
-- enum and the order.state_changed outbox contract.
-- Serialize concurrent invocations and run legacy backfill only on first install.
SELECT pg_advisory_xact_lock(824713921734);
SELECT set_config(
    'app.order_lifecycle_backfill',
    CASE WHEN to_regclass(format('%I.%I', current_schema(), 'order_lifecycle_audit')) IS NULL THEN 'enabled' ELSE 'disabled' END,
    true
);
ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS internal_state text;

-- Deterministic legacy projection. Historical actor/reason values are not
-- reconstructed: the audit row below explicitly identifies this boundary.
UPDATE orders
SET internal_state = CASE status
    WHEN 'requested' THEN 'REQUESTED'
    WHEN 'accepted' THEN 'ACCEPTED'
    WHEN 'in_progress' THEN 'IN_PROGRESS'
    WHEN 'completed' THEN 'COMPLETED_BY_PRO'
    WHEN 'cancelled' THEN 'CANCELLED_SYSTEM'
    WHEN 'disputed' THEN 'DISPUTED'
    ELSE 'REQUESTED'
END
WHERE internal_state IS NULL
  AND current_setting('app.order_lifecycle_backfill',true)='enabled';

DO $block$
BEGIN
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'order_completion_approvals')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE orders o
            SET internal_state='CONFIRMED'
            WHERE o.status='completed' AND o.internal_state='COMPLETED_BY_PRO'
              AND EXISTS (
                  SELECT 1 FROM order_completion_approvals a
                  WHERE a.order_id=o.id
              )
        $sql$;
    END IF;
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'order_cancellations')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE orders o
            SET internal_state='CANCELLED_CUSTOMER'
            WHERE o.status='cancelled' AND o.internal_state='CANCELLED_SYSTEM'
              AND EXISTS (
                  SELECT 1 FROM order_cancellations c
                  WHERE c.order_id=o.id AND c.actor_role='customer'
              )
        $sql$;
    END IF;
END $block$;

DO $block$
BEGIN
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'quote_variations')) IS NOT NULL
       AND to_regclass(format('%I.%I', current_schema(), 'quote_variation_decisions')) IS NOT NULL
       AND to_regclass(format('%I.%I', current_schema(), 'inspection_quotes')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE orders o
            SET internal_state='VARIATION_PENDING'
            WHERE o.status IN ('accepted','in_progress')
              AND o.internal_state IN ('ACCEPTED','IN_PROGRESS')
              AND EXISTS (
                  SELECT 1
                  FROM inspection_quotes q
                  JOIN quote_variations v ON v.quote_id=q.id
                  WHERE q.order_id=o.id
                    AND NOT EXISTS (
                        SELECT 1 FROM quote_variation_decisions d
                        WHERE d.variation_id=v.id
                    )
              )
        $sql$;
    END IF;
END $block$;

DO $block$
BEGIN
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'dispatch_offers')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE orders o
            SET internal_state='OFFERED'
            WHERE o.status='requested' AND o.internal_state='REQUESTED'
              AND EXISTS (
                  SELECT 1 FROM dispatch_offers off
                  WHERE off.order_id=o.id
                    AND off.status IN ('offered','pending')
                    AND off.expires_at>now()
              )
        $sql$;
    END IF;
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'dispatch_assignment_releases')) IS NOT NULL
       AND EXISTS (
           SELECT 1 FROM pg_attribute
           WHERE attrelid=to_regclass('orders')
             AND attname='assigned_provider_id' AND NOT attisdropped
       ) THEN
        EXECUTE $sql$
            UPDATE orders o
            SET internal_state='MATCHING'
            WHERE o.status='accepted' AND o.internal_state='ACCEPTED'
              AND o.assigned_provider_id IS NULL
              AND EXISTS (
                  SELECT 1 FROM dispatch_assignment_releases r
                  WHERE r.order_id=o.id AND r.tenant_id=o.tenant_id
              )
        $sql$;
    END IF;
END $block$;
ALTER TABLE orders ALTER COLUMN internal_state SET NOT NULL;
ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_internal_state_allowed;
ALTER TABLE orders
    ADD CONSTRAINT orders_internal_state_allowed CHECK (
        internal_state IN (
            'DRAFT','REQUESTED','MATCHING','OFFERED','ACCEPTED','EN_ROUTE','ARRIVED',
            'IN_PROGRESS','VARIATION_PENDING','COMPLETED_BY_PRO','CONFIRMED',
            'AUTO_CONFIRMED','SETTLED','DISPUTED','RESOLVED',
            'CANCELLED_CUSTOMER','CANCELLED_PROFESSIONAL','CANCELLED_OPERATOR','CANCELLED_SYSTEM'
        )
    );

CREATE TABLE IF NOT EXISTS order_lifecycle_audit (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) > 0),
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    from_state text,
    to_state text NOT NULL,
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_role text NOT NULL CHECK (actor_role IN ('customer','professional','operator','support','system')),
    reason_code text NOT NULL CHECK (reason_code ~ '^[a-z][a-z0-9_]{1,63}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (from_state IS NULL OR from_state IN (
        'DRAFT','REQUESTED','MATCHING','OFFERED','ACCEPTED','EN_ROUTE','ARRIVED',
        'IN_PROGRESS','VARIATION_PENDING','COMPLETED_BY_PRO','CONFIRMED',
        'AUTO_CONFIRMED','SETTLED','DISPUTED','RESOLVED',
        'CANCELLED_CUSTOMER','CANCELLED_PROFESSIONAL','CANCELLED_OPERATOR','CANCELLED_SYSTEM'
    )),
    CHECK (to_state IN (
        'DRAFT','REQUESTED','MATCHING','OFFERED','ACCEPTED','EN_ROUTE','ARRIVED',
        'IN_PROGRESS','VARIATION_PENDING','COMPLETED_BY_PRO','CONFIRMED',
        'AUTO_CONFIRMED','SETTLED','DISPUTED','RESOLVED',
        'CANCELLED_CUSTOMER','CANCELLED_PROFESSIONAL','CANCELLED_OPERATOR','CANCELLED_SYSTEM'
    ))
);

CREATE INDEX IF NOT EXISTS order_lifecycle_audit_tenant_order_idx
    ON order_lifecycle_audit(tenant_id,order_id,id);

-- A legacy row without a tenant cannot safely receive a tenant-scoped audit
-- record. It still gets a deterministic internal_state; the missing audit
-- history is an explicit pre-tenant backfill boundary, not a guessed tenant.
INSERT INTO order_lifecycle_audit(
    tenant_id,order_id,from_state,to_state,actor_identity_id,actor_role,reason_code,created_at
)
SELECT o.tenant_id,o.id,
       CASE
           WHEN o.internal_state='VARIATION_PENDING' THEN
               CASE o.status WHEN 'accepted' THEN 'ACCEPTED' WHEN 'in_progress' THEN 'IN_PROGRESS' ELSE NULL END
           WHEN o.internal_state='OFFERED' THEN 'MATCHING'
           WHEN o.internal_state='MATCHING' AND o.status='accepted' THEN 'ACCEPTED'
           ELSE NULL
       END,
       o.internal_state,NULL,'system','legacy_backfill',o.created_at
FROM orders o
WHERE current_setting('app.order_lifecycle_backfill',true)='enabled'
   AND o.tenant_id IS NOT NULL AND btrim(o.tenant_id)<>''
  AND NOT EXISTS (
      SELECT 1 FROM order_lifecycle_audit a
      WHERE a.order_id=o.id
  );

-- Preserve historical actor and timestamp evidence where the legacy tables have it.
DO $block$
BEGIN
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'order_completion_approvals')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE order_lifecycle_audit a
            SET from_state='COMPLETED_BY_PRO', actor_identity_id=ca.customer_identity_id, actor_role='customer',
                reason_code='legacy_completion_approval', created_at=ca.approved_at
            FROM order_completion_approvals ca
            WHERE a.order_id=ca.order_id AND a.to_state='CONFIRMED' AND a.reason_code='legacy_backfill'
        $sql$;
    END IF;
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'order_cancellations')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE order_lifecycle_audit a
            SET from_state=CASE c.from_status WHEN 'requested' THEN 'REQUESTED' WHEN 'accepted' THEN 'ACCEPTED' WHEN 'in_progress' THEN 'IN_PROGRESS' ELSE NULL END,
                actor_identity_id=c.actor_identity_id, actor_role='customer',
                reason_code='legacy_cancellation_evidence', created_at=c.created_at
            FROM order_cancellations c
            WHERE a.order_id=c.order_id AND a.to_state='CANCELLED_CUSTOMER' AND a.reason_code='legacy_backfill'
        $sql$;
    END IF;
    IF current_setting('app.order_lifecycle_backfill',true)='enabled'
       AND to_regclass(format('%I.%I', current_schema(), 'quote_variations')) IS NOT NULL
       AND to_regclass(format('%I.%I', current_schema(), 'quote_variation_decisions')) IS NOT NULL
       AND to_regclass(format('%I.%I', current_schema(), 'inspection_quotes')) IS NOT NULL THEN
        EXECUTE $sql$
            UPDATE order_lifecycle_audit a
            SET actor_identity_id=(
                    SELECT v.created_by_identity_id FROM inspection_quotes q
                    JOIN quote_variations v ON v.quote_id=q.id
                    WHERE q.order_id=a.order_id AND NOT EXISTS (
                        SELECT 1 FROM quote_variation_decisions d WHERE d.variation_id=v.id
                    ) ORDER BY v.created_at DESC LIMIT 1
                ),
                actor_role='professional', reason_code='legacy_variation_pending',
                created_at=(
                    SELECT v.created_at FROM inspection_quotes q
                    JOIN quote_variations v ON v.quote_id=q.id
                    WHERE q.order_id=a.order_id AND NOT EXISTS (
                        SELECT 1 FROM quote_variation_decisions d WHERE d.variation_id=v.id
                    ) ORDER BY v.created_at DESC LIMIT 1
                )
            WHERE a.to_state='VARIATION_PENDING' AND a.reason_code='legacy_backfill'
        $sql$;
    END IF;
END $block$;
-- New legacy-compatible inserts receive an internal projection immediately.
-- Actor/audit provenance is appended by the transaction helper after the insert.
CREATE OR REPLACE FUNCTION initialize_order_internal_state() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
    projected_state text;
BEGIN
    projected_state := CASE NEW.status
        WHEN 'requested' THEN 'REQUESTED'
        WHEN 'accepted' THEN 'ACCEPTED'
        WHEN 'in_progress' THEN 'IN_PROGRESS'
        WHEN 'completed' THEN 'COMPLETED_BY_PRO'
        WHEN 'cancelled' THEN 'CANCELLED_SYSTEM'
        WHEN 'disputed' THEN 'DISPUTED'
        ELSE 'REQUESTED'
    END;
    IF NEW.internal_state IS NULL THEN
        NEW.internal_state := projected_state;
    ELSIF NEW.internal_state <> projected_state THEN
        RAISE EXCEPTION 'new orders must begin in their legacy-compatible lifecycle state';
    END IF;
    RETURN NEW;
END $fn$;

DROP TRIGGER IF EXISTS orders_internal_state_initialize ON orders;
CREATE TRIGGER orders_internal_state_initialize
BEFORE INSERT ON orders
FOR EACH ROW EXECUTE FUNCTION initialize_order_internal_state();

CREATE OR REPLACE FUNCTION guard_order_internal_state_update() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    IF OLD.internal_state IS DISTINCT FROM NEW.internal_state
       AND (
           current_setting('app.order_lifecycle_transition',true) IS DISTINCT FROM 'enabled'
           OR NEW.tenant_id IS DISTINCT FROM current_setting('app.order_lifecycle_tenant_id',true)
           OR current_setting('app.order_lifecycle_actor_role',true) IS NULL
           OR current_setting('app.order_lifecycle_reason',true) IS NULL
       ) THEN
        RAISE EXCEPTION 'internal order lifecycle state must use the guarded transition helper';
    END IF;
    RETURN NEW;
END $fn$;

DROP TRIGGER IF EXISTS orders_internal_state_guard ON orders;
CREATE TRIGGER orders_internal_state_guard
BEFORE UPDATE OF internal_state ON orders
FOR EACH ROW EXECUTE FUNCTION guard_order_internal_state_update();

CREATE OR REPLACE FUNCTION guard_order_lifecycle_audit_insert() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    IF current_setting('app.order_lifecycle_transition',true) IS DISTINCT FROM 'enabled'
       OR NEW.tenant_id IS DISTINCT FROM current_setting('app.order_lifecycle_tenant_id',true)
       OR COALESCE(NEW.actor_identity_id,'') IS DISTINCT FROM COALESCE(current_setting('app.order_lifecycle_actor_id',true),'')
       OR NEW.actor_role IS DISTINCT FROM current_setting('app.order_lifecycle_actor_role',true)
       OR COALESCE(NEW.from_state,'') IS DISTINCT FROM COALESCE(current_setting('app.order_lifecycle_from_state',true),'')
       OR NEW.reason_code IS DISTINCT FROM current_setting('app.order_lifecycle_reason',true) THEN
        RAISE EXCEPTION 'order lifecycle audit rows must be written by the guarded transition helper';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM orders o
        WHERE o.id=NEW.order_id AND o.tenant_id=NEW.tenant_id
          AND o.internal_state=NEW.to_state
    ) THEN
        RAISE EXCEPTION 'order lifecycle audit target must match the order internal state';
    END IF;
    RETURN NEW;
END $fn$;

DROP TRIGGER IF EXISTS order_lifecycle_audit_insert_guard ON order_lifecycle_audit;
CREATE TRIGGER order_lifecycle_audit_insert_guard
BEFORE INSERT ON order_lifecycle_audit
FOR EACH ROW EXECUTE FUNCTION guard_order_lifecycle_audit_insert();

CREATE OR REPLACE FUNCTION guard_order_lifecycle_audit_mutation() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    RAISE EXCEPTION 'order lifecycle audit history is immutable';
END $fn$;

DROP TRIGGER IF EXISTS order_lifecycle_audit_immutable ON order_lifecycle_audit;
CREATE TRIGGER order_lifecycle_audit_immutable
BEFORE UPDATE OR DELETE ON order_lifecycle_audit
FOR EACH ROW EXECUTE FUNCTION guard_order_lifecycle_audit_mutation();

CREATE OR REPLACE FUNCTION reject_order_lifecycle_audit_truncate() RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    RAISE EXCEPTION 'order lifecycle audit history cannot be truncated';
END $fn$;

DROP TRIGGER IF EXISTS order_lifecycle_audit_no_truncate ON order_lifecycle_audit;
CREATE TRIGGER order_lifecycle_audit_no_truncate
BEFORE TRUNCATE ON order_lifecycle_audit
FOR EACH STATEMENT EXECUTE FUNCTION reject_order_lifecycle_audit_truncate();
