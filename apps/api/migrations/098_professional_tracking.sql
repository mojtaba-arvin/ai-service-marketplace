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

-- Professional location tracking is purpose-specific and fail-closed.
-- Raw coordinates are never persisted: only envelope-encrypted payloads are stored.
-- Analytics receives aggregate arrival facts only; no order/provider identifiers or coordinates.

ALTER TABLE consent_grants
    DROP CONSTRAINT IF EXISTS consent_grants_grant_source_check;

ALTER TABLE consent_grants
    ADD CONSTRAINT consent_grants_grant_source_check
    CHECK (
        (purpose = 'professional_location_tracking' AND grant_source = 'professional_explicit')
        OR
        (purpose <> 'professional_location_tracking' AND grant_source = 'customer_explicit')
    );

ALTER TABLE consent_events
    DROP CONSTRAINT IF EXISTS consent_events_check;

ALTER TABLE consent_grants
    ADD CONSTRAINT consent_grants_tenant_id_id_unique UNIQUE (tenant_id, id);

ALTER TABLE consent_events
    ADD CONSTRAINT consent_events_grant_source_check
    CHECK (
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
    professional_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE CASCADE,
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
        REFERENCES consent_grants(tenant_id, id) ON DELETE CASCADE,
    UNIQUE (tenant_id, order_id, assignment_id, idempotency_key_hash),
    CHECK (expires_at > received_at)
);

CREATE INDEX IF NOT EXISTS professional_location_updates_latest_idx
    ON professional_location_updates(tenant_id, order_id, assignment_id, captured_at DESC, received_at DESC);

CREATE INDEX IF NOT EXISTS professional_location_updates_expiry_idx
    ON professional_location_updates(expires_at);

CREATE INDEX IF NOT EXISTS professional_location_updates_assignment_idx
    ON professional_location_updates(tenant_id, assignment_id, professional_identity_id);

CREATE TABLE IF NOT EXISTS professional_tracking_support_access (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text NOT NULL CHECK (length(btrim(assignment_id)) BETWEEN 1 AND 120),
    support_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE CASCADE,
    granted_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason_code text NOT NULL CHECK (reason_code IN (
        'support_case_investigation',
        'safety_incident',
        'customer_reported_delay',
        'service_dispute'
    )),
    expires_at timestamptz NOT NULL,
    idempotency_key_hash char(64) NOT NULL CHECK (idempotency_key_hash ~ '^[a-f0-9]{64}
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text CHECK (assignment_id IS NULL OR length(btrim(assignment_id)) BETWEEN 1 AND 120),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE SET NULL,
    actor_role text NOT NULL CHECK (actor_role IN ('customer', 'professional', 'support', 'operator')),
    action text NOT NULL CHECK (action IN ('location_update_write', 'location_update_read', 'arrival_observation_write', 'consent_grant', 'support_access_grant', 'support_access_revoke')),
    support_access_grant_id text REFERENCES professional_tracking_support_access(id) ON DELETE SET NULL,
    outcome text NOT NULL CHECK (outcome IN ('allowed', 'denied')),
    reason_code text CHECK (reason_code IS NULL OR reason_code ~ '^[a-z][a-z0-9_]{0,79}$'),
    consent_id text,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    FOREIGN KEY (consent_id)
        REFERENCES consent_grants(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS professional_tracking_access_audit_order_idx
    ON professional_tracking_access_audit(tenant_id, order_id, created_at DESC);

CREATE TABLE IF NOT EXISTS professional_arrival_buckets (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8} NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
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
    PRIMARY KEY (tenant_id, market_code, category_code, region_key, scheduled_hour, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, category_code, region_key, scheduled_hour DESC);
),
    request_fingerprint char(64) NOT NULL CHECK (request_fingerprint ~ '^[a-f0-9]{64}
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text CHECK (assignment_id IS NULL OR length(btrim(assignment_id)) BETWEEN 1 AND 120),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE SET NULL,
    actor_role text NOT NULL CHECK (actor_role IN ('customer', 'professional', 'support')),
    action text NOT NULL CHECK (action IN ('location_update_write', 'location_update_read', 'arrival_observation_write', 'consent_grant')),
    outcome text NOT NULL CHECK (outcome IN ('allowed', 'denied')),
    reason_code text CHECK (reason_code IS NULL OR reason_code ~ '^[a-z][a-z0-9_]{0,79}$'),
    consent_id text,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    FOREIGN KEY (consent_id)
        REFERENCES consent_grants(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS professional_tracking_access_audit_order_idx
    ON professional_tracking_access_audit(tenant_id, order_id, created_at DESC);

CREATE TABLE IF NOT EXISTS professional_arrival_buckets (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8} NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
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
    PRIMARY KEY (tenant_id, market_code, category_code, region_key, scheduled_hour, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, category_code, region_key, scheduled_hour DESC);
),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    revoked_at timestamptz,
    revoked_by_identity_id text REFERENCES phone_identities(id) ON DELETE SET NULL,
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
        (revoked_at IS NOT NULL AND revoked_by_identity_id IS NOT NULL AND revoke_reason_code IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS professional_tracking_support_access_lookup_idx
    ON professional_tracking_support_access(tenant_id, order_id, assignment_id, support_identity_id, expires_at DESC)
    WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS professional_tracking_access_audit (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    assignment_id text CHECK (assignment_id IS NULL OR length(btrim(assignment_id)) BETWEEN 1 AND 120),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE SET NULL,
    actor_role text NOT NULL CHECK (actor_role IN ('customer', 'professional', 'support')),
    action text NOT NULL CHECK (action IN ('location_update_write', 'location_update_read', 'arrival_observation_write', 'consent_grant')),
    outcome text NOT NULL CHECK (outcome IN ('allowed', 'denied')),
    reason_code text CHECK (reason_code IS NULL OR reason_code ~ '^[a-z][a-z0-9_]{0,79}$'),
    consent_id text,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    FOREIGN KEY (consent_id)
        REFERENCES consent_grants(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS professional_tracking_access_audit_order_idx
    ON professional_tracking_access_audit(tenant_id, order_id, created_at DESC);

CREATE TABLE IF NOT EXISTS professional_arrival_buckets (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL CHECK (market_code ~ '^[A-Z]{2,8} NOT NULL CHECK (length(btrim(category_code)) BETWEEN 1 AND 120),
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
    PRIMARY KEY (tenant_id, market_code, category_code, region_key, scheduled_hour, source_version, consent_policy_version),
    CHECK (
        (observation_count = 0 AND duration_min_seconds IS NULL AND duration_max_seconds IS NULL)
        OR
        (observation_count > 0 AND duration_min_seconds IS NOT NULL AND duration_max_seconds IS NOT NULL
            AND duration_min_seconds >= 0 AND duration_max_seconds >= duration_min_seconds)
    )
);

CREATE INDEX IF NOT EXISTS professional_arrival_buckets_lookup_idx
    ON professional_arrival_buckets(tenant_id, market_code, category_code, region_key, scheduled_hour DESC);
