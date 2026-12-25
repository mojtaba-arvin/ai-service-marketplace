package marketplace

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
)

const transactionalNotificationPreferencePath = "/v1/notification-preferences"

type transactionalNotificationPreferenceResponse struct {
	MarketID   string `json:"market_id"`
	Locale     string `json:"locale"`
	Configured bool   `json:"configured"`
	Preference *bool  `json:"preference"`
}

func exactNotificationPreferenceQuery(r *http.Request, name string) (string, bool) {
	values, ok := r.URL.Query()[name]
	if !ok || len(values) != 1 {
		return "", false
	}
	value := strings.TrimSpace(values[0])
	return value, value != ""
}

func (h *Handler) notificationPreferenceActor(r *http.Request) (Actor, error) {
	actor, err := h.actorForRole(r, RoleCustomer)
	if err == nil {
		return actor, nil
	}
	if errors.Is(err, ErrSessionInvalid) {
		return Actor{}, err
	}
	if !errors.Is(err, ErrMembershipNotFound) && !errors.Is(err, ErrForbidden) {
		return Actor{}, err
	}
	return h.actorForRole(r, RoleProfessional)
}

func (h *Handler) serveNotificationPreferences(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	if path != transactionalNotificationPreferencePath {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.Header().Set("Allow", "GET, PUT")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	if h.NotificationPreferences == nil {
		writeError(w, http.StatusServiceUnavailable, "notification preferences are unavailable")
		return true
	}
	actor, err := h.notificationPreferenceActor(r)
	if err != nil {
		if errors.Is(err, ErrSessionInvalid) {
			writeError(w, http.StatusUnauthorized, "authentication is required")
		} else if errors.Is(err, ErrMembershipNotFound) || errors.Is(err, ErrForbidden) {
			writeError(w, http.StatusForbidden, "active customer or professional membership is required")
		} else {
			writeError(w, http.StatusInternalServerError, "notification preference actor could not be resolved")
		}
		return true
	}

	var marketID, locale string
	var enabled bool
	switch r.Method {
	case http.MethodGet:
		var ok bool
		marketID, ok = exactNotificationPreferenceQuery(r, "market_id")
		if !ok {
			writeError(w, http.StatusBadRequest, "market_id and locale are required")
			return true
		}
		locale, ok = exactNotificationPreferenceQuery(r, "locale")
		if !ok {
			writeError(w, http.StatusBadRequest, "market_id and locale are required")
			return true
		}
	case http.MethodPut:
		var input struct {
			MarketID string `json:"market_id"`
			Locale   string `json:"locale"`
			Enabled  *bool  `json:"enabled"`
		}
		if err = decodeIdentityAddressBody(w, r, &input); err != nil || input.Enabled == nil {
			writeError(w, http.StatusBadRequest, "market_id, locale, and enabled are required")
			return true
		}
		marketID, locale, enabled = strings.TrimSpace(input.MarketID), strings.TrimSpace(input.Locale), *input.Enabled
	}
	if marketID == "" || locale == "" {
		writeError(w, http.StatusBadRequest, "market_id and locale are required")
		return true
	}
	if err = h.NotificationPreferences.ValidateTransactionalScope(r.Context(), marketID, locale); err != nil {
		if errors.Is(err, notifications.ErrPreferenceScopeInvalid) {
			writeError(w, http.StatusUnprocessableEntity, "locale must equal the market's configured default locale")
		} else {
			writeError(w, http.StatusInternalServerError, "notification preference scope could not be validated")
		}
		return true
	}
	if r.Method == http.MethodPut {
		err = h.NotificationPreferences.SetTransactionalEnabled(
			r.Context(), actor.TenantID, actor.SubjectID, string(actor.Role), marketID, locale, enabled,
		)
		if err != nil {
			if errors.Is(err, notifications.ErrPreferenceMembershipUnavailable) || errors.Is(err, ErrForbidden) {
				writeError(w, http.StatusForbidden, "active customer or professional membership is required")
			} else if errors.Is(err, notifications.ErrPreferenceScopeInvalid) {
				writeError(w, http.StatusUnprocessableEntity, "locale must equal the market's configured default locale")
			} else {
				writeError(w, http.StatusInternalServerError, "notification preference could not be saved")
			}
			return true
		}
	}
	current, configured, err := h.NotificationPreferences.CurrentTransactionalEnabled(
		r.Context(), actor.TenantID, actor.SubjectID, marketID, locale,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "notification preference could not be loaded")
		return true
	}
	response := transactionalNotificationPreferenceResponse{
		MarketID: marketID, Locale: locale, Configured: configured,
	}
	if configured {
		response.Preference = &current
	}
	writeJSON(w, http.StatusOK, response)
	return true
}
