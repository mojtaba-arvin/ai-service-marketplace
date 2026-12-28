-- 094 adds least-privilege operator-raised escalation requests without
-- changing the existing candidate/event lifecycle or granting anyone authority.
ALTER TABLE support_agent_action_grants
    DROP CONSTRAINT IF EXISTS support_agent_action_grants_action_check;
ALTER TABLE support_agent_action_grants
    ADD CONSTRAINT support_agent_action_grants_action_check CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:escalation:request',
        'support:team:manage',
        'support:knowledge:read',
        'support:knowledge:write',
        'support:knowledge:review',
        'support:knowledge:publish'
    ));

ALTER TABLE support_agent_permission_events
    DROP CONSTRAINT IF EXISTS support_agent_permission_events_action_check;
ALTER TABLE support_agent_permission_events
    ADD CONSTRAINT support_agent_permission_events_action_check CHECK (action IN (
        'support:case:read',
        'support:escalation:manage',
        'support:escalation:approve',
        'support:escalation:request',
        'support:team:manage',
        'support:knowledge:read',
        'support:knowledge:write',
        'support:knowledge:review',
        'support:knowledge:publish'
    ));

ALTER TABLE support_escalation_candidates
    ADD COLUMN request_reason text;
ALTER TABLE support_escalation_candidates
    ADD CONSTRAINT support_escalation_candidates_request_reason_check
    CHECK (request_reason IS NULL OR length(btrim(request_reason)) BETWEEN 1 AND 500);

-- Candidate facts are immutable. The existing status-transition guard predates
-- request_reason, so protect the new column explicitly even during a terminal
-- pending -> approved/rejected/stale transition.
CREATE OR REPLACE FUNCTION guard_support_escalation_candidate_request_reason()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.request_reason IS DISTINCT FROM NEW.request_reason THEN
        RAISE EXCEPTION 'support escalation request reason is immutable';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS support_escalation_candidates_request_reason_guard
    ON support_escalation_candidates;
CREATE TRIGGER support_escalation_candidates_request_reason_guard
BEFORE UPDATE OF request_reason ON support_escalation_candidates
FOR EACH ROW EXECUTE FUNCTION guard_support_escalation_candidate_request_reason();
