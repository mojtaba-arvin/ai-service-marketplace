-- GROW-003: versioned localized service-region content and separated editorial authority.
-- Service visibility remains owned by Catalog; region eligibility is resolved through its public boundary.
ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review',
        'growth:content:author','growth:content:review','growth:content:publish'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review',
        'growth:content:author','growth:content:review','growth:content:publish'
    ));

CREATE TABLE IF NOT EXISTS growth_content_versions (
    id text PRIMARY KEY,
    menu_id text NOT NULL REFERENCES service_price_menus(id) ON DELETE RESTRICT,
    service_code text NOT NULL CHECK (length(btrim(service_code)) BETWEEN 1 AND 120),
    market_code text NOT NULL,
    region_code text NOT NULL CHECK (length(btrim(region_code)) BETWEEN 1 AND 120),
    locale text NOT NULL,
    version_no integer NOT NULL CHECK (version_no > 0),
    service_slug text NOT NULL CHECK (service_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 160),
    description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 320),
    body_markdown text NOT NULL CHECK (length(btrim(body_markdown)) BETWEEN 200 AND 50000),
    structured_data jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(structured_data)='object'),
    provenance jsonb NOT NULL CHECK (jsonb_typeof(provenance)='object'),
    status text NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft','submitted','approved','rejected','scheduled','published','unpublished','retired','cancelled')),
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    reviewed_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewed_at timestamptz,
    review_reason text NOT NULL DEFAULT '',
    published_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    published_at timestamptz,
    scheduled_for timestamptz,
    scheduled_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    unpublished_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    unpublished_at timestamptz,
    UNIQUE(menu_id,market_code,region_code,locale,version_no),
    UNIQUE(market_code,region_code,locale,service_slug,region_slug,version_no),
    FOREIGN KEY (market_code,locale) REFERENCES market_locales(market_code,locale) ON DELETE RESTRICT,
    CHECK (
        (status IN ('draft','submitted') AND reviewed_by IS NULL AND reviewed_at IS NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NULL AND scheduled_by IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status IN ('approved','rejected') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status='scheduled' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NOT NULL AND scheduled_by IS NOT NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status='published' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NOT NULL AND published_at IS NOT NULL AND scheduled_for IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status IN ('unpublished','retired') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NOT NULL AND published_at IS NOT NULL AND unpublished_by IS NOT NULL AND unpublished_at IS NOT NULL AND scheduled_for IS NULL)
        OR (status='cancelled' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NOT NULL AND scheduled_by IS NOT NULL AND unpublished_by IS NOT NULL AND unpublished_at IS NOT NULL)
    ),
    CHECK (reviewed_by IS NULL OR reviewed_by <> created_by),
    CHECK (published_by IS NULL OR (published_by <> created_by AND published_by <> reviewed_by))
);

CREATE UNIQUE INDEX IF NOT EXISTS growth_content_one_live_version
    ON growth_content_versions(menu_id,market_code,region_code,locale)
    WHERE status IN ('published','scheduled');
CREATE INDEX IF NOT EXISTS growth_content_public_lookup
    ON growth_content_versions(market_code,locale,service_code,region_code,slug)
    WHERE status='published';
CREATE INDEX IF NOT EXISTS growth_content_review_queue
    ON growth_content_versions(market_code,created_at,id)
    WHERE status='submitted';

