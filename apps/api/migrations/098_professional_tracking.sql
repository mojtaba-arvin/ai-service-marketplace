-- Professional location tracking is purpose-specific and fail-closed.
-- Raw coordinates are never persisted: only envelope-encrypted payloads are stored.
-- Analytics receives aggregate arrival facts only; no order/provider identifiers or coordinates.

ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read','incident:review',
        'incident:evidence:manage','operator:audit:read','market:configure','catalog:manage',
        'policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage',
        'finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish',
        'finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage','growth:content:author','growth:content:review',
        'growth:content:publish','finance:invoice:issue','finance:invoice:read',
        'finance:invoice:correct','finance:invoice:export','finance:tax-config:manage',
        'finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage',
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage',
        'academy:publish','support:knowledge:platform:manage',
        'trust:reviews:moderate','trust:reviews:appeal',
        'professional_tracking:support:grant'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read','incident:review',
        'incident:evidence:manage','operator:audit:read','market:configure','catalog:manage',
        'policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage',
        'finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish',
        'finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage','growth:content:author','growth:content:review',
        'growth:content:publish','finance:invoice:issue','finance:invoice:read',
        'finance:invoice:correct','finance:invoice:export','finance:tax-config:manage',
        'finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage',
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage',
        'academy:publish','support:knowledge:platform:manage',
        'trust:reviews:moderate','trust:reviews:appeal',
        'professional_tracking:support:grant'
    ));

-- Consent is still explicit, subject-owned, purpose-specific and append-only.
ALTER TABLE consent_grants
    DROP CONSTRAINT IF EXISTS consent_grants_grant_source_check;
ALTER TABLE consent_grants
    ADD CONSTRAINT consent_grants_grant_source_check CHECK (
        (purpose = 'professional_location_tracking' AND grant_source = 'professional_explicit')
        OR
        (purpose <> 'professional_location_tracking' AND grant_source = 'customer_explicit')
    );

ALTER TABLE consent_events
    DROP CONSTRAINT IF EXISTS consent_events_check1;
ALTER TABLE consent_events
    ADD CONSTRAINT consent_events_grant_source_check CHECK (
        (
            action = 'granted'
            AND source IS NOT NULL
            AND source = CASE
                WHEN purpose = 'professional_location_tracking' THEN 'professional_explicit'
                ELSE 'customer_explicit'
            END
            AND reason IS NULL
        )
        OR
        (
            action = 'revoked'
            AND source IS NULL
            AND reason IS NOT NULL
            AND length(btrim(reason)) BETWEEN 1 AND 500
        )
    );

CREATE TABLE IF NOT EXISTS professional_location_updates (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text NOT NULL CHECK (length(btrim(assignment_id)) BETWEEN 1 AND 120),
    professional_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    consent_id text NOT NULL,
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8}$'),
    captured_at timestamptz NOT NULL,
    received_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    key_ref text NOT NULL CHECK (length(btrim(key_ref)) BETWEEN 1 AND 256),
    nonce bytea NOT NULL CHECK (octet_length(nonce) BETWEEN 1 AND 64),
    ciphertext bytea NOT NULL CHECK (octet_length(ciphertext) BETWEEN 1 AND 4096),
    content_fingerprint char(64) NOT NULL CHECK (content_fingerprint ~ '^[a-f0-9]{64}$'),
    idempotency_key_hash char(64) NOT NULL CHECK (idempotency_key_hash ~ '^[a-f0-9]{64}$'),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    FOREIGN KEY (tenant_id, consent_id)
        REFERENCES consent_grants(tenant_id, id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, order_id, assignment_id, idempotency_key_hash),
    CHECK (expires_at > received_at)
);

CREATE INDEX IF NOT EXISTS professional_location_updates_latest_idx
    ON professional_location_updates(tenant_id, order_id, assignment_id, captured_at DESC, received_at DESC);
CREATE INDEX IF NOT EXISTS professional_location_updates_expiry_idx
    ON professional_location_updates(expires_at);
CREATE INDEX IF NOT EXISTS professional_location_updates_assignment_idx
    ON professional_location_updates(tenant_id, assignment_id, professional_identity_id);

CREATE OR REPLACE FUNCTION guard_professional_location_update()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        RAISE EXCEPTION 'professional location updates are immutable';
    END IF;
    IF TG_OP = 'DELETE' AND OLD.expires_at > transaction_timestamp() THEN
        RAISE EXCEPTION 'professional location updates may only be deleted after expiry';
    END IF;
    RETURN OLD;
END $$;

