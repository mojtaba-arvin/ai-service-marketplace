package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func supportEscalationPostgresFixture(t *testing.T) (*pgxpool.Pool, *Store, Actor, string, string) {
	t.Helper()
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),45*time.Second); defer cancel()
	admin,err:=pgxpool.New(ctx,dsn);if err!=nil{t.Fatal(err)}
	schema:="support_escalation_"+fmt.Sprint(time.Now().UnixNano())
	if _,err=admin.Exec(ctx,"CREATE SCHEMA "+schema);err!=nil{admin.Close();t.Fatal(err)}
	config,err:=pgxpool.ParseConfig(dsn);if err!=nil{t.Fatal(err)}
	config.ConnConfig.RuntimeParams["search_path"]=schema
	pool,err:=pgxpool.NewWithConfig(ctx,config);if err!=nil{t.Fatal(err)}
	t.Cleanup(func(){pool.Close();_,_=admin.Exec(context.Background(),"DROP SCHEMA "+schema+" CASCADE");admin.Close()})
	for _,name:=range []string{
		"001_walking_skeleton.sql","002_identity.sql","003_sessions.sql","004_catalog.sql","005_pricing.sql",
		"006_provider_eligibility.sql","007_market_config.sql","008_catalog_localization.sql",
		"015_order_schedule.sql","016_cancellation_policy.sql","017_provider_availability.sql",
		"018_dispatch_offers.sql","019_outbox_delivery.sql","021_support_cases.sql","022_identity_memberships.sql",
		"023_order_tenant_scope.sql","025_auth_devices.sql","031_operator_action_grants.sql",
		"032_operator_permission_event_integrity.sql","046_support_escalation_workflow.sql",
		"047_professional_export_audits.sql","048_growth_content_lifecycle.sql", "052_identity_membership_lifecycle.sql",
		"049_professional_offline_commands.sql","050_support_teams.sql",
		"093_support_knowledge_base.sql",
		"094_support_escalation_requests.sql",
	"096_order_lifecycle_state_machine.sql",}{
		raw,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name));if readErr!=nil{t.Fatal(readErr)}
		if _,err=execMigrationScript(ctx,pool,raw);err!=nil{t.Fatalf("apply %s: %v",name,err)}
	}
	actorID:=newTestIdentity(t,ctx,pool)
	targetID:=newTestIdentity(t,ctx,pool)
	requesterID:=newTestIdentity(t,ctx,pool)
	tenant:="support-tenant-"+newTestID(t)
	if _,err=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true),($1,$3,true)`,tenant,actorID,targetID);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'support'),($4,$5,$3,'support')`,newTestID(t),actorID,tenant,newTestID(t),targetID);err!=nil{t.Fatal(err)}
	var defaultGrantCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_agent_action_grants WHERE tenant_id=$1 AND identity_id=$2`,tenant,targetID).Scan(&defaultGrantCount);err!=nil{t.Fatal(err)}
	if defaultGrantCount!=0{t.Fatalf("new support agent received %d implicit grants",defaultGrantCount)}
	for _,action:=range []string{"support:case:read","support:escalation:manage","support:escalation:approve","support:escalation:request","support:team:manage"}{
		if _,err=pool.Exec(ctx,`INSERT INTO support_agent_action_grants(id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason) VALUES($1,$2,$3,$4,$3,'integration fixture')`,"grant-"+action+"-"+newTestID(t),tenant,actorID,action);err!=nil{t.Fatal(err)}
	}
	if _,err=pool.Exec(ctx,`
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en','OMR','Asia/Muscat','test-v1',true)
		ON CONFLICT(code) DO NOTHING
	`);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','en',true) ON CONFLICT DO NOTHING`);err!=nil{t.Fatal(err)}
	return pool,&Store{DB:pool},Actor{SubjectID:actorID,TenantID:tenant,Role:RoleSupport},targetID,requesterID
}

