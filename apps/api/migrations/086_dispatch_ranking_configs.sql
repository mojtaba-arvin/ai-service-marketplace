-- DISP-006: configured, explainable provider ranking and bounded exposure accounting.
-- No ranking weights or fairness thresholds are defaulted. An absent config means stable provider-ID order.
CREATE TABLE dispatch_ranking_configs (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    category_id text NOT NULL REFERENCES service_categories(id) ON DELETE RESTRICT,
    version integer NOT NULL CHECK (version>0),
    distance_weight_bps integer NOT NULL CHECK (distance_weight_bps BETWEEN 0 AND 10000),
    skill_fit_weight_bps integer NOT NULL CHECK (skill_fit_weight_bps BETWEEN 0 AND 10000),
    quality_weight_bps integer NOT NULL CHECK (quality_weight_bps BETWEEN 0 AND 10000),
    availability_weight_bps integer NOT NULL CHECK (availability_weight_bps BETWEEN 0 AND 10000),
    fairness_weight_bps integer NOT NULL CHECK (fairness_weight_bps BETWEEN 0 AND 10000),
    fairness_lookback_days integer NOT NULL CHECK (fairness_lookback_days BETWEEN 1 AND 365),
    exposure_window_days integer NOT NULL CHECK (exposure_window_days BETWEEN 1 AND 365),
    starvation_days integer NOT NULL CHECK (starvation_days BETWEEN 1 AND 365),
    max_offers_per_provider integer NOT NULL CHECK (max_offers_per_provider BETWEEN 1 AND 100),
    max_bookings_per_provider integer NOT NULL CHECK (max_bookings_per_provider BETWEEN 1 AND 100),
    max_concentration_bps integer NOT NULL CHECK (max_concentration_bps BETWEEN 1 AND 10000),
    exploration_rate_bps integer NOT NULL CHECK (exploration_rate_bps BETWEEN 0 AND 10000),
    max_exploration_candidates integer NOT NULL CHECK (max_exploration_candidates BETWEEN 0 AND 10),
    availability_max_slack_minutes integer NOT NULL CHECK (availability_max_slack_minutes BETWEEN 1 AND 1440),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','superseded')),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    superseded_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    superseded_at timestamptz,
    UNIQUE(tenant_id,market_code,category_id,version),
    CHECK (distance_weight_bps=0 AND quality_weight_bps=0),
    CHECK (distance_weight_bps+skill_fit_weight_bps+quality_weight_bps+availability_weight_bps+fairness_weight_bps=10000),
    CHECK ((exploration_rate_bps=0 AND max_exploration_candidates=0)
        OR (exploration_rate_bps>0 AND max_exploration_candidates>0)),
    CHECK ((status='active' AND superseded_at IS NULL AND superseded_by_identity_id IS NULL)
        OR (status='superseded' AND superseded_at IS NOT NULL AND superseded_by_identity_id IS NOT NULL))
);
CREATE UNIQUE INDEX dispatch_ranking_one_active_scope_idx
    ON dispatch_ranking_configs(tenant_id,market_code,category_id) WHERE status='active';

