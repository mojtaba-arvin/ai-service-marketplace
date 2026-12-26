-- DISP-004: immutable strategy versions, candidate evidence, and safe reassignment release records.
-- Existing dispatch rounds remain valid as broadcast v1 through their defaults.

CREATE TABLE dispatch_strategy_configs (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    category_id text NOT NULL REFERENCES service_categories(id) ON DELETE RESTRICT,
    strategy_type text NOT NULL CHECK (strategy_type IN ('broadcast','sequential','customer_choice')),
    version integer NOT NULL CHECK (version > 0),
    fanout_limit integer NOT NULL CHECK (fanout_limit BETWEEN 1 AND 10),
    offer_ttl_seconds integer NOT NULL CHECK (offer_ttl_seconds BETWEEN 60 AND 1800),
    customer_choice_ttl_seconds integer NOT NULL CHECK (customer_choice_ttl_seconds BETWEEN 60 AND 1800),
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active','superseded')),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    superseded_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    superseded_at timestamptz,
    UNIQUE (tenant_id,market_code,category_id,version),
    CHECK ((status='active' AND superseded_at IS NULL AND superseded_by_identity_id IS NULL)
        OR (status='superseded' AND superseded_at IS NOT NULL AND superseded_by_identity_id IS NOT NULL))
);

CREATE UNIQUE INDEX dispatch_strategy_one_active_scope_idx
    ON dispatch_strategy_configs(tenant_id,market_code,category_id)
    WHERE status='active';

