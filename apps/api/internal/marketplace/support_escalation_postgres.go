package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

// postgresEscalationAuthorizer is intentionally support-specific. Operator
// membership and role-level case permissions never imply escalation authority.
type postgresEscalationAuthorizer struct{ store *Store }

func (a postgresEscalationAuthorizer) Authorize(ctx context.Context, actor Actor, action Action) error {
	if a.store == nil || a.store.DB == nil || actor.Role != RoleSupport ||
		actor.SubjectID == "" || actor.TenantID == "" ||
		(action != ActionSupportCaseRead && action != ActionSupportEscalationManage &&
			action != ActionSupportEscalationApprove && action != ActionSupportEscalationRequest) {
		return ErrForbidden
	}
	var allowed bool
	err := a.store.DB.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM support_agents agent
			JOIN support_agent_action_grants g
			  ON g.tenant_id=agent.tenant_id
			 AND g.identity_id=agent.identity_id
			 AND g.action=$3
			 AND g.revoked_at IS NULL
			WHERE agent.tenant_id=$1 AND agent.identity_id=$2 AND agent.active=true
		)
	`, actor.TenantID, actor.SubjectID, string(action)).Scan(&allowed)
	if err != nil { return err }
	if !allowed { return ErrForbidden }
	return nil
}

// SupportEscalationServiceForStore wires the durable implementation without
// exposing database details to the module-private service contract.
func (s *Store) SupportEscalationServiceForStore() SupportEscalationService {
	return SupportEscalationService{
		Repository: postgresEscalationRepository{store:s},
		Authorizer: postgresEscalationAuthorizer{store:s},
	}
}

type postgresEscalationRepository struct{ store *Store }

func scanEscalationCandidate(row pgx.Row) (EscalationCandidate,error) {
	var c EscalationCandidate
	err:=row.Scan(&c.ID,&c.IdempotencyKey,&c.TenantID,&c.CaseID,&c.MarketID,&c.Locale,
		&c.PolicyID,&c.PolicyVersion,&c.Level,&c.OffsetFromDueSeconds,&c.TriggerAt,
		&c.SLADueAt,&c.ObservedAt,&c.CaseUpdatedAt,&c.CaseStatus,&c.CasePriority,
		&c.CurrentAssigneeID,&c.TargetTeamID,&c.TargetSupportIdentityID,&c.ResolvedSupportIdentityID,&c.ResolvedTeamVersion,&c.TeamResolutionSnapshot,&c.TargetPriority,&c.Status,&c.RequestReason)
	if errors.Is(err,pgx.ErrNoRows) { return EscalationCandidate{},ErrEscalationConflict }
	return c,err
}

const escalationCandidateColumns = `
	id,idempotency_key,tenant_id,case_id,market_code,locale,policy_id,policy_version,
	level,offset_from_due_seconds,trigger_at,sla_due_at,observed_at,case_updated_at,
	case_status,case_priority,COALESCE(current_assignee_id,''),COALESCE(target_team_id,''),
	COALESCE(target_support_identity_id,''),COALESCE(resolved_support_identity_id,''),
	COALESCE(resolved_team_version,0),team_resolution_snapshot,COALESCE(target_priority,''),status,COALESCE(request_reason,'')
`

func (r postgresEscalationRepository) CreatePolicy(ctx context.Context, policy EscalationPolicy) (EscalationPolicy,error) {
	if r.store==nil || r.store.DB==nil { return EscalationPolicy{},ErrEscalationUnavailable }
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{}); if err!=nil{return EscalationPolicy{},err}; defer tx.Rollback(ctx)
	// Authorization is rechecked under the same transaction as policy creation.
	if err=authorizeSupportEscalationTx(ctx,tx,policy.TenantID,policy.CreatedBy,ActionSupportEscalationManage);err!=nil{return EscalationPolicy{},err}
	var version int
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,policy.TenantID+"\\x00"+policy.ID);err!=nil{return EscalationPolicy{},err}
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(version),0)+1 FROM support_escalation_policy_versions WHERE tenant_id=$1 AND id=$2`,policy.TenantID,policy.ID).Scan(&version);err!=nil{return EscalationPolicy{},err}
	steps,err:=json.Marshal(policy.Steps);if err!=nil{return EscalationPolicy{},err}
	err=tx.QueryRow(ctx,`
		INSERT INTO support_escalation_policy_versions
			(id,tenant_id,version,effective_from,effective_until,steps,created_by)
		VALUES($1,$2,$3,$4,$5,$6::jsonb,$7)
		RETURNING version,created_at
	`,policy.ID,policy.TenantID,version,policy.EffectiveFrom.UTC(),policy.EffectiveUntil,steps,policy.CreatedBy).Scan(&policy.Version,&policy.CreatedAt)
	if err!=nil{return EscalationPolicy{},err}
	event,err:=json.Marshal(map[string]any{"version":policy.Version,"effective_from":policy.EffectiveFrom.UTC(),"effective_until":policy.EffectiveUntil,"steps":policy.Steps})
	if err!=nil{return EscalationPolicy{},err}
	_,err=tx.Exec(ctx,`INSERT INTO support_escalation_policy_events(tenant_id,policy_id,policy_version,actor_identity_id,event_type,after_state) VALUES($1,$2,$3,$4,'created',$5::jsonb)`,policy.TenantID,policy.ID,policy.Version,policy.CreatedBy,event)
	if err!=nil{return EscalationPolicy{},err}
	if err=tx.Commit(ctx);err!=nil{return EscalationPolicy{},err}
	return policy,nil
}

