-- Orders retain only the opaque context reference used for this occurrence.
-- The address and answer snapshots remain in the existing Orders records.
ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS fulfillment_context_order_id text,
    ADD COLUMN IF NOT EXISTS geography_catalog_version text,
    ADD COLUMN IF NOT EXISTS growth_occurrence_id text;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_fulfillment_context_order_fk'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_fulfillment_context_order_fk
            FOREIGN KEY (fulfillment_context_order_id) REFERENCES orders(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_growth_occurrence_fk'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_growth_occurrence_fk
            FOREIGN KEY (growth_occurrence_id) REFERENCES growth_occurrences(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_fulfillment_context_pair_check'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_fulfillment_context_pair_check
            CHECK (
                (fulfillment_context_order_id IS NULL AND geography_catalog_version IS NULL AND growth_occurrence_id IS NULL)
                OR
                (fulfillment_context_order_id IS NOT NULL
                 AND fulfillment_context_order_id <> id
                 AND length(btrim(fulfillment_context_order_id)) BETWEEN 1 AND 200
                 AND geography_catalog_version IS NOT NULL
                 AND length(btrim(geography_catalog_version)) BETWEEN 1 AND 120
                 AND growth_occurrence_id IS NOT NULL
                 AND length(btrim(growth_occurrence_id)) BETWEEN 1 AND 200)
            );
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS orders_fulfillment_context_order_idx
    ON orders(tenant_id, customer_id, fulfillment_context_order_id)
    WHERE fulfillment_context_order_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS orders_growth_occurrence_unique
    ON orders(growth_occurrence_id)
    WHERE growth_occurrence_id IS NOT NULL;

CREATE OR REPLACE FUNCTION validate_order_growth_occurrence_context()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.growth_occurrence_id IS NULL THEN
        RETURN NEW;
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM growth_occurrences occurrence
        JOIN growth_recurrence_policies policy
          ON policy.id = occurrence.policy_id
         AND policy.tenant_id = occurrence.tenant_id
         AND policy.subscription_id = occurrence.subscription_id
        JOIN service_subscriptions subscription
          ON subscription.id = occurrence.subscription_id
         AND subscription.tenant_id = occurrence.tenant_id
        JOIN service_subscription_snapshots snapshot
          ON snapshot.subscription_id = subscription.id
         AND snapshot.tenant_id = subscription.tenant_id
        JOIN service_packages package ON package.id = snapshot.package_id
        JOIN service_price_versions price ON price.id = NEW.price_version_id
        WHERE occurrence.id = NEW.growth_occurrence_id
          AND occurrence.tenant_id = NEW.tenant_id
          AND occurrence.idempotency_key = NEW.idempotency_key
          AND occurrence.scheduled_at = NEW.scheduled_at
          AND occurrence.status = 'processing'
          AND occurrence.lease_owner IS NOT NULL
          AND occurrence.lease_expires_at > now()
          AND NEW.price_version_id = subscription.price_version_id
          AND policy.fulfillment_context_order_id = NEW.fulfillment_context_order_id
          AND policy.geography_catalog_version = NEW.geography_catalog_version
          AND subscription.customer_identity_id = NEW.customer_id
          AND package.price_menu_id = price.menu_id
          AND package.market_code = NEW.country_code
    ) THEN
        RAISE EXCEPTION 'recurring order must match its exact Growth occurrence, policy context, customer, market, and menu';
    END IF;

    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS orders_growth_occurrence_context_guard ON orders;
CREATE TRIGGER orders_growth_occurrence_context_guard
BEFORE INSERT ON orders
FOR EACH ROW EXECUTE FUNCTION validate_order_growth_occurrence_context();


CREATE OR REPLACE FUNCTION guard_order_fulfillment_context_immutable()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.fulfillment_context_order_id IS DISTINCT FROM OLD.fulfillment_context_order_id
       OR NEW.geography_catalog_version IS DISTINCT FROM OLD.geography_catalog_version
       OR NEW.growth_occurrence_id IS DISTINCT FROM OLD.growth_occurrence_id THEN
        RAISE EXCEPTION 'order fulfillment context reference is immutable';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS orders_fulfillment_context_immutable ON orders;
CREATE TRIGGER orders_fulfillment_context_immutable
BEFORE UPDATE ON orders
FOR EACH ROW EXECUTE FUNCTION guard_order_fulfillment_context_immutable();

-- A recurring policy pins a customer-selected immutable order snapshot as its
-- fulfillment/answer template. Growth stores only opaque references, never the
-- address snapshot or raw service-form answers.
ALTER TABLE growth_recurrence_policies
    ADD COLUMN IF NOT EXISTS fulfillment_context_order_id text,
    ADD COLUMN IF NOT EXISTS geography_catalog_version text;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'growth_recurrence_policies_consent_purpose_check'
    ) THEN
        ALTER TABLE growth_recurrence_policies
            ADD CONSTRAINT growth_recurrence_policies_consent_purpose_check
            CHECK (consent_purpose = 'recurring_service_fulfillment') NOT VALID;
    END IF;
