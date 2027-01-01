-- TRUST-004: provider-neutral masked order contact relay storage.
-- Contact address changes invalidate in-flight relay scope snapshots.
ALTER TABLE phone_identities
    ADD COLUMN IF NOT EXISTS contact_version bigint NOT NULL DEFAULT 1
    CHECK (contact_version > 0);

CREATE OR REPLACE FUNCTION bump_phone_identity_contact_version()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.phone_e164 IS DISTINCT FROM OLD.phone_e164 THEN
        NEW.contact_version := OLD.contact_version + 1;
    ELSIF NEW.contact_version IS DISTINCT FROM OLD.contact_version THEN
        RAISE EXCEPTION 'phone identity contact_version is database-managed';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS phone_identity_contact_version_update ON phone_identities;
CREATE TRIGGER phone_identity_contact_version_update
    BEFORE UPDATE ON phone_identities
    FOR EACH ROW EXECUTE FUNCTION bump_phone_identity_contact_version();


-- No raw participant contact address or provider credential is persisted here.
-- Consent source constraints are purpose-specific and require explicit
-- professional grants for professional-owned contact relay consent.

ALTER TABLE consent_grants
    DROP CONSTRAINT IF EXISTS consent_grants_grant_source_check;

ALTER TABLE consent_grants
    DROP CONSTRAINT IF EXISTS consent_grants_source_matches_purpose;

ALTER TABLE consent_grants
    ADD CONSTRAINT consent_grants_source_matches_purpose
    CHECK (
        (purpose IN ('professional_location_tracking', 'order_contact_relay_professional')
            AND grant_source = 'professional_explicit')
        OR
        (purpose NOT IN ('professional_location_tracking', 'order_contact_relay_professional')
            AND grant_source = 'customer_explicit')
    );

-- Preserve consent_events_check (actor must equal subject). Replace only
-- the older action/source constraint from migrations 069 and 098.
ALTER TABLE consent_events
    DROP CONSTRAINT IF EXISTS consent_events_check1;

ALTER TABLE consent_events
    DROP CONSTRAINT IF EXISTS consent_events_grant_source_check;

ALTER TABLE consent_events
    DROP CONSTRAINT IF EXISTS consent_events_source_matches_purpose;

ALTER TABLE consent_events
    ADD CONSTRAINT consent_events_action_source_reason_check
    CHECK (
        (action = 'granted' AND source IS NOT NULL AND reason IS NULL)
        OR
        (action = 'revoked' AND source IS NULL AND reason IS NOT NULL
            AND length(btrim(reason)) BETWEEN 1 AND 500)
    );

ALTER TABLE consent_events
    ADD CONSTRAINT consent_events_source_matches_purpose
    CHECK (
        (action = 'granted' AND (
            (purpose IN ('professional_location_tracking', 'order_contact_relay_professional')
                AND source = 'professional_explicit')
            OR
            (purpose NOT IN ('professional_location_tracking', 'order_contact_relay_professional')
                AND source = 'customer_explicit')
        ))
        OR
        (action = 'revoked' AND source IS NULL)
    );

