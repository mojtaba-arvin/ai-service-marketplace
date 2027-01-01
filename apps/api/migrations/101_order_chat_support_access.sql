-- MSG-004 support access is explicit, order-scoped, time-bounded, and audited.
-- A support role alone never grants access to an order conversation.

ALTER TABLE support_agent_action_grants
    DROP CONSTRAINT IF EXISTS support_agent_action_grants_action_check;
ALTER TABLE support_agent_action_grants
    ADD CONSTRAINT support_agent_action_grants_action_check CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:escalation:request',
        'support:team:manage',
        'support:knowledge:read',
        'support:knowledge:write',
        'support:knowledge:review',
        'support:knowledge:publish',
        'support:order_chat:read',
        'support:order_chat:send'
    ));

ALTER TABLE support_agent_permission_events
    DROP CONSTRAINT IF EXISTS support_agent_permission_events_action_check;
ALTER TABLE support_agent_permission_events
    ADD CONSTRAINT support_agent_permission_events_action_check CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:escalation:request',
        'support:team:manage',
        'support:knowledge:read',
        'support:knowledge:write',
        'support:knowledge:review',
        'support:knowledge:publish',
        'support:order_chat:read',
        'support:order_chat:send'
    ));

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
        'professional_tracking:support:grant',
        'order_chat:support:grant'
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
        'professional_tracking:support:grant',
        'order_chat:support:grant'
    ));

CREATE TABLE IF NOT EXISTS order_chat_support_access (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    support_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    granted_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    access_level text NOT NULL CHECK (access_level IN ('read','read_send')),
    reason_code text NOT NULL CHECK (reason_code IN (
        'support_case_investigation','safety_incident','customer_reported_delay','service_dispute'
    )),
    expires_at timestamptz NOT NULL,
    idempotency_key_hash text NOT NULL CHECK (idempotency_key_hash ~ '^[a-f0-9]{64}$'),
    request_fingerprint text NOT NULL CHECK (request_fingerprint ~ '^[a-f0-9]{64}$'),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    revoked_at timestamptz,
    revoked_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    revoke_reason_code text CHECK (revoke_reason_code IS NULL OR revoke_reason_code IN (
        'access_no_longer_required','support_case_closed','consent_withdrawn','policy_changed'
    )),
    revoke_idempotency_key_hash text CHECK (
        revoke_idempotency_key_hash IS NULL OR revoke_idempotency_key_hash ~ '^[a-f0-9]{64}$'
    ),
    revoke_request_fingerprint text CHECK (
        revoke_request_fingerprint IS NULL OR revoke_request_fingerprint ~ '^[a-f0-9]{64}$'
    ),
    UNIQUE (tenant_id,order_id,support_identity_id,idempotency_key_hash),
    CHECK (expires_at > created_at),
    CHECK (
        (revoked_at IS NULL AND revoked_by_identity_id IS NULL AND revoke_reason_code IS NULL
            AND revoke_idempotency_key_hash IS NULL AND revoke_request_fingerprint IS NULL)
        OR
        (revoked_at IS NOT NULL AND revoked_by_identity_id IS NOT NULL AND revoke_reason_code IS NOT NULL
            AND revoke_idempotency_key_hash IS NOT NULL AND revoke_request_fingerprint IS NOT NULL
            AND revoked_at >= created_at)
    )
);

CREATE INDEX IF NOT EXISTS order_chat_support_access_lookup_idx
    ON order_chat_support_access(tenant_id,order_id,support_identity_id,expires_at DESC)
    WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS order_chat_support_access_revoke_idempotency_idx
    ON order_chat_support_access(tenant_id,order_id,support_identity_id,revoke_idempotency_key_hash)
    WHERE revoke_idempotency_key_hash IS NOT NULL;

CREATE TABLE IF NOT EXISTS order_chat_support_access_events (
    event_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    grant_id text NOT NULL REFERENCES order_chat_support_access(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL CHECK (length(btrim(order_id)) BETWEEN 1 AND 120),
    support_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('grant','revoke')),
    reason_code text NOT NULL,
    access_level text NOT NULL CHECK (access_level IN ('read','read_send')),
    expires_at timestamptz NOT NULL,
    idempotency_key_hash text NOT NULL CHECK (idempotency_key_hash ~ '^[a-f0-9]{64}$'),
    request_fingerprint text NOT NULL CHECK (request_fingerprint ~ '^[a-f0-9]{64}$'),
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    UNIQUE (grant_id,action),
    CHECK (
        (action='grant' AND reason_code IN (
            'support_case_investigation','safety_incident','customer_reported_delay','service_dispute'
        ))
        OR
        (action='revoke' AND reason_code IN (
            'access_no_longer_required','support_case_closed','consent_withdrawn','policy_changed'
        ))
    )
);
CREATE INDEX IF NOT EXISTS order_chat_support_access_events_scope_idx
    ON order_chat_support_access_events(tenant_id,order_id,created_at DESC,event_id DESC);

