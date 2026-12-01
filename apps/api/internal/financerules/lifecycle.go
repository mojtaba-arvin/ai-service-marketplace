package financerules

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

var (
	ErrRuleNotFound = errors.New("finance rule not found")
	ErrLifecycleConflict = errors.New("finance rule lifecycle conflict")
	ErrLifecycleDenied = errors.New("finance rule lifecycle action denied")
)

type Action string
const (
	ActionRead Action = "finance:rules:read"
	ActionAuthor Action = "finance:rules:author"
	ActionApprove Action = "finance:rules:approve"
	ActionPublish Action = "finance:rules:publish"
	ActionRetire Action = "finance:rules:retire"
)

type Actor struct { TenantID string; IdentityID string }

type Record struct {
	TenantID string
	Rule Rule
	CreatedBy string
	ApprovedBy string
	PublishedBy string
	CreatedAt time.Time
	ApprovedAt time.Time
	ScheduledFor time.Time
	ActivatedAt time.Time
	RetiredAt time.Time
	LastReason string
}

type Transition struct {
	TenantID string
	RuleID string
	Version int
	Expected RuleStatus
	Next RuleStatus
	ActorID string
	Reason string
	At time.Time
	ApprovalID string
	ScheduledFor time.Time
}

type Repository interface {
	// CreateDraft atomically inserts a new immutable version and its audit event.
	CreateDraft(context.Context, Record) (Record, error)
	Get(context.Context, string, string, int) (Record, error)
	// Transition compares status/version under lock and appends the audit event
	// in the same transaction. Rule calculation fields are immutable.
	Transition(context.Context, Transition) (Record, error)
	ListDue(context.Context, time.Time, int) ([]Record, error)
	ListVersions(context.Context, string, string) ([]Record, error)
}

type GrantChecker interface {
	HasGrant(context.Context, string, string, Action) (bool, error)
}

type MarketEligibility interface {
	Enabled(context.Context, string, string) (bool, error)
}

type Service struct {
	Repository Repository
	Grants GrantChecker
	Markets MarketEligibility
	Now func() time.Time
}

func (s Service) now() time.Time {
	if s.Now != nil { return s.Now().UTC() }
	return time.Now().UTC()
}

func (s Service) authorize(ctx context.Context, actor Actor, action Action) error {
	if s.Grants == nil || strings.TrimSpace(actor.TenantID)=="" || strings.TrimSpace(actor.IdentityID)=="" {
		return ErrLifecycleDenied
	}
	ok,err:=s.Grants.HasGrant(ctx,actor.TenantID,actor.IdentityID,action)
	if err!=nil || !ok { return ErrLifecycleDenied }
	return nil
}

func (s Service) CreateDraft(ctx context.Context, actor Actor, rule Rule, reason string) (Record,error) {
	if err:=s.authorize(ctx,actor,ActionAuthor); err!=nil { return Record{},err }
	if s.Repository==nil || rule.Status!=StatusDraft || rule.ApprovalID!="" || rule.ApprovedAt!=nil {
		return Record{},ErrInvalidRule
	}
	if err:=ValidateForAuthoring(rule); err!=nil { return Record{},err }
	reason=strings.TrimSpace(reason)
	if reason=="" || len(reason)>500 { return Record{},ErrInvalidRule }
	return s.Repository.CreateDraft(ctx,Record{TenantID:actor.TenantID,Rule:rule,CreatedBy:actor.IdentityID,CreatedAt:s.now(),LastReason:reason})
}

func (s Service) GetVersion(ctx context.Context, actor Actor, ruleID string, version int) (Record,error) {
	if err:=s.authorize(ctx,actor,ActionRead);err!=nil{return Record{},err}
	return s.get(ctx,actor,ruleID,version)
}