CREATE TABLE dispatch_strategy_config_audit (
    id text PRIMARY KEY,
    config_id text NOT NULL REFERENCES dispatch_strategy_configs(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created','superseded')),
    version integer NOT NULL CHECK (version > 0),
    snapshot jsonb NOT NULL CHECK (jsonb_typeof(snapshot)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(config_id,action)
);

CREATE INDEX dispatch_strategy_config_audit_scope_idx
    ON dispatch_strategy_config_audit(tenant_id,created_at,id);

CREATE FUNCTION reject_dispatch_strategy_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch strategy audit is append-only';
END $$;
CREATE TRIGGER dispatch_strategy_config_audit_immutable
    BEFORE UPDATE OR DELETE ON dispatch_strategy_config_audit
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_strategy_audit_mutation();
CREATE TRIGGER dispatch_strategy_config_audit_no_truncate
    BEFORE TRUNCATE ON dispatch_strategy_config_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_strategy_audit_mutation();
REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_strategy_config_audit FROM PUBLIC;

CREATE FUNCTION guard_dispatch_strategy_config()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'dispatch strategy configurations cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.category_id IS DISTINCT FROM OLD.category_id
       OR NEW.strategy_type IS DISTINCT FROM OLD.strategy_type
       OR NEW.version IS DISTINCT FROM OLD.version
       OR NEW.fanout_limit IS DISTINCT FROM OLD.fanout_limit
       OR NEW.offer_ttl_seconds IS DISTINCT FROM OLD.offer_ttl_seconds
       OR NEW.customer_choice_ttl_seconds IS DISTINCT FROM OLD.customer_choice_ttl_seconds
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'dispatch strategy configuration versions are immutable';
    END IF;
    IF OLD.status='active' AND NEW.status='superseded'
       AND NEW.superseded_at IS NOT NULL
       AND NEW.superseded_by_identity_id IS NOT NULL
       AND EXISTS (
           SELECT 1 FROM dispatch_strategy_config_audit a
           WHERE a.config_id=OLD.id AND a.action='superseded'
             AND a.actor_identity_id=NEW.superseded_by_identity_id
             AND a.version=OLD.version
       ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid dispatch strategy configuration transition';
END $$;
CREATE TRIGGER dispatch_strategy_config_guard
    BEFORE UPDATE OR DELETE ON dispatch_strategy_configs
    FOR EACH ROW EXECUTE FUNCTION guard_dispatch_strategy_config();

CREATE FUNCTION reject_dispatch_strategy_config_truncate()
RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    RAISE EXCEPTION 'dispatch strategy configurations cannot be truncated';
END $fn$;
CREATE TRIGGER dispatch_strategy_configs_no_truncate
    BEFORE TRUNCATE ON dispatch_strategy_configs
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_strategy_config_truncate();

CREATE FUNCTION validate_dispatch_strategy_audit_insert()
RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM dispatch_strategy_configs c
        WHERE c.id=NEW.config_id AND c.tenant_id=NEW.tenant_id
          AND c.version=NEW.version AND c.status='active'
          AND (NEW.action<>'created' OR c.created_by_identity_id=NEW.actor_identity_id)
    ) THEN
        RAISE EXCEPTION 'dispatch strategy audit must match its immutable configuration version';
    END IF;
    RETURN NEW;
END $fn$;
CREATE TRIGGER dispatch_strategy_config_audit_insert_guard
    BEFORE INSERT ON dispatch_strategy_config_audit
    FOR EACH ROW EXECUTE FUNCTION validate_dispatch_strategy_audit_insert();

ALTER TABLE dispatch_rounds
    ADD COLUMN strategy_config_id text REFERENCES dispatch_strategy_configs(id) ON DELETE RESTRICT,
    ADD COLUMN strategy_type text NOT NULL DEFAULT 'broadcast'
        CHECK (strategy_type IN ('broadcast','sequential','customer_choice')),
    ADD COLUMN strategy_version integer NOT NULL DEFAULT 1 CHECK (strategy_version > 0);

ALTER TABLE dispatch_offers
    ADD COLUMN strategy_position integer NOT NULL DEFAULT 1 CHECK (strategy_position BETWEEN 1 AND 1000);

ALTER TABLE dispatch_offers DROP CONSTRAINT IF EXISTS dispatch_offers_status_check;
ALTER TABLE dispatch_offers ADD CONSTRAINT dispatch_offers_status_check
    CHECK (status IN ('pending','offered','accepted','declined','expired','superseded'));

ALTER TABLE dispatch_offers DROP CONSTRAINT IF EXISTS dispatch_offers_decision_timestamp_check;
ALTER TABLE dispatch_offers ADD CONSTRAINT dispatch_offers_decision_timestamp_check
    CHECK ((status IN ('pending','offered') AND decided_at IS NULL)
        OR (status NOT IN ('pending','offered') AND decided_at IS NOT NULL));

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
       OR NEW.created_at IS DISTINCT FROM OLD.created_at
       OR NEW.strategy_position IS DISTINCT FROM OLD.strategy_position THEN
        RAISE EXCEPTION 'dispatch offer details are immutable except one-time activation expiry';
    END IF;
    IF (OLD.status='offered' AND NEW.status IN ('accepted','declined','expired','superseded'))
       OR (OLD.status='pending' AND NEW.status IN ('offered','expired','superseded')) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid dispatch offer transition';
END $$;

CREATE TABLE dispatch_round_candidate_evidence (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    round_id text NOT NULL REFERENCES dispatch_rounds(id) ON DELETE RESTRICT,
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    strategy_config_id text REFERENCES dispatch_strategy_configs(id) ON DELETE RESTRICT,
    strategy_version integer NOT NULL CHECK (strategy_version > 0),
    provider_id text NOT NULL REFERENCES provider_profiles(id) ON DELETE RESTRICT,
    candidate_position integer NOT NULL CHECK (candidate_position BETWEEN 1 AND 1000),
    eligibility_evidence jsonb NOT NULL CHECK (jsonb_typeof(eligibility_evidence)='object'),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(round_id,provider_id),
    UNIQUE(round_id,candidate_position)
);
CREATE INDEX dispatch_round_candidate_evidence_order_idx
    ON dispatch_round_candidate_evidence(tenant_id,order_id,round_id,candidate_position);

CREATE TABLE dispatch_round_customer_selections (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    round_id text NOT NULL REFERENCES dispatch_rounds(id) ON DELETE RESTRICT,
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    provider_id text NOT NULL REFERENCES provider_profiles(id) ON DELETE RESTRICT,
    selected_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    selected_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(round_id)
);
CREATE INDEX dispatch_round_customer_selections_order_idx
    ON dispatch_round_customer_selections(tenant_id,order_id,selected_at DESC);

CREATE FUNCTION validate_dispatch_round_customer_selection()
RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM dispatch_rounds r
        JOIN orders o ON o.id=r.order_id
        JOIN dispatch_offers off ON off.round_id=r.id AND off.order_id=r.order_id
        WHERE r.id=NEW.round_id AND r.order_id=NEW.order_id
          AND o.tenant_id=NEW.tenant_id
          AND o.customer_id=NEW.selected_by_identity_id
          AND o.assigned_provider_id IS NULL
          AND (o.status='requested' OR (o.status='accepted' AND EXISTS (
              SELECT 1 FROM dispatch_assignment_releases rel
              WHERE rel.order_id=o.id AND rel.tenant_id=o.tenant_id
          )))
          AND r.strategy_type='customer_choice'
          AND r.expires_at>NEW.selected_at
          AND off.provider_id=NEW.provider_id
          AND off.status='pending' AND off.expires_at>NEW.selected_at
          AND EXISTS (
              SELECT 1 FROM dispatch_round_candidate_evidence evidence
              WHERE evidence.round_id=r.id AND evidence.order_id=r.order_id
                AND evidence.provider_id=NEW.provider_id
          )
    ) THEN
        RAISE EXCEPTION 'customer selection must bind the order owner to an eligible pending choice in an active customer-choice round';
    END IF;
    RETURN NEW;
END $fn$;
CREATE TRIGGER dispatch_round_customer_selection_guard
    BEFORE INSERT ON dispatch_round_customer_selections
    FOR EACH ROW EXECUTE FUNCTION validate_dispatch_round_customer_selection();

CREATE FUNCTION reject_dispatch_round_customer_selection_mutation()
RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    RAISE EXCEPTION 'dispatch customer selections are append-only';
END $fn$;
CREATE TRIGGER dispatch_round_customer_selections_immutable
    BEFORE UPDATE OR DELETE ON dispatch_round_customer_selections
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_round_customer_selection_mutation();
CREATE TRIGGER dispatch_round_customer_selections_no_truncate
    BEFORE TRUNCATE ON dispatch_round_customer_selections
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_round_customer_selection_mutation();
REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_round_customer_selections FROM PUBLIC;

CREATE FUNCTION validate_dispatch_candidate_evidence()
RETURNS trigger LANGUAGE plpgsql AS $fn$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM dispatch_rounds r
        JOIN orders o ON o.id=r.order_id
        WHERE r.id=NEW.round_id AND r.order_id=NEW.order_id
          AND o.tenant_id=NEW.tenant_id
          AND r.strategy_version=NEW.strategy_version
          AND r.strategy_config_id IS NOT DISTINCT FROM NEW.strategy_config_id
    ) THEN
        RAISE EXCEPTION 'candidate evidence must match its tenant-scoped immutable dispatch round';
    END IF;
    IF NEW.strategy_config_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM dispatch_strategy_configs c
        WHERE c.id=NEW.strategy_config_id AND c.tenant_id=NEW.tenant_id
          AND c.version=NEW.strategy_version
    ) THEN
        RAISE EXCEPTION 'candidate evidence must reference its exact strategy version';
    END IF;
    RETURN NEW;
