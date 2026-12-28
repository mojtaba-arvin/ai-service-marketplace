-- SUP-003: versioned, tenant-isolated support knowledge with explicit grants.
ALTER TABLE support_agent_action_grants
    DROP CONSTRAINT IF EXISTS support_agent_action_grants_action_check;
ALTER TABLE support_agent_action_grants
    ADD CONSTRAINT support_agent_action_grants_action_check CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:team:manage',
        'support:knowledge:read',
        'support:knowledge:write',
        'support:knowledge:review',
        'support:knowledge:publish'
    ));

ALTER TABLE support_agent_permission_events
    DROP CONSTRAINT IF EXISTS support_agent_permission_events_action_check;
ALTER TABLE support_agent_permission_events
    ADD CONSTRAINT support_agent_permission_events_action_check CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:team:manage',
        'support:knowledge:read',
        'support:knowledge:write',
        'support:knowledge:review',
        'support:knowledge:publish'
    ));

ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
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
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage',
        'academy:publish','support:knowledge:platform:manage'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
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
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage',
        'academy:publish','support:knowledge:platform:manage'
    ));

CREATE TABLE IF NOT EXISTS support_knowledge_articles (
    id text PRIMARY KEY,
    scope text NOT NULL CHECK (scope IN ('tenant','platform')),
    tenant_id text,
    market_code text NOT NULL,
    locale text NOT NULL,
    category text NOT NULL CHECK (category ~ '^[a-z0-9][a-z0-9._-]{1,79}$'),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','retired')),
    current_revision_no bigint NOT NULL CHECK (current_revision_no > 0),
    published_revision_no bigint,
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    retired_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    retired_at timestamptz,
    retire_reason text NOT NULL DEFAULT '',
    CHECK (
        (scope='platform' AND tenant_id IS NULL) OR
        (scope='tenant' AND tenant_id IS NOT NULL AND length(btrim(tenant_id)) BETWEEN 1 AND 120)
    ),
    CHECK (
        (status='active' AND retired_by_identity_id IS NULL AND retired_at IS NULL AND retire_reason='') OR
        (status='retired' AND retired_by_identity_id IS NOT NULL AND retired_at IS NOT NULL AND length(btrim(retire_reason)) BETWEEN 4 AND 500)
    ),
    FOREIGN KEY (market_code, locale) REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS support_knowledge_revisions (
    article_id text NOT NULL REFERENCES support_knowledge_articles(id) ON DELETE RESTRICT,
    revision_no bigint NOT NULL CHECK (revision_no > 0),
    status text NOT NULL CHECK (status IN ('draft','superseded','in_review','approved','rejected','published')),
    title text NOT NULL CHECK (length(btrim(title)) BETWEEN 4 AND 180),
    body text NOT NULL CHECK (length(btrim(body)) BETWEEN 1 AND 100000),
    policy_version text NOT NULL CHECK (length(btrim(policy_version)) BETWEEN 1 AND 120),
    content_sha256 text NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    author_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    reviewer_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    publisher_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    review_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    submitted_at timestamptz,
    reviewed_at timestamptz,
    published_at timestamptz,
    supersedes_revision_no bigint,
    PRIMARY KEY (article_id, revision_no),
    FOREIGN KEY (article_id, supersedes_revision_no)
        REFERENCES support_knowledge_revisions(article_id, revision_no) ON DELETE RESTRICT,
    CHECK (supersedes_revision_no IS NULL OR supersedes_revision_no < revision_no),
    CHECK (
        (status IN ('draft','superseded') AND submitted_at IS NULL AND reviewer_identity_id IS NULL AND reviewed_at IS NULL AND publisher_identity_id IS NULL AND published_at IS NULL) OR
        (status='in_review' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NULL AND reviewed_at IS NULL AND publisher_identity_id IS NULL AND published_at IS NULL) OR
        (status IN ('approved','rejected') AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND reviewed_at IS NOT NULL AND publisher_identity_id IS NULL AND published_at IS NULL AND length(btrim(review_reason)) BETWEEN 4 AND 500) OR
        (status='published' AND submitted_at IS NOT NULL AND reviewer_identity_id IS NOT NULL AND reviewed_at IS NOT NULL AND publisher_identity_id IS NOT NULL AND published_at IS NOT NULL AND length(btrim(review_reason)) BETWEEN 4 AND 500)
    )
);

DO $
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='support_knowledge_current_revision_fk' AND conrelid='support_knowledge_articles'::regclass) THEN
        ALTER TABLE support_knowledge_articles
            ADD CONSTRAINT support_knowledge_current_revision_fk
            FOREIGN KEY (id, current_revision_no)
            REFERENCES support_knowledge_revisions(article_id, revision_no)
            DEFERRABLE INITIALLY DEFERRED;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='support_knowledge_published_revision_fk' AND conrelid='support_knowledge_articles'::regclass) THEN
        ALTER TABLE support_knowledge_articles
            ADD CONSTRAINT support_knowledge_published_revision_fk
            FOREIGN KEY (id, published_revision_no)
            REFERENCES support_knowledge_revisions(article_id, revision_no)
            DEFERRABLE INITIALLY DEFERRED;
    END IF;
