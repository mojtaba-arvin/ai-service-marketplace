CREATE TABLE IF NOT EXISTS growth_recurrence_policies (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    subscription_id text NOT NULL,
    customer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    policy_reference text NOT NULL CHECK (length(btrim(policy_reference)) BETWEEN 1 AND 120),
    policy_version integer NOT NULL CHECK (policy_version > 0),
    interval_unit text NOT NULL CHECK (interval_unit IN ('day','week','month','year')),
    interval_count integer NOT NULL CHECK (interval_count > 0),
    time_zone text NOT NULL CHECK (length(btrim(time_zone)) BETWEEN 1 AND 80),
    anchor_at timestamptz NOT NULL,
    consent_market_id text NOT NULL CHECK (consent_market_id ~ '^[A-Z]{2,8}$'),
    consent_locale text NOT NULL CHECK (consent_locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    consent_purpose text NOT NULL CHECK (consent_purpose ~ '^[a-z][a-z0-9._-]{0,63}$'),
    policy_sha256 bytea NOT NULL CHECK (octet_length(policy_sha256) = 32),
    approved_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    approved_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, subscription_id, policy_reference, policy_version),
    UNIQUE (id, tenant_id, subscription_id),
    CHECK (approved_by_identity_id = customer_identity_id)
);

CREATE INDEX IF NOT EXISTS growth_recurrence_policies_subscription_idx
    ON growth_recurrence_policies(tenant_id, subscription_id, policy_version DESC);

CREATE OR REPLACE FUNCTION validate_growth_recurrence_policy() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_customer text;
    subscription_state text;
    package_market text;
BEGIN
    SELECT s.customer_identity_id, s.state, p.market_code
      INTO subscription_customer, subscription_state, package_market
      FROM service_subscriptions s
      JOIN service_subscription_snapshots snapshot
        ON snapshot.subscription_id = s.id AND snapshot.tenant_id = s.tenant_id
      JOIN service_packages p ON p.id = snapshot.package_id
     WHERE s.id = NEW.subscription_id AND s.tenant_id = NEW.tenant_id
     FOR UPDATE OF s;

    IF NOT FOUND
       OR subscription_state <> 'active'
       OR subscription_customer IS DISTINCT FROM NEW.customer_identity_id
       OR NEW.approved_by_identity_id IS DISTINCT FROM subscription_customer
       OR package_market IS DISTINCT FROM NEW.consent_market_id
       OR NEW.approved_at > now() THEN
        RAISE EXCEPTION 'recurrence policy must be approved by the active subscription customer for its exact market';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_recurrence_policies_validate ON growth_recurrence_policies;
CREATE TRIGGER growth_recurrence_policies_validate
BEFORE INSERT ON growth_recurrence_policies
FOR EACH ROW EXECUTE FUNCTION validate_growth_recurrence_policy();

CREATE OR REPLACE FUNCTION reject_growth_recurrence_policy_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth recurrence policies are immutable customer approvals';
END $$;

DROP TRIGGER IF EXISTS growth_recurrence_policies_immutable ON growth_recurrence_policies;
CREATE TRIGGER growth_recurrence_policies_immutable
BEFORE UPDATE OR DELETE ON growth_recurrence_policies
FOR EACH ROW EXECUTE FUNCTION reject_growth_recurrence_policy_mutation();

DROP TRIGGER IF EXISTS growth_recurrence_policies_no_truncate ON growth_recurrence_policies;
CREATE TRIGGER growth_recurrence_policies_no_truncate
BEFORE TRUNCATE ON growth_recurrence_policies
FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_recurrence_policy_mutation();

CREATE TABLE IF NOT EXISTS growth_schedule_cursors (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    subscription_id text NOT NULL,
    policy_id text NOT NULL,
    anchor_at timestamptz NOT NULL,
    next_ordinal bigint NOT NULL CHECK (next_ordinal > 0),
    next_scheduled_at timestamptz NOT NULL CHECK (next_scheduled_at > anchor_at),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (policy_id, tenant_id, subscription_id)
        REFERENCES growth_recurrence_policies(id, tenant_id, subscription_id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, subscription_id)
);

