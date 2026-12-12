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

func identityMembershipHTTPFixture(t *testing.T, managerHasGrant bool) (*Handler, string, string, string) {
	t.Helper()
	pool, store, _, supportTargetID, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	managerID := newTestIdentity(t, ctx, pool)
	targetID := newTestIdentity(t, ctx, pool)
	var tenant string
	if err := pool.QueryRow(ctx, "SELECT tenant_id FROM support_agents WHERE identity_id=$1", supportTargetID).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')", newTestID(t), managerID, tenant); err != nil {
		t.Fatal(err)
	}
	manager := Actor{SubjectID: managerID, TenantID: tenant, Role: RoleOperator}
	if managerHasGrant {
		if err := ensureTestOperatorGrants(ctx, pool, manager, ActionIdentityMembershipManage); err != nil {
			t.Fatal(err)
		}
	}
	pepper := bytes.Repeat([]byte{0x61}, 32)
	token := "identity-membership-session-" + newTestID(t)
	sessionID := "session-" + newTestID(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`, sessionID, "family-"+sessionID, managerID, sessionDigest(token, pepper), sessionDigest("refresh-"+token, pepper)); err != nil {
		t.Fatal(err)
	}
	return &Handler{Store: store, SessionPepper: pepper, DefaultTenantID: tenant}, token, targetID, managerID
}

func callIdentityMembershipHTTP(handler *Handler, token, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestIdentityMembershipHTTPGrantAndListRequireExplicitManagerGrant(t *testing.T) {
	handler, token, targetID, managerID := identityMembershipHTTPFixture(t, true)
	body, err := json.Marshal(map[string]any{
		"identity_id": targetID, "role": string(RoleCustomer), "expected_version": 0,
		"idempotency_key": "grant-customer-"+newTestID(t), "reason": "customer onboarding approved",
	})
	if err != nil {
		t.Fatal(err)
	}
	created := callIdentityMembershipHTTP(handler, token, http.MethodPost, identityMembershipsPath+"/grants", string(body))
	if created.Code != http.StatusCreated {
		t.Fatalf("grant failed: status=%d body=%s", created.Code, created.Body.String())
	}
	var envelope struct { Membership IdentityMembershipRecord `json:"membership"` }
	if err = json.Unmarshal(created.Body.Bytes(), &envelope); err != nil || envelope.Membership.IdentityID != targetID || envelope.Membership.TenantID == "" || envelope.Membership.Status != "active" {
		t.Fatalf("unexpected grant response: %#v err=%v", envelope, err)
	}
	listed := callIdentityMembershipHTTP(handler, token, http.MethodGet, identityMembershipsPath, "")
	if listed.Code != http.StatusOK || listed.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("membership list failed: status=%d headers=%v body=%s", listed.Code, listed.Header(), listed.Body.String())
	}
	if !strings.Contains(listed.Body.String(), targetID) || !strings.Contains(listed.Body.String(), managerID) {
		t.Fatalf("tenant membership list omitted expected identities: %s", listed.Body.String())
	}
}

func TestIdentityMembershipHTTPRejectsRoleOnlyOperatorAndUnknownFields(t *testing.T) {
	handler, token, targetID, _ := identityMembershipHTTPFixture(t, false)
	listed := callIdentityMembershipHTTP(handler, token, http.MethodGet, identityMembershipsPath, "")
	if listed.Code != http.StatusForbidden {
		t.Fatalf("role-only operator must be denied: status=%d body=%s", listed.Code, listed.Body.String())
	}
	body := `{"identity_id":"`+targetID+`","role":"customer","expected_version":0,"idempotency_key":"nope","reason":"test","tenant_id":"attacker-selected"}`
	created := callIdentityMembershipHTTP(handler, token, http.MethodPost, identityMembershipsPath+"/grants", body)
	if created.Code != http.StatusForbidden && created.Code != http.StatusBadRequest {
		t.Fatalf("unprivileged/unknown-field request must fail closed: status=%d body=%s", created.Code, created.Body.String())
	}
}
