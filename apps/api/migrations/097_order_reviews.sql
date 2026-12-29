-- ORDER-006: tenant-scoped bilateral order reviews, appeal records and immutable audit.
-- No default operator grants are created. Moderation and appeal authority are explicit.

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
        'trust:reviews:moderate','trust:reviews:appeal'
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
        'trust:reviews:moderate','trust:reviews:appeal'
    ));

CREATE TABLE IF NOT EXISTS order_reviews (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    direction text NOT NULL CHECK (direction IN ('customer_to_professional','professional_to_customer')),
    reviewer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewer_role text NOT NULL CHECK (reviewer_role IN ('customer','professional')),
    reviewee_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    rating smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    review_text text NOT NULL DEFAULT '' CHECK (char_length(review_text) <= 4000),
    dimensions jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(dimensions)='object'),
    private_evidence_refs jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(private_evidence_refs)='array' AND jsonb_array_length(private_evidence_refs) <= 5),
    moderation_status text NOT NULL DEFAULT 'pending'
        CHECK (moderation_status IN ('pending','approved','hidden','rejected')),
    publication_status text NOT NULL DEFAULT 'pending_pair'
        CHECK (publication_status IN ('pending_pair','published','withdrawn')),
    moderated_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    moderation_reason text NOT NULL DEFAULT '',
    published_at timestamptz,
    withdrawn_at timestamptz,
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 8 AND 200),
    request_sha256 text NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (reviewer_identity_id <> reviewee_identity_id),
    CHECK (
        (direction='customer_to_professional' AND reviewer_role='customer') OR
        (direction='professional_to_customer' AND reviewer_role='professional')
    ),
    CHECK (
        (moderation_status='pending' AND moderated_by_identity_id IS NULL AND moderation_reason='') OR
        (moderation_status<>'pending' AND moderated_by_identity_id IS NOT NULL AND length(btrim(moderation_reason)) BETWEEN 1 AND 1000)
    ),
    CHECK (
        (publication_status='pending_pair' AND published_at IS NULL AND withdrawn_at IS NULL) OR
        (publication_status='published' AND published_at IS NOT NULL AND withdrawn_at IS NULL) OR
        (publication_status='withdrawn' AND withdrawn_at IS NOT NULL)
    ),
    UNIQUE (tenant_id,order_id,direction),
    UNIQUE (tenant_id,order_id,reviewer_identity_id,idempotency_key),
    UNIQUE (id,tenant_id)
);

CREATE INDEX IF NOT EXISTS order_reviews_public_provider_idx
    ON order_reviews(tenant_id,reviewee_identity_id,created_at DESC)
    WHERE direction='customer_to_professional' AND moderation_status='approved' AND publication_status='published';
CREATE INDEX IF NOT EXISTS order_reviews_order_idx
    ON order_reviews(tenant_id,order_id,direction);

CREATE TABLE IF NOT EXISTS order_review_appeals (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    review_id text NOT NULL,
    appellant_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    original_moderator_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','upheld','reversed')),
    decided_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    decision_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    UNIQUE (tenant_id,review_id),
    UNIQUE (id,tenant_id),
    FOREIGN KEY (review_id,tenant_id) REFERENCES order_reviews(id,tenant_id) ON DELETE RESTRICT,
    CHECK (
        (status='pending' AND decided_by_identity_id IS NULL AND decision_reason='' AND decided_at IS NULL) OR
        (status<>'pending' AND decided_by_identity_id IS NOT NULL AND decided_by_identity_id<>appellant_identity_id
            AND decided_by_identity_id<>original_moderator_identity_id
            AND length(btrim(decision_reason)) BETWEEN 1 AND 1000 AND decided_at IS NOT NULL)
    )
);

