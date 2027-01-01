-- MSG-004 policy-bound cleanup run evidence. No message content or identifiers are stored.
CREATE TABLE IF NOT EXISTS order_chat_retention_cleanup_runs (
    run_id text PRIMARY KEY CHECK (run_id ~ '^[0-9a-f]{32}$'),
    policy_versions text[] NOT NULL
        CHECK (cardinality(policy_versions) BETWEEN 1 AND 20)
        CHECK (array_position(policy_versions, '') IS NULL)
        CHECK (array_position(policy_versions, NULL::text) IS NULL),
    batch_limit integer NOT NULL CHECK (batch_limit BETWEEN 1 AND 500),
    dry_run boolean NOT NULL,
    eligible_count integer NOT NULL CHECK (eligible_count BETWEEN 0 AND batch_limit),
    deleted_count integer NOT NULL CHECK (deleted_count BETWEEN 0 AND batch_limit),
    has_more boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (deleted_count <= eligible_count),
    CHECK (NOT dry_run OR deleted_count = 0)
);

CREATE INDEX IF NOT EXISTS order_chat_retention_cleanup_runs_created_idx
    ON order_chat_retention_cleanup_runs (created_at DESC, run_id);

CREATE OR REPLACE FUNCTION reject_order_chat_retention_cleanup_run_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order chat retention cleanup run evidence is append-only';
END;
$$;

DROP TRIGGER IF EXISTS order_chat_retention_cleanup_runs_immutable ON order_chat_retention_cleanup_runs;
CREATE TRIGGER order_chat_retention_cleanup_runs_immutable
    BEFORE UPDATE OR DELETE ON order_chat_retention_cleanup_runs
    FOR EACH ROW EXECUTE FUNCTION reject_order_chat_retention_cleanup_run_mutation();

DROP TRIGGER IF EXISTS order_chat_retention_cleanup_runs_no_truncate ON order_chat_retention_cleanup_runs;
CREATE TRIGGER order_chat_retention_cleanup_runs_no_truncate
    BEFORE TRUNCATE ON order_chat_retention_cleanup_runs
    FOR EACH STATEMENT EXECUTE FUNCTION reject_order_chat_retention_cleanup_run_mutation();

COMMENT ON TABLE order_chat_retention_cleanup_runs IS
    'Append-only metadata-only evidence for bounded order-chat retention cleanup runs; no message IDs, bodies or contact values are stored.';
