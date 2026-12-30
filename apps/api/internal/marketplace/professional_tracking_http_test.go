package marketplace

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProfessionalTrackingRoutesFailClosedWithoutConfiguration(t *testing.T) {
	handler := &Handler{}
	requests := []struct {
		method string
		path string
	}{
		{http.MethodGet, "/v1/customer/orders/order-1/tracking"},
		{http.MethodGet, "/v1/professional/orders/order-1/tracking"},
		{http.MethodGet, "/v1/support/orders/order-1/tracking?grant_id=grant-1"},
		{http.MethodPost, "/v1/professional/orders/order-1/tracking/location"},
		{http.MethodPost, "/v1/professional/orders/order-1/tracking/arrival"},
		{http.MethodPost, "/v1/operator/orders/order-1/tracking/support-access"},
		{http.MethodPost, "/v1/operator/orders/order-1/tracking/support-access/grant-1/revoke"},
	}
	for _, test := range requests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(test.method, test.path, nil)
			if !handler.serveProfessionalTracking(recorder, request) {
				t.Fatal("tracking route was not handled")
			}
			if recorder.Code != http.StatusServiceUnavailable {
				t.Fatalf("unconfigured tracking must fail closed with 503, got %d: %s", recorder.Code, recorder.Body.String())
			}
			if recorder.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("tracking response must be non-cacheable, got %q", recorder.Header().Get("Cache-Control"))
			}
			if recorder.Header().Get("Pragma") != "no-cache" {
				t.Fatalf("tracking response must disable legacy caches, got %q", recorder.Header().Get("Pragma"))
			}
		})
	}
}

func TestDecodeProfessionalTrackingJSONRejectsUnknownAndTrailingFields(t *testing.T) {
	var request professionalTrackingLocationRequest
	unknown := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"latitude":1,"longitude":2,"accuracy_meters":3,"captured_at":"2026-12-30T00:00:00Z","tenant_id":"tenant-a"}`))
	if err := decodeProfessionalTrackingJSON(unknown, &request); err == nil {
		t.Fatal("tenant identity must not be accepted from the request body")
	}
	trailing := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"latitude":1,"longitude":2,"accuracy_meters":3,"captured_at":"2026-12-30T00:00:00Z"} {}`))
	if err := decodeProfessionalTrackingJSON(trailing, &request); err == nil {
		t.Fatal("trailing JSON values must be rejected")
	}
}
