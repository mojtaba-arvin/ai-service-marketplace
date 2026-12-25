-- Durable, tenant-scoped transactional notification preferences.
-- Marketing consent remains exclusively in consent_grants/consent_events.
-- Identity membership history is append-only; preference/audit rows never delete it.

CREATE TABLE notification_transactional_preferences (
    tenant_id text NOT NULL,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    market_id text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    locale text NOT NULL CHECK (locale ~ '^[a-z]{2,3}(-[A-Z]{2})?$'),
    enabled boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, subject_identity_id, market_id, locale),
    CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    CHECK (length(btrim(subject_identity_id)) BETWEEN 1 AND 120),
    CHECK (market_id ~ '^[A-Z]{2,8}$')
);

CREATE TABLE notification_transactional_preference_events (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    subject_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE CASCADE,
    market_id text NOT NULL,
    locale text NOT NULL,
    enabled boolean NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE CASCADE,
    actor_role text NOT NULL CHECK (actor_role IN ('customer', 'professional')),
    changed_at timestamptz NOT NULL DEFAULT now(),
    -- Identity erasure cascades through subject_identity_id; deleting a
    -- preference projection must never erase its audit history.
    CHECK (actor_identity_id = subject_identity_id)
);

CREATE INDEX notification_transactional_preference_events_scope_idx
    ON notification_transactional_preference_events
       (tenant_id, subject_identity_id, market_id, locale, changed_at DESC, id);

CREATE FUNCTION guard_notification_preference_events_immutable()
RETURNS trigger LANGUAGE plpgsql AS $function$
BEGIN
    RAISE EXCEPTION 'notification preference events are append-only';
END;
$function$;

-- Direct update/delete/truncate is prohibited. Identity deletion remains
-- governed by the existing immutable membership-history lifecycle.
CREATE TRIGGER notification_preference_events_no_update_delete
    BEFORE UPDATE OR DELETE ON notification_transactional_preference_events
    FOR EACH ROW
    EXECUTE FUNCTION guard_notification_preference_events_immutable();

CREATE TRIGGER notification_preference_events_no_truncate
    BEFORE TRUNCATE ON notification_transactional_preference_events
    FOR EACH STATEMENT EXECUTE FUNCTION guard_notification_preference_events_immutable();
