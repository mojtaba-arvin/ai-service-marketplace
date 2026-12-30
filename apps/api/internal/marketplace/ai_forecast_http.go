package marketplace

import (
	"errors"
	"net/http"
	"strings"
)

const aiProductForecastPath = "/v1/operator/ai/forecasts"

func parseAIProductForecastQuery(query map[string][]string) (AIProductForecastInput, error) {
	values := make(map[string][]string, len(query))
	for key, entries := range query {
		if key == "category_code" {
			if len(entries) != 1 {
				return AIProductForecastInput{}, ErrDispatchForecastInput
			}
			continue
		}
		values[key] = entries
	}
	input, err := parseDispatchForecastQuery(values)
	if err != nil {
		return AIProductForecastInput{}, err
	}
	return AIProductForecastInput{
		DispatchForecastInput: input,
		CategoryCode: strings.TrimSpace(categoryQueryValue(query)),
	}, nil
}

func categoryQueryValue(query map[string][]string) string {
	values := query["category_code"]
	if len(values) != 1 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func (h *Handler) serveAIProductForecasts(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != aiProductForecastPath {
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
		writeError(w, http.StatusServiceUnavailable, "AI product forecasts are unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "active operator membership is required")
		return true
	}
	input, err := parseAIProductForecastQuery(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid market, geography, category, as-of day or forecast horizon")
		return true
	}
	result, err := h.Store.QueryAIProductForecasts(r.Context(), actor, input)
	switch {
	case errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "explicit dispatch:capacity:manage grant is required")
	case errors.Is(err, ErrDispatchForecastMarketUnavailable):
		writeError(w, http.StatusNotFound, "market is not available for forecasting")
	case errors.Is(err, ErrDispatchForecastInput):
		writeError(w, http.StatusBadRequest, "invalid market, geography, category, as-of day or forecast horizon")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not build AI product forecast status")
	default:
		writeJSON(w, http.StatusOK, result)
	}
	return true
}