DROP TRIGGER IF EXISTS professional_location_updates_guard_mutation ON professional_location_updates;
CREATE TRIGGER professional_location_updates_guard_mutation
    BEFORE UPDATE OR DELETE ON professional_location_updates
    FOR EACH ROW EXECUTE FUNCTION guard_professional_location_update();

CREATE OR REPLACE FUNCTION guard_professional_location_updates_truncate()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'professional location updates cannot be truncated';
END $$;

DROP TRIGGER IF EXISTS professional_location_updates_guard_truncate ON professional_location_updates;
CREATE TRIGGER professional_location_updates_guard_truncate
    BEFORE TRUNCATE ON professional_location_updates
    FOR EACH STATEMENT EXECUTE FUNCTION guard_professional_location_updates_truncate();

CREATE TABLE IF NOT EXISTS professional_tracking_support_access (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text NOT NULL CHECK (length(btrim(assignment_id)) BETWEEN 1 AND 120),
    support_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    granted_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason_code text NOT NULL CHECK (reason_code IN (
        'support_case_investigation',
        'safety_incident',
        'customer_reported_delay',
        'service_dispute'
    )),
    expires_at timestamptz NOT NULL,
    idempotency_key_hash char(64) NOT NULL CHECK (idempotency_key_hash ~ '^[a-f0-9]{64}$'),
    request_fingerprint char(64) NOT NULL CHECK (request_fingerprint ~ '^[a-f0-9]{64}$'),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    revoked_at timestamptz,
    revoked_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    revoke_reason_code text CHECK (revoke_reason_code IS NULL OR revoke_reason_code IN (
        'access_no_longer_required',
        'support_case_closed',
        'consent_withdrawn',
        'policy_changed'
    )),
    UNIQUE (tenant_id, order_id, assignment_id, support_identity_id, idempotency_key_hash),
    CHECK (expires_at > created_at),
    CHECK (
        (revoked_at IS NULL AND revoked_by_identity_id IS NULL AND revoke_reason_code IS NULL)
        OR
        (revoked_at IS NOT NULL AND revoked_by_identity_id IS NOT NULL AND revoke_reason_code IS NOT NULL
            AND revoked_at >= created_at)
    )
);

CREATE INDEX IF NOT EXISTS professional_tracking_support_access_lookup_idx
    ON professional_tracking_support_access(tenant_id, order_id, assignment_id, support_identity_id, expires_at DESC)
    WHERE revoked_at IS NULL;

CREATE OR REPLACE FUNCTION guard_professional_tracking_support_access()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'professional tracking support access grants cannot be deleted';
    END IF;
    IF (NEW.id, NEW.tenant_id, NEW.order_id, NEW.assignment_id, NEW.support_identity_id,
        NEW.granted_by_identity_id, NEW.reason_code, NEW.expires_at, NEW.idempotency_key_hash,
        NEW.request_fingerprint, NEW.created_at)
       IS DISTINCT FROM
       (OLD.id, OLD.tenant_id, OLD.order_id, OLD.assignment_id, OLD.support_identity_id,
        OLD.granted_by_identity_id, OLD.reason_code, OLD.expires_at, OLD.idempotency_key_hash,
        OLD.request_fingerprint, OLD.created_at) THEN
        RAISE EXCEPTION 'professional tracking support grant identity is immutable';
    END IF;
    IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
       OR NEW.revoked_by_identity_id IS NULL OR NEW.revoke_reason_code IS NULL
       OR NEW.revoked_at < OLD.created_at THEN
        RAISE EXCEPTION 'professional tracking support grants allow one revocation transition only';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS professional_tracking_support_access_guard_update_delete ON professional_tracking_support_access;
CREATE TRIGGER professional_tracking_support_access_guard_update_delete
    BEFORE UPDATE OR DELETE ON professional_tracking_support_access
    FOR EACH ROW EXECUTE FUNCTION guard_professional_tracking_support_access();

CREATE OR REPLACE FUNCTION guard_professional_tracking_support_access_truncate()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'professional tracking support grants cannot be truncated';
END $$;

DROP TRIGGER IF EXISTS professional_tracking_support_access_guard_truncate ON professional_tracking_support_access;
CREATE TRIGGER professional_tracking_support_access_guard_truncate
    BEFORE TRUNCATE ON professional_tracking_support_access
    FOR EACH STATEMENT EXECUTE FUNCTION guard_professional_tracking_support_access_truncate();

