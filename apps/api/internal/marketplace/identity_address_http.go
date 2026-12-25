package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/adapters"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

const customerAddressesPath = "/v1/customer/addresses"
const externalIdentityLinksPath = "/v1/auth/identity-links"

func decodeIdentityAddressBody(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("request must contain one JSON object")
	}
	return nil
}

func (h *Handler) serveIdentityAddressRoutes(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	isAddress := path == customerAddressesPath || strings.HasPrefix(path, customerAddressesPath+"/")
	isIdentity := path == externalIdentityLinksPath || strings.HasPrefix(path, externalIdentityLinksPath+"/")
	if !isAddress && !isIdentity {
		return false
	}
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "identity persistence is unavailable")
		return true
	}
	if isAddress {
		h.serveCustomerAddresses(w, r, path)
		return true
	}
	h.serveExternalIdentityLinks(w, r, path)
	return true
}

func (h *Handler) addressRegistry(r *http.Request) (*marketconfig.Registry, string, string, error) {
	market := r.URL.Query().Get("market_code")
	locale := r.URL.Query().Get("locale")
	if market == "" || locale == "" {
		return nil, market, locale, marketconfig.ErrUnknownMarket
	}
	config, err := marketconfig.Load(r.Context(), h.Store.DB, market, locale)
	if err != nil {
		return nil, market, locale, err
	}
	registry, err := marketconfig.New([]marketconfig.Config{config})
	return registry, market, locale, err
}

func savedAddressHTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrAddressForbidden), errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrAddressNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrAddressReferenced), errors.Is(err, ErrSavedAddressIdempotencyConflict):
		return http.StatusConflict
	case errors.Is(err, ErrSavedAddressIdempotencyKeyRequired):
		return http.StatusBadRequest
	case errors.Is(err, ErrInvalidAddress), errors.Is(err, marketconfig.ErrUnknownMarket),
		errors.Is(err, marketconfig.ErrInvalidConfig):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

func (h *Handler) savedAddressGeocode(w http.ResponseWriter, r *http.Request, market, locale string, input SavedAddressInput, geocoderID string) (*adapters.GeocodeResult, bool) {
	if strings.TrimSpace(geocoderID) == "" {
		return nil, true
	}
	if input.CountryCode != market || validateSavedAddress(input) != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid saved address payload")
		return nil, false
	}
	if h.GeocodingMatrix == nil || h.Geocoders == nil {
		writeError(w, http.StatusServiceUnavailable, "geocoding is not configured for this market")
		return nil, false
	}
	geocoder := h.Geocoders[geocoderID]
	if geocoder == nil || geocoder.AdapterID() != geocoderID {
		writeError(w, http.StatusServiceUnavailable, "configured geocoding adapter is unavailable")
		return nil, false
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, "Idempotency-Key is required for geocoding")
		return nil, false
	}
	address := strings.Join([]string{input.AddressLine1, input.AddressLine2, input.Locality, input.Region, input.PostalCode, input.CountryCode}, ", ")
	result, err := GeocodeSavedAddress(r.Context(), h.GeocodingMatrix, market, locale, h.GeocodingRunner, geocoder, address, key)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, adapters.ErrInvalidGeocodeRequest) || errors.Is(err, ErrInvalidAddress) {
			status = http.StatusUnprocessableEntity
		}
		writeError(w, status, "geocoding could not be completed")
		return nil, false
	}
	return &result, true
}

