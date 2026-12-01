package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityMetricsUsesFiniteLabelsAndLoopbackOnlyEndpoint(t *testing.T) {
	metrics := NewSecurityMetrics()
	metrics.RecordSecurityEvent("otp_issuance", "success")
	metrics.RecordSecurityEvent("otp_issuance", "rate_limited")
	metrics.RecordSecurityEvent("otp_issuance", "phone:+96890000000")
	metrics.RecordSecurityEvent("arbitrary-user-label", "success")

	remote := httptest.NewRecorder()
	metrics.ServeHTTP(remote, &http.Request{
		Method:     http.MethodGet,
		RemoteAddr: "192.0.2.10:1234",
	})
	if remote.Code != http.StatusNotFound {
		t.Fatalf("non-loopback metrics request status=%d", remote.Code)
	}

	local := httptest.NewRecorder()
	metrics.ServeHTTP(local, &http.Request{
		Method:     http.MethodGet,
		RemoteAddr: "127.0.0.1:1234",
	})
	if local.Code != http.StatusOK {
		t.Fatalf("loopback metrics request status=%d", local.Code)
	}
	body := local.Body.String()
	if !strings.Contains(body, `category="otp_issuance",outcome="success"} 1`) ||
		!strings.Contains(body, `category="otp_issuance",outcome="rate_limited"} 1`) {
		t.Fatalf("expected finite counters: %s", body)
	}
	for _, forbidden := range []string{"+96890000000", "arbitrary-user-label", "phone:"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("sensitive/unbounded label leaked: %s", body)
		}
	}
}

func TestHTTPWithSecurityMetricsCountsAuthorizationDenials(t *testing.T) {
	metrics := NewSecurityMetrics()
	handler := HTTPWithSecurityMetrics(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}), nil, metrics)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/private/resource-id", nil)
	handler.ServeHTTP(response, request)

	local := httptest.NewRecorder()
	metrics.ServeHTTP(local, &http.Request{
		Method:     http.MethodGet,
		RemoteAddr: "127.0.0.1:1234",
	})
	if !strings.Contains(local.Body.String(), `category="authorization_denial",outcome="denied"} 1`) {
		t.Fatalf("authorization denial was not counted: %s", local.Body.String())
	}
	if strings.Contains(local.Body.String(), "resource-id") {
		t.Fatal("resource identifiers must not become metric labels")
	}
}