func (r postgresEscalationRepository) ListEffectivePolicies(ctx context.Context, at time.Time, limit int) ([]EscalationPolicy,error) {
	if r.store==nil || r.store.DB==nil || limit<1 || limit>500{return nil,ErrEscalationInvalid}
	rows,err:=r.store.DB.Query(ctx,`
		SELECT DISTINCT ON (tenant_id,id) id,tenant_id,version,effective_from,effective_until,
			steps,created_by,created_at
		FROM support_escalation_policy_versions
		WHERE effective_from<=$1 AND (effective_until IS NULL OR effective_until>$1)
		ORDER BY tenant_id,id,version DESC
		LIMIT $2
	`,at.UTC(),limit)
	if err!=nil{return nil,err};defer rows.Close()
	result:=make([]EscalationPolicy,0)
	for rows.Next(){var p EscalationPolicy;var raw []byte
		if err=rows.Scan(&p.ID,&p.TenantID,&p.Version,&p.EffectiveFrom,&p.EffectiveUntil,&raw,&p.CreatedBy,&p.CreatedAt);err!=nil{return nil,err}
		if err=json.Unmarshal(raw,&p.Steps);err!=nil{return nil,fmt.Errorf("decode escalation policy steps: %w",err)}
		result=append(result,p)
	}
	return result,rows.Err()
}

func (r postgresEscalationRepository) ListEligibleCases(ctx context.Context,p EscalationPolicy,at time.Time,limit int)([]EscalationCase,error){
	if limit<1||limit>500{return nil,ErrEscalationInvalid}
	latestDueAt:=at.UTC()
	for _,step:=range p.Steps { candidateDue:=at.UTC().Add(time.Duration(step.OffsetFromDueSeconds)*time.Second); if candidateDue.After(latestDueAt) { latestDueAt=candidateDue } }
	rows,err:=r.store.DB.Query(ctx,`
		SELECT id,tenant_id,market_code,locale,priority,status,COALESCE(assigned_support_identity_id,''),sla_due_at,updated_at
		FROM support_cases
		WHERE tenant_id=$1 AND market_code IS NOT NULL AND locale IS NOT NULL
		  AND status IN ('open','in_progress','waiting_customer')
		  AND sla_due_at<=$2
		ORDER BY sla_due_at,updated_at,id LIMIT $3
	`,p.TenantID,latestDueAt,limit)
	if err!=nil{return nil,err};defer rows.Close()
	result:=make([]EscalationCase,0)
	for rows.Next(){var c EscalationCase
		if err=rows.Scan(&c.ID,&c.TenantID,&c.MarketID,&c.Locale,&c.Priority,&c.Status,&c.AssignedSupportIdentityID,&c.SLADueAt,&c.UpdatedAt);err!=nil{return nil,err}
		result=append(result,c)
	}
	return result,rows.Err()
}

