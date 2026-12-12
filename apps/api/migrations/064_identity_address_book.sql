-- IDENT-008 / IDENT-009 shared persistence and immutable order-address snapshots.
-- Provider assertions and raw address inputs are never stored as authentication material.
CREATE TABLE IF NOT EXISTS customer_addresses (
    id text PRIMARY KEY,
    identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    market_code text NOT NULL REFERENCES markets(code) ON DELETE RESTRICT,
    locale text NOT NULL,
    label text NOT NULL CHECK (length(btrim(label)) BETWEEN 1 AND 80),
    address_line1 text NOT NULL CHECK (length(btrim(address_line1)) BETWEEN 1 AND 200),
    address_line2 text NOT NULL DEFAULT '' CHECK (length(address_line2) <= 200),
    locality text NOT NULL CHECK (length(btrim(locality)) BETWEEN 1 AND 120),
    region text NOT NULL DEFAULT '' CHECK (length(region) <= 120),
    postal_code text NOT NULL DEFAULT '' CHECK (length(postal_code) <= 32),
    country_code char(2) NOT NULL CHECK (country_code ~ '^[A-Z]{2}$'),
    formatted_address text NOT NULL CHECK (length(btrim(formatted_address)) BETWEEN 1 AND 600),
    latitude double precision,
    longitude double precision,
    geocoder text,
    geocoder_version text,
    is_default boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (market_code ~ '^[A-Z]{2}        REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT,
    UNIQUE (id, identity_id, tenant_id, market_code, locale),
    CHECK ((latitude IS NULL) = (longitude IS NULL)),
    CHECK (latitude IS NULL OR (latitude BETWEEN -90 AND 90 AND latitude NOT IN ('Infinity'::float8, '-Infinity'::float8) AND latitude = latitude)),
    CHECK (longitude IS NULL OR (longitude BETWEEN -180 AND 180 AND longitude NOT IN ('Infinity'::float8, '-Infinity'::float8) AND longitude = longitude)),
    CHECK ((geocoder IS NULL) = (geocoder_version IS NULL)),
    CHECK (geocoder IS NULL OR (length(btrim(geocoder)) BETWEEN 1 AND 64 AND length(btrim(geocoder_version)) BETWEEN 1 AND 80))
);

-- A default is unique per identity/tenant/market, not per locale.
CREATE UNIQUE INDEX IF NOT EXISTS customer_addresses_one_default_per_market_idx
    ON customer_addresses(identity_id, tenant_id, market_code)
    WHERE is_default = true;
CREATE INDEX IF NOT EXISTS customer_addresses_owner_scope_idx
    ON customer_addresses(identity_id, tenant_id, market_code, locale, is_default DESC, created_at, id);

CREATE TABLE IF NOT EXISTS external_identity_links (
    provider text NOT NULL CHECK (provider IN ('apple','google','email')),
    provider_subject text NOT NULL CHECK (length(btrim(provider_subject)) BETWEEN 1 AND 255),
    phone_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, provider_subject)
);
CREATE INDEX IF NOT EXISTS external_identity_links_identity_idx
    ON external_identity_links(phone_identity_id, provider);

CREATE TABLE IF NOT EXISTS external_identity_link_nonces (
    identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    provider text NOT NULL CHECK (provider IN ('apple','google','email')),
    nonce_hash bytea NOT NULL CHECK (octet_length(nonce_hash) = 32),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > created_at),
    CHECK (consumed_at IS NULL OR consumed_at >= created_at)
);
CREATE UNIQUE INDEX IF NOT EXISTS external_identity_link_nonces_unique_idx
    ON external_identity_link_nonces(COALESCE(identity_id, ''), provider, nonce_hash);
