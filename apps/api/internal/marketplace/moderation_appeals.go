package marketplace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	moderationdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/moderation"
)

func scanModerationAppealWithCase(row pgx.Row) (moderationdomain.Appeal,moderationdomain.Case,error) {
	var appeal moderationdomain.Appeal
	var caseRecord moderationdomain.Case
	var snapshot []byte
	err:=row.Scan(
		&appeal.ID,&appeal.TenantID,&appeal.CaseID,&appeal.CaseDecisionVersion,&appeal.AppellantIdentityID,&appeal.OriginalModeratorIdentityID,
		&appeal.AssignedReviewerIdentityID,&appeal.Status,&appeal.ReasonCode,&appeal.Reason,
		&appeal.Decision,&appeal.DecisionReasonCode,&appeal.DecisionReason,&appeal.CreatedAt,&appeal.AssignedAt,&appeal.DecidedAt,
		&caseRecord.ID,&caseRecord.TenantID,&caseRecord.SourceType,&caseRecord.SourceID,&caseRecord.SourceVersion,
		&caseRecord.SourceHash,&snapshot,&caseRecord.SourceAuthorIdentityID,&caseRecord.PolicyVersion,
		&caseRecord.Status,&caseRecord.ActionCode,&caseRecord.Disposition,&caseRecord.ModeratorIdentityID,
		&caseRecord.ReasonCode,&caseRecord.ReasonDetail,&caseRecord.DecisionVersion,&caseRecord.CreatedAt,&caseRecord.UpdatedAt,
	)
	if err!=nil{return moderationdomain.Appeal{},moderationdomain.Case{},err}
	caseRecord.SourceSnapshot=append([]byte(nil),snapshot...)
	return appeal,caseRecord,nil
}

func moderationAppealQueueItem(appeal moderationdomain.Appeal, caseRecord moderationdomain.Case) ModerationAppealQueueItem {
	return ModerationAppealQueueItem{
		ID:appeal.ID,CaseID:appeal.CaseID,CaseDecisionVersion:appeal.CaseDecisionVersion,AppellantIdentityID:appeal.AppellantIdentityID,
		OriginalModeratorIdentityID:appeal.OriginalModeratorIdentityID,
		AssignedReviewerIdentityID:appeal.AssignedReviewerIdentityID,Status:appeal.Status,
		ReasonCode:appeal.ReasonCode,Reason:appeal.Reason,
		SourceType:caseRecord.SourceType,SourceID:caseRecord.SourceID,SourceVersion:caseRecord.SourceVersion,
		SourceHash:caseRecord.SourceHash,SourceSnapshot:caseRecord.SourceSnapshot,
		SourceAuthorIdentityID:caseRecord.SourceAuthorIdentityID,PolicyVersion:caseRecord.PolicyVersion,
		CaseStatus:caseRecord.Status,ActionCode:caseRecord.ActionCode,Disposition:caseRecord.Disposition,
		ModeratorReasonCode:caseRecord.ReasonCode,ModeratorReasonDetail:caseRecord.ReasonDetail,
		CreatedAt:appeal.CreatedAt,AssignedAt:appeal.AssignedAt,
	}
}

const moderationAppealCaseSelect = `
	SELECT a.id,a.tenant_id,a.case_id,a.case_decision_version,a.appellant_identity_id,a.original_moderator_identity_id,
		COALESCE(a.assigned_reviewer_identity_id,''),a.status,a.reason_code,a.reason,
		a.decision,a.decision_reason_code,a.decision_reason,a.created_at,a.assigned_at,a.decided_at,
		c.id,c.tenant_id,c.source_type,c.source_id,c.source_version,c.source_hash,c.source_snapshot,
		c.source_author_identity_id,c.policy_version,c.status,c.action_code,c.disposition,
		COALESCE(c.moderator_identity_id,''),c.reason_code,c.reason_detail,c.decision_version,c.created_at,c.updated_at
	FROM trust_moderation_appeals a
	JOIN trust_moderation_cases c ON c.id=a.case_id AND c.tenant_id=a.tenant_id
`