END $fn$;
CREATE TRIGGER dispatch_round_candidate_evidence_insert_guard
    BEFORE INSERT ON dispatch_round_candidate_evidence
    FOR EACH ROW EXECUTE FUNCTION validate_dispatch_candidate_evidence();

CREATE FUNCTION reject_dispatch_candidate_evidence_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch candidate evidence is append-only';
END $$;
CREATE TRIGGER dispatch_round_candidate_evidence_immutable
    BEFORE UPDATE OR DELETE ON dispatch_round_candidate_evidence
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_candidate_evidence_mutation();
CREATE TRIGGER dispatch_round_candidate_evidence_no_truncate
    BEFORE TRUNCATE ON dispatch_round_candidate_evidence
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_candidate_evidence_mutation();
REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_round_candidate_evidence FROM PUBLIC;

-- An assignment can be released exactly once, but its original facts remain immutable.
ALTER TABLE dispatch_assignments ADD COLUMN released_at timestamptz;
ALTER TABLE dispatch_assignments DROP CONSTRAINT IF EXISTS dispatch_assignments_order_id_key;
CREATE UNIQUE INDEX dispatch_assignments_one_active_order_idx
    ON dispatch_assignments(order_id) WHERE released_at IS NULL;

ALTER TABLE provider_bookings DROP CONSTRAINT IF EXISTS provider_bookings_order_id_key;
CREATE UNIQUE INDEX provider_bookings_one_active_order_idx
    ON provider_bookings(order_id) WHERE status='booked';

