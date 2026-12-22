package growthcontent

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"
)

type fakeGrowthRepo struct { versions map[string]Version; transitions []TransitionCommand; events []LifecycleEvent; next int }
func (f *fakeGrowthRepo) CreateDraft(_ context.Context, v Version) (Version,error) {
	f.next++; v.ID="v1"; v.Page.Version=f.next; f.versions[v.ID]=v; return v,nil
}
func (f *fakeGrowthRepo) GetVersion(_ context.Context, tenant,id string)(Version,error){
	v,ok:=f.versions[id]; if !ok || v.TenantID!=tenant { return Version{},ErrNotFound }; return v,nil
}
func (f *fakeGrowthRepo) Transition(_ context.Context,c TransitionCommand)(Version,error){
	v,ok:=f.versions[c.VersionID]; if !ok || v.TenantID!=c.TenantID { return Version{},ErrNotFound }
	if v.Page.Status!=c.ExpectedStatus { return Version{},ErrConflict }
	v.Page.Status=c.NextStatus
	if c.NextStatus==StatusScheduled { v.Page.ScheduledFor=c.ScheduledFor; v.PublisherIdentityID=c.PublisherIdentityID }
	if c.NextStatus==StatusPublished { v.Page.ScheduledFor=time.Time{}; v.Page.PublishedAt=c.At; if c.PublisherIdentityID!="" { v.PublisherIdentityID=c.PublisherIdentityID } }
	if c.NextStatus==StatusApproved { v.ReviewerIdentityID=c.ReviewerIdentityID; v.ApprovalReference=c.ApprovalReference; v.ApprovedAt=c.At }
	f.versions[c.VersionID]=v; f.transitions=append(f.transitions,c); return v,nil
}
func (f *fakeGrowthRepo) ListDueScheduled(_ context.Context,now time.Time,limit int)([]Version,error){
	out:=[]Version{}; for _,v:=range f.versions { if v.Page.Status==StatusScheduled && !v.Page.ScheduledFor.After(now) { out=append(out,v) } }; if len(out)>limit { out=out[:limit] }; return out,nil
}

