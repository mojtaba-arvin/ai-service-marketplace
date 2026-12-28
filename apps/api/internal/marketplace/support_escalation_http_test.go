package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func supportEscalationHTTPFixture(t *testing.T) (*Handler, string, interface {
	Exec(context.Context, string, ...any) (any, error)
}, Actor, string, string) {
	t.Helper()
	pool, store, actor, targetID, requesterID := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	pepper := bytes.Repeat([]byte{0x71}, 32)
	token := "support-escalation-session-" + newTestID(t)
	sessionID := "session-" + newTestID(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`, sessionID, "family-"+sessionID, actor.SubjectID, sessionDigest(token, pepper), sessionDigest("refresh-"+token, pepper)); err != nil {
		t.Fatal(err)
	}
	return &Handler{Store: store, SessionPepper: pepper, DefaultTenantID: actor.TenantID}, token, pool, actor, targetID, requesterID
}

func callSupportEscalationHTTP(handler *Handler, token, method, path, body, idempotencyKey string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestSupportEscalationOperatorRequestHTTPAndOpenAPIContract(t *testing.T) {
	handler, token, rawPool, actor, targetID, requesterID := supportEscalationHTTPFixture(t)
	pool := rawPool.(*testSQLPoolAdapter)
	_ = pool
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC().Truncate(time.Microsecond)
	caseID := "http-operator-request-case-" + newTestID(t)
	if _, err := handler.Store.DB.Exec(ctx, `
		INSERT INTO support_cases(id,tenant_id,requester_identity_id,market_code,locale,category,priority,status,title,description,sla_due_at)
		VALUES($1,$2,$3,'OM','en','billing','normal','open','HTTP operator request case','fixture',$4)
	`, caseID, actor.TenantID, requesterID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	service := handler.Store.SupportEscalationServiceForStore()
	service.Now = func() time.Time { return now }
	policy, err := service.CreatePolicy(ctx, actor, EscalationPolicy{
		ID: "http-operator-request-policy-" + newTestID(t), EffectiveFrom: now.Add(-time.Hour),
		Steps: []EscalationStep{{Level: 1, OffsetFromDueSeconds: 7200, TargetSupportIdentityID: targetID, TargetPriority: "high"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"case_id": caseID, "policy_id": policy.ID, "level": 1, "reason": "operator requested urgent review",
	})
	created := callSupportEscalationHTTP(handler, token, http.MethodPost, "/v1/support/escalation/requests", string(body), "http-request-001")
	if created.Code != http.StatusCreated || created.Header().Get("Cache-Control") != "private, no-store" ||
		created.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("request create failed or response is cacheable: status=%d headers=%v body=%s", created.Code, created.Header(), created.Body.String())
	}
	var envelope struct {
		Candidate EscalationCandidate `json:"candidate"`
		Created bool `json:"created"`
	}
	if err = json.Unmarshal(created.Body.Bytes(), &envelope); err != nil || envelope.Candidate.ID == "" ||
		!envelope.Created || envelope.Candidate.RequestReason != "operator requested urgent review" ||
		envelope.Candidate.Status != "pending" {
		t.Fatalf("invalid request response: %+v err=%v body=%s", envelope, err, created.Body.String())
	}
	replay := callSupportEscalationHTTP(handler, token, http.MethodPost, "/v1/support/escalation/requests", string(body), "http-request-001")
	if replay.Code != http.StatusOK || !strings.Contains(replay.Body.String(), envelope.Candidate.ID) || !strings.Contains(replay.Body.String(), `"created":false`) {
		t.Fatalf("same-key request replay failed: %d %s", replay.Code, replay.Body.String())
	}
	changedBody, _ := json.Marshal(map[string]any{
		"case_id": caseID, "policy_id": policy.ID, "level": 1, "reason": "different reason",
	})
	changed := callSupportEscalationHTTP(handler, token, http.MethodPost, "/v1/support/escalation/requests", string(changedBody), "http-request-001")
	if changed.Code != http.StatusConflict {
		t.Fatalf("same-key changed payload must conflict: %d %s", changed.Code, changed.Body.String())
	}
	missingKey := callSupportEscalationHTTP(handler, token, http.MethodPost, "/v1/support/escalation/requests", string(body), "")
	if missingKey.Code != http.StatusBadRequest {
		t.Fatalf("missing Idempotency-Key must fail: %d %s", missingKey.Code, missingKey.Body.String())
	}
	unknownField := `{"case_id":"case","policy_id":"policy","level":1,"reason":"request","tenant_id":"other-tenant"}`
	unknown := callSupportEscalationHTTP(handler, token, http.MethodPost, "/v1/support/escalation/requests", unknownField, "http-request-002")
	if unknown.Code != http.StatusBadRequest {
		t.Fatalf("caller-supplied tenant must be rejected: %d %s", unknown.Code, unknown.Body.String())
	}
	if _, err = handler.Store.DB.Exec(ctx, `
		UPDATE support_agent_action_grants
		SET revoked_at=now(),revoked_by_identity_id=$3,revoke_reason='HTTP request grant revoked'
		WHERE tenant_id=$1 AND identity_id=$2 AND action='support:escalation:request'
	`, actor.TenantID, actor.SubjectID, requesterID); err != nil {
		t.Fatal(err)
	}
	denied := callSupportEscalationHTTP(handler, token, http.MethodPost, "/v1/support/escalation/requests", string(body), "http-request-003")
	if denied.Code != http.StatusForbidden || denied.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("revoked request grant must deny without cacheable response: %d %s", denied.Code, denied.Body.String())
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "contracts", "openapi.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("OpenAPI JSON invalid: %v", err)
	}
	paths := document["paths"].(map[string]any)
	path, ok := paths["/v1/support/escalation/requests"].(map[string]any)
	if !ok {
		t.Fatal("OpenAPI is missing operator escalation request path")
	}
	post := path["post"].(map[string]any)
	parameters := post["parameters"].([]any)
	hasIdempotencyKey := false
	for _, rawParameter := range parameters {
		parameter := rawParameter.(map[string]any)
		if parameter["name"] == "Idempotency-Key" && parameter["in"] == "header" && parameter["required"] == true {
			hasIdempotencyKey = true
		}
	}
	if !hasIdempotencyKey {
		t.Fatal("OpenAPI must require the Idempotency-Key header")
	}
	components := document["components"].(map[string]any)
	schemas := components["schemas"].(map[string]any)
	requestSchema, ok := schemas["SupportEscalationRequestCandidateRequest"].(map[string]any)
	if !ok {
		t.Fatal("OpenAPI is missing operator request schema")
	}
	required := requestSchema["required"].([]any)
	for _, field := range []string{"case_id", "policy_id", "level", "reason"} {
		found := false
		for _, value := range required {
			if value == field { found = true; break }
		}
		if !found { t.Errorf("operator request schema missing required field %s", field) }
	}
	grantSchema := schemas["SupportAgentPermissionGrantRequest"].(map[string]any)
	grantProperties := grantSchema["properties"].(map[string]any)
	actionValues := grantProperties["action"].(map[string]any)["enum"].([]any)
	hasRequestAction := false
	for _, value := range actionValues {
		if value == string(ActionSupportEscalationRequest) { hasRequestAction = true; break }
	}
	if !hasRequestAction { t.Error("OpenAPI support-agent grant action enum omits support:escalation:request") }
}
