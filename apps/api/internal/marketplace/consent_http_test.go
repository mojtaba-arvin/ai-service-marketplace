package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
)

type consentHTTPOutcome struct {
	hash string
	record consent.Consent
}

type consentHTTPRepository struct {
	mu sync.Mutex
	next int
	records map[string]consent.Consent
	current map[string]string
	idempotency map[string]consentHTTPOutcome
	events []consent.Event
}

func newConsentHTTPRepository() *consentHTTPRepository {
	return &consentHTTPRepository{
		records: make(map[string]consent.Consent),
		current: make(map[string]string),
		idempotency: make(map[string]consentHTTPOutcome),
	}
}

func consentHTTPScopeKey(scope consent.Scope, subject string) string {
	return strings.Join([]string{scope.TenantID, scope.MarketID, scope.Locale, scope.Purpose, subject}, "\x00")
}

func (r *consentHTTPRepository) Grant(_ context.Context, value consent.Consent, key, hash string) (consent.Consent, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idempotencyKey := value.TenantID + "\x00" + value.GrantActorID + "\x00" + key
	if prior, ok := r.idempotency[idempotencyKey]; ok {
		if prior.hash != hash {
			return consent.Consent{}, false, consent.ErrConflict
		}
		return prior.record, true, nil
	}
	r.next++
	value.ID = fmt.Sprintf("consent-%d", r.next)
	r.records[value.ID] = value
	scope := consent.Scope{TenantID: value.TenantID, MarketID: value.MarketID, Locale: value.Locale, Purpose: value.Purpose}
	r.current[consentHTTPScopeKey(scope, value.SubjectID)] = value.ID
	r.idempotency[idempotencyKey] = consentHTTPOutcome{hash: hash, record: value}
	r.events = append(r.events, consent.Event{ID: fmt.Sprintf("event-%d", r.next), ConsentID: value.ID,
		TenantID: value.TenantID, SubjectID: value.SubjectID, MarketID: value.MarketID, Locale: value.Locale,
		Purpose: value.Purpose, PolicyVersion: value.PolicyVersion, PolicyPublishedAt: value.PolicyPublishedAt,
		DocumentSHA256: value.DocumentSHA256, Action: consent.EventGranted, ActorID: value.GrantActorID,
		Source: value.GrantSource, At: value.GrantedAt})
	return value, false, nil
}

func (r *consentHTTPRepository) Revoke(_ context.Context, scope consent.Scope, subjectID, consentID, actorID, reason string, at time.Time, key, hash string) (consent.Consent, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idempotencyKey := scope.TenantID + "\x00" + actorID + "\x00" + key
	if prior, ok := r.idempotency[idempotencyKey]; ok {
		if prior.hash != hash {
			return consent.Consent{}, false, consent.ErrConflict
		}
		return prior.record, true, nil
	}
	value, ok := r.records[consentID]
	if !ok || value.TenantID != scope.TenantID || value.SubjectID != subjectID ||
		value.MarketID != scope.MarketID || value.Locale != scope.Locale || value.Purpose != scope.Purpose {
		return consent.Consent{}, false, consent.ErrNotFound
	}
	if actorID != subjectID || value.RevokedAt != nil {
		return consent.Consent{}, false, consent.ErrConflict
	}
	value.RevokedAt = &at
	value.RevokedBy = actorID
	value.RevocationReason = reason
	r.records[consentID] = value
	r.current[consentHTTPScopeKey(scope, subjectID)] = consentID
	r.idempotency[idempotencyKey] = consentHTTPOutcome{hash: hash, record: value}
	r.next++
	r.events = append(r.events, consent.Event{ID: fmt.Sprintf("event-%d", r.next), ConsentID: value.ID,
		TenantID: value.TenantID, SubjectID: value.SubjectID, MarketID: value.MarketID, Locale: value.Locale,
		Purpose: value.Purpose, PolicyVersion: value.PolicyVersion, PolicyPublishedAt: value.PolicyPublishedAt,
		DocumentSHA256: value.DocumentSHA256, Action: consent.EventRevoked, ActorID: actorID,
		Reason: reason, At: at})
	return value, false, nil
}

func (r *consentHTTPRepository) Current(_ context.Context, scope consent.Scope, subjectID string) (consent.Consent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.current[consentHTTPScopeKey(scope, subjectID)]
	if !ok {
		return consent.Consent{}, consent.ErrNotFound
	}
	value, ok := r.records[id]
	if !ok {
		return consent.Consent{}, consent.ErrNotFound
	}
	return value, nil
}

