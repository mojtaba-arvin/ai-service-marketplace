package marketplace

import (
	"net/http"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
)

const transactionalNotificationPreferencePath = "/v1/notification-preferences"

type transactionalNotificationPreferenceResponse struct {
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	Configured bool `json:"configured"`
	Enabled *bool `json:"enabled,omitempty"`
}

func (h *Handler) serveNotificationPreferences(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	if path != transactionalNotificationPreferencePath {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "notification preferences are unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleCustomer)
	if err != nil {
		actor, err = h.actorForRole(r, RoleProfessional)
	}
	if err != nil {
		writeError(w, http.StatusForbidden, "active customer or professional membership is required")
		return true
	}

	var marketID, locale string
	var enabled bool
	switch r.Method {
	case http.MethodGet:
		marketID = strings.TrimSpace(r.URL.Query().Get("market_id"))
		locale = strings.TrimSpace(r.URL.Query().Get("locale"))
	case http.MethodPut:
		var input struct {
			MarketID string `json:"market_id"`
			Locale string `json:"locale"`
			Enabled *bool `json:"enabled"`
		}
		if err = decodeIdentityAddressBody(w, r, &input); err != nil || input.Enabled == nil {
			writeError(w, http.StatusBadRequest, "market_id, locale, and enabled are required")
			return true
		}
		marketID, locale, enabled = strings.TrimSpace(input.MarketID), strings.TrimSpace(input.Locale), *input.Enabled
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	if marketID == "" || locale == "" {
		writeError(w, http.StatusBadRequest, "market_id and locale are required")
		return true
	}
	if _, err = marketconfig.Load(r.Context(), h.Store.DB, marketID, locale); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "an enabled market and exact locale are required")
		return true
	}

	preferences := notifications.NewPostgresTransactionalPreferenceStore(h.Store.DB)
	if r.Method == http.MethodPut {
		if err = preferences.SetTransactionalEnabled(r.Context(), actor.TenantID, actor.SubjectID, marketID, locale, enabled); err != nil {
			if err == notifications.ErrPreferenceMembershipUnavailable {
				writeError(w, http.StatusForbidden, "active customer or professional membership is required")
			} else {
				writeError(w, http.StatusInternalServerError, "notification preference could not be saved")
			}
			return true
		}
	}
	current, configured, err := preferences.CurrentTransactionalEnabled(r.Context(), actor.TenantID, actor.SubjectID, marketID, locale)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "notification preference could not be loaded")
		return true
	}
	response := transactionalNotificationPreferenceResponse{MarketID: marketID, Locale: locale, Configured: configured}
	if configured {
		response.Enabled = &current
	}
	status := http.StatusOK
	if r.Method == http.MethodPut {
		status = http.StatusOK
	}
	writeJSON(w, status, response)
	return true
}
