package marketplace

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTrustCredentialRoutesAreRecognizedAndHiddenInTestMode(t *testing.T) {
	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/v1/professional/credential-checks"},
		{http.MethodPost, "/v1/professional/credential-checks"},
		{http.MethodGet, "/v1/operator/trust/credentials"},
		{http.MethodGet, "/v1/operator/trust/credentials/credential-1/events"},
		{http.MethodGet, "/v1/operator/trust/credentials/credential-1/evidence"},
		{http.MethodPatch, "/v1/operator/trust/credentials/credential-1/evidence/lifecycle"},
		{http.MethodPost, "/v1/operator/trust/credentials/credential-1/review"},
	}

	for _, testCase := range cases {
		t.Run(testCase.method+" "+testCase.path, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.path, nil)
			response := httptest.NewRecorder()

			(&Handler{TestMode: true}).ServeHTTP(response, request)

			if response.Code != http.StatusNotFound {
				t.Fatalf("test-mode trust route must remain unavailable: status=%d body=%s", response.Code, response.Body.String())
			}
			if got := response.Header().Get("Cache-Control"); got != "private, no-store" {
				t.Fatalf("trust route must be non-cacheable, got Cache-Control=%q", got)
			}
		})
	}
}

func TestTrustCredentialRouteMatcherDoesNotClaimUnrelatedPaths(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/v1/operator/trust/not-credentials", nil)
	response := httptest.NewRecorder()

	(&Handler{TestMode: true}).ServeHTTP(response, request)

	if got := response.Header().Get("Cache-Control"); got == "private, no-store" {
		t.Fatal("unrelated route was claimed by trust credential handler")
	}
}