CREATE TABLE IF NOT EXISTS growth_content_events (
    id bigserial PRIMARY KEY,
    content_version_id text NOT NULL REFERENCES growth_content_versions(id) ON DELETE RESTRICT,
    market_code text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created','submitted','approved','rejected','scheduled','published','unpublished','retired','cancelled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    after_state jsonb NOT NULL,
    transaction_id bigint NOT NULL DEFAULT txid_current(),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS growth_content_events_version_idx
    ON growth_content_events(content_version_id,created_at,id);

CREATE OR REPLACE FUNCTION reject_growth_content_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth content events are append-only';
END $$;
DROP TRIGGER IF EXISTS growth_content_events_immutable ON growth_content_events;
CREATE TRIGGER growth_content_events_immutable
BEFORE UPDATE OR DELETE ON growth_content_events
FOR EACH ROW EXECUTE FUNCTION reject_growth_content_event_mutation();

CREATE OR REPLACE FUNCTION guard_growth_content_version_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_action text;
    event_actor text;
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'growth content versions are immutable records';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.menu_id IS DISTINCT FROM NEW.menu_id
       OR OLD.service_code IS DISTINCT FROM NEW.service_code OR OLD.market_code IS DISTINCT FROM NEW.market_code
       OR OLD.region_code IS DISTINCT FROM NEW.region_code OR OLD.locale IS DISTINCT FROM NEW.locale
       OR OLD.version_no IS DISTINCT FROM NEW.version_no OR OLD.service_slug IS DISTINCT FROM NEW.service_slug OR OLD.region_slug IS DISTINCT FROM NEW.region_slug
       OR OLD.title IS DISTINCT FROM NEW.title OR OLD.description IS DISTINCT FROM NEW.description
       OR OLD.body_markdown IS DISTINCT FROM NEW.body_markdown OR OLD.structured_data IS DISTINCT FROM NEW.structured_data
       OR OLD.provenance IS DISTINCT FROM NEW.provenance OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'growth content version body and identity are immutable; create a new version';
    END IF;
    IF NOT (
        (OLD.status='draft' AND NEW.status='submitted')
        OR (OLD.status='submitted' AND NEW.status IN ('approved','rejected'))
        OR (OLD.status='approved' AND NEW.status IN ('scheduled','published'))
        OR (OLD.status='scheduled' AND NEW.status IN ('published','cancelled'))
        OR (OLD.status='published' AND NEW.status IN ('unpublished','retired'))
    ) THEN
        RAISE EXCEPTION 'invalid growth content lifecycle transition';
    END IF;
    SELECT action,actor_identity_id INTO event_action,event_actor
      FROM growth_content_events
     WHERE content_version_id=OLD.id
       AND transaction_id=txid_current()
       AND before_state->>'status'=OLD.status
       AND after_state->>'status'=NEW.status
     ORDER BY id DESC LIMIT 1;
    IF event_action IS NULL THEN
        RAISE EXCEPTION 'growth content transition requires matching same-transaction audit event';
    END IF;
    IF (NEW.status='submitted' AND (event_action <> 'submitted' OR event_actor <> NEW.created_by))
       OR (NEW.status='approved' AND (event_action <> 'approved' OR event_actor <> NEW.reviewed_by))
       OR (NEW.status='rejected' AND (event_action <> 'rejected' OR event_actor <> NEW.reviewed_by))
       OR (NEW.status='scheduled' AND (event_action <> 'scheduled' OR event_actor <> NEW.scheduled_by))
       OR (NEW.status='published' AND (event_action <> 'published' OR event_actor <> NEW.published_by))
       OR (NEW.status='unpublished' AND (event_action <> 'unpublished' OR event_actor <> NEW.unpublished_by))
       OR (NEW.status='retired' AND (event_action <> 'retired' OR event_actor <> NEW.unpublished_by))
       OR (NEW.status='cancelled' AND (event_action <> 'cancelled' OR event_actor <> NEW.unpublished_by)) THEN
        RAISE EXCEPTION 'growth content transition audit action does not match lifecycle transition';
    END IF;
    IF NEW.status='approved' AND (NEW.reviewed_by IS NULL OR NEW.reviewed_by=NEW.created_by) THEN
        RAISE EXCEPTION 'approval requires a distinct reviewer';
    END IF;
    IF NEW.status='rejected' AND (NEW.reviewed_by IS NULL OR NEW.reviewed_by=NEW.created_by OR length(btrim(NEW.review_reason))=0) THEN
        RAISE EXCEPTION 'rejection requires a distinct reviewer and reason';
    END IF;
    IF NEW.status IN ('scheduled','published','unpublished','retired')
       AND (NEW.published_by IS NULL OR NEW.published_by=NEW.created_by OR NEW.published_by=NEW.reviewed_by) THEN
        RAISE EXCEPTION 'publication requires a distinct publisher';
    END IF;
    IF NEW.status='scheduled' AND (NEW.scheduled_by IS NULL OR NEW.scheduled_by=NEW.created_by OR NEW.scheduled_by=NEW.reviewed_by) THEN
        RAISE EXCEPTION 'scheduling requires a distinct authorized publisher';
    END IF;
    IF NEW.status='cancelled' AND (NEW.unpublished_by IS NULL OR NEW.unpublished_at IS NULL) THEN
        RAISE EXCEPTION 'scheduled cancellation requires an authorized publisher and timestamp';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS growth_content_versions_guard ON growth_content_versions;
CREATE TRIGGER growth_content_versions_guard
BEFORE UPDATE OR DELETE ON growth_content_versions
FOR EACH ROW EXECUTE FUNCTION guard_growth_content_version_mutation();
),
    region_slug text NOT NULL CHECK (region_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 160),
    description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 320),
    body_markdown text NOT NULL CHECK (length(btrim(body_markdown)) BETWEEN 200 AND 50000),
    structured_data jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(structured_data)='object'),
    provenance jsonb NOT NULL CHECK (jsonb_typeof(provenance)='object'),
    status text NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft','submitted','approved','rejected','scheduled','published','unpublished','retired','cancelled')),
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    reviewed_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewed_at timestamptz,
    review_reason text NOT NULL DEFAULT '',
    published_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    published_at timestamptz,
    scheduled_for timestamptz,
    scheduled_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    unpublished_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    unpublished_at timestamptz,
    UNIQUE(menu_id,market_code,region_code,locale,version_no),
    UNIQUE(market_code,region_code,locale,slug,version_no),
    FOREIGN KEY (market_code,locale) REFERENCES market_locales(market_code,locale) ON DELETE RESTRICT,
    CHECK (
        (status IN ('draft','submitted') AND reviewed_by IS NULL AND reviewed_at IS NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NULL AND scheduled_by IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status IN ('approved','rejected') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status='scheduled' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NOT NULL AND scheduled_by IS NOT NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status='published' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NOT NULL AND published_at IS NOT NULL AND scheduled_for IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status IN ('unpublished','retired') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NOT NULL AND published_at IS NOT NULL AND unpublished_by IS NOT NULL AND unpublished_at IS NOT NULL AND scheduled_for IS NULL)
        OR (status='cancelled' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NOT NULL AND scheduled_by IS NOT NULL AND unpublished_by IS NOT NULL AND unpublished_at IS NOT NULL)
    ),
    CHECK (reviewed_by IS NULL OR reviewed_by <> created_by),
    CHECK (published_by IS NULL OR (published_by <> created_by AND published_by <> reviewed_by))
);