func (h *Handler) serveCustomerAddresses(w http.ResponseWriter, r *http.Request, path string) {
	actor, err := h.actorForRole(r, RoleCustomer)
	if err != nil {
		writeError(w, http.StatusForbidden, "customer membership is required")
		return
	}
	registry, market, locale, err := h.addressRegistry(r)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "an enabled market_code and exact locale are required")
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if path == customerAddressesPath {
		switch r.Method {
		case http.MethodGet:
			items, listErr := h.Store.ListSavedAddresses(r.Context(), actor, registry, market, locale)
			if listErr != nil {
				writeError(w, savedAddressHTTPStatus(listErr), "saved addresses could not be loaded")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"addresses": items})
			return
		case http.MethodPost:
			var input struct {
				SavedAddressInput
				GeocoderID string `json:"geocoder_id,omitempty"`
			}
			if err = decodeIdentityAddressBody(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid saved address payload")
				return
			}
			idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
			if idempotencyKey == "" {
				writeError(w, http.StatusBadRequest, "Idempotency-Key is required")
				return
			}
			replay, found, lookupErr := h.Store.LookupSavedAddressCommand(r.Context(), actor, registry, market, locale,
				"create", "", idempotencyKey, input.GeocoderID, input.SavedAddressInput)
			if lookupErr != nil {
				writeError(w, savedAddressHTTPStatus(lookupErr), "saved address could not be created")
				return
			}
			if found {
				writeJSON(w, http.StatusOK, map[string]any{"receipt": replay.Receipt})
				return
			}
			geocoded, ok := h.savedAddressGeocode(w, r, market, locale, input.SavedAddressInput, input.GeocoderID)
			if !ok {
				return
			}
			result, createErr := h.Store.MutateSavedAddress(r.Context(), actor, registry, market, locale,
				"create", "", idempotencyKey, input.GeocoderID, input.SavedAddressInput, geocoded)
			if createErr != nil {
				writeError(w, savedAddressHTTPStatus(createErr), "saved address could not be created")
				return
			}
			if result.Replayed {
				writeJSON(w, http.StatusOK, map[string]any{"receipt": result.Receipt})
				return
			}
			writeJSON(w, result.StatusCode, map[string]any{"address": result.Address})
			return
		default:
			writeError(w, http.StatusNotFound, "not found")
			return
		}
	}
	if len(parts) == 4 && parts[3] != "" && parts[3] != "geocode" {
		addressID := parts[3]
		switch {
		case r.Method == http.MethodPut:
			var input struct {
				SavedAddressInput
				GeocoderID string `json:"geocoder_id,omitempty"`
			}
			if err = decodeIdentityAddressBody(w, r, &input); err != nil {
				writeError(w, http.StatusBadRequest, "invalid saved address payload")
				return
			}
			idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
			if idempotencyKey == "" {
				writeError(w, http.StatusBadRequest, "Idempotency-Key is required")
				return
			}
			replay, found, lookupErr := h.Store.LookupSavedAddressCommand(r.Context(), actor, registry, market, locale,
				"update", addressID, idempotencyKey, input.GeocoderID, input.SavedAddressInput)
			if lookupErr != nil {
				writeError(w, savedAddressHTTPStatus(lookupErr), "saved address could not be updated")
				return
			}
			if found {
				writeJSON(w, http.StatusOK, map[string]any{"receipt": replay.Receipt})
				return
			}
			geocoded, ok := h.savedAddressGeocode(w, r, market, locale, input.SavedAddressInput, input.GeocoderID)
			if !ok {
				return
			}
			result, updateErr := h.Store.MutateSavedAddress(r.Context(), actor, registry, market, locale,
				"update", addressID, idempotencyKey, input.GeocoderID, input.SavedAddressInput, geocoded)
			if updateErr != nil {
				writeError(w, savedAddressHTTPStatus(updateErr), "saved address could not be updated")
				return
			}
			if result.Replayed {
				writeJSON(w, http.StatusOK, map[string]any{"receipt": result.Receipt})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"address": result.Address})
			return
		case r.Method == http.MethodDelete:
			idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
			if idempotencyKey == "" {
				writeError(w, http.StatusBadRequest, "Idempotency-Key is required")
				return
			}
			result, deleteErr := h.Store.MutateSavedAddress(r.Context(), actor, registry, market, locale,
				"delete", addressID, idempotencyKey, "", SavedAddressInput{}, nil)
			if deleteErr != nil {
				writeError(w, savedAddressHTTPStatus(deleteErr), "saved address could not be deleted")
				return
			}
			if result.Replayed {
				writeJSON(w, http.StatusOK, map[string]any{"receipt": result.Receipt})
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	if len(parts) == 5 && parts[3] != "" && parts[4] == "default" && r.Method == http.MethodPost {
		idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempotencyKey == "" {
			writeError(w, http.StatusBadRequest, "Idempotency-Key is required")
			return
		}
		result, defaultErr := h.Store.MutateSavedAddress(r.Context(), actor, registry, market, locale,
			"default", parts[3], idempotencyKey, "", SavedAddressInput{}, nil)
		if defaultErr != nil {
			writeError(w, savedAddressHTTPStatus(defaultErr), "default saved address could not be changed")
			return
		}
		if result.Replayed {
			writeJSON(w, http.StatusOK, map[string]any{"receipt": result.Receipt})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"is_default": true})
		return
	}
	writeError(w, http.StatusNotFound, "not found")
}

