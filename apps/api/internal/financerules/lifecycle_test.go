package financerules

import (
	"context"
	"errors"
	"testing"
	"time"
)

type lifecycleRepo struct{ records map[string]Record; transitions []Transition }
func key(id string,v int)string{return id+":"+string(rune('0'+v))}
func(r *lifecycleRepo)CreateDraft(_ context.Context,v Record)(Record,error){v.Rule.Version=1;r.records[key(v.Rule.ID,1)]=v;return v,nil}
func(r *lifecycleRepo)Get(_ context.Context,tenant,id string,version int)(Record,error){v,ok:=r.records[key(id,version)];if !ok||v.TenantID!=tenant{return Record{},ErrInvalidRule};return v,nil}
func(r *lifecycleRepo)Transition(_ context.Context,c Transition)(Record,error){
	k:=key(c.RuleID,c.Version);v,ok:=r.records[k];if !ok||v.TenantID!=c.TenantID||v.Rule.Status!=c.Expected{return Record{},ErrLifecycleConflict}
	v.Rule.Status=c.Next;v.LastReason=c.Reason
	switch c.Next{case StatusApproved:v.ApprovedBy=c.ActorID;v.ApprovedAt=c.At;v.Rule.ApprovalID=c.ApprovalID;v.Rule.ApprovedAt=&c.At
	case StatusScheduled:v.PublishedBy=c.ActorID;v.ScheduledFor=c.ScheduledFor
	case StatusActive:v.ActivatedAt=c.At
	case StatusRetired:v.RetiredAt=c.At}
	r.records[k]=v;r.transitions=append(r.transitions,c);return v,nil
}
func(r *lifecycleRepo)ListDue(_ context.Context,now time.Time,limit int)([]Record,error){out:=[]Record{};for _,v:=range r.records{if v.Rule.Status==StatusScheduled&&!v.ScheduledFor.After(now){out=append(out,v)}};if len(out)>limit{out=out[:limit]};return out,nil}
func(r *lifecycleRepo)ListVersions(context.Context,string,string)([]Record,error){return nil,nil}
type lifecycleGrants map[Action]bool
func(g lifecycleGrants)HasGrant(context.Context,string,string,Action)(bool,error){return g[ActionAuthor]||g[ActionApprove]||g[ActionPublish]||g[ActionRetire],nil}
type exactLifecycleGrants map[Action]bool
func(g exactLifecycleGrants)HasGrant(_ context.Context,_,_ string,a Action)(bool,error){return g[a],nil}
type marketGate struct{enabled bool;err error}
func(g marketGate)Enabled(context.Context,string,string)(bool,error){return g.enabled,g.err}
func baseRule()Rule{approved:=time.Date(2026,11,30,8,0,0,0,time.UTC);return Rule{ID:"commission-om",Version:1,MarketID:"OM",Currency:"OMR",Kind:Commission,ValueClass:Cash,Status:StatusDraft,Basis:FixedMinor,Rate:100,Rounding:HalfUp,EffectiveFrom:approved.Add(time.Hour),Priority:1,Provenance:"adopter-proposal"}}
func setupFinanceLifecycle()(Service,*lifecycleRepo){repo:=&lifecycleRepo{records:map[string]Record{}};now:=time.Date(2026,11,30,9,0,0,0,time.UTC);return Service{Repository:repo,Grants:exactLifecycleGrants{ActionRead:true,ActionAuthor:true,ActionApprove:true,ActionPublish:true,ActionRetire:true},Markets:marketGate{enabled:true},Now:func()time.Time{return now}},repo}
func TestCreateDraftAndApproveRequiresSeparateActor(t *testing.T){s,r:=setupFinanceLifecycle();draft,err:=s.CreateDraft(context.Background(),Actor{"tenant","author"},baseRule(),"proposal");if err!=nil{t.Fatal(err)};if _,err=s.Approve(context.Background(),Actor{"tenant","author"},draft.Rule.ID,1,"approval-1","reviewed");!errors.Is(err,ErrLifecycleConflict){t.Fatalf("self-approval allowed: %v",err)};approved,err:=s.Approve(context.Background(),Actor{"tenant","reviewer"},draft.Rule.ID,1,"approval-1","reviewed");if err!=nil||approved.Rule.Status!=StatusApproved||approved.ApprovedBy!="reviewer"{t.Fatalf("approval failed: %#v %v",approved,err)};if len(r.transitions)!=1{t.Fatal("approval event not recorded")}}
func TestScheduleAndActivationRecheckMarketEligibility(t *testing.T){s,r:=setupFinanceLifecycle();d,_:=s.CreateDraft(context.Background(),Actor{"tenant","author"},baseRule(),"proposal");a,err:=s.Approve(context.Background(),Actor{"tenant","reviewer"},d.Rule.ID,1,"approval","reviewed");if err!=nil{t.Fatal(err)};scheduled,err:=s.Schedule(context.Background(),Actor{"tenant","publisher"},a.Rule.ID,1,a.Rule.EffectiveFrom.Add(time.Hour),"schedule");if err!=nil||scheduled.Rule.Status!=StatusScheduled{t.Fatalf("schedule failed: %#v %v",scheduled,err)};s.Now=func()time.Time{return a.Rule.EffectiveFrom.Add(2*time.Hour)};s.Markets=marketGate{enabled:false};count,err:=s.ActivateDue(context.Background(),10);if err!=nil||count!=0||r.records[key(d.Rule.ID,1)].Rule.Status!=StatusScheduled{t.Fatalf("disabled market activated: %d %v",count,err)};s.Markets=marketGate{enabled:true};count,err=s.ActivateDue(context.Background(),10);if err!=nil||count!=1||r.records[key(d.Rule.ID,1)].Rule.Status!=StatusActive{t.Fatalf("enabled market did not activate: %d %v",count,err)}}
func TestPreviewAndDiffUseImmutableVersions(t *testing.T){s,r:=setupFinanceLifecycle();d,_:=s.CreateDraft(context.Background(),Actor{"tenant","author"},baseRule(),"proposal");r.records[key(d.Rule.ID,2)]=Record{TenantID:"tenant",Rule:Rule{ID:d.Rule.ID,Version:2,MarketID:"OM",Currency:"OMR",Kind:Commission,ValueClass:Cash,Status:StatusDraft,Basis:FixedMinor,Rate:200,Rounding:HalfUp,EffectiveFrom:d.Rule.EffectiveFrom,Priority:1,Provenance:"new"}};diff,err:=s.Diff(context.Background(),Actor{"tenant","reviewer"},d.Rule.ID,1,2);if err!=nil||len(diff)==0{t.Fatalf("diff missing: %#v %v",diff,err)}}