CREATE UNIQUE INDEX IF NOT EXISTS growth_content_one_live_version
    ON growth_content_versions(menu_id,market_code,region_code,locale)
    WHERE status IN ('published','scheduled');
CREATE INDEX IF NOT EXISTS growth_content_public_lookup
    ON growth_content_versions(market_code,locale,service_code,region_code,slug)
    WHERE status='published';
CREATE INDEX IF NOT EXISTS growth_content_review_queue
    ON growth_content_versions(market_code,created_at,id)
    WHERE status='submitted';

CREATE TABLE IF NOT EXISTS growth_content_events (
    id bigserial PRIMARY KEY,
    content_version_id text NOT NULL REFERENCES growth_content_versions(id) ON DELETE RESTRICT,
    market_code text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created','submitted','approved','rejected','scheduled','published','unpublished','retired','cancelled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    after_state jsonb NOT NULL,
    transaction_id bigint NOT NULL DEFAULT txid_current(),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS growth_content_events_version_idx
    ON growth_content_events(content_version_id,created_at,id);

CREATE OR REPLACE FUNCTION reject_growth_content_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth content events are append-only';
END $$;
DROP TRIGGER IF EXISTS growth_content_events_immutable ON growth_content_events;
CREATE TRIGGER growth_content_events_immutable
BEFORE UPDATE OR DELETE ON growth_content_events
FOR EACH ROW EXECUTE FUNCTION reject_growth_content_event_mutation();

CREATE OR REPLACE FUNCTION guard_growth_content_version_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_action text;
    event_actor text;
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'growth content versions are immutable records';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.menu_id IS DISTINCT FROM NEW.menu_id
       OR OLD.service_code IS DISTINCT FROM NEW.service_code OR OLD.market_code IS DISTINCT FROM NEW.market_code
       OR OLD.region_code IS DISTINCT FROM NEW.region_code OR OLD.locale IS DISTINCT FROM NEW.locale
       OR OLD.version_no IS DISTINCT FROM NEW.version_no OR OLD.slug IS DISTINCT FROM NEW.slug
       OR OLD.title IS DISTINCT FROM NEW.title OR OLD.description IS DISTINCT FROM NEW.description
       OR OLD.body_markdown IS DISTINCT FROM NEW.body_markdown OR OLD.structured_data IS DISTINCT FROM NEW.structured_data
       OR OLD.provenance IS DISTINCT FROM NEW.provenance OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'growth content version body and identity are immutable; create a new version';
    END IF;
    IF NOT (
        (OLD.status='draft' AND NEW.status='submitted')
        OR (OLD.status='submitted' AND NEW.status IN ('approved','rejected'))
        OR (OLD.status='approved' AND NEW.status IN ('scheduled','published'))
        OR (OLD.status='scheduled' AND NEW.status IN ('published','cancelled'))
        OR (OLD.status='published' AND NEW.status IN ('unpublished','retired'))
    ) THEN
        RAISE EXCEPTION 'invalid growth content lifecycle transition';
    END IF;
    SELECT action,actor_identity_id INTO event_action,event_actor
      FROM growth_content_events
     WHERE content_version_id=OLD.id
       AND transaction_id=txid_current()
       AND before_state->>'status'=OLD.status
       AND after_state->>'status'=NEW.status
     ORDER BY id DESC LIMIT 1;
    IF event_action IS NULL THEN
        RAISE EXCEPTION 'growth content transition requires matching same-transaction audit event';
    END IF;
    IF (NEW.status='submitted' AND (event_action <> 'submitted' OR event_actor <> NEW.created_by))
       OR (NEW.status='approved' AND (event_action <> 'approved' OR event_actor <> NEW.reviewed_by))
       OR (NEW.status='rejected' AND (event_action <> 'rejected' OR event_actor <> NEW.reviewed_by))
       OR (NEW.status='scheduled' AND (event_action <> 'scheduled' OR event_actor <> NEW.scheduled_by))
       OR (NEW.status='published' AND (event_action <> 'published' OR event_actor <> NEW.published_by))
       OR (NEW.status='unpublished' AND (event_action <> 'unpublished' OR event_actor <> NEW.unpublished_by))
       OR (NEW.status='retired' AND (event_action <> 'retired' OR event_actor <> NEW.unpublished_by))
       OR (NEW.status='cancelled' AND (event_action <> 'cancelled' OR event_actor <> NEW.unpublished_by)) THEN
        RAISE EXCEPTION 'growth content transition audit action does not match lifecycle transition';
    END IF;
    IF NEW.status='approved' AND (NEW.reviewed_by IS NULL OR NEW.reviewed_by=NEW.created_by) THEN
        RAISE EXCEPTION 'approval requires a distinct reviewer';
    END IF;
    IF NEW.status='rejected' AND (NEW.reviewed_by IS NULL OR NEW.reviewed_by=NEW.created_by OR length(btrim(NEW.review_reason))=0) THEN
        RAISE EXCEPTION 'rejection requires a distinct reviewer and reason';
    END IF;
    IF NEW.status IN ('scheduled','published','unpublished','retired')
       AND (NEW.published_by IS NULL OR NEW.published_by=NEW.created_by OR NEW.published_by=NEW.reviewed_by) THEN
        RAISE EXCEPTION 'publication requires a distinct publisher';
    END IF;
    IF NEW.status='scheduled' AND (NEW.scheduled_by IS NULL OR NEW.scheduled_by=NEW.created_by OR NEW.scheduled_by=NEW.reviewed_by) THEN
        RAISE EXCEPTION 'scheduling requires a distinct authorized publisher';
    END IF;
    IF NEW.status='cancelled' AND (NEW.unpublished_by IS NULL OR NEW.unpublished_at IS NULL) THEN
        RAISE EXCEPTION 'scheduled cancellation requires an authorized publisher and timestamp';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS growth_content_versions_guard ON growth_content_versions;
CREATE TRIGGER growth_content_versions_guard
BEFORE UPDATE OR DELETE ON growth_content_versions
FOR EACH ROW EXECUTE FUNCTION guard_growth_content_version_mutation();
),
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 160),
    description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 320),
    body_markdown text NOT NULL CHECK (length(btrim(body_markdown)) BETWEEN 200 AND 50000),
    structured_data jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(structured_data)='object'),
    provenance jsonb NOT NULL CHECK (jsonb_typeof(provenance)='object'),
    status text NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft','submitted','approved','rejected','scheduled','published','unpublished','retired','cancelled')),
    created_by text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    reviewed_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewed_at timestamptz,
    review_reason text NOT NULL DEFAULT '',
    published_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    published_at timestamptz,
    scheduled_for timestamptz,
    scheduled_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    unpublished_by text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    unpublished_at timestamptz,
    UNIQUE(menu_id,market_code,region_code,locale,version_no),
    UNIQUE(market_code,region_code,locale,slug,version_no),
    FOREIGN KEY (market_code,locale) REFERENCES market_locales(market_code,locale) ON DELETE RESTRICT,
    CHECK (
        (status IN ('draft','submitted') AND reviewed_by IS NULL AND reviewed_at IS NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NULL AND scheduled_by IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status IN ('approved','rejected') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status='scheduled' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NOT NULL AND scheduled_by IS NOT NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status='published' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NOT NULL AND published_at IS NOT NULL AND scheduled_for IS NULL AND unpublished_by IS NULL AND unpublished_at IS NULL)
        OR (status IN ('unpublished','retired') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NOT NULL AND published_at IS NOT NULL AND unpublished_by IS NOT NULL AND unpublished_at IS NOT NULL AND scheduled_for IS NULL)
        OR (status='cancelled' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND published_by IS NULL AND published_at IS NULL AND scheduled_for IS NOT NULL AND scheduled_by IS NOT NULL AND unpublished_by IS NOT NULL AND unpublished_at IS NOT NULL)
    ),
    CHECK (reviewed_by IS NULL OR reviewed_by <> created_by),
    CHECK (published_by IS NULL OR (published_by <> created_by AND published_by <> reviewed_by))
);

