package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

const financeRuleColumns = `tenant_id,rule_id,version,market_id,currency,kind,value_class,status,
	basis,rate,rounding,effective_from,effective_until,priority,minimum_minor,maximum_minor,
	provenance,approval_id,approved_at,approved_by,published_by,created_by,created_at,
	scheduled_for,activated_at,retired_at,last_reason,
	entitlement_expiry_policy,entitlement_expiry_duration_seconds`

type financeRuleRow interface{ Scan(...any) error }

func scanFinanceRuleRecord(row financeRuleRow) (financerules.Record, error) {
	var r financerules.Record
	var effectiveUntil, approvedAt, scheduledFor, activatedAt, retiredAt pgtype.Timestamptz
	var minimum, maximum pgtype.Int8
	var approvalID, approvedBy, publishedBy, expiryPolicy pgtype.Text
	var expiryDuration pgtype.Int8
	err := row.Scan(&r.TenantID,&r.Rule.ID,&r.Rule.Version,&r.Rule.MarketID,&r.Rule.Currency,
		&r.Rule.Kind,&r.Rule.ValueClass,&r.Rule.Status,&r.Rule.Basis,&r.Rule.Rate,&r.Rule.Rounding,
		&r.Rule.EffectiveFrom,&effectiveUntil,&r.Rule.Priority,&minimum,&maximum,&r.Rule.Provenance,
		&approvalID,&approvedAt,&approvedBy,&publishedBy,&r.CreatedBy,&r.CreatedAt,
		&scheduledFor,&activatedAt,&retiredAt,&r.LastReason,&expiryPolicy,&expiryDuration)
	if errors.Is(err,pgx.ErrNoRows) { return financerules.Record{},financerules.ErrRuleNotFound }
	if err!=nil { return financerules.Record{},err }
	if effectiveUntil.Valid { v:=effectiveUntil.Time.UTC(); r.Rule.EffectiveUntil=&v }
	if minimum.Valid { v:=minimum.Int64; r.Rule.MinimumMinor=&v }
	if maximum.Valid { v:=maximum.Int64; r.Rule.MaximumMinor=&v }
	if approvalID.Valid { r.Rule.ApprovalID=approvalID.String }
	if approvedAt.Valid { v:=approvedAt.Time.UTC(); r.Rule.ApprovedAt=&v; r.ApprovedAt=v }
	if approvedBy.Valid { r.ApprovedBy=approvedBy.String }
	if publishedBy.Valid { r.PublishedBy=publishedBy.String }
	if scheduledFor.Valid { r.ScheduledFor=scheduledFor.Time.UTC() }
	if activatedAt.Valid { r.ActivatedAt=activatedAt.Time.UTC() }
	if retiredAt.Valid { r.RetiredAt=retiredAt.Time.UTC() }
	if expiryPolicy.Valid { r.Rule.EntitlementExpiryPolicy=financerules.EntitlementExpiryPolicy(expiryPolicy.String) }
	if expiryDuration.Valid { v:=expiryDuration.Int64; r.Rule.EntitlementExpiryDurationSeconds=&v }
	return r,nil
}

func financeRuleState(r financerules.Record) map[string]any {
	return map[string]any{"tenant_id":r.TenantID,"rule_id":r.Rule.ID,"version":r.Rule.Version,
		"market_id":r.Rule.MarketID,"currency":r.Rule.Currency,"kind":r.Rule.Kind,
		"value_class":r.Rule.ValueClass,"status":r.Rule.Status,"basis":r.Rule.Basis,
		"rate":r.Rule.Rate,"rounding":r.Rule.Rounding,"effective_from":r.Rule.EffectiveFrom,
		"effective_until":r.Rule.EffectiveUntil,"priority":r.Rule.Priority,
		"minimum_minor":r.Rule.MinimumMinor,"maximum_minor":r.Rule.MaximumMinor,
		"provenance":r.Rule.Provenance,"approval_id":r.Rule.ApprovalID,
		"approved_by":r.ApprovedBy,"published_by":r.PublishedBy,"created_by":r.CreatedBy,
		"created_at":r.CreatedAt,"approved_at":r.ApprovedAt,"scheduled_for":r.ScheduledFor,
		"activated_at":r.ActivatedAt,"retired_at":r.RetiredAt,"last_reason":r.LastReason,
		"entitlement_expiry_policy":nullableFinanceString(string(r.Rule.EntitlementExpiryPolicy)),
		"entitlement_expiry_duration_seconds":r.Rule.EntitlementExpiryDurationSeconds}
}