CREATE TABLE dispatch_assignment_releases (
    id text PRIMARY KEY,
    assignment_id text NOT NULL UNIQUE REFERENCES dispatch_assignments(id) ON DELETE RESTRICT,
    booking_id text NOT NULL UNIQUE REFERENCES provider_bookings(id) ON DELETE RESTRICT,
    order_id text NOT NULL REFERENCES orders(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    provider_id text NOT NULL REFERENCES provider_profiles(id) ON DELETE RESTRICT,
    reason text NOT NULL CHECK (reason IN ('timeout','cancellation','delay')),
    reason_detail text NOT NULL CHECK (length(btrim(reason_detail)) BETWEEN 1 AND 500),
    released_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    released_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(order_id,assignment_id)
);
CREATE INDEX dispatch_assignment_releases_order_idx
    ON dispatch_assignment_releases(tenant_id,order_id,released_at);

CREATE FUNCTION validate_dispatch_assignment_release()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM dispatch_assignments a
        JOIN provider_bookings b ON b.order_id=a.order_id AND b.provider_id=a.provider_id
        JOIN orders o ON o.id=a.order_id
        WHERE a.id=NEW.assignment_id AND a.order_id=NEW.order_id
          AND a.provider_id=NEW.provider_id AND a.released_at IS NULL
          AND b.id=NEW.booking_id AND b.status='booked'
          AND o.tenant_id=NEW.tenant_id AND o.assigned_provider_id=NEW.provider_id
    ) THEN
        RAISE EXCEPTION 'assignment release must bind the active assignment and booking';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER dispatch_assignment_release_guard
    BEFORE INSERT ON dispatch_assignment_releases
    FOR EACH ROW EXECUTE FUNCTION validate_dispatch_assignment_release();

CREATE FUNCTION reject_dispatch_assignment_release_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dispatch assignment releases are append-only';
END $$;
CREATE TRIGGER dispatch_assignment_releases_immutable
    BEFORE UPDATE OR DELETE ON dispatch_assignment_releases
    FOR EACH ROW EXECUTE FUNCTION reject_dispatch_assignment_release_mutation();
CREATE TRIGGER dispatch_assignment_releases_no_truncate
    BEFORE TRUNCATE ON dispatch_assignment_releases
    FOR EACH STATEMENT EXECUTE FUNCTION reject_dispatch_assignment_release_mutation();
REVOKE UPDATE, DELETE, TRUNCATE ON dispatch_assignment_releases FROM PUBLIC;

CREATE OR REPLACE FUNCTION reject_dispatch_assignment_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN RAISE EXCEPTION 'dispatch assignments cannot be deleted'; END IF;
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.order_id IS DISTINCT FROM OLD.order_id
       OR NEW.provider_id IS DISTINCT FROM OLD.provider_id OR NEW.offer_id IS DISTINCT FROM OLD.offer_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'dispatch assignment facts are immutable';
    END IF;
    IF OLD.released_at IS NULL AND NEW.released_at IS NOT NULL
       AND EXISTS (
           SELECT 1 FROM dispatch_assignment_releases r
           WHERE r.assignment_id=OLD.id AND r.order_id=OLD.order_id
             AND r.provider_id=OLD.provider_id AND r.released_at=NEW.released_at
       ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'dispatch assignment may only be released by its durable release record';
END $$;

CREATE OR REPLACE FUNCTION guard_provider_booking_transition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'provider bookings cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.order_id IS DISTINCT FROM OLD.order_id OR NEW.start_at IS DISTINCT FROM OLD.start_at
       OR NEW.end_at IS DISTINCT FROM OLD.end_at OR NEW.timezone IS DISTINCT FROM OLD.timezone
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'provider booking reservation fields are immutable';
    END IF;
    IF OLD.status='booked' AND NEW.status='cancelled'
       AND (
           EXISTS(SELECT 1 FROM order_cancellations c WHERE c.order_id=OLD.order_id)
           OR EXISTS(
               SELECT 1 FROM dispatch_assignment_releases r
               WHERE r.booking_id=OLD.id AND r.order_id=OLD.order_id AND r.provider_id=OLD.provider_id
           )
       ) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'provider booking may only be released by cancellation or a durable dispatch release';
END $$;

CREATE OR REPLACE FUNCTION guard_order_provider_assignment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.assigned_provider_id IS DISTINCT FROM OLD.assigned_provider_id THEN
        IF OLD.assigned_provider_id IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM dispatch_assignment_releases r
            JOIN dispatch_assignments a ON a.id=r.assignment_id
            WHERE r.order_id=OLD.id AND r.provider_id=OLD.assigned_provider_id
              AND a.released_at=r.released_at
        ) THEN
            RAISE EXCEPTION 'provider reassignment requires a durable release record';
        END IF;
        IF NEW.assigned_provider_id IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM dispatch_assignments a
            WHERE a.order_id=OLD.id AND a.provider_id=NEW.assigned_provider_id
              AND a.released_at IS NULL
        ) THEN
            RAISE EXCEPTION 'new provider assignment requires an active dispatch assignment';
        END IF;
    END IF;
    RETURN NEW;
END $$;
