-- PRICE-004: immutable service package versions and customer-authorized subscriptions.
-- This migration persists commercial snapshots and audit intent only; it does not
-- authorize or execute payment-provider operations or ledger postings.

CREATE TABLE IF NOT EXISTS service_packages (
    id text PRIMARY KEY,
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    price_menu_id text NOT NULL REFERENCES service_price_menus(id) ON DELETE RESTRICT,
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (market_code, price_menu_id),
    UNIQUE (id, market_code)
);

CREATE TABLE IF NOT EXISTS service_package_versions (
    id text PRIMARY KEY,
    package_id text NOT NULL REFERENCES service_packages(id) ON DELETE RESTRICT,
    version_no integer NOT NULL CHECK (version_no > 0),
    price_version_id text NOT NULL REFERENCES service_price_versions(id) ON DELETE RESTRICT,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    billing_interval_unit text NOT NULL CHECK (billing_interval_unit IN ('day','week','month','year')),
    billing_interval_count integer NOT NULL CHECK (billing_interval_count BETWEEN 1 AND 365),
    entitlements jsonb NOT NULL CHECK (
        jsonb_typeof(entitlements) = 'array'
        AND octet_length(entitlements::text) <= 16384
    ),
    content_sha256 bytea NOT NULL CHECK (octet_length(content_sha256) = 32),
    status text NOT NULL CHECK (status IN ('draft','published')),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    published_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    UNIQUE (package_id, version_no),
    UNIQUE (id, package_id),
    CHECK (
        (status = 'draft' AND published_by_identity_id IS NULL AND published_at IS NULL)
        OR
        (status = 'published' AND published_by_identity_id IS NOT NULL AND published_at IS NOT NULL)
    )
);

CREATE INDEX IF NOT EXISTS service_package_versions_package_idx
    ON service_package_versions(package_id, version_no DESC);
CREATE INDEX IF NOT EXISTS service_package_versions_price_idx
    ON service_package_versions(price_version_id);

CREATE TABLE IF NOT EXISTS service_package_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (tenant_id = 'platform'),
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    command_type text NOT NULL CHECK (command_type IN ('create_package','create_version','update_version','publish_version')),
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash) = 32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    package_id text NOT NULL REFERENCES service_packages(id) ON DELETE RESTRICT,
    package_version_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (package_version_id, package_id)
        REFERENCES service_package_versions(id, package_id) ON DELETE RESTRICT,
    CHECK (
        (command_type = 'create_package' AND package_version_id IS NULL)
        OR (command_type <> 'create_package' AND package_version_id IS NOT NULL)
    ),
    UNIQUE (tenant_id, actor_identity_id, command_type, idempotency_key_hash)
);

CREATE INDEX IF NOT EXISTS service_package_commands_package_idx
    ON service_package_commands(package_id, created_at, id);