func (s Service) ListVersions(ctx context.Context, actor Actor, ruleID string) ([]Record,error) {
	if err:=s.authorize(ctx,actor,ActionRead);err!=nil{return nil,err}
	if s.Repository==nil || strings.TrimSpace(ruleID)=="" { return nil,ErrInvalidInput }
	versions,err:=s.Repository.ListVersions(ctx,actor.TenantID,ruleID)
	if err!=nil{return nil,err}
	if len(versions)==0{return nil,ErrRuleNotFound}
	for _,record:=range versions {
		if record.TenantID!=actor.TenantID || record.Rule.ID!=ruleID { return nil,ErrRuleNotFound }
	}
	return versions,nil
}

func (s Service) Preview(ctx context.Context, actor Actor, ruleID string, version int, input Input) (Result,error) {
	if err:=s.authorize(ctx,actor,ActionRead);err!=nil{return Result{},err}
	if s.Repository==nil { return Result{},ErrInvalidInput }
	record,err:=s.get(ctx,actor,ruleID,version)
	if err!=nil { return Result{},err }
	result,calculateErr:=Calculate(record.Rule,input)
	if calculateErr!=nil{return Result{},calculateErr}
	result.PreviewOnly=true
	return result,nil
}

type FieldChange struct { Field string; Before any; After any }

func (s Service) Diff(ctx context.Context, actor Actor, ruleID string, fromVersion,toVersion int) ([]FieldChange,error) {
	if err:=s.authorize(ctx,actor,ActionRead);err!=nil{return nil,err}
	if s.Repository==nil { return nil,ErrInvalidInput }
	from,err:=s.get(ctx,actor,ruleID,fromVersion); if err!=nil{return nil,err}
	to,err:=s.get(ctx,actor,ruleID,toVersion); if err!=nil{return nil,err}
	a,b:=from.Rule,to.Rule
	changes:=make([]FieldChange,0)
	add:=func(name string,x,y any){if !reflect.DeepEqual(x,y){changes=append(changes,FieldChange{Field:name,Before:x,After:y})}}
	add("market_id",a.MarketID,b.MarketID); add("currency",a.Currency,b.Currency)
	add("kind",a.Kind,b.Kind); add("value_class",a.ValueClass,b.ValueClass)
	add("entitlement_expiry_policy",a.EntitlementExpiryPolicy,b.EntitlementExpiryPolicy)
	add("entitlement_expiry_duration_seconds",a.EntitlementExpiryDurationSeconds,b.EntitlementExpiryDurationSeconds)
	add("basis",a.Basis,b.Basis); add("rate",a.Rate,b.Rate); add("rounding",a.Rounding,b.Rounding)
	add("effective_from",a.EffectiveFrom,b.EffectiveFrom); add("effective_until",a.EffectiveUntil,b.EffectiveUntil)
	add("priority",a.Priority,b.Priority); add("minimum_minor",a.MinimumMinor,b.MinimumMinor)
	add("maximum_minor",a.MaximumMinor,b.MaximumMinor); add("provenance",a.Provenance,b.Provenance)
	return changes,nil
}

func (s Service) Approve(ctx context.Context,actor Actor,ruleID string,version int,approvalID,reason string)(Record,error){
	if err:=s.authorize(ctx,actor,ActionApprove);err!=nil{return Record{},err}
	current,err:=s.get(ctx,actor,ruleID,version);if err!=nil{return Record{},err}
	if (current.Rule.Status!=StatusDraft && current.Rule.Status!=StatusPreview) || current.CreatedBy==actor.IdentityID{return Record{},ErrLifecycleConflict}
	approvalID=strings.TrimSpace(approvalID);reason=strings.TrimSpace(reason)
	if approvalID=="" || len(approvalID)>200 || reason=="" || len(reason)>500{return Record{},ErrInvalidRule}
	now:=s.now()
	rule:=current.Rule;rule.Status=StatusApproved;rule.ApprovalID=approvalID;rule.ApprovedAt=&now
	if err=Validate(rule);err!=nil{return Record{},err}
	return s.Repository.Transition(ctx,Transition{TenantID:actor.TenantID,RuleID:ruleID,Version:version,Expected:current.Rule.Status,Next:StatusApproved,ActorID:actor.IdentityID,Reason:reason,At:now,ApprovalID:approvalID})
}

