package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
	moderationdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/moderation"
)

var (
	ErrModerationPolicyNotFound = errors.New("moderation policy not found")
	ErrModerationPolicyNotApproved = errors.New("moderation policy is not approved")
	ErrModerationPolicyConflict = errors.New("moderation policy version conflicts with an active case")
	ErrModerationCaseNotFound = errors.New("moderation case not found")
	ErrModerationAppealNotFound = errors.New("moderation appeal not found")
	ErrModerationSourceNotFound = errors.New("moderation source not found")
	ErrModerationSourceConflict = errors.New("moderation source snapshot conflicts with its recorded version")
	ErrModerationConflict = errors.New("moderation lifecycle conflict")
)

type ModerationPolicyRecord struct {
	ID string `json:"id"`
	Version string `json:"version"`
	Status string `json:"status"`
	Policy moderationdomain.Policy `json:"policy"`
	PolicySHA256 string `json:"policy_sha256"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
	ApprovedByIdentityID string `json:"approved_by_identity_id,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
	RetiredByIdentityID string `json:"retired_by_identity_id,omitempty"`
	RetiredAt *time.Time `json:"retired_at,omitempty"`
}

type ModerationReport struct {
	ID string `json:"id"`
	ReporterIdentityID string `json:"reporter_identity_id"`
	ReasonCode string `json:"reason_code"`
	ReasonDetail string `json:"reason_detail,omitempty"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type ModerationCaseQueueItem struct {
	ID string `json:"id"`
	SourceType string `json:"source_type"`
	SourceID string `json:"source_id"`
	SourceVersion string `json:"source_version"`
	SourceHash string `json:"source_hash"`
	SourceSnapshot json.RawMessage `json:"source_snapshot"`
	SourceAuthorIdentityID string `json:"source_author_identity_id"`
	PolicyVersion string `json:"policy_version"`
	Status string `json:"status"`
	ActionCode string `json:"action_code,omitempty"`
	Disposition string `json:"disposition"`
	ModeratorIdentityID string `json:"moderator_identity_id,omitempty"`
	ReasonCode string `json:"reason_code,omitempty"`
	ReasonDetail string `json:"reason_detail,omitempty"`
	DecisionVersion int64 `json:"decision_version"`
	Reports []ModerationReport `json:"reports"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ModerationCaseEvent struct {
	ID int64 `json:"id"`
	AppealID string `json:"appeal_id,omitempty"`
	ActorIdentityID string `json:"actor_identity_id"`
	ActorRole string `json:"actor_role"`
	EventType string `json:"event_type"`
	ReasonCode string `json:"reason_code,omitempty"`
	ReasonDetail string `json:"reason_detail,omitempty"`
	BeforeState json.RawMessage `json:"before_state"`
	AfterState json.RawMessage `json:"after_state"`
	CreatedAt time.Time `json:"created_at"`
}

type ModerationCaseDetail struct {
	Case ModerationCaseQueueItem `json:"case"`
	Events []ModerationCaseEvent `json:"events"`
}

type ModerationAuthorNotice struct {
	CaseID string `json:"case_id"`
	SourceType string `json:"source_type"`
	SourceID string `json:"source_id"`
	PolicyVersion string `json:"policy_version"`
	Status string `json:"status"`
	ActionCode string `json:"action_code,omitempty"`
	Disposition string `json:"disposition"`
	ReasonCode string `json:"reason_code,omitempty"`
	ReasonDetail string `json:"reason_detail,omitempty"`
	AppealAvailable bool `json:"appeal_available"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ModerationAppealQueueItem struct {
	ID string `json:"id"`
	CaseID string `json:"case_id"`
	CaseDecisionVersion int64 `json:"case_decision_version"`
	AppellantIdentityID string `json:"appellant_identity_id"`
	OriginalModeratorIdentityID string `json:"original_moderator_identity_id"`
	AssignedReviewerIdentityID string `json:"assigned_reviewer_identity_id,omitempty"`
	Status string `json:"status"`
	ReasonCode string `json:"reason_code"`
	Reason string `json:"reason"`
	SourceType string `json:"source_type"`
	SourceID string `json:"source_id"`
	SourceVersion string `json:"source_version"`
	SourceHash string `json:"source_hash"`
	SourceSnapshot json.RawMessage `json:"source_snapshot"`
	SourceAuthorIdentityID string `json:"source_author_identity_id"`
	PolicyVersion string `json:"policy_version"`
	CaseStatus string `json:"case_status"`
	ActionCode string `json:"action_code,omitempty"`
	Disposition string `json:"disposition"`
	ModeratorReasonCode string `json:"moderator_reason_code,omitempty"`
	ModeratorReasonDetail string `json:"moderator_reason_detail,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	AssignedAt *time.Time `json:"assigned_at,omitempty"`
}

type ModerationAuthorAppeal struct {
	ID string `json:"id"`
	CaseID string `json:"case_id"`
	Status string `json:"status"`
	ReasonCode string `json:"reason_code"`
	Reason string `json:"reason"`
	Decision string `json:"decision,omitempty"`
	DecisionReasonCode string `json:"decision_reason_code,omitempty"`
	DecisionReason string `json:"decision_reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	AssignedAt *time.Time `json:"assigned_at,omitempty"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
}

type moderationPolicyState struct {
	Status string `json:"status"`
}

type moderationCaseState struct {
	Status string `json:"status"`
	ActionCode string `json:"action_code"`
	Disposition string `json:"disposition"`
	ModeratorIdentityID string `json:"moderator_identity_id"`
	ReasonCode string `json:"reason_code"`
	ReasonDetail string `json:"reason_detail"`
	DecisionVersion int64 `json:"decision_version"`
}

type moderationAppealEventState struct {
	Status string `json:"status"`
	AssignedReviewerIdentityID string `json:"assigned_reviewer_identity_id"`
	Decision string `json:"decision"`
	DecisionReasonCode string `json:"decision_reason_code"`
	DecisionReason string `json:"decision_reason"`
}

func moderationState(item moderationdomain.Case) moderationCaseState {
	return moderationCaseState{
		Status: item.Status, ActionCode: item.ActionCode, Disposition: item.Disposition,
		ModeratorIdentityID: item.ModeratorIdentityID, ReasonCode: item.ReasonCode,
		ReasonDetail: item.ReasonDetail, DecisionVersion: item.DecisionVersion,
	}
}

func moderationAppealState(item moderationdomain.Appeal) moderationAppealEventState {
	return moderationAppealEventState{
		Status: item.Status, AssignedReviewerIdentityID: item.AssignedReviewerIdentityID,
		Decision: item.Decision, DecisionReasonCode: item.DecisionReasonCode,
		DecisionReason: item.DecisionReason,
	}
}

func appendModerationCaseEventTx(ctx context.Context, tx pgx.Tx, tenantID, caseID, appealID string, actor Actor, eventType, reasonCode, reasonDetail string, before, after any, at time.Time) error {
	beforeJSON, err := json.Marshal(before)
	if err != nil { return err }
	afterJSON, err := json.Marshal(after)
	if err != nil { return err }
	var appealValue any
	if strings.TrimSpace(appealID) != "" { appealValue = appealID }
	_, err = tx.Exec(ctx, `
		INSERT INTO trust_moderation_case_events(
			tenant_id,case_id,appeal_id,actor_identity_id,actor_role,event_type,
			reason_code,reason_detail,before_state,after_state,created_at
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10::jsonb,$11)
	`, tenantID,caseID,appealValue,actor.SubjectID,string(actor.Role),eventType,reasonCode,reasonDetail,beforeJSON,afterJSON,at)
	return err
}

func appendModerationOutboxTx(ctx context.Context, tx pgx.Tx, aggregateType, aggregateID, eventType string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil { return err }
	_, err = outbox.Append(ctx,tx,aggregateType,aggregateID,eventType,raw)
	return err
}

func scanModerationCase(row pgx.Row) (moderationdomain.Case, error) {
	var item moderationdomain.Case
	var snapshot []byte
	err := row.Scan(
		&item.ID,&item.TenantID,&item.SourceType,&item.SourceID,&item.SourceVersion,
		&item.SourceHash,&snapshot,&item.SourceAuthorIdentityID,&item.PolicyVersion,
		&item.Status,&item.ActionCode,&item.Disposition,&item.ModeratorIdentityID,
		&item.ReasonCode,&item.ReasonDetail,&item.DecisionVersion,&item.CreatedAt,&item.UpdatedAt,
	)
	if err != nil { return moderationdomain.Case{},err }
	item.SourceSnapshot = append(json.RawMessage(nil),snapshot...)
	return item,nil
}

const moderationCaseSelect = `
	SELECT id,tenant_id,source_type,source_id,source_version,source_hash,source_snapshot,
		source_author_identity_id,policy_version,status,action_code,disposition,
		COALESCE(moderator_identity_id,''),reason_code,reason_detail,decision_version,created_at,updated_at
	FROM trust_moderation_cases
`

func loadModerationPolicyTx(ctx context.Context, tx pgx.Tx, tenantID, version string, requireApproved bool) (moderationdomain.Policy, string, string, error) {
	var raw []byte
	var status, hash string
	err := tx.QueryRow(ctx,`
		SELECT policy_document::text,status,policy_sha256
		FROM trust_moderation_policies
		WHERE tenant_id=$1 AND version=$2
		FOR SHARE
	`,tenantID,version).Scan(&raw,&status,&hash)
	if errors.Is(err,pgx.ErrNoRows) { return moderationdomain.Policy{},"","",ErrModerationPolicyNotFound }
	if err != nil { return moderationdomain.Policy{},"","",err }
	if requireApproved && status!="approved" { return moderationdomain.Policy{},"","",ErrModerationPolicyNotApproved }
	policy,_,canonicalHash,err:=moderationdomain.DecodePolicyDocument(raw)
	if err!=nil { return moderationdomain.Policy{},"","",err }
	if canonicalHash!=hash { return moderationdomain.Policy{},"","",ErrModerationConflict }
	return policy,status,hash,nil
}

func (s *Store) CreateModerationPolicyDraft(ctx context.Context, actor Actor, raw []byte) (ModerationPolicyRecord,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||actor.SubjectID==""||actor.TenantID=="" { return ModerationPolicyRecord{},ErrForbidden }
	policy,canonical,hash,err:=moderationdomain.DecodePolicyDocument(raw)
	if err!=nil { return ModerationPolicyRecord{},err }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return ModerationPolicyRecord{},err }
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionPolicyManage);err!=nil { return ModerationPolicyRecord{},err }
	id,err:=newID();if err!=nil{return ModerationPolicyRecord{},err}
	now:=time.Now().UTC()
	if _,err=tx.Exec(ctx,`
		INSERT INTO trust_moderation_policies(id,tenant_id,version,policy_document,policy_sha256,status,created_by_identity_id,created_at,updated_at)
		VALUES($1,$2,$3,$4::jsonb,$5,'draft',$6,$7,$7)
	`,id,actor.TenantID,policy.Version,canonical,hash,actor.SubjectID,now);err!=nil{return ModerationPolicyRecord{},err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO trust_moderation_policy_events(tenant_id,policy_version,actor_identity_id,action,from_status,to_status,policy_sha256,created_at)
		VALUES($1,$2,$3,'created','','draft',$4,$5)
	`,actor.TenantID,policy.Version,actor.SubjectID,hash,now);err!=nil{return ModerationPolicyRecord{},err}
	if err=tx.Commit(ctx);err!=nil{return ModerationPolicyRecord{},err}
	return ModerationPolicyRecord{ID:id,Version:policy.Version,Status:"draft",Policy:policy,PolicySHA256:hash,CreatedByIdentityID:actor.SubjectID,CreatedAt:now},nil
}

func (s *Store) ApproveModerationPolicy(ctx context.Context, actor Actor, version string) (ModerationPolicyRecord,error) {
	version=strings.TrimSpace(version)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||version=="" { return ModerationPolicyRecord{},ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationPolicyRecord{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionPolicyManage);err!=nil{return ModerationPolicyRecord{},err}
	var record ModerationPolicyRecord
	var raw []byte
	var status,hash string
	err=tx.QueryRow(ctx,`
		SELECT id,policy_document::text,status,policy_sha256,created_by_identity_id,created_at
		FROM trust_moderation_policies WHERE tenant_id=$1 AND version=$2 FOR UPDATE
	`,actor.TenantID,version).Scan(&record.ID,&raw,&status,&hash,&record.CreatedByIdentityID,&record.CreatedAt)
	if errors.Is(err,pgx.ErrNoRows){return ModerationPolicyRecord{},ErrModerationPolicyNotFound}
	if err!=nil{return ModerationPolicyRecord{},err}
	if status!="draft"{return ModerationPolicyRecord{},ErrModerationConflict}
	policy,_,canonicalHash,err:=moderationdomain.DecodePolicyDocument(raw)
	if err!=nil{return ModerationPolicyRecord{},err}
	if canonicalHash!=hash{return ModerationPolicyRecord{},ErrModerationConflict}
	now:=time.Now().UTC()
	if _,err=tx.Exec(ctx,`
		INSERT INTO trust_moderation_policy_events(tenant_id,policy_version,actor_identity_id,action,from_status,to_status,policy_sha256,created_at)
		VALUES($1,$2,$3,'approved','draft','approved',$4,$5)
	`,actor.TenantID,version,actor.SubjectID,hash,now);err!=nil{return ModerationPolicyRecord{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE trust_moderation_policies SET status='approved',approved_by_identity_id=$3,approved_at=$4,updated_at=$4
		WHERE tenant_id=$1 AND version=$2
	`,actor.TenantID,version,actor.SubjectID,now);err!=nil{return ModerationPolicyRecord{},err}
	if err=tx.Commit(ctx);err!=nil{return ModerationPolicyRecord{},err}
	record.Version=version;record.Status="approved";record.Policy=policy;record.PolicySHA256=hash;record.ApprovedByIdentityID=actor.SubjectID;record.ApprovedAt=&now
	return record,nil
}

