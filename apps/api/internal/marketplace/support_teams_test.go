package marketplace

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestResolveSupportTeamMembersUsesCurrentActiveSameTenantMembers(t *testing.T) {
	removed := time.Date(2026,1,1,0,0,0,0,time.UTC)
	team := SupportTeam{ID:"team-1",TenantID:"tenant-a",Name:"Escalations",Status:SupportTeamActive,Version:3}
	memberships := []SupportTeamMembership{
		{ID:"m-z",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-z"},
		{ID:"m-a",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-a"},
		{ID:"m-removed",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-removed",RemovedAt:&removed},
		{ID:"m-other-team",TeamID:"team-2",TenantID:"tenant-a",IdentityID:"identity-other"},
	}
	agents := map[string]SupportTeamAgent{
		"identity-z":{IdentityID:"identity-z",TenantID:"tenant-a",Active:true},
		"identity-a":{IdentityID:"identity-a",TenantID:"tenant-a",Active:true},
		"identity-inactive":{IdentityID:"identity-inactive",TenantID:"tenant-a",Active:false},
		"identity-removed":{IdentityID:"identity-removed",TenantID:"tenant-a",Active:true},
		"identity-other":{IdentityID:"identity-other",TenantID:"tenant-a",Active:true},
	}
	resolution,err:=ResolveSupportTeamMembers(team,"tenant-a",memberships,agents)
	if err!=nil { t.Fatal(err) }
	want:=[]ResolvedSupportTeamMember{
		{MembershipID:"m-a",IdentityID:"identity-a",TenantID:"tenant-a"},
		{MembershipID:"m-z",IdentityID:"identity-z",TenantID:"tenant-a"},
	}
	if resolution.TeamID!="team-1" || resolution.TenantID!="tenant-a" || resolution.TeamVersion!=3 || !reflect.DeepEqual(resolution.Members,want) {
		t.Fatalf("unexpected deterministic resolution: %#v",resolution)
	}
}

func TestResolveSupportTeamMembersFailsClosedForArchivedEmptyOrCrossTenantState(t *testing.T) {
	active:=SupportTeam{ID:"team-1",TenantID:"tenant-a",Name:"Escalations",Status:SupportTeamActive,Version:1}
	if _,err:=ResolveSupportTeamMembers(SupportTeam{ID:"team-1",TenantID:"tenant-a",Name:"Escalations",Status:SupportTeamArchived,Version:2},"tenant-a",nil,nil);!errors.Is(err,ErrSupportTeamUnavailable) {
		t.Fatalf("archived team must be unavailable: %v",err)
	}
	if _,err:=ResolveSupportTeamMembers(active,"tenant-a",nil,nil);!errors.Is(err,ErrSupportTeamEmpty) {
		t.Fatalf("empty team must fail closed: %v",err)
	}
	crossTenant:=[]SupportTeamMembership{{ID:"m-cross",TeamID:"team-1",TenantID:"tenant-b",IdentityID:"identity-b"}}
	if _,err:=ResolveSupportTeamMembers(active,"tenant-a",crossTenant,map[string]SupportTeamAgent{"identity-b":{IdentityID:"identity-b",TenantID:"tenant-b",Active:true}});!errors.Is(err,ErrSupportTeamAmbiguous) {
		t.Fatalf("cross-tenant membership must fail closed: %v",err)
	}
	if _,err:=ResolveSupportTeamMembers(active,"tenant-b",nil,nil);!errors.Is(err,ErrSupportTeamUnavailable) {
		t.Fatalf("cross-tenant team must fail closed: %v",err)
	}
}


func TestResolveSupportTeamMembersFailsClosedForInactiveOrMissingAgent(t *testing.T) {
	team:=SupportTeam{ID:"team-1",TenantID:"tenant-a",Name:"Escalations",Status:SupportTeamActive,Version:1}
	members:=[]SupportTeamMembership{{ID:"m-1",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-a"}}
	if _,err:=ResolveSupportTeamMembers(team,"tenant-a",members,map[string]SupportTeamAgent{"identity-a":{IdentityID:"identity-a",TenantID:"tenant-a",Active:false}});!errors.Is(err,ErrSupportTeamUnavailable) {
		t.Fatalf("inactive agent must fail closed: %v",err)
	}
	if _,err:=ResolveSupportTeamMembers(team,"tenant-a",members,nil);!errors.Is(err,ErrSupportTeamUnavailable) {
		t.Fatalf("missing agent record must fail closed: %v",err)
	}
}

func TestResolveSupportTeamMembersRejectsAmbiguousIdentityOrAgentTenant(t *testing.T) {
	team:=SupportTeam{ID:"team-1",TenantID:"tenant-a",Name:"Escalations",Status:SupportTeamActive,Version:1}
	memberships:=[]SupportTeamMembership{
		{ID:"m-1",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-a"},
		{ID:"m-2",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-a"},
	}
	agents:=map[string]SupportTeamAgent{"identity-a":{IdentityID:"identity-a",TenantID:"tenant-a",Active:true}}
	if _,err:=ResolveSupportTeamMembers(team,"tenant-a",memberships,agents);!errors.Is(err,ErrSupportTeamAmbiguous) {
		t.Fatalf("duplicate active membership must be ambiguous: %v",err)
	}
	one:=[]SupportTeamMembership{{ID:"m-1",TeamID:"team-1",TenantID:"tenant-a",IdentityID:"identity-a"}}
	agents["identity-a"]=SupportTeamAgent{IdentityID:"identity-a",TenantID:"tenant-b",Active:true}
	if _,err:=ResolveSupportTeamMembers(team,"tenant-a",one,agents);!errors.Is(err,ErrSupportTeamAmbiguous) {
		t.Fatalf("agent tenant mismatch must fail closed: %v",err)
	}
}

func TestResolveSupportTeamMembersRejectsInvalidTeamContract(t *testing.T) {
	team:=SupportTeam{ID:"team-1",TenantID:"tenant-a",Name:"Escalations",Status:SupportTeamActive,Version:1}
	team.Version=0
	if _,err:=ResolveSupportTeamMembers(team,"tenant-a",nil,nil);!errors.Is(err,ErrSupportTeamInvalid) {
		t.Fatalf("unversioned team must be invalid: %v",err)
	}
}