CREATE TABLE IF NOT EXISTS professional_tracking_access_audit (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text CHECK (assignment_id IS NULL OR length(btrim(assignment_id)) BETWEEN 1 AND 120),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE SET NULL,
    actor_role text NOT NULL CHECK (actor_role IN ('customer', 'professional', 'support', 'operator')),
    action text NOT NULL CHECK (action IN (
        'location_update_write','location_update_read','arrival_observation_write',
        'consent_grant','support_access_grant','support_access_revoke'
    )),
    support_access_grant_id text REFERENCES professional_tracking_support_access(id) ON DELETE SET NULL,
    outcome text NOT NULL CHECK (outcome IN ('allowed', 'denied')),
    reason_code text CHECK (reason_code IS NULL OR reason_code ~ '^[a-z][a-z0-9_]{0,79}$'),
    consent_id text REFERENCES consent_grants(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp()
);

CREATE INDEX IF NOT EXISTS professional_tracking_access_audit_order_idx
    ON professional_tracking_access_audit(tenant_id, order_id, created_at DESC);

CREATE OR REPLACE FUNCTION reject_professional_tracking_access_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'professional tracking access audit is append-only';
END $$;

DROP TRIGGER IF EXISTS professional_tracking_access_audit_no_update_delete ON professional_tracking_access_audit;
CREATE TRIGGER professional_tracking_access_audit_no_update_delete
    BEFORE UPDATE OR DELETE ON professional_tracking_access_audit
    FOR EACH ROW EXECUTE FUNCTION reject_professional_tracking_access_audit_mutation();

DROP TRIGGER IF EXISTS professional_tracking_access_audit_no_truncate ON professional_tracking_access_audit;
CREATE TRIGGER professional_tracking_access_audit_no_truncate
    BEFORE TRUNCATE ON professional_tracking_access_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_professional_tracking_access_audit_mutation();

CREATE TABLE IF NOT EXISTS professional_arrival_observations (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text NOT NULL CHECK (length(btrim(assignment_id)) BETWEEN 1 AND 120),
    professional_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    consent_id text NOT NULL,
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8}
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8}$'),
    traffic_class text NOT NULL CHECK (traffic_class IN ('production', 'demo', 'test')),
    category_code text NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
    region_key text NOT NULL CHECK (length(btrim(region_key)) BETWEEN 1 AND 256),
    region_code text,
    city_code text,
    area_code text,
    scheduled_hour timestamptz NOT NULL,
    market_timezone text NOT NULL CHECK (length(btrim(market_timezone)) BETWEEN 1 AND 120),
    source_version text NOT NULL CHECK (length(btrim(source_version)) BETWEEN 1 AND 64),
    consent_policy_version text NOT NULL CHECK (length(btrim(consent_policy_version)) BETWEEN 1 AND 64),
    observation_count bigint NOT NULL DEFAULT 0 CHECK (observation_count >= 0),
    duration_sum_seconds bigint NOT NULL DEFAULT 0 CHECK (duration_sum_seconds >= 0),
    duration_min_seconds bigint,
    duration_max_seconds bigint,
    last_observed_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour, market_timezone, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_sum_seconds = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour DESC);
),
    traffic_class text NOT NULL CHECK (traffic_class IN ('production', 'demo', 'test')),
    category_code text NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
    region_key text NOT NULL CHECK (length(btrim(region_key)) BETWEEN 1 AND 256),
    scheduled_hour timestamptz NOT NULL,
    market_timezone text NOT NULL CHECK (length(btrim(market_timezone)) BETWEEN 1 AND 120),
    source_version text NOT NULL CHECK (length(btrim(source_version)) BETWEEN 1 AND 64),
    consent_policy_version text NOT NULL CHECK (length(btrim(consent_policy_version)) BETWEEN 1 AND 64),
    observed_at timestamptz NOT NULL,
    duration_seconds bigint NOT NULL CHECK (duration_seconds >= 0),
    expires_at timestamptz NOT NULL,
    idempotency_key_hash char(64) NOT NULL CHECK (idempotency_key_hash ~ '^[a-f0-9]{64}
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8}$'),
    traffic_class text NOT NULL CHECK (traffic_class IN ('production', 'demo', 'test')),
    category_code text NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
    region_key text NOT NULL CHECK (length(btrim(region_key)) BETWEEN 1 AND 256),
    region_code text,
    city_code text,
    area_code text,
    scheduled_hour timestamptz NOT NULL,
    market_timezone text NOT NULL CHECK (length(btrim(market_timezone)) BETWEEN 1 AND 120),
    source_version text NOT NULL CHECK (length(btrim(source_version)) BETWEEN 1 AND 64),
    consent_policy_version text NOT NULL CHECK (length(btrim(consent_policy_version)) BETWEEN 1 AND 64),
    observation_count bigint NOT NULL DEFAULT 0 CHECK (observation_count >= 0),
    duration_sum_seconds bigint NOT NULL DEFAULT 0 CHECK (duration_sum_seconds >= 0),
    duration_min_seconds bigint,
    duration_max_seconds bigint,
    last_observed_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_sum_seconds = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour DESC);
),
    request_fingerprint char(64) NOT NULL CHECK (request_fingerprint ~ '^[a-f0-9]{64}
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8}$'),
    traffic_class text NOT NULL CHECK (traffic_class IN ('production', 'demo', 'test')),
    category_code text NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
    region_key text NOT NULL CHECK (length(btrim(region_key)) BETWEEN 1 AND 256),
    region_code text,
    city_code text,
    area_code text,
    scheduled_hour timestamptz NOT NULL,
    market_timezone text NOT NULL CHECK (length(btrim(market_timezone)) BETWEEN 1 AND 120),
    source_version text NOT NULL CHECK (length(btrim(source_version)) BETWEEN 1 AND 64),
    consent_policy_version text NOT NULL CHECK (length(btrim(consent_policy_version)) BETWEEN 1 AND 64),
    observation_count bigint NOT NULL DEFAULT 0 CHECK (observation_count >= 0),
    duration_sum_seconds bigint NOT NULL DEFAULT 0 CHECK (duration_sum_seconds >= 0),
    duration_min_seconds bigint,
    duration_max_seconds bigint,
    last_observed_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_sum_seconds = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour DESC);
),
    outbox_event_id bigint NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    FOREIGN KEY (tenant_id, consent_id)
        REFERENCES consent_grants(tenant_id, id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, order_id, assignment_id),
    CHECK (expires_at > observed_at)
);

