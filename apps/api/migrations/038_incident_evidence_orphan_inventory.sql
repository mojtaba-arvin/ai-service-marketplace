-- Inventory private storage without exposing paths or deleting unknown objects.
CREATE TABLE IF NOT EXISTS incident_evidence_orphans (
    storage_fingerprint text PRIMARY KEY CHECK (storage_fingerprint ~ '^[a-f0-9]{64}$'),
    status text NOT NULL CHECK (status IN ('pending_review','linked')),
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    observation_count integer NOT NULL DEFAULT 1 CHECK (observation_count > 0),
    linked_at timestamptz,
    CHECK ((status='pending_review' AND linked_at IS NULL) OR (status='linked' AND linked_at IS NOT NULL))
);
CREATE TABLE IF NOT EXISTS incident_evidence_orphan_events (
    id bigserial PRIMARY KEY,
    storage_fingerprint text NOT NULL REFERENCES incident_evidence_orphans(storage_fingerprint) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('orphan_detected','orphan_linked')),
    actor_identity_id text NOT NULL DEFAULT 'system:evidence-retention',
    reason_category text NOT NULL CHECK (reason_category='orphan_inventory'),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS incident_evidence_orphan_events_fingerprint_idx
    ON incident_evidence_orphan_events(storage_fingerprint,created_at,id);
CREATE OR REPLACE FUNCTION reject_incident_evidence_orphan_event_mutation()
RETURNS trigger LANGUAGE plpgsql
AS 'BEGIN RAISE EXCEPTION ''incident evidence orphan events are append-only''; END';
DROP TRIGGER IF EXISTS incident_evidence_orphan_events_immutable ON incident_evidence_orphan_events;
CREATE TRIGGER incident_evidence_orphan_events_immutable
BEFORE UPDATE OR DELETE ON incident_evidence_orphan_events
FOR EACH ROW EXECUTE FUNCTION reject_incident_evidence_orphan_event_mutation();
CREATE OR REPLACE FUNCTION guard_incident_evidence_orphan_inventory()
RETURNS trigger LANGUAGE plpgsql
AS 'BEGIN
 IF TG_OP = ''DELETE'' THEN RAISE EXCEPTION ''incident evidence orphan inventory is retained''; END IF;
 IF OLD.storage_fingerprint IS DISTINCT FROM NEW.storage_fingerprint OR OLD.first_seen_at IS DISTINCT FROM NEW.first_seen_at THEN
  RAISE EXCEPTION ''incident evidence orphan identity is immutable'';
 END IF;
 RETURN NEW;
END';
DROP TRIGGER IF EXISTS incident_evidence_orphans_guard ON incident_evidence_orphans;
CREATE TRIGGER incident_evidence_orphans_guard
BEFORE UPDATE OR DELETE ON incident_evidence_orphans
FOR EACH ROW EXECUTE FUNCTION guard_incident_evidence_orphan_inventory();
