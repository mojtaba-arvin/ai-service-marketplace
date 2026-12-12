package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

func TestSupportTeamLifecycleIsTenantScopedAuditedAndOneWay(t *testing.T) {
	pool,store,actor,targetID,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()

	team,err:=store.CreateSupportTeam(ctx,actor,"Escalations","create escalation team")
	if err!=nil{t.Fatalf("create team: %v",err)}
	if team.Version!=1||team.Status!=SupportTeamActive{t.Fatalf("unexpected initial team: %#v",team)}
	if _,err=store.CreateSupportTeam(ctx,actor," escalations ","case-insensitive duplicate");!errors.Is(err,ErrSupportTeamNameExists){
		t.Fatalf("active team names must be unique case-insensitively: %v",err)
	}
	if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,actor.SubjectID,"self add");!errors.Is(err,ErrForbidden){
		t.Fatalf("manager cannot add itself to assignment team: %v",err)
	}
	member,err:=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"add active support agent")
	if err!=nil{t.Fatalf("add member: %v",err)}
	if member.IdentityID!=targetID||member.AddedByIdentityID!=actor.SubjectID{t.Fatalf("unexpected membership: %#v",member)}
	if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"duplicate active member");!errors.Is(err,ErrSupportTeamMemberExists){
		t.Fatalf("duplicate active membership must conflict: %v",err)
	}
	if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,newTestIdentity(t,ctx,pool),"not a support agent");!errors.Is(err,ErrSupportTeamUnavailable){
		t.Fatalf("non-agent target must fail closed: %v",err)
	}

	teams,err:=store.ListSupportTeams(ctx,actor)
	if err!=nil||len(teams)!=1||teams[0].Version!=2{t.Fatalf("list teams after member add: %#v err=%v",teams,err)}
	members,err:=store.ListSupportTeamMembers(ctx,actor,team.ID)
	if err!=nil||len(members)!=1||members[0].ID!=member.ID{t.Fatalf("list membership history: %#v err=%v",members,err)}

	renamed,err:=store.RenameSupportTeam(ctx,actor,team.ID,"Priority Escalations","rename team")
	if err!=nil||renamed.Version!=3||renamed.Name!="Priority Escalations"{t.Fatalf("rename team: %#v err=%v",renamed,err)}
	removed,err:=store.RemoveSupportTeamMember(ctx,actor,team.ID,targetID,"remove member")
	if err!=nil||removed.RemovedAt==nil||removed.RemovedByIdentityID==nil||*removed.RemovedByIdentityID!=actor.SubjectID{
		t.Fatalf("remove membership: %#v err=%v",removed,err)
	}
	if _,err=store.RemoveSupportTeamMember(ctx,actor,team.ID,targetID,"repeat removal");!errors.Is(err,ErrSupportTeamMemberNotFound){
		t.Fatalf("repeat removal must be not found: %v",err)
	}
	readded,err:=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"re-add after historical removal")
	if err!=nil||readded.ID==member.ID{t.Fatalf("re-add must create a new history row: %#v err=%v",readded,err)}
	archived,err:=store.ArchiveSupportTeam(ctx,actor,team.ID,"retire escalation team")
	if err!=nil||archived.Status!=SupportTeamArchived||archived.Version!=6||archived.ArchivedAt==nil{
		t.Fatalf("archive team: %#v err=%v",archived,err)
	}
	if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"cannot add to archived team");!errors.Is(err,ErrSupportTeamUnavailable){
		t.Fatalf("archived team must reject new membership: %v",err)
	}
	history,err:=store.ListSupportTeamMembers(ctx,actor,team.ID)
	if err!=nil||len(history)!=2{
		t.Fatalf("membership history must be retained: %#v err=%v",history,err)
	}
	removedCount,activeCount:=0,0
	for _,entry:=range history{if entry.RemovedAt==nil{activeCount++}else{removedCount++}}
	if removedCount!=1||activeCount!=1{t.Fatalf("expected one removed and one active historical membership: %#v",history)}
	var events int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_team_events WHERE tenant_id=$1 AND team_id=$2`,actor.TenantID,team.ID).Scan(&events);err!=nil||events!=6{
		t.Fatalf("expected 6 append-only lifecycle events, count=%d err=%v",events,err)
	}
	var membershipDeletes int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_team_memberships WHERE team_id=$1`,team.ID).Scan(&membershipDeletes);err!=nil||membershipDeletes!=2{
		t.Fatalf("membership history was not retained: count=%d err=%v",membershipDeletes,err)
	}
}

