-- GROW-001: tenant-scoped referral tokens and first-order attribution.
-- Migration 081 is serialized after dispatch capacity controls (080).

ALTER TABLE orders
    ADD COLUMN referral_token_fingerprint bytea,
    ADD CONSTRAINT orders_referral_token_fingerprint_length
        CHECK (referral_token_fingerprint IS NULL OR octet_length(referral_token_fingerprint) = 32);

CREATE TABLE growth_referral_tokens (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    inviter_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    token_hash bytea NOT NULL CHECK (octet_length(token_hash) = 32),
    rule_version text NOT NULL CHECK (rule_version = 'referral-first-order-v1'),
    expires_at timestamptz NOT NULL,
    disabled_at timestamptz,
    disabled_by_identity_id text REFERENCES phone_identities(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((disabled_at IS NULL) = (disabled_by_identity_id IS NULL)),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, token_hash)
);

CREATE INDEX growth_referral_tokens_inviter_created_idx
    ON growth_referral_tokens (tenant_id, inviter_identity_id, created_at DESC);

CREATE TABLE growth_referral_token_audit (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    token_id text NOT NULL,
    actor_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    action text NOT NULL CHECK (action IN ('created', 'disabled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, token_id)
        REFERENCES growth_referral_tokens(tenant_id, id) ON DELETE RESTRICT
);

CREATE INDEX growth_referral_token_audit_tenant_created_idx
    ON growth_referral_token_audit (tenant_id, created_at, id);

CREATE TABLE growth_referral_attributions (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (length(btrim(tenant_id)) BETWEEN 1 AND 120),
    referral_token_id text NOT NULL,
    order_id text NOT NULL UNIQUE REFERENCES orders(id) ON DELETE RESTRICT,
    inviter_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    invitee_identity_id text NOT NULL REFERENCES phone_identities(id) ON DELETE RESTRICT,
    rule_version text NOT NULL CHECK (rule_version = 'referral-first-order-v1'),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, referral_token_id)
        REFERENCES growth_referral_tokens(tenant_id, id) ON DELETE RESTRICT,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, invitee_identity_id),
    CHECK (inviter_identity_id <> invitee_identity_id)
);

CREATE INDEX growth_referral_attributions_inviter_created_idx
    ON growth_referral_attributions (tenant_id, inviter_identity_id, created_at DESC);

-- This is an eligibility/claim uniqueness record only. It does not create,
-- authorize, or post any monetary or non-monetary reward.
CREATE TABLE growth_referral_reward_claims (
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

CREATE FUNCTION reject_growth_referral_immutable_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'growth referral evidence is append-only';
END $$;

CREATE TRIGGER growth_referral_token_audit_immutable
    BEFORE UPDATE OR DELETE ON growth_referral_token_audit
    FOR EACH ROW EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
CREATE TRIGGER growth_referral_token_audit_no_truncate
    BEFORE TRUNCATE ON growth_referral_token_audit
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();

CREATE TRIGGER growth_referral_attributions_immutable
    BEFORE UPDATE OR DELETE ON growth_referral_attributions
    FOR EACH ROW EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
CREATE TRIGGER growth_referral_attributions_no_truncate
    BEFORE TRUNCATE ON growth_referral_attributions
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();

CREATE TRIGGER growth_referral_reward_claims_immutable
    BEFORE UPDATE OR DELETE ON growth_referral_reward_claims
    FOR EACH ROW EXECUTE FUNCTION reject_growth_referral_immutable_mutation();
CREATE TRIGGER growth_referral_reward_claims_no_truncate
    BEFORE TRUNCATE ON growth_referral_reward_claims
    FOR EACH STATEMENT EXECUTE FUNCTION reject_growth_referral_immutable_mutation();

CREATE FUNCTION enforce_growth_referral_token_immutability()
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

CREATE TRIGGER growth_referral_tokens_immutable_fields
    BEFORE UPDATE ON growth_referral_tokens
    FOR EACH ROW EXECUTE FUNCTION enforce_growth_referral_token_immutability();

REVOKE UPDATE, DELETE, TRUNCATE ON growth_referral_token_audit FROM PUBLIC;
REVOKE UPDATE, DELETE, TRUNCATE ON growth_referral_attributions FROM PUBLIC;
REVOKE UPDATE, DELETE, TRUNCATE ON growth_referral_reward_claims FROM PUBLIC;
REVOKE DELETE, TRUNCATE ON growth_referral_tokens FROM PUBLIC;
