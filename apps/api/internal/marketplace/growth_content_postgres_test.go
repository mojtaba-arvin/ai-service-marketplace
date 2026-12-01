package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

type growthContentFixture struct {
	pool *pgxpool.Pool
	store *Store
	tenant string
	author,reviewer,publisher,secondPublisher string
	service growthcontent.Service
	now time.Time
}

func newGrowthContentFixture(t *testing.T) growthContentFixture {
	t.Helper()
	pool,store,supportActor,_,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	tenant:=supportActor.TenantID
	makeOperator:=func()string{
		identity:=newTestIdentity(t,ctx,pool)
		if _,err:=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')`,newTestID(t),identity,tenant);err!=nil{t.Fatal(err)}
		return identity
	}
	author,reviewer,publisher,secondPublisher:=makeOperator(),makeOperator(),makeOperator(),makeOperator()
	grant:=func(identity,action string){
		tx,err:=pool.Begin(ctx);if err!=nil{t.Fatal(err)}
		grantID:="growth-grant-"+newTestID(t)
		if _,err=tx.Exec(ctx,`
			INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,granted_by_identity_id,grant_reason)
			VALUES($1,$2,$3,$4,'system_bootstrap',NULL,'growth integration fixture')
		`,grantID,identity,tenant,action);err!=nil{_ = tx.Rollback(ctx);t.Fatal(err)}
		if _,err=tx.Exec(ctx,`
			INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,actor_identity_id,reason,after_state)
			VALUES($1,$2,$3,$4,'granted','system_bootstrap',NULL,'growth integration fixture',$5::jsonb)
		`,grantID,tenant,identity,action,[]byte(`{"fixture":true}`));err!=nil{_ = tx.Rollback(ctx);t.Fatal(err)}
		if err=tx.Commit(ctx);err!=nil{t.Fatal(err)}
	}
	grant(author,string(growthcontent.ActionAuthor))
	grant(author,string(growthcontent.ActionReview))
	grant(author,string(growthcontent.ActionPublish))
	grant(reviewer,string(growthcontent.ActionReview))
	grant(publisher,string(growthcontent.ActionPublish))
	grant(secondPublisher,string(growthcontent.ActionPublish))
	if _,err:=pool.Exec(ctx,`INSERT INTO service_categories(id,slug,display_name,enabled) VALUES('growth-ac-repair','ac-repair','AC repair',true)`);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES('OM','growth-ac-repair',true)`);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO category_translations(market_code,category_id,locale,display_name,description) VALUES('OM','growth-ac-repair','en','AC repair','Repair and maintenance')`);err!=nil{t.Fatal(err)}
	providerIdentity:=newTestIdentity(t,ctx,pool)
	providerID:="growth-provider-"+newTestID(t)
	now:=time.Now().UTC().Truncate(time.Microsecond)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
		VALUES($1,$2,$3,'Growth eligibility provider',true,$4,$2)
	`,providerID,providerIdentity,tenant,now);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`
		INSERT INTO provider_skills(id,provider_id,category_id,verified_at,verified_by_identity_id)
		VALUES($1,$2,'growth-ac-repair',$3,$4)
	`,"growth-skill-"+newTestID(t),providerID,now,providerIdentity);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`
		INSERT INTO provider_service_areas(id,provider_id,country_code,region_code,city_code,area_code,active)
		VALUES($1,$2,'OM','Muscat','Muscat','Al-Khuwair',true)
	`,"growth-area-"+newTestID(t),providerID);err!=nil{t.Fatal(err)}
	service:=store.GrowthContentService()
	service.Now=func()time.Time{return now}
	return growthContentFixture{pool:pool,store:store,tenant:tenant,author:author,reviewer:reviewer,
		publisher:publisher,secondPublisher:secondPublisher,service:service,now:now}
}

func (f growthContentFixture) page()growthcontent.Page{
	return growthcontent.Page{
		Key:growthcontent.Key{Market:"OM",Locale:"en",Service:"growth-ac-repair",Region:"Muscat"},
		Version:1,ServiceSlug:"ac-repair",RegionSlug:"muscat",Title:"Air conditioner repair in Muscat",
		Description:"Verified local repair services for homes and businesses in Muscat.",
		StructuredData:json.RawMessage(`{"@type":"Service","name":"Air conditioner repair"}`),
		Body:strings.Repeat("Qualified local technicians provide careful diagnostics, transparent estimates, and reliable repairs for residential and commercial air conditioning systems in Muscat. ",3),
	}
}
func (f growthContentFixture) actor(identity string)growthcontent.Actor{return growthcontent.Actor{TenantID:f.tenant,IdentityID:identity}}
func (f growthContentFixture) createApproved(t *testing.T)growthcontent.Version{
	t.Helper();ctx:=context.Background()
	draft,err:=f.service.CreateDraft(ctx,f.actor(f.author),f.page(),growthcontent.AIProvenance{})
	if err!=nil{t.Fatalf("create draft: %v",err)}
	if draft.Page.Version!=1||draft.Page.TenantID!=f.tenant{t.Fatalf("unexpected tenant/version allocation: %#v",draft.Page)}
	submitted,err:=f.service.Submit(ctx,f.actor(f.author),draft.ID);if err!=nil{t.Fatalf("submit: %v",err)}
	if _,selfErr:=f.service.Review(ctx,f.actor(f.author),submitted.ID,true,"self review","approval-self");!errors.Is(selfErr,growthcontent.ErrConflict){t.Fatalf("author self-review error=%v",selfErr)}
	approved,err:=f.service.Review(ctx,f.actor(f.reviewer),submitted.ID,true,"reviewed against source material","approval-growth-1")
	if err!=nil{t.Fatalf("review: %v",err)}
	return approved
}

type growthEligibilityMutator struct{store *Store;pool *pgxpool.Pool}
func (m growthEligibilityMutator) Eligible(ctx context.Context,p growthcontent.Page)(bool,error){
	eligible,err:=(postgresGrowthContentEligibility{store:m.store}).Eligible(ctx,p)
	if err!=nil||!eligible{return eligible,err}
	if _,err=m.pool.Exec(ctx,`UPDATE market_category_visibility SET visible=false WHERE market_code='OM' AND category_id='growth-ac-repair'`);err!=nil{return false,err}
	return true,nil
}

func TestPostgresGrowthContentEnforcesSeparateAuthorReviewerPublisherAndImmutableEvidence(t *testing.T){
	f:=newGrowthContentFixture(t);ctx:=context.Background()
	approved:=f.createApproved(t)
	if _,err:=f.service.Publish(ctx,f.actor(f.reviewer),approved.ID,time.Time{},"publish");!errors.Is(err,growthcontent.ErrUnauthorized){t.Fatalf("reviewer without publisher grant error=%v",err)}
	if _,err:=f.service.Publish(ctx,f.actor(f.author),approved.ID,time.Time{},"publish");!errors.Is(err,growthcontent.ErrConflict){t.Fatalf("author with publisher grant self-published: %v",err)}
	published,err:=f.service.Publish(ctx,f.actor(f.publisher),approved.ID,time.Time{},"publish after independent review")
	if err!=nil||published.Page.Status!=growthcontent.StatusPublished{t.Fatalf("publisher transition: %#v %v",published,err)}
	if _,err=f.service.Repository.GetVersion(ctx,"other-tenant",approved.ID);!errors.Is(err,growthcontent.ErrNotFound){t.Fatalf("cross-tenant read error=%v",err)}
	if _,err=f.pool.Exec(ctx,`UPDATE growth_content_versions SET body='tampered' WHERE id=$1`,approved.ID);err==nil{t.Fatal("immutable content update unexpectedly succeeded")}
	if _,err=f.pool.Exec(ctx,`DELETE FROM growth_content_versions WHERE id=$1`,approved.ID);err==nil{t.Fatal("immutable version delete unexpectedly succeeded")}
	if _,err=f.pool.Exec(ctx,`UPDATE growth_content_lifecycle_events SET reason='tampered' WHERE version_id=$1`,approved.ID);err==nil{t.Fatal("lifecycle event update unexpectedly succeeded")}
	if _,err=f.pool.Exec(ctx,`TRUNCATE growth_content_lifecycle_events`);err==nil{t.Fatal("lifecycle event truncate unexpectedly succeeded")}
	var eventCount int
	if err=f.pool.QueryRow(ctx,`SELECT count(*) FROM growth_content_lifecycle_events WHERE version_id=$1`,approved.ID).Scan(&eventCount);err!=nil{t.Fatal(err)}
	if eventCount!=4{t.Fatalf("expected created, submitted, approved and published evidence, got %d",eventCount)}
}

func TestPostgresGrowthContentRechecksEligibilityInsidePublishTransaction(t *testing.T){
	f:=newGrowthContentFixture(t);ctx:=context.Background()
	approved:=f.createApproved(t)
	f.service.Eligibility=growthEligibilityMutator{store:f.store,pool:f.pool}
	_,err:=f.service.Publish(ctx,f.actor(f.publisher),approved.ID,time.Time{},"publish")
	if !errors.Is(err,growthcontent.ErrIneligible){t.Fatalf("transactional eligibility recheck error=%v",err)}
	current,err:=f.service.Repository.GetVersion(ctx,f.tenant,approved.ID);if err!=nil{t.Fatal(err)}
	if current.Page.Status!=growthcontent.StatusApproved{t.Fatalf("ineligible version transitioned to %s",current.Page.Status)}
	var publishedEvents int
	if err=f.pool.QueryRow(ctx,`SELECT count(*) FROM growth_content_lifecycle_events WHERE version_id=$1 AND event_type='published'`,approved.ID).Scan(&publishedEvents);err!=nil{t.Fatal(err)}
	if publishedEvents!=0{t.Fatalf("ineligible publication wrote %d published events",publishedEvents)}
}

func TestPostgresGrowthContentScheduledActivationRechecksEligibilityAndCancels(t *testing.T){
	f:=newGrowthContentFixture(t);ctx:=context.Background()
	approved:=f.createApproved(t)
	due:=f.now.Add(time.Minute)
	scheduled,err:=f.service.Publish(ctx,f.actor(f.publisher),approved.ID,due,"schedule publication")
	if err!=nil||scheduled.Page.Status!=growthcontent.StatusScheduled{t.Fatalf("schedule: %#v %v",scheduled,err)}
	f.service.Now=func()time.Time{return due.Add(time.Second)}
	f.service.Eligibility=growthEligibilityMutator{store:f.store,pool:f.pool}
	activated,err:=f.service.ActivateDue(ctx,10)
	if err!=nil||activated!=0{t.Fatalf("activation count=%d err=%v",activated,err)}
	current,err:=f.service.Repository.GetVersion(ctx,f.tenant,approved.ID);if err!=nil{t.Fatal(err)}
	if current.Page.Status!=growthcontent.StatusCancelled{t.Fatalf("stale schedule exposed as %s",current.Page.Status)}
	var cancelled int
	if err=f.pool.QueryRow(ctx,`SELECT count(*) FROM growth_content_lifecycle_events WHERE version_id=$1 AND event_type='cancelled'`,approved.ID).Scan(&cancelled);err!=nil{t.Fatal(err)}
	if cancelled!=1{t.Fatalf("expected one cancellation event, got %d",cancelled)}
}

func TestPostgresGrowthContentConcurrentPublishHasOneWinner(t *testing.T){
	f:=newGrowthContentFixture(t);ctx:=context.Background()
	approved:=f.createApproved(t)
	start:=make(chan struct{});errs:=make(chan error,2)
	for _,identity:=range []string{f.publisher,f.secondPublisher}{
		identity:=identity
		go func(){<-start;_,err:=f.service.Publish(ctx,f.actor(identity),approved.ID,time.Time{},"concurrent publish");errs<-err}()
	}
	close(start)
	successes,conflicts:=0,0
	for range 2{
		err:=<-errs
		switch{case err==nil:successes++;case errors.Is(err,growthcontent.ErrConflict):conflicts++;default:t.Fatalf("unexpected publish error: %v",err)}
	}
	if successes!=1||conflicts!=1{t.Fatalf("expected one publisher winner; success=%d conflicts=%d",successes,conflicts)}
	var published int
	if err:=f.pool.QueryRow(ctx,`SELECT count(*) FROM growth_content_lifecycle_events WHERE version_id=$1 AND event_type='published'`,approved.ID).Scan(&published);err!=nil{t.Fatal(err)}
	if published!=1{t.Fatalf("expected exactly one published event, got %d",published)}
}

func TestPostgresGrowthContentRoleWithoutExactGrantCannotCreateDraft(t *testing.T){
	f:=newGrowthContentFixture(t);ctx:=context.Background()
	ungranted:=newTestIdentity(t,ctx,f.pool)
	if _,err:=f.pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')`,newTestID(t),ungranted,f.tenant);err!=nil{t.Fatal(err)}
	_,err:=f.service.CreateDraft(ctx,f.actor(ungranted),f.page(),growthcontent.AIProvenance{})
	if !errors.Is(err,growthcontent.ErrUnauthorized){t.Fatalf("operator role without author grant created draft: %v",err)}
}
