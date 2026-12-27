package marketplace

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDispatchRankingRouteMethodAndTestModeGuards(t *testing.T) {
	handler := &Handler{TestMode: true}

	unsupported := httptest.NewRequest(http.MethodPatch, dispatchRankingConfigPath, nil)
	unsupportedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unsupportedResponse, unsupported)
	if unsupportedResponse.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsupported ranking method should be rejected, got %d", unsupportedResponse.Code)
	}
	if got := unsupportedResponse.Header().Get("Allow"); got != "GET, POST" {
		t.Fatalf("ranking method contract should be explicit, got Allow=%q", got)
	}

	hidden := httptest.NewRequest(http.MethodGet, dispatchRankingConfigPath+"?market_code=OM&category_id=cat", nil)
	hiddenResponse := httptest.NewRecorder()
	handler.ServeHTTP(hiddenResponse, hidden)
	if hiddenResponse.Code != http.StatusNotFound {
		t.Fatalf("test mode must not expose operator ranking configuration, got %d", hiddenResponse.Code)
	}
	if got := hiddenResponse.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("ranking configuration responses must not be cached, got %q", got)
	}
}