ALTER TABLE order_chat_messages
    ADD COLUMN IF NOT EXISTS support_access_grant_id text;
ALTER TABLE order_chat_messages
    DROP CONSTRAINT IF EXISTS order_chat_messages_sender_role_check;
ALTER TABLE order_chat_messages
    ADD CONSTRAINT order_chat_messages_sender_role_check
    CHECK (sender_role IN ('customer','professional','support'));
ALTER TABLE order_chat_messages
    ADD CONSTRAINT order_chat_messages_support_access_grant_fk
    FOREIGN KEY (support_access_grant_id) REFERENCES order_chat_support_access(id) ON DELETE RESTRICT;
ALTER TABLE order_chat_messages
    ADD CONSTRAINT order_chat_messages_support_access_role_check
    CHECK ((sender_role='support') = (support_access_grant_id IS NOT NULL));
CREATE INDEX IF NOT EXISTS order_chat_messages_support_access_grant_idx
    ON order_chat_messages(support_access_grant_id)
    WHERE support_access_grant_id IS NOT NULL;

ALTER TABLE order_chat_audit_events
    ADD COLUMN IF NOT EXISTS support_access_grant_id text;
ALTER TABLE order_chat_audit_events
    DROP CONSTRAINT IF EXISTS order_chat_audit_events_actor_role_check;
ALTER TABLE order_chat_audit_events
    ADD CONSTRAINT order_chat_audit_events_actor_role_check
    CHECK (actor_role IN ('customer','professional','support'));
ALTER TABLE order_chat_audit_events
    ADD CONSTRAINT order_chat_audit_events_support_access_grant_fk
    FOREIGN KEY (support_access_grant_id) REFERENCES order_chat_support_access(id) ON DELETE RESTRICT;
ALTER TABLE order_chat_audit_events
    ADD CONSTRAINT order_chat_audit_events_support_access_role_check
    CHECK ((actor_role='support') = (support_access_grant_id IS NOT NULL));
CREATE INDEX IF NOT EXISTS order_chat_audit_support_access_grant_idx
    ON order_chat_audit_events(support_access_grant_id)
    WHERE support_access_grant_id IS NOT NULL;