func (s *Store) RetireModerationPolicy(ctx context.Context, actor Actor, version string) (ModerationPolicyRecord,error) {
	version=strings.TrimSpace(version)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||version=="" { return ModerationPolicyRecord{},ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationPolicyRecord{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionPolicyManage);err!=nil{return ModerationPolicyRecord{},err}
	var record ModerationPolicyRecord
	var raw []byte
	var status,hash string
	err=tx.QueryRow(ctx,`
		SELECT id,policy_document::text,status,policy_sha256,created_by_identity_id,created_at,approved_by_identity_id,approved_at
		FROM trust_moderation_policies WHERE tenant_id=$1 AND version=$2 FOR UPDATE
	`,actor.TenantID,version).Scan(&record.ID,&raw,&status,&hash,&record.CreatedByIdentityID,&record.CreatedAt,&record.ApprovedByIdentityID,&record.ApprovedAt)
	if errors.Is(err,pgx.ErrNoRows){return ModerationPolicyRecord{},ErrModerationPolicyNotFound}
	if err!=nil{return ModerationPolicyRecord{},err}
	if status!="approved"{return ModerationPolicyRecord{},ErrModerationConflict}
	policy,_,canonicalHash,err:=moderationdomain.DecodePolicyDocument(raw)
	if err!=nil{return ModerationPolicyRecord{},err}
	if canonicalHash!=hash{return ModerationPolicyRecord{},ErrModerationConflict}
	now:=time.Now().UTC()
	if _,err=tx.Exec(ctx,`
		INSERT INTO trust_moderation_policy_events(tenant_id,policy_version,actor_identity_id,action,from_status,to_status,policy_sha256,created_at)
		VALUES($1,$2,$3,'retired','approved','retired',$4,$5)
	`,actor.TenantID,version,actor.SubjectID,hash,now);err!=nil{return ModerationPolicyRecord{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE trust_moderation_policies SET status='retired',retired_by_identity_id=$3,retired_at=$4,updated_at=$4
		WHERE tenant_id=$1 AND version=$2
	`,actor.TenantID,version,actor.SubjectID,now);err!=nil{return ModerationPolicyRecord{},err}
	if err=tx.Commit(ctx);err!=nil{return ModerationPolicyRecord{},err}
	record.Version=version;record.Status="retired";record.Policy=policy;record.PolicySHA256=hash;record.RetiredByIdentityID=actor.SubjectID;record.RetiredAt=&now
	return record,nil
}

func (s *Store) ListModerationPolicies(ctx context.Context, actor Actor) ([]ModerationPolicyRecord,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleOperator{return nil,ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionPolicyManage);err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,`
		SELECT id,version,status,policy_document::text,policy_sha256,created_by_identity_id,created_at,
			approved_by_identity_id,approved_at,retired_by_identity_id,retired_at
		FROM trust_moderation_policies WHERE tenant_id=$1 ORDER BY created_at DESC,version
	`,actor.TenantID)
	if err!=nil{return nil,err}
	items:=make([]ModerationPolicyRecord,0)
	for rows.Next(){
		var item ModerationPolicyRecord
		var raw []byte
		var approvedBy,retiredBy *string
		if err=rows.Scan(&item.ID,&item.Version,&item.Status,&raw,&item.PolicySHA256,&item.CreatedByIdentityID,&item.CreatedAt,
			&approvedBy,&item.ApprovedAt,&retiredBy,&item.RetiredAt);err!=nil{rows.Close();return nil,err}
		if approvedBy!=nil{item.ApprovedByIdentityID=*approvedBy}
		if retiredBy!=nil{item.RetiredByIdentityID=*retiredBy}
		item.Policy,_,_,err=moderationdomain.DecodePolicyDocument(raw)
		if err!=nil{rows.Close();return nil,err}
		items=append(items,item)
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return items,nil
}

func (s *Store) CreateModerationReport(ctx context.Context, actor Actor, snapshot moderationdomain.SourceSnapshot, policyVersion, reasonCode, reasonDetail string, evidenceRefs []string) (ModerationCaseQueueItem,error) {
	policyVersion=strings.TrimSpace(policyVersion);reasonCode=strings.TrimSpace(reasonCode)
	if s==nil||s.DB==nil||(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional)||actor.SubjectID==""||
		actor.TenantID==""||policyVersion==""||reasonCode==""||snapshot.TenantID!=actor.TenantID {
		return ModerationCaseQueueItem{},ErrForbidden
	}
	canonicalSnapshot,sourceHash,err:=snapshot.Validate()
	if err!=nil{return ModerationCaseQueueItem{},err}
	if evidenceRefs==nil { evidenceRefs=[]string{} }
	for _,ref:=range evidenceRefs { if strings.TrimSpace(ref)=="" { return ModerationCaseQueueItem{},ErrModerationConflict } }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationCaseQueueItem{},err}
	defer tx.Rollback(ctx)
	lockKeyJSON,_:=json.Marshal([]string{actor.TenantID,snapshot.SourceType,snapshot.SourceID,snapshot.Version})
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,string(lockKeyJSON));err!=nil{
		return ModerationCaseQueueItem{},err
	}
	policy,status,_,err:=loadModerationPolicyTx(ctx,tx,actor.TenantID,policyVersion,true)
	if err!=nil{return ModerationCaseQueueItem{},err}
	if status!="approved"||!policy.AllowsReason(reasonCode){return ModerationCaseQueueItem{},moderationdomain.ErrReasonCodeNotAllowed}

	var item moderationdomain.Case
	item,err=scanModerationCase(tx.QueryRow(ctx,moderationCaseSelect+`
		WHERE tenant_id=$1 AND source_type=$2 AND source_id=$3 AND source_version=$4
			AND status IN ('reported','under_review')
		ORDER BY created_at DESC,id LIMIT 1 FOR UPDATE
	`,actor.TenantID,snapshot.SourceType,snapshot.SourceID,snapshot.Version))
	if err!=nil&&!errors.Is(err,pgx.ErrNoRows){return ModerationCaseQueueItem{},err}
	now:=time.Now().UTC()
	newCase:=errors.Is(err,pgx.ErrNoRows)
	var before any
	if newCase{
		id,idErr:=newID();if idErr!=nil{return ModerationCaseQueueItem{},idErr}
		item=moderationdomain.Case{
			ID:id,TenantID:actor.TenantID,SourceType:snapshot.SourceType,SourceID:snapshot.SourceID,
			SourceVersion:snapshot.Version,SourceHash:sourceHash,SourceSnapshot:canonicalSnapshot,
			SourceAuthorIdentityID:snapshot.AuthorIdentityID,PolicyVersion:policyVersion,
			Status:moderationdomain.CaseReported,Disposition:moderationdomain.DispositionUnchanged,
			CreatedAt:now,UpdatedAt:now,
		}
		if _,err=tx.Exec(ctx,`
			INSERT INTO trust_moderation_cases(
				id,tenant_id,source_type,source_id,source_version,source_hash,source_snapshot,
				source_author_identity_id,reporter_identity_id,policy_version,status,disposition,created_at,updated_at
			) VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,$13,$13)
		`,item.ID,item.TenantID,item.SourceType,item.SourceID,item.SourceVersion,item.SourceHash,
			[]byte(item.SourceSnapshot),item.SourceAuthorIdentityID,actor.SubjectID,item.PolicyVersion,item.Status,item.Disposition,now);err!=nil{return ModerationCaseQueueItem{},err}
		before=map[string]any{}
	} else {
		if item.SourceHash!=sourceHash{return ModerationCaseQueueItem{},ErrModerationSourceConflict}
		if item.PolicyVersion!=policyVersion{return ModerationCaseQueueItem{},ErrModerationPolicyConflict}
		before=moderationState(item)
	}
	reportID,err:=newID();if err!=nil{return ModerationCaseQueueItem{},err}
	evidenceJSON,err:=json.Marshal(evidenceRefs);if err!=nil{return ModerationCaseQueueItem{},err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO trust_moderation_reports(id,tenant_id,case_id,reporter_identity_id,reason_code,reason_detail,evidence_refs,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8)
	`,reportID,actor.TenantID,item.ID,actor.SubjectID,reasonCode,reasonDetail,evidenceJSON,now);err!=nil{return ModerationCaseQueueItem{},err}
	after:=moderationState(item)
	eventType:="report_added"
	if newCase { eventType="case_reported" }
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,item.ID,"",actor,eventType,reasonCode,reasonDetail,before,after,now);err!=nil{return ModerationCaseQueueItem{},err}
	if err=appendModerationOutboxTx(ctx,tx,"trust_moderation_case",item.ID,"trust.moderation.reported",map[string]any{
		"tenant_id":actor.TenantID,"case_id":item.ID,"source_type":item.SourceType,"policy_version":policyVersion,
		"report_id":reportID,"reporter_identity_id":actor.SubjectID,
	});err!=nil{return ModerationCaseQueueItem{},err}
	reports:=[]ModerationReport{{ID:reportID,ReporterIdentityID:actor.SubjectID,ReasonCode:reasonCode,ReasonDetail:reasonDetail,EvidenceRefs:evidenceRefs,CreatedAt:now}}
	if err=tx.Commit(ctx);err!=nil{return ModerationCaseQueueItem{},err}
	return moderationCaseQueueItem(item,reports),nil
}