func (f *fakeGrowthRepo) ListVersions(_ context.Context, tenantID, actorIdentityID string, filter ListFilter, after *ListCursor, limit int, ownOnly bool) ([]Version, error) {
	out := make([]Version, 0)
	for _, version := range f.versions {
		if version.TenantID != tenantID || (ownOnly && version.AuthorIdentityID != actorIdentityID) {
			continue
		}
		if filter.Market != "" && version.Page.Market != filter.Market ||
			filter.Locale != "" && version.Page.Locale != filter.Locale ||
			filter.Service != "" && version.Page.Service != filter.Service ||
			filter.Region != "" && version.Page.Region != filter.Region ||
			filter.Status != "" && version.Page.Status != filter.Status {
			continue
		}
		if after != nil {
			if version.CreatedAt.After(after.CreatedAt) ||
				(version.CreatedAt.Equal(after.CreatedAt) && version.ID >= after.VersionID) {
				continue
			}
		}
		out = append(out, version)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeGrowthRepo) ListEvents(_ context.Context, tenantID, versionID string) ([]LifecycleEvent, error) {
	out := make([]LifecycleEvent, 0)
	for _, event := range f.events {
		if event.VersionID == versionID {
			if version, ok := f.versions[versionID]; ok && version.TenantID == tenantID {
				out = append(out, event)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}
type fakeGrowthGrants map[Action]bool
func (f fakeGrowthGrants) HasGrant(context.Context,string,string,Action)(bool,error){ return f[ActionAuthor] || f[ActionReview] || f[ActionPublish],nil }
type exactGrowthGrants map[string]bool
func (f exactGrowthGrants) HasGrant(_ context.Context,_,_ string,a Action)(bool,error){ return f[string(a)],nil }
type fakeGrowthEligibility struct { eligible bool; err error }
func (f fakeGrowthEligibility) Eligible(context.Context,Page)(bool,error){ return f.eligible,f.err }
func validLifecyclePage() Page { p:=validPage("en"); p.Market="OM"; return p }
func setupGrowthService() (Service,*fakeGrowthRepo) {
	repo:=&fakeGrowthRepo{versions:map[string]Version{}}
	grants:=exactGrowthGrants{string(ActionAuthor):true,string(ActionReview):true,string(ActionPublish):true}
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	return Service{Repository:repo,Grants:grants,Eligibility:fakeGrowthEligibility{eligible:true},Now:func()time.Time{return now}},repo
}
func TestCreateDraftStoresAIAsUntrustedProvenanceOnly(t *testing.T){
	s,repo:=setupGrowthService()
	provenance:=AIProvenance{Origin:"ai",Provider:"local",Model:"fixture",PromptVersion:"v1",GeneratedAt:time.Date(2026,11,30,9,0,0,0,time.UTC)}
	v,err:=s.CreateDraft(context.Background(),Actor{TenantID:"t1",IdentityID:"author"},validLifecyclePage(),provenance)
	if err!=nil || v.Page.Status!=StatusDraft || v.AuthorIdentityID!="author" || repo.versions[v.ID].AIProvenance.Model!="fixture" { t.Fatalf("unexpected AI draft: %#v %v",v,err) }
}
func TestReviewRejectsAuthorSelfReview(t *testing.T){
	s,repo:=setupGrowthService()
	v:=Version{ID:"v1",TenantID:"t1",Page:validLifecyclePage(),AuthorIdentityID:"author"}; v.Page.Status=StatusSubmitted; repo.versions[v.ID]=v
	_,err:=s.Review(context.Background(),Actor{TenantID:"t1",IdentityID:"author"},v.ID,true,"review","approval-1")
	if !errors.Is(err,ErrConflict){t.Fatalf("self review was not rejected: %v",err)}
}
func TestReviewRequiresExplicitReviewerAndApprovalReference(t *testing.T){
	s,repo:=setupGrowthService()
	v:=Version{ID:"v1",TenantID:"t1",Page:validLifecyclePage(),AuthorIdentityID:"author"}; v.Page.Status=StatusSubmitted; repo.versions[v.ID]=v
	_,err:=s.Review(context.Background(),Actor{TenantID:"t1",IdentityID:"reviewer"},v.ID,true,"review","")
	if !errors.Is(err,ErrInvalid){t.Fatalf("missing approval reference accepted: %v",err)}
	got,err:=s.Review(context.Background(),Actor{TenantID:"t1",IdentityID:"reviewer"},v.ID,true,"approved after review","approval-1")
	if err!=nil || got.Page.Status!=StatusApproved || got.ReviewerIdentityID!="reviewer" {t.Fatalf("review failed: %#v %v",got,err)}
}
func TestPublishRequiresSeparatePublisherAndCurrentEligibility(t *testing.T){
	s,repo:=setupGrowthService()
	v:=Version{ID:"v1",TenantID:"t1",Page:validLifecyclePage(),AuthorIdentityID:"author"}; v.Page.Status=StatusApproved; repo.versions[v.ID]=v
	_,err:=s.Publish(context.Background(),Actor{TenantID:"t1",IdentityID:"author"},v.ID,time.Time{},"publish")
	if !errors.Is(err,ErrConflict){t.Fatalf("author published own version: %v",err)}
	s.Eligibility=fakeGrowthEligibility{eligible:false}
	_,err=s.Publish(context.Background(),Actor{TenantID:"t1",IdentityID:"publisher"},v.ID,time.Time{},"publish")
	if !errors.Is(err,ErrIneligible){t.Fatalf("ineligible content published: %v",err)}
}
func TestScheduledPublicationRechecksEligibilityAndCancels(t *testing.T){
	s,repo:=setupGrowthService()
	now:=s.now()
	v:=Version{ID:"v1",TenantID:"t1",Page:validLifecyclePage(),AuthorIdentityID:"author"}; v.Page.Status=StatusApproved; repo.versions[v.ID]=v
	scheduled,err:=s.Publish(context.Background(),Actor{TenantID:"t1",IdentityID:"publisher"},v.ID,now.Add(time.Hour),"schedule")
	if err!=nil || scheduled.Page.Status!=StatusScheduled {t.Fatalf("schedule failed: %#v %v",scheduled,err)}
	// Simulate the scheduler running at the due time after catalog visibility changes.
	s.Now=func()time.Time{return now.Add(2*time.Hour)}
	s.Eligibility=fakeGrowthEligibility{eligible:false}
	activated,err:=s.ActivateDue(context.Background(),10)
	if err!=nil || activated!=0 || repo.versions[v.ID].Page.Status!=StatusCancelled {t.Fatalf("ineligible schedule was exposed: %d %v",activated,err)}
}
func TestGrantLookupFailureFailsClosed(t *testing.T){
	repo:=&fakeGrowthRepo{versions:map[string]Version{}}
	s:=Service{Repository:repo,Grants:grantFailure{}}
	_,err:=s.CreateDraft(context.Background(),Actor{TenantID:"t",IdentityID:"a"},validLifecyclePage(),AIProvenance{})
	if !errors.Is(err,ErrUnauthorized){t.Fatalf("grant resolver failure did not deny: %v",err)}
}
type grantFailure struct{}
func(grantFailure) HasGrant(context.Context,string,string,Action)(bool,error){return false,errors.New("private grant lookup failure")}


func TestEditorialQueueUsesTenantActorCapabilitiesAndBoundCursors(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	repo := &fakeGrowthRepo{versions: map[string]Version{
		"v-new": {ID: "v-new", TenantID: "tenant-a", AuthorIdentityID: "author-a", CreatedAt: now, Page: validLifecyclePage()},
		"v-old": {ID: "v-old", TenantID: "tenant-a", AuthorIdentityID: "author-a", CreatedAt: now.Add(-time.Hour), Page: validLifecyclePage()},
		"v-other": {ID: "v-other", TenantID: "tenant-a", AuthorIdentityID: "author-b", CreatedAt: now.Add(-2 * time.Hour), Page: validLifecyclePage()},
		"v-foreign": {ID: "v-foreign", TenantID: "tenant-b", AuthorIdentityID: "author-a", CreatedAt: now.Add(-3 * time.Hour), Page: validLifecyclePage()},
	}}
	service := Service{Repository: repo, Grants: exactGrowthGrants{string(ActionAuthor): true}}
	author := Actor{TenantID: "tenant-a", IdentityID: "author-a"}

	first, err := service.ListVersions(context.Background(), author, ListFilter{}, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Versions) != 1 || first.Versions[0].ID != "v-new" ||
		first.NextCursor == "" || !first.Capabilities.CanAuthor ||
		first.Capabilities.CanReview || first.Capabilities.CanPublish {
		t.Fatalf("author queue or capabilities were incorrect: %#v", first)
	}
	second, err := service.ListVersions(context.Background(), author, ListFilter{}, first.NextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Versions) != 1 || second.Versions[0].ID != "v-old" || second.NextCursor != "" {
		t.Fatalf("author pagination returned wrong second page: %#v", second)
	}
	if _, err = service.ListVersions(context.Background(), author, ListFilter{Status: StatusPublished}, first.NextCursor, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cursor must be bound to exact filters: %v", err)
	}
	foreignActor := Actor{TenantID: "tenant-b", IdentityID: "author-a"}
	if _, err = service.ListVersions(context.Background(), foreignActor, ListFilter{}, first.NextCursor, 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cursor must be bound to tenant and actor: %v", err)
	}

	service.Grants = exactGrowthGrants{string(ActionReview): true}
	reviewer := Actor{TenantID: "tenant-a", IdentityID: "reviewer-a"}
	reviewQueue, err := service.ListVersions(context.Background(), reviewer, ListFilter{Market: "OM", Locale: "en"}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(reviewQueue.Versions) != 3 || !reviewQueue.Capabilities.CanReview ||
		reviewQueue.Capabilities.CanAuthor || reviewQueue.Capabilities.CanPublish {
		t.Fatalf("reviewer queue/capabilities did not include tenant versions only: %#v", reviewQueue)
	}
}

func TestEditorialLifecycleHistoryIsTenantScopedAndOrdered(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	version := Version{ID: "v1", TenantID: "tenant-a", AuthorIdentityID: "author-a", Page: validLifecyclePage()}
	repo := &fakeGrowthRepo{
		versions: map[string]Version{"v1": version},
		events: []LifecycleEvent{
			{ID: "event-2", VersionID: "v1", EventType: "submitted", FromStatus: StatusDraft, ToStatus: StatusSubmitted, ActorKind: "operator", ActorIdentityID: "author-a", Reason: "ready for review", CreatedAt: now.Add(time.Minute)},
			{ID: "event-1", VersionID: "v1", EventType: "created", ToStatus: StatusDraft, ActorKind: "operator", ActorIdentityID: "author-a", Reason: "initial draft", CreatedAt: now},
		},
	}
	service := Service{Repository: repo, Grants: exactGrowthGrants{string(ActionAuthor): true}}
	author := Actor{TenantID: "tenant-a", IdentityID: "author-a"}
	events, err := service.ListEvents(context.Background(), author, "v1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].ID != "event-1" || events[1].ID != "event-2" ||
		events[1].FromStatus != StatusDraft || events[1].ToStatus != StatusSubmitted ||
		events[1].Reason != "ready for review" || events[1].ActorIdentityID != author.IdentityID {
		t.Fatalf("lifecycle event history lost transition provenance: %#v", events)
	}
	otherAuthor := Actor{TenantID: "tenant-a", IdentityID: "author-b"}
	if _, err = service.ListEvents(context.Background(), otherAuthor, "v1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("author-only capability must not read another author's history: %v", err)
	}
	service.Grants = exactGrowthGrants{string(ActionReview): true}
	reviewer := Actor{TenantID: "tenant-a", IdentityID: "reviewer-a"}
	if _, err = service.ListEvents(context.Background(), reviewer, "v1"); err != nil {
		t.Fatalf("reviewer should read tenant-scoped lifecycle history: %v", err)
	}
	service.Grants = exactGrowthGrants{string(ActionAuthor): true}
	if _, err = service.GetVersionForActor(context.Background(), otherAuthor, "v1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("author-only capability must not read another author's version detail: %v", err)
	}
	service.Grants = exactGrowthGrants{string(ActionReview): true}
	if _, err = service.GetVersionForActor(context.Background(), reviewer, "v1"); err != nil {
		t.Fatalf("reviewer should read tenant-scoped version detail: %v", err)
	}
	if _, err = service.ListEvents(context.Background(), Actor{TenantID: "tenant-b", IdentityID: "reviewer-a"}, "v1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant lifecycle history must be hidden: %v", err)
	}
}
