-- ADMIN-003 prerequisite: allow only the dedicated read-only audit action.
-- Keep every existing action; do not broaden with wildcard or role-derived grants.
ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read',
        'finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check
    CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read',
        'market:configure','catalog:manage','policy:manage','analytics:read',
        'operator:permissions:manage','incident:review','incident:evidence:manage',
        'operator:audit:read',
        'finance:rules:read','finance:rules:author',
        'finance:rules:approve','finance:rules:publish','finance:rules:retire'
    ));