func (r postgresEscalationRepository) RequestCandidate(ctx context.Context, request EscalationRequest) (EscalationCandidate, bool, error) {
	if r.store == nil || r.store.DB == nil {
		return EscalationCandidate{}, false, ErrEscalationUnavailable
	}
	if request.TenantID == "" || request.ActorID == "" || request.CaseID == "" ||
		request.PolicyID == "" || request.Level < 1 || request.Level > 10 ||
		request.Reason == "" || len(request.Reason) > 500 ||
		!validEscalationRequestIdempotencyKey(request.IdempotencyKey) || request.At.IsZero() {
		return EscalationCandidate{}, false, ErrEscalationInvalid
	}

	tx, err := r.store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeSupportEscalationTx(ctx, tx, request.TenantID, request.ActorID, ActionSupportEscalationRequest); err != nil {
		return EscalationCandidate{}, false, err
	}
	idempotencyKey := escalationOperatorRequestKey(request)
	if existing, found, replayErr := loadOperatorEscalationRequestReplay(ctx, tx, request, idempotencyKey); replayErr != nil {
		return EscalationCandidate{}, false, replayErr
	} else if found {
		if err = tx.Commit(ctx); err != nil {
			return EscalationCandidate{}, false, err
		}
		return existing, false, nil
	}

	var policy EscalationPolicy
	var rawSteps []byte
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,version,effective_from,effective_until,steps,created_by,created_at
		FROM support_escalation_policy_versions
		WHERE tenant_id=$1 AND id=$2 AND effective_from<=$3
		  AND (effective_until IS NULL OR effective_until>$3)
		ORDER BY version DESC LIMIT 1 FOR SHARE
	`, request.TenantID, request.PolicyID, request.At.UTC()).Scan(
		&policy.ID, &policy.TenantID, &policy.Version, &policy.EffectiveFrom,
		&policy.EffectiveUntil, &rawSteps, &policy.CreatedBy, &policy.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	if err = json.Unmarshal(rawSteps, &policy.Steps); err != nil {
		return EscalationCandidate{}, false, fmt.Errorf("decode escalation policy steps: %w", err)
	}
	if err = validateEscalationPolicy(policy, false); err != nil {
		return EscalationCandidate{}, false, ErrEscalationInvalid
	}
	var step *EscalationStep
	for i := range policy.Steps {
		if policy.Steps[i].Level == request.Level {
			step = &policy.Steps[i]
			break
		}
	}
	if step == nil {
		return EscalationCandidate{}, false, ErrEscalationInvalid
	}

	var supportCase EscalationCase
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,market_code,locale,priority,status,
		       COALESCE(assigned_support_identity_id,''),sla_due_at,updated_at
		FROM support_cases
		WHERE tenant_id=$1 AND id=$2
		  AND status IN ('open','in_progress','waiting_customer')
		  AND market_code IS NOT NULL AND locale IS NOT NULL AND sla_due_at IS NOT NULL
		FOR SHARE
	`, request.TenantID, request.CaseID).Scan(
		&supportCase.ID, &supportCase.TenantID, &supportCase.MarketID, &supportCase.Locale,
		&supportCase.Priority, &supportCase.Status, &supportCase.AssignedSupportIdentityID,
		&supportCase.SLADueAt, &supportCase.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	if supportCase.MarketID == "" || supportCase.Locale == "" || supportCase.UpdatedAt.IsZero() {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}

	candidateID, err := newID()
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	candidate := EscalationCandidate{
		ID: candidateID, IdempotencyKey: idempotencyKey, RequestReason: request.Reason,
		TenantID: request.TenantID, CaseID: supportCase.ID, MarketID: supportCase.MarketID,
		Locale: supportCase.Locale, PolicyID: policy.ID, PolicyVersion: policy.Version,
		Level: step.Level, OffsetFromDueSeconds: step.OffsetFromDueSeconds,
		TriggerAt: request.At.UTC(), SLADueAt: supportCase.SLADueAt.UTC(),
		ObservedAt: request.At.UTC(), CaseUpdatedAt: supportCase.UpdatedAt.UTC(),
		CaseStatus: supportCase.Status, CasePriority: supportCase.Priority,
		CurrentAssigneeID: supportCase.AssignedSupportIdentityID,
		TargetTeamID: step.TargetTeamID, TargetSupportIdentityID: step.TargetSupportIdentityID,
		TargetPriority: step.TargetPriority, Status: "pending",
	}
	created, err := scanEscalationCandidate(tx.QueryRow(ctx, `
		INSERT INTO support_escalation_candidates
			(id,idempotency_key,tenant_id,case_id,market_code,locale,policy_id,policy_version,
			 level,offset_from_due_seconds,trigger_at,sla_due_at,observed_at,case_updated_at,
			 case_status,case_priority,current_assignee_id,target_team_id,target_support_identity_id,
			 target_priority,status,request_reason)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)
		ON CONFLICT(idempotency_key) DO NOTHING
		RETURNING `+escalationCandidateColumns,
		candidate.ID, candidate.IdempotencyKey, candidate.TenantID, candidate.CaseID,
		candidate.MarketID, candidate.Locale, candidate.PolicyID, candidate.PolicyVersion,
		candidate.Level, candidate.OffsetFromDueSeconds, candidate.TriggerAt, candidate.SLADueAt,
		candidate.ObservedAt, candidate.CaseUpdatedAt, candidate.CaseStatus, candidate.CasePriority,
		nullIfEmpty(candidate.CurrentAssigneeID), nullIfEmpty(candidate.TargetTeamID),
		nullIfEmpty(candidate.TargetSupportIdentityID), nullIfEmpty(candidate.TargetPriority),
		candidate.Status, candidate.RequestReason,
	))
	if errors.Is(err, ErrEscalationConflict) {
		existing, found, replayErr := loadOperatorEscalationRequestReplay(ctx, tx, request, idempotencyKey)
		if replayErr != nil {
			return EscalationCandidate{}, false, replayErr
		}
		if !found {
			return EscalationCandidate{}, false, ErrEscalationConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return EscalationCandidate{}, false, err
		}
		return existing, false, nil
	}
	if err != nil {
		return EscalationCandidate{}, false, err
	}

	before, err := json.Marshal(map[string]any{
		"status": supportCase.Status, "priority": supportCase.Priority,
		"assigned_support_identity_id": supportCase.AssignedSupportIdentityID,
		"updated_at": supportCase.UpdatedAt.UTC(),
	})
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	after, err := json.Marshal(map[string]any{
		"status": created.Status, "source": "operator_request", "policy_id": created.PolicyID,
		"policy_version": created.PolicyVersion, "level": created.Level,
		"request_reason": created.RequestReason, "trigger_at": created.TriggerAt.UTC(),
	})
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO support_escalation_events
			(tenant_id,candidate_id,case_id,actor_identity_id,event_type,actor_kind,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,'candidate_created','operator',$5,$6::jsonb,$7::jsonb)
	`, created.TenantID, created.ID, created.CaseID, request.ActorID, request.Reason, before, after); err != nil {
		return EscalationCandidate{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return EscalationCandidate{}, false, err
	}
	return created, true, nil
}

func loadOperatorEscalationRequestReplay(ctx context.Context, tx pgx.Tx, request EscalationRequest, idempotencyKey string) (EscalationCandidate, bool, error) {
	existing, err := scanEscalationCandidate(tx.QueryRow(ctx, `
		SELECT `+escalationCandidateColumns+`
		FROM support_escalation_candidates
		WHERE tenant_id=$1 AND idempotency_key=$2
		FOR UPDATE
	`, request.TenantID, idempotencyKey))
	if errors.Is(err, ErrEscalationConflict) {
		return EscalationCandidate{}, false, nil
	}
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	var actorID, reason string
	err = tx.QueryRow(ctx, `
		SELECT actor_identity_id,reason
		FROM support_escalation_events
		WHERE tenant_id=$1 AND candidate_id=$2
		  AND event_type='candidate_created' AND actor_kind='operator'
		ORDER BY id LIMIT 1
	`, request.TenantID, existing.ID).Scan(&actorID, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}
	if err != nil {
		return EscalationCandidate{}, false, err
	}
	if actorID != request.ActorID || reason != request.Reason ||
		existing.RequestReason != request.Reason || existing.CaseID != request.CaseID ||
		existing.PolicyID != request.PolicyID || existing.Level != request.Level {
		return EscalationCandidate{}, false, ErrEscalationConflict
	}
	return existing, true, nil
}

func (r postgresEscalationRepository) CreateCandidate(ctx context.Context,c EscalationCandidate)(EscalationCandidate,bool,error){
	if r.store==nil||r.store.DB==nil{return EscalationCandidate{},false,ErrEscalationUnavailable}
	if c.ID==""{id,err:=newID();if err!=nil{return EscalationCandidate{},false,err};c.ID=id}
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return EscalationCandidate{},false,err};defer tx.Rollback(ctx)
	row:=tx.QueryRow(ctx,`
		INSERT INTO support_escalation_candidates
			(id,idempotency_key,tenant_id,case_id,market_code,locale,policy_id,policy_version,
			 level,offset_from_due_seconds,trigger_at,sla_due_at,observed_at,case_updated_at,
			 case_status,case_priority,current_assignee_id,target_team_id,target_support_identity_id,
			 target_priority,status)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		ON CONFLICT(idempotency_key) DO NOTHING
		RETURNING `+escalationCandidateColumns,
		c.ID,c.IdempotencyKey,c.TenantID,c.CaseID,c.MarketID,c.Locale,c.PolicyID,c.PolicyVersion,
		c.Level,c.OffsetFromDueSeconds,c.TriggerAt,c.SLADueAt,c.ObservedAt,c.CaseUpdatedAt,
		c.CaseStatus,c.CasePriority,nullIfEmpty(c.CurrentAssigneeID),nullIfEmpty(c.TargetTeamID),
		nullIfEmpty(c.TargetSupportIdentityID),nullIfEmpty(c.TargetPriority),c.Status)
	created,err:=scanEscalationCandidate(row)
	if errors.Is(err,ErrEscalationConflict){
		_ = tx.Rollback(ctx)
		existing,readErr:=r.GetCandidateByKey(ctx,c.TenantID,c.IdempotencyKey)
		return existing,false,readErr
	}
	if err!=nil{return EscalationCandidate{},false,err}
	before:=[]byte(`{}`)
	after,err:=json.Marshal(map[string]any{
		"status":created.Status,"policy_id":created.PolicyID,"policy_version":created.PolicyVersion,
		"level":created.Level,"trigger_at":created.TriggerAt.UTC(),"sla_due_at":created.SLADueAt.UTC(),
		"market_code":created.MarketID,"locale":created.Locale,
		"target_support_identity_id":created.TargetSupportIdentityID,"target_team_id":created.TargetTeamID,
	})
	if err!=nil{return EscalationCandidate{},false,err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO support_escalation_events
			(tenant_id,candidate_id,case_id,actor_identity_id,event_type,actor_kind,reason,before_state,after_state)
		VALUES($1,$2,$3,NULL,'candidate_created','system','SLA risk candidate generated',$4::jsonb,$5::jsonb)
	`,created.TenantID,created.ID,created.CaseID,before,after);err!=nil{return EscalationCandidate{},false,err}
	if err=tx.Commit(ctx);err!=nil{return EscalationCandidate{},false,err}
	return created,true,nil
}