func moderationCaseQueueItem(item moderationdomain.Case,reports []ModerationReport) ModerationCaseQueueItem {
	return ModerationCaseQueueItem{
		ID:item.ID,SourceType:item.SourceType,SourceID:item.SourceID,SourceVersion:item.SourceVersion,
		SourceHash:item.SourceHash,SourceSnapshot:item.SourceSnapshot,SourceAuthorIdentityID:item.SourceAuthorIdentityID,
		PolicyVersion:item.PolicyVersion,Status:item.Status,ActionCode:item.ActionCode,Disposition:item.Disposition,
		ModeratorIdentityID:item.ModeratorIdentityID,ReasonCode:item.ReasonCode,ReasonDetail:item.ReasonDetail,
		DecisionVersion:item.DecisionVersion,Reports:reports,CreatedAt:item.CreatedAt,UpdatedAt:item.UpdatedAt,
	}
}

func (s *Store) ListModerationCases(ctx context.Context, actor Actor) ([]ModerationCaseQueueItem,error) {
	if s==nil||s.DB==nil||actor.Role!=RoleOperator{return nil,ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewModerate);err!=nil{return nil,err}
	rows,err:=tx.Query(ctx,`
		SELECT c.id,c.tenant_id,c.source_type,c.source_id,c.source_version,c.source_hash,c.source_snapshot,
			c.source_author_identity_id,c.policy_version,c.status,c.action_code,c.disposition,
			COALESCE(c.moderator_identity_id,''),c.reason_code,c.reason_detail,c.decision_version,c.created_at,c.updated_at,
			COALESCE((SELECT jsonb_agg(jsonb_build_object(
				'id',r.id,'reporter_identity_id',r.reporter_identity_id,'reason_code',r.reason_code,
				'reason_detail',r.reason_detail,'evidence_refs',r.evidence_refs,'created_at',r.created_at
			) ORDER BY r.created_at,r.id) FROM trust_moderation_reports r
				WHERE r.tenant_id=c.tenant_id AND r.case_id=c.id),'[]'::jsonb)
		FROM trust_moderation_cases c
		WHERE c.tenant_id=$1 AND c.status IN ('reported','under_review')
		ORDER BY c.created_at,c.id LIMIT 200
	`,actor.TenantID)
	if err!=nil{return nil,err}
	items:=make([]ModerationCaseQueueItem,0)
	for rows.Next(){
		var item moderationdomain.Case
		var snapshot,reportsJSON []byte
		if err=rows.Scan(&item.ID,&item.TenantID,&item.SourceType,&item.SourceID,&item.SourceVersion,&item.SourceHash,&snapshot,
			&item.SourceAuthorIdentityID,&item.PolicyVersion,&item.Status,&item.ActionCode,&item.Disposition,&item.ModeratorIdentityID,
			&item.ReasonCode,&item.ReasonDetail,&item.DecisionVersion,&item.CreatedAt,&item.UpdatedAt,&reportsJSON);err!=nil{
			rows.Close();return nil,err
		}
		item.SourceSnapshot=append(json.RawMessage(nil),snapshot...)
		var reports []ModerationReport
		if err=json.Unmarshal(reportsJSON,&reports);err!=nil{rows.Close();return nil,err}
		items=append(items,moderationCaseQueueItem(item,reports))
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return items,nil
}

func (s *Store) GetModerationCase(ctx context.Context, actor Actor, caseID string) (ModerationCaseDetail,error) {
	caseID=strings.TrimSpace(caseID)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||caseID==""{return ModerationCaseDetail{},ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{IsoLevel:pgx.RepeatableRead})
	if err!=nil{return ModerationCaseDetail{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewModerate);err!=nil{return ModerationCaseDetail{},err}
	caseRecord,err:=scanModerationCase(tx.QueryRow(ctx,moderationCaseSelect+` WHERE id=$1 AND tenant_id=$2`,caseID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return ModerationCaseDetail{},ErrModerationCaseNotFound}
	if err!=nil{return ModerationCaseDetail{},err}
	reportRows,err:=tx.Query(ctx,`
		SELECT id,reporter_identity_id,reason_code,reason_detail,evidence_refs,created_at
		FROM trust_moderation_reports WHERE tenant_id=$1 AND case_id=$2
		ORDER BY created_at,id
	`,actor.TenantID,caseID)
	if err!=nil{return ModerationCaseDetail{},err}
	reports:=make([]ModerationReport,0)
	for reportRows.Next(){
		var report ModerationReport
		var evidenceJSON []byte
		if err=reportRows.Scan(&report.ID,&report.ReporterIdentityID,&report.ReasonCode,&report.ReasonDetail,&evidenceJSON,&report.CreatedAt);err!=nil{
			reportRows.Close();return ModerationCaseDetail{},err
		}
		if err=json.Unmarshal(evidenceJSON,&report.EvidenceRefs);err!=nil{
			reportRows.Close();return ModerationCaseDetail{},err
		}
		reports=append(reports,report)
	}
	if err=reportRows.Err();err!=nil{reportRows.Close();return ModerationCaseDetail{},err}
	reportRows.Close()
	eventRows,err:=tx.Query(ctx,`
		SELECT id,COALESCE(appeal_id,''),actor_identity_id,actor_role,event_type,reason_code,reason_detail,
			before_state,after_state,created_at
		FROM trust_moderation_case_events WHERE tenant_id=$1 AND case_id=$2
		ORDER BY id
	`,actor.TenantID,caseID)
	if err!=nil{return ModerationCaseDetail{},err}
	events:=make([]ModerationCaseEvent,0)
	for eventRows.Next(){
		var event ModerationCaseEvent
		var beforeState,afterState []byte
		if err=eventRows.Scan(&event.ID,&event.AppealID,&event.ActorIdentityID,&event.ActorRole,&event.EventType,
			&event.ReasonCode,&event.ReasonDetail,&beforeState,&afterState,&event.CreatedAt);err!=nil{
			eventRows.Close();return ModerationCaseDetail{},err
		}
		event.BeforeState=append(json.RawMessage(nil),beforeState...)
		event.AfterState=append(json.RawMessage(nil),afterState...)
		events=append(events,event)
	}
	if err=eventRows.Err();err!=nil{eventRows.Close();return ModerationCaseDetail{},err}
	eventRows.Close()
	if err=tx.Commit(ctx);err!=nil{return ModerationCaseDetail{},err}
	return ModerationCaseDetail{Case:moderationCaseQueueItem(caseRecord,reports),Events:events},nil
}

func (s *Store) StartModerationCaseReview(ctx context.Context, actor Actor, caseID string) (ModerationCaseQueueItem,error) {
	caseID=strings.TrimSpace(caseID)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||caseID==""{return ModerationCaseQueueItem{},ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationCaseQueueItem{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewModerate);err!=nil{return ModerationCaseQueueItem{},err}
	item,err:=scanModerationCase(tx.QueryRow(ctx,moderationCaseSelect+` WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,caseID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return ModerationCaseQueueItem{},ErrModerationCaseNotFound}
	if err!=nil{return ModerationCaseQueueItem{},err}
	next,err:=moderationdomain.StartReview(item);if err!=nil{return ModerationCaseQueueItem{},ErrModerationConflict}
	now:=time.Now().UTC()
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,item.ID,"",actor,"review_started","", "",moderationState(item),moderationState(next),now);err!=nil{return ModerationCaseQueueItem{},err}
	if _,err=tx.Exec(ctx,`UPDATE trust_moderation_cases SET status=$3,updated_at=$4 WHERE id=$1 AND tenant_id=$2`,item.ID,actor.TenantID,next.Status,now);err!=nil{return ModerationCaseQueueItem{},err}
	next.UpdatedAt=now
	if err=tx.Commit(ctx);err!=nil{return ModerationCaseQueueItem{},err}
	return moderationCaseQueueItem(next,nil),nil
}

func (s *Store) DecideModerationCase(ctx context.Context, actor Actor, caseID, actionCode, reasonCode, reasonDetail string) (ModerationCaseQueueItem,error) {
	caseID=strings.TrimSpace(caseID);actionCode=strings.TrimSpace(actionCode);reasonCode=strings.TrimSpace(reasonCode)
	if s==nil||s.DB==nil||actor.Role!=RoleOperator||caseID==""{return ModerationCaseQueueItem{},ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return ModerationCaseQueueItem{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionTrustReviewModerate);err!=nil{return ModerationCaseQueueItem{},err}
	var policyVersion string
	if err=tx.QueryRow(ctx,`SELECT policy_version FROM trust_moderation_cases WHERE id=$1 AND tenant_id=$2`,caseID,actor.TenantID).Scan(&policyVersion);errors.Is(err,pgx.ErrNoRows){
		return ModerationCaseQueueItem{},ErrModerationCaseNotFound
	}else if err!=nil{return ModerationCaseQueueItem{},err}
	policy,_,_,err:=loadModerationPolicyTx(ctx,tx,actor.TenantID,policyVersion,false)
	if err!=nil{return ModerationCaseQueueItem{},err}
	item,err:=scanModerationCase(tx.QueryRow(ctx,moderationCaseSelect+` WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,caseID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return ModerationCaseQueueItem{},ErrModerationCaseNotFound}
	if err!=nil{return ModerationCaseQueueItem{},err}
	if item.PolicyVersion!=policyVersion{return ModerationCaseQueueItem{},ErrModerationConflict}
	next,err:=moderationdomain.ApplyDecision(item,policy,actor.SubjectID,actionCode,reasonCode,reasonDetail)
	if err!=nil{return ModerationCaseQueueItem{},err}
	now:=time.Now().UTC()
	if err=appendModerationCaseEventTx(ctx,tx,actor.TenantID,item.ID,"",actor,"moderation_decided",reasonCode,reasonDetail,moderationState(item),moderationState(next),now);err!=nil{return ModerationCaseQueueItem{},err}
	if _,err=tx.Exec(ctx,`
		UPDATE trust_moderation_cases SET status=$3,action_code=$4,disposition=$5,moderator_identity_id=$6,
			reason_code=$7,reason_detail=$8,decision_version=$9,updated_at=$10
		WHERE id=$1 AND tenant_id=$2
	`,item.ID,actor.TenantID,next.Status,next.ActionCode,next.Disposition,next.ModeratorIdentityID,
		next.ReasonCode,next.ReasonDetail,next.DecisionVersion,now);err!=nil{return ModerationCaseQueueItem{},err}
	if err=appendModerationOutboxTx(ctx,tx,"trust_moderation_case",item.ID,"trust.moderation.notice",map[string]any{
		"tenant_id":actor.TenantID,"case_id":item.ID,"recipient_identity_id":item.SourceAuthorIdentityID,
		"policy_version":item.PolicyVersion,"status":next.Status,"action_code":next.ActionCode,
		"disposition":next.Disposition,"reason_code":next.ReasonCode,
	});err!=nil{return ModerationCaseQueueItem{},err}
	next.UpdatedAt=now
	if err=tx.Commit(ctx);err!=nil{return ModerationCaseQueueItem{},err}
	return moderationCaseQueueItem(next,nil),nil
}

func (s *Store) ListModerationNotices(ctx context.Context, actor Actor) ([]ModerationAuthorNotice,error) {
	if s==nil||s.DB==nil||(actor.Role!=RoleCustomer&&actor.Role!=RoleProfessional){return nil,ErrForbidden}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return nil,err}
	defer tx.Rollback(ctx)
	rows,err:=tx.Query(ctx,`
		SELECT c.id,c.source_type,c.source_id,c.policy_version,c.status,c.action_code,c.disposition,
			c.reason_code,c.reason_detail,c.updated_at,p.policy_document::text
		FROM trust_moderation_cases c
		JOIN trust_moderation_policies p ON p.tenant_id=c.tenant_id AND p.version=c.policy_version
		WHERE c.tenant_id=$1 AND c.source_author_identity_id=$2 AND c.status IN ('actioned','dismissed')
		ORDER BY c.updated_at DESC,c.id DESC LIMIT 200
	`,actor.TenantID,actor.SubjectID)
	if err!=nil{return nil,err}
	items:=make([]ModerationAuthorNotice,0)
	for rows.Next(){
		var item ModerationAuthorNotice
		var rawPolicy []byte
		if err=rows.Scan(&item.CaseID,&item.SourceType,&item.SourceID,&item.PolicyVersion,&item.Status,
			&item.ActionCode,&item.Disposition,&item.ReasonCode,&item.ReasonDetail,&item.UpdatedAt,&rawPolicy);err!=nil{
			rows.Close();return nil,err
		}
		policy,_,_,policyErr:=moderationdomain.DecodePolicyDocument(rawPolicy)
		if policyErr!=nil{rows.Close();return nil,policyErr}
		item.AppealAvailable=policy.AppealsEnabled!=nil&&*policy.AppealsEnabled&&item.Status==moderationdomain.CaseActioned&&item.Disposition!=moderationdomain.DispositionUnchanged
		items=append(items,item)
	}
	if err=rows.Err();err!=nil{rows.Close();return nil,err}
	rows.Close()
	if err=tx.Commit(ctx);err!=nil{return nil,err}
	return items,nil
}

func (s *Store) ResolveOrderReviewModerationSource(ctx context.Context, tenantID, sourceID string) (moderationdomain.SourceSnapshot,error) {
	if s==nil||s.DB==nil||strings.TrimSpace(tenantID)==""||strings.TrimSpace(sourceID)==""{return moderationdomain.SourceSnapshot{},ErrModerationSourceNotFound}
	var snapshot moderationdomain.SourceSnapshot
	var reviewerID,orderID,direction,reviewerRole,revieweeID,reviewText,moderationStatus,publicationStatus string
	var rating int
	var dimensions,evidence []byte
	var createdAt,updatedAt time.Time
	err:=s.DB.QueryRow(ctx,`
		SELECT tenant_id,id,reviewer_identity_id,order_id,direction,reviewer_role,reviewee_identity_id,
			rating,review_text,dimensions,private_evidence_refs,moderation_status,publication_status,created_at,updated_at
		FROM order_reviews WHERE tenant_id=$1 AND id=$2
	`,tenantID,sourceID).Scan(&snapshot.TenantID,&snapshot.SourceID,&reviewerID,&orderID,&direction,&reviewerRole,&revieweeID,
		&rating,&reviewText,&dimensions,&evidence,&moderationStatus,&publicationStatus,&createdAt,&updatedAt)
	if errors.Is(err,pgx.ErrNoRows){return moderationdomain.SourceSnapshot{},ErrModerationSourceNotFound}
	if err!=nil{return moderationdomain.SourceSnapshot{},err}
	payload,err:=json.Marshal(map[string]any{
		"order_id":orderID,"direction":direction,"reviewer_role":reviewerRole,"reviewee_identity_id":revieweeID,
		"rating":rating,"review_text":reviewText,"dimensions":json.RawMessage(dimensions),
		"private_evidence_refs":json.RawMessage(evidence),"moderation_status":moderationStatus,
		"publication_status":publicationStatus,"created_at":createdAt,"updated_at":updatedAt,
	})
	if err!=nil{return moderationdomain.SourceSnapshot{},err}
	snapshot.SourceType="order_review"
	snapshot.Version=updatedAt.UTC().Format(time.RFC3339Nano)
	snapshot.AuthorIdentityID=reviewerID
	snapshot.Payload=payload
	snapshot.CapturedAt=updatedAt.UTC()
	return snapshot,nil
}

