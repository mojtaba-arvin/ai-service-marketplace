BEGIN;

-- B2B webhook delivery persistence only. Shared outbox publisher/worker
-- registration remains owned by #232/#718. No secrets or live endpoints here.

ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage','operator:audit:read',
        'finance:rules:read','finance:rules:author','finance:rules:approve',
        'finance:rules:publish','finance:rules:retire','finance:accounts:manage',
        'finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'growth:content:author','growth:content:review','growth:content:publish',
        'identity:membership:manage','b2b:integrations:credentials:manage',
        'b2b:webhooks:read','b2b:webhooks:manage'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage','operator:audit:read',
        'finance:rules:read','finance:rules:author','finance:rules:approve',
        'finance:rules:publish','finance:rules:retire','finance:accounts:manage',
        'finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'growth:content:author','growth:content:review','growth:content:publish',
        'identity:membership:manage','b2b:integrations:credentials:manage',
        'b2b:webhooks:read','b2b:webhooks:manage'
    ));

CREATE TABLE IF NOT EXISTS b2b_webhook_subscriptions (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    endpoint text NOT NULL CHECK (length(btrim(endpoint)) BETWEEN 9 AND 2048 AND endpoint LIKE 'https://%'),
    active boolean NOT NULL DEFAULT true,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id,tenant_id),
    CHECK ((active AND revoked_at IS NULL) OR (NOT active AND revoked_at IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS b2b_webhook_subscriptions_tenant_active_idx
    ON b2b_webhook_subscriptions(tenant_id,id) WHERE active;

CREATE TABLE IF NOT EXISTS b2b_webhook_deliveries (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    subscription_id text NOT NULL,
    event_id text NOT NULL CHECK (length(btrim(event_id)) BETWEEN 1 AND 200),
    event_type text NOT NULL CHECK (length(btrim(event_type)) BETWEEN 1 AND 160),
    schema_version text NOT NULL CHECK (length(btrim(schema_version)) BETWEEN 1 AND 40),
    payload bytea NOT NULL CHECK (octet_length(payload) BETWEEN 1 AND 262144),
    state text NOT NULL CHECK (state IN ('pending','leased','retry','delivered','dead_letter','stopped')),
    attempts_since_replay integer NOT NULL DEFAULT 0 CHECK (attempts_since_replay BETWEEN 0 AND 25),
    total_attempts integer NOT NULL DEFAULT 0 CHECK (total_attempts BETWEEN 0 AND 1000000),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    lease_token text,
    lease_expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id,tenant_id),
    UNIQUE (tenant_id,subscription_id,event_id),
    FOREIGN KEY (subscription_id,tenant_id)
        REFERENCES b2b_webhook_subscriptions(id,tenant_id) ON DELETE RESTRICT,
    CHECK (total_attempts>=attempts_since_replay),
    CHECK (
        (state='leased' AND lease_token IS NOT NULL AND length(btrim(lease_token)) BETWEEN 1 AND 120
            AND lease_expires_at IS NOT NULL)
        OR
        (state<>'leased' AND lease_token IS NULL AND lease_expires_at IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS b2b_webhook_deliveries_due_idx
    ON b2b_webhook_deliveries(state,next_attempt_at,created_at,id)
    WHERE state IN ('pending','retry','leased');
CREATE INDEX IF NOT EXISTS b2b_webhook_deliveries_tenant_state_idx
    ON b2b_webhook_deliveries(tenant_id,state,created_at DESC);

CREATE TABLE IF NOT EXISTS b2b_webhook_delivery_attempts (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    delivery_id text NOT NULL,
    attempt_number integer NOT NULL CHECK (attempt_number BETWEEN 1 AND 1000000),
    started_at timestamptz NOT NULL,
    finished_at timestamptz NOT NULL,
    http_status integer NOT NULL DEFAULT 0 CHECK (http_status BETWEEN 0 AND 599),
    category text NOT NULL CHECK (length(btrim(category)) BETWEEN 1 AND 80),
    secret_version text NOT NULL DEFAULT '' CHECK (length(secret_version)<=120),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (delivery_id,attempt_number),
    FOREIGN KEY (delivery_id,tenant_id)
        REFERENCES b2b_webhook_deliveries(id,tenant_id) ON DELETE RESTRICT,
    CHECK (finished_at>=started_at)
);
CREATE INDEX IF NOT EXISTS b2b_webhook_delivery_attempts_tenant_delivery_idx
    ON b2b_webhook_delivery_attempts(tenant_id,delivery_id,attempt_number DESC);

CREATE OR REPLACE FUNCTION validate_b2b_webhook_delivery_attempt()
RETURNS trigger LANGUAGE plpgsql
AS '
DECLARE
    current_total integer;
    current_state text;
    current_lease_expires timestamptz;
BEGIN
    SELECT total_attempts,state,lease_expires_at
      INTO current_total,current_state,current_lease_expires
      FROM b2b_webhook_deliveries
     WHERE tenant_id=NEW.tenant_id AND id=NEW.delivery_id
     FOR UPDATE;
    IF NOT FOUND OR current_state<>''leased''
       OR current_lease_expires<=clock_timestamp()
       OR NEW.attempt_number<>current_total+1 THEN
        RAISE EXCEPTION ''webhook attempt must match the current unexpired lease and next lifetime number'';
    END IF;
    RETURN NEW;
END;
';
DROP TRIGGER IF EXISTS b2b_webhook_delivery_attempts_validate ON b2b_webhook_delivery_attempts;
CREATE TRIGGER b2b_webhook_delivery_attempts_validate
BEFORE INSERT ON b2b_webhook_delivery_attempts
FOR EACH ROW EXECUTE FUNCTION validate_b2b_webhook_delivery_attempt();

CREATE TABLE IF NOT EXISTS b2b_webhook_delivery_replay_events (
    id text PRIMARY KEY CHECK (length(btrim(id)) BETWEEN 1 AND 120),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    delivery_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (delivery_id,tenant_id)
        REFERENCES b2b_webhook_deliveries(id,tenant_id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS b2b_webhook_delivery_replay_events_tenant_delivery_idx
    ON b2b_webhook_delivery_replay_events(tenant_id,delivery_id,created_at DESC);

CREATE TABLE IF NOT EXISTS b2b_webhook_receiver_event_claims (
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    event_id text NOT NULL CHECK (length(btrim(event_id)) BETWEEN 1 AND 200),
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id,event_id)
);
CREATE INDEX IF NOT EXISTS b2b_webhook_receiver_event_claims_expiry_idx
    ON b2b_webhook_receiver_event_claims(expires_at);

CREATE OR REPLACE FUNCTION guard_b2b_webhook_subscription()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'webhook subscriptions cannot be deleted; revoke them';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.endpoint IS DISTINCT FROM NEW.endpoint OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'webhook subscription identity, tenant and endpoint are immutable';
    END IF;
    IF OLD.revoked_at IS NOT NULL AND
       (NEW.active OR OLD.revoked_at IS DISTINCT FROM NEW.revoked_at) THEN
        RAISE EXCEPTION 'webhook subscription revocation is irreversible';
    END IF;
    IF OLD.active AND NOT NEW.active AND NEW.revoked_at IS NULL THEN
        RAISE EXCEPTION 'webhook subscription deactivation requires revocation timestamp';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS b2b_webhook_subscriptions_guard ON b2b_webhook_subscriptions;
CREATE TRIGGER b2b_webhook_subscriptions_guard
BEFORE UPDATE OR DELETE ON b2b_webhook_subscriptions
FOR EACH ROW EXECUTE FUNCTION guard_b2b_webhook_subscription();

CREATE OR REPLACE FUNCTION guard_b2b_webhook_delivery()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'webhook delivery identity and payload cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.subscription_id IS DISTINCT FROM NEW.subscription_id
       OR OLD.event_id IS DISTINCT FROM NEW.event_id OR OLD.event_type IS DISTINCT FROM NEW.event_type
       OR OLD.schema_version IS DISTINCT FROM NEW.schema_version OR OLD.payload IS DISTINCT FROM NEW.payload
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'webhook delivery event identity and exact payload bytes are immutable';
    END IF;
    IF NEW.total_attempts<OLD.total_attempts THEN
        RAISE EXCEPTION 'webhook lifetime attempt count cannot decrease';
    END IF;
    IF NEW.total_attempts>OLD.total_attempts+1 THEN
        RAISE EXCEPTION 'webhook lifetime attempt count cannot jump';
    END IF;
    IF NEW.attempts_since_replay>NEW.total_attempts THEN
        RAISE EXCEPTION 'webhook retry budget cannot exceed lifetime attempts';
    END IF;
    IF NEW.state IS DISTINCT FROM OLD.state AND NOT (
        (OLD.state IN ('pending','retry') AND NEW.state='leased')
        OR (OLD.state='leased' AND NEW.state IN ('leased','retry','delivered','dead_letter','stopped'))
        OR (OLD.state='dead_letter' AND NEW.state='pending')
    ) THEN
        RAISE EXCEPTION 'invalid webhook delivery state transition';
    END IF;
    IF NEW.attempts_since_replay<OLD.attempts_since_replay THEN
        IF OLD.state<>'dead_letter' OR NEW.state<>'pending'
           OR NEW.attempts_since_replay<>0 OR NEW.total_attempts<>OLD.total_attempts THEN
            RAISE EXCEPTION 'webhook retry budget may reset only on dead-letter replay';
        END IF;
    ELSIF NEW.attempts_since_replay>OLD.attempts_since_replay+1 THEN
        RAISE EXCEPTION 'webhook retry budget cannot jump';
    END IF;
    IF NEW.total_attempts=OLD.total_attempts
       AND NEW.attempts_since_replay>OLD.attempts_since_replay THEN
        RAISE EXCEPTION 'webhook attempt history must advance with lifetime count';
    END IF;
    IF NEW.total_attempts=OLD.total_attempts+1
       AND NEW.attempts_since_replay<>OLD.attempts_since_replay+1 THEN
        RAISE EXCEPTION 'webhook attempt history must advance exactly once';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS b2b_webhook_deliveries_guard ON b2b_webhook_deliveries;
CREATE TRIGGER b2b_webhook_deliveries_guard
BEFORE UPDATE OR DELETE ON b2b_webhook_deliveries
FOR EACH ROW EXECUTE FUNCTION guard_b2b_webhook_delivery();

CREATE OR REPLACE FUNCTION reject_b2b_webhook_evidence_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'webhook delivery attempts and replay evidence are append-only';
END $$;
DROP TRIGGER IF EXISTS b2b_webhook_delivery_attempts_immutable ON b2b_webhook_delivery_attempts;
CREATE TRIGGER b2b_webhook_delivery_attempts_immutable
BEFORE UPDATE OR DELETE ON b2b_webhook_delivery_attempts
FOR EACH ROW EXECUTE FUNCTION reject_b2b_webhook_evidence_mutation();
DROP TRIGGER IF EXISTS b2b_webhook_delivery_attempts_no_truncate ON b2b_webhook_delivery_attempts;
CREATE TRIGGER b2b_webhook_delivery_attempts_no_truncate
BEFORE TRUNCATE ON b2b_webhook_delivery_attempts
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_webhook_evidence_mutation();
DROP TRIGGER IF EXISTS b2b_webhook_delivery_replay_events_immutable ON b2b_webhook_delivery_replay_events;
CREATE TRIGGER b2b_webhook_delivery_replay_events_immutable
BEFORE UPDATE OR DELETE ON b2b_webhook_delivery_replay_events
FOR EACH ROW EXECUTE FUNCTION reject_b2b_webhook_evidence_mutation();
DROP TRIGGER IF EXISTS b2b_webhook_delivery_replay_events_no_truncate ON b2b_webhook_delivery_replay_events;
CREATE TRIGGER b2b_webhook_delivery_replay_events_no_truncate
BEFORE TRUNCATE ON b2b_webhook_delivery_replay_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_webhook_evidence_mutation();

CREATE OR REPLACE FUNCTION reject_b2b_webhook_truncate()
RETURNS trigger LANGUAGE plpgsql
AS '
BEGIN
    RAISE EXCEPTION ''webhook subscription and delivery records cannot be truncated'';
END;
';
DROP TRIGGER IF EXISTS b2b_webhook_subscriptions_no_truncate ON b2b_webhook_subscriptions;
CREATE TRIGGER b2b_webhook_subscriptions_no_truncate
BEFORE TRUNCATE ON b2b_webhook_subscriptions
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_webhook_truncate();
DROP TRIGGER IF EXISTS b2b_webhook_deliveries_no_truncate ON b2b_webhook_deliveries;
CREATE TRIGGER b2b_webhook_deliveries_no_truncate
BEFORE TRUNCATE ON b2b_webhook_deliveries
FOR EACH STATEMENT EXECUTE FUNCTION reject_b2b_webhook_truncate();

COMMIT;
