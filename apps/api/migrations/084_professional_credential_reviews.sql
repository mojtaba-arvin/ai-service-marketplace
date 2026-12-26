-- TRUST-008: provider-neutral professional credential review records,
-- append-only decision history, and encrypted private evidence metadata.
-- No screening criteria, consent mode, expiry, recheck, or retention defaults
-- are introduced by this migration. Those values must be explicitly configured.

ALTER TABLE operator_action_grants
    DROP CONSTRAINT operator_action_grants_action_check;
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
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT operator_permission_events_action_check;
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
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage'
    ));

CREATE TABLE trust_credential_evidence (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    provider_id text NOT NULL,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 120),
    service_risk text NOT NULL CHECK (service_risk ~ '^[a-z][a-z0-9._-]{0,63}$'),
    check_id text NOT NULL CHECK (check_id ~ '^[a-z][a-z0-9._-]{0,63}$'),
    media_type text NOT NULL CHECK (media_type IN ('application/pdf','image/jpeg','image/png','text/plain')),
    size_bytes bigint NOT NULL CHECK (size_bytes > 0),
    retention_expires_at timestamptz,
    legal_hold boolean NOT NULL DEFAULT false,
    deletion_state text NOT NULL DEFAULT 'active'
        CHECK (deletion_state IN ('active','pending','deleted')),
    deletion_attempts integer NOT NULL DEFAULT 0 CHECK (deletion_attempts >= 0),
    deletion_claim_token text,
    deletion_claimed_until timestamptz,
    deletion_error_category text,
    deleted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, tenant_id),
    FOREIGN KEY (provider_id, tenant_id) REFERENCES provider_profiles(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (market_code, locale) REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT,
    CHECK (
        (deletion_state = 'pending' AND deletion_claim_token IS NOT NULL AND deletion_claimed_until IS NOT NULL)
        OR (deletion_state <> 'pending' AND deletion_claim_token IS NULL AND deletion_claimed_until IS NULL)
    ),
    CHECK ((deletion_state = 'deleted') = (deleted_at IS NOT NULL))
);

CREATE INDEX trust_credential_evidence_retention_idx
    ON trust_credential_evidence (retention_expires_at, deletion_claimed_until, id)
    WHERE retention_expires_at IS NOT NULL AND legal_hold = false AND deletion_state <> 'deleted';

CREATE TABLE trust_credential_reviews (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    provider_id text NOT NULL,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 120),
    service_risk text NOT NULL CHECK (service_risk ~ '^[a-z][a-z0-9._-]{0,63}$'),
    check_id text NOT NULL CHECK (check_id ~ '^[a-z][a-z0-9._-]{0,63}$'),
    adapter_id text NOT NULL CHECK (adapter_id ~ '^[a-z][a-z0-9._-]{0,63}$'),
    status text NOT NULL CHECK (status IN ('verified','review_required','failed','revoked','recheck_due','expired')),
    provider_outcome text NOT NULL CHECK (provider_outcome IN ('clear','adverse','failed')),
    evidence_id text NOT NULL,
    provider_reference text NOT NULL CHECK (length(btrim(provider_reference)) BETWEEN 1 AND 512),
    consent_id text REFERENCES consent_grants(id) ON DELETE RESTRICT,
    consent_policy_version text,
    consent_document_sha256 text CHECK (consent_document_sha256 IS NULL OR consent_document_sha256 ~ '^[0-9a-f]{64}$'),
    consent_granted_at timestamptz,
    checked_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    review_due_at timestamptz NOT NULL,
    reviewer_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    decision_reason text NOT NULL DEFAULT '',
    idempotency_key text NOT NULL CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    request_sha256 text NOT NULL CHECK (request_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, tenant_id),
    FOREIGN KEY (provider_id, tenant_id) REFERENCES provider_profiles(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (market_code, locale) REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT,
    FOREIGN KEY (evidence_id, tenant_id) REFERENCES trust_credential_evidence(id, tenant_id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, subject_identity_id, idempotency_key),
    CHECK (expires_at > checked_at),
    CHECK (review_due_at > checked_at AND review_due_at <= expires_at),
    CHECK (
        (consent_id IS NULL AND consent_policy_version IS NULL AND consent_document_sha256 IS NULL AND consent_granted_at IS NULL)
        OR
        (consent_id IS NOT NULL AND consent_policy_version IS NOT NULL AND consent_document_sha256 IS NOT NULL AND consent_granted_at IS NOT NULL)
    ),
    CHECK (
        status NOT IN ('verified','review_required','failed','revoked','recheck_due','expired')
        OR provider_outcome IN ('clear','adverse','failed')
    )
);

CREATE INDEX trust_credential_reviews_subject_idx
    ON trust_credential_reviews
       (tenant_id, subject_identity_id, market_code, locale, service_risk, check_id, checked_at DESC, created_at DESC);