func createTeamEscalationCandidate(t *testing.T,ctx context.Context,pool *pgxpool.Pool,store *Store,actor Actor,teamID string)(SupportEscalationService,EscalationCandidate,string,time.Time){
	t.Helper()
	now:=time.Now().UTC().Truncate(time.Microsecond)
	due:=now.Add(time.Hour)
	caseID:="team-case-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','Team escalation case','fixture',$4)
	`,caseID,actor.TenantID,newTestIdentity(t,ctx,pool),due);err!=nil{t.Fatal(err)}
	service:=store.SupportEscalationServiceForStore()
	service.Now=func()time.Time{return now}
	_,err:=service.CreatePolicy(ctx,actor,EscalationPolicy{
		ID:"team-policy-"+newTestID(t),EffectiveFrom:now.Add(-time.Hour),
		Steps:[]EscalationStep{{Level:1,OffsetFromDueSeconds:7200,TargetTeamID:teamID,TargetPriority:"high"}},
	})
	if err!=nil{t.Fatalf("create team policy: %v",err)}
	created,err:=service.GenerateCandidates(ctx,10)
	if err!=nil||created!=1{t.Fatalf("generate team candidate: created=%d err=%v",created,err)}
	candidates,err:=service.ListQueue(ctx,actor,EscalationQueueFilter{Status:"pending"},10)
	if err!=nil||len(candidates)!=1{t.Fatalf("list team candidate: count=%d err=%v",len(candidates),err)}
	return service,candidates[0],caseID,now
}

func TestTeamEscalationResolvesCurrentMembershipAtApprovalAndPersistsSnapshot(t *testing.T) {
	pool,store,actor,targetID,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	team,err:=store.CreateSupportTeam(ctx,actor,"Tier Two","create team")
	if err!=nil{t.Fatal(err)}
	first,err:=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"add first agent")
	if err!=nil{t.Fatal(err)}
	service,candidate,caseID,_:=createTeamEscalationCandidate(t,ctx,pool,store,actor,team.ID)

	secondID:=newTestIdentity(t,ctx,pool)
	if _,err=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)`,actor.TenantID,secondID);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'support')`,newTestID(t),secondID,actor.TenantID);err!=nil{t.Fatal(err)}
	second,err:=store.AddSupportTeamMember(ctx,actor,team.ID,secondID,"add member after candidate creation")
	if err!=nil{t.Fatal(err)}
	approved,err:=service.Approve(ctx,actor,candidate.ID,"approve current team resolution",false,"")
	if err!=nil{t.Fatalf("approve team candidate: %v",err)}
	if approved.Status!="approved"||approved.ResolvedSupportIdentityID==""||approved.ResolvedTeamVersion!=3{
		t.Fatalf("team resolution not persisted: %#v",approved)
	}
	var snapshot struct{
		TeamID string `json:"team_id"`
		TenantID string `json:"tenant_id"`
		TeamVersion int64 `json:"team_version"`
		Members []ResolvedSupportTeamMember `json:"members"`
		SelectedIdentityID string `json:"selected_identity_id"`
		SelectedMembershipID string `json:"selected_membership_id"`
		SelectionAlgorithm string `json:"selection_algorithm"`
	}
	if err=json.Unmarshal(approved.TeamResolutionSnapshot,&snapshot);err!=nil{t.Fatal(err)}
	if snapshot.TeamID!=team.ID||snapshot.TenantID!=actor.TenantID||snapshot.TeamVersion!=3||len(snapshot.Members)!=2||snapshot.SelectionAlgorithm!="sha256-case-id-modulo-sorted-members-v1"{
		t.Fatalf("invalid approval snapshot: %#v",snapshot)
	}
	if snapshot.SelectedIdentityID!=approved.ResolvedSupportIdentityID||snapshot.SelectedMembershipID==""{
		t.Fatalf("selected member provenance mismatch: %#v",snapshot)
	}
	expected,err:=selectSupportTeamMember(caseID,snapshot.Members)
	if err!=nil||expected.IdentityID!=approved.ResolvedSupportIdentityID{
		t.Fatalf("assignment was not deterministic: selected=%#v err=%v",expected,err)
	}
	ids:=map[string]bool{}
	for _,m:=range snapshot.Members{ids[m.IdentityID]=true}
	if !ids[targetID]||!ids[secondID]||snapshot.Members[0].MembershipID!=first.ID&&snapshot.Members[1].MembershipID!=first.ID||
		snapshot.Members[0].MembershipID!=second.ID&&snapshot.Members[1].MembershipID!=second.ID{
		t.Fatalf("approval snapshot did not capture current membership set: %#v",snapshot.Members)
	}
	var assigned string
	if err=pool.QueryRow(ctx,`SELECT assigned_support_identity_id FROM support_cases WHERE id=$1`,caseID).Scan(&assigned);err!=nil||assigned!=approved.ResolvedSupportIdentityID{
		t.Fatalf("case assigned to wrong team member: assigned=%q resolved=%q err=%v",assigned,approved.ResolvedSupportIdentityID,err)
	}
	var storedVersion int64
	var storedSnapshot []byte
	if err=pool.QueryRow(ctx,`SELECT resolved_team_version,team_resolution_snapshot FROM support_escalation_candidates WHERE id=$1`,candidate.ID).Scan(&storedVersion,&storedSnapshot);err!=nil||storedVersion!=3{
		t.Fatalf("candidate audit snapshot mismatch: version=%d err=%v",storedVersion,err)
	}
	var storedResolution struct{TeamID string `json:"team_id"`;TeamVersion int64 `json:"team_version"`;SelectedIdentityID string `json:"selected_identity_id"`}
	if err=json.Unmarshal(storedSnapshot,&storedResolution);err!=nil||storedResolution.TeamID!=team.ID||storedResolution.TeamVersion!=3||storedResolution.SelectedIdentityID!=approved.ResolvedSupportIdentityID{
		t.Fatalf("stored team resolution differs from approval: %#v err=%v",storedResolution,err)
	}
}

func TestTeamEscalationFailsClosedWhenTeamIsEmptyInactiveOrArchivedAtApproval(t *testing.T) {
	for _,state:=range []string{"empty","inactive","archived"}{
		t.Run(state,func(t *testing.T){
			pool,store,actor,targetID,_:=supportEscalationPostgresFixture(t)
			ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
			team,err:=store.CreateSupportTeam(ctx,actor,"Tier Two","create team")
			if err!=nil{t.Fatal(err)}
			if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"add first agent");err!=nil{t.Fatal(err)}
			service,candidate,caseID,_:=createTeamEscalationCandidate(t,ctx,pool,store,actor,team.ID)
			switch state{
			case "inactive":
				if _,err=pool.Exec(ctx,`UPDATE support_agents SET active=false WHERE tenant_id=$1 AND identity_id=$2`,actor.TenantID,targetID);err!=nil{t.Fatal(err)}
			case "empty":
				if _,err=store.RemoveSupportTeamMember(ctx,actor,team.ID,targetID,"remove only member before approval");err!=nil{t.Fatal(err)}
			case "archived":
				if _,err=store.ArchiveSupportTeam(ctx,actor,team.ID,"archive before approval");err!=nil{t.Fatal(err)}
			}
			if _,err=service.Approve(ctx,actor,candidate.ID,"approval should fail closed",false,"");!errors.Is(err,ErrEscalationConflict){
				t.Fatalf("%s team target must conflict, got %v",state,err)
			}
			var status string
			if err=pool.QueryRow(ctx,`SELECT status FROM support_escalation_candidates WHERE id=$1`,candidate.ID).Scan(&status);err!=nil||status!="stale"{
				t.Fatalf("candidate must be marked stale: status=%q err=%v",status,err)
			}
			var assigned *string
			if err=pool.QueryRow(ctx,`SELECT assigned_support_identity_id FROM support_cases WHERE id=$1`,caseID).Scan(&assigned);err!=nil||assigned!=nil{
				t.Fatalf("stale team approval must not assign case: assigned=%v err=%v",assigned,err)
			}
		})
	}
}


func TestTeamMembershipRemovalSerializesWithApproval(t *testing.T) {
	pool,store,actor,targetID,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	team,err:=store.CreateSupportTeam(ctx,actor,"Tier Two","create team")
	if err!=nil{t.Fatal(err)}
	member,err:=store.AddSupportTeamMember(ctx,actor,team.ID,targetID,"add support agent")
	if err!=nil{t.Fatal(err)}
	service,candidate,caseID,_:=createTeamEscalationCandidate(t,ctx,pool,store,actor,team.ID)

	tx,err:=pool.Begin(ctx)
	if err!=nil{t.Fatal(err)}
	defer tx.Rollback(ctx)
	var lockedTeam string
	if err=tx.QueryRow(ctx,`SELECT id FROM support_teams WHERE tenant_id=$1 AND id=$2 FOR UPDATE`,actor.TenantID,team.ID).Scan(&lockedTeam);err!=nil{t.Fatal(err)}

	started:=make(chan struct{})
	done:=make(chan error,1)
	go func(){
		close(started)
		_,approveErr:=service.Approve(ctx,actor,candidate.ID,"approval races with member removal",false,"")
		done<-approveErr
	}()
	<-started
	select{
	case approveErr:=<-done:
		t.Fatalf("approval should wait for the team row lock, returned early: %v",approveErr)
	case <-time.After(100*time.Millisecond):
	}

	if _,err=tx.Exec(ctx,`UPDATE support_team_memberships SET removed_at=now(),removed_by_identity_id=$2,remove_reason='removed before approval lock released' WHERE id=$1`,member.ID,actor.SubjectID);err!=nil{t.Fatal(err)}
	var version int64
	if err=tx.QueryRow(ctx,`UPDATE support_teams SET version=version+1,updated_at=now(),updated_by_identity_id=$3 WHERE tenant_id=$1 AND id=$2 RETURNING version`,actor.TenantID,team.ID,actor.SubjectID).Scan(&version);err!=nil{t.Fatal(err)}
	if err=appendSupportTeamEvent(ctx,tx,actor.TenantID,team.ID,actor.SubjectID,targetID,member.ID,"member_removed","remove member while approval is waiting",map[string]any{"membership_id":member.ID,"identity_id":targetID},map[string]any{"membership_id":member.ID,"identity_id":targetID,"team_version":version});err!=nil{t.Fatal(err)}
	if err=tx.Commit(ctx);err!=nil{t.Fatal(err)}

	select{
	case approveErr:=<-done:
		if !errors.Is(approveErr,ErrEscalationConflict){t.Fatalf("approval must observe the committed removal and fail closed, got %v",approveErr)}
	case <-time.After(5*time.Second):
		t.Fatal("approval did not resume after membership transaction committed")
	}
	var status string
	if err=pool.QueryRow(ctx,`SELECT status FROM support_escalation_candidates WHERE id=$1`,candidate.ID).Scan(&status);err!=nil||status!="stale"{t.Fatalf("candidate status=%q err=%v",status,err)}
	var assigned *string
	if err=pool.QueryRow(ctx,`SELECT assigned_support_identity_id FROM support_cases WHERE id=$1`,caseID).Scan(&assigned);err!=nil||assigned!=nil{t.Fatalf("approval raced through removed membership: assigned=%v err=%v",assigned,err)}
}


func TestSupportTeamRegistryIsTenantScoped(t *testing.T) {
	pool,store,actor,targetID,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	otherTenant:="support-tenant-other-"+newTestID(t)
	otherIdentity:=newTestIdentity(t,ctx,pool)
	if _,err:=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)`,otherTenant,otherIdentity);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'support')`,newTestID(t),otherIdentity,otherTenant);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO support_agent_action_grants(id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason) VALUES($1,$2,$3,'support:team:manage',$3,'isolated tenant test manager')`,newTestID(t),otherTenant,otherIdentity);err!=nil{t.Fatal(err)}
	otherActor:=Actor{TenantID:otherTenant,SubjectID:otherIdentity,Role:RoleSupport}
	team,err:=store.CreateSupportTeam(ctx,actor,"Shared Name","tenant one team")
	if err!=nil{t.Fatal(err)}
	otherTeam,err:=store.CreateSupportTeam(ctx,otherActor,"Shared Name","tenant two team")
	if err!=nil{t.Fatal(err)}
	teamsOne,err:=store.ListSupportTeams(ctx,actor)
	if err!=nil||len(teamsOne)!=1||teamsOne[0].ID!=team.ID{t.Fatalf("tenant one saw another tenant's team: %#v err=%v",teamsOne,err)}
	teamsTwo,err:=store.ListSupportTeams(ctx,otherActor)
	if err!=nil||len(teamsTwo)!=1||teamsTwo[0].ID!=otherTeam.ID{t.Fatalf("tenant two saw another tenant's team: %#v err=%v",teamsTwo,err)}
	if _,err=store.ListSupportTeamMembers(ctx,actor,otherTeam.ID);!errors.Is(err,ErrSupportTeamNotFound){
		t.Fatalf("cross-tenant membership history must be hidden: %v",err)
	}
	if _,err=store.RenameSupportTeam(ctx,actor,otherTeam.ID,"Hijacked","cross-tenant rename");!errors.Is(err,ErrSupportTeamNotFound){
		t.Fatalf("cross-tenant team mutation must be hidden: %v",err)
	}
	if _,err=store.AddSupportTeamMember(ctx,actor,team.ID,otherIdentity,"cross-tenant member");!errors.Is(err,ErrSupportTeamUnavailable){
		t.Fatalf("cross-tenant support agent must not be added: %v",err)
	}
	if _,err=store.AddSupportTeamMember(ctx,otherActor,otherTeam.ID,targetID,"cross-tenant member");!errors.Is(err,ErrSupportTeamUnavailable){
		t.Fatalf("tenant two must not add tenant one's support agent: %v",err)
	}
}

