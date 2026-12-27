package marketplace

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOperatorAdminRouteRegistryMethodAndPathGuards(t *testing.T) {
	handler := &Handler{}
	request := httptest.NewRequest(http.MethodPatch, "/v1/operator/feature-flags", nil)
	response := httptest.NewRecorder()
	if !handler.serveOperatorAdminRoutes(response, request) {
		t.Fatal("feature flag route must be claimed by the operator admin registry")
	}
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported feature flag method status=%d; want 405", response.Code)
	}
	if response.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("feature flag Allow header=%q; want GET, POST", response.Header().Get("Allow"))
	}

	request = httptest.NewRequest(http.MethodPost, "/v1/operator/feature-flags/audit", nil)
	response = httptest.NewRecorder()
	if !handler.serveOperatorAdminRoutes(response, request) {
		t.Fatal("audit route must be claimed by the operator admin registry")
	}
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET" {
		t.Fatalf("audit route method guard status=%d allow=%q", response.Code, response.Header().Get("Allow"))
	}

	request = httptest.NewRequest(http.MethodGet, "/v1/operator/not-registered", nil)
	response = httptest.NewRecorder()
	if handler.serveOperatorAdminRoutes(response, request) {
		t.Fatal("unknown operator path must remain available to other route owners")
	}
}

func TestOperatorAdminRouteRegistryRejectsDuplicateMethodPath(t *testing.T) {
	routes := []operatorAdminRoute{
		{id: "test.one", owner: "test", issue: 1, method: http.MethodGet, path: "/v1/operator/test", handler: (*Handler).serveOperatorFeatureFlags},
		{id: "test.two", owner: "test", issue: 2, method: http.MethodGet, path: "/v1/operator/test", handler: (*Handler).serveOperatorFeatureFlags},
	}
	if err := validateOperatorAdminRouteRegistry(routes); err == nil {
		t.Fatal("duplicate method/path registrations must fail deterministically")
	}
}

func TestOperatorFeatureFlagRoutesRequireAuthenticatedPlatformOperator(t *testing.T) {
	for _, path := range []string{"/v1/operator/feature-flags", "/v1/operator/feature-flags/audit"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		if !(&Handler{}).serveOperatorAdminRoutes(response, request) {
			t.Fatalf("registered route %s was not handled", path)
		}
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous request to %s returned %d; want 401", path, response.Code)
		}

		customerHandler := &Handler{TestMode: true, TestModeRole: RoleCustomer}
		request = httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer test-session")
		response = httptest.NewRecorder()
		if !customerHandler.serveOperatorAdminRoutes(response, request) {
			t.Fatalf("registered route %s was not handled for authenticated customer", path)
		}
		if response.Code != http.StatusForbidden {
			t.Fatalf("authenticated customer request to %s returned %d; want 403", path, response.Code)
		}
	}

	operatorHandler := &Handler{TestMode: true, TestModeRole: RoleOperator}
	request := httptest.NewRequest(http.MethodGet, "/v1/operator/feature-flags", nil)
	request.Header.Set("Authorization", "Bearer test-session")
	actor, err := operatorHandler.platformOperatorForRequest(request)
	if err != nil || actor.Role != RoleOperator || actor.TenantID != platformTenantID {
		t.Fatalf("platform operator test identity was not accepted: actor=%#v err=%v", actor, err)
	}
}