func TestPostgresEscalationApprovalIsAtomicAndIdempotent(t *testing.T) {
	pool,store,actor,targetID,requesterID:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	now:=time.Now().UTC().Truncate(time.Microsecond)
	due:=now.Add(time.Hour)
	caseID:="case-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Escalation test case','fixture',$4)
	`,caseID,actor.TenantID,requesterID,due);err!=nil{t.Fatal(err)}
	var caseUpdated time.Time
	if err:=pool.QueryRow(ctx,`SELECT updated_at FROM support_cases WHERE id=$1`,caseID).Scan(&caseUpdated);err!=nil{t.Fatal(err)}
	service:=store.SupportEscalationServiceForStore()
	service.Now=func()time.Time{return now}
	policy,err:=service.CreatePolicy(ctx,actor,EscalationPolicy{
		ID:"policy-"+newTestID(t),EffectiveFrom:now.Add(-time.Hour),
		Steps:[]EscalationStep{{Level:1,OffsetFromDueSeconds:7200,TargetSupportIdentityID:targetID,TargetPriority:"high"}},
	})
	if err!=nil{t.Fatalf("create policy: %v",err)}
	if policy.Version!=1{t.Fatalf("first policy version=%d, want 1",policy.Version)}
	created,err:=service.GenerateCandidates(ctx,10)
	if err!=nil||created!=1{t.Fatalf("generate candidate: created=%d err=%v",created,err)}
	replayed,err:=service.GenerateCandidates(ctx,10)
	if err!=nil||replayed!=0{t.Fatalf("candidate generation replay: created=%d err=%v",replayed,err)}
	candidates,err:=service.ListQueue(ctx,actor,EscalationQueueFilter{Status:"pending"},10)
	if err!=nil||len(candidates)!=1{t.Fatalf("list queue: candidates=%d err=%v",len(candidates),err)}
	candidate:=candidates[0]
	template:=NotificationTemplateRef{ID:"approved-template",Revision:1,TenantID:actor.TenantID,MarketID:"OM",Locale:"en",Approved:true}
	service.Templates=escalationTemplateFixture{template:template}
	approved,err:=service.Approve(ctx,actor,candidate.ID,"operator approved escalation",true,template.ID)
	if err!=nil{t.Fatalf("approve candidate: %v",err)}
	if approved.Status!="approved"{t.Fatalf("candidate status=%s",approved.Status)}
	var assignee,priority string
	if err=pool.QueryRow(ctx,`SELECT assigned_support_identity_id,priority FROM support_cases WHERE id=$1`,caseID).Scan(&assignee,&priority);err!=nil{t.Fatal(err)}
	if assignee!=targetID||priority!="high"{t.Fatalf("case update assignee=%s priority=%s",assignee,priority)}
	var audits,outboxCount,caseEvents,candidateEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_escalation_events WHERE candidate_id=$1 AND event_type='approved'`,candidate.ID).Scan(&audits);err!=nil{t.Fatal(err)}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_escalation_events WHERE candidate_id=$1 AND event_type='candidate_created' AND actor_kind='system' AND actor_identity_id IS NULL`,candidate.ID).Scan(&candidateEvents);err!=nil{t.Fatal(err)}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='support.escalation.approved'`,candidate.ID).Scan(&outboxCount);err!=nil{t.Fatal(err)}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_case_events WHERE case_id=$1 AND action='assigned'`,caseID).Scan(&caseEvents);err!=nil{t.Fatal(err)}
	if audits!=1||candidateEvents!=1||outboxCount!=1||caseEvents!=1{t.Fatalf("expected one candidate audit and one atomic approval/outbox/case event; candidate=%d approval=%d outbox=%d case_events=%d",candidateEvents,audits,outboxCount,caseEvents)}
	if _,err=pool.Exec(ctx,`UPDATE support_escalation_events SET reason='tampered' WHERE candidate_id=$1`,candidate.ID);err==nil{t.Fatal("escalation audit mutation unexpectedly succeeded")}
	if _,err=service.Approve(ctx,actor,candidate.ID,"duplicate approval",false,"");!errors.Is(err,ErrEscalationConflict){t.Fatalf("duplicate approval error=%v, want conflict",err)}
	var after int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_escalation_events WHERE candidate_id=$1 AND event_type='approved'`,candidate.ID).Scan(&after);err!=nil{t.Fatal(err)}
	if after!=1{t.Fatalf("duplicate approval appended %d approval audits",after)}
	_ = caseUpdated
}