END $$;


DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'growth_recurrence_policies_fulfillment_context_order_fk'
    ) THEN
        ALTER TABLE growth_recurrence_policies
            ADD CONSTRAINT growth_recurrence_policies_fulfillment_context_order_fk
            FOREIGN KEY (fulfillment_context_order_id) REFERENCES orders(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'growth_recurrence_policies_fulfillment_context_pair_check'
    ) THEN
        ALTER TABLE growth_recurrence_policies
            ADD CONSTRAINT growth_recurrence_policies_fulfillment_context_pair_check
            CHECK (
                (fulfillment_context_order_id IS NULL AND geography_catalog_version IS NULL)
                OR
                (fulfillment_context_order_id IS NOT NULL AND length(btrim(fulfillment_context_order_id)) BETWEEN 1 AND 200
                 AND geography_catalog_version IS NOT NULL AND length(btrim(geography_catalog_version)) BETWEEN 1 AND 120)
            );
    END IF;
END $$;

CREATE OR REPLACE FUNCTION validate_growth_recurrence_fulfillment_context()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.fulfillment_context_order_id IS NULL OR NEW.geography_catalog_version IS NULL THEN
        RAISE EXCEPTION 'recurrence policy requires an explicit customer-approved fulfillment context reference';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM orders o
        JOIN service_price_versions order_price ON order_price.id = o.price_version_id
        JOIN service_subscription_snapshots snapshot
          ON snapshot.subscription_id = NEW.subscription_id AND snapshot.tenant_id = NEW.tenant_id
        JOIN service_packages package ON package.id = snapshot.package_id
        JOIN markets market ON market.code = package.market_code AND market.enabled = true
        JOIN customer_addresses address
          ON address.id = o.saved_address_id
         AND address.identity_id = o.customer_id
         AND address.tenant_id = o.tenant_id
         AND address.market_code = o.country_code
         AND address.locale = market.default_locale
         AND address.updated_at <= o.order_address_snapshot_at
         AND jsonb_build_object(
            'id',address.id,'label',address.label,'address_line1',address.address_line1,'address_line2',address.address_line2,
            'locality',address.locality,'region',address.region,'postal_code',address.postal_code,'country_code',address.country_code,
            'formatted_address',address.formatted_address,'latitude',address.latitude,'longitude',address.longitude
         ) = o.order_address_snapshot
        WHERE o.id = NEW.fulfillment_context_order_id
          AND o.tenant_id = NEW.tenant_id
          AND o.customer_id = NEW.customer_identity_id
          AND o.country_code = package.market_code
          AND order_price.menu_id = package.price_menu_id
          AND o.saved_address_id IS NOT NULL
          AND o.order_address_snapshot IS NOT NULL
          AND o.order_address_snapshot_at IS NOT NULL
          AND o.region_code IS NOT NULL AND o.city_code IS NOT NULL AND o.area_code IS NOT NULL
          AND (
            EXISTS (
                SELECT 1
                FROM order_service_form_answers answers
                JOIN service_form_versions form ON form.id = answers.form_version_id
                WHERE answers.order_id = o.id
                  AND form.menu_id = package.price_menu_id
                  AND form.market_code = package.market_code
                  AND form.locale = market.default_locale
                  AND form.status IN ('published','retired')
                  AND jsonb_typeof(answers.answers) = 'object'
            )
            OR NOT EXISTS (
                SELECT 1 FROM service_form_versions form
                WHERE form.menu_id = package.price_menu_id
                  AND form.market_code = package.market_code
                  AND form.locale = market.default_locale
                  AND form.status IN ('published','retired')
            )
          )
    ) THEN
        RAISE EXCEPTION 'fulfillment context order must belong to the subscription customer and preserve its exact address/form snapshot';
    END IF;

    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_recurrence_policy_fulfillment_context_guard ON growth_recurrence_policies;
CREATE TRIGGER growth_recurrence_policy_fulfillment_context_guard
BEFORE INSERT ON growth_recurrence_policies
FOR EACH ROW EXECUTE FUNCTION validate_growth_recurrence_fulfillment_context();