CREATE OR REPLACE FUNCTION guard_service_package_version() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    package_market text;
    package_menu text;
    price_menu text;
    price_amount bigint;
    price_currency text;
    market_currency text;
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status <> 'draft' THEN
        RAISE EXCEPTION 'service package versions must be created as drafts';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'service package versions cannot be deleted';
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF OLD.status = 'published' THEN
            RAISE EXCEPTION 'published service package versions are immutable';
        END IF;
        IF OLD.id IS DISTINCT FROM NEW.id
           OR OLD.package_id IS DISTINCT FROM NEW.package_id
           OR OLD.version_no IS DISTINCT FROM NEW.version_no
           OR OLD.created_by_identity_id IS DISTINCT FROM NEW.created_by_identity_id
           OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
            RAISE EXCEPTION 'service package version identity is immutable';
        END IF;
        IF OLD.status = 'draft' AND NEW.status = 'published'
           AND (OLD.price_version_id IS DISTINCT FROM NEW.price_version_id
             OR OLD.amount_minor IS DISTINCT FROM NEW.amount_minor
             OR OLD.currency IS DISTINCT FROM NEW.currency
             OR OLD.billing_interval_unit IS DISTINCT FROM NEW.billing_interval_unit
             OR OLD.billing_interval_count IS DISTINCT FROM NEW.billing_interval_count
             OR OLD.entitlements IS DISTINCT FROM NEW.entitlements
             OR OLD.content_sha256 IS DISTINCT FROM NEW.content_sha256) THEN
            RAISE EXCEPTION 'package content must be finalized before publication';
        END IF;
        IF NEW.status NOT IN ('draft','published')
           OR (OLD.status = 'published')
           OR (OLD.status = 'draft' AND NEW.status NOT IN ('draft','published')) THEN
            RAISE EXCEPTION 'invalid service package version lifecycle';
        END IF;
    END IF;

    SELECT p.market_code, p.price_menu_id, pv.menu_id, pv.amount_minor, pv.currency, m.currency
      INTO package_market, package_menu, price_menu, price_amount, price_currency, market_currency
      FROM service_packages p
      JOIN service_price_versions pv ON pv.id = NEW.price_version_id
      JOIN markets m ON m.code = p.market_code
     WHERE p.id = NEW.package_id;

    IF NOT FOUND
       OR package_menu IS DISTINCT FROM price_menu
       OR price_amount IS DISTINCT FROM NEW.amount_minor
       OR price_currency IS DISTINCT FROM NEW.currency
       OR market_currency IS DISTINCT FROM NEW.currency THEN
        RAISE EXCEPTION 'package version must snapshot a matching price version and market currency';
    END IF;

    IF NEW.status = 'draft' AND (NEW.published_by_identity_id IS NOT NULL OR NEW.published_at IS NOT NULL) THEN
        RAISE EXCEPTION 'draft package version cannot have publication metadata';
    END IF;
    IF NEW.status = 'published' AND (NEW.published_by_identity_id IS NULL OR NEW.published_at IS NULL) THEN
        RAISE EXCEPTION 'published package version requires publication metadata';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS service_package_versions_guard ON service_package_versions;
CREATE TRIGGER service_package_versions_guard
BEFORE INSERT OR UPDATE OR DELETE ON service_package_versions
FOR EACH ROW EXECUTE FUNCTION guard_service_package_version();

CREATE OR REPLACE FUNCTION reject_service_package_mutation() RETURNS trigger LANGUAGE plpgsql AS $package_mutation$
BEGIN
    RAISE EXCEPTION 'service package identities are immutable';
END $package_mutation$;
CREATE OR REPLACE FUNCTION reject_service_package_command_mutation() RETURNS trigger LANGUAGE plpgsql AS $package$
BEGIN
    RAISE EXCEPTION 'service package command records are append-only';
END $package$;
DROP TRIGGER IF EXISTS service_package_commands_immutable ON service_package_commands;
CREATE TRIGGER service_package_commands_immutable
BEFORE UPDATE OR DELETE ON service_package_commands
FOR EACH ROW EXECUTE FUNCTION reject_service_package_command_mutation();
DROP TRIGGER IF EXISTS service_package_commands_no_truncate ON service_package_commands;
CREATE TRIGGER service_package_commands_no_truncate
BEFORE TRUNCATE ON service_package_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_package_command_mutation();
DROP TRIGGER IF EXISTS service_packages_immutable ON service_packages;
CREATE TRIGGER service_packages_immutable
BEFORE UPDATE OR DELETE ON service_packages
FOR EACH ROW EXECUTE FUNCTION reject_service_package_mutation();
DROP TRIGGER IF EXISTS service_packages_no_truncate ON service_packages;
CREATE TRIGGER service_packages_no_truncate
BEFORE TRUNCATE ON service_packages
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_package_mutation();
DROP TRIGGER IF EXISTS service_package_versions_no_truncate ON service_package_versions;
CREATE TRIGGER service_package_versions_no_truncate
BEFORE TRUNCATE ON service_package_versions
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_package_mutation();

CREATE TABLE IF NOT EXISTS service_subscriptions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    customer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    package_version_id text NOT NULL REFERENCES service_package_versions(id) ON DELETE RESTRICT,
    state text NOT NULL CHECK (state IN ('pending_approval','active','paused','rejected','expired','cancelled')),
    approval_expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, tenant_id),
    CHECK (approval_expires_at > created_at)
);

CREATE INDEX IF NOT EXISTS service_subscriptions_customer_idx
    ON service_subscriptions(tenant_id, customer_identity_id, created_at DESC);
CREATE INDEX IF NOT EXISTS service_subscriptions_active_idx
    ON service_subscriptions(tenant_id, customer_identity_id, id)
    WHERE state = 'active';