CREATE INDEX IF NOT EXISTS growth_schedule_cursors_due_idx
    ON growth_schedule_cursors(next_scheduled_at, subscription_id);

CREATE OR REPLACE FUNCTION validate_growth_schedule_cursor_insert() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    policy_anchor timestamptz;
BEGIN
    SELECT anchor_at INTO policy_anchor
      FROM growth_recurrence_policies
     WHERE id = NEW.policy_id
       AND tenant_id = NEW.tenant_id
       AND subscription_id = NEW.subscription_id;
    IF NOT FOUND OR NEW.next_ordinal <> 1 OR NEW.anchor_at IS DISTINCT FROM policy_anchor THEN
        RAISE EXCEPTION 'growth schedule cursor must start at ordinal one and the approved policy anchor';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_schedule_cursors_validate_insert ON growth_schedule_cursors;
CREATE TRIGGER growth_schedule_cursors_validate_insert
BEFORE INSERT ON growth_schedule_cursors
FOR EACH ROW EXECUTE FUNCTION validate_growth_schedule_cursor_insert();

CREATE OR REPLACE FUNCTION guard_growth_schedule_cursor_update() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    occurrence_status text;
    occurrence_order_id text;
    occurrence_scheduled_at timestamptz;
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.subscription_id IS DISTINCT FROM OLD.subscription_id
       OR NEW.policy_id IS DISTINCT FROM OLD.policy_id
       OR NEW.anchor_at IS DISTINCT FROM OLD.anchor_at
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'growth schedule cursor identity and anchor are immutable';
    END IF;

    IF NEW.next_ordinal = OLD.next_ordinal THEN
        IF NEW.next_scheduled_at IS DISTINCT FROM OLD.next_scheduled_at THEN
            RAISE EXCEPTION 'growth schedule cursor instant cannot change without a created occurrence';
        END IF;
    ELSIF NEW.next_ordinal = OLD.next_ordinal + 1 THEN
        SELECT status, order_id, scheduled_at
          INTO occurrence_status, occurrence_order_id, occurrence_scheduled_at
          FROM growth_occurrences
         WHERE tenant_id = OLD.tenant_id
           AND subscription_id = OLD.subscription_id
           AND policy_id = OLD.policy_id
           AND ordinal = OLD.next_ordinal;
        IF NOT FOUND
           OR occurrence_status <> 'created'
           OR occurrence_order_id IS NULL
           OR occurrence_scheduled_at IS DISTINCT FROM OLD.next_scheduled_at
           OR NEW.next_scheduled_at <= OLD.next_scheduled_at THEN
            RAISE EXCEPTION 'growth cursor advances only after the exact current occurrence created an order';
        END IF;
    ELSE
        RAISE EXCEPTION 'growth schedule cursor must advance by exactly one ordinal';
    END IF;

    NEW.updated_at := now();
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_schedule_cursors_guard_update ON growth_schedule_cursors;
CREATE TRIGGER growth_schedule_cursors_guard_update
BEFORE UPDATE ON growth_schedule_cursors
FOR EACH ROW EXECUTE FUNCTION guard_growth_schedule_cursor_update();

CREATE OR REPLACE FUNCTION reject_growth_schedule_cursor_delete() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth schedule cursors are durable lifecycle state';
END $$;

DROP TRIGGER IF EXISTS growth_schedule_cursors_no_delete ON growth_schedule_cursors;
CREATE TRIGGER growth_schedule_cursors_no_delete
BEFORE DELETE ON growth_schedule_cursors
FOR EACH ROW EXECUTE FUNCTION reject_growth_schedule_cursor_delete();