func TestPostgresTeamTargetApprovalAndRevokedGrantFailClosed(t *testing.T) {
	pool,store,actor,targetID,requesterID:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	now:=time.Now().UTC().Truncate(time.Microsecond)
	team,err:=store.CreateSupportTeam(ctx,actor,"Tier Two","create escalation team")
	if err!=nil{t.Fatal(err)}
	if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"add support agent");err!=nil{t.Fatal(err)}
	caseIDs:=[]string{"team-case-"+newTestID(t),"team-case-"+newTestID(t)}
	for _,caseID:=range caseIDs{
		if _,err=pool.Exec(ctx,`
			INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
			VALUES($1,$2,$3,'OM','en','billing','normal','open','Team escalation test case','fixture',$4)
		`,caseID,actor.TenantID,requesterID,now.Add(time.Hour));err!=nil{t.Fatal(err)}
	}
	service:=store.SupportEscalationServiceForStore();service.Now=func()time.Time{return now}
	_,err=service.CreatePolicy(ctx,actor,EscalationPolicy{
		ID:"team-policy-"+newTestID(t),EffectiveFrom:now.Add(-time.Hour),
		Steps:[]EscalationStep{{Level:1,OffsetFromDueSeconds:7200,TargetTeamID:team.ID}},
	})
	if err!=nil{t.Fatal(err)}
	if n,err:=service.GenerateCandidates(ctx,10);err!=nil||n!=2{t.Fatalf("candidate generation n=%d err=%v",n,err)}
	queue,err:=service.ListQueue(ctx,actor,EscalationQueueFilter{Status:"pending"},10)
	if err!=nil||len(queue)!=2{t.Fatalf("queue=%d err=%v",len(queue),err)}
	approved,err:=service.Approve(ctx,actor,queue[0].ID,"approve active team target",false,"")
	if err!=nil||approved.Status!="approved"||approved.ResolvedSupportIdentityID!=targetID{
		t.Fatalf("active team target should resolve to its current member: %#v err=%v",approved,err)
	}
	if _,err=pool.Exec(ctx,`UPDATE support_agent_action_grants SET revoked_at=now(),revoked_by_identity_id=$3,revoke_reason='revoked in fixture' WHERE tenant_id=$1 AND identity_id=$2 AND action='support:escalation:approve'`,actor.TenantID,actor.SubjectID,requesterID);err!=nil{t.Fatal(err)}
	if _,err=service.Approve(ctx,actor,queue[1].ID,"revoked grant",false,"");!errors.Is(err,ErrForbidden){
		t.Fatalf("revoked approval grant should deny, got %v",err)
	}
	var status string
	if err=pool.QueryRow(ctx,`SELECT status FROM support_escalation_candidates WHERE id=$1`,queue[1].ID).Scan(&status);err!=nil{t.Fatal(err)}
	if status!="pending"{t.Fatalf("denied approvals must not mutate candidate, status=%s",status)}
}


