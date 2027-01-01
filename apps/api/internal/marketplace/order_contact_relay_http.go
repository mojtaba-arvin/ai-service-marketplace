package marketplace

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

func (h *Handler) serveOrderContactRelay(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/v1/orders/") {
		return false
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/orders/"), "/"), "/")
	if len(parts) < 3 || parts[0] == "" || parts[1] != "contact-relay" || parts[2] != "sessions" {
		return false
	}
	orderID := parts[0]
	if len(parts) == 3 && r.Method == http.MethodPost {
		h.startOrderContactRelay(w, r, orderID)
		return true
	}
	if len(parts) == 5 && parts[3] != "" && (parts[4] == "revoke" || parts[4] == "abuse") && r.Method == http.MethodPost {
		if parts[4] == "revoke" {
			h.revokeOrderContactRelay(w, r, orderID, parts[3])
		} else {
			h.reportOrderContactRelayAbuse(w, r, orderID, parts[3])
		}
		return true
	}
	if len(parts) == 3 || len(parts) == 5 {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	return false
}

func (h *Handler) orderContactRelayPrincipal(r *http.Request) (contact.Principal, error) {
	if h.ContactRelay == nil || h.DefaultTenantID == "" {
		return contact.Principal{}, contact.ErrUnavailable
	}
	principal, err := h.principal(r)
	if err != nil || principal.IdentityID == "" {
		return contact.Principal{}, ErrSessionInvalid
	}
	return contact.Principal{TenantID: h.DefaultTenantID, IdentityID: principal.IdentityID}, nil
}

func (h *Handler) startOrderContactRelay(w http.ResponseWriter, r *http.Request, orderID string) {
	principal, err := h.orderContactRelayPrincipal(r)
	if err != nil {
		if errors.Is(err, ErrSessionInvalid) {
			writeError(w, http.StatusUnauthorized, "authentication required")
		} else {
			writeError(w, http.StatusServiceUnavailable, "contact relay unavailable")
		}
		return
	}
	var input struct {
		Channel        string `json:"channel"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid contact relay request")
		return
	}
	session, replayed, err := h.ContactRelay.Start(r.Context(), principal, orderID, contact.Channel(input.Channel), input.IdempotencyKey)
	if err != nil {
		writeOrderContactRelayError(w, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"session": orderContactRelaySessionResponse(session),
		"replayed": replayed,
	})
}

func (h *Handler) revokeOrderContactRelay(w http.ResponseWriter, r *http.Request, orderID, sessionID string) {
	principal, err := h.orderContactRelayPrincipal(r)
	if err != nil {
		if errors.Is(err, ErrSessionInvalid) {
			writeError(w, http.StatusUnauthorized, "authentication required")
		} else {
			writeError(w, http.StatusServiceUnavailable, "contact relay unavailable")
		}
		return
	}
	var input struct {
		ReasonCode string `json:"reason_code"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid contact relay revocation request")
		return
	}
	if err := h.ContactRelay.Revoke(r.Context(), principal, orderID, sessionID, input.ReasonCode); err != nil {
		writeOrderContactRelayError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

func (h *Handler) reportOrderContactRelayAbuse(w http.ResponseWriter, r *http.Request, orderID, sessionID string) {
	principal, err := h.orderContactRelayPrincipal(r)
	if err != nil {
		if errors.Is(err, ErrSessionInvalid) {
			writeError(w, http.StatusUnauthorized, "authentication required")
		} else {
			writeError(w, http.StatusServiceUnavailable, "contact relay unavailable")
		}
		return
	}
	var input struct {
		ReasonCode string `json:"reason_code"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid contact relay abuse report")
		return
	}
	if err := h.ContactRelay.ReportAbuse(r.Context(), principal, orderID, sessionID, input.ReasonCode); err != nil {
		writeOrderContactRelayError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "reported"})
}

func orderContactRelaySessionResponse(session contact.Session) map[string]any {
	return map[string]any{
		"id": session.ID,
		"order_id": session.OrderID,
		"state": string(session.State),
		"channel": string(session.Channel),
		"masked_address": session.MaskedAddress,
		"policy_version": session.PolicyVersion,
		"retention_policy_version": session.RetentionPolicyVersion,
		"created_at": session.CreatedAt,
		"expires_at": session.ExpiresAt,
		"retain_until": session.RetainUntil,
	}
}

func writeOrderContactRelayError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, contact.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid contact relay request")
	case errors.Is(err, contact.ErrForbidden):
		writeError(w, http.StatusNotFound, "order contact relay unavailable")
	case errors.Is(err, contact.ErrConsentRequired):
		writeError(w, http.StatusConflict, "current participant consent is required")
	case errors.Is(err, contact.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, "contact relay rate limit exceeded")
	case errors.Is(err, contact.ErrActiveSessionLimit):
		writeError(w, http.StatusConflict, "active contact relay session limit reached")
	case errors.Is(err, contact.ErrConflict):
		writeError(w, http.StatusConflict, "contact relay state conflict")
	case errors.Is(err, contact.ErrProviderUnavailable):
		writeError(w, http.StatusServiceUnavailable, "contact relay provider unavailable")
	case errors.Is(err, contact.ErrDisclosureUnavailable), errors.Is(err, contact.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "contact relay unavailable")
	default:
		writeError(w, http.StatusServiceUnavailable, "contact relay unavailable")
	}
}
