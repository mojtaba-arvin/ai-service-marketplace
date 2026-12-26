-- Durable, subject-scoped privacy orchestration and provider-proof provenance.
-- No retention duration, legal basis, verifier, factor or policy default is introduced.
CREATE TABLE IF NOT EXISTS identity_privacy_requests (
    id text PRIMARY KEY,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    request_type text NOT NULL CHECK (request_type IN ('export','deletion')),
    inventory_version text NOT NULL CHECK (length(btrim(inventory_version)) BETWEEN 1 AND 80),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','processing','blocked','partial','completed','failed')),
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash)=32),
    request_fingerprint bytea NOT NULL CHECK (octet_length(request_fingerprint)=32),
    result_sha256 bytea CHECK (result_sha256 IS NULL OR octet_length(result_sha256)=32),
    failure_reason_category text CHECK (failure_reason_category IS NULL OR length(failure_reason_category)<=80),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    CHECK (actor_identity_id=subject_identity_id),
    UNIQUE(subject_identity_id,request_type,idempotency_key_hash)
);
CREATE INDEX IF NOT EXISTS identity_privacy_requests_subject_created_idx
    ON identity_privacy_requests(subject_identity_id,created_at DESC,id);

CREATE TABLE IF NOT EXISTS identity_privacy_request_classes (
    request_id text NOT NULL REFERENCES identity_privacy_requests(id) ON DELETE RESTRICT,
    data_class text NOT NULL CHECK (length(btrim(data_class)) BETWEEN 1 AND 80),
    disposition text NOT NULL CHECK (disposition IN ('export','delete','anonymize','retain')),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','completed','retained','blocked','failed')),
    record_count integer CHECK (record_count IS NULL OR record_count>=0),
    content_sha256 bytea CHECK (content_sha256 IS NULL OR octet_length(content_sha256)=32),
    reason_category text CHECK (reason_category IS NULL OR length(reason_category)<=80),
    legal_basis_ref text CHECK (legal_basis_ref IS NULL OR length(btrim(legal_basis_ref)) BETWEEN 1 AND 120),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(request_id,data_class)
);

CREATE TABLE IF NOT EXISTS identity_privacy_export_artifacts (
    request_id text PRIMARY KEY REFERENCES identity_privacy_requests(id) ON DELETE RESTRICT,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    storage_ref text NOT NULL UNIQUE CHECK (length(btrim(storage_ref)) BETWEEN 1 AND 200),
    encryption_key_ref text NOT NULL CHECK (length(btrim(encryption_key_ref)) BETWEEN 1 AND 120),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256)=32),
    size_bytes bigint NOT NULL CHECK (size_bytes>0),
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    retrieved_at timestamptz
);
CREATE INDEX IF NOT EXISTS identity_privacy_export_expiry_idx
    ON identity_privacy_export_artifacts(expires_at);

CREATE TABLE IF NOT EXISTS auth_device_trust (
    device_id text PRIMARY KEY REFERENCES auth_devices(id) ON DELETE RESTRICT,
    identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    provider_id text NOT NULL CHECK (length(btrim(provider_id)) BETWEEN 1 AND 80),
    proof_type text NOT NULL CHECK (length(btrim(proof_type)) BETWEEN 1 AND 80),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    evidence_ref text NOT NULL CHECK (length(btrim(evidence_ref)) BETWEEN 1 AND 200),
    verified_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    CHECK (expires_at>verified_at)
);
CREATE INDEX IF NOT EXISTS auth_device_trust_active_idx
    ON auth_device_trust(identity_id,expires_at) WHERE revoked_at IS NULL;

CREATE TABLE IF NOT EXISTS auth_device_proof_uses (
    nonce_sha256 bytea PRIMARY KEY CHECK (octet_length(nonce_sha256)=32),
    identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    session_id text NOT NULL REFERENCES auth_sessions(id) ON DELETE RESTRICT,
    device_id text NOT NULL REFERENCES auth_devices(id) ON DELETE RESTRICT,
    purpose text NOT NULL CHECK (purpose IN ('device_trust','step_up')),
    action text NOT NULL CHECK (length(btrim(action)) BETWEEN 1 AND 120),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    provider_id text NOT NULL CHECK (length(btrim(provider_id)) BETWEEN 1 AND 80),
    proof_type text NOT NULL CHECK (length(btrim(proof_type)) BETWEEN 1 AND 80),
    verified_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    evidence_ref text NOT NULL CHECK (length(btrim(evidence_ref)) BETWEEN 1 AND 200),
    CHECK (expires_at>verified_at)
);
CREATE INDEX IF NOT EXISTS auth_device_proof_uses_context_idx
    ON auth_device_proof_uses(identity_id,session_id,device_id,action);

CREATE OR REPLACE FUNCTION revoke_auth_device_trust_on_device_revoke()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL THEN
        UPDATE auth_device_trust SET revoked_at=COALESCE(revoked_at,NEW.revoked_at)
        WHERE device_id=NEW.id;
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS auth_device_trust_revoke ON auth_devices;
CREATE TRIGGER auth_device_trust_revoke
AFTER UPDATE OF revoked_at ON auth_devices
FOR EACH ROW EXECUTE FUNCTION revoke_auth_device_trust_on_device_revoke();


-- Append-only metadata audit; never store exported payloads, raw errors or secrets.
CREATE TABLE IF NOT EXISTS identity_privacy_request_events (
    id bigserial PRIMARY KEY,
    request_id text NOT NULL REFERENCES identity_privacy_requests(id) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type IN ('request_created','class_outcome','export_artifact_created','export_artifact_retrieved')),
    request_state text NOT NULL CHECK (request_state IN ('pending','processing','blocked','partial','completed','failed')),
    data_class text CHECK (data_class IS NULL OR length(data_class)<=80),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    reason_category text CHECK (reason_category IS NULL OR length(reason_category)<=80),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS identity_privacy_request_events_request_idx
    ON identity_privacy_request_events(request_id,created_at,id);

CREATE OR REPLACE FUNCTION prevent_identity_privacy_request_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'identity privacy request events are append-only';
END $$;
DROP TRIGGER IF EXISTS identity_privacy_request_events_immutable ON identity_privacy_request_events;
CREATE TRIGGER identity_privacy_request_events_immutable
BEFORE UPDATE OR DELETE ON identity_privacy_request_events
FOR EACH ROW EXECUTE FUNCTION prevent_identity_privacy_request_event_mutation();
