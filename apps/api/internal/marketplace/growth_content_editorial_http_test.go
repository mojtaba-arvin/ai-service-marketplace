package marketplace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthcontent"
)

func TestGrowthEditorialHTTPQueueDetailAndHistoryAreScopedAndBounded(t *testing.T) {
	f := newGrowthContentFixture(t)
	ctx := context.Background()
	approvedEnglish := f.createApproved(t)

	if _, err := f.pool.Exec(ctx, "INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','ar',false)"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO category_translations(market_code,category_id,locale,display_name,description)
		VALUES('OM','growth-ac-repair','ar','إصلاح المكيفات','خدمات إصلاح وصيانة المكيفات')
	`); err != nil {
		t.Fatal(err)
	}
	authorOnly := newTestIdentity(t, ctx, f.pool)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
	`, newTestID(t), authorOnly, f.tenant); err != nil {
		t.Fatal(err)
	}
	grantID := "growth-editorial-http-author-" + newTestID(t)
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,granted_by_identity_id,grant_reason)
		VALUES($1,$2,$3,$4,'system_bootstrap',NULL,'editorial HTTP integration test')
	`, grantID, authorOnly, f.tenant, string(growthcontent.ActionAuthor)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,actor_identity_id,reason,after_state)
		VALUES($1,$2,$3,$4,'granted','system_bootstrap',NULL,'editorial HTTP integration test',$5::jsonb)
	`, grantID, f.tenant, authorOnly, string(growthcontent.ActionAuthor), []byte(`{"fixture":true}`)); err != nil {
		t.Fatal(err)
	}
	arabicPage := f.page()
	arabicPage.Key.Locale = "ar"
	arabicPage.Title = "إصلاح المكيفات في مسقط"
	arabicPage.Description = "خدمات إصلاح محلية موثوقة للمنازل والشركات في مسقط."
	arabicDraft, err := f.service.CreateDraft(ctx, f.actor(authorOnly), arabicPage, growthcontent.AIProvenance{})
	if err != nil {
		t.Fatalf("create author-only draft: %v", err)
	}

	var phone string
	if err = f.pool.QueryRow(ctx, "SELECT phone_e164 FROM phone_identities WHERE id=$1", authorOnly).Scan(&phone); err != nil {
		t.Fatal(err)
	}
	pepper := []byte("growth-editorial-http-session-pepper-32-bytes")
	tokens, err := f.store.IssueSession(ctx, VerifiedIdentity{phone: phone}, pepper, 15*time.Minute, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	handler := &Handler{Store: f.store, SessionPepper: pepper, DefaultTenantID: f.tenant}

	call := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, nil)
		request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
		response := httptest.NewRecorder()
		if !handler.serveGrowthContent(response, request) {
			t.Fatalf("Growth handler did not claim %s %s", method, path)
		}
		return response
	}

	list := call(http.MethodGet, "/v1/operator/growth-content/versions?market=OM&locale=ar&limit=1")
	if list.Code != http.StatusOK {
		t.Fatalf("queue status=%d body=%s", list.Code, list.Body.String())
	}
	if list.Header().Get("Cache-Control") != "no-store" || list.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("operator queue response headers are unsafe: %#v", list.Header())
	}
	var queue struct {
		Versions []struct {
			ID string `json:"id"`
			Page map[string]any `json:"page"`
		} `json:"versions"`
		Capabilities growthcontent.Capabilities `json:"capabilities"`
	}
	if err = json.Unmarshal(list.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	if len(queue.Versions) != 1 || queue.Versions[0].ID != arabicDraft.ID ||
		!queue.Capabilities.CanAuthor || queue.Capabilities.CanReview || queue.Capabilities.CanPublish {
		t.Fatalf("author-only queue leaked versions or grants: %#v", queue)
	}
	if _, ok := queue.Versions[0].Page["body"]; ok {
		t.Fatal("queue summary must not include full page body")
	}
	if _, ok := queue.Versions[0].Page["structured_data"]; ok {
		t.Fatal("queue summary must not include structured data")
	}
	if strings.Contains(list.Body.String(), "tenant_id") {
		t.Fatal("queue response exposed persistence tenant identifiers")
	}

	detail := call(http.MethodGet, "/v1/operator/growth-content/versions/"+arabicDraft.ID)
	if detail.Code != http.StatusOK {
		t.Fatalf("own version detail status=%d body=%s", detail.Code, detail.Body.String())
	}
	var detailResponse struct {
		Version struct {
			Page struct {
				Body string `json:"body"`
			} `json:"page"`
		} `json:"version"`
	}
	if err = json.Unmarshal(detail.Body.Bytes(), &detailResponse); err != nil {
		t.Fatal(err)
	}
	if detailResponse.Version.Page.Body != arabicPage.Body {
		t.Fatal("own version detail did not return the immutable page body")
	}
	if strings.Contains(detail.Body.String(), "tenant_id") {
		t.Fatal("version detail exposed persistence tenant identifiers")
	}
	events := call(http.MethodGet, "/v1/operator/growth-content/versions/"+arabicDraft.ID+"/events")
	if events.Code != http.StatusOK || !strings.Contains(events.Body.String(), "created") {
		t.Fatalf("own lifecycle history missing: status=%d body=%s", events.Code, events.Body.String())
	}

	foreignDetail := call(http.MethodGet, "/v1/operator/growth-content/versions/"+approvedEnglish.ID)
	if foreignDetail.Code != http.StatusNotFound {
		t.Fatalf("author-only actor could inspect another author's version: %d %s", foreignDetail.Code, foreignDetail.Body.String())
	}
	foreignEvents := call(http.MethodGet, "/v1/operator/growth-content/versions/"+approvedEnglish.ID+"/events")
	if foreignEvents.Code != http.StatusNotFound {
		t.Fatalf("author-only actor could inspect another author's history: %d %s", foreignEvents.Code, foreignEvents.Body.String())
	}

	for _, path := range []string{
		"/v1/operator/growth-content/versions?tenant_id=another-tenant",
		"/v1/operator/growth-content/versions?limit=51",
		"/v1/operator/growth-content/versions?market=",
		"/v1/operator/growth-content/versions?market=OM&market=BH",
	} {
		response := call(http.MethodGet, path)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid queue query %q returned %d: %s", path, response.Code, response.Body.String())
		}
	}
}