CREATE INDEX IF NOT EXISTS external_identity_link_nonces_expiry_idx
    ON external_identity_link_nonces(expires_at)
    WHERE consumed_at IS NULL;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS saved_address_id text,
    ADD COLUMN IF NOT EXISTS order_address_snapshot jsonb,
    ADD COLUMN IF NOT EXISTS order_address_snapshot_at timestamptz;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_saved_address_id_fk'
          AND conrelid = 'orders'::regclass
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_saved_address_id_fk
            FOREIGN KEY (saved_address_id) REFERENCES customer_addresses(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_address_snapshot_shape'
          AND conrelid = 'orders'::regclass
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_address_snapshot_shape CHECK (
                (saved_address_id IS NULL AND order_address_snapshot IS NULL AND order_address_snapshot_at IS NULL)
                OR
                (saved_address_id IS NOT NULL AND jsonb_typeof(order_address_snapshot) = 'object'
                    AND order_address_snapshot_at IS NOT NULL)
            );
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS orders_saved_address_idx
    ON orders(saved_address_id) WHERE saved_address_id IS NOT NULL;

CREATE OR REPLACE FUNCTION guard_order_address_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    address_row customer_addresses%ROWTYPE;
    expected_snapshot jsonb;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.saved_address_id IS DISTINCT FROM OLD.saved_address_id
           OR NEW.order_address_snapshot IS DISTINCT FROM OLD.order_address_snapshot
           OR NEW.order_address_snapshot_at IS DISTINCT FROM OLD.order_address_snapshot_at THEN
            RAISE EXCEPTION 'order address snapshots are immutable';
        END IF;
        RETURN NEW;
    END IF;

    IF NEW.saved_address_id IS NULL THEN
        IF NEW.order_address_snapshot IS NOT NULL OR NEW.order_address_snapshot_at IS NOT NULL THEN
            RAISE EXCEPTION 'order address snapshot requires a saved address';
        END IF;
        RETURN NEW;
    END IF;

    SELECT * INTO address_row
    FROM customer_addresses
    WHERE id = NEW.saved_address_id
    FOR KEY SHARE;

    IF NOT FOUND
       OR address_row.identity_id <> NEW.customer_id
       OR address_row.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR address_row.market_code <> NEW.country_code::text THEN
        RAISE EXCEPTION 'saved address must belong to the order customer, tenant and market';
    END IF;

    expected_snapshot := jsonb_build_object(
        'id', address_row.id,
        'label', address_row.label,
        'address_line1', address_row.address_line1,
        'address_line2', address_row.address_line2,
        'locality', address_row.locality,
        'region', address_row.region,
        'postal_code', address_row.postal_code,
        'country_code', address_row.country_code,
        'formatted_address', address_row.formatted_address,
        'latitude', address_row.latitude,
        'longitude', address_row.longitude
    );

    IF NEW.order_address_snapshot IS DISTINCT FROM expected_snapshot
       OR NEW.order_address_snapshot_at IS NULL THEN
        RAISE EXCEPTION 'order address snapshot must match the selected saved address';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS orders_address_snapshot_guard ON orders;
CREATE TRIGGER orders_address_snapshot_guard
BEFORE INSERT OR UPDATE ON orders
FOR EACH ROW EXECUTE FUNCTION guard_order_address_snapshot();
 AND market_code = country_code::text),
    FOREIGN KEY (market_code, locale)
        REFERENCES market_locales(market_code, locale) ON DELETE RESTRICT,
    UNIQUE (id, identity_id, tenant_id, market_code, locale),
    CHECK ((latitude IS NULL) = (longitude IS NULL)),
    CHECK (latitude IS NULL OR (latitude BETWEEN -90 AND 90 AND latitude NOT IN ('Infinity'::float8, '-Infinity'::float8) AND latitude = latitude)),
    CHECK (longitude IS NULL OR (longitude BETWEEN -180 AND 180 AND longitude NOT IN ('Infinity'::float8, '-Infinity'::float8) AND longitude = longitude)),
    CHECK ((geocoder IS NULL) = (geocoder_version IS NULL)),
    CHECK (geocoder IS NULL OR (length(btrim(geocoder)) BETWEEN 1 AND 64 AND length(btrim(geocoder_version)) BETWEEN 1 AND 80))
);

-- A default is unique per identity/tenant/market, not per locale.
CREATE UNIQUE INDEX IF NOT EXISTS customer_addresses_one_default_per_market_idx
    ON customer_addresses(identity_id, tenant_id, market_code)
    WHERE is_default = true;
CREATE INDEX IF NOT EXISTS customer_addresses_owner_scope_idx
    ON customer_addresses(identity_id, tenant_id, market_code, locale, is_default DESC, created_at, id);

