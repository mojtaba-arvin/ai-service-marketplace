package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func growthEditorialHTTPToken(t *testing.T, f growthContentFixture, identityID string) (string, []byte) {
	t.Helper()
	ctx := context.Background()
	pepper := []byte("growth-editorial-http-session-pepper-at-least-32-bytes")
	token := "growth-editorial-access-" + newTestID(t)
	sessionID := newTestID(t)
	familyID := newTestID(t)
	_, err := f.pool.Exec(ctx, `
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '15 minutes',now()+interval '1 day')
	`, sessionID, familyID, identityID, sessionDigest(token, pepper), sessionDigest("refresh-"+token, pepper))
	if err != nil {
		t.Fatalf("insert authenticated test session: %v", err)
	}
	return token, pepper
}

func TestGrowthEditorialHTTPQueueHistoryAndAuthorIsolationPostgres(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approved := f.createApproved(t)
	ownDraft, err := f.service.CreateDraft(ctx, f.actor(f.author), f.page(), growthcontent.AIProvenance{})
	if err != nil {
		t.Fatalf("create second draft: %v", err)
	}

	authorOnly := newTestIdentity(t, ctx, f.pool)
	if _, err = f.pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
	`, newTestID(t), authorOnly, f.tenant); err != nil {
		t.Fatal(err)
	}
	grantID := "growth-http-author-" + newTestID(t)
	if _, err = f.pool.Exec(ctx, `
		INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,granted_by_identity_id,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap',NULL,'growth editorial HTTP test')
	`, grantID, authorOnly, f.tenant, string(growthcontent.ActionAuthor)); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pool.Exec(ctx, `
		INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,actor_identity_id,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap',NULL,'growth editorial HTTP test',$5::jsonb)
	`, grantID, f.tenant, authorOnly, string(growthcontent.ActionAuthor), []byte(`{"fixture":true}`)); err != nil {
		t.Fatal(err)
	}
	authorDraft, err := f.service.CreateDraft(ctx, f.actor(authorOnly), f.page(), growthcontent.AIProvenance{})
	if err != nil {
		t.Fatalf("create author-only draft: %v", err)
	}

	reviewerToken, pepper := growthEditorialHTTPToken(t, f, f.reviewer)
	authorToken, _ := growthEditorialHTTPToken(t, f, authorOnly)
	handler := &Handler{Store: f.store, SessionPepper: pepper, DefaultTenantID: f.tenant}
	request := func(token, method, path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	first := request(reviewerToken, http.MethodGet, "/v1/operator/growth-content/versions?market=OM&limit=1")
	if first.Code != http.StatusOK {
		t.Fatalf("reviewer queue status=%d body=%s", first.Code, first.Body.String())
	}
	var firstBody struct {
		Versions []map[string]any `json:"versions"`
		NextCursor string `json:"next_cursor"`
		Capabilities growthcontent.Capabilities `json:"capabilities"`
	}
	if err = json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatal(err)
	}
	if len(firstBody.Versions) != 1 || firstBody.NextCursor == "" || !firstBody.Capabilities.CanReview {
		t.Fatalf("queue did not return bounded page, cursor and grant capabilities: %#v", firstBody)
	}
	page, ok := firstBody.Versions[0]["page"].(map[string]any)
	if !ok {
		t.Fatalf("queue summary omitted page projection: %#v", firstBody.Versions[0])
	}
	if _, exists := page["body"]; exists {
		t.Fatalf("queue leaked immutable page body: %#v", page)
	}
	if _, exists := page["structured_data"]; exists {
		t.Fatalf("queue leaked structured data: %#v", page)
	}
	if _, exists := firstBody.Versions[0]["tenant_id"]; exists {
		t.Fatalf("queue leaked persistence tenant ID: %#v", firstBody.Versions[0])
	}

	secondPath := "/v1/operator/growth-content/versions?market=OM&limit=1&cursor=" + url.QueryEscape(firstBody.NextCursor)
	second := request(reviewerToken, http.MethodGet, secondPath)
	if second.Code != http.StatusOK {
		t.Fatalf("second queue page status=%d body=%s", second.Code, second.Body.String())
	}
	var secondBody struct { Versions []map[string]any `json:"versions"` }
	if err = json.Unmarshal(second.Body.Bytes(), &secondBody); err != nil {
		t.Fatal(err)
	}
	if len(secondBody.Versions) != 1 || secondBody.Versions[0]["id"] == firstBody.Versions[0]["id"] {
		t.Fatalf("keyset pagination repeated or omitted a version: first=%#v second=%#v", firstBody.Versions, secondBody.Versions)
	}

	mismatchedCursor := request(reviewerToken, http.MethodGet, "/v1/operator/growth-content/versions?market=AE&limit=1&cursor="+url.QueryEscape(firstBody.NextCursor))
	if mismatchedCursor.Code != http.StatusBadRequest {
		t.Fatalf("cursor reused with different filters must fail closed: %d %s", mismatchedCursor.Code, mismatchedCursor.Body.String())
	}
	unknownQuery := request(reviewerToken, http.MethodGet, "/v1/operator/growth-content/versions?tenant_id="+url.QueryEscape(f.tenant))
	if unknownQuery.Code != http.StatusBadRequest {
		t.Fatalf("caller-supplied tenant query must be rejected: %d %s", unknownQuery.Code, unknownQuery.Body.String())
	}
	duplicateQuery := request(reviewerToken, http.MethodGet, "/v1/operator/growth-content/versions?limit=1&limit=2")
	if duplicateQuery.Code != http.StatusBadRequest {
		t.Fatalf("duplicate query parameter must be rejected: %d %s", duplicateQuery.Code, duplicateQuery.Body.String())
	}
	emptyQuery := request(reviewerToken, http.MethodGet, "/v1/operator/growth-content/versions?limit=")
	if emptyQuery.Code != http.StatusBadRequest {
		t.Fatalf("empty query values must be rejected: %d %s", emptyQuery.Code, emptyQuery.Body.String())
	}

	events := request(reviewerToken, http.MethodGet, "/v1/operator/growth-content/versions/"+approved.ID+"/events")
	if events.Code != http.StatusOK {
		t.Fatalf("reviewer lifecycle history status=%d body=%s", events.Code, events.Body.String())
	}
	var eventBody struct { Events []growthcontent.LifecycleEvent `json:"events"` }
	if err = json.Unmarshal(events.Body.Bytes(), &eventBody); err != nil {
		t.Fatal(err)
	}
	if len(eventBody.Events) < 3 {
		t.Fatalf("lifecycle history omitted immutable transitions: %#v", eventBody.Events)
	}
	for i := 1; i < len(eventBody.Events); i++ {
		previous, current := eventBody.Events[i-1], eventBody.Events[i]
		if current.CreatedAt.Before(previous.CreatedAt) || (current.CreatedAt.Equal(previous.CreatedAt) && current.ID < previous.ID) {
			t.Fatalf("lifecycle events are not in stable chronological order: %#v", eventBody.Events)
		}
	}

	authorQueue := request(authorToken, http.MethodGet, "/v1/operator/growth-content/versions")
	if authorQueue.Code != http.StatusOK {
		t.Fatalf("author-only queue status=%d body=%s", authorQueue.Code, authorQueue.Body.String())
	}
	var authorBody struct { Versions []map[string]any `json:"versions"`; Capabilities growthcontent.Capabilities `json:"capabilities"` }
	if err = json.Unmarshal(authorQueue.Body.Bytes(), &authorBody); err != nil {
		t.Fatal(err)
	}
	if len(authorBody.Versions) != 1 || authorBody.Versions[0]["id"] != authorDraft.ID ||
		!authorBody.Capabilities.CanAuthor || authorBody.Capabilities.CanReview || authorBody.Capabilities.CanPublish {
		t.Fatalf("author-only queue leaked another author's version or capabilities: %#v", authorBody)
	}
	foreignHistory := request(authorToken, http.MethodGet, "/v1/operator/growth-content/versions/"+approved.ID+"/events")
	if foreignHistory.Code != http.StatusNotFound {
		t.Fatalf("author-only actor read another author's history: %d %s", foreignHistory.Code, foreignHistory.Body.String())
	}
	foreignDetail := request(authorToken, http.MethodGet, "/v1/operator/growth-content/versions/"+ownDraft.ID)
	if foreignDetail.Code != http.StatusNotFound {
		t.Fatalf("author-only actor read another author's detail: %d %s", foreignDetail.Code, foreignDetail.Body.String())
	}
	ownHistory := request(authorToken, http.MethodGet, "/v1/operator/growth-content/versions/"+authorDraft.ID+"/events")
	if ownHistory.Code != http.StatusOK {
		t.Fatalf("author could not read own history: %d %s", ownHistory.Code, ownHistory.Body.String())
	}
	if strings.Contains(fmt.Sprint(firstBody), f.tenant) {
		t.Fatal("queue response leaked tenant identifier")
	}
}
