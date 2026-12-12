-- GROW-003: immutable tenant-owned content versions and append-only lifecycle evidence.
-- No editorial content is exposed publicly by this migration.

ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read','finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire',
        'finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'growth:content:author','growth:content:review','growth:content:publish'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read','finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire',
        'finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'growth:content:author','growth:content:review','growth:content:publish'
    ));

CREATE TABLE IF NOT EXISTS growth_content_versions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    locale text NOT NULL,
    service_id text NOT NULL REFERENCES service_categories(id) ON DELETE RESTRICT,
    region_code text NOT NULL CHECK (length(btrim(region_code)) BETWEEN 1 AND 120),
    version integer NOT NULL CHECK (version > 0),
    service_slug text NOT NULL CHECK (service_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    region_slug text NOT NULL CHECK (region_slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 160),
    description text NOT NULL CHECK (length(btrim(description)) BETWEEN 1 AND 320),
    structured_data jsonb,
    body text NOT NULL CHECK (length(btrim(body)) BETWEEN 200 AND 50000),
    status text NOT NULL CHECK (status IN (
        'draft','submitted','approved','rejected','scheduled',
        'published','unpublished','retired','cancelled'
    )),
    author_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewer_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    publisher_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    approval_reference text NOT NULL DEFAULT '' CHECK (length(approval_reference)<=200),
    ai_origin text NOT NULL CHECK (ai_origin IN ('human','ai')),
    ai_provider text NOT NULL DEFAULT '' CHECK (length(ai_provider)<=120),
    ai_model text NOT NULL DEFAULT '' CHECK (length(ai_model)<=120),
    ai_prompt_version text NOT NULL DEFAULT '' CHECK (length(ai_prompt_version)<=120),
    ai_generated_at timestamptz,
    ai_source_references jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(ai_source_references)='array' AND jsonb_array_length(ai_source_references)<=20),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    submitted_at timestamptz,
    approved_at timestamptz,
    published_at timestamptz,
    scheduled_for timestamptz,
    UNIQUE (tenant_id,market_code,locale,service_id,region_code,version),
    UNIQUE (id,tenant_id),
    FOREIGN KEY (market_code,locale) REFERENCES market_locales(market_code,locale) ON DELETE RESTRICT,
    CHECK (structured_data IS NULL OR jsonb_typeof(structured_data)='object'),
    CHECK (
        (ai_origin='human' AND ai_provider='' AND ai_model='' AND ai_prompt_version='' AND ai_generated_at IS NULL)
        OR
        (ai_origin='ai' AND length(btrim(ai_provider))>0 AND length(btrim(ai_model))>0
            AND length(btrim(ai_prompt_version))>0 AND ai_generated_at IS NOT NULL)
    ),
    CHECK (
        (status='draft' AND submitted_at IS NULL AND reviewer_identity_id IS NULL AND approved_at IS NULL
            AND publisher_identity_id IS NULL AND published_at IS NULL AND scheduled_for IS NULL)
        OR
        (status='submitted' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NULL AND approved_at IS NULL
            AND publisher_identity_id IS NULL AND published_at IS NULL AND scheduled_for IS NULL)
        OR
        (status='approved' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND length(btrim(approval_reference)) BETWEEN 1 AND 200 AND publisher_identity_id IS NULL
            AND published_at IS NULL AND scheduled_for IS NULL)
        OR
        (status='rejected' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NULL
            AND approval_reference='' AND publisher_identity_id IS NULL AND published_at IS NULL AND scheduled_for IS NULL)
        OR
        (status='scheduled' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND length(btrim(approval_reference)) BETWEEN 1 AND 200 AND publisher_identity_id IS NOT NULL
            AND scheduled_for IS NOT NULL AND published_at IS NULL)
        OR
        (status='published' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND length(btrim(approval_reference)) BETWEEN 1 AND 200 AND publisher_identity_id IS NOT NULL
            AND published_at IS NOT NULL AND scheduled_for IS NULL)
        OR
        (status='unpublished' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND length(btrim(approval_reference)) BETWEEN 1 AND 200 AND publisher_identity_id IS NOT NULL
            AND published_at IS NOT NULL AND scheduled_for IS NULL)
        OR
        (status='retired' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND length(btrim(approval_reference)) BETWEEN 1 AND 200)
        OR
        (status='cancelled' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND approved_at IS NOT NULL
            AND length(btrim(approval_reference)) BETWEEN 1 AND 200 AND publisher_identity_id IS NOT NULL
            AND scheduled_for IS NOT NULL AND published_at IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS growth_content_one_published_version_idx
    ON growth_content_versions(tenant_id,market_code,locale,service_id,region_code)
    WHERE status='published';
CREATE INDEX IF NOT EXISTS growth_content_tenant_key_version_idx
    ON growth_content_versions(tenant_id,market_code,locale,service_id,region_code,version DESC);
CREATE INDEX IF NOT EXISTS growth_content_due_scheduled_idx
    ON growth_content_versions(scheduled_for,tenant_id,id)
    WHERE status='scheduled';

CREATE TABLE IF NOT EXISTS growth_content_lifecycle_events (
    id text PRIMARY KEY,
    version_id text NOT NULL,
    tenant_id text NOT NULL,
    event_type text NOT NULL CHECK (event_type IN (
        'created','submitted','approved','rejected','scheduled',
        'published','unpublished','retired','cancelled'
    )),
    from_status text CHECK (from_status IN (
        'draft','submitted','approved','rejected','scheduled',
        'published','unpublished','retired','cancelled'
    )),
    to_status text NOT NULL CHECK (to_status IN (
        'draft','submitted','approved','rejected','scheduled',
        'published','unpublished','retired','cancelled'
    )),
    actor_kind text NOT NULL CHECK (actor_kind IN ('operator','system')),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    approval_reference text NOT NULL DEFAULT '' CHECK (length(approval_reference)<=200),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(before_state)='object'),
    after_state jsonb NOT NULL CHECK (jsonb_typeof(after_state)='object'),
    created_at timestamptz NOT NULL,
    FOREIGN KEY (version_id,tenant_id) REFERENCES growth_content_versions(id,tenant_id) ON DELETE RESTRICT,
    CHECK (
        (actor_kind='system' AND actor_identity_id IS NULL)
        OR (actor_kind='operator' AND actor_identity_id IS NOT NULL)
    ),
    CHECK ((event_type='created' AND from_status IS NULL AND to_status='draft')
        OR (event_type<>'created' AND from_status IS NOT NULL AND from_status<>to_status))
);
CREATE INDEX IF NOT EXISTS growth_content_lifecycle_events_tenant_idx
    ON growth_content_lifecycle_events(tenant_id,version_id,created_at,id);

CREATE OR REPLACE FUNCTION guard_growth_content_version_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'growth content versions cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'growth content versions are immutable and cannot be deleted';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.market_code IS DISTINCT FROM NEW.market_code
       OR OLD.locale IS DISTINCT FROM NEW.locale
       OR OLD.service_id IS DISTINCT FROM NEW.service_id
       OR OLD.region_code IS DISTINCT FROM NEW.region_code
       OR OLD.version IS DISTINCT FROM NEW.version
       OR OLD.service_slug IS DISTINCT FROM NEW.service_slug
       OR OLD.region_slug IS DISTINCT FROM NEW.region_slug
       OR OLD.title IS DISTINCT FROM NEW.title
       OR OLD.description IS DISTINCT FROM NEW.description
       OR OLD.structured_data IS DISTINCT FROM NEW.structured_data
       OR OLD.body IS DISTINCT FROM NEW.body
       OR OLD.author_identity_id IS DISTINCT FROM NEW.author_identity_id
       OR OLD.ai_origin IS DISTINCT FROM NEW.ai_origin
       OR OLD.ai_provider IS DISTINCT FROM NEW.ai_provider
       OR OLD.ai_model IS DISTINCT FROM NEW.ai_model
       OR OLD.ai_prompt_version IS DISTINCT FROM NEW.ai_prompt_version
       OR OLD.ai_generated_at IS DISTINCT FROM NEW.ai_generated_at
       OR OLD.ai_source_references IS DISTINCT FROM NEW.ai_source_references
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.status=NEW.status THEN
        RAISE EXCEPTION 'growth content version body and provenance are immutable; only lifecycle transitions are allowed';
    END IF;
    IF NOT (
        (OLD.status='draft' AND NEW.status='submitted')
        OR (OLD.status='submitted' AND NEW.status IN ('approved','rejected'))
        OR (OLD.status='approved' AND NEW.status IN ('scheduled','published'))
        OR (OLD.status='scheduled' AND NEW.status IN ('published','cancelled'))
        OR (OLD.status='published' AND NEW.status IN ('unpublished','retired'))
        OR (OLD.status='unpublished' AND NEW.status='retired')
    ) THEN
        RAISE EXCEPTION 'invalid growth content lifecycle transition';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS growth_content_versions_guard ON growth_content_versions;
CREATE TRIGGER growth_content_versions_guard
BEFORE UPDATE OR DELETE ON growth_content_versions
FOR EACH ROW EXECUTE FUNCTION guard_growth_content_version_mutation();
DROP TRIGGER IF EXISTS growth_content_versions_no_truncate ON growth_content_versions;
CREATE TRIGGER growth_content_versions_no_truncate
BEFORE TRUNCATE ON growth_content_versions
FOR EACH STATEMENT EXECUTE FUNCTION guard_growth_content_version_mutation();

CREATE OR REPLACE FUNCTION reject_growth_content_lifecycle_event_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth content lifecycle events are append-only';
END $$;
DROP TRIGGER IF EXISTS growth_content_lifecycle_events_immutable ON growth_content_lifecycle_events;
CREATE TRIGGER growth_content_lifecycle_events_immutable
BEFORE UPDATE OR DELETE ON growth_content_lifecycle_events
FOR EACH ROW EXECUTE FUNCTION reject_growth_content_lifecycle_event_mutation();
DROP TRIGGER IF EXISTS growth_content_lifecycle_events_no_truncate ON growth_content_lifecycle_events;
CREATE TRIGGER growth_content_lifecycle_events_no_truncate
BEFORE TRUNCATE ON growth_content_lifecycle_events
FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_content_lifecycle_event_mutation();

CREATE OR REPLACE FUNCTION require_growth_content_lifecycle_evidence()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    expected_event text;
BEGIN
    IF TG_OP='INSERT' THEN
        expected_event:='created';
    ELSE
        IF OLD.status=NEW.status THEN RETURN NEW; END IF;
        expected_event:=NEW.status;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM growth_content_lifecycle_events
        WHERE tenant_id=NEW.tenant_id AND version_id=NEW.id AND event_type=expected_event
    ) THEN
        RAISE EXCEPTION 'growth content lifecycle transition requires matching audit evidence';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS growth_content_lifecycle_evidence_required ON growth_content_versions;
CREATE CONSTRAINT TRIGGER growth_content_lifecycle_evidence_required
AFTER INSERT OR UPDATE ON growth_content_versions
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION require_growth_content_lifecycle_evidence();