CREATE TABLE IF NOT EXISTS order_contact_relay_sessions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    order_id text NOT NULL,
    initiator_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    target_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    market_id text NOT NULL,
    locale text NOT NULL,
    order_state text NOT NULL,
    order_state_version text NOT NULL,
    channel text NOT NULL CHECK (channel IN ('voice', 'sms', 'email')),
    state text NOT NULL CHECK (state IN ('pending', 'active', 'revocation_pending', 'revoked', 'expired', 'failed')),
    provider_session_id text,
    masked_address text,
    policy_version text NOT NULL,
    retention_policy_version text NOT NULL,
    customer_consent_purpose text NOT NULL,
    professional_consent_purpose text NOT NULL,
    customer_consent_policy_version text NOT NULL,
    professional_consent_policy_version text NOT NULL,
    idempotency_key text NOT NULL CHECK (length(idempotency_key) BETWEEN 8 AND 200),
    request_hash text NOT NULL CHECK (request_hash ~ '^[a-f0-9]{64}$'),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    retain_until timestamptz NOT NULL,
    revoked_at timestamptz,
    UNIQUE (tenant_id, order_id, initiator_identity_id, idempotency_key),
    CHECK (initiator_identity_id <> target_identity_id),
    CHECK (expires_at > created_at),
    CHECK (retain_until >= expires_at),
    CHECK (
        (state IN ('pending', 'failed') AND provider_session_id IS NULL AND masked_address IS NULL)
        OR
        (state IN ('active', 'revocation_pending', 'revoked', 'expired')
            AND provider_session_id IS NOT NULL AND masked_address IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS order_contact_relay_provider_session_unique
    ON order_contact_relay_sessions(provider_session_id)
    WHERE provider_session_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS order_contact_relay_active_order_idx
    ON order_contact_relay_sessions(tenant_id, order_id, expires_at)
    WHERE state IN ('pending', 'active', 'revocation_pending');

CREATE INDEX IF NOT EXISTS order_contact_relay_retention_idx
    ON order_contact_relay_sessions(retain_until);

CREATE TABLE IF NOT EXISTS order_contact_relay_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL,
    order_id text NOT NULL,
    session_id text REFERENCES order_contact_relay_sessions(id) ON DELETE CASCADE,
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    target_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN (
        'relay_reserved', 'relay_activated', 'relay_failed',
        'revoke_requested', 'relay_revoked',
        'expire_requested', 'relay_expired',
        'abuse_reported', 'provider_failure', 'direct_disclosure'
    )),
    reason_code text CHECK (reason_code IS NULL OR reason_code ~ '^[a-z][a-z0-9_]{1,63}$'),
    grant_id text,
    policy_version text NOT NULL,
    retention_policy_version text NOT NULL,
    disclosure_policy_version text,
    created_at timestamptz NOT NULL,
    retain_until timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS order_contact_relay_events_session_idx
    ON order_contact_relay_events(session_id, id);

CREATE INDEX IF NOT EXISTS order_contact_relay_events_retention_idx
    ON order_contact_relay_events(retain_until);

CREATE TABLE IF NOT EXISTS order_contact_relay_rate_limits (
    tenant_id text NOT NULL,
    order_id text NOT NULL,
    identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE CASCADE,
    operation text NOT NULL CHECK (operation IN ('start', 'abuse', 'revoke')),
    window_started_at timestamptz NOT NULL,
    request_count integer NOT NULL CHECK (request_count > 0),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, order_id, identity_id, operation, window_started_at),
    CHECK (expires_at > window_started_at)
);

CREATE INDEX IF NOT EXISTS order_contact_relay_rate_limits_expiry_idx
    ON order_contact_relay_rate_limits(expires_at);

CREATE OR REPLACE FUNCTION reject_order_contact_relay_event_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF TG_OP = 'DELETE'
       AND current_setting('app.order_contact_relay_retention_cleanup', true) = 'enabled' THEN
        RETURN OLD;
    END IF;
    IF TG_OP = 'TRUNCATE'
       AND current_setting('app.order_contact_relay_retention_cleanup', true) = 'enabled' THEN
        RETURN NULL;
    END IF;
    RAISE EXCEPTION 'order contact relay events are append-only';
END;
$$;

DROP TRIGGER IF EXISTS order_contact_relay_events_immutable ON order_contact_relay_events;
CREATE TRIGGER order_contact_relay_events_immutable
    BEFORE UPDATE OR DELETE ON order_contact_relay_events
    FOR EACH ROW EXECUTE FUNCTION reject_order_contact_relay_event_mutation();

DROP TRIGGER IF EXISTS order_contact_relay_events_no_truncate ON order_contact_relay_events;
CREATE TRIGGER order_contact_relay_events_no_truncate
    BEFORE TRUNCATE ON order_contact_relay_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_contact_relay_event_mutation();