END $;

CREATE TABLE IF NOT EXISTS support_knowledge_events (
    id bigserial PRIMARY KEY,
    article_id text NOT NULL,
    revision_no bigint NOT NULL,
    scope text NOT NULL CHECK (scope IN ('tenant','platform')),
    tenant_id text,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    event_type text NOT NULL CHECK (event_type IN (
        'article_created','revision_created','draft_submitted',
        'review_approved','review_rejected','published','retired'
    )),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 4 AND 500),
    before_state jsonb NOT NULL DEFAULT '{}'::jsonb,
    after_state jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (article_id, revision_no)
        REFERENCES support_knowledge_revisions(article_id, revision_no) ON DELETE RESTRICT,
    CHECK (
        (scope='platform' AND tenant_id IS NULL) OR
        (scope='tenant' AND tenant_id IS NOT NULL AND length(btrim(tenant_id)) BETWEEN 1 AND 120)
    )
);

CREATE INDEX IF NOT EXISTS support_knowledge_article_scope_idx
    ON support_knowledge_articles (market_code, locale, scope, tenant_id, status, published_revision_no);
CREATE INDEX IF NOT EXISTS support_knowledge_revision_search_idx
    ON support_knowledge_revisions USING gin (to_tsvector('simple', title || ' ' || body))
    WHERE status='published';
CREATE INDEX IF NOT EXISTS support_knowledge_events_article_idx
    ON support_knowledge_events (article_id, created_at DESC, id DESC);