func supportedIdentityProvider(provider adapters.IdentityProvider) bool {
	switch provider {
	case adapters.ProviderApple, adapters.ProviderGoogle, adapters.ProviderEmail:
		return true
	default:
		return false
	}
}

type providerBoundIdentityVerifier struct {
	provider adapters.IdentityProvider
	inner adapters.IdentityTokenVerifier
}

func (v providerBoundIdentityVerifier) Verify(token string) (adapters.VerifiedExternalIdentity, error) {
	assertion, err := v.inner.Verify(token)
	if err != nil {
		return adapters.VerifiedExternalIdentity{}, err
	}
	if assertion.Provider != v.provider {
		return adapters.VerifiedExternalIdentity{}, adapters.ErrInvalidIdentityToken
	}
	return assertion, nil
}

func (h *Handler) identityVerifier(provider adapters.IdentityProvider, market, locale, capability string) (adapters.IdentityTokenVerifier, bool) {
	if !supportedIdentityProvider(provider) || h.IdentityMarketMatrix == nil || h.IdentityVerifiers == nil {
		return nil, false
	}
	verifier := h.IdentityVerifiers[provider]
	if verifier == nil {
		return nil, false
	}
	if err := h.IdentityMarketMatrix.Require(market, locale, "identity."+string(provider), capability); err != nil {
		return nil, false
	}
	return providerBoundIdentityVerifier{provider: provider, inner: verifier}, true
}

func (h *Handler) identityNonceStore() IdentityNonceStore {
	if h.IdentityNonceStore != nil {
		return h.IdentityNonceStore
	}
	return PostgresIdentityNonceStore{}
}

