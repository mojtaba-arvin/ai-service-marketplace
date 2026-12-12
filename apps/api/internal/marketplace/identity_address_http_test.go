package marketplace

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/adapters"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

type testIdentityTokenVerifier struct{}

func (testIdentityTokenVerifier) Verify(string) (adapters.VerifiedExternalIdentity, error) {
	return adapters.VerifiedExternalIdentity{}, ErrExternalIdentityInvalid
}

func TestIdentityVerifierRequiresExactMarketCapability(t *testing.T) {
	registry, err := marketconfig.New([]marketconfig.Config{{
		MarketID: "OM", Locale: "en-US", Currency: "OMR",
		TimeZone: "Asia/Muscat", PolicyVersion: "identity-test-v1",
	}})
	if err != nil {
		t.Fatal(err)
	}
	verifier := testIdentityTokenVerifier{}
	handler := &Handler{IdentityVerifiers: map[adapters.IdentityProvider]adapters.IdentityTokenVerifier{
		adapters.ProviderGoogle: verifier,
	}}
	if _, ok := handler.identityVerifier(adapters.ProviderGoogle, "OM", "en-US", "login"); ok {
		t.Fatal("provider was accepted without a capability matrix")
	}

	matrix, err := marketconfig.NewMatrix(registry, []marketconfig.AdapterConfig{{
		MarketID: "OM", Locale: "en-US", PolicyVersion: "identity-test-v1",
		Adapter: "identity.google", Capabilities: []string{"link"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	handler.IdentityMarketMatrix = matrix
	if _, ok := handler.identityVerifier(adapters.ProviderGoogle, "OM", "en-US", "login"); ok {
		t.Fatal("provider login was accepted without the exact login capability")
	}
	if got, ok := handler.identityVerifier(adapters.ProviderGoogle, "OM", "en-US", "link"); !ok || got == nil {
		t.Fatal("configured provider link capability was rejected")
	}
	if _, ok := handler.identityVerifier(adapters.ProviderGoogle, "OM", "ar-OM", "link"); ok {
		t.Fatal("provider capability was inferred for an unconfigured locale")
	}
}

func TestIdentityAddressRoutesFailClosedWithoutDatabase(t *testing.T) {
	handler := &Handler{}
	request := httptest.NewRequest(http.MethodGet, "/v1/customer/addresses?market_code=OM&locale=en-US", nil)
	response := httptest.NewRecorder()
	if !handler.serveIdentityAddressRoutes(response, request) {
		t.Fatal("saved-address route was not recognized")
	}
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if strings.Contains(response.Body.String(), "address_line1") {
		t.Fatal("database failure disclosed address data")
	}
}

func TestIdentityAddressRoutesRemainHiddenInTestMode(t *testing.T) {
	handler := &Handler{TestMode: true}
	request := httptest.NewRequest(http.MethodGet, "/v1/auth/identity-links/nonce", nil)
	response := httptest.NewRecorder()
	if !handler.serveIdentityAddressRoutes(response, request) {
		t.Fatal("identity route was not recognized")
	}
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestSavedAddressIdempotencyIncludesSelectedAddress(t *testing.T) {
	original := "address-1"
	if !sameSavedAddressID(&original, "address-1") {
		t.Fatal("same address ID should be an idempotent replay")
	}
	if sameSavedAddressID(&original, "address-2") {
		t.Fatal("changed address ID must conflict")
	}
	if sameSavedAddressID(&original, "") {
		t.Fatal("omitting a previously selected address must conflict")
	}
	if !sameSavedAddressID(nil, "") {
		t.Fatal("two requests without a saved address should match")
	}
}

func TestGeocodingFailsClosedWithoutConfiguredAdapter(t *testing.T) {
	handler := &Handler{}
	input := SavedAddressInput{
		Label: "Home", AddressLine1: "1 Example Street", Locality: "Muscat", CountryCode: "OM",
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/customer/addresses?market_code=OM&locale=en-US", nil)
	if _, ok := handler.savedAddressGeocode(response, request, "OM", "en-US", input, "maps"); ok {
		t.Fatal("geocoding proceeded without a configured market matrix and adapter")
	}
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}