func nullIfEmpty(s string) any { if s=="" {return nil}; return s }

func (r postgresEscalationRepository) GetCandidateByKey(ctx context.Context,tenant,key string)(EscalationCandidate,error){
	return scanEscalationCandidate(r.store.DB.QueryRow(ctx,`SELECT `+escalationCandidateColumns+` FROM support_escalation_candidates WHERE tenant_id=$1 AND idempotency_key=$2`,tenant,key))
}
func (r postgresEscalationRepository) GetCandidate(ctx context.Context,tenant,id string)(EscalationCandidate,error){
	return scanEscalationCandidate(r.store.DB.QueryRow(ctx,`SELECT `+escalationCandidateColumns+` FROM support_escalation_candidates WHERE tenant_id=$1 AND id=$2`,tenant,id))
}
func (r postgresEscalationRepository) ListCandidates(ctx context.Context,tenant string,f EscalationQueueFilter,limit int)([]EscalationCandidate,error){
	if tenant==""||limit<1||limit>200{return nil,ErrEscalationInvalid}
	rows,err:=r.store.DB.Query(ctx,`
		SELECT `+escalationCandidateColumns+`
		FROM support_escalation_candidates
		WHERE tenant_id=$1 AND ($2='' OR market_code=$2) AND ($3='' OR case_priority=$3)
		  AND ($4='' OR status=$4) AND ($5::timestamptz IS NULL OR sla_due_at >= $5)
		  AND ($6::timestamptz IS NULL OR sla_due_at < $6)
		ORDER BY sla_due_at,case_priority,created_at,id LIMIT $7
	`,tenant,f.MarketID,f.Priority,f.Status,f.DueFrom,f.DueUntil,limit)
	if err!=nil{return nil,err};defer rows.Close()
	result:=make([]EscalationCandidate,0)
	for rows.Next(){c,scanErr:=scanEscalationCandidate(rows);if scanErr!=nil{return nil,scanErr};result=append(result,c)}
	return result,rows.Err()
}

