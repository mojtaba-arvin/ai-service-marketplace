-- One-time deployment-only recovery of the first operator permission manager.
-- The original one-time bootstrap marker and permission events remain untouched.
DO $$
DECLARE constraint_name text;
BEGIN
    FOR constraint_name IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'operator_action_grants'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%granted_by_kind%'
    LOOP
        EXECUTE format('ALTER TABLE operator_action_grants DROP CONSTRAINT %I', constraint_name);
    END LOOP;
END $$;

ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_recovery_provenance_check CHECK (
        (granted_by_kind = 'system_bootstrap' AND granted_by_identity_id IS NULL)
        OR (granted_by_kind = 'operator' AND granted_by_identity_id IS NOT NULL)
        OR (granted_by_kind = 'deployment_recovery' AND granted_by_identity_id IS NULL)
    );

CREATE TABLE IF NOT EXISTS operator_permission_recovery_events (
    id text PRIMARY KEY,
    recovery_id text NOT NULL UNIQUE CHECK (length(btrim(recovery_id)) BETWEEN 1 AND 200),
    nonce_sha256 char(64) NOT NULL UNIQUE CHECK (nonce_sha256 ~ '^[0-9a-f]{64}$'),
    tenant_id text NOT NULL REFERENCES operator_permission_bootstraps(tenant_id) ON DELETE RESTRICT,
    target_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    approver_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action = 'operator:permissions:manage'),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    public_key_fingerprint char(64) NOT NULL CHECK (public_key_fingerprint ~ '^[0-9a-f]{64}$'),
    manifest_sha256 char(64) NOT NULL CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (target_identity_id <> approver_identity_id)
);
CREATE INDEX IF NOT EXISTS operator_permission_recovery_events_tenant_created_idx
    ON operator_permission_recovery_events(tenant_id, created_at DESC, id);

CREATE OR REPLACE FUNCTION reject_operator_permission_recovery_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'operator permission recovery events are append-only';
END $$;
DROP TRIGGER IF EXISTS operator_permission_recovery_events_immutable
    ON operator_permission_recovery_events;
CREATE TRIGGER operator_permission_recovery_events_immutable
BEFORE UPDATE OR DELETE ON operator_permission_recovery_events
FOR EACH ROW EXECUTE FUNCTION reject_operator_permission_recovery_event_mutation();
DROP TRIGGER IF EXISTS operator_permission_recovery_events_no_truncate
    ON operator_permission_recovery_events;
CREATE TRIGGER operator_permission_recovery_events_no_truncate
BEFORE TRUNCATE ON operator_permission_recovery_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_operator_permission_recovery_event_mutation();