-- GROW-002: pause-aware retries and audited skipping of occurrences missed while paused.
-- Existing occurrence identities are never skipped; only absent occurrences in a
-- completed Pricing pause interval may advance the Growth cursor.

CREATE TABLE IF NOT EXISTS growth_occurrence_skips (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    subscription_id text NOT NULL,
    policy_id text NOT NULL,
    from_ordinal bigint NOT NULL CHECK (from_ordinal > 0),
    to_ordinal bigint NOT NULL CHECK (to_ordinal > from_ordinal),
    from_scheduled_at timestamptz NOT NULL,
    to_scheduled_at timestamptz NOT NULL,
    paused_at timestamptz NOT NULL,
    resumed_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (policy_id, tenant_id, subscription_id)
        REFERENCES growth_recurrence_policies(id, tenant_id, subscription_id) ON DELETE RESTRICT,
    CHECK (resumed_at > paused_at),
    CHECK (from_scheduled_at >= paused_at AND from_scheduled_at < resumed_at),
    CHECK (to_scheduled_at > resumed_at),
    UNIQUE (tenant_id, subscription_id, policy_id, from_ordinal)
);

CREATE INDEX IF NOT EXISTS growth_occurrence_skips_subscription_idx
    ON growth_occurrence_skips(tenant_id, subscription_id, created_at);

CREATE OR REPLACE FUNCTION validate_growth_occurrence_skip_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_state text;
    cursor_ordinal bigint;
    cursor_instant timestamptz;
BEGIN
    SELECT s.state, c.next_ordinal, c.next_scheduled_at
      INTO subscription_state, cursor_ordinal, cursor_instant
      FROM service_subscriptions s
      JOIN growth_schedule_cursors c
        ON c.subscription_id = s.id AND c.tenant_id = s.tenant_id
     WHERE s.id = NEW.subscription_id AND s.tenant_id = NEW.tenant_id
       AND c.policy_id = NEW.policy_id
     FOR UPDATE OF s, c;

    IF NOT FOUND
       OR subscription_state <> 'active'
       OR cursor_ordinal IS DISTINCT FROM NEW.from_ordinal
       OR cursor_instant IS DISTINCT FROM NEW.from_scheduled_at THEN
        RAISE EXCEPTION 'occurrence skip must start at the exact active subscription cursor';
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM service_subscription_transitions p
        JOIN service_subscription_transitions r
          ON r.subscription_id = p.subscription_id AND r.tenant_id = p.tenant_id
        WHERE p.subscription_id = NEW.subscription_id
          AND p.tenant_id = NEW.tenant_id
          AND p.from_state = 'active' AND p.to_state = 'paused'
          AND p.created_at = NEW.paused_at
          AND r.from_state = 'paused' AND r.to_state = 'active'
          AND r.created_at = NEW.resumed_at
          AND NOT EXISTS (
              SELECT 1 FROM service_subscription_transitions x
              WHERE x.subscription_id = p.subscription_id AND x.tenant_id = p.tenant_id
                AND x.created_at > p.created_at AND x.created_at < r.created_at
          )
    ) THEN
        RAISE EXCEPTION 'occurrence skip must reference one exact completed pause/resume interval';
    END IF;

    IF EXISTS (
        SELECT 1 FROM growth_occurrences o
        WHERE o.tenant_id = NEW.tenant_id
          AND o.subscription_id = NEW.subscription_id
          AND o.policy_id = NEW.policy_id
          AND o.ordinal >= NEW.from_ordinal
          AND o.ordinal < NEW.to_ordinal
    ) THEN
        RAISE EXCEPTION 'an occurrence with a durable identity cannot be skipped';
    END IF;

    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_occurrence_skips_validate_insert ON growth_occurrence_skips;
CREATE TRIGGER growth_occurrence_skips_validate_insert
BEFORE INSERT ON growth_occurrence_skips
FOR EACH ROW EXECUTE FUNCTION validate_growth_occurrence_skip_insert();

CREATE OR REPLACE FUNCTION reject_growth_occurrence_skip_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth occurrence skip history is immutable';
END $$;

DROP TRIGGER IF EXISTS growth_occurrence_skips_immutable ON growth_occurrence_skips;
CREATE TRIGGER growth_occurrence_skips_immutable
BEFORE UPDATE OR DELETE ON growth_occurrence_skips
FOR EACH ROW EXECUTE FUNCTION reject_growth_occurrence_skip_mutation();

DROP TRIGGER IF EXISTS growth_occurrence_skips_no_truncate ON growth_occurrence_skips;
CREATE TRIGGER growth_occurrence_skips_no_truncate
BEFORE TRUNCATE ON growth_occurrence_skips
FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_occurrence_skip_mutation();