CREATE OR REPLACE FUNCTION guard_support_knowledge_article_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'support knowledge articles cannot be deleted' USING ERRCODE='23514';
    END IF;
    IF OLD.id IS DISTINCT FROM NEW.id OR OLD.scope IS DISTINCT FROM NEW.scope OR
       OLD.tenant_id IS DISTINCT FROM NEW.tenant_id OR OLD.market_code IS DISTINCT FROM NEW.market_code OR
       OLD.locale IS DISTINCT FROM NEW.locale OR OLD.category IS DISTINCT FROM NEW.category OR
       OLD.created_by_identity_id IS DISTINCT FROM NEW.created_by_identity_id OR
       OLD.created_at IS DISTINCT FROM NEW.created_at THEN
        RAISE EXCEPTION 'support knowledge article identity is immutable' USING ERRCODE='23514';
    END IF;
    IF OLD.status='retired' THEN
        RAISE EXCEPTION 'retired support knowledge articles are immutable' USING ERRCODE='23514';
    END IF;
    IF NEW.current_revision_no < OLD.current_revision_no OR NEW.current_revision_no > OLD.current_revision_no + 1 THEN
        RAISE EXCEPTION 'support knowledge revision pointer must advance by at most one' USING ERRCODE='23514';
    END IF;
    IF OLD.published_revision_no IS NOT NULL AND NEW.published_revision_no IS NOT NULL AND
       NEW.published_revision_no < OLD.published_revision_no THEN
        RAISE EXCEPTION 'published revision pointer cannot move backwards' USING ERRCODE='23514';
    END IF;
    IF NEW.published_revision_no IS DISTINCT FROM OLD.published_revision_no THEN
        IF NEW.published_revision_no IS NULL OR NEW.published_revision_no <> NEW.current_revision_no OR
           NOT EXISTS (
               SELECT 1 FROM support_knowledge_revisions
               WHERE article_id=NEW.id AND revision_no=NEW.published_revision_no AND status='published'
           ) THEN
            RAISE EXCEPTION 'published pointer must target the current published revision' USING ERRCODE='23514';
        END IF;
    END IF;
    IF NEW.status='retired' THEN
        IF NEW.retired_by_identity_id IS NULL OR NEW.retired_at IS NULL OR
           length(btrim(NEW.retire_reason)) NOT BETWEEN 4 AND 500 THEN
            RAISE EXCEPTION 'retirement requires actor, timestamp and reason' USING ERRCODE='23514';
        END IF;
    ELSIF NEW.status<>'active' OR NEW.retired_by_identity_id IS NOT NULL OR
          NEW.retired_at IS NOT NULL OR NEW.retire_reason<>'' THEN
        RAISE EXCEPTION 'invalid support knowledge article state' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE FUNCTION guard_support_knowledge_revision_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'support knowledge revisions cannot be deleted' USING ERRCODE='23514';
    END IF;
    IF OLD.article_id IS DISTINCT FROM NEW.article_id OR OLD.revision_no IS DISTINCT FROM NEW.revision_no OR
       OLD.author_identity_id IS DISTINCT FROM NEW.author_identity_id OR
       OLD.policy_version IS DISTINCT FROM NEW.policy_version OR OLD.created_at IS DISTINCT FROM NEW.created_at OR
       OLD.supersedes_revision_no IS DISTINCT FROM NEW.supersedes_revision_no THEN
        RAISE EXCEPTION 'support knowledge revision provenance is immutable' USING ERRCODE='23514';
    END IF;
    IF OLD.status='draft' AND NEW.status='draft' THEN
        RETURN NEW;
    END IF;
    IF OLD.status='draft' AND NEW.status IN ('in_review','superseded') THEN
        IF OLD.title IS DISTINCT FROM NEW.title OR OLD.body IS DISTINCT FROM NEW.body OR
           OLD.content_sha256 IS DISTINCT FROM NEW.content_sha256 THEN
            RAISE EXCEPTION 'submitted support knowledge content is immutable' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.status='in_review' AND NEW.status IN ('approved','rejected') THEN
        IF OLD.title IS DISTINCT FROM NEW.title OR OLD.body IS DISTINCT FROM NEW.body OR
           OLD.content_sha256 IS DISTINCT FROM NEW.content_sha256 THEN
            RAISE EXCEPTION 'reviewed support knowledge content is immutable' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.status='approved' AND NEW.status='published' THEN
        IF OLD.title IS DISTINCT FROM NEW.title OR OLD.body IS DISTINCT FROM NEW.body OR
           OLD.content_sha256 IS DISTINCT FROM NEW.content_sha256 THEN
            RAISE EXCEPTION 'published support knowledge content is immutable' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid support knowledge revision transition' USING ERRCODE='23514';
END $$;

CREATE OR REPLACE FUNCTION reject_support_knowledge_event_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'support knowledge audit events are append-only' USING ERRCODE='23514';
END $$;

DROP TRIGGER IF EXISTS support_knowledge_articles_guard ON support_knowledge_articles;
DROP TRIGGER IF EXISTS support_knowledge_articles_no_truncate ON support_knowledge_articles;
DROP TRIGGER IF EXISTS support_knowledge_revisions_guard ON support_knowledge_revisions;
DROP TRIGGER IF EXISTS support_knowledge_revisions_no_truncate ON support_knowledge_revisions;
DROP TRIGGER IF EXISTS support_knowledge_events_append_only ON support_knowledge_events;
DROP TRIGGER IF EXISTS support_knowledge_events_no_truncate ON support_knowledge_events;
CREATE TRIGGER support_knowledge_articles_guard
    BEFORE UPDATE OR DELETE ON support_knowledge_articles
    FOR EACH ROW EXECUTE FUNCTION guard_support_knowledge_article_mutation();
CREATE TRIGGER support_knowledge_articles_no_truncate
    BEFORE TRUNCATE ON support_knowledge_articles
    FOR EACH STATEMENT EXECUTE FUNCTION reject_support_knowledge_event_mutation();
CREATE TRIGGER support_knowledge_revisions_guard
    BEFORE UPDATE OR DELETE ON support_knowledge_revisions
    FOR EACH ROW EXECUTE FUNCTION guard_support_knowledge_revision_mutation();
CREATE TRIGGER support_knowledge_revisions_no_truncate
    BEFORE TRUNCATE ON support_knowledge_revisions
    FOR EACH STATEMENT EXECUTE FUNCTION reject_support_knowledge_event_mutation();
CREATE TRIGGER support_knowledge_events_append_only
    BEFORE UPDATE OR DELETE ON support_knowledge_events
    FOR EACH ROW EXECUTE FUNCTION reject_support_knowledge_event_mutation();
CREATE TRIGGER support_knowledge_events_no_truncate
    BEFORE TRUNCATE ON support_knowledge_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_support_knowledge_event_mutation();