CREATE TABLE IF NOT EXISTS service_subscription_snapshots (
    id text PRIMARY KEY,
    subscription_id text NOT NULL UNIQUE,
    tenant_id text NOT NULL,
    customer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    package_id text NOT NULL,
    package_version_id text NOT NULL,
    price_version_id text NOT NULL REFERENCES service_price_versions(id) ON DELETE RESTRICT,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    billing_interval_unit text NOT NULL CHECK (billing_interval_unit IN ('day','week','month','year')),
    billing_interval_count integer NOT NULL CHECK (billing_interval_count BETWEEN 1 AND 365),
    entitlements jsonb NOT NULL CHECK (
        jsonb_typeof(entitlements) = 'array'
        AND octet_length(entitlements::text) <= 16384
    ),
    snapshot_sha256 bytea NOT NULL CHECK (octet_length(snapshot_sha256) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    FOREIGN KEY (package_version_id, package_id)
        REFERENCES service_package_versions(id, package_id) ON DELETE RESTRICT
);

CREATE OR REPLACE FUNCTION validate_service_subscription_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_tenant text;
    subscription_customer text;
    subscription_version text;
    version_package text;
    version_price text;
    version_amount bigint;
    version_currency text;
    version_interval_unit text;
    version_interval_count integer;
    version_entitlements jsonb;
    version_hash bytea;
    version_status text;
BEGIN
    SELECT s.tenant_id, s.customer_identity_id, s.package_version_id,
           pv.package_id, pv.price_version_id, pv.amount_minor, pv.currency,
           pv.billing_interval_unit, pv.billing_interval_count, pv.entitlements,
           pv.content_sha256, pv.status
      INTO subscription_tenant, subscription_customer, subscription_version,
           version_package, version_price, version_amount, version_currency,
           version_interval_unit, version_interval_count, version_entitlements,
           version_hash, version_status
      FROM service_subscriptions s
      JOIN service_package_versions pv ON pv.id = s.package_version_id
     WHERE s.id = NEW.subscription_id;

    IF NOT FOUND
       OR subscription_tenant IS DISTINCT FROM NEW.tenant_id
       OR subscription_customer IS DISTINCT FROM NEW.customer_identity_id
       OR subscription_version IS DISTINCT FROM NEW.package_version_id
       OR version_package IS DISTINCT FROM NEW.package_id
       OR version_price IS DISTINCT FROM NEW.price_version_id
       OR version_amount IS DISTINCT FROM NEW.amount_minor
       OR version_currency IS DISTINCT FROM NEW.currency
       OR version_interval_unit IS DISTINCT FROM NEW.billing_interval_unit
       OR version_interval_count IS DISTINCT FROM NEW.billing_interval_count
       OR version_entitlements IS DISTINCT FROM NEW.entitlements
       OR version_hash IS DISTINCT FROM NEW.snapshot_sha256
       OR version_status <> 'published' THEN
        RAISE EXCEPTION 'subscription snapshot must exactly match a published package version';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS service_subscription_snapshots_validate ON service_subscription_snapshots;
CREATE TRIGGER service_subscription_snapshots_validate
BEFORE INSERT ON service_subscription_snapshots
FOR EACH ROW EXECUTE FUNCTION validate_service_subscription_snapshot();

CREATE OR REPLACE FUNCTION reject_service_subscription_snapshot_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'service subscription snapshots are immutable';
END $$;
DROP TRIGGER IF EXISTS service_subscription_snapshots_immutable ON service_subscription_snapshots;
CREATE TRIGGER service_subscription_snapshots_immutable
BEFORE UPDATE OR DELETE ON service_subscription_snapshots
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_snapshot_mutation();
DROP TRIGGER IF EXISTS service_subscription_snapshots_no_truncate ON service_subscription_snapshots;
CREATE TRIGGER service_subscription_snapshots_no_truncate
BEFORE TRUNCATE ON service_subscription_snapshots
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_snapshot_mutation();

CREATE TABLE IF NOT EXISTS service_subscription_commands (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    actor_kind text NOT NULL CHECK (actor_kind IN ('customer','operator','system')),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    command_type text NOT NULL CHECK (command_type IN ('enroll','approve','reject','pause','resume','cancel','expire')),
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash) = 32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    subscription_id text NOT NULL,
    result_state text NOT NULL CHECK (result_state IN ('pending_approval','active','paused','rejected','expired','cancelled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    CHECK (
        (actor_kind = 'system' AND actor_identity_id IS NULL)
        OR (actor_kind <> 'system' AND actor_identity_id IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS service_subscription_commands_idempotency_idx
    ON service_subscription_commands(tenant_id, actor_kind, COALESCE(actor_identity_id,''), command_type, idempotency_key_hash);
CREATE INDEX IF NOT EXISTS service_subscription_commands_subscription_idx
    ON service_subscription_commands(subscription_id, created_at, id);

CREATE TABLE IF NOT EXISTS service_subscription_transitions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    subscription_id text NOT NULL,
    command_id text NOT NULL UNIQUE REFERENCES service_subscription_commands(id) ON DELETE RESTRICT,
    from_state text NOT NULL CHECK (from_state IN ('pending_approval','active','paused')),
    to_state text NOT NULL CHECK (to_state IN ('active','paused','rejected','expired','cancelled')),
    actor_kind text NOT NULL CHECK (actor_kind IN ('customer','operator','system')),
    actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    actor_role text NOT NULL CHECK (actor_role IN ('customer','operator','system')),
    reason text NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    CHECK (
        (actor_kind = 'system' AND actor_identity_id IS NULL AND actor_role = 'system')
        OR (actor_kind <> 'system' AND actor_identity_id IS NOT NULL AND actor_role = actor_kind)
    )
);

CREATE INDEX IF NOT EXISTS service_subscription_transitions_history_idx
    ON service_subscription_transitions(subscription_id, created_at, id);

ALTER TABLE service_subscriptions
    ADD COLUMN IF NOT EXISTS last_transition_id text;

DO $migration$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conname = 'service_subscriptions_last_transition_fk'
           AND conrelid = 'service_subscriptions'::regclass
    ) THEN
        ALTER TABLE service_subscriptions
            ADD CONSTRAINT service_subscriptions_last_transition_fk
            FOREIGN KEY (last_transition_id)
            REFERENCES service_subscription_transitions(id) ON DELETE RESTRICT;
    END IF;
END $migration$;

CREATE TABLE IF NOT EXISTS service_subscription_approvals (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    subscription_id text NOT NULL UNIQUE,
    customer_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    decision text NOT NULL CHECK (decision IN ('approved','rejected')),
    snapshot_sha256 bytea NOT NULL CHECK (octet_length(snapshot_sha256) = 32),
    reason text NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT
);

CREATE OR REPLACE FUNCTION validate_service_subscription_approval() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_customer text;
    snapshot_hash bytea;
    subscription_state text;
    approval_expires_at timestamptz;
BEGIN
    SELECT s.customer_identity_id, snap.snapshot_sha256, s.state, s.approval_expires_at
      INTO subscription_customer, snapshot_hash, subscription_state, approval_expires_at
      FROM service_subscriptions s
      JOIN service_subscription_snapshots snap ON snap.subscription_id = s.id
     WHERE s.id = NEW.subscription_id AND s.tenant_id = NEW.tenant_id
     FOR SHARE OF s, snap;
    IF NOT FOUND
       OR subscription_customer IS DISTINCT FROM NEW.customer_identity_id
       OR snapshot_hash IS DISTINCT FROM NEW.snapshot_sha256
       OR subscription_state <> 'pending_approval'
       OR NEW.created_at >= approval_expires_at
       OR NOT EXISTS (
            SELECT 1 FROM identity_memberships m
            WHERE m.identity_id = NEW.customer_identity_id AND m.tenant_id = NEW.tenant_id
              AND m.role = 'customer' AND m.status = 'active'
       ) THEN
        RAISE EXCEPTION 'subscription approval must match its pending customer snapshot';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS service_subscription_approvals_validate ON service_subscription_approvals;
CREATE TRIGGER service_subscription_approvals_validate
BEFORE INSERT ON service_subscription_approvals
FOR EACH ROW EXECUTE FUNCTION validate_service_subscription_approval();

CREATE TABLE IF NOT EXISTS service_subscription_billing_intents (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    requested_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    subscription_id text NOT NULL,
    period_start timestamptz NOT NULL,
    period_end timestamptz NOT NULL,
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    currency char(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    idempotency_key_hash bytea NOT NULL CHECK (octet_length(idempotency_key_hash) = 32),
    request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (subscription_id, tenant_id)
        REFERENCES service_subscriptions(id, tenant_id) ON DELETE RESTRICT,
    CHECK (period_end > period_start),
    UNIQUE (subscription_id, period_start, period_end)
);

CREATE UNIQUE INDEX IF NOT EXISTS service_subscription_billing_intents_idempotency_idx
    ON service_subscription_billing_intents(tenant_id, requested_by_identity_id, idempotency_key_hash);
CREATE INDEX IF NOT EXISTS service_subscription_billing_intents_subscription_idx
    ON service_subscription_billing_intents(subscription_id, period_start);

CREATE OR REPLACE FUNCTION validate_service_subscription_billing_intent() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    subscription_state text;
    snapshot_amount bigint;
    snapshot_currency text;
    subscription_customer text;
BEGIN
    SELECT s.state, snap.amount_minor, snap.currency, s.customer_identity_id
      INTO subscription_state, snapshot_amount, snapshot_currency, subscription_customer
      FROM service_subscriptions s
      JOIN service_subscription_snapshots snap ON snap.subscription_id = s.id
     WHERE s.id = NEW.subscription_id AND s.tenant_id = NEW.tenant_id
     FOR SHARE OF s, snap;
    IF NOT FOUND
       OR subscription_state <> 'active'
       OR snapshot_amount IS DISTINCT FROM NEW.amount_minor
       OR snapshot_currency IS DISTINCT FROM NEW.currency
       OR subscription_customer IS DISTINCT FROM NEW.requested_by_identity_id
       OR NOT EXISTS (
            SELECT 1 FROM identity_memberships m
            WHERE m.identity_id = NEW.requested_by_identity_id AND m.tenant_id = NEW.tenant_id
              AND m.role = 'customer' AND m.status = 'active'
       ) THEN
        RAISE EXCEPTION 'billing intent must match an active subscription snapshot';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS service_subscription_billing_intents_validate ON service_subscription_billing_intents;
CREATE TRIGGER service_subscription_billing_intents_validate
BEFORE INSERT ON service_subscription_billing_intents
FOR EACH ROW EXECUTE FUNCTION validate_service_subscription_billing_intent();

CREATE TABLE IF NOT EXISTS service_subscription_billing_outcomes (
    id text PRIMARY KEY,
    intent_id text NOT NULL REFERENCES service_subscription_billing_intents(id) ON DELETE RESTRICT,
    sequence_no integer NOT NULL CHECK (sequence_no > 0),
    outcome text NOT NULL CHECK (outcome IN ('unknown','succeeded','failed','cancelled')),
    reason_code text NOT NULL CHECK (length(btrim(reason_code)) BETWEEN 1 AND 80),
    source_kind text NOT NULL CHECK (source_kind IN ('offline_fake','system_reconciliation')),
    source_actor_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    evidence_sha256 bytea CHECK (evidence_sha256 IS NULL OR octet_length(evidence_sha256) = 32),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (intent_id, sequence_no)
);

CREATE OR REPLACE FUNCTION validate_service_subscription_transition() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    command_tenant text;
    command_subscription text;
    command_actor_kind text;
    command_actor_id text;
    command_type text;
    command_result_state text;
BEGIN
    SELECT tenant_id, subscription_id, actor_kind, actor_identity_id, command_type, result_state
      INTO command_tenant, command_subscription, command_actor_kind, command_actor_id, command_type, command_result_state
      FROM service_subscription_commands
     WHERE id = NEW.command_id;
    IF NOT FOUND
       OR command_tenant IS DISTINCT FROM NEW.tenant_id
       OR command_subscription IS DISTINCT FROM NEW.subscription_id
       OR command_actor_kind IS DISTINCT FROM NEW.actor_kind
       OR command_actor_id IS DISTINCT FROM NEW.actor_identity_id
       OR command_result_state IS DISTINCT FROM NEW.to_state
       OR (command_type = 'approve' AND NEW.to_state <> 'active')
       OR (command_type = 'reject' AND NEW.to_state <> 'rejected')
       OR (command_type = 'pause' AND NEW.to_state <> 'paused')
       OR (command_type = 'resume' AND NEW.to_state <> 'active')
       OR (command_type = 'cancel' AND NEW.to_state <> 'cancelled')
       OR (command_type = 'expire' AND NEW.to_state <> 'expired')
       OR (NEW.actor_kind = 'customer' AND NOT EXISTS (
            SELECT 1 FROM identity_memberships m
            WHERE m.identity_id = NEW.actor_identity_id AND m.tenant_id = NEW.tenant_id
              AND m.role = 'customer' AND m.status = 'active'
       )) THEN
        RAISE EXCEPTION 'subscription transition must match its command';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS service_subscription_transitions_validate ON service_subscription_transitions;
CREATE TRIGGER service_subscription_transitions_validate
BEFORE INSERT ON service_subscription_transitions
FOR EACH ROW EXECUTE FUNCTION validate_service_subscription_transition();

CREATE OR REPLACE FUNCTION guard_service_subscription_state() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    transition_exists boolean;
    approval_exists boolean;
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.state <> 'pending_approval' OR NEW.last_transition_id IS NOT NULL THEN
            RAISE EXCEPTION 'new service subscriptions must begin pending approval';
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF OLD.id IS DISTINCT FROM NEW.id
           OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
           OR OLD.customer_identity_id IS DISTINCT FROM NEW.customer_identity_id
           OR OLD.package_version_id IS DISTINCT FROM NEW.package_version_id
           OR OLD.approval_expires_at IS DISTINCT FROM NEW.approval_expires_at
           OR OLD.created_at IS DISTINCT FROM NEW.created_at THEN
            RAISE EXCEPTION 'subscription identity and approval snapshot are immutable';
        END IF;
        IF NEW.state IS DISTINCT FROM OLD.state THEN
            IF NOT (
                (OLD.state = 'pending_approval' AND NEW.state IN ('active','rejected','expired','cancelled'))
                OR (OLD.state = 'active' AND NEW.state IN ('paused','cancelled'))
                OR (OLD.state = 'paused' AND NEW.state IN ('active','cancelled'))
            ) THEN
                RAISE EXCEPTION 'invalid service subscription state transition';
            END IF;
            IF NEW.last_transition_id IS NULL
               OR NEW.last_transition_id IS NOT DISTINCT FROM OLD.last_transition_id THEN
                RAISE EXCEPTION 'subscription state change requires a new immutable transition record';
            END IF;
            SELECT EXISTS (
                SELECT 1 FROM service_subscription_transitions t
                 WHERE t.id = NEW.last_transition_id
                   AND t.subscription_id = OLD.id
                   AND t.tenant_id = OLD.tenant_id
                   AND t.from_state = OLD.state
                   AND t.to_state = NEW.state
            ) INTO transition_exists;
            IF NOT transition_exists THEN
                RAISE EXCEPTION 'subscription state change requires its exact immutable transition record';
            END IF;
            IF OLD.state = 'pending_approval' AND NEW.state IN ('active','rejected') THEN
                SELECT EXISTS (
                    SELECT 1 FROM service_subscription_approvals a
                     WHERE a.subscription_id = OLD.id
                       AND a.tenant_id = OLD.tenant_id
                       AND a.customer_identity_id = OLD.customer_identity_id
                       AND a.decision = CASE WHEN NEW.state = 'active' THEN 'approved' ELSE 'rejected' END
                ) INTO approval_exists;
                IF NOT approval_exists THEN
                    RAISE EXCEPTION 'approval or rejection state requires its immutable customer decision';
                END IF;
            END IF;
        ELSE
            IF NEW.last_transition_id IS DISTINCT FROM OLD.last_transition_id THEN
                RAISE EXCEPTION 'subscription transition reference is immutable without a state change';
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS service_subscriptions_state_guard ON service_subscriptions;
CREATE TRIGGER service_subscriptions_state_guard
BEFORE INSERT OR UPDATE ON service_subscriptions
FOR EACH ROW EXECUTE FUNCTION guard_service_subscription_state();

CREATE OR REPLACE FUNCTION reject_service_subscription_append_only_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% records are append-only', TG_TABLE_NAME;
END $$;

DROP TRIGGER IF EXISTS service_package_commands_immutable ON service_package_commands;
CREATE TRIGGER service_package_commands_immutable
BEFORE UPDATE OR DELETE ON service_package_commands
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_package_commands_no_truncate ON service_package_commands;
CREATE TRIGGER service_package_commands_no_truncate
BEFORE TRUNCATE ON service_package_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

DROP TRIGGER IF EXISTS service_subscriptions_no_delete ON service_subscriptions;
CREATE TRIGGER service_subscriptions_no_delete
BEFORE DELETE ON service_subscriptions
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscriptions_no_truncate ON service_subscriptions;
CREATE TRIGGER service_subscriptions_no_truncate
BEFORE TRUNCATE ON service_subscriptions
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

DROP TRIGGER IF EXISTS service_subscription_commands_immutable ON service_subscription_commands;
CREATE TRIGGER service_subscription_commands_immutable
BEFORE UPDATE OR DELETE ON service_subscription_commands
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscription_commands_no_truncate ON service_subscription_commands;
CREATE TRIGGER service_subscription_commands_no_truncate
BEFORE TRUNCATE ON service_subscription_commands
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

DROP TRIGGER IF EXISTS service_subscription_transitions_immutable ON service_subscription_transitions;
CREATE TRIGGER service_subscription_transitions_immutable
BEFORE UPDATE OR DELETE ON service_subscription_transitions
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscription_transitions_no_truncate ON service_subscription_transitions;
CREATE TRIGGER service_subscription_transitions_no_truncate
BEFORE TRUNCATE ON service_subscription_transitions
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

DROP TRIGGER IF EXISTS service_subscription_approvals_immutable ON service_subscription_approvals;
CREATE TRIGGER service_subscription_approvals_immutable
BEFORE UPDATE OR DELETE ON service_subscription_approvals
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscription_approvals_no_truncate ON service_subscription_approvals;
CREATE TRIGGER service_subscription_approvals_no_truncate
BEFORE TRUNCATE ON service_subscription_approvals
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

DROP TRIGGER IF EXISTS service_subscription_billing_intents_immutable ON service_subscription_billing_intents;
CREATE TRIGGER service_subscription_billing_intents_immutable
BEFORE UPDATE OR DELETE ON service_subscription_billing_intents
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscription_billing_intents_no_truncate ON service_subscription_billing_intents;
CREATE TRIGGER service_subscription_billing_intents_no_truncate
BEFORE TRUNCATE ON service_subscription_billing_intents
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

DROP TRIGGER IF EXISTS service_subscription_billing_outcomes_immutable ON service_subscription_billing_outcomes;
CREATE TRIGGER service_subscription_billing_outcomes_immutable
BEFORE UPDATE OR DELETE ON service_subscription_billing_outcomes
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscription_billing_outcomes_no_truncate ON service_subscription_billing_outcomes;
CREATE TRIGGER service_subscription_billing_outcomes_no_truncate
BEFORE TRUNCATE ON service_subscription_billing_outcomes
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();

CREATE OR REPLACE FUNCTION validate_service_subscription_billing_outcome() RETURNS trigger LANGUAGE plpgsql AS $function$
DECLARE
    previous_sequence integer;
    previous_outcome text;
BEGIN
    PERFORM 1 FROM service_subscription_billing_intents WHERE id = NEW.intent_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'billing outcome requires a known billing intent';
    END IF;
    SELECT sequence_no, outcome
      INTO previous_sequence, previous_outcome
      FROM service_subscription_billing_outcomes
     WHERE intent_id = NEW.intent_id
     ORDER BY sequence_no DESC
     LIMIT 1;
    IF NOT FOUND THEN
        IF NEW.sequence_no <> 1 THEN
            RAISE EXCEPTION 'first billing outcome sequence must be one';
        END IF;
    ELSE
        IF previous_outcome IN ('succeeded','failed','cancelled')
           OR NEW.sequence_no <> previous_sequence + 1 THEN
            RAISE EXCEPTION 'billing outcome sequence is terminal or out of order';
        END IF;
    END IF;
    RETURN NEW;
END $function$;

DROP TRIGGER IF EXISTS service_subscription_billing_outcomes_validate ON service_subscription_billing_outcomes;
CREATE TRIGGER service_subscription_billing_outcomes_validate
BEFORE INSERT ON service_subscription_billing_outcomes
FOR EACH ROW EXECUTE FUNCTION validate_service_subscription_billing_outcome();

DROP TRIGGER IF EXISTS service_subscriptions_no_delete ON service_subscriptions;
CREATE TRIGGER service_subscriptions_no_delete
BEFORE DELETE ON service_subscriptions
FOR EACH ROW EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
DROP TRIGGER IF EXISTS service_subscriptions_no_truncate ON service_subscriptions;
CREATE TRIGGER service_subscriptions_no_truncate
BEFORE TRUNCATE ON service_subscriptions
FOR EACH STATEMENT EXECUTE FUNCTION reject_service_subscription_append_only_mutation();
