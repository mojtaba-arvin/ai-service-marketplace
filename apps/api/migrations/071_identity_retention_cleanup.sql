-- Issue #662: bounded, resumable identity-retention execution state.
-- This migration creates claim/lease and append-only outcome records only.
-- It does not choose retention policy or delete identity/session data.

CREATE TABLE IF NOT EXISTS identity_retention_cleanup_claims (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    record_class text NOT NULL CHECK (record_class IN ('otp_challenge', 'auth_session')),
    record_ref text NOT NULL CHECK (length(btrim(record_ref)) BETWEEN 1 AND 160),
    policy_id text NOT NULL CHECK (length(btrim(policy_id)) BETWEEN 1 AND 80),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    claim_token text NOT NULL CHECK (claim_token ~ '^[0-9a-f]{32}$'),
    state text NOT NULL DEFAULT 'claimed'
        CHECK (state IN ('claimed', 'deleted', 'skipped', 'failed')),
    attempt_count integer NOT NULL DEFAULT 1 CHECK (attempt_count > 0),
    lease_expires_at timestamptz NOT NULL,
    available_at timestamptz NOT NULL DEFAULT now(),
    last_reason text NOT NULL DEFAULT 'claimed'
        CHECK (last_reason IN (
            'claimed', 'eligible', 'policy_missing_for_record_class',
            'policy_not_effective', 'record_predates_policy',
            'terminal_state_required', 'terminal_time_missing',
            'terminal_time_in_future', 'replay_window_unknown',
            'replay_window_open', 'active_session_reference',
            'protected_reference', 'retention_not_elapsed',
            'claim_lease_expired', 'database_conflict', 'retryable_failure'
        )),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    UNIQUE (record_class, record_ref),
    UNIQUE (claim_token),
    CHECK (
        (state = 'claimed' AND completed_at IS NULL)
        OR (state IN ('deleted', 'skipped', 'failed') AND completed_at IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS identity_retention_cleanup_claims_ready_idx
    ON identity_retention_cleanup_claims (available_at, lease_expires_at, created_at)
    WHERE state IN ('claimed', 'failed', 'skipped');

CREATE INDEX IF NOT EXISTS identity_retention_cleanup_claims_policy_idx
    ON identity_retention_cleanup_claims (policy_id, policy_version, record_class, state);

CREATE TABLE IF NOT EXISTS identity_retention_cleanup_audit (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{32}$'),
    record_class text NOT NULL CHECK (record_class IN ('otp_challenge', 'auth_session')),
    record_digest char(64) NOT NULL CHECK (record_digest ~ '^[0-9a-f]{64}$'),
    policy_id text NOT NULL CHECK (length(btrim(policy_id)) BETWEEN 1 AND 80),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 80),
    outcome text NOT NULL CHECK (outcome IN ('deleted', 'skipped', 'retryable_failure', 'failed')),
    reason_code text NOT NULL CHECK (reason_code IN (
        'eligible', 'policy_missing_for_record_class',
        'policy_not_effective', 'record_predates_policy',
        'terminal_state_required', 'terminal_time_missing',
        'terminal_time_in_future', 'replay_window_unknown',
        'replay_window_open', 'active_session_reference',
        'protected_reference', 'retention_not_elapsed',
        'claim_lease_expired', 'database_conflict', 'retryable_failure'
    )),
    claim_token text NOT NULL CHECK (claim_token ~ '^[0-9a-f]{32}$'),
    attempt_number integer NOT NULL CHECK (attempt_number > 0),
    worker_version text NOT NULL CHECK (length(btrim(worker_version)) BETWEEN 1 AND 80),
    occurred_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (claim_token, attempt_number, outcome)
);

CREATE OR REPLACE FUNCTION guard_identity_retention_cleanup_audit()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'identity retention cleanup audit is append-only';
END;
$$;

DROP TRIGGER IF EXISTS identity_retention_cleanup_audit_no_mutation
    ON identity_retention_cleanup_audit;
CREATE TRIGGER identity_retention_cleanup_audit_no_mutation
BEFORE UPDATE OR DELETE ON identity_retention_cleanup_audit
FOR EACH ROW EXECUTE FUNCTION guard_identity_retention_cleanup_audit();

DROP TRIGGER IF EXISTS identity_retention_cleanup_audit_no_truncate
    ON identity_retention_cleanup_audit;
CREATE TRIGGER identity_retention_cleanup_audit_no_truncate
BEFORE TRUNCATE ON identity_retention_cleanup_audit
FOR EACH STATEMENT EXECUTE FUNCTION guard_identity_retention_cleanup_audit();
