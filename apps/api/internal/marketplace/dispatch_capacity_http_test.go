package marketplace

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDispatchCapacityRouteIsHiddenInTestMode(t *testing.T) {
	handler := &Handler{TestMode:true}
	for _, method := range []string{http.MethodGet,http.MethodPost} {
		request := httptest.NewRequest(method, dispatchCapacityPath, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s %s should be hidden in test mode, got %d", method, dispatchCapacityPath, response.Code)
		}
	}
}

func TestDispatchCapacityRouteRejectsUnsupportedMethods(t *testing.T) {
	handler := &Handler{TestMode:true}
	request := httptest.NewRequest(http.MethodDelete, dispatchCapacityPath, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE should be rejected, got %d", response.Code)
	}
	if response.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("unexpected Allow header: %q", response.Header().Get("Allow"))
	}
}