CREATE OR REPLACE FUNCTION guard_order_chat_support_access_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'order chat support access grants cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'order chat support access grants cannot be deleted';
    END IF;
    IF TG_OP='INSERT' THEN
        IF current_setting('app.order_chat_support_access_write',true) IS DISTINCT FROM 'enabled'
           OR current_setting('app.order_chat_support_access_tenant_id',true) IS DISTINCT FROM NEW.tenant_id
           OR current_setting('app.order_chat_support_access_actor_id',true) IS DISTINCT FROM NEW.granted_by_identity_id THEN
            RAISE EXCEPTION 'order chat support access grant requires an authorized Support access context';
        END IF;
        IF NEW.expires_at<=transaction_timestamp() OR NEW.created_at>transaction_timestamp() THEN
            RAISE EXCEPTION 'order chat support access grant expiry must be in the future';
        END IF;
        IF NOT EXISTS (
            SELECT 1 FROM orders o
            WHERE o.id=NEW.order_id AND o.tenant_id=NEW.tenant_id
        ) THEN
            RAISE EXCEPTION 'order chat support access grant requires a same-tenant order';
        END IF;
        IF NOT EXISTS (
            SELECT 1
            FROM support_agents sa
            JOIN identity_memberships im
              ON im.tenant_id=sa.tenant_id AND im.identity_id=sa.identity_id
            WHERE sa.tenant_id=NEW.tenant_id AND sa.identity_id=NEW.support_identity_id
              AND sa.active=true AND im.role='support' AND im.status='active'
        ) THEN
            RAISE EXCEPTION 'order chat support access grant requires an active same-tenant support agent';
        END IF;
        IF NOT EXISTS (
            SELECT 1
            FROM identity_memberships im
            JOIN operator_action_grants g
              ON g.tenant_id=im.tenant_id AND g.identity_id=im.identity_id
            WHERE im.tenant_id=NEW.tenant_id AND im.identity_id=NEW.granted_by_identity_id
              AND im.role='operator' AND im.status='active'
              AND g.action='order_chat:support:grant' AND g.revoked_at IS NULL
        ) THEN
            RAISE EXCEPTION 'order chat support access grant requires explicit operator authority';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP='UPDATE' THEN
        IF current_setting('app.order_chat_support_access_revoke',true) IS DISTINCT FROM 'enabled'
           OR current_setting('app.order_chat_support_access_tenant_id',true) IS DISTINCT FROM NEW.tenant_id
           OR current_setting('app.order_chat_support_access_actor_id',true) IS DISTINCT FROM NEW.revoked_by_identity_id THEN
            RAISE EXCEPTION 'order chat support access revocation requires an authorized Support access context';
        END IF;
        IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
           OR NEW.revoked_by_identity_id IS NULL OR NEW.revoke_reason_code IS NULL
           OR NEW.revoke_idempotency_key_hash IS NULL OR NEW.revoke_request_fingerprint IS NULL
           OR NEW.revoked_at < OLD.created_at OR NEW.revoked_at > transaction_timestamp() THEN
            RAISE EXCEPTION 'order chat support access grants allow one revocation transition only';
        END IF;
        IF (NEW.id,NEW.tenant_id,NEW.order_id,NEW.support_identity_id,NEW.granted_by_identity_id,
            NEW.access_level,NEW.reason_code,NEW.expires_at,NEW.idempotency_key_hash,
            NEW.request_fingerprint,NEW.created_at)
           IS DISTINCT FROM
           (OLD.id,OLD.tenant_id,OLD.order_id,OLD.support_identity_id,OLD.granted_by_identity_id,
            OLD.access_level,OLD.reason_code,OLD.expires_at,OLD.idempotency_key_hash,
            OLD.request_fingerprint,OLD.created_at) THEN
            RAISE EXCEPTION 'order chat support access grant facts are immutable';
        END IF;
        IF NOT EXISTS (
            SELECT 1
            FROM identity_memberships im
            JOIN operator_action_grants g
              ON g.tenant_id=im.tenant_id AND g.identity_id=im.identity_id
            WHERE im.tenant_id=NEW.tenant_id AND im.identity_id=NEW.revoked_by_identity_id
              AND im.role='operator' AND im.status='active'
              AND g.action='order_chat:support:grant' AND g.revoked_at IS NULL
        ) THEN
            RAISE EXCEPTION 'order chat support access revocation requires explicit operator authority';
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'unsupported order chat support access mutation';
END;
$$;

DROP TRIGGER IF EXISTS order_chat_support_access_guard ON order_chat_support_access;
CREATE TRIGGER order_chat_support_access_guard
    BEFORE INSERT OR UPDATE OR DELETE ON order_chat_support_access
    FOR EACH ROW EXECUTE FUNCTION guard_order_chat_support_access_mutation();
DROP TRIGGER IF EXISTS order_chat_support_access_no_truncate ON order_chat_support_access;
CREATE TRIGGER order_chat_support_access_no_truncate
    BEFORE TRUNCATE ON order_chat_support_access
    FOR EACH STATEMENT EXECUTE FUNCTION guard_order_chat_support_access_mutation();

CREATE OR REPLACE FUNCTION guard_order_chat_support_access_event_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('app.order_chat_support_access_audit_write',true) IS DISTINCT FROM 'enabled'
       OR current_setting('app.order_chat_support_access_tenant_id',true) IS DISTINCT FROM NEW.tenant_id
       OR current_setting('app.order_chat_support_access_actor_id',true) IS DISTINCT FROM NEW.actor_identity_id THEN
        RAISE EXCEPTION 'order chat support access event requires the authorized audit context';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM order_chat_support_access g
        WHERE g.id=NEW.grant_id AND g.tenant_id=NEW.tenant_id
          AND g.order_id=NEW.order_id AND g.support_identity_id=NEW.support_identity_id
          AND (
            (NEW.action='grant' AND g.granted_by_identity_id=NEW.actor_identity_id
                AND g.reason_code=NEW.reason_code AND g.access_level=NEW.access_level
                AND g.expires_at=NEW.expires_at
                AND g.idempotency_key_hash=NEW.idempotency_key_hash
                AND g.request_fingerprint=NEW.request_fingerprint)
            OR
            (NEW.action='revoke' AND g.revoked_by_identity_id=NEW.actor_identity_id
                AND g.revoke_reason_code=NEW.reason_code AND g.access_level=NEW.access_level
                AND g.expires_at=NEW.expires_at
                AND g.revoke_idempotency_key_hash=NEW.idempotency_key_hash
                AND g.revoke_request_fingerprint=NEW.request_fingerprint)
          )
    ) THEN
        RAISE EXCEPTION 'order chat support access event must match its grant transition';
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION reject_order_chat_support_access_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order chat support access events are append-only';
END;
$$;

