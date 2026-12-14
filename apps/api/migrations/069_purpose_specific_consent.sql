CREATE TABLE IF NOT EXISTS consent_grants (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    subject_membership_id text NOT NULL,
    market_id text NOT NULL CHECK (market_id ~ '^[A-Z]{2,8}$'),
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    purpose text NOT NULL CHECK (purpose ~ '^[a-z][a-z0-9._-]{0,63}$'),
    policy_version text NOT NULL CHECK (policy_version ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    policy_published_at timestamptz NOT NULL,
    document_sha256 char(64) NOT NULL CHECK (document_sha256 ~ '^[0-9a-f]{64}$'),
    grant_actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    grant_source text NOT NULL CHECK (grant_source = 'customer_explicit'),
    granted_at timestamptz NOT NULL,
    revoked_at timestamptz,
    revoked_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    revocation_reason text,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (subject_membership_id, subject_identity_id, tenant_id)
        REFERENCES identity_memberships(id, identity_id, tenant_id) ON DELETE RESTRICT,
    CHECK (grant_actor_identity_id = subject_identity_id),
    CHECK (granted_at >= policy_published_at),
    CHECK (
        (revoked_at IS NULL AND revoked_by_identity_id IS NULL AND revocation_reason IS NULL)
        OR
        (revoked_at IS NOT NULL AND revoked_by_identity_id = subject_identity_id
            AND revoked_at >= granted_at
            AND revocation_reason IS NOT NULL AND length(btrim(revocation_reason)) BETWEEN 1 AND 500)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS consent_grants_active_scope_version_idx
    ON consent_grants(tenant_id, subject_identity_id, market_id, locale, purpose, policy_version)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS consent_grants_subject_scope_idx
    ON consent_grants(tenant_id, subject_identity_id, market_id, locale, purpose, granted_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS consent_events (
    id text PRIMARY KEY,
    consent_id text NOT NULL,
    tenant_id text NOT NULL,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    market_id text NOT NULL CHECK (market_id ~ '^[A-Z]{2,8}$'),
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    purpose text NOT NULL CHECK (purpose ~ '^[a-z][a-z0-9._-]{0,63}$'),
    policy_version text NOT NULL CHECK (policy_version ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    policy_published_at timestamptz NOT NULL,
    document_sha256 char(64) NOT NULL CHECK (document_sha256 ~ '^[0-9a-f]{64}$'),
    action text NOT NULL CHECK (action IN ('granted', 'revoked')),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    source text,
    reason text,
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 8 AND 200),
    request_sha256 char(64) NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL,
    FOREIGN KEY (tenant_id, consent_id)
        REFERENCES consent_grants(tenant_id, id) ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED,
    UNIQUE (tenant_id, actor_identity_id, idempotency_key),
    CHECK (actor_identity_id = subject_identity_id),
    CHECK (
        (action = 'granted' AND source IS NOT NULL AND source = 'customer_explicit' AND reason IS NULL)
        OR
        (action = 'revoked' AND source IS NULL AND reason IS NOT NULL AND length(btrim(reason)) BETWEEN 1 AND 500)
    )
);

CREATE INDEX IF NOT EXISTS consent_events_subject_history_idx
    ON consent_events(tenant_id, subject_identity_id, market_id, locale, purpose, created_at, id);

CREATE INDEX IF NOT EXISTS consent_events_consent_history_idx
    ON consent_events(tenant_id, consent_id, created_at, id);

CREATE OR REPLACE FUNCTION guard_consent_events_immutable()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'consent events are append-only';
END $$;

DROP TRIGGER IF EXISTS consent_events_no_update_delete ON consent_events;
CREATE TRIGGER consent_events_no_update_delete
    BEFORE UPDATE OR DELETE ON consent_events
    FOR EACH ROW EXECUTE FUNCTION guard_consent_events_immutable();

DROP TRIGGER IF EXISTS consent_events_no_truncate ON consent_events;
CREATE TRIGGER consent_events_no_truncate
    BEFORE TRUNCATE ON consent_events
    FOR EACH STATEMENT EXECUTE FUNCTION guard_consent_events_immutable();

CREATE OR REPLACE FUNCTION guard_consent_grant_projection()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'consent grant projections cannot be deleted';
    END IF;

    IF TG_OP = 'INSERT' THEN
        IF NOT EXISTS (
            SELECT 1 FROM consent_events
            WHERE consent_id = NEW.id AND tenant_id = NEW.tenant_id
              AND subject_identity_id = NEW.subject_identity_id
              AND market_id = NEW.market_id AND locale = NEW.locale AND purpose = NEW.purpose
              AND policy_version = NEW.policy_version
              AND policy_published_at = NEW.policy_published_at
              AND document_sha256 = NEW.document_sha256
              AND action = 'granted'
              AND actor_identity_id = NEW.grant_actor_identity_id
              AND source = NEW.grant_source AND reason IS NULL
              AND created_at = NEW.granted_at
        ) THEN
            RAISE EXCEPTION 'consent grant projections require a matching immutable grant event';
        END IF;
        RETURN NEW;
    END IF;

    IF (NEW.id, NEW.tenant_id, NEW.subject_identity_id, NEW.subject_membership_id,
        NEW.market_id, NEW.locale, NEW.purpose, NEW.policy_version, NEW.policy_published_at,
        NEW.document_sha256, NEW.grant_actor_identity_id, NEW.grant_source, NEW.granted_at)
       IS DISTINCT FROM
       (OLD.id, OLD.tenant_id, OLD.subject_identity_id, OLD.subject_membership_id,
        OLD.market_id, OLD.locale, OLD.purpose, OLD.policy_version, OLD.policy_published_at,
        OLD.document_sha256, OLD.grant_actor_identity_id, OLD.grant_source, OLD.granted_at) THEN
        RAISE EXCEPTION 'consent grant identity and policy provenance are immutable';
    END IF;

    IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
       OR NEW.revoked_by_identity_id IS DISTINCT FROM OLD.subject_identity_id
       OR NEW.revocation_reason IS NULL OR length(btrim(NEW.revocation_reason)) NOT BETWEEN 1 AND 500
       OR NEW.revoked_at < OLD.granted_at THEN
        RAISE EXCEPTION 'consent grants allow one subject-owned revocation transition only';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM consent_events
        WHERE consent_id = NEW.id AND tenant_id = NEW.tenant_id
          AND subject_identity_id = NEW.subject_identity_id
          AND market_id = NEW.market_id AND locale = NEW.locale AND purpose = NEW.purpose
          AND policy_version = NEW.policy_version
          AND policy_published_at = NEW.policy_published_at
          AND document_sha256 = NEW.document_sha256
          AND action = 'revoked'
          AND actor_identity_id = NEW.revoked_by_identity_id
          AND source IS NULL AND reason = NEW.revocation_reason
          AND created_at = NEW.revoked_at
    ) THEN
        RAISE EXCEPTION 'consent revocation projections require a matching immutable revocation event';
    END IF;

    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS consent_grants_guard_update_delete ON consent_grants;
CREATE TRIGGER consent_grants_guard_update_delete
    BEFORE INSERT OR UPDATE OR DELETE ON consent_grants
    FOR EACH ROW EXECUTE FUNCTION guard_consent_grant_projection();

CREATE OR REPLACE FUNCTION verify_consent_event_projection()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    grant_row consent_grants%ROWTYPE;
BEGIN
    SELECT * INTO grant_row
    FROM consent_grants
    WHERE tenant_id = NEW.tenant_id AND id = NEW.consent_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'consent event has no matching grant projection';
    END IF;

    IF NEW.subject_identity_id IS DISTINCT FROM grant_row.subject_identity_id
       OR NEW.market_id IS DISTINCT FROM grant_row.market_id
       OR NEW.locale IS DISTINCT FROM grant_row.locale
       OR NEW.purpose IS DISTINCT FROM grant_row.purpose
       OR NEW.policy_version IS DISTINCT FROM grant_row.policy_version
       OR NEW.policy_published_at IS DISTINCT FROM grant_row.policy_published_at
       OR NEW.document_sha256 IS DISTINCT FROM grant_row.document_sha256 THEN
        RAISE EXCEPTION 'consent event scope and policy provenance must match its grant projection';
    END IF;

    IF NEW.action = 'granted' THEN
        IF NEW.actor_identity_id IS DISTINCT FROM grant_row.grant_actor_identity_id
           OR NEW.source IS DISTINCT FROM grant_row.grant_source
           OR NEW.reason IS NOT NULL
           OR NEW.created_at IS DISTINCT FROM grant_row.granted_at THEN
            RAISE EXCEPTION 'grant event must match the immutable grant projection';
        END IF;
    ELSIF NEW.action = 'revoked' THEN
        IF grant_row.revoked_at IS NULL
           OR NEW.actor_identity_id IS DISTINCT FROM grant_row.revoked_by_identity_id
           OR NEW.source IS NOT NULL
           OR NEW.reason IS DISTINCT FROM grant_row.revocation_reason
           OR NEW.created_at IS DISTINCT FROM grant_row.revoked_at THEN
            RAISE EXCEPTION 'revocation event must match the subject-owned revocation projection';
        END IF;
    END IF;

    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS consent_events_projection_consistency ON consent_events;
CREATE CONSTRAINT TRIGGER consent_events_projection_consistency
    AFTER INSERT ON consent_events
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION verify_consent_event_projection();

CREATE OR REPLACE FUNCTION guard_consent_grant_truncate()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'consent grant projections cannot be truncated';
END $$;

DROP TRIGGER IF EXISTS consent_grants_guard_truncate ON consent_grants;
CREATE TRIGGER consent_grants_guard_truncate
    BEFORE TRUNCATE ON consent_grants
    FOR EACH STATEMENT EXECUTE FUNCTION guard_consent_grant_truncate();