CREATE TABLE IF NOT EXISTS external_identity_links (
    provider text NOT NULL CHECK (provider IN ('apple','google','email')),
    provider_subject text NOT NULL CHECK (length(btrim(provider_subject)) BETWEEN 1 AND 255),
    phone_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, provider_subject)
);
CREATE INDEX IF NOT EXISTS external_identity_links_identity_idx
    ON external_identity_links(phone_identity_id, provider);

CREATE TABLE IF NOT EXISTS external_identity_link_nonces (
    identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    provider text NOT NULL CHECK (provider IN ('apple','google','email')),
    nonce_hash bytea NOT NULL CHECK (octet_length(nonce_hash) = 32),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > created_at),
    CHECK (consumed_at IS NULL OR consumed_at >= created_at)
);
CREATE UNIQUE INDEX IF NOT EXISTS external_identity_link_nonces_unique_idx
    ON external_identity_link_nonces(COALESCE(identity_id, ''), provider, nonce_hash);
CREATE INDEX IF NOT EXISTS external_identity_link_nonces_expiry_idx
    ON external_identity_link_nonces(expires_at)
    WHERE consumed_at IS NULL;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS saved_address_id text,
    ADD COLUMN IF NOT EXISTS order_address_snapshot jsonb,
    ADD COLUMN IF NOT EXISTS order_address_snapshot_at timestamptz;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_saved_address_id_fk'
          AND conrelid = 'orders'::regclass
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_saved_address_id_fk
            FOREIGN KEY (saved_address_id) REFERENCES customer_addresses(id) ON DELETE RESTRICT;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'orders_address_snapshot_shape'
          AND conrelid = 'orders'::regclass
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_address_snapshot_shape CHECK (
                (saved_address_id IS NULL AND order_address_snapshot IS NULL AND order_address_snapshot_at IS NULL)
                OR
                (saved_address_id IS NOT NULL AND jsonb_typeof(order_address_snapshot) = 'object'
                    AND order_address_snapshot_at IS NOT NULL)
            );
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS orders_saved_address_idx
    ON orders(saved_address_id) WHERE saved_address_id IS NOT NULL;

CREATE OR REPLACE FUNCTION guard_order_address_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    address_row customer_addresses%ROWTYPE;
    expected_snapshot jsonb;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF NEW.saved_address_id IS DISTINCT FROM OLD.saved_address_id
           OR NEW.order_address_snapshot IS DISTINCT FROM OLD.order_address_snapshot
           OR NEW.order_address_snapshot_at IS DISTINCT FROM OLD.order_address_snapshot_at THEN
            RAISE EXCEPTION 'order address snapshots are immutable';
        END IF;
        RETURN NEW;
    END IF;

    IF NEW.saved_address_id IS NULL THEN
        IF NEW.order_address_snapshot IS NOT NULL OR NEW.order_address_snapshot_at IS NOT NULL THEN
            RAISE EXCEPTION 'order address snapshot requires a saved address';
        END IF;
        RETURN NEW;
    END IF;

    SELECT * INTO address_row
    FROM customer_addresses
    WHERE id = NEW.saved_address_id
    FOR KEY SHARE;

    IF NOT FOUND
       OR address_row.identity_id <> NEW.customer_id
       OR address_row.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR address_row.market_code <> NEW.country_code::text THEN
        RAISE EXCEPTION 'saved address must belong to the order customer, tenant and market';
    END IF;

    expected_snapshot := jsonb_build_object(
        'id', address_row.id,
        'label', address_row.label,
        'address_line1', address_row.address_line1,
        'address_line2', address_row.address_line2,
        'locality', address_row.locality,
        'region', address_row.region,
        'postal_code', address_row.postal_code,
        'country_code', address_row.country_code,
        'formatted_address', address_row.formatted_address,
        'latitude', address_row.latitude,
        'longitude', address_row.longitude
    );

    IF NEW.order_address_snapshot IS DISTINCT FROM expected_snapshot
       OR NEW.order_address_snapshot_at IS NULL THEN
        RAISE EXCEPTION 'order address snapshot must match the selected saved address';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS orders_address_snapshot_guard ON orders;
CREATE TRIGGER orders_address_snapshot_guard
BEFORE INSERT OR UPDATE ON orders
FOR EACH ROW EXECUTE FUNCTION guard_order_address_snapshot();
