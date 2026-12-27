package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const dispatchRankingConfigPath = "/v1/operator/dispatch/ranking"

func (h *Handler) serveDispatchRanking(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != dispatchRankingConfigPath {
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
		writeError(w, http.StatusServiceUnavailable, "dispatch ranking configuration is unavailable")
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
		config, getErr := h.Store.GetActiveDispatchRankingConfig(r.Context(), actor, marketCode, categoryID)
		switch {
		case errors.Is(getErr, ErrForbidden):
			writeError(w, http.StatusForbidden, "operator order:assign grant is required")
		case errors.Is(getErr, ErrDispatchRankingConfig):
			writeError(w, http.StatusBadRequest, "invalid dispatch ranking scope")
		case errors.Is(getErr, ErrDispatchRankingConfigNotFound):
			writeError(w, http.StatusNotFound, "active dispatch ranking configuration not found")
		case getErr != nil:
			writeError(w, http.StatusInternalServerError, "could not load dispatch ranking configuration")
		default:
			writeJSON(w, http.StatusOK, map[string]any{"config": config})
		}
		return true
	}

	var body DispatchRankingConfigInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid dispatch ranking configuration")
		return true
	}
	config, setErr := h.Store.SetDispatchRankingConfig(r.Context(), actor, body)
	switch {
	case errors.Is(setErr, ErrForbidden):
		writeError(w, http.StatusForbidden, "operator order:assign grant is required")
	case errors.Is(setErr, ErrDispatchRankingConfig):
		writeError(w, http.StatusBadRequest, "invalid dispatch ranking configuration or inactive market/category")
	case setErr != nil:
		writeError(w, http.StatusInternalServerError, "could not save dispatch ranking configuration")
	default:
		writeJSON(w, http.StatusCreated, map[string]any{"config": config})
	}
	return true
}
