package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const dispatchStrategyConfigPath = "/v1/operator/dispatch/strategies"

func (h *Handler) serveDispatchStrategy(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != dispatchStrategyConfigPath {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeError(w, http.StatusMethodNotAllowed, "only GET and POST are supported")
		return true
	}
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "dispatch strategy configuration is unavailable")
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
			if (key != "market_code" && key != "category_id") || len(values) != 1 {
				writeError(w, http.StatusBadRequest, "only one market_code and category_id filter are supported")
				return true
			}
		}
		marketCode := strings.TrimSpace(query.Get("market_code"))
		categoryID := strings.TrimSpace(query.Get("category_id"))
		if marketCode == "" || categoryID == "" {
			writeError(w, http.StatusBadRequest, "market_code and category_id are required")
			return true
		}
		config, getErr := h.Store.GetActiveDispatchStrategyConfig(r.Context(), actor, marketCode, categoryID)
		switch {
		case errors.Is(getErr, ErrForbidden):
			writeError(w, http.StatusForbidden, "operator order:assign grant is required")
		case errors.Is(getErr, ErrDispatchStrategyConfig):
			writeError(w, http.StatusBadRequest, "invalid dispatch strategy scope")
		case errors.Is(getErr, ErrDispatchStrategyConfigNotFound):
			writeError(w, http.StatusNotFound, "active dispatch strategy configuration not found")
		case getErr != nil:
			writeError(w, http.StatusInternalServerError, "could not load dispatch strategy configuration")
		default:
			writeJSON(w, http.StatusOK, map[string]any{"config": config})
		}
		return true
	}
	var body struct {
		MarketCode string `json:"market_code"`
		CategoryID string `json:"category_id"`
		StrategyType DispatchStrategyType `json:"strategy_type"`
		FanoutLimit int `json:"fanout_limit"`
		OfferTTLSeconds int `json:"offer_ttl_seconds"`
		CustomerChoiceTTLSeconds int `json:"customer_choice_ttl_seconds"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid dispatch strategy configuration")
		return true
	}
	config, setErr := h.Store.SetDispatchStrategyConfig(r.Context(), actor, DispatchStrategyConfigInput{
		MarketCode: body.MarketCode,
		CategoryID: body.CategoryID,
		StrategyType: body.StrategyType,
		FanoutLimit: body.FanoutLimit,
		OfferTTLSeconds: body.OfferTTLSeconds,
		CustomerChoiceTTLSeconds: body.CustomerChoiceTTLSeconds,
	})
	switch {
	case errors.Is(setErr, ErrForbidden):
		writeError(w, http.StatusForbidden, "operator order:assign grant is required")
	case errors.Is(setErr, ErrDispatchStrategyConfig):
		writeError(w, http.StatusBadRequest, "invalid dispatch strategy configuration or inactive market/category")
	case setErr != nil:
		writeError(w, http.StatusInternalServerError, "could not save dispatch strategy configuration")
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"config": config})
	}
	return true
}