func (r *consentHTTPRepository) Events(_ context.Context, scope consent.Scope, subjectID string) ([]consent.Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]consent.Event, 0)
	for _, event := range r.events {
		if event.TenantID == scope.TenantID && event.SubjectID == subjectID &&
			event.MarketID == scope.MarketID && event.Locale == scope.Locale && event.Purpose == scope.Purpose {
			out = append(out, event)
		}
	}
	return out, nil
}

func consentHTTPHandler(t *testing.T, tenantID string, withPolicy bool) (*Handler, *consentHTTPRepository, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	repository := newConsentHTTPRepository()
	var policies []consent.Policy
	if withPolicy {
		scope := consent.Scope{TenantID: tenantID, MarketID: "OM", Locale: "en-OM", Purpose: "recurring_service_scheduling"}
		policies = append(policies, consent.Policy{Scope: scope, Version: "v1",
			DocumentSHA256: strings.Repeat("a", 64), Status: consent.PolicyPublished,
			Current: true, PublishedAt: now.Add(-time.Hour)})
	}
	registry, err := consent.NewRegistry(policies, now)
	if err != nil {
		t.Fatal(err)
	}
	service := &consent.Service{Policies: registry, Repository: repository, Now: func() time.Time { return now }}
	return &Handler{DefaultTenantID: tenantID, TestMode: true, Consent: service}, repository, now
}