func authorizeFinanceRuleTx(ctx context.Context, tx pgx.Tx, tenantID, identityID string, action financerules.Action) error {
	if strings.TrimSpace(tenantID)=="" || strings.TrimSpace(identityID)=="" { return financerules.ErrLifecycleDenied }
	var found string
	err:=tx.QueryRow(ctx,`SELECT m.identity_id
		FROM identity_memberships m
		JOIN operator_action_grants g ON g.tenant_id=m.tenant_id AND g.identity_id=m.identity_id
		WHERE m.tenant_id=$1 AND m.identity_id=$2 AND m.role='operator' AND m.status='active'
		  AND g.action=$3 AND g.revoked_at IS NULL
		FOR SHARE OF m,g`,tenantID,identityID,string(action)).Scan(&found)
	if errors.Is(err,pgx.ErrNoRows) { return financerules.ErrLifecycleDenied }
	return err
}

func (s *Store) HasGrant(ctx context.Context, tenantID, identityID string, action financerules.Action) (bool,error) {
	if s==nil || s.DB==nil || strings.TrimSpace(tenantID)=="" || strings.TrimSpace(identityID)=="" { return false,nil }
	var allowed bool
	err:=s.DB.QueryRow(ctx,`SELECT EXISTS (
		SELECT 1 FROM identity_memberships m
		JOIN operator_action_grants g ON g.tenant_id=m.tenant_id AND g.identity_id=m.identity_id
		WHERE m.tenant_id=$1 AND m.identity_id=$2 AND m.role='operator' AND m.status='active'
		  AND g.action=$3 AND g.revoked_at IS NULL
	)`,tenantID,identityID,string(action)).Scan(&allowed)
	return allowed,err
}

// Market enablement is global in the current schema; tenant authorization is
// separately enforced by the same-tenant operator grant and tenant-scoped row.
func (s *Store) Enabled(ctx context.Context, tenantID, marketID string) (bool,error) {
	if s==nil || s.DB==nil || strings.TrimSpace(tenantID)=="" || strings.TrimSpace(marketID)=="" { return false,nil }
	var enabled bool
	err:=s.DB.QueryRow(ctx,`SELECT enabled FROM markets WHERE code=$1`,marketID).Scan(&enabled)
	if errors.Is(err,pgx.ErrNoRows) { return false,nil }
	return enabled,err
}