DROP TRIGGER IF EXISTS order_chat_support_access_events_insert_guard ON order_chat_support_access_events;
CREATE TRIGGER order_chat_support_access_events_insert_guard
    BEFORE INSERT ON order_chat_support_access_events
    FOR EACH ROW EXECUTE FUNCTION guard_order_chat_support_access_event_insert();
DROP TRIGGER IF EXISTS order_chat_support_access_events_immutable ON order_chat_support_access_events;
CREATE TRIGGER order_chat_support_access_events_immutable
    BEFORE UPDATE OR DELETE ON order_chat_support_access_events
    FOR EACH ROW EXECUTE FUNCTION reject_order_chat_support_access_event_mutation();
DROP TRIGGER IF EXISTS order_chat_support_access_events_no_truncate ON order_chat_support_access_events;
CREATE TRIGGER order_chat_support_access_events_no_truncate
    BEFORE TRUNCATE ON order_chat_support_access_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_chat_support_access_event_mutation();

CREATE OR REPLACE FUNCTION guard_order_chat_message_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('app.order_chat_write', true) IS DISTINCT FROM 'enabled' THEN
        RAISE EXCEPTION 'order chat message insert requires the chat service write context';
    END IF;
    IF current_setting('app.order_chat_tenant_id', true) IS DISTINCT FROM NEW.tenant_id
       OR current_setting('app.order_chat_actor_id', true) IS DISTINCT FROM NEW.sender_identity_id
       OR current_setting('app.order_chat_actor_role', true) IS DISTINCT FROM NEW.sender_role THEN
        RAISE EXCEPTION 'order chat message does not match the authenticated transaction context';
    END IF;
    IF NEW.sender_role='support' THEN
        IF NEW.support_access_grant_id IS NULL
           OR current_setting('app.order_chat_support_access_grant_id',true) IS DISTINCT FROM NEW.support_access_grant_id THEN
            RAISE EXCEPTION 'support order chat grant provenance is required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM support_agents sa
        JOIN identity_memberships im ON im.tenant_id=sa.tenant_id AND im.identity_id=sa.identity_id
            AND im.role='support' AND im.status='active'
        WHERE sa.tenant_id=NEW.tenant_id AND sa.identity_id=NEW.sender_identity_id AND sa.active=true
        FOR SHARE OF sa, im;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'active same-tenant support membership required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM order_chat_support_access g
        WHERE g.id=NEW.support_access_grant_id
          AND g.tenant_id=NEW.tenant_id AND g.order_id=NEW.order_id
          AND g.support_identity_id=NEW.sender_identity_id
          AND g.access_level IN ('read','read_send')
          AND g.revoked_at IS NULL AND g.expires_at>transaction_timestamp()
        FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'active order chat support read grant required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM support_agent_action_grants ag_read
        WHERE ag_read.tenant_id=NEW.tenant_id AND ag_read.identity_id=NEW.sender_identity_id
          AND ag_read.action='support:order_chat:read' AND ag_read.revoked_at IS NULL
        FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'support order chat read permission required' USING ERRCODE='42501';
        END IF;
        PERFORM 1
        FROM order_chat_support_access g
        WHERE g.id=NEW.support_access_grant_id
          AND g.tenant_id=NEW.tenant_id AND g.order_id=NEW.order_id
          AND g.support_identity_id=NEW.sender_identity_id
          AND g.access_level='read_send'
          AND g.revoked_at IS NULL AND g.expires_at>transaction_timestamp()
        FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'active order chat support send grant required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM support_agent_action_grants ag_send
        WHERE ag_send.tenant_id=NEW.tenant_id AND ag_send.identity_id=NEW.sender_identity_id
          AND ag_send.action='support:order_chat:send' AND ag_send.revoked_at IS NULL
        FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'support order chat send permission required' USING ERRCODE='42501';
        END IF;
    ELSIF NEW.support_access_grant_id IS NOT NULL THEN
        RAISE EXCEPTION 'non-support order chat messages cannot carry a support access grant';
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION guard_order_chat_audit_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('app.order_chat_audit_write', true) IS DISTINCT FROM 'enabled' THEN
        RAISE EXCEPTION 'order chat audit insert requires the chat service audit context';
    END IF;
    IF current_setting('app.order_chat_tenant_id', true) IS DISTINCT FROM NEW.tenant_id
       OR current_setting('app.order_chat_actor_id', true) IS DISTINCT FROM NEW.actor_identity_id
       OR current_setting('app.order_chat_actor_role', true) IS DISTINCT FROM NEW.actor_role THEN
        RAISE EXCEPTION 'order chat audit event does not match the authenticated transaction context';
    END IF;
    IF NEW.actor_role='support' THEN
        IF NEW.support_access_grant_id IS NULL
           OR current_setting('app.order_chat_support_access_grant_id',true) IS DISTINCT FROM NEW.support_access_grant_id THEN
            RAISE EXCEPTION 'support order chat grant provenance is required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM support_agents sa
        JOIN identity_memberships im ON im.tenant_id=sa.tenant_id AND im.identity_id=sa.identity_id
            AND im.role='support' AND im.status='active'
        WHERE sa.tenant_id=NEW.tenant_id AND sa.identity_id=NEW.actor_identity_id AND sa.active=true
        FOR SHARE OF sa, im;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'active same-tenant support membership required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM order_chat_support_access g
        WHERE g.id=NEW.support_access_grant_id
          AND g.tenant_id=NEW.tenant_id AND g.order_id=NEW.order_id
          AND g.support_identity_id=NEW.actor_identity_id
          AND g.access_level IN ('read','read_send')
          AND g.revoked_at IS NULL AND g.expires_at>transaction_timestamp()
        FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'active order chat support read grant required' USING ERRCODE='42501';
        END IF;

        PERFORM 1
        FROM support_agent_action_grants ag_read
        WHERE ag_read.tenant_id=NEW.tenant_id AND ag_read.identity_id=NEW.actor_identity_id
          AND ag_read.action='support:order_chat:read' AND ag_read.revoked_at IS NULL
        FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'support order chat read permission required' USING ERRCODE='42501';
        END IF;
        IF NEW.action='message_send' THEN
                    PERFORM 1
                    FROM order_chat_support_access g
                    WHERE g.id=NEW.support_access_grant_id
                      AND g.tenant_id=NEW.tenant_id AND g.order_id=NEW.order_id
                      AND g.support_identity_id=NEW.actor_identity_id
                      AND g.access_level='read_send'
                      AND g.revoked_at IS NULL AND g.expires_at>transaction_timestamp()
                    FOR SHARE;
                    IF NOT FOUND THEN
                        RAISE EXCEPTION 'active order chat support send grant required' USING ERRCODE='42501';
                    END IF;
                     PERFORM 1
                    FROM support_agent_action_grants ag_send
                    WHERE ag_send.tenant_id=NEW.tenant_id AND ag_send.identity_id=NEW.actor_identity_id
                      AND ag_send.action='support:order_chat:send' AND ag_send.revoked_at IS NULL
                    FOR SHARE;
                    IF NOT FOUND THEN
                        RAISE EXCEPTION 'support order chat send permission required' USING ERRCODE='42501';
                    END IF;
    END IF;
    ELSIF NEW.support_access_grant_id IS NOT NULL THEN
        END IF;
    ELSIF NEW.support_access_grant_id IS NOT NULL THEN
        RAISE EXCEPTION 'non-support order chat audit events cannot carry a support access grant';
    END IF;
    RETURN NEW;
END;
$$;

COMMENT ON TABLE order_chat_support_access IS
    'Explicit, time-bounded, per-order Support access. Global Support action grants are also required; role membership alone is insufficient.';
COMMENT ON TABLE order_chat_support_access_events IS
    'Append-only grant/revoke evidence for order chat Support access; no message bodies or private contact data are stored.';
