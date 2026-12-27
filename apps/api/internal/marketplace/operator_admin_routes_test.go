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