func (s *Store) CreateDraft(ctx context.Context, r financerules.Record) (financerules.Record,error) {
	if s==nil || s.DB==nil || strings.TrimSpace(r.TenantID)=="" ||
		strings.TrimSpace(r.Rule.ID)=="" || r.Rule.Status!=financerules.StatusDraft ||
		strings.TrimSpace(r.CreatedBy)=="" || strings.TrimSpace(r.LastReason)=="" ||
		len(r.LastReason)>500 || financerules.ValidateForAuthoring(r.Rule)!=nil {
		return financerules.Record{},financerules.ErrInvalidRule
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{}); if err!=nil{return financerules.Record{},err}
	defer tx.Rollback(ctx)
	if err=authorizeFinanceRuleTx(ctx,tx,r.TenantID,r.CreatedBy,financerules.ActionAuthor);err!=nil{return financerules.Record{},err}
	var currency string
	err=tx.QueryRow(ctx,`SELECT currency FROM markets WHERE code=$1`,r.Rule.MarketID).Scan(&currency)
	if errors.Is(err,pgx.ErrNoRows) || (err==nil && currency!=r.Rule.Currency) { return financerules.Record{},financerules.ErrInvalidRule }
	if err!=nil{return financerules.Record{},err}
	if r.CreatedAt.IsZero(){r.CreatedAt=time.Now().UTC()}
	r.CreatedAt=r.CreatedAt.UTC(); r.Rule.EffectiveFrom=r.Rule.EffectiveFrom.UTC()
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,r.TenantID+":"+r.Rule.ID);err!=nil{return financerules.Record{},err}
	var current int
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(version),0) FROM finance_rule_versions WHERE tenant_id=$1 AND rule_id=$2`,r.TenantID,r.Rule.ID).Scan(&current);err!=nil{return financerules.Record{},err}
	if r.Rule.Version!=current+1{return financerules.Record{},financerules.ErrLifecycleConflict}
	eventID,err:=newID();if err!=nil{return financerules.Record{},err}
	after,err:=json.Marshal(financeRuleState(r));if err!=nil{return financerules.Record{},err}
	_,err=tx.Exec(ctx,`INSERT INTO finance_rule_versions(
		tenant_id,rule_id,version,market_id,currency,kind,value_class,status,basis,rate,rounding,
		effective_from,effective_until,priority,minimum_minor,maximum_minor,provenance,approval_id,
		approved_at,approved_by,published_by,created_by,created_at,scheduled_for,activated_at,
		retired_at,updated_at,last_reason,last_event_id,entitlement_expiry_policy,entitlement_expiry_duration_seconds
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,
		NULL,NULL,NULL,NULL,$18,$19,NULL,NULL,NULL,$19,$20,$21,$22,$23)`,
		r.TenantID,r.Rule.ID,r.Rule.Version,r.Rule.MarketID,r.Rule.Currency,string(r.Rule.Kind),
		string(r.Rule.ValueClass),string(r.Rule.Status),string(r.Rule.Basis),r.Rule.Rate,
		string(r.Rule.Rounding),r.Rule.EffectiveFrom,r.Rule.EffectiveUntil,r.Rule.Priority,
		r.Rule.MinimumMinor,r.Rule.MaximumMinor,r.Rule.Provenance,r.CreatedBy,r.CreatedAt,r.LastReason,eventID,
		nullableFinanceString(string(r.Rule.EntitlementExpiryPolicy)),r.Rule.EntitlementExpiryDurationSeconds)
	if err!=nil{return financerules.Record{},financeRuleTransitionError(err)}
	_,err=tx.Exec(ctx,`INSERT INTO finance_rule_lifecycle_events(
		id,tenant_id,rule_id,version,event_type,actor_id,from_status,to_status,reason,before_state,after_state,created_at
	) VALUES($1,$2,$3,$4,'created',$5,NULL,'draft',$6,'{}'::jsonb,$7,$8)`,
		eventID,r.TenantID,r.Rule.ID,r.Rule.Version,r.CreatedBy,r.LastReason,after,r.CreatedAt)
	if err!=nil{return financerules.Record{},err}
	if err=tx.Commit(ctx);err!=nil{return financerules.Record{},err}
	return r,nil
}

func (s *Store) Get(ctx context.Context, tenantID, ruleID string, version int) (financerules.Record,error) {
	if s==nil || s.DB==nil{return financerules.Record{},errors.New("finance rule store unavailable")}
	return scanFinanceRuleRecord(s.DB.QueryRow(ctx,`SELECT `+financeRuleColumns+`
		FROM finance_rule_versions WHERE tenant_id=$1 AND rule_id=$2 AND version=$3`,tenantID,ruleID,version))
}

func (s *Store) Transition(ctx context.Context, t financerules.Transition) (financerules.Record,error) {
	if s==nil || s.DB==nil || strings.TrimSpace(t.TenantID)=="" || strings.TrimSpace(t.RuleID)=="" ||
		strings.TrimSpace(t.ActorID)=="" || strings.TrimSpace(t.Reason)=="" || len(t.Reason)>500 || t.At.IsZero() {
		return financerules.Record{},financerules.ErrInvalidRule
	}
	eventType:=""
	switch t.Next {case financerules.StatusApproved:eventType="approved";case financerules.StatusScheduled:eventType="scheduled";case financerules.StatusActive:eventType="activated";case financerules.StatusRetired:eventType="retired";default:return financerules.Record{},financerules.ErrLifecycleConflict}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return financerules.Record{},err}
	defer tx.Rollback(ctx)
	current,err:=scanFinanceRuleRecord(tx.QueryRow(ctx,`SELECT `+financeRuleColumns+`
		FROM finance_rule_versions WHERE tenant_id=$1 AND rule_id=$2 AND version=$3 FOR UPDATE`,t.TenantID,t.RuleID,t.Version))
	if err!=nil{return financerules.Record{},err}
	if current.Rule.Status!=t.Expected{return financerules.Record{},financerules.ErrLifecycleConflict}
	allowed:=false
	switch t.Expected {
	case financerules.StatusDraft,financerules.StatusPreview:
		allowed=t.Next==financerules.StatusApproved
	case financerules.StatusApproved:
		allowed=t.Next==financerules.StatusScheduled
	case financerules.StatusScheduled:
		allowed=t.Next==financerules.StatusActive || t.Next==financerules.StatusRetired
	case financerules.StatusActive:
		allowed=t.Next==financerules.StatusRetired
	}
	if !allowed{return financerules.Record{},financerules.ErrLifecycleConflict}
	action:=financerules.ActionRetire
	switch t.Next {
	case financerules.StatusApproved:
		action=financerules.ActionApprove
		if current.CreatedBy==t.ActorID{return financerules.Record{},financerules.ErrLifecycleDenied}
	case financerules.StatusScheduled:
		action=financerules.ActionPublish
		if current.CreatedBy==t.ActorID || current.ApprovedBy==t.ActorID{return financerules.Record{},financerules.ErrLifecycleDenied}
	case financerules.StatusActive:
		if t.ActorID!="system:finance-rule-scheduler" {
			action=financerules.ActionPublish
			if current.CreatedBy==t.ActorID || current.ApprovedBy==t.ActorID{return financerules.Record{},financerules.ErrLifecycleDenied}
		}
	case financerules.StatusRetired:
		action=financerules.ActionRetire
	}
	if t.Next==financerules.StatusActive && t.ActorID=="system:finance-rule-scheduler" {
		var enabled bool; var currency string
		err=tx.QueryRow(ctx,`SELECT enabled,currency FROM markets WHERE code=$1 FOR SHARE`,current.Rule.MarketID).Scan(&enabled,&currency)
		if errors.Is(err,pgx.ErrNoRows) || (err==nil && (!enabled || currency!=current.Rule.Currency)){return financerules.Record{},financerules.ErrLifecycleConflict}
		if err!=nil{return financerules.Record{},err}
		if current.ScheduledFor.IsZero() || current.ScheduledFor.After(t.At) || current.Rule.EffectiveFrom.After(t.At) || (current.Rule.EffectiveUntil != nil && !t.At.Before(*current.Rule.EffectiveUntil)){return financerules.Record{},financerules.ErrLifecycleConflict}
	} else if err=authorizeFinanceRuleTx(ctx,tx,t.TenantID,t.ActorID,action);err!=nil{return financerules.Record{},err}
	before,err:=json.Marshal(financeRuleState(current));if err!=nil{return financerules.Record{},err}
	updated:=current; updated.Rule.Status=t.Next; updated.LastReason=strings.TrimSpace(t.Reason)
	switch t.Next {
	case financerules.StatusApproved:
		if strings.TrimSpace(t.ApprovalID)=="" || len(t.ApprovalID)>200{return financerules.Record{},financerules.ErrInvalidRule}
		updated.Rule.ApprovalID=t.ApprovalID
		approvedAt:=t.At.UTC();updated.Rule.ApprovedAt=&approvedAt;updated.ApprovedAt=approvedAt;updated.ApprovedBy=t.ActorID
	case financerules.StatusScheduled:
		if t.ScheduledFor.IsZero() || !t.ScheduledFor.After(t.At) || t.ScheduledFor.Before(updated.Rule.EffectiveFrom) || (updated.Rule.EffectiveUntil != nil && !t.ScheduledFor.Before(*updated.Rule.EffectiveUntil)){return financerules.Record{},financerules.ErrInvalidRule}
		updated.ScheduledFor=t.ScheduledFor.UTC()
	case financerules.StatusActive:
		updated.ActivatedAt=t.At.UTC();updated.PublishedBy=t.ActorID
	case financerules.StatusRetired:
		updated.RetiredAt=t.At.UTC()
	}
	if err:=financerules.Validate(updated.Rule);err!=nil{return financerules.Record{},financerules.ErrInvalidRule}
	eventID,err:=newID();if err!=nil{return financerules.Record{},err}
	after,err:=json.Marshal(financeRuleState(updated));if err!=nil{return financerules.Record{},err}
	_,err=tx.Exec(ctx,`UPDATE finance_rule_versions SET status=$4,approval_id=$5,approved_at=$6,
		approved_by=$7,scheduled_for=$8,activated_at=$9,published_by=$10,retired_at=$11,
		updated_at=$12,last_reason=$13,last_event_id=$14
		WHERE tenant_id=$1 AND rule_id=$2 AND version=$3`,
		t.TenantID,t.RuleID,t.Version,string(t.Next),nullableFinanceString(updated.Rule.ApprovalID),
		nullableFinanceTime(updated.Rule.ApprovedAt),nullableFinanceString(updated.ApprovedBy),
		nullableFinanceTimePtr(updated.ScheduledFor),nullableFinanceTimePtr(updated.ActivatedAt),
		nullableFinanceString(updated.PublishedBy),nullableFinanceTimePtr(updated.RetiredAt),
		t.At.UTC(),updated.LastReason,eventID)
	if err!=nil{return financerules.Record{},financeRuleTransitionError(err)}
	_,err=tx.Exec(ctx,`INSERT INTO finance_rule_lifecycle_events(
		id,tenant_id,rule_id,version,event_type,actor_id,from_status,to_status,reason,before_state,after_state,created_at
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		eventID,t.TenantID,t.RuleID,t.Version,eventType,t.ActorID,string(current.Rule.Status),
		string(updated.Rule.Status),updated.LastReason,before,after,t.At.UTC())
	if err!=nil{return financerules.Record{},err}
	if err=tx.Commit(ctx);err!=nil{return financerules.Record{},financeRuleTransitionError(err)}
	return updated,nil
}