func authorizeSupportEscalationTx(ctx context.Context,tx pgx.Tx,tenant,identity string,action Action)error{
	if tenant==""||identity==""||(action!=ActionSupportCaseRead&&action!=ActionSupportEscalationManage&&action!=ActionSupportEscalationApprove&&action!=ActionSupportEscalationRequest){return ErrForbidden}
	var id string
	err:=tx.QueryRow(ctx,`
		SELECT agent.identity_id
		FROM support_agents agent
		JOIN support_agent_action_grants g
		  ON g.tenant_id=agent.tenant_id AND g.identity_id=agent.identity_id
		 AND g.action=$3 AND g.revoked_at IS NULL
		WHERE agent.tenant_id=$1 AND agent.identity_id=$2 AND agent.active=true
		FOR SHARE OF agent,g
	`,tenant,identity,string(action)).Scan(&id)
	if errors.Is(err,pgx.ErrNoRows){return ErrForbidden}
	return err
}

func markEscalationCandidateStale(ctx context.Context,tx pgx.Tx,c EscalationCandidate,actor,reason string) error {
	before,_:=json.Marshal(map[string]any{"status":"pending","case_updated_at":c.CaseUpdatedAt.UTC()})
	after,_:=json.Marshal(map[string]any{"status":"stale","reason":reason})
	if _,err:=tx.Exec(ctx,`UPDATE support_escalation_candidates SET status='stale' WHERE tenant_id=$1 AND id=$2 AND status='pending'`,c.TenantID,c.ID);err!=nil{return err}
	_,err:=tx.Exec(ctx,`
		INSERT INTO support_escalation_events
			(tenant_id,candidate_id,case_id,actor_identity_id,event_type,actor_kind,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,'stale','operator',$5,$6::jsonb,$7::jsonb)
	`,c.TenantID,c.ID,c.CaseID,actor,reason,before,after)
	return err
}