DROP TRIGGER IF EXISTS growth_schedule_cursors_no_truncate ON growth_schedule_cursors;
CREATE TRIGGER growth_schedule_cursors_no_truncate
BEFORE TRUNCATE ON growth_schedule_cursors
FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_schedule_cursor_delete();

CREATE TABLE IF NOT EXISTS growth_occurrences (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    subscription_id text NOT NULL,
    policy_id text NOT NULL,
    ordinal bigint NOT NULL CHECK (ordinal > 0),
    scheduled_at timestamptz NOT NULL,
    idempotency_key text NOT NULL UNIQUE CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    status text NOT NULL CHECK (status IN ('pending','processing','created','retryable_failed','terminal_failed','consent_blocked')),
    order_id text UNIQUE REFERENCES orders(id) ON DELETE RESTRICT,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at timestamptz,
    last_error_code text CHECK (last_error_code IS NULL OR length(btrim(last_error_code)) BETWEEN 1 AND 120),
    last_attempt_at timestamptz,
    lease_owner text,
    lease_expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (policy_id, tenant_id, subscription_id)
        REFERENCES growth_recurrence_policies(id, tenant_id, subscription_id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, subscription_id, policy_id, ordinal),
    CHECK ((status = 'created' AND order_id IS NOT NULL) OR (status <> 'created' AND order_id IS NULL)),
    CHECK ((status = 'retryable_failed' AND next_attempt_at IS NOT NULL) OR (status <> 'retryable_failed' AND next_attempt_at IS NULL)),
    CHECK ((status = 'processing' AND lease_owner IS NOT NULL AND lease_expires_at IS NOT NULL) OR (status <> 'processing' AND lease_owner IS NULL AND lease_expires_at IS NULL))
);

CREATE INDEX IF NOT EXISTS growth_occurrences_retry_idx
    ON growth_occurrences(status, next_attempt_at, scheduled_at)
    WHERE status IN ('pending','processing','retryable_failed','consent_blocked');

CREATE OR REPLACE FUNCTION validate_growth_occurrence_insert() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    cursor_ordinal bigint;
    cursor_instant timestamptz;
BEGIN
    SELECT next_ordinal, next_scheduled_at
      INTO cursor_ordinal, cursor_instant
      FROM growth_schedule_cursors
     WHERE tenant_id = NEW.tenant_id
       AND subscription_id = NEW.subscription_id
       AND policy_id = NEW.policy_id
     FOR UPDATE;
    IF NOT FOUND
       OR NEW.ordinal IS DISTINCT FROM cursor_ordinal
       OR NEW.scheduled_at IS DISTINCT FROM cursor_instant
       OR NEW.status <> 'pending'
       OR NEW.order_id IS NOT NULL
       OR NEW.attempt_count <> 0 THEN
        RAISE EXCEPTION 'growth occurrence must match the exact current pending cursor';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_occurrences_validate_insert ON growth_occurrences;
CREATE TRIGGER growth_occurrences_validate_insert
BEFORE INSERT ON growth_occurrences
FOR EACH ROW EXECUTE FUNCTION validate_growth_occurrence_insert();

