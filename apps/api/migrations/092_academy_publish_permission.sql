ALTER TABLE operator_action_grants
    DROP CONSTRAINT IF EXISTS operator_action_grants_action_check;
ALTER TABLE operator_action_grants
    ADD CONSTRAINT operator_action_grants_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read','incident:review',
        'incident:evidence:manage','operator:audit:read','market:configure','catalog:manage',
        'policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage',
        'finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish',
        'finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage','growth:content:author','growth:content:review',
        'growth:content:publish','finance:invoice:issue','finance:invoice:read',
        'finance:invoice:correct','finance:invoice:export','finance:tax-config:manage',
        'finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage',
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage',
        'academy:publish'
    ));

ALTER TABLE operator_permission_events
    DROP CONSTRAINT IF EXISTS operator_permission_events_action_check;
ALTER TABLE operator_permission_events
    ADD CONSTRAINT operator_permission_events_action_check CHECK (action IN (
        'order:read','order:assign','provider:verify','case:read','incident:review',
        'incident:evidence:manage','operator:audit:read','market:configure','catalog:manage',
        'policy:manage','analytics:read','operator:permissions:manage','identity:membership:manage',
        'finance:rules:read','finance:rules:author','finance:rules:approve','finance:rules:publish',
        'finance:rules:retire','finance:accounts:manage','finance:rules:apply','finance:rules:reverse',
        'finance:entitlements:redeem','finance:entitlements:expire','finance:entitlements:revoke',
        'finance:case:manage','finance:case:settlement-mappings:manage',
        'b2b:integrations:credentials:manage','growth:content:author','growth:content:review',
        'growth:content:publish','finance:invoice:issue','finance:invoice:read',
        'finance:invoice:correct','finance:invoice:export','finance:tax-config:manage',
        'finance:tax-config:approve','b2b:webhooks:read','b2b:webhooks:manage',
        'dispatch:capacity:manage','trust:credentials:review','trust:evidence:manage',
        'academy:publish'
    ));