// lockAndResolveSupportTeamTx shares the team-row serialization point with every team mutation.
// Keep the team, active memberships and support-agent rows locked until assignment and snapshot commit.
func lockAndResolveSupportTeamTx(ctx context.Context, tx pgx.Tx, tenantID, teamID string) (SupportTeamResolution, error) {
	team, err := scanSupportTeam(tx.QueryRow(ctx, `
		SELECT `+supportTeamColumns+`
		FROM support_teams
		WHERE tenant_id=$1 AND id=$2 AND status='active'
		FOR UPDATE
	`, tenantID, teamID))
	if errors.Is(err, pgx.ErrNoRows) {
		return SupportTeamResolution{}, ErrSupportTeamUnavailable
	}
	if err != nil {
		return SupportTeamResolution{}, err
	}
	rows, err := tx.Query(ctx, `
		SELECT membership.id,membership.tenant_id,membership.team_id,membership.identity_id,
		       membership.added_at,membership.added_by_identity_id,membership.removed_at,
		       membership.removed_by_identity_id,membership.remove_reason,
		       agent.identity_id,agent.tenant_id,agent.active
		FROM support_team_memberships membership
		JOIN support_agents agent
		  ON agent.tenant_id=membership.tenant_id AND agent.identity_id=membership.identity_id
		JOIN identity_memberships role_membership
		  ON role_membership.tenant_id=membership.tenant_id
		 AND role_membership.identity_id=membership.identity_id AND role_membership.role='support' AND role_membership.status='active'
		WHERE membership.tenant_id=$1 AND membership.team_id=$2 AND membership.removed_at IS NULL
		ORDER BY membership.identity_id,membership.id
		FOR SHARE OF membership,agent,role_membership
	`, tenantID, teamID)
	if err != nil {
		return SupportTeamResolution{}, err
	}
	defer rows.Close()
	memberships := make([]SupportTeamMembership, 0)
	agents := make(map[string]SupportTeamAgent)
	for rows.Next() {
		var membership SupportTeamMembership
		var agent SupportTeamAgent
		if err = rows.Scan(
			&membership.ID,&membership.TenantID,&membership.TeamID,&membership.IdentityID,
			&membership.AddedAt,&membership.AddedByIdentityID,&membership.RemovedAt,
			&membership.RemovedByIdentityID,&membership.RemoveReason,
			&agent.IdentityID,&agent.TenantID,&agent.Active,
		); err != nil {
			return SupportTeamResolution{}, err
		}
		memberships = append(memberships, membership)
		agents[agent.IdentityID] = agent
	}
	if err = rows.Err(); err != nil {
		return SupportTeamResolution{}, err
	}
	return ResolveSupportTeamMembers(team, tenantID, memberships, agents)
}

func selectSupportTeamMember(caseID string, members []ResolvedSupportTeamMember) (ResolvedSupportTeamMember, error) {
	if len(members) == 0 {
		return ResolvedSupportTeamMember{}, ErrSupportTeamEmpty
	}
	digest := sha256.Sum256([]byte(caseID))
	index := binary.BigEndian.Uint64(digest[:8]) % uint64(len(members))
	return members[index], nil
}