func (h *Handler) serveExternalIdentityLinks(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	switch path {
	case externalIdentityLinksPath + "/nonce":
		var input struct {
			Provider adapters.IdentityProvider `json:"provider"`
			Purpose string `json:"purpose"`
			MarketCode string `json:"market_code"`
			Locale string `json:"locale"`
		}
		if err := decodeIdentityAddressBody(w, r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid identity nonce request")
			return
		}
		if input.Purpose != "link" && input.Purpose != "login" {
			writeError(w, http.StatusBadRequest, "purpose must be link or login")
			return
		}
		capability := input.Purpose
		identityID := ""
		if input.Purpose == "link" {
			actor, err := h.actorForRole(r, RoleCustomer)
			if err != nil {
				writeError(w, http.StatusForbidden, "authenticated customer membership is required")
				return
			}
			identityID = actor.SubjectID
		}
		if _, ok := h.identityVerifier(input.Provider, input.MarketCode, input.Locale, capability); !ok {
			writeError(w, http.StatusServiceUnavailable, "identity provider is not configured for this market")
			return
		}
		nonce, err := h.Store.CreateIdentityNonce(r.Context(), identityID, input.Provider, 5*time.Minute)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "identity nonce could not be created")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"nonce": nonce, "expires_in_seconds": 300})
		return
	case externalIdentityLinksPath:
		actor, err := h.actorForRole(r, RoleCustomer)
		if err != nil {
			writeError(w, http.StatusForbidden, "authenticated customer membership is required")
			return
		}
		var input struct {
			Provider adapters.IdentityProvider `json:"provider"`
			MarketCode string `json:"market_code"`
			Locale string `json:"locale"`
			Token string `json:"token"`
		}
		if err = decodeIdentityAddressBody(w, r, &input); err != nil || len(input.Token) == 0 || len(input.Token) > 16*1024 {
			writeError(w, http.StatusBadRequest, "invalid external identity link request")
			return
		}
		verifier, ok := h.identityVerifier(input.Provider, input.MarketCode, input.Locale, "link")
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "identity provider is not configured for this market")
			return
		}
		err = h.Store.LinkExternalIdentity(r.Context(), actor, h.IdentityMarketMatrix, input.MarketCode, input.Locale, verifier, h.identityNonceStore(), input.Token)
		if err != nil {
			status := http.StatusInternalServerError
			switch {
			case errors.Is(err, ErrForbidden):
				status = http.StatusForbidden
			case errors.Is(err, ErrExternalIdentityInvalid):
				status = http.StatusUnauthorized
			case errors.Is(err, ErrIdentityNonceReplay), errors.Is(err, ErrExternalIdentityLinkedElsewhere):
				status = http.StatusConflict
			case errors.Is(err, marketconfig.ErrUnknownMarket), errors.Is(err, marketconfig.ErrUnknownCapability), errors.Is(err, marketconfig.ErrAdapterUnavailable):
				status = http.StatusServiceUnavailable
			}
			writeError(w, status, "external identity could not be linked")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]bool{"linked": true})
		return
	case externalIdentityLinksPath + "/login":
		var input struct {
			Provider adapters.IdentityProvider `json:"provider"`
			MarketCode string `json:"market_code"`
			Locale string `json:"locale"`
			Token string `json:"token"`
		}
		if err := decodeIdentityAddressBody(w, r, &input); err != nil || len(input.Token) == 0 || len(input.Token) > 16*1024 {
			writeError(w, http.StatusBadRequest, "invalid external identity login request")
			return
		}
		verifier, ok := h.identityVerifier(input.Provider, input.MarketCode, input.Locale, "login")
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "identity provider is not configured for this market")
			return
		}
		verified, err := h.Store.ResolveExternalIdentity(r.Context(), h.IdentityMarketMatrix, input.MarketCode, input.Locale, verifier, h.identityNonceStore(), input.Token)
		if err != nil {
			status := http.StatusUnauthorized
			if errors.Is(err, ErrIdentityNonceReplay) {
				status = http.StatusConflict
			}
			if errors.Is(err, marketconfig.ErrUnknownMarket) || errors.Is(err, marketconfig.ErrUnknownCapability) || errors.Is(err, marketconfig.ErrAdapterUnavailable) {
				status = http.StatusServiceUnavailable
			}
			writeError(w, status, "external identity could not be resolved")
			return
		}
		if len(h.SessionPepper) < sessionPepperMinBytes {
			writeError(w, http.StatusServiceUnavailable, "session issuance is not configured")
			return
		}
		accessTTL, refreshTTL := h.sessionTTLs()
		tokens, err := h.Store.IssueSession(r.Context(), verified, h.SessionPepper, accessTTL, refreshTTL)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not issue session")
			return
		}
		if r.Header.Get("X-Session-Transport") == "cookie" {
			if err = h.setSessionCookies(w, tokens); err != nil {
				writeError(w, http.StatusInternalServerError, "could not establish session cookies")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"session_id": tokens.SessionID, "access_expires_at": tokens.AccessExpiresAt, "refresh_expires_at": tokens.RefreshExpiresAt})
			return
		}
		writeJSON(w, http.StatusOK, tokens)
		return
	default:
		writeError(w, http.StatusNotFound, "not found")
		return
	}
}
