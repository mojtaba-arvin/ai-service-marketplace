-- GROW-001: tenant-scoped referral tokens and first-order attribution.
-- Migration 081 is serialized after dispatch capacity controls (080).

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS referral_token_fingerprint bytea;
DO $migration$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='orders_referral_token_fingerprint_length' AND conrelid='orders'::regclass) THEN
        ALTER TABLE orders ADD CONSTRAINT orders_referral_token_fingerprint_length
            CHECK (referral_token_fingerprint IS NULL OR octet_length(referral_token_fingerprint) = 32);
    END IF;
END $migration$;

CREATE OR REPLACE FUNCTION enforce_orders_referral_token_fingerprint_immutable()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.referral_token_fingerprint IS DISTINCT FROM OLD.referral_token_fingerprint THEN
        RAISE EXCEPTION 'order referral token fingerprint is immutable';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS orders_referral_token_fingerprint_immutable ON orders;
CREATE TRIGGER orders_referral_token_fingerprint_immutable
    BEFORE UPDATE ON orders
    FOR EACH ROW EXECUTE FUNCTION enforce_orders_referral_token_fingerprint_immutable();

CREATE TABLE IF NOT EXISTS growth_referral_tokens (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    inviter_identity_id text NOT NULL,
    token_hash bytea NOT NULL CHECK (octet_length(token_hash) = 32),
    rule_version text NOT NULL CHECK (rule_version = 'referral-first-order-v1'),
    expires_at timestamptz NOT NULL,
    disabled_at timestamptz,
    disabled_by_identity_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((disabled_at IS NULL) = (disabled_by_identity_id IS NULL)),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, token_hash)
);

CREATE INDEX IF NOT EXISTS growth_referral_tokens_inviter_created_idx
    ON growth_referral_tokens (tenant_id, inviter_identity_id, created_at DESC);

CREATE TABLE IF NOT EXISTS growth_referral_token_audit (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    token_id text NOT NULL,
    actor_identity_id text NOT NULL,
    action text NOT NULL CHECK (action IN ('created', 'disabled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, token_id)
        REFERENCES growth_referral_tokens(tenant_id, id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS growth_referral_token_audit_tenant_created_idx
    ON growth_referral_token_audit (tenant_id, created_at, id);

CREATE TABLE IF NOT EXISTS growth_referral_attributions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    referral_token_id text NOT NULL,
    order_id text NOT NULL UNIQUE,
    inviter_identity_id text NOT NULL,
    invitee_identity_id text NOT NULL,
    rule_version text NOT NULL CHECK (rule_version = 'referral-first-order-v1'),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, referral_token_id)
        REFERENCES growth_referral_tokens(tenant_id, id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, invitee_identity_id),
    CHECK (inviter_identity_id <> invitee_identity_id)
);

CREATE INDEX IF NOT EXISTS growth_referral_attributions_inviter_created_idx
    ON growth_referral_attributions (tenant_id, inviter_identity_id, created_at DESC);

-- This is an eligibility/claim uniqueness record only. It does not create,
-- authorize, or post any monetary or non-monetary reward.
CREATE TABLE IF NOT EXISTS growth_referral_reward_claims (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    attribution_id text NOT NULL,
    claim_key text NOT NULL CHECK (length(btrim(claim_key)) = 64),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, attribution_id)
        REFERENCES growth_referral_attributions(tenant_id, id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, attribution_id),
    UNIQUE (tenant_id, claim_key)
);

CREATE OR REPLACE FUNCTION reject_growth_referral_immutable_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth referral evidence is append-only';
END $$;

DROP TRIGGER IF EXISTS growth_referral_token_audit_immutable ON growth_referral_token_audit;
CREATE TRIGGER growth_referral_token_audit_immutable
    BEFORE UPDATE OR DELETE ON growth_referral_token_audit
    FOR EACH ROW EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
DROP TRIGGER IF EXISTS growth_referral_token_audit_no_truncate ON growth_referral_token_audit;
CREATE TRIGGER growth_referral_token_audit_no_truncate
    BEFORE TRUNCATE ON growth_referral_token_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();

DROP TRIGGER IF EXISTS growth_referral_attributions_immutable ON growth_referral_attributions;
CREATE TRIGGER growth_referral_attributions_immutable
    BEFORE UPDATE OR DELETE ON growth_referral_attributions
    FOR EACH ROW EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
DROP TRIGGER IF EXISTS growth_referral_attributions_no_truncate ON growth_referral_attributions;
CREATE TRIGGER growth_referral_attributions_no_truncate
    BEFORE TRUNCATE ON growth_referral_attributions
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();

DROP TRIGGER IF EXISTS growth_referral_reward_claims_immutable ON growth_referral_reward_claims;
CREATE TRIGGER growth_referral_reward_claims_immutable
    BEFORE UPDATE OR DELETE ON growth_referral_reward_claims
    FOR EACH ROW EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
DROP TRIGGER IF EXISTS growth_referral_reward_claims_no_truncate ON growth_referral_reward_claims;
CREATE TRIGGER growth_referral_reward_claims_no_truncate
    BEFORE TRUNCATE ON growth_referral_reward_claims
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();

CREATE OR REPLACE FUNCTION enforce_growth_referral_token_immutability()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id <> OLD.id
       OR NEW.tenant_id <> OLD.tenant_id
       OR NEW.inviter_identity_id <> OLD.inviter_identity_id
       OR NEW.token_hash <> OLD.token_hash
       OR NEW.rule_version <> OLD.rule_version
       OR NEW.expires_at <> OLD.expires_at
       OR NEW.created_at <> OLD.created_at
       OR OLD.disabled_at IS NOT NULL
       OR (NEW.disabled_at IS NULL) <> (NEW.disabled_by_identity_id IS NULL) THEN
        RAISE EXCEPTION 'referral token fields are immutable; tokens may only be disabled once';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS growth_referral_tokens_immutable_fields ON growth_referral_tokens;
CREATE TRIGGER growth_referral_tokens_immutable_fields
    BEFORE UPDATE ON growth_referral_tokens
    FOR EACH ROW EXECUTE FUNCTION enforce_growth_referral_token_immutability();

REVOKE UPDATE, DELETE, TRUNCATE ON growth_referral_token_audit FROM PUBLIC;
REVOKE UPDATE, DELETE, TRUNCATE ON growth_referral_attributions FROM PUBLIC;
REVOKE UPDATE, DELETE, TRUNCATE ON growth_referral_reward_claims FROM PUBLIC;
REVOKE DELETE, TRUNCATE ON growth_referral_tokens FROM PUBLIC;
DROP TRIGGER IF EXISTS growth_referral_tokens_no_delete ON growth_referral_tokens;
CREATE TRIGGER growth_referral_tokens_no_delete
    BEFORE DELETE OR TRUNCATE ON growth_referral_tokens
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