func scanModerationAppeal(row pgx.Row) (moderationdomain.Appeal,error) {
	var appeal moderationdomain.Appeal
	err:=row.Scan(&appeal.ID,&appeal.TenantID,&appeal.CaseID,&appeal.CaseDecisionVersion,
		&appeal.AppellantIdentityID,&appeal.OriginalModeratorIdentityID,&appeal.AssignedReviewerIdentityID,
		&appeal.Status,&appeal.ReasonCode,&appeal.Reason,&appeal.Decision,&appeal.DecisionReasonCode,
		&appeal.DecisionReason,&appeal.CreatedAt,&appeal.AssignedAt,&appeal.DecidedAt)
	return appeal,err
}

const moderationAppealSelect = `
	SELECT id,tenant_id,case_id,case_decision_version,appellant_identity_id,original_moderator_identity_id,
		COALESCE(assigned_reviewer_identity_id,''),status,reason_code,reason,decision,
		decision_reason_code,decision_reason,created_at,assigned_at,decided_at
	FROM trust_moderation_appeals
`

func lockModerationAppealAndCaseTx(ctx context.Context,tx pgx.Tx,tenantID,appealID string)(moderationdomain.Appeal,moderationdomain.Case,error) {
	var caseID string
	err:=tx.QueryRow(ctx,`SELECT case_id FROM trust_moderation_appeals WHERE id=$1 AND tenant_id=$2`,appealID,tenantID).Scan(&caseID)
	if errors.Is(err,pgx.ErrNoRows){return moderationdomain.Appeal{},moderationdomain.Case{},ErrModerationAppealNotFound}
	if err!=nil{return moderationdomain.Appeal{},moderationdomain.Case{},err}
	caseRecord,err:=scanModerationCase(tx.QueryRow(ctx,moderationCaseSelect+` WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,caseID,tenantID))
	if errors.Is(err,pgx.ErrNoRows){return moderationdomain.Appeal{},moderationdomain.Case{},ErrModerationCaseNotFound}
	if err!=nil{return moderationdomain.Appeal{},moderationdomain.Case{},err}
	appeal,err:=scanModerationAppeal(tx.QueryRow(ctx,moderationAppealSelect+` WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,appealID,tenantID))
	if errors.Is(err,pgx.ErrNoRows){return moderationdomain.Appeal{},moderationdomain.Case{},ErrModerationAppealNotFound}
	if err!=nil{return moderationdomain.Appeal{},moderationdomain.Case{},err}
	return appeal,caseRecord,nil
}