func (s Service) Schedule(ctx context.Context,actor Actor,ruleID string,version int,scheduledFor time.Time,reason string)(Record,error){
	if err:=s.authorize(ctx,actor,ActionPublish);err!=nil{return Record{},err}
	current,err:=s.get(ctx,actor,ruleID,version);if err!=nil{return Record{},err}
	if current.Rule.Status!=StatusApproved || current.CreatedBy==actor.IdentityID{return Record{},ErrLifecycleConflict}
	if err:=Validate(current.Rule);err!=nil{return Record{},ErrInvalidRule}
	now:=s.now();reason=strings.TrimSpace(reason)
	if !scheduledFor.After(now) || scheduledFor.Before(current.Rule.EffectiveFrom) || (current.Rule.EffectiveUntil != nil && !scheduledFor.Before(*current.Rule.EffectiveUntil)) || reason=="" || len(reason)>500{return Record{},ErrInvalidRule}
	return s.Repository.Transition(ctx,Transition{TenantID:actor.TenantID,RuleID:ruleID,Version:version,Expected:StatusApproved,Next:StatusScheduled,ActorID:actor.IdentityID,Reason:reason,At:now,ScheduledFor:scheduledFor.UTC()})
}

func (s Service) ActivateDue(ctx context.Context,limit int)(int,error){
	if s.Repository==nil || s.Markets==nil || limit<1 || limit>500{return 0,ErrInvalidInput}
	now:=s.now()
	rows,err:=s.Repository.ListDue(ctx,now,limit);if err!=nil{return 0,err}
	activated:=0
	for _,row:=range rows{
		if row.Rule.Status!=StatusScheduled || row.ApprovedBy=="" || row.ApprovedAt.IsZero() ||
			row.Rule.EffectiveFrom.After(now) || row.ScheduledFor.After(now) || (row.Rule.EffectiveUntil != nil && !now.Before(*row.Rule.EffectiveUntil)) || Validate(row.Rule)!=nil {continue}
		enabled,checkErr:=s.Markets.Enabled(ctx,row.TenantID,row.Rule.MarketID)
		if checkErr!=nil || !enabled {continue}
		_,err=s.Repository.Transition(ctx,Transition{TenantID:row.TenantID,RuleID:row.Rule.ID,Version:row.Rule.Version,Expected:StatusScheduled,Next:StatusActive,ActorID:"system:finance-rule-scheduler",Reason:"approved_rule_activated",At:now})
		if errors.Is(err,ErrLifecycleConflict) { continue }
		if err!=nil{return activated,err};activated++
	}
	return activated,nil
}

func (s Service) Retire(ctx context.Context,actor Actor,ruleID string,version int,reason string)(Record,error){
	if err:=s.authorize(ctx,actor,ActionRetire);err!=nil{return Record{},err}
	current,err:=s.get(ctx,actor,ruleID,version);if err!=nil{return Record{},err}
	if current.Rule.Status!=StatusActive && current.Rule.Status!=StatusScheduled{return Record{},ErrLifecycleConflict}
	reason=strings.TrimSpace(reason);if reason=="" || len(reason)>500{return Record{},ErrInvalidRule}
	return s.Repository.Transition(ctx,Transition{TenantID:actor.TenantID,RuleID:ruleID,Version:version,Expected:current.Rule.Status,Next:StatusRetired,ActorID:actor.IdentityID,Reason:reason,At:s.now()})
}

func (s Service) get(ctx context.Context,actor Actor,ruleID string,version int)(Record,error){
	if s.Repository==nil || strings.TrimSpace(actor.TenantID)=="" || strings.TrimSpace(ruleID)=="" || version<1{return Record{},ErrInvalidInput}
	record,err:=s.Repository.Get(ctx,actor.TenantID,ruleID,version)
	if err!=nil{return Record{},err}
	if record.TenantID!=actor.TenantID || record.Rule.ID!=ruleID || record.Rule.Version!=version{return Record{},fmt.Errorf("%w: finance rule scope mismatch",ErrInvalidRule)}
	return record,nil
}
