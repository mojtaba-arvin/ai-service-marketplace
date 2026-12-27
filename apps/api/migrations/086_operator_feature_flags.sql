CREATE TABLE operator_feature_flag_settings (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (tenant_id='platform'),
    flag_key text NOT NULL CHECK (flag_key ~ '^[a-z][a-z0-9._-]{0,99}$'),
    scope text NOT NULL CHECK (scope IN ('tenant','market','category')),
    scope_key text NOT NULL,
    market_code text REFERENCES markets(code) ON DELETE RESTRICT,
    category_id text REFERENCES service_categories(id) ON DELETE RESTRICT,
    value boolean NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    created_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    updated_by_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    last_reason text NOT NULL CHECK (length(btrim(last_reason)) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT operator_feature_flag_scope_target_check CHECK (
        (scope='tenant' AND market_code IS NULL AND category_id IS NULL AND scope_key='tenant') OR
        (scope='market' AND market_code IS NOT NULL AND category_id IS NULL AND scope_key='market:'||market_code) OR
        (scope='category' AND market_code IS NOT NULL AND category_id IS NOT NULL AND scope_key='category:'||market_code||':'||category_id)
    ),
    CONSTRAINT operator_feature_flag_settings_scope_unique UNIQUE (tenant_id,flag_key,scope_key),
    CONSTRAINT operator_feature_flag_settings_audit_fk_unique UNIQUE (id,tenant_id,flag_key,scope_key)
);

CREATE INDEX operator_feature_flag_settings_target_idx
    ON operator_feature_flag_settings(tenant_id,market_code,category_id,flag_key);

CREATE TABLE operator_feature_flag_audit (
    id text PRIMARY KEY,
    setting_id text NOT NULL,
    tenant_id text NOT NULL CHECK (tenant_id='platform'),
    flag_key text NOT NULL,
    scope text NOT NULL CHECK (scope IN ('tenant','market','category')),
    scope_key text NOT NULL,
    market_code text REFERENCES markets(code) ON DELETE RESTRICT,
    category_id text REFERENCES service_categories(id) ON DELETE RESTRICT,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    before_value boolean,
    after_value boolean NOT NULL,
    previous_version bigint NOT NULL CHECK (previous_version >= 0),
    new_version bigint NOT NULL CHECK (new_version = previous_version + 1),
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT operator_feature_flag_audit_setting_fk
        FOREIGN KEY (setting_id,tenant_id,flag_key,scope_key)
        REFERENCES operator_feature_flag_settings(id,tenant_id,flag_key,scope_key) ON DELETE RESTRICT,
    CONSTRAINT operator_feature_flag_audit_scope_target_check CHECK (
        (scope='tenant' AND market_code IS NULL AND category_id IS NULL AND scope_key='tenant') OR
        (scope='market' AND market_code IS NOT NULL AND category_id IS NULL AND scope_key='market:'||market_code) OR
        (scope='category' AND market_code IS NOT NULL AND category_id IS NOT NULL AND scope_key='category:'||market_code||':'||category_id)
    ),
    CONSTRAINT operator_feature_flag_audit_before_value_check CHECK (
        (previous_version=0 AND before_value IS NULL) OR
        (previous_version>0 AND before_value IS NOT NULL)
    ),
    CONSTRAINT operator_feature_flag_audit_version_unique UNIQUE (setting_id,new_version)
);

CREATE INDEX operator_feature_flag_audit_scope_idx
    ON operator_feature_flag_audit(tenant_id,flag_key,scope_key,created_at DESC,id DESC);

CREATE OR REPLACE FUNCTION guard_operator_feature_flag_setting_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='operator feature flag settings cannot be deleted';
    END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.version<>1 THEN
            RAISE EXCEPTION USING ERRCODE='23514', MESSAGE='new feature flag settings must start at version 1';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.id<>OLD.id OR NEW.tenant_id<>OLD.tenant_id OR NEW.flag_key<>OLD.flag_key OR
       NEW.scope<>OLD.scope OR NEW.scope_key<>OLD.scope_key OR
       NEW.market_code IS DISTINCT FROM OLD.market_code OR NEW.category_id IS DISTINCT FROM OLD.category_id OR
       NEW.created_by_identity_id<>OLD.created_by_identity_id OR NEW.created_at<>OLD.created_at OR
       NEW.version<>OLD.version+1 THEN
        RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='feature flag setting identity is immutable and versions must increase by one';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER operator_feature_flag_settings_guard
BEFORE INSERT OR UPDATE OR DELETE ON operator_feature_flag_settings
FOR EACH ROW EXECUTE FUNCTION guard_operator_feature_flag_setting_mutation();

CREATE OR REPLACE FUNCTION reject_operator_feature_flag_settings_truncate()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='operator feature flag settings cannot be truncated';
END $$;

CREATE TRIGGER operator_feature_flag_settings_no_truncate
BEFORE TRUNCATE ON operator_feature_flag_settings
FOR EACH STATEMENT EXECUTE FUNCTION reject_operator_feature_flag_settings_truncate();

CREATE OR REPLACE FUNCTION validate_operator_feature_flag_audit_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM operator_feature_flag_settings s
        WHERE s.id=NEW.setting_id AND s.tenant_id=NEW.tenant_id AND s.flag_key=NEW.flag_key
          AND s.scope=NEW.scope AND s.scope_key=NEW.scope_key
          AND s.market_code IS NOT DISTINCT FROM NEW.market_code
          AND s.category_id IS NOT DISTINCT FROM NEW.category_id
          AND s.value=NEW.after_value AND s.version=NEW.new_version
    ) THEN
        RAISE EXCEPTION USING ERRCODE='23514', MESSAGE='feature flag audit must describe the committed setting version';
    END IF;
    IF NEW.previous_version=0 AND NEW.before_value IS NOT NULL THEN
        RAISE EXCEPTION USING ERRCODE='23514', MESSAGE='initial feature flag audit cannot have a previous value';
    END IF;
    IF NEW.previous_version>0 AND NEW.before_value IS NULL THEN
        RAISE EXCEPTION USING ERRCODE='23514', MESSAGE='updated feature flag audit must include the previous value';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER operator_feature_flag_audit_insert_guard