CREATE OR REPLACE FUNCTION guard_growth_occurrence_update() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_customer text;
    subscription_price_version text;
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.subscription_id IS DISTINCT FROM OLD.subscription_id
       OR NEW.policy_id IS DISTINCT FROM OLD.policy_id
       OR NEW.ordinal IS DISTINCT FROM OLD.ordinal
       OR NEW.scheduled_at IS DISTINCT FROM OLD.scheduled_at
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'growth occurrence identity is immutable';
    END IF;

    IF NEW.attempt_count < OLD.attempt_count THEN
        RAISE EXCEPTION 'growth occurrence attempt count cannot decrease';
    END IF;

    IF OLD.status IN ('created','terminal_failed') AND NEW.status IS DISTINCT FROM OLD.status THEN
        RAISE EXCEPTION 'created and terminal growth occurrences are terminal';
    END IF;

    IF OLD.status = 'pending' AND NEW.status NOT IN ('pending','processing') THEN
        RAISE EXCEPTION 'invalid growth occurrence state transition';
    END IF;
    IF OLD.status = 'retryable_failed' AND NEW.status NOT IN ('processing','retryable_failed') THEN
        RAISE EXCEPTION 'invalid growth occurrence retry transition';
    END IF;
    IF OLD.status = 'processing' AND NEW.status NOT IN ('processing','created','retryable_failed','terminal_failed','consent_blocked') THEN
        RAISE EXCEPTION 'invalid growth occurrence processing transition';
    END IF;
    IF OLD.status = 'consent_blocked' AND NEW.status NOT IN ('pending','consent_blocked','terminal_failed') THEN
        RAISE EXCEPTION 'invalid growth occurrence consent transition';
    END IF;

    IF NEW.status = 'processing' THEN
        IF NEW.lease_owner IS NULL OR length(btrim(NEW.lease_owner)) = 0
           OR NEW.lease_expires_at IS NULL OR NEW.lease_expires_at <= now()
           OR NEW.attempt_count <> OLD.attempt_count + 1 THEN
            RAISE EXCEPTION 'processing occurrence requires a future lease and exactly one new attempt';
        END IF;
    ELSIF NEW.lease_owner IS NOT NULL OR NEW.lease_expires_at IS NOT NULL THEN
        RAISE EXCEPTION 'non-processing occurrence cannot retain a worker lease';
    END IF;

    IF NEW.order_id IS DISTINCT FROM OLD.order_id AND OLD.order_id IS NOT NULL THEN
        RAISE EXCEPTION 'growth occurrence order binding is immutable once set';
    END IF;

    IF NEW.status = 'created' THEN
        IF OLD.status <> 'processing' OR OLD.lease_owner IS NULL THEN
            RAISE EXCEPTION 'only a leased processing occurrence may become created';
        END IF;
        SELECT s.customer_identity_id, snapshot.price_version_id
          INTO subscription_customer, subscription_price_version
          FROM service_subscriptions s
          JOIN service_subscription_snapshots snapshot
            ON snapshot.subscription_id = s.id AND snapshot.tenant_id = s.tenant_id
         WHERE s.id = NEW.subscription_id AND s.tenant_id = NEW.tenant_id;
        IF NOT FOUND OR NEW.order_id IS NULL OR NOT EXISTS (
            SELECT 1 FROM orders o
             WHERE o.id = NEW.order_id
               AND o.tenant_id = NEW.tenant_id
               AND o.customer_id = subscription_customer
               AND o.idempotency_key = NEW.idempotency_key
               AND o.price_version_id = subscription_price_version
        ) THEN
            RAISE EXCEPTION 'created growth occurrence must bind an order for the same tenant and subscription customer';
        END IF;
    ELSIF NEW.order_id IS NOT NULL THEN
        RAISE EXCEPTION 'only a created growth occurrence may bind an order';
    END IF;

    NEW.updated_at := now();
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_occurrences_guard_update ON growth_occurrences;
CREATE TRIGGER growth_occurrences_guard_update
BEFORE UPDATE ON growth_occurrences
FOR EACH ROW EXECUTE FUNCTION guard_growth_occurrence_update();

CREATE OR REPLACE FUNCTION reject_growth_occurrence_delete() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth occurrences are durable idempotency and audit state';
END $$;

DROP TRIGGER IF EXISTS growth_occurrences_no_delete ON growth_occurrences;
CREATE TRIGGER growth_occurrences_no_delete
BEFORE DELETE ON growth_occurrences
FOR EACH ROW EXECUTE FUNCTION reject_growth_occurrence_delete();

DROP TRIGGER IF EXISTS growth_occurrences_no_truncate ON growth_occurrences;
CREATE TRIGGER growth_occurrences_no_truncate
BEFORE TRUNCATE ON growth_occurrences
FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_occurrence_delete();

