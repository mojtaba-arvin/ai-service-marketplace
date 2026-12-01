-- PRO-003 key-ring versioning and auditable in-place ciphertext re-encryption.
-- Existing rows were encrypted with the single OFFLINE_SYNC_ENCRYPTION_KEY and
-- therefore receive the explicit legacy key ID without changing ciphertext.
ALTER TABLE professional_offline_commands
    ADD COLUMN IF NOT EXISTS key_id text NOT NULL DEFAULT 'legacy'
    CHECK (key_id ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}

CREATE TABLE IF NOT EXISTS professional_offline_command_key_rotations (
    id text PRIMARY KEY,
    rotation_id text NOT NULL CHECK (length(btrim(rotation_id)) BETWEEN 1 AND 120),
    command_id text NOT NULL REFERENCES professional_offline_commands(id) ON DELETE RESTRICT,
    old_key_id text NOT NULL CHECK (old_key_id ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    new_key_id text NOT NULL CHECK (new_key_id ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    old_ciphertext_sha256 char(64) NOT NULL CHECK (old_ciphertext_sha256 ~ '^[0-9a-f]{64}$'),
    new_ciphertext_sha256 char(64) NOT NULL CHECK (new_ciphertext_sha256 ~ '^[0-9a-f]{64}$'),
    reason text NOT NULL DEFAULT 'key_rotation' CHECK (reason = 'key_rotation'),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (old_key_id <> new_key_id),
    CHECK (old_ciphertext_sha256 <> new_ciphertext_sha256),
    UNIQUE (command_id, new_key_id, new_ciphertext_sha256)
);

CREATE INDEX IF NOT EXISTS professional_offline_command_key_rotations_rotation_idx
    ON professional_offline_command_key_rotations(rotation_id, created_at, id);
CREATE INDEX IF NOT EXISTS professional_offline_command_key_rotations_old_key_idx
    ON professional_offline_command_key_rotations(old_key_id, created_at);

CREATE OR REPLACE FUNCTION guard_professional_offline_command_key_rotation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'professional offline command key-rotation audit cannot be truncated';
    END IF;
    IF TG_OP='DELETE' OR TG_OP='UPDATE' THEN
        RAISE EXCEPTION 'professional offline command key-rotation audit is append-only';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS professional_offline_command_key_rotations_guard
    ON professional_offline_command_key_rotations;
CREATE TRIGGER professional_offline_command_key_rotations_guard
BEFORE UPDATE OR DELETE ON professional_offline_command_key_rotations
FOR EACH ROW EXECUTE FUNCTION guard_professional_offline_command_key_rotation();
DROP TRIGGER IF EXISTS professional_offline_command_key_rotations_no_truncate
    ON professional_offline_command_key_rotations;
CREATE TRIGGER professional_offline_command_key_rotations_no_truncate
BEFORE TRUNCATE ON professional_offline_command_key_rotations
FOR EACH STATEMENT EXECUTE FUNCTION guard_professional_offline_command_key_rotation();

CREATE OR REPLACE FUNCTION guard_professional_offline_command_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'professional offline command journal cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'professional offline command journal is append-only';
    END IF;

    IF OLD.payload_ciphertext IS DISTINCT FROM NEW.payload_ciphertext
       OR OLD.key_id IS DISTINCT FROM NEW.key_id THEN
        IF current_setting('app.offline_sync_reencrypt', true) IS DISTINCT FROM 'on'
           OR current_setting('app.offline_sync_rotation_id', true) IS NULL
           OR OLD.key_id = NEW.key_id
           OR OLD.payload_ciphertext IS NOT DISTINCT FROM NEW.payload_ciphertext
           OR (to_jsonb(OLD) - 'payload_ciphertext' - 'key_id' - 'updated_at')
              IS DISTINCT FROM
              (to_jsonb(NEW) - 'payload_ciphertext' - 'key_id' - 'updated_at')
           OR NOT EXISTS (
                SELECT 1
                FROM professional_offline_command_key_rotations audit
                WHERE audit.command_id = OLD.id
                  AND audit.rotation_id = current_setting('app.offline_sync_rotation_id', true)
                  AND audit.old_key_id = OLD.key_id
                  AND audit.new_key_id = NEW.key_id
           ) THEN
            RAISE EXCEPTION 'offline command ciphertext rotation requires matching append-only audit evidence';
        END IF;
        RETURN NEW;
    END IF;

    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.identity_id IS DISTINCT FROM NEW.identity_id
       OR OLD.session_id IS DISTINCT FROM NEW.session_id
       OR OLD.order_id IS DISTINCT FROM NEW.order_id
       OR OLD.assignment_id IS DISTINCT FROM NEW.assignment_id
       OR OLD.offer_id IS DISTINCT FROM NEW.offer_id
       OR OLD.idempotency_key IS DISTINCT FROM NEW.idempotency_key
       OR OLD.payload_hash IS DISTINCT FROM NEW.payload_hash
       OR OLD.sequence IS DISTINCT FROM NEW.sequence
       OR OLD.depends_on IS DISTINCT FROM NEW.depends_on
       OR OLD.command_kind IS DISTINCT FROM NEW.command_kind
       OR OLD.key_id IS DISTINCT FROM NEW.key_id
       OR OLD.payload_ciphertext IS DISTINCT FROM NEW.payload_ciphertext
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.state<>'pending'
       OR NEW.state NOT IN ('synced','conflict','rejected')
       OR NEW.completed_at IS NULL THEN
        RAISE EXCEPTION 'offline command identity/payload is immutable; only pending-to-terminal state is allowed';
    END IF;
    RETURN NEW;
END $$;
);

CREATE INDEX IF NOT EXISTS professional_offline_commands_key_id_created_idx
    ON professional_offline_commands(key_id, created_at, id);

CREATE TABLE IF NOT EXISTS professional_offline_command_key_rotations (
    id text PRIMARY KEY,
    rotation_id text NOT NULL CHECK (length(btrim(rotation_id)) BETWEEN 1 AND 120),
    command_id text NOT NULL REFERENCES professional_offline_commands(id) ON DELETE RESTRICT,
    old_key_id text NOT NULL CHECK (old_key_id ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    new_key_id text NOT NULL CHECK (new_key_id ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    old_ciphertext_sha256 char(64) NOT NULL CHECK (old_ciphertext_sha256 ~ '^[0-9a-f]{64}$'),
    new_ciphertext_sha256 char(64) NOT NULL CHECK (new_ciphertext_sha256 ~ '^[0-9a-f]{64}$'),
    reason text NOT NULL DEFAULT 'key_rotation' CHECK (reason = 'key_rotation'),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (old_key_id <> new_key_id),
    UNIQUE (command_id, new_key_id, new_ciphertext_sha256)
);

CREATE INDEX IF NOT EXISTS professional_offline_command_key_rotations_rotation_idx
    ON professional_offline_command_key_rotations(rotation_id, created_at, id);
CREATE INDEX IF NOT EXISTS professional_offline_command_key_rotations_old_key_idx
    ON professional_offline_command_key_rotations(old_key_id, created_at);

CREATE OR REPLACE FUNCTION guard_professional_offline_command_key_rotation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'professional offline command key-rotation audit cannot be truncated';
    END IF;
    IF TG_OP='DELETE' OR TG_OP='UPDATE' THEN
        RAISE EXCEPTION 'professional offline command key-rotation audit is append-only';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS professional_offline_command_key_rotations_guard
    ON professional_offline_command_key_rotations;
CREATE TRIGGER professional_offline_command_key_rotations_guard
BEFORE UPDATE OR DELETE ON professional_offline_command_key_rotations
FOR EACH ROW EXECUTE FUNCTION guard_professional_offline_command_key_rotation();
DROP TRIGGER IF EXISTS professional_offline_command_key_rotations_no_truncate
    ON professional_offline_command_key_rotations;
CREATE TRIGGER professional_offline_command_key_rotations_no_truncate
BEFORE TRUNCATE ON professional_offline_command_key_rotations
FOR EACH STATEMENT EXECUTE FUNCTION guard_professional_offline_command_key_rotation();

CREATE OR REPLACE FUNCTION guard_professional_offline_command_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='TRUNCATE' THEN
        RAISE EXCEPTION 'professional offline command journal cannot be truncated';
    END IF;
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'professional offline command journal is append-only';
    END IF;

    IF OLD.payload_ciphertext IS DISTINCT FROM NEW.payload_ciphertext
       OR OLD.key_id IS DISTINCT FROM NEW.key_id THEN
        IF current_setting('app.offline_sync_reencrypt', true) IS DISTINCT FROM 'on'
           OR current_setting('app.offline_sync_rotation_id', true) IS NULL
           OR OLD.key_id = NEW.key_id
           OR (to_jsonb(OLD) - 'payload_ciphertext' - 'key_id' - 'updated_at')
              IS DISTINCT FROM
              (to_jsonb(NEW) - 'payload_ciphertext' - 'key_id' - 'updated_at')
           OR NOT EXISTS (
                SELECT 1
                FROM professional_offline_command_key_rotations audit
                WHERE audit.command_id = OLD.id
                  AND audit.rotation_id = current_setting('app.offline_sync_rotation_id', true)
                  AND audit.old_key_id = OLD.key_id
                  AND audit.new_key_id = NEW.key_id
           ) THEN
            RAISE EXCEPTION 'offline command ciphertext rotation requires matching append-only audit evidence';
        END IF;
        RETURN NEW;
    END IF;

    IF OLD.id IS DISTINCT FROM NEW.id
       OR OLD.tenant_id IS DISTINCT FROM NEW.tenant_id
       OR OLD.identity_id IS DISTINCT FROM NEW.identity_id
       OR OLD.session_id IS DISTINCT FROM NEW.session_id
       OR OLD.order_id IS DISTINCT FROM NEW.order_id
       OR OLD.assignment_id IS DISTINCT FROM NEW.assignment_id
       OR OLD.offer_id IS DISTINCT FROM NEW.offer_id
       OR OLD.idempotency_key IS DISTINCT FROM NEW.idempotency_key
       OR OLD.payload_hash IS DISTINCT FROM NEW.payload_hash
       OR OLD.sequence IS DISTINCT FROM NEW.sequence
       OR OLD.depends_on IS DISTINCT FROM NEW.depends_on
       OR OLD.command_kind IS DISTINCT FROM NEW.command_kind
       OR OLD.key_id IS DISTINCT FROM NEW.key_id
       OR OLD.payload_ciphertext IS DISTINCT FROM NEW.payload_ciphertext
       OR OLD.created_at IS DISTINCT FROM NEW.created_at
       OR OLD.state<>'pending'
       OR NEW.state NOT IN ('synced','conflict','rejected')
       OR NEW.completed_at IS NULL THEN
        RAISE EXCEPTION 'offline command identity/payload is immutable; only pending-to-terminal state is allowed';
    END IF;
    RETURN NEW;
END $$;