CREATE TABLE dispatch_ranking_config_audit (
    id text PRIMARY KEY,
    config_id text NOT NULL REFERENCES dispatch_ranking_configs(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created','superseded')),
    version integer NOT NULL CHECK (version>0),
    snapshot jsonb NOT NULL CHECK (jsonb_typeof(snapshot)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(config_id,action)
);
CREATE INDEX dispatch_ranking_config_audit_scope_idx
    ON dispatch_ranking_config_audit(tenant_id,created_at,id);

CREATE FUNCTION reject_dispatch_ranking_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch ranking audit is append-only';
END $$;
CREATE TRIGGER dispatch_ranking_config_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_ranking_config_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_ranking_audit_mutation();
CREATE TRIGGER dispatch_ranking_config_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_ranking_config_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_ranking_audit_mutation();
REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_ranking_config_audit FROM PUBLIC;

CREATE FUNCTION guard_dispatch_ranking_config()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'dispatch ranking configurations cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.category_id IS DISTINCT FROM OLD.category_id
       OR NEW.version IS DISTINCT FROM OLD.version
       OR NEW.distance_weight_bps IS DISTINCT FROM OLD.distance_weight_bps
       OR NEW.skill_fit_weight_bps IS DISTINCT FROM OLD.skill_fit_weight_bps
       OR NEW.quality_weight_bps IS DISTINCT FROM OLD.quality_weight_bps
       OR NEW.availability_weight_bps IS DISTINCT FROM OLD.availability_weight_bps
       OR NEW.fairness_weight_bps IS DISTINCT FROM OLD.fairness_weight_bps
       OR NEW.fairness_lookback_days IS DISTINCT FROM OLD.fairness_lookback_days
       OR NEW.exposure_window_days IS DISTINCT FROM OLD.exposure_window_days
       OR NEW.starvation_days IS DISTINCT FROM OLD.starvation_days
       OR NEW.max_offers_per_provider IS DISTINCT FROM OLD.max_offers_per_provider
       OR NEW.max_bookings_per_provider IS DISTINCT FROM OLD.max_bookings_per_provider
       OR NEW.max_concentration_bps IS DISTINCT FROM OLD.max_concentration_bps
       OR NEW.exploration_rate_bps IS DISTINCT FROM OLD.exploration_rate_bps
       OR NEW.max_exploration_candidates IS DISTINCT FROM OLD.max_exploration_candidates
       OR NEW.availability_max_slack_minutes IS DISTINCT FROM OLD.availability_max_slack_minutes
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'dispatch ranking configuration versions are immutable';
    END IF;
    IF OLD.status='active' AND NEW.status='superseded'
       AND NEW.superseded_at IS NOT NULL AND NEW.superseded_by_identity_id IS NOT NULL
       AND EXISTS (
           SELECT 1 FROM dispatch_ranking_config_audit a
           WHERE a.config_id=OLD.id AND a.action='superseded'
             AND a.actor_identity_id=NEW.superseded_by_identity_id AND a.version=OLD.version
       ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid dispatch ranking configuration transition';
END $$;
CREATE TRIGGER dispatch_ranking_config_guard
    BEFORE UPDATE OR DELETE ON dispatch_ranking_configs
    FOR EACH ROW EXECUTE FUNCTION guard_dispatch_ranking_config();
CREATE FUNCTION reject_dispatch_ranking_config_truncate()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch ranking configurations cannot be truncated';
END $$;
CREATE TRIGGER dispatch_ranking_configs_no_truncate
    BEFORE TRUNCATE ON dispatch_ranking_configs
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_ranking_config_truncate();

CREATE FUNCTION validate_dispatch_ranking_audit_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM dispatch_ranking_configs c
        WHERE c.id=NEW.config_id AND c.tenant_id=NEW.tenant_id
          AND c.version=NEW.version AND c.status='active'
          AND (NEW.action<>'created' OR c.created_by_identity_id=NEW.actor_identity_id)
    ) THEN
        RAISE EXCEPTION 'dispatch ranking audit must match its immutable configuration version';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER dispatch_ranking_config_audit_insert_guard
    BEFORE INSERT ON dispatch_ranking_config_audit
    FOR EACH ROW EXECUTE FUNCTION validate_dispatch_ranking_audit_insert();

ALTER TABLE dispatch_rounds
    ADD COLUMN ranking_config_id text REFERENCES dispatch_ranking_configs(id) ON DELETE RESTRICT,
    ADD COLUMN ranking_version integer NOT NULL DEFAULT 0 CHECK (ranking_version>=0),
    ADD CONSTRAINT dispatch_rounds_ranking_version_check
        CHECK ((ranking_config_id IS NULL AND ranking_version=0)
            OR (ranking_config_id IS NOT NULL AND ranking_version>0));

ALTER TABLE dispatch_round_candidate_evidence
    ADD COLUMN ranking_config_id text REFERENCES dispatch_ranking_configs(id) ON DELETE RESTRICT,
    ADD COLUMN ranking_version integer NOT NULL DEFAULT 0 CHECK (ranking_version>=0),
    ADD CONSTRAINT dispatch_candidate_evidence_ranking_version_check
        CHECK ((ranking_config_id IS NULL AND ranking_version=0)
            OR (ranking_config_id IS NOT NULL AND ranking_version>0));

CREATE OR REPLACE FUNCTION validate_dispatch_candidate_evidence()
RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM dispatch_rounds r
        JOIN orders o ON o.id=r.order_id
        WHERE r.id=NEW.round_id AND r.order_id=NEW.order_id
          AND o.tenant_id=NEW.tenant_id
          AND r.strategy_version=NEW.strategy_version
          AND r.strategy_config_id IS NOT DISTINCT FROM NEW.strategy_config_id
          AND r.ranking_version=NEW.ranking_version
          AND r.ranking_config_id IS NOT DISTINCT FROM NEW.ranking_config_id
    ) THEN
        RAISE EXCEPTION 'candidate evidence must match its pinned dispatch strategy and ranking versions';
    END IF;
    IF NEW.strategy_config_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM dispatch_strategy_configs c
        WHERE c.id=NEW.strategy_config_id AND c.tenant_id=NEW.tenant_id
          AND c.version=NEW.strategy_version
    ) THEN
        RAISE EXCEPTION 'candidate evidence must reference its exact strategy version';
    END IF;
    IF NEW.ranking_config_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM dispatch_ranking_configs c
        WHERE c.id=NEW.ranking_config_id AND c.tenant_id=NEW.tenant_id
          AND c.version=NEW.ranking_version
    ) THEN
        RAISE EXCEPTION 'candidate evidence must reference its exact ranking version';
    END IF;
    RETURN NEW;