func (s *Store) ListDue(ctx context.Context, at time.Time, limit int) ([]financerules.Record,error) {
	if s==nil || s.DB==nil{return nil,errors.New("finance rule store unavailable")}
	if limit<1 || limit>500{return nil,financerules.ErrInvalidRule}
	rows,err:=s.DB.Query(ctx,`SELECT `+financeRuleColumns+`
		FROM finance_rule_versions WHERE status='scheduled' AND scheduled_for<=$1 AND effective_from<=$1
		ORDER BY scheduled_for,tenant_id,rule_id,version LIMIT $2`,at.UTC(),limit)
	if err!=nil{return nil,err};defer rows.Close()
	result:=make([]financerules.Record,0)
	for rows.Next(){record,e:=scanFinanceRuleRecord(rows);if e!=nil{return nil,e};result=append(result,record)}
	return result,rows.Err()
}

func (s *Store) ListVersions(ctx context.Context, tenantID, ruleID string) ([]financerules.Record,error) {
	if s==nil || s.DB==nil{return nil,errors.New("finance rule store unavailable")}
	rows,err:=s.DB.Query(ctx,`SELECT `+financeRuleColumns+`
		FROM finance_rule_versions WHERE tenant_id=$1 AND rule_id=$2 ORDER BY version DESC LIMIT 500`,tenantID,ruleID)
	if err!=nil{return nil,err};defer rows.Close()
	result:=make([]financerules.Record,0)
	for rows.Next(){record,e:=scanFinanceRuleRecord(rows);if e!=nil{return nil,e};result=append(result,record)}
	return result,rows.Err()
}

func nullableFinanceString(value string) any { if strings.TrimSpace(value)=="" {return nil}; return value }
func nullableFinanceTime(value *time.Time) any { if value==nil || value.IsZero(){return nil}; return value.UTC() }
func nullableFinanceTimePtr(value time.Time) any { if value.IsZero(){return nil}; return value.UTC() }

var _ financerules.Repository = (*Store)(nil)
var _ financerules.GrantChecker = (*Store)(nil)
var _ financerules.MarketEligibility = (*Store)(nil)

func financeRuleTransitionError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err,&pgErr) && pgErr.Code=="23505" && pgErr.ConstraintName=="finance_rule_one_active_version_idx" {
		return financerules.ErrLifecycleConflict
	}
	return err
}