func (s *Store) SubmitModerationAppeal(ctx context.Context, actor Actor, caseID, reasonCode, reason string) (ModerationAuthorAppeal,error) {
	caseID=strings.TrimSpace(caseID);reasonCode=strings.TrimSpace(reasonCode);reason=strings.TrimSpace(reason)
	if s==nil||s.DB==nil||(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional)||caseID==""||reasonCode==""||reason=="" {
		return ModerationAuthorAppeal{},ErrForbidden
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationAuthorAppeal{},err}
	defer tx.Rollback(ctx)
	var policyVersion string
	if err=tx.QueryRow(ctx,`SELECT policy_version FROM trust_moderation_cases WHERE id=$1 AND tenant_id=$2`,caseID,actor.TenantID).Scan(&policyVersion);errors.Is(err,pgx.ErrNoRows){
		return ModerationAuthorAppeal{},ErrModerationCaseNotFound
	}else if err!=nil{return ModerationAuthorAppeal{},err}
	policy,_,_,err:=loadModerationPolicyTx(ctx,tx,actor.TenantID,policyVersion,false)
	if err!=nil{return ModerationAuthorAppeal{},err}
	caseRecord,err:=scanModerationCase(tx.QueryRow(ctx,moderationCaseSelect+` WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,caseID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return ModerationAuthorAppeal{},ErrModerationCaseNotFound}
	if err!=nil{return ModerationAuthorAppeal{},err}
	if caseRecord.PolicyVersion!=policyVersion{return ModerationAuthorAppeal{},ErrModerationConflict}
	if err=moderationdomain.CanSubmitAppeal(caseRecord,policy,actor.SubjectID);err!=nil{return ModerationAuthorAppeal{},err}
	if !policy.AllowsReason(reasonCode){return ModerationAuthorAppeal{},moderationdomain.ErrReasonCodeNotAllowed}
	id,err:=newID();if err!=nil{return ModerationAuthorAppeal{},err}
	now:=time.Now().UTC()
	appeal:=moderationdomain.Appeal{
		ID:id,TenantID:actor.TenantID,CaseID:caseID,CaseDecisionVersion:caseRecord.DecisionVersion,AppellantIdentityID:actor.SubjectID,
		OriginalModeratorIdentityID:caseRecord.ModeratorIdentityID,Status:moderationdomain.AppealPending,
		ReasonCode:reasonCode,Reason:reason,CreatedAt:now,
	}
	if _,err=tx.Exec(ctx,`
		INSERT INTO trust_moderation_appeals(
			id,tenant_id,case_id,case_decision_version,appellant_identity_id,original_moderator_identity_id,
			status,reason_code,reason,created_at,updated_at
		) VALUES($1,$2,$3,$4,$5,$6,'pending',$7,$8,$9,$9)
	`,appeal.ID,appeal.TenantID,appeal.CaseID,appeal.CaseDecisionVersion,appeal.AppellantIdentityID,appeal.OriginalModeratorIdentityID,
		appeal.ReasonCode,appeal.Reason,now);err!=nil{return ModerationAuthorAppeal{},err}
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,caseID,appeal.ID,actor,"appeal_submitted",reasonCode,reason,
		moderationAppealState(moderationdomain.Appeal{Status:"new"}),moderationAppealState(appeal),now);err!=nil{return ModerationAuthorAppeal{},err}
	if err=appendModerationOutboxTx(ctx,tx,"trust_moderation_appeal",appeal.ID,"trust.moderation.appeal_submitted",map[string]any{
		"tenant_id":actor.TenantID,"case_id":caseID,"appeal_id":appeal.ID,"appellant_identity_id":actor.SubjectID,
		"policy_version":caseRecord.PolicyVersion,
	});err!=nil{return ModerationAuthorAppeal{},err}
	if err=tx.Commit(ctx);err!=nil{return ModerationAuthorAppeal{},err}
	return ModerationAuthorAppeal{
		ID:appeal.ID,CaseID:appeal.CaseID,Status:appeal.Status,ReasonCode:appeal.ReasonCode,
		Reason:appeal.Reason,CreatedAt:appeal.CreatedAt,
	},nil
}

func (s *Store) ListModerationAppeals(ctx context.Context, actor Actor) ([]ModerationAppealQueueItem,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleOperator{return nil,ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewAppeal);err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,moderationAppealCaseSelect+`
		WHERE a.tenant_id=$1 AND a.status IN ('pending','assigned')
		ORDER BY a.created_at,a.id LIMIT 200
	`,actor.TenantID)
	if err!=nil{return nil,err}
	items:=make([]ModerationAppealQueueItem,0)
	for rows.Next(){
		appeal,caseRecord,scanErr:=scanModerationAppealWithCase(rows)
		if scanErr!=nil{rows.Close();return nil,scanErr}
		items=append(items,moderationAppealQueueItem(appeal,caseRecord))
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return items,nil
}

func (s *Store) AssignModerationAppeal(ctx context.Context, actor Actor, appealID, assignedReviewerIdentityID string) (ModerationAppealQueueItem,error) {
	appealID=strings.TrimSpace(appealID);assignedReviewerIdentityID=strings.TrimSpace(assignedReviewerIdentityID)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||appealID==""||assignedReviewerIdentityID==""{return ModerationAppealQueueItem{},ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationAppealQueueItem{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewAppeal);err!=nil{return ModerationAppealQueueItem{},err}
	appeal,caseRecord,err:=lockModerationAppealAndCaseTx(ctx,tx,actor.TenantID,appealID)
	if errors.Is(err,pgx.ErrNoRows){return ModerationAppealQueueItem{},ErrModerationAppealNotFound}
	if err!=nil{return ModerationAppealQueueItem{},err}
	assignedActor:=Actor{SubjectID:assignedReviewerIdentityID,TenantID:actor.TenantID,Role:RoleOperator}
	if err=authorizeOperatorTx(ctx,tx,assignedActor,Resource{TenantID:actor.TenantID},ActionTrustReviewAppeal);err!=nil{return ModerationAppealQueueItem{},err}
	next,err:=moderationdomain.AssignAppeal(appeal,caseRecord,assignedReviewerIdentityID)
	if err!=nil{return ModerationAppealQueueItem{},err}
	now:=time.Now().UTC()
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,caseRecord.ID,appeal.ID,actor,"appeal_assigned","",
		"",moderationAppealState(appeal),moderationAppealState(next),now);err!=nil{return ModerationAppealQueueItem{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE trust_moderation_appeals SET assigned_reviewer_identity_id=$3,status='assigned',assigned_at=$4,updated_at=$4
		WHERE id=$1 AND tenant_id=$2
	`,appeal.ID,actor.TenantID,assignedReviewerIdentityID,now);err!=nil{return ModerationAppealQueueItem{},err}
	if err=appendModerationOutboxTx(ctx,tx,"trust_moderation_appeal",appeal.ID,"trust.moderation.appeal_assigned",map[string]any{
		"tenant_id":actor.TenantID,"case_id":caseRecord.ID,"appeal_id":appeal.ID,
		"recipient_identity_id":assignedReviewerIdentityID,
	});err!=nil{return ModerationAppealQueueItem{},err}
	if err=tx.Commit(ctx);err!=nil{return ModerationAppealQueueItem{},err}
	next.AssignedAt=&now
	return moderationAppealQueueItem(next,caseRecord),nil
}

func (s *Store) DecideModerationAppeal(ctx context.Context, actor Actor, appealID, decision, reasonCode, reasonDetail string) (ModerationAppealQueueItem,error) {
	appealID=strings.TrimSpace(appealID);decision=strings.TrimSpace(decision);reasonCode=strings.TrimSpace(reasonCode)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||appealID==""||reasonCode==""||strings.TrimSpace(reasonDetail)=="" {
		return ModerationAppealQueueItem{},ErrForbidden
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationAppealQueueItem{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewAppeal);err!=nil{return ModerationAppealQueueItem{},err}
	var caseID string
	if err=tx.QueryRow(ctx,`SELECT case_id FROM trust_moderation_appeals WHERE id=$1 AND tenant_id=$2`,appealID,actor.TenantID).Scan(&caseID);errors.Is(err,pgx.ErrNoRows){
		return ModerationAppealQueueItem{},ErrModerationAppealNotFound
	}else if err!=nil{return ModerationAppealQueueItem{},err}
	var policyVersion string
	if err=tx.QueryRow(ctx,`SELECT policy_version FROM trust_moderation_cases WHERE id=$1 AND tenant_id=$2`,caseID,actor.TenantID).Scan(&policyVersion);errors.Is(err,pgx.ErrNoRows){
		return ModerationAppealQueueItem{},ErrModerationCaseNotFound
	}else if err!=nil{return ModerationAppealQueueItem{},err}
	policy,_,_,err:=loadModerationPolicyTx(ctx,tx,actor.TenantID,policyVersion,false)
	if err!=nil{return ModerationAppealQueueItem{},err}
	appeal,caseRecord,err:=lockModerationAppealAndCaseTx(ctx,tx,actor.TenantID,appealID)
	if err!=nil{return ModerationAppealQueueItem{},err}
	if caseRecord.PolicyVersion!=policyVersion{return ModerationAppealQueueItem{},ErrModerationConflict}
	previousVersion:=caseRecord.DecisionVersion
	nextAppeal,nextCase,err:=moderationdomain.DecideAppeal(appeal,caseRecord,policy,actor.SubjectID,decision,reasonCode,reasonDetail)
	if err!=nil{return ModerationAppealQueueItem{},err}
	now:=time.Now().UTC()
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,caseRecord.ID,appeal.ID,actor,"appeal_decided",reasonCode,reasonDetail,
		moderationAppealState(appeal),moderationAppealState(nextAppeal),now);err!=nil{return ModerationAppealQueueItem{},err}
	caseEventType:="appeal_upheld"
	if decision==moderationdomain.AppealDecisionReverse{caseEventType="appeal_reversed"}
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,caseRecord.ID,appeal.ID,actor,caseEventType,reasonCode,reasonDetail,
		moderationState(caseRecord),moderationState(nextCase),now);err!=nil{return ModerationAppealQueueItem{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE trust_moderation_cases SET status=$3,action_code=$4,disposition=$5,
			decision_version=$6,updated_at=$7 WHERE id=$1 AND tenant_id=$2
	`,caseRecord.ID,actor.TenantID,nextCase.Status,nextCase.ActionCode,nextCase.Disposition,nextCase.DecisionVersion,now);err!=nil{return ModerationAppealQueueItem{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE trust_moderation_appeals SET status=$3,decision=$4,decision_reason_code=$5,
			decision_reason=$6,decided_at=$7,updated_at=$7
		WHERE id=$1 AND tenant_id=$2
	`,appeal.ID,actor.TenantID,nextAppeal.Status,nextAppeal.Decision,nextAppeal.DecisionReasonCode,nextAppeal.DecisionReason,now);err!=nil{return ModerationAppealQueueItem{},err}

	// Appeals against the superseded decision version are closed with their own
	// append-only event. This permits unlimited future appeals after an upheld
	// decision without allowing stale reviewers to decide an obsolete version.
	staleRows,err:=tx.Query(ctx,moderationAppealSelect+`
		WHERE tenant_id=$1 AND case_id=$2 AND id<>$3
			AND case_decision_version=$4 AND status IN ('pending','assigned')
		FOR UPDATE
	`,actor.TenantID,caseRecord.ID,appeal.ID,previousVersion)
	if err!=nil{return ModerationAppealQueueItem{},err}
	staleAppeals:=make([]moderationdomain.Appeal,0)
	for staleRows.Next(){
		stale,scanErr:=scanModerationAppeal(staleRows)
		if scanErr!=nil{staleRows.Close();return ModerationAppealQueueItem{},scanErr}
		staleAppeals=append(staleAppeals,stale)
	}
	if err=staleRows.Err();err!=nil{staleRows.Close();return ModerationAppealQueueItem{},err}
	staleRows.Close()
	for _,stale:=range staleAppeals{
		superseded,supersedeErr:=moderationdomain.SupersedeAppeal(stale)
		if supersedeErr!=nil{return ModerationAppealQueueItem{},supersedeErr}
		if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,caseRecord.ID,stale.ID,actor,"appeal_superseded","",
			"case decision version advanced",moderationAppealState(stale),moderationAppealState(superseded),now);err!=nil{return ModerationAppealQueueItem{},err}
		if _,err=tx.Exec(ctx,`
			UPDATE trust_moderation_appeals SET status='superseded',decided_at=$3,updated_at=$3
			WHERE id=$1 AND tenant_id=$2
		`,stale.ID,actor.TenantID,now);err!=nil{return ModerationAppealQueueItem{},err}
		if err=appendModerationOutboxTx(ctx,tx,"trust_moderation_appeal",stale.ID,"trust.moderation.appeal_superseded",map[string]any{
			"tenant_id":actor.TenantID,"case_id":caseRecord.ID,"appeal_id":stale.ID,
			"recipient_identity_id":stale.AppellantIdentityID,"superseded_by_appeal_id":appeal.ID,
		});err!=nil{return ModerationAppealQueueItem{},err}
	}
	if err=appendModerationOutboxTx(ctx,tx,"trust_moderation_appeal",appeal.ID,"trust.moderation.appeal_notice",map[string]any{
		"tenant_id":actor.TenantID,"case_id":caseRecord.ID,"appeal_id":appeal.ID,
		"recipient_identity_id":appeal.AppellantIdentityID,"status":nextAppeal.Status,
		"decision":nextAppeal.Decision,"decision_reason_code":nextAppeal.DecisionReasonCode,
	});err!=nil{return ModerationAppealQueueItem{},err}
	if err=tx.Commit(ctx);err!=nil{return ModerationAppealQueueItem{},err}
	nextAppeal.DecidedAt=&now
	nextCase.UpdatedAt=now
	return moderationAppealQueueItem(nextAppeal,nextCase),nil
}

func (s *Store) ListAuthorModerationAppeals(ctx context.Context, actor Actor) ([]ModerationAuthorAppeal,error) {
	if s==nil||s.DB==nil||(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional){return nil,ErrForbidden}
	rows,err:=s.DB.Query(ctx,`
		SELECT id,case_id,status,reason_code,reason,decision,decision_reason_code,decision_reason,created_at,assigned_at,decided_at
		FROM trust_moderation_appeals
		WHERE tenant_id=$1 AND appellant_identity_id=$2
		ORDER BY created_at DESC,id DESC LIMIT 200
	`,actor.TenantID,actor.SubjectID)
	if err!=nil{return nil,err}
	defer rows.Close()
	items:=make([]ModerationAuthorAppeal,0)
	for rows.Next(){
		var item ModerationAuthorAppeal
		if err=rows.Scan(&item.ID,&item.CaseID,&item.Status,&item.ReasonCode,&item.Reason,&item.Decision,
			&item.DecisionReasonCode,&item.DecisionReason,&item.CreatedAt,&item.AssignedAt,&item.DecidedAt);err!=nil{return nil,err}
		items=append(items,item)
	}
	if err=rows.Err();err!=nil{return nil,err}
	return items,nil
}
