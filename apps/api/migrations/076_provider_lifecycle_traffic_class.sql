-- Issue #947: explicit platform-owned traffic classification for provider supply events.
-- Existing markets remain unclassified (NULL) and provider analytics events fail closed
-- until a platform operator explicitly configures a class.

ALTER TABLE markets
    ADD COLUMN IF NOT EXISTS traffic_class text;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'markets_traffic_class_check'
          AND conrelid = 'markets'::regclass
    ) THEN
        ALTER TABLE markets
            ADD CONSTRAINT markets_traffic_class_check
            CHECK (traffic_class IS NULL OR traffic_class IN ('production','demo','test'));
    END IF;
END;
$$;

CREATE TABLE IF NOT EXISTS market_traffic_class_audit (
    id text PRIMARY KEY,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    previous_traffic_class text,
    new_traffic_class text NOT NULL CHECK (new_traffic_class IN ('production','demo','test')),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (previous_traffic_class IS NULL OR previous_traffic_class IN ('production','demo','test'))
);

CREATE INDEX IF NOT EXISTS market_traffic_class_audit_market_created_idx
    ON market_traffic_class_audit (market_code, created_at, id);

CREATE OR REPLACE FUNCTION prevent_market_traffic_class_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'market traffic-class audit is append-only';
END;
$$;

DROP TRIGGER IF EXISTS market_traffic_class_audit_no_mutation ON market_traffic_class_audit;
CREATE TRIGGER market_traffic_class_audit_no_mutation
BEFORE UPDATE OR DELETE ON market_traffic_class_audit
FOR EACH ROW EXECUTE FUNCTION prevent_market_traffic_class_audit_mutation();

DROP TRIGGER IF EXISTS market_traffic_class_audit_no_truncate ON market_traffic_class_audit;
CREATE TRIGGER market_traffic_class_audit_no_truncate
BEFORE TRUNCATE ON market_traffic_class_audit
FOR EACH STATEMENT EXECUTE FUNCTION prevent_market_traffic_class_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON market_traffic_class_audit FROM PUBLIC;
