-- Provider-owned service-area lifecycle. Legacy rows are deliberately not
-- assigned a market: their historical country/service-area tuple is not proof
-- of provider-market membership.
ALTER TABLE provider_service_areas
    ADD COLUMN IF NOT EXISTS market_code text,
    ADD COLUMN IF NOT EXISTS version integer NOT NULL DEFAULT 1 CHECK (version > 0),
    ADD COLUMN IF NOT EXISTS created_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    ADD COLUMN IF NOT EXISTS updated_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS deactivated_at timestamptz;

DO $ DECLARE existing_constraint record; BEGIN
    FOR existing_constraint IN
        SELECT conname FROM pg_constraint
        WHERE conrelid='provider_service_areas'::regclass
          AND contype='u'
          AND pg_get_constraintdef(oid)='UNIQUE (provider_id, country_code, region_code, city_code, area_code)'
    LOOP
        EXECUTE format('ALTER TABLE provider_service_areas DROP CONSTRAINT %I',existing_constraint.conname);
    END LOOP;
END $;

CREATE UNIQUE INDEX IF NOT EXISTS provider_service_areas_legacy_tuple_uidx
    ON provider_service_areas (provider_id,country_code,region_code,city_code,area_code)
    WHERE market_code IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS provider_service_areas_market_tuple_uidx
    ON provider_service_areas (provider_id,market_code,region_code,city_code,area_code)
    WHERE market_code IS NOT NULL;

DO $ BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname='provider_service_areas_market_fk'
          AND conrelid='provider_service_areas'::regclass
    ) THEN
        ALTER TABLE provider_service_areas
            ADD CONSTRAINT provider_service_areas_market_fk
            FOREIGN KEY (market_code) REFERENCES markets(code) ON DELETE RESTRICT;
    END IF;
END $;

CREATE INDEX IF NOT EXISTS provider_service_areas_market_provider_active_idx
    ON provider_service_areas (market_code, provider_id, active, region_code, city_code, area_code)
    WHERE market_code IS NOT NULL;

CREATE TABLE IF NOT EXISTS provider_service_area_audit (
    id text PRIMARY KEY,
    service_area_id text NOT NULL REFERENCES provider_service_areas(id) ON DELETE RESTRICT,
    provider_id text NOT NULL REFERENCES provider_profiles(id) ON DELETE RESTRICT,
    tenant_id text NOT NULL,
    market_code text REFERENCES markets(code) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created', 'reactivated', 'updated', 'deactivated')),
    previous_region_code text,
    previous_city_code text,
    previous_area_code text,
    new_region_code text NOT NULL,
    new_city_code text NOT NULL,
    new_area_code text NOT NULL,
    previous_active boolean,
    new_active boolean NOT NULL,
    previous_version integer,
    new_version integer NOT NULL CHECK (new_version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT provider_service_area_audit_version_key UNIQUE (service_area_id, new_version),
    CONSTRAINT provider_service_area_audit_transition_check CHECK (
        (action = 'created' AND previous_active IS NULL AND previous_version IS NULL AND new_active = true AND new_version = 1)
        OR (action = 'reactivated' AND previous_active = false AND previous_version IS NOT NULL AND new_active = true AND new_version = previous_version + 1)
        OR (action = 'updated' AND previous_active = true AND previous_version IS NOT NULL AND new_active = true AND new_version = previous_version + 1)
        OR (action = 'deactivated' AND previous_active = true AND previous_version IS NOT NULL AND new_active = false AND new_version = previous_version + 1)
    )
);

CREATE INDEX IF NOT EXISTS provider_service_area_audit_tenant_provider_market_created_idx
    ON provider_service_area_audit (tenant_id, provider_id, market_code, created_at, id);

CREATE OR REPLACE FUNCTION prevent_provider_service_area_identity_reassignment()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.provider_id IS DISTINCT FROM OLD.provider_id
       OR NEW.market_code IS DISTINCT FROM OLD.market_code
       OR NEW.created_at IS DISTINCT FROM OLD.created_at
       OR NEW.created_by_identity_id IS DISTINCT FROM OLD.created_by_identity_id THEN
        RAISE EXCEPTION 'provider service-area identity is immutable' USING ERRCODE = '55000';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS provider_service_areas_identity_immutable ON provider_service_areas;
CREATE TRIGGER provider_service_areas_identity_immutable
BEFORE UPDATE ON provider_service_areas
FOR EACH ROW EXECUTE FUNCTION prevent_provider_service_area_identity_reassignment();

CREATE OR REPLACE FUNCTION prevent_provider_service_area_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'provider service-area audit is append-only' USING ERRCODE = '55000';
END;
$$;

DROP TRIGGER IF EXISTS provider_service_area_audit_no_update_delete ON provider_service_area_audit;
CREATE TRIGGER provider_service_area_audit_no_update_delete
BEFORE UPDATE OR DELETE ON provider_service_area_audit
FOR EACH ROW EXECUTE FUNCTION prevent_provider_service_area_audit_mutation();

DROP TRIGGER IF EXISTS provider_service_area_audit_no_truncate ON provider_service_area_audit;
CREATE TRIGGER provider_service_area_audit_no_truncate
BEFORE TRUNCATE ON provider_service_area_audit
FOR EACH STATEMENT EXECUTE FUNCTION prevent_provider_service_area_audit_mutation();

REVOKE UPDATE, DELETE, TRUNCATE ON provider_service_area_audit FROM PUBLIC;
