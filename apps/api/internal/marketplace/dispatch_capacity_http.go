package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const dispatchCapacityPath = "/v1/operator/dispatch/capacity"

func (h *Handler) serveDispatchCapacity(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != dispatchCapacityPath {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "only GET and POST are supported")
		return true
	}
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "dispatch capacity controls are unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "active operator membership is required")
		return true
	}
	if r.Method == http.MethodGet {
		query := r.URL.Query()
		for key, values := range query {
			if key != "market_code" || len(values) != 1 {
				writeError(w, http.StatusBadRequest, "only one market_code filter is supported")
				return true
			}
		}
		scopes, listErr := h.Store.ListDispatchCapacityScopes(r.Context(), actor, query.Get("market_code"))
		switch {
		case errors.Is(listErr, ErrForbidden):
			writeError(w, http.StatusForbidden, "explicit dispatch:capacity:manage grant is required")
		case errors.Is(listErr, ErrDispatchCapacityInput):
			writeError(w, http.StatusBadRequest, "invalid market_code filter")
		case errors.Is(listErr, ErrDispatchCapacityUnavailable):
			writeError(w, http.StatusServiceUnavailable, "dispatch capacity schema has not been installed")
		case listErr != nil:
			writeError(w, http.StatusInternalServerError, "could not list dispatch capacity scopes")
		default:
			writeJSON(w, http.StatusOK, map[string]any{"scopes": scopes})
		}
		return true
	}
	var body struct {
		MarketCode string `json:"market_code"`
		CategoryID string `json:"category_id"`
		RegionCode string `json:"region_code"`
		CityCode string `json:"city_code"`
		AreaCode string `json:"area_code"`
		Open *bool `json:"open"`
		EffectiveFrom string `json:"effective_from"`
		EffectiveUntil string `json:"effective_until"`
		Reason string `json:"reason"`
		ExpectedVersion *int `json:"expected_version"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid dispatch capacity request")
		return true
	}
	start, startErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(body.EffectiveFrom))
	end, endErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(body.EffectiveUntil))
	if startErr != nil || endErr != nil || body.Open == nil || body.ExpectedVersion == nil {
		writeError(w, http.StatusBadRequest, "effective timestamps, open and expected_version are required")
		return true
	}
	scope, setErr := h.Store.SetDispatchCapacityScope(r.Context(), actor, DispatchCapacityScopeInput{
		MarketCode: body.MarketCode, CategoryID: body.CategoryID,
		RegionCode: body.RegionCode, CityCode: body.CityCode, AreaCode: body.AreaCode,
		Open: *body.Open, EffectiveFrom: start, EffectiveUntil: end,
		Reason: body.Reason, ExpectedVersion: *body.ExpectedVersion,
	})
	switch {
	case errors.Is(setErr, ErrForbidden):
		writeError(w, http.StatusForbidden, "explicit dispatch:capacity:manage grant is required")
	case errors.Is(setErr, ErrDispatchCapacityInput):
		writeError(w, http.StatusBadRequest, "invalid capacity scope, effective window, expected version or reason")
	case errors.Is(setErr, ErrDispatchCapacityVersionConflict):
		writeError(w, http.StatusConflict, "capacity scope version changed; reload before retrying")
	case errors.Is(setErr, ErrGeographyNodeUnavailable):
		writeError(w, http.StatusUnprocessableEntity, "service region, city or area is unavailable")
	case errors.Is(setErr, ErrMarketUnavailable):
		writeError(w, http.StatusNotFound, "market or service category is unavailable")
	case errors.Is(setErr, ErrDispatchCapacityUnavailable):
		writeError(w, http.StatusServiceUnavailable, "dispatch capacity schema has not been installed")
	case setErr != nil:
		writeError(w, http.StatusInternalServerError, "could not update dispatch capacity")
	default:
		status := http.StatusOK
		if scope.Version == 1 { status = http.StatusCreated }
		writeJSON(w, status, map[string]any{"scope": scope})
	}
	return true
}
