package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func supportPermissionHTTPFixture(t *testing.T, managerHasGrant bool) (*Handler, string, string, string) {
	t.Helper()
	pool, store, _, targetID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	var tenant string
	if err := pool.QueryRow(ctx,`SELECT tenant_id FROM support_agents WHERE identity_id=$1`,targetID).Scan(&tenant); err != nil { t.Fatal(err) }
	managerID := newTestIdentity(t,ctx,pool)
	manager := Actor{SubjectID:managerID,TenantID:tenant,Role:RoleOperator}
	if managerHasGrant {
		if err := ensureTestOperatorGrants(ctx,pool,manager,ActionOperatorPermissionsManage); err != nil { t.Fatal(err) }
	} else {
		if _,err := pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')`,newTestID(t),managerID,tenant);err!=nil { t.Fatal(err) }
	}
	pepper := bytes.Repeat([]byte{0x51},32)
	token := "support-permissions-session-"+newTestID(t)
	sessionID := "session-"+newTestID(t)
	if _,err := pool.Exec(ctx,`
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`,sessionID,"family-"+sessionID,managerID,sessionDigest(token,pepper),sessionDigest("refresh-"+token,pepper));err!=nil { t.Fatal(err) }
	handler := &Handler{Store:store,SessionPepper:pepper,DefaultTenantID:tenant}
	return handler,token,targetID,managerID
}

func callSupportAgentPermissions(handler *Handler, token, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method,path,strings.NewReader(body))
	request.Header.Set("Authorization","Bearer "+token)
	response := httptest.NewRecorder()
	handler.serveSupportAgentPermissions(response,request)
	return response
}

func TestSupportAgentPermissionsHTTPGrantListAndRevoke(t *testing.T) {
	handler,token,targetID,managerID := supportPermissionHTTPFixture(t,true)
	list := callSupportAgentPermissions(handler,token,http.MethodGet,supportAgentPermissionsPath,"")
	if list.Code!=http.StatusOK || list.Header().Get("Cache-Control")!="private, no-store" {
		t.Fatalf("authorized list failed: status=%d headers=%v body=%s",list.Code,list.Header(),list.Body.String())
	}
	grantBody,_ := json.Marshal(map[string]string{"identity_id":targetID,"action":string(ActionSupportTeamManage),"reason":"authorize support team administration"})
	grantResponse := callSupportAgentPermissions(handler,token,http.MethodPost,supportAgentPermissionsPath+"/grants",string(grantBody))
	if grantResponse.Code!=http.StatusCreated { t.Fatalf("grant failed: status=%d body=%s",grantResponse.Code,grantResponse.Body.String()) }
	var grantEnvelope struct { Grant SupportAgentActionGrant `json:"grant"` }
	if err:=json.Unmarshal(grantResponse.Body.Bytes(),&grantEnvelope);err!=nil || grantEnvelope.Grant.ID=="" || grantEnvelope.Grant.GrantedByIdentityID!=managerID || grantEnvelope.Grant.Action!=ActionSupportTeamManage {
		t.Fatalf("invalid grant response: %#v err=%v",grantEnvelope,err)
	}
	duplicate := callSupportAgentPermissions(handler,token,http.MethodPost,supportAgentPermissionsPath+"/grants",string(grantBody))
	if duplicate.Code!=http.StatusConflict { t.Fatalf("duplicate grant must conflict: %d %s",duplicate.Code,duplicate.Body.String()) }
	revokeBody := `{"reason":"remove support team administration"}`
	revokePath := supportAgentPermissionsPath+"/grants/"+grantEnvelope.Grant.ID+"/revoke"
	revokeResponse := callSupportAgentPermissions(handler,token,http.MethodPost,revokePath,revokeBody)
	if revokeResponse.Code!=http.StatusOK { t.Fatalf("revoke failed: %d %s",revokeResponse.Code,revokeResponse.Body.String()) }
	var revoked struct { Grant SupportAgentActionGrant `json:"grant"` }
	if err:=json.Unmarshal(revokeResponse.Body.Bytes(),&revoked);err!=nil || revoked.Grant.RevokedAt==nil {
		t.Fatalf("revocation evidence missing: %#v err=%v",revoked,err)
	}

	requestGrantBody, _ := json.Marshal(map[string]string{
		"identity_id": targetID,
		"action": string(ActionSupportEscalationRequest),
		"reason": "allow explicit operator-raised escalation requests",
	})
	requestGrant := callSupportAgentPermissions(handler, token, http.MethodPost, supportAgentPermissionsPath+"/grants", string(requestGrantBody))
	if requestGrant.Code != http.StatusCreated || !strings.Contains(requestGrant.Body.String(), string(ActionSupportEscalationRequest)) {
		t.Fatalf("dedicated escalation-request grant was not provisioned: %d %s", requestGrant.Code, requestGrant.Body.String())
	}
}

func TestSupportAgentPermissionsHTTPRequiresExplicitManagerAuthority(t *testing.T) {
	handler,token,targetID,_ := supportPermissionHTTPFixture(t,false)
	response := callSupportAgentPermissions(handler,token,http.MethodGet,supportAgentPermissionsPath,"")
	if response.Code!=http.StatusForbidden { t.Fatalf("role-only operator must be denied: %d %s",response.Code,response.Body.String()) }
	body,_ := json.Marshal(map[string]string{"identity_id":targetID,"action":string(ActionSupportCaseRead),"reason":"role-only attempt"})
	grant := callSupportAgentPermissions(handler,token,http.MethodPost,supportAgentPermissionsPath+"/grants",string(body))
	if grant.Code!=http.StatusForbidden { t.Fatalf("role-only grant must be denied: %d %s",grant.Code,grant.Body.String()) }
}