func (r postgresEscalationRepository) ApproveCandidate(ctx context.Context,a EscalationApproval,expected EscalationCandidate)(EscalationCandidate,error){
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return EscalationCandidate{},err};defer tx.Rollback(ctx)
	if err=authorizeSupportEscalationTx(ctx,tx,a.TenantID,a.ActorID,ActionSupportEscalationApprove);err!=nil{return EscalationCandidate{},err}
	c,err:=scanEscalationCandidate(tx.QueryRow(ctx,`SELECT `+escalationCandidateColumns+` FROM support_escalation_candidates WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,a.TenantID,a.CandidateID));if err!=nil{return EscalationCandidate{},err}
	if c.Status!="pending"||c.CaseUpdatedAt.IsZero()||!c.CaseUpdatedAt.Equal(a.ExpectedCaseUpdatedAt)||
		(c.TargetTeamID==""&&c.TargetSupportIdentityID=="")||(c.TargetTeamID!=""&&c.TargetSupportIdentityID!=""){
		return EscalationCandidate{},ErrEscalationConflict
	}
	var policyEffective bool
	err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM support_escalation_policy_versions WHERE tenant_id=$1 AND id=$2 AND version=$3 AND effective_from<=$4 AND (effective_until IS NULL OR effective_until>$4))`,a.TenantID,c.PolicyID,c.PolicyVersion,a.At.UTC()).Scan(&policyEffective)
	if err!=nil{return EscalationCandidate{},err}
	if !policyEffective{
		if staleErr:=markEscalationCandidateStale(ctx,tx,c,a.ActorID,"escalation policy version is no longer effective");staleErr!=nil{return EscalationCandidate{},staleErr}
		if commitErr:=tx.Commit(ctx);commitErr!=nil{return EscalationCandidate{},commitErr}
		return EscalationCandidate{},ErrEscalationConflict
	}
	if a.Notify&&(a.Template==nil||!a.Template.Approved||a.Template.Revision<1||a.Template.TenantID!=a.TenantID||a.Template.MarketID!=c.MarketID||a.Template.Locale!=c.Locale){return EscalationCandidate{},ErrEscalationUnavailable}
	var caseUpdated time.Time
	var caseStatus,priority string
	var assignee *string
	err=tx.QueryRow(ctx,`SELECT updated_at,status,priority,assigned_support_identity_id FROM support_cases WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,a.TenantID,c.CaseID).Scan(&caseUpdated,&caseStatus,&priority,&assignee)
	if errors.Is(err,pgx.ErrNoRows){
		if staleErr:=markEscalationCandidateStale(ctx,tx,c,a.ActorID,"support case no longer exists");staleErr!=nil{return EscalationCandidate{},staleErr}
		if commitErr:=tx.Commit(ctx);commitErr!=nil{return EscalationCandidate{},commitErr}
		return EscalationCandidate{},ErrEscalationConflict
	}
	if err!=nil{return EscalationCandidate{},err}
	if !caseUpdated.Equal(c.CaseUpdatedAt)||caseStatus!=c.CaseStatus||priority!=c.CasePriority{
		if staleErr:=markEscalationCandidateStale(ctx,tx,c,a.ActorID,"support case changed after candidate generation");staleErr!=nil{return EscalationCandidate{},staleErr}
		if commitErr:=tx.Commit(ctx);commitErr!=nil{return EscalationCandidate{},commitErr}
		return EscalationCandidate{},ErrEscalationConflict
	}

	selectedIdentityID:=c.TargetSupportIdentityID
	resolvedIdentityID:=""
	var resolvedTeamVersion any
	var teamSnapshot any
	var snapshotJSON []byte
	if c.TargetTeamID!=""{
		resolution,resolveErr:=lockAndResolveSupportTeamTx(ctx,tx,a.TenantID,c.TargetTeamID)
		if resolveErr!=nil{
			if errors.Is(resolveErr,ErrSupportTeamUnavailable)||errors.Is(resolveErr,ErrSupportTeamEmpty)||errors.Is(resolveErr,ErrSupportTeamAmbiguous)||errors.Is(resolveErr,ErrSupportTeamInvalid){
				reason:="support team or active membership changed before approval"
				if errors.Is(resolveErr,ErrSupportTeamEmpty){reason="support team has no active members"}
				if staleErr:=markEscalationCandidateStale(ctx,tx,c,a.ActorID,reason);staleErr!=nil{return EscalationCandidate{},staleErr}
				if commitErr:=tx.Commit(ctx);commitErr!=nil{return EscalationCandidate{},commitErr}
				return EscalationCandidate{},ErrEscalationConflict
			}
			return EscalationCandidate{},resolveErr
		}
		selected,selectErr:=selectSupportTeamMember(c.CaseID,resolution.Members)
		if selectErr!=nil{
			if staleErr:=markEscalationCandidateStale(ctx,tx,c,a.ActorID,"support team has no resolvable active members");staleErr!=nil{return EscalationCandidate{},staleErr}
			if commitErr:=tx.Commit(ctx);commitErr!=nil{return EscalationCandidate{},commitErr}
			return EscalationCandidate{},ErrEscalationConflict
		}
		selectedIdentityID=selected.IdentityID
		snapshotJSON,err=json.Marshal(map[string]any{
			"team_id":resolution.TeamID,
			"tenant_id":resolution.TenantID,
			"team_version":resolution.TeamVersion,
			"members":resolution.Members,
			"selected_identity_id":selected.IdentityID,
			"selected_membership_id":selected.MembershipID,
			"selection_algorithm":"sha256-case-id-modulo-sorted-members-v1",
		})
		if err!=nil{return EscalationCandidate{},err}
		resolvedIdentityID=selected.IdentityID
		resolvedTeamVersion=resolution.TeamVersion
		teamSnapshot=snapshotJSON
		c.ResolvedSupportIdentityID=selected.IdentityID
		c.ResolvedTeamVersion=resolution.TeamVersion
		c.TeamResolutionSnapshot=append(c.TeamResolutionSnapshot[:0],snapshotJSON...)
	}else{
		var activeIdentity string
		err=tx.QueryRow(ctx,`SELECT identity_id FROM support_agents WHERE tenant_id=$1 AND identity_id=$2 AND active=true FOR SHARE`,a.TenantID,c.TargetSupportIdentityID).Scan(&activeIdentity)
		if errors.Is(err,pgx.ErrNoRows){
			if staleErr:=markEscalationCandidateStale(ctx,tx,c,a.ActorID,"target support agent is no longer active");staleErr!=nil{return EscalationCandidate{},staleErr}
			if commitErr:=tx.Commit(ctx);commitErr!=nil{return EscalationCandidate{},commitErr}
			return EscalationCandidate{},ErrEscalationConflict
		}
		if err!=nil{return EscalationCandidate{},err}
	}

	before,_:=json.Marshal(map[string]any{"status":caseStatus,"priority":priority,"assigned_support_identity_id":assignee})
	newPriority:=priority
	if c.TargetPriority!=""{newPriority=c.TargetPriority}
	_,err=tx.Exec(ctx,`UPDATE support_cases SET assigned_support_identity_id=$3,priority=$4,updated_at=now() WHERE tenant_id=$1 AND id=$2`,a.TenantID,c.CaseID,selectedIdentityID,newPriority)
	if err!=nil{return EscalationCandidate{},err}
	afterState:=map[string]any{"status":caseStatus,"priority":newPriority,"assigned_support_identity_id":selectedIdentityID}
	if c.TargetTeamID!=""{
		afterState["target_team_id"]=c.TargetTeamID
		afterState["resolved_team_version"]=c.ResolvedTeamVersion
		afterState["team_resolution_snapshot"]=json.RawMessage(snapshotJSON)
	}
	after,err:=json.Marshal(afterState)
	if err!=nil{return EscalationCandidate{},err}
	if _,err=tx.Exec(ctx,`INSERT INTO support_case_events(case_id,actor_identity_id,action,reason,before_state,after_state) VALUES($1,$2,'assigned',$3,$4::jsonb,$5::jsonb)`,c.CaseID,a.ActorID,a.Reason,before,after);err!=nil{return EscalationCandidate{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE support_escalation_candidates
		SET status='approved',resolved_support_identity_id=NULLIF($3,''),
			resolved_team_version=$4,team_resolution_snapshot=$5::jsonb
		WHERE tenant_id=$1 AND id=$2 AND status='pending'
	`,a.TenantID,c.ID,resolvedIdentityID,resolvedTeamVersion,teamSnapshot);err!=nil{return EscalationCandidate{},err}
	if _,err=tx.Exec(ctx,`INSERT INTO support_escalation_events(tenant_id,candidate_id,case_id,actor_identity_id,event_type,actor_kind,reason,before_state,after_state) VALUES($1,$2,$3,$4,'approved','operator',$5,$6::jsonb,$7::jsonb)`,a.TenantID,c.ID,c.CaseID,a.ActorID,a.Reason,before,after);err!=nil{return EscalationCandidate{},err}
	if a.Notify{
		data,_:=json.Marshal(map[string]any{"candidate_id":c.ID,"case_id":c.CaseID,"template_id":a.Template.ID,"template_revision":a.Template.Revision,"market_code":c.MarketID,"locale":c.Locale,"target_team_id":c.TargetTeamID,"assigned_support_identity_id":selectedIdentityID})
		eventID,idErr:=newID();if idErr!=nil{return EscalationCandidate{},idErr}
		if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
			ID:eventID,Type:"support.escalation.approved",Version:1,OccurredAt:a.At.UTC(),
			TenantID:a.TenantID,Aggregate:outbox.EventAggregate{Type:"support_escalation",ID:c.ID},Data:data,
		});err!=nil{return EscalationCandidate{},err}
	}
	if err=tx.Commit(ctx);err!=nil{return EscalationCandidate{},err}
	c.Status="approved";c.CaseStatus=caseStatus;c.CasePriority=newPriority;c.CurrentAssigneeID=selectedIdentityID
	return c,nil
}