BEFORE INSERT ON operator_feature_flag_audit
FOR EACH ROW EXECUTE FUNCTION validate_operator_feature_flag_audit_insert();

CREATE OR REPLACE FUNCTION reject_operator_feature_flag_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION USING ERRCODE='55000', MESSAGE='operator feature flag audit is append-only';
END $$;

CREATE TRIGGER operator_feature_flag_audit_immutable
BEFORE UPDATE OR DELETE ON operator_feature_flag_audit
FOR EACH ROW EXECUTE FUNCTION reject_operator_feature_flag_audit_mutation();

CREATE TRIGGER operator_feature_flag_audit_no_truncate
BEFORE TRUNCATE ON operator_feature_flag_audit
FOR EACH STATEMENT EXECUTE FUNCTION reject_operator_feature_flag_audit_mutation();

CREATE OR REPLACE FUNCTION require_operator_feature_flag_setting_audit()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM operator_feature_flag_audit a
        WHERE a.setting_id=NEW.id AND a.tenant_id=NEW.tenant_id AND a.flag_key=NEW.flag_key
          AND a.scope_key=NEW.scope_key AND a.new_version=NEW.version AND a.after_value=NEW.value
    ) THEN
        RAISE EXCEPTION USING ERRCODE='23514', MESSAGE='feature flag setting version requires an audit event in the same transaction';
    END IF;
    RETURN NEW;
END $$;

CREATE CONSTRAINT TRIGGER operator_feature_flag_setting_audit_required
AFTER INSERT OR UPDATE ON operator_feature_flag_settings
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION require_operator_feature_flag_setting_audit();

REVOKE UPDATE, DELETE, TRUNCATE ON operator_feature_flag_audit FROM PUBLIC;
