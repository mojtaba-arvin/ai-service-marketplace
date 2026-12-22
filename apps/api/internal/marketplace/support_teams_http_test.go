package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"strings"
	"time"
)

func supportTeamHTTPFixture(t *testing.T)(*Handler,string,string,string){
	t.Helper()
	pool,store,actor,targetID,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);t.Cleanup(cancel)
	pepper:=bytes.Repeat([]byte{0x61},32)
	token:="support-team-session-"+newTestID(t)
	sessionID:="session-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`,sessionID,"family-"+sessionID,actor.SubjectID,sessionDigest(token,pepper),sessionDigest("refresh-"+token,pepper));err!=nil{t.Fatal(err)}
	return &Handler{Store:store,SessionPepper:pepper,DefaultTenantID:actor.TenantID},token,targetID,actor.TenantID
}

func callSupportTeamHTTP(handler *Handler,token,method,path,body string)*httptest.ResponseRecorder{
	req:=httptest.NewRequest(method,path,strings.NewReader(body))
	req.Header.Set("Authorization","Bearer "+token)
	response:=httptest.NewRecorder()
	handler.ServeHTTP(response,req)
	return response
}

func TestSupportTeamHTTPRequiresManagerAndExposesLifecycle(t *testing.T){
	handler,token,targetID,_:=supportTeamHTTPFixture(t)
	created:=callSupportTeamHTTP(handler,token,http.MethodPost,supportTeamsPath,`{"name":"Escalations","reason":"create team"}`)
	if created.Code!=http.StatusCreated{t.Fatalf("create team: %d %s",created.Code,created.Body.String())}
	var teamEnvelope struct{Team SupportTeam `json:"team"`}
	if err:=json.Unmarshal(created.Body.Bytes(),&teamEnvelope);err!=nil||teamEnvelope.Team.ID==""{t.Fatalf("invalid create response: %#v err=%v",teamEnvelope,err)}
	teamID:=teamEnvelope.Team.ID
	list:=callSupportTeamHTTP(handler,token,http.MethodGet,supportTeamsPath,"")
	if list.Code!=http.StatusOK||list.Header().Get("Cache-Control")!="private, no-store"{t.Fatalf("list teams: %d %s",list.Code,list.Body.String())}
	memberBody,_:=json.Marshal(map[string]string{"identity_id":targetID,"reason":"add support agent"})
	added:=callSupportTeamHTTP(handler,token,http.MethodPost,supportTeamsPath+"/"+teamID+"/members",string(memberBody))
	if added.Code!=http.StatusCreated{t.Fatalf("add member: %d %s",added.Code,added.Body.String())}
	members:=callSupportTeamHTTP(handler,token,http.MethodGet,supportTeamsPath+"/"+teamID+"/members","")
	if members.Code!=http.StatusOK{t.Fatalf("list members: %d %s",members.Code,members.Body.String())}
	removed:=callSupportTeamHTTP(handler,token,http.MethodPost,supportTeamsPath+"/"+teamID+"/members/"+targetID+"/remove",`{"reason":"remove support agent"}`)
	if removed.Code!=http.StatusOK{t.Fatalf("remove member: %d %s",removed.Code,removed.Body.String())}
	archived:=callSupportTeamHTTP(handler,token,http.MethodPost,supportTeamsPath+"/"+teamID+"/archive",`{"reason":"archive team"}`)
	if archived.Code!=http.StatusOK{t.Fatalf("archive team: %d %s",archived.Code,archived.Body.String())}
}

func TestSupportTeamHTTPDeniesSupportRoleWithoutTeamManagerGrant(t *testing.T){
	pool,store,_,targetID,_:=supportEscalationPostgresFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	pepper:=bytes.Repeat([]byte{0x62},32)
	token:="support-team-unprivileged-"+newTestID(t)
	sessionID:="session-"+newTestID(t)
	if _,err:=pool.Exec(ctx,`
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`,sessionID,"family-"+sessionID,targetID,sessionDigest(token,pepper),sessionDigest("refresh-"+token,pepper));err!=nil{t.Fatal(err)}
	handler:=&Handler{Store:store,SessionPepper:pepper,DefaultTenantID:""}
	var tenant string
	if err:=pool.QueryRow(ctx,`SELECT tenant_id FROM support_agents WHERE identity_id=$1`,targetID).Scan(&tenant);err!=nil{t.Fatal(err)}
	handler.DefaultTenantID=tenant
	response:=callSupportTeamHTTP(handler,token,http.MethodGet,supportTeamsPath,"")
	if response.Code!=http.StatusForbidden{t.Fatalf("support role without explicit team manager grant must be denied: %d %s",response.Code,response.Body.String())}
}