CREATE TABLE IF NOT EXISTS order_review_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    review_id text NOT NULL,
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    appeal_id text,
    action text NOT NULL CHECK (action IN (
        'submitted','moderation_approved','moderation_hidden','moderation_rejected',
        'withdrawn','appeal_submitted','appeal_upheld','appeal_reversed','pair_published'
    )),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_role text NOT NULL CHECK (actor_role IN ('customer','professional','operator','system')),
    reason text NOT NULL DEFAULT '',
    from_moderation_status text,
    to_moderation_status text,
    from_publication_status text,
    to_publication_status text,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (review_id,tenant_id) REFERENCES order_reviews(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (appeal_id,tenant_id) REFERENCES order_review_appeals(id,tenant_id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS order_review_events_tenant_review_idx
    ON order_review_events(tenant_id,review_id,id);

CREATE OR REPLACE FUNCTION guard_order_review_event_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM order_reviews r
        WHERE r.id=NEW.review_id AND r.tenant_id=NEW.tenant_id AND r.order_id=NEW.order_id
    ) THEN
        RAISE EXCEPTION 'order review event must match its tenant-scoped review and order';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION reject_order_review_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order review audit history is append-only';
END $$;

DROP TRIGGER IF EXISTS order_review_event_insert_guard ON order_review_events;
CREATE TRIGGER order_review_event_insert_guard
    BEFORE INSERT ON order_review_events
    FOR EACH ROW EXECUTE FUNCTION guard_order_review_event_insert();
DROP TRIGGER IF EXISTS order_review_events_immutable ON order_review_events;
CREATE TRIGGER order_review_events_immutable
    BEFORE UPDATE OR DELETE ON order_review_events
    FOR EACH ROW EXECUTE FUNCTION reject_order_review_event_mutation();
DROP TRIGGER IF EXISTS order_review_events_no_truncate ON order_review_events;
CREATE TRIGGER order_review_events_no_truncate
    BEFORE TRUNCATE ON order_review_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_review_event_mutation();

CREATE OR REPLACE FUNCTION guard_order_review_identity_and_audit()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.direction IS DISTINCT FROM OLD.direction
       OR NEW.reviewer_identity_id IS DISTINCT FROM OLD.reviewer_identity_id
       OR NEW.reviewer_role IS DISTINCT FROM OLD.reviewer_role
       OR NEW.reviewee_identity_id IS DISTINCT FROM OLD.reviewee_identity_id
       OR NEW.rating IS DISTINCT FROM OLD.rating
       OR NEW.review_text IS DISTINCT FROM OLD.review_text
       OR NEW.dimensions IS DISTINCT FROM OLD.dimensions
       OR NEW.private_evidence_refs IS DISTINCT FROM OLD.private_evidence_refs
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.request_sha256 IS DISTINCT FROM OLD.request_sha256
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'order review submission identity and content are immutable';
    END IF;
    IF NEW.moderation_status IS DISTINCT FROM OLD.moderation_status
       OR NEW.publication_status IS DISTINCT FROM OLD.publication_status
       OR NEW.moderated_by_identity_id IS DISTINCT FROM OLD.moderated_by_identity_id
       OR NEW.moderation_reason IS DISTINCT FROM OLD.moderation_reason
       OR NEW.published_at IS DISTINCT FROM OLD.published_at
       OR NEW.withdrawn_at IS DISTINCT FROM OLD.withdrawn_at THEN
        IF NOT EXISTS (
            SELECT 1 FROM order_review_events e
            WHERE e.review_id=OLD.id AND e.tenant_id=OLD.tenant_id
              AND e.from_moderation_status IS NOT DISTINCT FROM OLD.moderation_status
              AND e.to_moderation_status IS NOT DISTINCT FROM NEW.moderation_status
              AND e.from_publication_status IS NOT DISTINCT FROM OLD.publication_status
              AND e.to_publication_status IS NOT DISTINCT FROM NEW.publication_status
              AND e.created_at=NEW.updated_at
        ) THEN
            RAISE EXCEPTION 'order review state change requires an append-only event';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS order_review_identity_audit_guard ON order_reviews;
CREATE TRIGGER order_review_identity_audit_guard
    BEFORE UPDATE ON order_reviews
    FOR EACH ROW EXECUTE FUNCTION guard_order_review_identity_and_audit();

CREATE OR REPLACE FUNCTION guard_order_review_appeal_identity_and_audit()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.review_id IS DISTINCT FROM OLD.review_id
       OR NEW.appellant_identity_id IS DISTINCT FROM OLD.appellant_identity_id
       OR NEW.original_moderator_identity_id IS DISTINCT FROM OLD.original_moderator_identity_id
       OR NEW.reason IS DISTINCT FROM OLD.reason
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'order review appeal identity is immutable';
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status
       OR NEW.decided_by_identity_id IS DISTINCT FROM OLD.decided_by_identity_id
       OR NEW.decision_reason IS DISTINCT FROM OLD.decision_reason
       OR NEW.decided_at IS DISTINCT FROM OLD.decided_at THEN
        IF NOT EXISTS (
            SELECT 1 FROM order_review_events e
            WHERE e.appeal_id=OLD.id AND e.tenant_id=OLD.tenant_id
              AND e.action IN ('appeal_upheld','appeal_reversed')
              AND e.created_at=NEW.decided_at
        ) THEN
            RAISE EXCEPTION 'order review appeal decision requires an append-only event';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS order_review_appeal_identity_audit_guard ON order_review_appeals;
CREATE TRIGGER order_review_appeal_identity_audit_guard
    BEFORE UPDATE ON order_review_appeals
    FOR EACH ROW EXECUTE FUNCTION guard_order_review_appeal_identity_and_audit();

CREATE OR REPLACE FUNCTION reject_order_review_appeal_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order review appeals cannot be deleted';
END $$;
DROP TRIGGER IF EXISTS order_review_appeals_no_delete ON order_review_appeals;
CREATE TRIGGER order_review_appeals_no_delete
    BEFORE DELETE ON order_review_appeals
    FOR EACH ROW EXECUTE FUNCTION reject_order_review_appeal_delete();
DROP TRIGGER IF EXISTS order_review_appeals_no_truncate ON order_review_appeals;
CREATE TRIGGER order_review_appeals_no_truncate
    BEFORE TRUNCATE ON order_review_appeals
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_review_event_mutation();
),
    policy_version text NOT NULL DEFAULT 'order-review-v1' CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    direction text NOT NULL CHECK (direction IN ('customer_to_professional','professional_to_customer')),
    reviewer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewer_role text NOT NULL CHECK (reviewer_role IN ('customer','professional')),
    reviewee_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    rating smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
    review_text text NOT NULL DEFAULT '' CHECK (char_length(review_text) <= 4000),
    dimensions jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(dimensions)='object'),
    private_evidence_refs jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(private_evidence_refs)='array' AND jsonb_array_length(private_evidence_refs) <= 5),
    moderation_status text NOT NULL DEFAULT 'pending'
        CHECK (moderation_status IN ('pending','approved','hidden','rejected')),
    publication_status text NOT NULL DEFAULT 'pending_pair'
        CHECK (publication_status IN ('pending_pair','published','withdrawn')),
    moderated_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    moderation_reason text NOT NULL DEFAULT '',
    published_at timestamptz,
    withdrawn_at timestamptz,
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 8 AND 200),
    request_sha256 text NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (reviewer_identity_id <> reviewee_identity_id),
    CHECK (
        (direction='customer_to_professional' AND reviewer_role='customer') OR
        (direction='professional_to_customer' AND reviewer_role='professional')
    ),
    CHECK (
        (moderation_status='pending' AND moderated_by_identity_id IS NULL AND moderation_reason='') OR
        (moderation_status<>'pending' AND moderated_by_identity_id IS NOT NULL AND length(btrim(moderation_reason)) BETWEEN 1 AND 1000)
    ),
    CHECK (
        (publication_status='pending_pair' AND published_at IS NULL AND withdrawn_at IS NULL) OR
        (publication_status='published' AND published_at IS NOT NULL AND withdrawn_at IS NULL) OR
        (publication_status='withdrawn' AND withdrawn_at IS NOT NULL)
    ),
    UNIQUE (tenant_id,order_id,direction),
    UNIQUE (tenant_id,order_id,reviewer_identity_id,idempotency_key),
    UNIQUE (id,tenant_id)
);