CREATE UNIQUE INDEX IF NOT EXISTS growth_content_one_live_version
    ON growth_content_versions(menu_id,market_code,region_code,locale)
    WHERE status IN ('published','scheduled');
CREATE INDEX IF NOT EXISTS growth_content_public_lookup
    ON growth_content_versions(market_code,locale,service_code,region_code,slug)
    WHERE status='published';
CREATE INDEX IF NOT EXISTS growth_content_review_queue
    ON growth_content_versions(market_code,created_at,id)
    WHERE status='submitted';

CREATE TABLE IF NOT EXISTS growth_content_events (
    id bigserial PRIMARY KEY,
    content_version_id text NOT NULL REFERENCES growth_content_versions(id) ON DELETE RESTRICT,
    market_code text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created','submitted','approved','rejected','scheduled','published','unpublished','retired','cancelled')),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    after_state jsonb NOT NULL,
    transaction_id bigint NOT NULL DEFAULT txid_current(),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS growth_content_events_version_idx
    ON growth_content_events(content_version_id,created_at,id);

CREATE OR REPLACE FUNCTION reject_growth_content_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth content events are append-only';
END $$;
DROP TRIGGER IF EXISTS growth_content_events_immutable ON growth_content_events;
CREATE TRIGGER growth_content_events_immutable
BEFORE UPDATE OR DELETE ON growth_content_events
FOR EACH ROW EXECUTE FUNCTION reject_growth_content_event_mutation();

CREATE OR REPLACE FUNCTION guard_growth_content_version_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    event_action text;
    event_actor text;
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'growth content versions are immutable records';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.menu_id IS DISTINCT FROM NEW.menu_id
       OR OLD.service_code IS DISTINCT FROM NEW.service_code OR OLD.market_code IS DISTINCT FROM NEW.market_code
       OR OLD.region_code IS DISTINCT FROM NEW.region_code OR OLD.locale IS DISTINCT FROM NEW.locale
       OR OLD.version_no IS DISTINCT FROM NEW.version_no OR OLD.slug IS DISTINCT FROM NEW.slug
       OR OLD.title IS DISTINCT FROM NEW.title OR OLD.description IS DISTINCT FROM NEW.description
       OR OLD.body_markdown IS DISTINCT FROM NEW.body_markdown OR OLD.structured_data IS DISTINCT FROM NEW.structured_data
       OR OLD.provenance IS DISTINCT FROM NEW.provenance OR OLD.created_by IS DISTINCT FROM NEW.created_by
       OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'growth content version body and identity are immutable; create a new version';
    END IF;
    IF NOT (
        (OLD.status='draft' AND NEW.status='submitted')
        OR (OLD.status='submitted' AND NEW.status IN ('approved','rejected'))
        OR (OLD.status='approved' AND NEW.status IN ('scheduled','published'))
        OR (OLD.status='scheduled' AND NEW.status IN ('published','cancelled'))
        OR (OLD.status='published' AND NEW.status IN ('unpublished','retired'))
    ) THEN
        RAISE EXCEPTION 'invalid growth content lifecycle transition';
    END IF;
    SELECT action,actor_identity_id INTO event_action,event_actor
      FROM growth_content_events
     WHERE content_version_id=OLD.id
       AND transaction_id=txid_current()
       AND before_state->>'status'=OLD.status
       AND after_state->>'status'=NEW.status
     ORDER BY id DESC LIMIT 1;
    IF event_action IS NULL THEN
        RAISE EXCEPTION 'growth content transition requires matching same-transaction audit event';
    END IF;
    IF (NEW.status='submitted' AND (event_action <> 'submitted' OR event_actor <> NEW.created_by))
       OR (NEW.status='approved' AND (event_action <> 'approved' OR event_actor <> NEW.reviewed_by))
       OR (NEW.status='rejected' AND (event_action <> 'rejected' OR event_actor <> NEW.reviewed_by))
       OR (NEW.status='scheduled' AND (event_action <> 'scheduled' OR event_actor <> NEW.scheduled_by))
       OR (NEW.status='published' AND (event_action <> 'published' OR event_actor <> NEW.published_by))
       OR (NEW.status='unpublished' AND (event_action <> 'unpublished' OR event_actor <> NEW.unpublished_by))
       OR (NEW.status='retired' AND (event_action <> 'retired' OR event_actor <> NEW.unpublished_by))
       OR (NEW.status='cancelled' AND (event_action <> 'cancelled' OR event_actor <> NEW.unpublished_by)) THEN
        RAISE EXCEPTION 'growth content transition audit action does not match lifecycle transition';
    END IF;
    IF NEW.status='approved' AND (NEW.reviewed_by IS NULL OR NEW.reviewed_by=NEW.created_by) THEN
        RAISE EXCEPTION 'approval requires a distinct reviewer';
    END IF;
    IF NEW.status='rejected' AND (NEW.reviewed_by IS NULL OR NEW.reviewed_by=NEW.created_by OR length(btrim(NEW.review_reason))=0) THEN
        RAISE EXCEPTION 'rejection requires a distinct reviewer and reason';
    END IF;
    IF NEW.status IN ('scheduled','published','unpublished','retired')
       AND (NEW.published_by IS NULL OR NEW.published_by=NEW.created_by OR NEW.published_by=NEW.reviewed_by) THEN
        RAISE EXCEPTION 'publication requires a distinct publisher';
    END IF;
    IF NEW.status='scheduled' AND (NEW.scheduled_by IS NULL OR NEW.scheduled_by=NEW.created_by OR NEW.scheduled_by=NEW.reviewed_by) THEN
        RAISE EXCEPTION 'scheduling requires a distinct authorized publisher';
    END IF;
    IF NEW.status='cancelled' AND (NEW.unpublished_by IS NULL OR NEW.unpublished_at IS NULL) THEN
        RAISE EXCEPTION 'scheduled cancellation requires an authorized publisher and timestamp';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS growth_content_versions_guard ON growth_content_versions;
CREATE TRIGGER growth_content_versions_guard
BEFORE UPDATE OR DELETE ON growth_content_versions
FOR EACH ROW EXECUTE FUNCTION guard_growth_content_version_mutation();
