package marketplace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
)

type fakeTransactionalPreferenceStore struct {
	defaultLocales map[string]string
	values         map[string]bool
	configured     map[string]bool
	lastActorRole  string
}

func newFakeTransactionalPreferenceStore() *fakeTransactionalPreferenceStore {
	return &fakeTransactionalPreferenceStore{
		defaultLocales: map[string]string{"DE": "de"},
		values:         make(map[string]bool),
		configured:     make(map[string]bool),
	}
}

func preferenceKey(tenantID, recipientID, marketID, locale string) string {
	return strings.Join([]string{tenantID, recipientID, marketID, locale}, "\x00")
}

func (s *fakeTransactionalPreferenceStore) ValidateTransactionalScope(_ context.Context, marketID, locale string) error {
	if s.defaultLocales[marketID] != locale {
		return notifications.ErrPreferenceScopeInvalid
	}
	return nil
}

func (s *fakeTransactionalPreferenceStore) CurrentTransactionalEnabled(_ context.Context, tenantID, recipientID, marketID, locale string) (bool, bool, error) {
	key := preferenceKey(tenantID, recipientID, marketID, locale)
	return s.values[key], s.configured[key], nil
}

func (s *fakeTransactionalPreferenceStore) SetTransactionalEnabled(_ context.Context, tenantID, recipientID, actorRole, marketID, locale string, enabled bool) error {
	if actorRole != string(RoleCustomer) && actorRole != string(RoleProfessional) {
		return ErrForbidden
	}
	key := preferenceKey(tenantID, recipientID, marketID, locale)
	s.values[key] = enabled
	s.configured[key] = true
	s.lastActorRole = actorRole
	return nil
}

func notificationPreferenceHTTPRequest(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-session")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func notificationPreferenceTestHandler(role Role) (*Handler, *fakeTransactionalPreferenceStore) {
	store := newFakeTransactionalPreferenceStore()
	return &Handler{
		DefaultTenantID:          "tenant-1",
		TestMode:                 true,
		TestModeRole:             role,
		NotificationPreferences: store,
	}, store
}

func TestNotificationPreferenceHTTPReturnsNullUntilExplicitlyConfigured(t *testing.T) {
	handler, store := notificationPreferenceTestHandler(RoleCustomer)
	path := "/v1/notification-preferences?market_id=DE&locale=de"
	response := notificationPreferenceHTTPRequest(handler, http.MethodGet, path, "")
	if response.Code != http.StatusOK {
		t.Fatalf("GET preference = %d %s", response.Code, response.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["configured"] != false || got["preference"] != nil {
		t.Fatalf("unset preference must be explicitly unconfigured and null: %#v", got)
	}

	put := notificationPreferenceHTTPRequest(handler, http.MethodPut, "/v1/notification-preferences",
		`{"market_id":"DE","locale":"de","enabled":false}`)
	if put.Code != http.StatusOK || !strings.Contains(put.Body.String(), `"configured":true`) ||
		!strings.Contains(put.Body.String(), `"preference":false`) {
		t.Fatalf("explicit opt-out = %d %s", put.Code, put.Body.String())
	}
	if store.lastActorRole != string(RoleCustomer) {
		t.Fatalf("preference actor role = %q, want customer", store.lastActorRole)
	}
	put = notificationPreferenceHTTPRequest(handler, http.MethodPut, "/v1/notification-preferences",
		`{"market_id":"DE","locale":"de","enabled":true}`)
	if put.Code != http.StatusOK || !strings.Contains(put.Body.String(), `"preference":true`) {
		t.Fatalf("explicit opt-in = %d %s", put.Code, put.Body.String())
	}
}

func TestNotificationPreferenceHTTPAllowsProfessionalSelfService(t *testing.T) {
	handler, store := notificationPreferenceTestHandler(RoleProfessional)
	response := notificationPreferenceHTTPRequest(handler, http.MethodPut, "/v1/notification-preferences",
		`{"market_id":"DE","locale":"de","enabled":true}`)
	if response.Code != http.StatusOK || store.lastActorRole != string(RoleProfessional) {
		t.Fatalf("professional preference = %d role=%q body=%s", response.Code, store.lastActorRole, response.Body.String())
	}
}

func TestNotificationPreferenceHTTPRequiresMarketDefaultLocaleAndRejectsIdentityOverrides(t *testing.T) {
	handler, _ := notificationPreferenceTestHandler(RoleCustomer)
	response := notificationPreferenceHTTPRequest(handler, http.MethodGet, "/v1/notification-preferences?market_id=DE&locale=en", "")
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("non-default locale = %d %s", response.Code, response.Body.String())
	}
	response = notificationPreferenceHTTPRequest(handler, http.MethodPut, "/v1/notification-preferences",
		`{"market_id":"DE","locale":"de","enabled":true,"tenant_id":"other","recipient_id":"other"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("identity override must be rejected = %d %s", response.Code, response.Body.String())
	}
	response = notificationPreferenceHTTPRequest(handler, http.MethodGet, "/v1/notification-preferences?market_id=DE", "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("missing explicit locale = %d %s", response.Code, response.Body.String())
	}
	response = notificationPreferenceHTTPRequest(handler, http.MethodPost, "/v1/notification-preferences", `{}`)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported method = %d %s", response.Code, response.Body.String())
	}
}

var _ notifications.TransactionalPreferenceStore = (*fakeTransactionalPreferenceStore)(nil)