func consentHTTPRequest(handler http.Handler, method, path, body, idempotencyKey, tenantID string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Header.Set("Authorization", "Bearer test-session")
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	if tenantID != "" {
		request.Header.Set("X-Tenant-ID", tenantID)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestConsentHTTPPolicyGrantCurrentAndRevoke(t *testing.T) {
	handler, repository, _ := consentHTTPHandler(t, "tenant-1", true)
	query := "?market_id=OM&locale=en-OM&purpose=recurring_service_scheduling"
	policyResponse := consentHTTPRequest(handler, http.MethodGet, "/v1/consents/policy"+query, "", "", "")
	if policyResponse.Code != http.StatusOK || !strings.Contains(policyResponse.Body.String(), `"version":"v1"`) {
		t.Fatalf("GET policy = %d %s", policyResponse.Code, policyResponse.Body.String())
	}

	grantBody := `{"market_id":"OM","locale":"en-OM","purpose":"recurring_service_scheduling","policy_version":"v1"}`
	grantResponse := consentHTTPRequest(handler, http.MethodPost, "/v1/consents", grantBody, "grant-key-0001", "")
	if grantResponse.Code != http.StatusCreated {
		t.Fatalf("POST grant = %d %s", grantResponse.Code, grantResponse.Body.String())
	}
	var granted consentRecordResponse
	if err := json.Unmarshal(grantResponse.Body.Bytes(), &granted); err != nil {
		t.Fatal(err)
	}
	if granted.ID == "" || !granted.Active || !granted.PolicyAvailable {
		t.Fatalf("grant response omitted active policy provenance: %#v", granted)
	}
	if strings.Contains(grantResponse.Body.String(), "tenant_id") || strings.Contains(grantResponse.Body.String(), "subject_id") {
		t.Fatalf("grant response exposed internal tenant or subject identifiers: %s", grantResponse.Body.String())
	}

	replay := consentHTTPRequest(handler, http.MethodPost, "/v1/consents", grantBody, "grant-key-0001", "")
	if replay.Code != http.StatusOK || !strings.Contains(replay.Body.String(), granted.ID) {
		t.Fatalf("POST grant replay = %d %s", replay.Code, replay.Body.String())
	}

	current := consentHTTPRequest(handler, http.MethodGet, "/v1/consents/current"+query, "", "", "")
	if current.Code != http.StatusOK || !strings.Contains(current.Body.String(), `"active":true`) {
		t.Fatalf("GET current after grant = %d %s", current.Code, current.Body.String())
	}

	revokeBody := `{"market_id":"OM","locale":"en-OM","purpose":"recurring_service_scheduling","reason":"customer withdrew consent"}`
	revoke := consentHTTPRequest(handler, http.MethodPost, "/v1/consents/"+granted.ID+"/revoke",
		revokeBody, "revoke-key-0001", "")
	if revoke.Code != http.StatusOK || !strings.Contains(revoke.Body.String(), `"active":false`) {
		t.Fatalf("POST revoke = %d %s", revoke.Code, revoke.Body.String())
	}
	current = consentHTTPRequest(handler, http.MethodGet, "/v1/consents/current"+query, "", "", "")
	if current.Code != http.StatusOK || !strings.Contains(current.Body.String(), `"active":false`) ||
		!strings.Contains(current.Body.String(), "customer withdrew consent") {
		t.Fatalf("GET current after revocation = %d %s", current.Code, current.Body.String())
	}
	events, err := repository.Events(context.Background(), consent.Scope{TenantID: "tenant-1", MarketID: "OM",
		Locale: "en-OM", Purpose: "recurring_service_scheduling"}, "test-customer")
	if err != nil || len(events) != 2 || events[0].Action != consent.EventGranted || events[1].Action != consent.EventRevoked {
		t.Fatalf("HTTP consent event history = %#v err=%v", events, err)
	}
}

func TestConsentHTTPRejectsBodyTenantAndMissingPolicy(t *testing.T) {
	handler, _, _ := consentHTTPHandler(t, "tenant-1", false)
	body := `{"tenant_id":"tenant-2","market_id":"OM","locale":"en-OM","purpose":"recurring_service_scheduling","policy_version":"v1"}`
	response := consentHTTPRequest(handler, http.MethodPost, "/v1/consents", body, "grant-key-0002", "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("client-supplied tenant_id was accepted: %d %s", response.Code, response.Body.String())
	}
	response = consentHTTPRequest(handler, http.MethodGet,
		"/v1/consents/policy?market_id=OM&locale=en-OM&purpose=recurring_service_scheduling", "", "", "")
	if response.Code != http.StatusConflict {
		t.Fatalf("missing policy did not fail closed: %d %s", response.Code, response.Body.String())
	}
}

func TestConsentHTTPDoesNotFallbackAcrossTenants(t *testing.T) {
	handler, _, _ := consentHTTPHandler(t, "tenant-1", true)
	response := consentHTTPRequest(handler, http.MethodGet,
		"/v1/consents/policy?market_id=OM&locale=en-OM&purpose=recurring_service_scheduling", "", "", "tenant-2")
	if response.Code != http.StatusConflict {
		t.Fatalf("policy lookup fell back across tenants: %d %s", response.Code, response.Body.String())
	}
}

func TestConsentHTTPRequiresAuthenticationAndMethod(t *testing.T) {
	handler, _, _ := consentHTTPHandler(t, "tenant-1", true)
	unauthenticated := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet,
		"/v1/consents/policy?market_id=OM&locale=en-OM&purpose=recurring_service_scheduling", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated policy lookup = %d %s", unauthenticated.Code, unauthenticated.Body.String())
	}
	method := consentHTTPRequest(handler, http.MethodDelete, "/v1/consents", "", "", "")
	if method.Code != http.StatusMethodNotAllowed || method.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("unsupported consent method = %d allow=%q", method.Code, method.Header().Get("Allow"))
	}
	revokeMethod := consentHTTPRequest(handler, http.MethodGet, "/v1/consents/consent-1/revoke", "", "", "")
	if revokeMethod.Code != http.StatusMethodNotAllowed || revokeMethod.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("unsupported revoke method = %d allow=%q", revokeMethod.Code, revokeMethod.Header().Get("Allow"))
	}
}

func TestConsentActorForPurposeRequiresProfessionalRoleForContactRelay(t *testing.T) {
	handler := &Handler{
		TestMode: true, TestModeRole: RoleProfessional,
		TestModeIdentityID: "professional-1", DefaultTenantID: "tenant-1",
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/consent/grants", nil)
	request.Header.Set("Authorization", "Bearer test-session")
	actor, err := handler.consentActorForPurpose(request, consent.PurposeOrderContactRelayProfessional)
	if err != nil || actor.TenantID != "tenant-1" || actor.IdentityID != "professional-1" {
		t.Fatalf("professional contact relay actor = %#v err=%v", actor, err)
	}
	handler.TestModeRole = RoleCustomer
	if _, err := handler.consentActorForPurpose(request, consent.PurposeOrderContactRelayProfessional); !errors.Is(err, consent.ErrUnauthorized) {
		t.Fatalf("customer role must not grant professional contact consent: %v", err)
	}
}

