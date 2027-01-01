package marketplace

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServeMaintenanceContractsRouteMatching(t *testing.T) {
	handler := &Handler{}
	for _, path := range []string{
		"/v1/organizations/org-1/maintenance-contracts",
		"/v1/organizations/org-1/maintenance-contracts/contract-1",
		"/v1/organizations/org-1/maintenance-contracts/contract-1/revisions",
		"/v1/organizations/org-1/maintenance-contracts/contract-1/approve",
		"/v1/organizations/org-1/maintenance-contracts/contract-1/suspend",
		"/v1/organizations/org-1/maintenance-contracts/contract-1/terminate",
		"/v1/organizations/org-1/maintenance-contracts/contract-1/versions",
		"/v1/organizations/org-1/maintenance-contracts/contract-1/versions/version-1",
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if !handler.serveMaintenanceContracts(recorder, request) {
			t.Errorf("maintenance contract route %q was not handled", path)
			continue
		}
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("route %q with no store status=%d want %d", path, recorder.Code, http.StatusServiceUnavailable)
		}
	}
	for _, path := range []string{
		"/v1/organizations/org-1",
		"/v1/organizations/org-1/properties",
		"/v1/organizations/org-1/memberships",
		"/v1/organizations/org-1/maintenance-contracts-extra",
		"/v1/other/org-1/maintenance-contracts",
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		if handler.serveMaintenanceContracts(recorder, request) {
			t.Errorf("unrelated route %q was intercepted", path)
		}
	}
}
