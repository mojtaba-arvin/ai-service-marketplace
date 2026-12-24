package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const platformMarketTrafficClassPrefix = "/v1/platform/markets/"

type marketTrafficClassResponse struct {
	MarketCode   string  `json:"market_code"`
	TrafficClass *string `json:"traffic_class"`
}

func (h *Handler) platformMarketConfigActor(r *http.Request) (Actor, error) {
	principal, err := h.principal(r)
	if err != nil {
		return Actor{}, ErrSessionInvalid
	}
	if h.TestMode {
		return Actor{SubjectID: principal.IdentityID, TenantID: platformTenantID, Role: RoleOperator}, nil
	}
	if h.Store == nil {
		return Actor{}, ErrSessionInvalid
	}
	return h.Store.ResolveActor(r.Context(), principal.IdentityID, platformTenantID, RoleOperator)
}

// servePlatformMarketTrafficClass exposes the platform-owned, one-time traffic
// classification operation. Tenant-scoped operators never receive this route's
// authority; the store rechecks the market:configure grant inside its transaction.
func (h *Handler) servePlatformMarketTrafficClass(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, platformMarketTrafficClassPrefix) {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	remainder := strings.TrimPrefix(r.URL.Path, platformMarketTrafficClassPrefix)
	parts := strings.Split(remainder, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] != "traffic-class" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return true
	}
	actor, err := h.platformMarketConfigActor(r)
	if err != nil {
		writeMarketTrafficClassError(w, err)
		return true
	}
	if r.Method == http.MethodGet {
		trafficClass, getErr := h.Store.GetMarketTrafficClass(r.Context(), actor, parts[0])
		if getErr != nil {
			writeMarketTrafficClassError(w, getErr)
			return true
		}
		marketCode, normalizeErr := normalizeProviderMarketCode(parts[0])
		if normalizeErr != nil {
			writeMarketTrafficClassError(w, normalizeErr)
			return true
		}
		writeJSON(w, http.StatusOK, marketTrafficClassResponse{MarketCode: marketCode, TrafficClass: trafficClass})
		return true
	}

	var input struct {
		TrafficClass string `json:"traffic_class"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid market traffic-class request")
		return true
	}
	var trailing any
	if err = decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid market traffic-class request")
		return true
	}
	trafficClass := strings.TrimSpace(input.TrafficClass)
	if err = h.Store.SetMarketTrafficClass(r.Context(), actor, parts[0], trafficClass); err != nil {
		writeMarketTrafficClassError(w, err)
		return true
	}
	marketCode, normalizeErr := normalizeProviderMarketCode(parts[0])
	if normalizeErr != nil {
		writeMarketTrafficClassError(w, normalizeErr)
		return true
	}
	writeJSON(w, http.StatusOK, marketTrafficClassResponse{MarketCode: marketCode, TrafficClass: &trafficClass})
	return true
}

func writeMarketTrafficClassError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSessionInvalid):
		writeError(w, http.StatusUnauthorized, "authentication required")
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrMembershipNotFound):
		writeError(w, http.StatusForbidden, "platform market configuration permission required")
	case errors.Is(err, ErrInvalidProviderMarketCode):
		writeError(w, http.StatusBadRequest, "invalid market code")
	case errors.Is(err, ErrInvalidTrafficClass):
		writeError(w, http.StatusUnprocessableEntity, "traffic_class must be production, demo, or test")
	case errors.Is(err, ErrMarketUnavailable):
		writeError(w, http.StatusNotFound, "market not found")
	case errors.Is(err, ErrTrafficClassImmutable):
		writeError(w, http.StatusConflict, "market traffic_class is immutable once configured")
	default:
		writeError(w, http.StatusInternalServerError, "could not process market traffic-class request")
	}
}