func TestTeamEscalationRejectsCrossTenantTeamAtApproval(t *testing.T) {
	pool,store,actor,_,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	otherTenant:="support-tenant-other-"+newTestID(t)
	otherIdentity:=newTestIdentity(t,ctx,pool)
	if _,err:=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,true)`,otherTenant,otherIdentity);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'support')`,newTestID(t),otherIdentity,otherTenant);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO support_agent_action_grants(id,tenant_id,identity_id,action,granted_by_identity_id,grant_reason) VALUES($1,$2,$3,'support:team:manage',$3,'isolated tenant test manager')`,newTestID(t),otherTenant,otherIdentity);err!=nil{t.Fatal(err)}
	otherActor:=Actor{TenantID:otherTenant,SubjectID:otherIdentity,Role:RoleSupport}
	otherTeam,err:=store.CreateSupportTeam(ctx,otherActor,"Foreign Team","foreign tenant team")
	if err!=nil{t.Fatal(err)}
	service,candidate,caseID,_:=createTeamEscalationCandidate(t,ctx,pool,store,actor,otherTeam.ID)
	if _,err=service.Approve(ctx,actor,candidate.ID,"cross-tenant team target",false,"");!errors.Is(err,ErrEscalationConflict){
		t.Fatalf("cross-tenant team target must fail closed: %v",err)
	}
	var status string
	if err=pool.QueryRow(ctx,`SELECT status FROM support_escalation_candidates WHERE id=$1`,candidate.ID).Scan(&status);err!=nil||status!="stale"{
		t.Fatalf("cross-tenant candidate status=%q err=%v",status,err)
	}
	var assigned *string
	if err=pool.QueryRow(ctx,`SELECT assigned_support_identity_id FROM support_cases WHERE id=$1`,caseID).Scan(&assigned);err!=nil||assigned!=nil{
		t.Fatalf("cross-tenant team target assigned an agent: %v err=%v",assigned,err)
	}
}