func (r postgresEscalationRepository) RejectCandidate(ctx context.Context,tenant,id,actor,reason string,at time.Time)(EscalationCandidate,error){
	tx,err:=r.store.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return EscalationCandidate{},err};defer tx.Rollback(ctx)
	if err=authorizeSupportEscalationTx(ctx,tx,tenant,actor,ActionSupportEscalationApprove);err!=nil{return EscalationCandidate{},err}
	c,err:=scanEscalationCandidate(tx.QueryRow(ctx,`SELECT `+escalationCandidateColumns+` FROM support_escalation_candidates WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,tenant,id));if err!=nil{return EscalationCandidate{},err}
	if c.Status!="pending"{return EscalationCandidate{},ErrEscalationConflict}
	before,_:=json.Marshal(map[string]any{"status":c.Status})
	_,err=tx.Exec(ctx,`UPDATE support_escalation_candidates SET status='rejected' WHERE tenant_id=$1 AND id=$2`,tenant,id);if err!=nil{return EscalationCandidate{},err}
	after,_:=json.Marshal(map[string]any{"status":"rejected"})
	if _,err=tx.Exec(ctx,`INSERT INTO support_escalation_events(tenant_id,candidate_id,case_id,actor_identity_id,event_type,actor_kind,reason,before_state,after_state) VALUES($1,$2,$3,$4,'rejected','operator',$5,$6::jsonb,$7::jsonb)`,tenant,id,c.CaseID,actor,reason,before,after);err!=nil{return EscalationCandidate{},err}
	if err=tx.Commit(ctx);err!=nil{return EscalationCandidate{},err}
	c.Status="rejected";return c,nil
}

