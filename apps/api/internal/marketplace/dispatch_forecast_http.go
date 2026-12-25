package marketplace

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const dispatchForecastPath = "/v1/operator/dispatch/forecast"

func parseDispatchForecastQuery(query url.Values) (DispatchForecastInput, error) {
	allowed := map[string]bool{
		"market_code": true, "region_code": true, "city_code": true,
		"area_code": true, "as_of_day": true, "horizon_days": true,
	}
	for key, values := range query {
		if !allowed[key] || len(values) != 1 {
			return DispatchForecastInput{}, ErrDispatchForecastInput
		}
	}
	asOfDay, parseErr := time.Parse("2006-01-02", strings.TrimSpace(query.Get("as_of_day")))
	horizonDays, horizonErr := strconv.Atoi(strings.TrimSpace(query.Get("horizon_days")))
	if parseErr != nil || horizonErr != nil {
		return DispatchForecastInput{}, ErrDispatchForecastInput
	}
	return normalizeDispatchForecastInput(DispatchForecastInput{
		MarketCode: query.Get("market_code"), RegionCode: query.Get("region_code"),
		CityCode: query.Get("city_code"), AreaCode: query.Get("area_code"),
		AsOfDay: asOfDay, HorizonDays: horizonDays,
	})
}

func (h *Handler) serveDispatchForecast(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != dispatchForecastPath {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "only GET is supported")
		return true
	}
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "dispatch forecast is unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "active operator membership is required")
		return true
	}
	input, err := parseDispatchForecastQuery(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid market, geography, as-of day or forecast horizon")
		return true
	}
	result, err := h.Store.QueryDispatchSupplyForecast(r.Context(), actor, input)
	switch {
	case errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "explicit dispatch:capacity:manage grant is required")
	case errors.Is(err, ErrDispatchForecastMarketUnavailable):
		writeError(w, http.StatusNotFound, "market is not available for dispatch forecasting")
	case errors.Is(err, ErrDispatchForecastInput):
		writeError(w, http.StatusBadRequest, "invalid market, geography, as-of day or forecast horizon")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not build regional dispatch forecast")
	default:
		writeJSON(w, http.StatusOK, result)
	}
	return true
}