func TestPostgresEscalationApprovalMarksChangedCaseCandidateStale(t *testing.T) {
	pool,store,actor,targetID,requesterID:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	now:=time.Now().UTC().Truncate(time.Microsecond)
	caseID:="case-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Stale candidate test','fixture',$4)
	`,caseID,actor.TenantID,requesterID,now.Add(time.Hour));err!=nil{t.Fatal(err)}
	service:=store.SupportEscalationServiceForStore();service.Now=func()time.Time{return now}
	_,err:=service.CreatePolicy(ctx,actor,EscalationPolicy{
		ID:"stale-policy-"+newTestID(t),EffectiveFrom:now.Add(-time.Hour),
		Steps:[]EscalationStep{{Level:1,OffsetFromDueSeconds:7200,TargetSupportIdentityID:targetID}},
	})
	if err!=nil{t.Fatal(err)}
	if n,genErr:=service.GenerateCandidates(ctx,10);genErr!=nil||n!=1{t.Fatalf("generate candidate n=%d err=%v",n,genErr)}
	queue,err:=service.ListQueue(ctx,actor,EscalationQueueFilter{Status:"pending"},10)
	if err!=nil||len(queue)!=1{t.Fatalf("queue candidates=%d err=%v",len(queue),err)}
	if _,err=pool.Exec(ctx,`UPDATE support_cases SET priority='high',updated_at=updated_at+interval '1 second' WHERE id=$1`,caseID);err!=nil{t.Fatal(err)}
	if _,err=service.Approve(ctx,actor,queue[0].ID,"case changed before approval",false,"");!errors.Is(err,ErrEscalationConflict){t.Fatalf("stale approval error=%v",err)}
	var status string
	if err=pool.QueryRow(ctx,`SELECT status FROM support_escalation_candidates WHERE id=$1`,queue[0].ID).Scan(&status);err!=nil{t.Fatal(err)}
	if status!="stale"{t.Fatalf("candidate status=%s, want stale",status)}
	var staleEvents,assignments int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_escalation_events WHERE candidate_id=$1 AND event_type='stale'`,queue[0].ID).Scan(&staleEvents);err!=nil{t.Fatal(err)}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_case_events WHERE case_id=$1 AND action='assigned'`,caseID).Scan(&assignments);err!=nil{t.Fatal(err)}
	if staleEvents!=1||assignments!=0{t.Fatalf("stale decision audit=%d assignment events=%d",staleEvents,assignments)}
}

func TestPostgresEscalationConcurrentApprovalsCommitExactlyOnce(t *testing.T) {
	pool,store,actor,targetID,requesterID:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	otherID:=newTestIdentity(t,ctx,pool)
	if _,err:=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)`,actor.TenantID,otherID);err!=nil{t.Fatal(err)}
	for _,action:=range []string{"support:case:read","support:escalation:approve"}{
		if _,err:=pool.Exec(ctx,`INSERT INTO support_agent_action_grants(id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason) VALUES($1,$2,$3,$4,$5,'concurrent approval fixture')`,"grant-other-"+action+"-"+newTestID(t),actor.TenantID,otherID,action,actor.SubjectID);err!=nil{t.Fatal(err)}
	}
	other:=Actor{SubjectID:otherID,TenantID:actor.TenantID,Role:RoleSupport}
	now:=time.Now().UTC().Truncate(time.Microsecond)
	caseID:="case-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Concurrent approval test','fixture',$4)
	`,caseID,actor.TenantID,requesterID,now.Add(time.Hour));err!=nil{t.Fatal(err)}
	service:=store.SupportEscalationServiceForStore();service.Now=func()time.Time{return now}
	if _,err:=service.CreatePolicy(ctx,actor,EscalationPolicy{
		ID:"concurrent-policy-"+newTestID(t),EffectiveFrom:now.Add(-time.Hour),
		Steps:[]EscalationStep{{Level:1,OffsetFromDueSeconds:7200,TargetSupportIdentityID:targetID}},
	});err!=nil{t.Fatal(err)}
	if n,err:=service.GenerateCandidates(ctx,10);err!=nil||n!=1{t.Fatalf("generate candidate n=%d err=%v",n,err)}
	queue,err:=service.ListQueue(ctx,actor,EscalationQueueFilter{Status:"pending"},10)
	if err!=nil||len(queue)!=1{t.Fatalf("queue candidates=%d err=%v",len(queue),err)}
	start:=make(chan struct{})
	errs:=make(chan error,2)
	for _,approver:=range []Actor{actor,other}{
		approver:=approver
		go func(){<-start;_,approveErr:=service.Approve(ctx,approver,queue[0].ID,"concurrent approval",false,"");errs<-approveErr}()
	}
	close(start)
	successes,conflicts:=0,0
	for range 2 {
		approveErr:=<-errs
		switch {
		case approveErr==nil: successes++
		case errors.Is(approveErr,ErrEscalationConflict): conflicts++
		default: t.Fatalf("unexpected concurrent approval error: %v",approveErr)
		}
	}
	if successes!=1||conflicts!=1{t.Fatalf("expected exactly one approval and one conflict; success=%d conflict=%d",successes,conflicts)}
	var auditCount,assignmentCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_escalation_events WHERE candidate_id=$1 AND event_type='approved'`,queue[0].ID).Scan(&auditCount);err!=nil{t.Fatal(err)}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_case_events WHERE case_id=$1 AND action='assigned'`,caseID).Scan(&assignmentCount);err!=nil{t.Fatal(err)}
	if auditCount!=1||assignmentCount!=1{t.Fatalf("duplicate approval side effects: audit=%d assignments=%d",auditCount,assignmentCount)}
}

func TestPostgresOperatorEscalationRequestIsAtomicAuditedAndIdempotent(t *testing.T) {
	pool, store, actor, targetID, requesterID := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Microsecond)
	caseID := "operator-request-case-" + newTestID(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Operator request case','fixture',$4)
	`, caseID, actor.TenantID, requesterID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var beforeUpdated time.Time
	var beforePriority, beforeStatus string
	var beforeAssignee *string
	if err := pool.QueryRow(ctx, `SELECT updated_at,priority,status,assigned_support_identity_id FROM support_cases WHERE tenant_id=$1 AND id=$2`,
		actor.TenantID, caseID).Scan(&beforeUpdated, &beforePriority, &beforeStatus, &beforeAssignee); err != nil {
		t.Fatal(err)
	}
	service := store.SupportEscalationServiceForStore()
	service.Now = func() time.Time { return now }
	policy, err := service.CreatePolicy(ctx, actor, EscalationPolicy{
		ID: "operator-request-policy-" + newTestID(t), EffectiveFrom: now.Add(-time.Hour),
		Steps: []EscalationStep{{Level: 1, OffsetFromDueSeconds: 7200, TargetSupportIdentityID: targetID, TargetPriority: "high"}},
	})
	if err != nil {
		t.Fatalf("create policy: %v", err)
	}
	candidate, created, err := service.RequestCandidate(ctx, actor, caseID, policy.ID, 1, "operator requested urgent review", "operator-request-001")
	if err != nil || !created || candidate.Status != "pending" || candidate.RequestReason != "operator requested urgent review" {
		t.Fatalf("operator request failed: candidate=%+v created=%v err=%v", candidate, created, err)
	}
	var status, requestReason string
	if err = pool.QueryRow(ctx, `SELECT status,request_reason FROM support_escalation_candidates WHERE tenant_id=$1 AND id=$2`,
		actor.TenantID, candidate.ID).Scan(&status, &requestReason); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || requestReason != "operator requested urgent review" {
		t.Fatalf("candidate status/reason=%s/%q", status, requestReason)
	}
	var auditCount int
	if err = pool.QueryRow(ctx, `
		SELECT count(*) FROM support_escalation_events
		WHERE tenant_id=$1 AND candidate_id=$2 AND event_type='candidate_created'
		  AND actor_kind='operator' AND actor_identity_id=$3 AND reason=$4
	`, actor.TenantID, candidate.ID, actor.SubjectID, requestReason).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("operator request audit count=%d, want 1", auditCount)
	}
	var afterUpdated time.Time
	var afterPriority, afterStatus string
	var afterAssignee *string
	if err = pool.QueryRow(ctx, `SELECT updated_at,priority,status,assigned_support_identity_id FROM support_cases WHERE tenant_id=$1 AND id=$2`,
		actor.TenantID, caseID).Scan(&afterUpdated, &afterPriority, &afterStatus, &afterAssignee); err != nil {
		t.Fatal(err)
	}
	assigneeSame := (afterAssignee == nil && beforeAssignee == nil) ||
		(afterAssignee != nil && beforeAssignee != nil && *afterAssignee == *beforeAssignee)
	if !afterUpdated.Equal(beforeUpdated) || afterPriority != beforePriority || afterStatus != beforeStatus || !assigneeSame {
		t.Fatalf("request changed case state: before=%v/%s/%s/%v after=%v/%s/%s/%v",
			beforeUpdated, beforePriority, beforeStatus, beforeAssignee,
			afterUpdated, afterPriority, afterStatus, afterAssignee)
	}
	var caseEvents, outboxEvents int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM support_case_events WHERE case_id=$1`, caseID).Scan(&caseEvents); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_id=$1`, candidate.ID).Scan(&outboxEvents); err != nil {
		t.Fatal(err)
	}
	if caseEvents != 0 || outboxEvents != 0 {
		t.Fatalf("request created consequential side effects: case_events=%d outbox=%d", caseEvents, outboxEvents)
	}

	replayed, created, err := service.RequestCandidate(ctx, actor, caseID, policy.ID, 1, "operator requested urgent review", "operator-request-001")
	if err != nil || created || replayed.ID != candidate.ID {
		t.Fatalf("same-key replay did not return original candidate: %+v created=%v err=%v", replayed, created, err)
	}
	if _, _, err = service.RequestCandidate(ctx, actor, caseID, policy.ID, 1, "changed reason", "operator-request-001"); !errors.Is(err, ErrEscalationConflict) {
		t.Fatalf("same-key changed payload must conflict: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE support_escalation_candidates SET request_reason='tampered' WHERE tenant_id=$1 AND id=$2`, actor.TenantID, candidate.ID); err == nil {
		t.Fatal("candidate request reason mutation unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, `
		UPDATE support_agent_action_grants
		SET revoked_at=now(),revoked_by_identity_id=$3,revoke_reason='request authority revoked'
		WHERE tenant_id=$1 AND identity_id=$2 AND action='support:escalation:request'
	`, actor.TenantID, actor.SubjectID, requesterID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.RequestCandidate(ctx, actor, caseID, policy.ID, 1, "new request after revoke", "operator-request-002"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked request grant must deny: %v", err)
	}
}