CREATE INDEX trust_credential_reviews_provider_idx
    ON trust_credential_reviews
       (tenant_id, provider_id, market_code, locale, service_risk, check_id, checked_at DESC, created_at DESC);

CREATE TABLE trust_credential_events (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    credential_id text NOT NULL,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    action text NOT NULL CHECK (action IN ('provider_result','approve','reject','revoke','recheck_due','expired')),
    actor_kind text NOT NULL CHECK (actor_kind IN ('provider_adapter','operator','system')),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL DEFAULT '',
    from_status text CHECK (from_status IS NULL OR from_status IN ('verified','review_required','failed','revoked','recheck_due','expired')),
    to_status text NOT NULL CHECK (to_status IN ('verified','review_required','failed','revoked','recheck_due','expired')),
    evidence_id text NOT NULL,
    provider_reference text,
    consent_id text REFERENCES consent_grants(id) ON DELETE RESTRICT,
    consent_policy_version text,
    created_at timestamptz NOT NULL,
    FOREIGN KEY (credential_id, tenant_id) REFERENCES trust_credential_reviews(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (evidence_id, tenant_id) REFERENCES trust_credential_evidence(id, tenant_id) ON DELETE RESTRICT,
    CHECK (
        (action = 'provider_result' AND from_status IS NULL AND actor_kind = 'provider_adapter' AND actor_identity_id IS NULL)
        OR
        (action IN ('approve','reject','revoke') AND from_status IS NOT NULL AND actor_kind = 'operator' AND actor_identity_id IS NOT NULL AND length(btrim(reason)) > 0)
        OR
        (action IN ('recheck_due','expired') AND from_status IS NOT NULL AND actor_kind = 'system' AND actor_identity_id IS NULL)
    ),
    CHECK (
        (consent_id IS NULL AND consent_policy_version IS NULL)
        OR (consent_id IS NOT NULL AND consent_policy_version IS NOT NULL)
    )
);

CREATE INDEX trust_credential_events_history_idx
    ON trust_credential_events (tenant_id, credential_id, created_at, id);

CREATE TABLE trust_credential_evidence_access_events (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    evidence_id text NOT NULL,
    credential_id text,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    actor_kind text NOT NULL CHECK (actor_kind IN ('operator','system')),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('read','retention_updated','legal_hold_set','legal_hold_released','deletion_claimed','deleted','deletion_failed','reconciled','key_reencryption_started','key_reencrypted')),
    outcome text NOT NULL CHECK (outcome IN ('success','denied','not_found','storage_missing','failed')),
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (evidence_id, tenant_id) REFERENCES trust_credential_evidence(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (credential_id, tenant_id) REFERENCES trust_credential_reviews(id, tenant_id) ON DELETE RESTRICT,
    CHECK (
        (actor_kind = 'operator' AND actor_identity_id IS NOT NULL)
        OR (actor_kind = 'system' AND actor_identity_id IS NULL)
    )
);

CREATE INDEX trust_credential_evidence_access_history_idx
    ON trust_credential_evidence_access_events (tenant_id, evidence_id, created_at, id);

CREATE FUNCTION reject_trust_credential_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'trust credential audit history is append-only';
END $$;

CREATE TRIGGER trust_credential_events_immutable
    BEFORE UPDATE OR DELETE ON trust_credential_events
    FOR EACH ROW EXECUTE FUNCTION reject_trust_credential_audit_mutation();

CREATE TRIGGER trust_credential_events_no_truncate
    BEFORE TRUNCATE ON trust_credential_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_credential_audit_mutation();

CREATE TRIGGER trust_credential_evidence_access_events_immutable
    BEFORE UPDATE OR DELETE ON trust_credential_evidence_access_events
    FOR EACH ROW EXECUTE FUNCTION reject_trust_credential_audit_mutation();

CREATE TRIGGER trust_credential_evidence_access_events_no_truncate
    BEFORE TRUNCATE ON trust_credential_evidence_access_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_trust_credential_audit_mutation();

CREATE FUNCTION require_trust_credential_event_for_state_change()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status IS DISTINCT FROM OLD.status
       OR NEW.reviewer_identity_id IS DISTINCT FROM OLD.reviewer_identity_id
       OR NEW.decision_reason IS DISTINCT FROM OLD.decision_reason THEN
        IF NOT EXISTS (
            SELECT 1
            FROM trust_credential_events e
            WHERE e.credential_id = OLD.id
              AND e.tenant_id = OLD.tenant_id
              AND e.from_status IS NOT DISTINCT FROM OLD.status
              AND e.to_status = NEW.status
              AND e.created_at = NEW.updated_at
        ) THEN
            RAISE EXCEPTION 'trust credential state change requires an append-only event';
        END IF;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER trust_credential_state_change_requires_event
    BEFORE UPDATE ON trust_credential_reviews
    FOR EACH ROW EXECUTE FUNCTION require_trust_credential_event_for_state_change();

CREATE FUNCTION prevent_trust_credential_identity_reassignment()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.subject_identity_id IS DISTINCT FROM OLD.subject_identity_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.locale IS DISTINCT FROM OLD.locale
       OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
       OR NEW.service_risk IS DISTINCT FROM OLD.service_risk
       OR NEW.check_id IS DISTINCT FROM OLD.check_id
       OR NEW.adapter_id IS DISTINCT FROM OLD.adapter_id
       OR NEW.provider_outcome IS DISTINCT FROM OLD.provider_outcome
       OR NEW.evidence_id IS DISTINCT FROM OLD.evidence_id
       OR NEW.provider_reference IS DISTINCT FROM OLD.provider_reference
       OR NEW.consent_id IS DISTINCT FROM OLD.consent_id
       OR NEW.consent_policy_version IS DISTINCT FROM OLD.consent_policy_version
       OR NEW.consent_document_sha256 IS DISTINCT FROM OLD.consent_document_sha256
       OR NEW.consent_granted_at IS DISTINCT FROM OLD.consent_granted_at
       OR NEW.checked_at IS DISTINCT FROM OLD.checked_at
       OR NEW.expires_at IS DISTINCT FROM OLD.expires_at
       OR NEW.review_due_at IS DISTINCT FROM OLD.review_due_at
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.request_sha256 IS DISTINCT FROM OLD.request_sha256
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'trust credential identity and provider evidence are immutable';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER trust_credential_identity_immutable
    BEFORE UPDATE ON trust_credential_reviews
    FOR EACH ROW EXECUTE FUNCTION prevent_trust_credential_identity_reassignment();

CREATE FUNCTION prevent_trust_credential_evidence_identity_reassignment()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.subject_identity_id IS DISTINCT FROM OLD.subject_identity_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.locale IS DISTINCT FROM OLD.locale
       OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
       OR NEW.service_risk IS DISTINCT FROM OLD.service_risk
       OR NEW.check_id IS DISTINCT FROM OLD.check_id
       OR NEW.media_type IS DISTINCT FROM OLD.media_type
       OR NEW.size_bytes IS DISTINCT FROM OLD.size_bytes
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'trust credential evidence identity is immutable';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER trust_credential_evidence_identity_immutable
    BEFORE UPDATE ON trust_credential_evidence
    FOR EACH ROW EXECUTE FUNCTION prevent_trust_credential_evidence_identity_reassignment();

CREATE FUNCTION validate_trust_credential_subject_and_consent()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    expected_tenant text;
    expected_identity text;
    consent_tenant text;
BEGIN
    SELECT tenant_id, identity_id INTO expected_tenant, expected_identity
    FROM provider_profiles WHERE id = NEW.provider_id;
    IF expected_tenant IS NULL
       OR expected_tenant IS DISTINCT FROM NEW.tenant_id
       OR expected_identity IS DISTINCT FROM NEW.subject_identity_id THEN
        RAISE EXCEPTION 'trust credential subject must match its tenant-owned provider profile';
    END IF;
    IF TG_TABLE_NAME = 'trust_credential_reviews' AND NEW.consent_id IS NOT NULL THEN
        SELECT tenant_id INTO consent_tenant FROM consent_grants WHERE id = NEW.consent_id;
        IF consent_tenant IS NULL OR consent_tenant IS DISTINCT FROM NEW.tenant_id THEN
            RAISE EXCEPTION 'trust credential consent must belong to the same tenant';
        END IF;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER trust_credential_evidence_subject_scope
    BEFORE INSERT ON trust_credential_evidence
    FOR EACH ROW EXECUTE FUNCTION validate_trust_credential_subject_and_consent();

CREATE TRIGGER trust_credential_review_subject_scope
    BEFORE INSERT ON trust_credential_reviews
    FOR EACH ROW EXECUTE FUNCTION validate_trust_credential_subject_and_consent();

CREATE FUNCTION validate_trust_credential_event_consent_tenant()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    consent_tenant text;
BEGIN
    IF NEW.consent_id IS NOT NULL THEN
        SELECT tenant_id INTO consent_tenant FROM consent_grants WHERE id = NEW.consent_id;
        IF consent_tenant IS NULL OR consent_tenant IS DISTINCT FROM NEW.tenant_id THEN
            RAISE EXCEPTION 'trust credential event consent must belong to the same tenant';
        END IF;
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER trust_credential_event_consent_scope
    BEFORE INSERT ON trust_credential_events
    FOR EACH ROW EXECUTE FUNCTION validate_trust_credential_event_consent_tenant();
