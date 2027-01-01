package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrSupportAgentGrantInput = errors.New("invalid support-agent grant input")
	ErrSupportAgentGrantExists = errors.New("support-agent grant already exists")
	ErrSupportAgentGrantNotFound = errors.New("support-agent grant not found")
)

type SupportAgentActionGrant struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	IdentityID string `json:"identity_id"`
	Action Action `json:"action"`
	GrantedByIdentityID string `json:"granted_by_identity_id"`
	GrantReason string `json:"grant_reason"`
	GrantedAt time.Time `json:"granted_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	RevokedByIdentityID *string `json:"revoked_by_identity_id,omitempty"`
	RevokeReason string `json:"revoke_reason,omitempty"`
}

var supportAgentGrantableActions = map[Action]struct{}{
	ActionSupportCaseRead: {},
	ActionSupportEscalationManage: {},
	ActionSupportEscalationApprove: {},
	ActionSupportEscalationRequest: {},
	ActionSupportTeamManage: {},
	ActionSupportKnowledgeRead: {},
	ActionSupportKnowledgeWrite: {},
	ActionSupportKnowledgeReview: {},
	ActionSupportKnowledgePublish: {},
	ActionSupportOrderChatRead:    {},
	ActionSupportOrderChatSend:    {},
}

func validSupportAgentGrantAction(action Action) bool {
	_, ok := supportAgentGrantableActions[action]
	return ok
}

func authorizeSupportGrantManagerTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return ErrForbidden
	}
	return authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOperatorPermissionsManage)
}

// GrantSupportAgentAction grants one exact support action to an active support
// agent. Operator membership alone is not sufficient; the actor needs the
// existing, separately provisioned operator:permissions:manage grant.
func (s *Store) GrantSupportAgentAction(ctx context.Context, actor Actor, targetIdentityID string, action Action, reason string) (SupportAgentActionGrant, error) {
	targetIdentityID = strings.TrimSpace(targetIdentityID)
	reason = strings.TrimSpace(reason)
	if targetIdentityID == "" || len(targetIdentityID) > 200 || reason == "" || len(reason) > 500 || !validSupportAgentGrantAction(action) {
		return SupportAgentActionGrant{}, ErrSupportAgentGrantInput
	}
	if targetIdentityID == actor.SubjectID {
		return SupportAgentActionGrant{}, ErrForbidden
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return SupportAgentActionGrant{}, err }
	defer tx.Rollback(ctx)

	if err = authorizeSupportGrantManagerTx(ctx, tx, actor); err != nil {
		return SupportAgentActionGrant{}, err
	}

	// Match the protected-operation lock order (agent, then grant). This makes
	// grant/revoke serialize with in-flight support operations and deactivation.
	var activeIdentity string
	err = tx.QueryRow(ctx, `
		SELECT identity_id FROM support_agents
		WHERE tenant_id=$1 AND identity_id=$2 AND active=true
		FOR UPDATE
	`, actor.TenantID, targetIdentityID).Scan(&activeIdentity)
	if errors.Is(err, pgx.ErrNoRows) { return SupportAgentActionGrant{}, ErrForbidden }
	if err != nil { return SupportAgentActionGrant{}, err }

	id, err := newID()
	if err != nil { return SupportAgentActionGrant{}, err }
	var grant SupportAgentActionGrant
	err = tx.QueryRow(ctx, `
		INSERT INTO support_agent_action_grants
			(id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason)
		VALUES($1,$2,$3,$4,$5,$6)
		RETURNING id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason,granted_at
	`, id, actor.TenantID, targetIdentityID, string(action), actor.SubjectID, reason).Scan(
		&grant.ID, &grant.TenantID, &grant.IdentityID, &grant.Action,
		&grant.GrantedByIdentityID, &grant.GrantReason, &grant.GrantedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { return SupportAgentActionGrant{}, ErrSupportAgentGrantExists }
		return SupportAgentActionGrant{}, err
	}
	after, err := json.Marshal(map[string]any{"grant_id": grant.ID, "active": true, "granted_at": grant.GrantedAt.UTC()})
	if err != nil { return SupportAgentActionGrant{}, err }
	_, err = tx.Exec(ctx, `
		INSERT INTO support_agent_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_identity_id,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,'granted',$5,$6,'{}'::jsonb,$7::jsonb)
	`, grant.ID, grant.TenantID, grant.IdentityID, string(grant.Action), actor.SubjectID, reason, after)
	if err != nil { return SupportAgentActionGrant{}, err }
	if err = tx.Commit(ctx); err != nil { return SupportAgentActionGrant{}, err }
	return grant, nil
}

// RevokeSupportAgentAction is a one-way transition. FOR UPDATE waits for all
// protected support operations holding FOR SHARE on the same agent/grant rows.
func (s *Store) RevokeSupportAgentAction(ctx context.Context, actor Actor, grantID, reason string) (SupportAgentActionGrant, error) {
	grantID = strings.TrimSpace(grantID)
	reason = strings.TrimSpace(reason)
	if grantID == "" || len(grantID) > 200 || reason == "" || len(reason) > 500 {
		return SupportAgentActionGrant{}, ErrSupportAgentGrantInput
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return SupportAgentActionGrant{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeSupportGrantManagerTx(ctx, tx, actor); err != nil {
		return SupportAgentActionGrant{}, err
	}

	var grant SupportAgentActionGrant
	err = tx.QueryRow(ctx, `
		SELECT g.id,g.tenant_id,g.identity_id,g.action,g.granted_by_identity_id,g.grant_reason,g.granted_at
		FROM support_agent_action_grants g
		JOIN support_agents a ON a.tenant_id=g.tenant_id AND a.identity_id=g.identity_id
		WHERE g.id=$1 AND g.tenant_id=$2 AND g.revoked_at IS NULL
		FOR UPDATE OF a,g
	`, grantID, actor.TenantID).Scan(
		&grant.ID, &grant.TenantID, &grant.IdentityID, &grant.Action,
		&grant.GrantedByIdentityID, &grant.GrantReason, &grant.GrantedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) { return SupportAgentActionGrant{}, ErrSupportAgentGrantNotFound }
	if err != nil { return SupportAgentActionGrant{}, err }
	if grant.IdentityID == actor.SubjectID { return SupportAgentActionGrant{}, ErrForbidden }

	err = tx.QueryRow(ctx, `
		UPDATE support_agent_action_grants
		SET revoked_at=now(),revoked_by_identity_id=$2,revoke_reason=$3
		WHERE id=$1
		RETURNING revoked_at,revoked_by_identity_id,revoke_reason
	`, grant.ID, actor.SubjectID, reason).Scan(&grant.RevokedAt, &grant.RevokedByIdentityID, &grant.RevokeReason)
	if err != nil { return SupportAgentActionGrant{}, err }
	before, err := json.Marshal(map[string]any{"grant_id": grant.ID, "active": true, "granted_at": grant.GrantedAt.UTC()})
	if err != nil { return SupportAgentActionGrant{}, err }
	after, err := json.Marshal(map[string]any{"grant_id": grant.ID, "active": false, "revoked_at": grant.RevokedAt.UTC()})
	if err != nil { return SupportAgentActionGrant{}, err }
	_, err = tx.Exec(ctx, `
		INSERT INTO support_agent_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_identity_id,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,'revoked',$5,$6,$7::jsonb,$8::jsonb)
	`, grant.ID, grant.TenantID, grant.IdentityID, string(grant.Action), actor.SubjectID, reason, before, after)
	if err != nil { return SupportAgentActionGrant{}, err }
	if err = tx.Commit(ctx); err != nil { return SupportAgentActionGrant{}, err }
	return grant, nil
}

func (s *Store) ListSupportAgentActionGrants(ctx context.Context, actor Actor) ([]SupportAgentActionGrant, error) {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return nil, err }
	defer tx.Rollback(ctx)
	if err = authorizeSupportGrantManagerTx(ctx, tx, actor); err != nil { return nil, err }

	rows, err := tx.Query(ctx, `
		SELECT id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason,granted_at,
			revoked_at,revoked_by_identity_id,revoke_reason
		FROM support_agent_action_grants
		WHERE tenant_id=$1
		ORDER BY granted_at DESC,id DESC
		LIMIT 500
	`, actor.TenantID)
	if err != nil { return nil, err }
	defer rows.Close()
	grants := make([]SupportAgentActionGrant, 0)
	for rows.Next() {
		var grant SupportAgentActionGrant
		if err = rows.Scan(&grant.ID,&grant.TenantID,&grant.IdentityID,&grant.Action,
			&grant.GrantedByIdentityID,&grant.GrantReason,&grant.GrantedAt,
			&grant.RevokedAt,&grant.RevokedByIdentityID,&grant.RevokeReason); err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	if err = rows.Err(); err != nil { return nil, err }
	if err = tx.Commit(ctx); err != nil { return nil, err }
	return grants, nil
}
