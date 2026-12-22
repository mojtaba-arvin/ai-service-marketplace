BEGIN;

-- Existing rule versions keep NULL policy and therefore retain their historical
-- no-expiry behavior. New non-cash versions must explicitly choose a policy.
ALTER TABLE finance_rule_versions
    ADD COLUMN IF NOT EXISTS entitlement_expiry_policy text;
ALTER TABLE finance_rule_versions
    ADD COLUMN IF NOT EXISTS entitlement_expiry_duration_seconds bigint;

ALTER TABLE finance_rule_versions
    DROP CONSTRAINT IF EXISTS finance_rule_versions_entitlement_expiry_policy_check;
ALTER TABLE finance_rule_versions
    ADD CONSTRAINT finance_rule_versions_entitlement_expiry_policy_check
    CHECK (
        (value_class='cash'
            AND entitlement_expiry_policy IS NULL
            AND entitlement_expiry_duration_seconds IS NULL)
        OR
        (value_class='non_cash_entitlement' AND (
            (entitlement_expiry_policy IS NULL AND entitlement_expiry_duration_seconds IS NULL)
            OR (entitlement_expiry_policy='none' AND entitlement_expiry_duration_seconds IS NULL)
            OR (entitlement_expiry_policy='after_duration'
                AND entitlement_expiry_duration_seconds BETWEEN 1 AND 9223372036)
        ))
    );

CREATE OR REPLACE FUNCTION require_finance_rule_expiry_policy_on_insert()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.value_class='non_cash_entitlement' AND NEW.entitlement_expiry_policy IS NULL THEN
        RAISE EXCEPTION 'new non-cash finance rules require an explicit entitlement expiry policy';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS finance_rule_versions_require_expiry_policy ON finance_rule_versions;
CREATE TRIGGER finance_rule_versions_require_expiry_policy
BEFORE INSERT ON finance_rule_versions
FOR EACH ROW EXECUTE FUNCTION require_finance_rule_expiry_policy_on_insert();

CREATE OR REPLACE FUNCTION guard_finance_rule_expiry_policy_immutable()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.entitlement_expiry_policy IS DISTINCT FROM NEW.entitlement_expiry_policy
       OR OLD.entitlement_expiry_duration_seconds IS DISTINCT FROM NEW.entitlement_expiry_duration_seconds THEN
        RAISE EXCEPTION 'finance rule entitlement expiry policy is immutable';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS finance_rule_versions_expiry_policy_immutable ON finance_rule_versions;
CREATE TRIGGER finance_rule_versions_expiry_policy_immutable
BEFORE UPDATE ON finance_rule_versions
FOR EACH ROW EXECUTE FUNCTION guard_finance_rule_expiry_policy_immutable();

COMMIT;