CREATE OR REPLACE FUNCTION guard_growth_schedule_cursor_update()
RETURNS trigger LANGUAGE plpgsql AS $$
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
            RAISE EXCEPTION 'growth schedule cursor instant cannot change without a created or skipped occurrence';
        END IF;
    ELSIF NEW.next_ordinal > OLD.next_ordinal AND EXISTS (
        SELECT 1 FROM growth_occurrence_skips k
        WHERE k.tenant_id = OLD.tenant_id
          AND k.subscription_id = OLD.subscription_id
          AND k.policy_id = OLD.policy_id
          AND k.from_ordinal = OLD.next_ordinal
          AND k.to_ordinal = NEW.next_ordinal
          AND k.from_scheduled_at = OLD.next_scheduled_at
          AND k.to_scheduled_at = NEW.next_scheduled_at
    ) THEN
        -- The immutable skip row's insert trigger has already proved that the
        -- skipped interval was paused and contained no durable occurrence.
        NULL;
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
            RAISE EXCEPTION 'growth cursor advances one ordinal only after its exact occurrence created an order';
        END IF;
    ELSE
        RAISE EXCEPTION 'growth schedule cursor ordinal cannot move backwards or skip without an audit row';
    END IF;

    NEW.updated_at := now();
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION guard_growth_occurrence_update()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_customer text;
    subscription_price_version text;
    subscription_state text;
    expected_attempt_count integer;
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

    IF NEW.status = 'terminal_failed'
       AND NEW.last_error_code = 'subscription_cancelled'
       AND OLD.status IN ('pending','retryable_failed','processing','consent_blocked') THEN
        SELECT state INTO subscription_state
          FROM service_subscriptions
         WHERE id = OLD.subscription_id AND tenant_id = OLD.tenant_id;
        IF subscription_state = 'cancelled'
           AND NEW.attempt_count = OLD.attempt_count
           AND NEW.next_attempt_at IS NULL
           AND NEW.lease_owner IS NULL
           AND NEW.lease_expires_at IS NULL
           AND NEW.order_id IS NOT DISTINCT FROM OLD.order_id
           AND OLD.order_id IS NULL
           AND NOT EXISTS (
               SELECT 1 FROM orders existing_order
               WHERE existing_order.growth_occurrence_id = OLD.id
           ) THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'only unfulfilled occurrences may be terminalized by subscription cancellation';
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
    IF OLD.status = 'processing' AND NEW.status NOT IN ('processing','pending','created','retryable_failed','terminal_failed','consent_blocked') THEN
        RAISE EXCEPTION 'invalid growth occurrence processing transition';
    END IF;
    IF OLD.status = 'consent_blocked' AND NEW.status NOT IN ('pending','consent_blocked','terminal_failed') THEN
        RAISE EXCEPTION 'invalid growth occurrence consent transition';
    END IF;

    IF OLD.status = 'processing' AND NEW.status = 'pending' THEN
        SELECT state INTO subscription_state
          FROM service_subscriptions
         WHERE id = OLD.subscription_id AND tenant_id = OLD.tenant_id;
        IF subscription_state NOT IN ('paused','active')
           OR NEW.last_error_code IS DISTINCT FROM 'subscription_paused'
           OR NEW.attempt_count <> OLD.attempt_count
           OR OLD.lease_owner IS NULL
           OR OLD.last_attempt_at IS NULL
           OR NOT EXISTS (
               SELECT 1 FROM service_subscription_transitions p
               WHERE p.subscription_id = OLD.subscription_id
                 AND p.tenant_id = OLD.tenant_id
                 AND p.from_state = 'active' AND p.to_state = 'paused'
                 AND p.created_at >= OLD.last_attempt_at
           ) THEN
            RAISE EXCEPTION 'a processing occurrence may be suspended only by a Pricing pause without consuming an attempt';
        END IF;
    END IF;

    IF NEW.status = 'processing' THEN
        expected_attempt_count := OLD.attempt_count;
        IF OLD.last_error_code IS DISTINCT FROM 'subscription_paused' THEN
            expected_attempt_count := expected_attempt_count + 1;
        END IF;
        IF NEW.lease_owner IS NULL OR length(btrim(NEW.lease_owner)) = 0
           OR NEW.lease_expires_at IS NULL OR NEW.lease_expires_at <= now()
           OR NEW.attempt_count <> expected_attempt_count THEN
            RAISE EXCEPTION 'processing occurrence requires a future lease and the correct non-paused attempt count';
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