CREATE INDEX IF NOT EXISTS order_reviews_public_provider_idx
    ON order_reviews(tenant_id,reviewee_identity_id,created_at DESC)
    WHERE direction='customer_to_professional' AND moderation_status='approved' AND publication_status='published';
CREATE INDEX IF NOT EXISTS order_reviews_order_idx
    ON order_reviews(tenant_id,order_id,direction);

CREATE TABLE IF NOT EXISTS order_review_appeals (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    review_id text NOT NULL,
    appellant_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    original_moderator_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 1000),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','upheld','reversed')),
    decided_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    decision_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    UNIQUE (tenant_id,review_id),
    UNIQUE (id,tenant_id),
    FOREIGN KEY (review_id,tenant_id) REFERENCES order_reviews(id,tenant_id) ON DELETE RESTRICT,
    CHECK (
        (status='pending' AND decided_by_identity_id IS NULL AND decision_reason='' AND decided_at IS NULL) OR
        (status<>'pending' AND decided_by_identity_id IS NOT NULL AND decided_by_identity_id<>appellant_identity_id
            AND decided_by_identity_id<>original_moderator_identity_id
            AND length(btrim(decision_reason)) BETWEEN 1 AND 1000 AND decided_at IS NOT NULL)
    )
);

CREATE TABLE IF NOT EXISTS order_review_events (
    id bigserial PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    review_id text NOT NULL,
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    appeal_id text,
    action text NOT NULL CHECK (action IN (
        'submitted','moderation_approved','moderation_hidden','moderation_rejected',
        'withdrawn','appeal_submitted','appeal_upheld','appeal_reversed','pair_published'
    )),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_role text NOT NULL CHECK (actor_role IN ('customer','professional','operator','system')),
    reason text NOT NULL DEFAULT '',
    from_moderation_status text,
    to_moderation_status text,
    from_publication_status text,
    to_publication_status text,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (review_id,tenant_id) REFERENCES order_reviews(id,tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (appeal_id,tenant_id) REFERENCES order_review_appeals(id,tenant_id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS order_review_events_tenant_review_idx
    ON order_review_events(tenant_id,review_id,id);

CREATE OR REPLACE FUNCTION guard_order_review_event_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM order_reviews r
        WHERE r.id=NEW.review_id AND r.tenant_id=NEW.tenant_id AND r.order_id=NEW.order_id
    ) THEN
        RAISE EXCEPTION 'order review event must match its tenant-scoped review and order';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION reject_order_review_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order review audit history is append-only';
END $$;

DROP TRIGGER IF EXISTS order_review_event_insert_guard ON order_review_events;
CREATE TRIGGER order_review_event_insert_guard
    BEFORE INSERT ON order_review_events
    FOR EACH ROW EXECUTE FUNCTION guard_order_review_event_insert();
DROP TRIGGER IF EXISTS order_review_events_immutable ON order_review_events;
CREATE TRIGGER order_review_events_immutable
    BEFORE UPDATE OR DELETE ON order_review_events
    FOR EACH ROW EXECUTE FUNCTION reject_order_review_event_mutation();
DROP TRIGGER IF EXISTS order_review_events_no_truncate ON order_review_events;
CREATE TRIGGER order_review_events_no_truncate
    BEFORE TRUNCATE ON order_review_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_review_event_mutation();

CREATE OR REPLACE FUNCTION guard_order_review_identity_and_audit()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.direction IS DISTINCT FROM OLD.direction
       OR NEW.reviewer_identity_id IS DISTINCT FROM OLD.reviewer_identity_id
       OR NEW.reviewer_role IS DISTINCT FROM OLD.reviewer_role
       OR NEW.reviewee_identity_id IS DISTINCT FROM OLD.reviewee_identity_id
       OR NEW.rating IS DISTINCT FROM OLD.rating
       OR NEW.review_text IS DISTINCT FROM OLD.review_text
       OR NEW.dimensions IS DISTINCT FROM OLD.dimensions
       OR NEW.private_evidence_refs IS DISTINCT FROM OLD.private_evidence_refs
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.request_sha256 IS DISTINCT FROM OLD.request_sha256
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'order review submission identity and content are immutable';
    END IF;
    IF NEW.moderation_status IS DISTINCT FROM OLD.moderation_status
       OR NEW.publication_status IS DISTINCT FROM OLD.publication_status
       OR NEW.moderated_by_identity_id IS DISTINCT FROM OLD.moderated_by_identity_id
       OR NEW.moderation_reason IS DISTINCT FROM OLD.moderation_reason
       OR NEW.published_at IS DISTINCT FROM OLD.published_at
       OR NEW.withdrawn_at IS DISTINCT FROM OLD.withdrawn_at THEN
        IF NOT EXISTS (
            SELECT 1 FROM order_review_events e
            WHERE e.review_id=OLD.id AND e.tenant_id=OLD.tenant_id
              AND e.from_moderation_status IS NOT DISTINCT FROM OLD.moderation_status
              AND e.to_moderation_status IS NOT DISTINCT FROM NEW.moderation_status
              AND e.from_publication_status IS NOT DISTINCT FROM OLD.publication_status
              AND e.to_publication_status IS NOT DISTINCT FROM NEW.publication_status
              AND e.created_at=NEW.updated_at
        ) THEN
            RAISE EXCEPTION 'order review state change requires an append-only event';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS order_review_identity_audit_guard ON order_reviews;
CREATE TRIGGER order_review_identity_audit_guard
    BEFORE UPDATE ON order_reviews
    FOR EACH ROW EXECUTE FUNCTION guard_order_review_identity_and_audit();

CREATE OR REPLACE FUNCTION guard_order_review_appeal_identity_and_audit()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.review_id IS DISTINCT FROM OLD.review_id
       OR NEW.appellant_identity_id IS DISTINCT FROM OLD.appellant_identity_id
       OR NEW.original_moderator_identity_id IS DISTINCT FROM OLD.original_moderator_identity_id
       OR NEW.reason IS DISTINCT FROM OLD.reason
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'order review appeal identity is immutable';
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status
       OR NEW.decided_by_identity_id IS DISTINCT FROM OLD.decided_by_identity_id
       OR NEW.decision_reason IS DISTINCT FROM OLD.decision_reason
       OR NEW.decided_at IS DISTINCT FROM OLD.decided_at THEN
        IF NOT EXISTS (
            SELECT 1 FROM order_review_events e
            WHERE e.appeal_id=OLD.id AND e.tenant_id=OLD.tenant_id
              AND e.action IN ('appeal_upheld','appeal_reversed')
              AND e.created_at=NEW.decided_at
        ) THEN
            RAISE EXCEPTION 'order review appeal decision requires an append-only event';
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS order_review_appeal_identity_audit_guard ON order_review_appeals;
CREATE TRIGGER order_review_appeal_identity_audit_guard
    BEFORE UPDATE ON order_review_appeals
    FOR EACH ROW EXECUTE FUNCTION guard_order_review_appeal_identity_and_audit();

CREATE OR REPLACE FUNCTION reject_order_review_appeal_delete()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order review appeals cannot be deleted';
END $$;
DROP TRIGGER IF EXISTS order_review_appeals_no_delete ON order_review_appeals;
CREATE TRIGGER order_review_appeals_no_delete
    BEFORE DELETE ON order_review_appeals
    FOR EACH ROW EXECUTE FUNCTION reject_order_review_appeal_delete();
DROP TRIGGER IF EXISTS order_review_appeals_no_truncate ON order_review_appeals;
CREATE TRIGGER order_review_appeals_no_truncate
    BEFORE TRUNCATE ON order_review_appeals
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_review_event_mutation();
