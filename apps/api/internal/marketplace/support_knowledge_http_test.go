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

func supportKnowledgeHTTPFixture(t *testing.T) (*Handler, string) {
	t.Helper()
	pool, store, actor, _, _ := supportEscalationPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	manager := createSupportKnowledgeManager(t, ctx, pool, actor.TenantID)
	for _, action := range []Action{ActionSupportKnowledgeWrite, ActionSupportKnowledgeRead} {
		grantSupportKnowledgeTestAction(t, ctx, store, manager, actor.SubjectID, action)
	}
	pepper := bytes.Repeat([]byte{0x61}, 32)
	token := "support-knowledge-session-" + newTestID(t)
	sessionID := "session-" + newTestID(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`, sessionID, "family-"+sessionID, actor.SubjectID, sessionDigest(token, pepper), sessionDigest("refresh-"+token, pepper)); err != nil {
		t.Fatal(err)
	}
	return &Handler{Store: store, SessionPepper: pepper, DefaultTenantID: actor.TenantID}, token
}

func callSupportKnowledgeHTTP(handler *Handler, token, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestSupportKnowledgeHTTPNoStoreStrictInputAndScope(t *testing.T) {
	handler, token := supportKnowledgeHTTPFixture(t)
	body := `{"market_code":"OM","locale":"en","category":"general","title":"Support article","body":"Approved support guidance only.","reason":"create support article"}`
	created := callSupportKnowledgeHTTP(handler, token, http.MethodPost, supportKnowledgeTenantPath+"/articles", body)
	if created.Code != http.StatusCreated || created.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("create route failed or cache headers missing: status=%d headers=%v body=%s", created.Code, created.Header(), created.Body.String())
	}
	var envelope struct {
		Article SupportKnowledgeArticle `json:"article"`
		Revision SupportKnowledgeRevision `json:"revision"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &envelope); err != nil || envelope.Article.ID == "" || envelope.Revision.Status != "draft" {
		t.Fatalf("create response missing draft provenance: %+v err=%v", envelope, err)
	}
	detail := callSupportKnowledgeHTTP(handler, token, http.MethodGet, supportKnowledgeTenantPath+"/articles/"+envelope.Article.ID, "")
	if detail.Code != http.StatusOK || detail.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(detail.Body.String(), `"status":"draft"`) {
		t.Fatalf("authorized author must read current draft without caching: status=%d headers=%v body=%s", detail.Code, detail.Header(), detail.Body.String())
	}
	revisionPath := supportKnowledgeTenantPath + "/articles/" + envelope.Article.ID + "/revisions"
	missingExpected := callSupportKnowledgeHTTP(handler, token, http.MethodPost, revisionPath,
		`{"title":"Updated refund guidance","body":"Use the approved refund workflow and record the outcome.","reason":"correct the guidance"}`)
	if missingExpected.Code != http.StatusBadRequest {
		t.Fatalf("revision update without expected version must fail: %d %s", missingExpected.Code, missingExpected.Body.String())
	}
	revision := callSupportKnowledgeHTTP(handler, token, http.MethodPost, revisionPath,
		`{"expected_current_revision_no":1,"title":"Updated refund guidance","body":"Use the approved refund workflow and record the outcome.","reason":"correct the guidance"}`)
	if revision.Code != http.StatusCreated || !strings.Contains(revision.Body.String(), `"revision_no":2`) {
		t.Fatalf("revision update with expected version must succeed: %d %s", revision.Code, revision.Body.String())
	}
	search := callSupportKnowledgeHTTP(handler, token, http.MethodGet,
		supportKnowledgeTenantPath+"/search?market_code=OM&locale=en&q=support+article", "")
	if search.Code != http.StatusOK || search.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(search.Body.String(), `"results":[]`) {
		t.Fatalf("draft must not be retrievable and response must be no-store: status=%d headers=%v body=%s", search.Code, search.Header(), search.Body.String())
	}
	unknownField := `{"market_code":"OM","locale":"en","category":"general","title":"Support article","body":"Approved support guidance only.","reason":"create support article","tenant_id":"other-tenant"}`
	rejected := callSupportKnowledgeHTTP(handler, token, http.MethodPost, supportKnowledgeTenantPath+"/articles", unknownField)
	if rejected.Code != http.StatusBadRequest || rejected.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("caller-supplied tenant scope must be rejected: status=%d body=%s", rejected.Code, rejected.Body.String())
	}
	platform := callSupportKnowledgeHTTP(handler, token, http.MethodPost, supportKnowledgePlatformPath+"/articles", body)
	if platform.Code != http.StatusForbidden || platform.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("tenant support actor must not manage platform content: status=%d body=%s", platform.Code, platform.Body.String())
	}
}

func TestSupportKnowledgeOpenAPIContractIncludesTenantAndPlatformLifecycle(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "packages", "contracts", "openapi.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err = json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("OpenAPI JSON invalid: %v", err)
	}
	paths := document["paths"].(map[string]any)
	for _, prefix := range []string{supportKnowledgeTenantPath, supportKnowledgePlatformPath} {
		for _, suffix := range []string{"/search", "/articles", "/articles/{article_id}/revisions",
			"/articles/{article_id}/submit-review", "/articles/{article_id}/review",
			"/articles/{article_id}/publish", "/articles/{article_id}/retire"} {
			if _, ok := paths[prefix+suffix]; !ok {
				t.Errorf("OpenAPI is missing %s", prefix+suffix)
			}
		}
	}
	components := document["components"].(map[string]any)
	schemas := components["schemas"].(map[string]any)
	for _, name := range []string{"SupportKnowledgeCreateRequest","SupportKnowledgeRevisionRequest",
		"SupportKnowledgeSubmitReviewRequest","SupportKnowledgeReviewRequest","SupportKnowledgePublishRequest",
		"SupportKnowledgeRetireRequest","SupportKnowledgeArticle","SupportKnowledgeRevision",
		"SupportKnowledgeSearchResult","SupportKnowledgeSearchResponse"} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("OpenAPI is missing schema %s", name)
		}
	}

	checkEnum := func(schemaName string, expected []string) {
		t.Helper()
		schema := schemas[schemaName].(map[string]any)
		properties := schema["properties"].(map[string]any)
		action := properties["action"].(map[string]any)
		values := action["enum"].([]any)
		for _, want := range expected {
			found := false
			for _, value := range values {
				if value == want { found = true; break }
			}
			if !found { t.Errorf("OpenAPI %s action enum missing %s", schemaName, want) }
		}
	}
	checkEnum("SupportAgentPermissionGrantRequest", []string{"support:knowledge:read","support:knowledge:write","support:knowledge:review","support:knowledge:publish"})
	checkEnum("OperatorPermissionGrantRequest", []string{"support:knowledge:platform:manage"})

	revisionRequest := schemas["SupportKnowledgeRevisionRequest"].(map[string]any)
	required := revisionRequest["required"].([]any)
	hasExpectedRevision := false
	for _, field := range required {
		if field == "expected_current_revision_no" { hasExpectedRevision = true; break }
	}
	if !hasExpectedRevision {
		t.Error("revision creation must require expected_current_revision_no")
	}
}