END $fn$;

ALTER TABLE dispatch_offers ADD COLUMN offered_at timestamptz;
UPDATE dispatch_offers SET offered_at=created_at WHERE status IN ('offered','accepted','declined');
ALTER TABLE dispatch_offers
    ADD CONSTRAINT dispatch_offers_active_exposure_check
        CHECK (status NOT IN ('offered','accepted','declined') OR offered_at IS NOT NULL),
    ADD CONSTRAINT dispatch_offers_pending_no_exposure_check
        CHECK (status<>'pending' OR offered_at IS NULL);
CREATE INDEX dispatch_offers_exposure_provider_idx
    ON dispatch_offers(provider_id,offered_at) WHERE offered_at IS NOT NULL;

CREATE OR REPLACE FUNCTION guard_dispatch_offer_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN RAISE EXCEPTION 'dispatch offers cannot be deleted'; END IF;
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.round_id IS DISTINCT FROM OLD.round_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.start_at IS DISTINCT FROM OLD.start_at OR NEW.end_at IS DISTINCT FROM OLD.end_at
       OR NEW.timezone IS DISTINCT FROM OLD.timezone
       OR (NEW.expires_at IS DISTINCT FROM OLD.expires_at AND NOT (
           OLD.status='pending' AND NEW.status='offered'
           AND NEW.expires_at>now()
           AND NEW.expires_at<=(SELECT expires_at FROM dispatch_rounds WHERE id=OLD.round_id)
       ))
       OR (NEW.offered_at IS DISTINCT FROM OLD.offered_at AND NOT (
           OLD.status='pending' AND NEW.status='offered'
           AND OLD.offered_at IS NULL AND NEW.offered_at IS NOT NULL
       ))
       OR NEW.created_at IS DISTINCT FROM OLD.created_at
       OR NEW.strategy_position IS DISTINCT FROM OLD.strategy_position THEN
        RAISE EXCEPTION 'dispatch offer facts are immutable except one-time activation fields';
    END IF;
    IF OLD.status='offered' AND NEW.status IN ('accepted','declined','expired','superseded') THEN
        RETURN NEW;
    END IF;
    IF OLD.status='pending' AND NEW.status IN ('offered','superseded','expired') THEN
        IF NEW.status='offered' AND NEW.offered_at IS NULL THEN
            RAISE EXCEPTION 'an activated offer must record its exposure timestamp';
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid dispatch offer transition';
END $$;