CREATE INDEX IF NOT EXISTS professional_arrival_observations_expiry_idx
    ON professional_arrival_observations(expires_at);

CREATE OR REPLACE FUNCTION guard_professional_arrival_observation()
RETURNS trigger LANGUAGE plpgsql AS $
BEGIN
    IF TG_OP = 'UPDATE' THEN
        RAISE EXCEPTION 'professional arrival observations are immutable';
    END IF;
    IF TG_OP = 'DELETE' AND OLD.expires_at > transaction_timestamp() THEN
        RAISE EXCEPTION 'professional arrival observations may only be deleted after expiry';
    END IF;
    RETURN OLD;
END $;

DROP TRIGGER IF EXISTS professional_arrival_observations_guard_mutation ON professional_arrival_observations;
CREATE TRIGGER professional_arrival_observations_guard_mutation
    BEFORE UPDATE OR DELETE ON professional_arrival_observations
    FOR EACH ROW EXECUTE FUNCTION guard_professional_arrival_observation();

CREATE OR REPLACE FUNCTION professional_arrival_observations_guard_truncate()
RETURNS trigger LANGUAGE plpgsql AS $
BEGIN
    RAISE EXCEPTION 'professional arrival observations cannot be truncated';
END $;

DROP TRIGGER IF EXISTS professional_arrival_observations_guard_truncate ON professional_arrival_observations;
CREATE TRIGGER professional_arrival_observations_guard_truncate
    BEFORE TRUNCATE ON professional_arrival_observations
    FOR EACH STATEMENT EXECUTE FUNCTION professional_arrival_observations_guard_truncate();

CREATE TABLE IF NOT EXISTS professional_arrival_buckets (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8}$'),
    traffic_class text NOT NULL CHECK (traffic_class IN ('production', 'demo', 'test')),
    category_code text NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
    region_key text NOT NULL CHECK (length(btrim(region_key)) BETWEEN 1 AND 256),
    region_code text,
    city_code text,
    area_code text,
    scheduled_hour timestamptz NOT NULL,
    market_timezone text NOT NULL CHECK (length(btrim(market_timezone)) BETWEEN 1 AND 120),
    source_version text NOT NULL CHECK (length(btrim(source_version)) BETWEEN 1 AND 64),
    consent_policy_version text NOT NULL CHECK (length(btrim(consent_policy_version)) BETWEEN 1 AND 64),
    observation_count bigint NOT NULL DEFAULT 0 CHECK (observation_count >= 0),
    duration_sum_seconds bigint NOT NULL DEFAULT 0 CHECK (duration_sum_seconds >= 0),
    duration_min_seconds bigint,
    duration_max_seconds bigint,
    last_observed_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_sum_seconds = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, traffic_class, category_code, region_key, scheduled_hour DESC);
