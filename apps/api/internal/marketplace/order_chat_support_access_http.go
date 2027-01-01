package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const orderChatSupportAccessPath = "/v1/operator/order-chat-support-access"

type orderChatSupportAccessGrantRequest struct {
	OrderID           string    `json:"order_id"`
	SupportIdentityID string    `json:"support_identity_id"`
	AccessLevel       string    `json:"access_level"`
	ReasonCode        string    `json:"reason_code"`
	ExpiresAt         time.Time `json:"expires_at"`
}

type orderChatSupportAccessRevokeRequest struct {
	ReasonCode string `json:"reason_code"`
}

func (h *Handler) serveOrderChatSupportAccess(w http.ResponseWriter, r *http.Request) bool {
	if r == nil || !strings.HasPrefix(r.URL.Path, orderChatSupportAccessPath) {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "order chat support access is unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "active operator membership is required")
		return true
	}

	suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, orderChatSupportAccessPath), "/")
	parts := strings.Split(suffix, "/")
	if len(parts) == 1 && parts[0] == "grants" && r.Method == http.MethodPost {
		var request orderChatSupportAccessGrantRequest
		if err := decodeOrderChatSupportAccessJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid order chat support access grant")
			return true
		}
		grant, replayed, err := h.Store.GrantOrderChatSupportAccess(r.Context(), actor, OrderChatSupportAccessGrantInput{
			OrderID: request.OrderID, SupportIdentityID: request.SupportIdentityID,
			AccessLevel: request.AccessLevel, ReasonCode: request.ReasonCode,
			ExpiresAt: request.ExpiresAt.UTC(), IdempotencyKey: r.Header.Get("Idempotency-Key"),
		})
		if err != nil {
			writeOrderChatSupportAccessError(w, err)
			return true
		}
		status := http.StatusCreated
		if replayed {
			status = http.StatusOK
		}
		writeJSON(w, status, map[string]any{"grant": grant, "replayed": replayed})
		return true
	}
	if len(parts) == 3 && parts[0] == "grants" && parts[1] != "" && parts[2] == "revoke" && r.Method == http.MethodPost {
		var request orderChatSupportAccessRevokeRequest
		if err := decodeOrderChatSupportAccessJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid order chat support access revocation")
			return true
		}
		grant, replayed, err := h.Store.RevokeOrderChatSupportAccess(r.Context(), actor, OrderChatSupportAccessRevokeInput{
			GrantID: parts[1], ReasonCode: request.ReasonCode, IdempotencyKey: r.Header.Get("Idempotency-Key"),
		})
		if err != nil {
			writeOrderChatSupportAccessError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"grant": grant, "replayed": replayed})
		return true
	}
	writeError(w, http.StatusMethodNotAllowed, "method or route not supported")
	return true
}

func decodeOrderChatSupportAccessJSON(r *http.Request, target any) error {
	if r == nil || r.Body == nil || target == nil {
		return errors.New("request body is required")
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("request must contain exactly one JSON value")
	}
	return nil
}

func writeOrderChatSupportAccessError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrOrderChatSupportAccessInvalid):
		writeError(w, http.StatusBadRequest, "invalid order chat support access input")
	case errors.Is(err, ErrOrderChatSupportAccessNotFound):
		writeError(w, http.StatusNotFound, "order chat support access grant not found")
	case errors.Is(err, ErrOrderChatSupportAccessConflict), errors.Is(err, ErrOrderChatSupportAccessAlreadyRevoked):
		writeError(w, http.StatusConflict, "order chat support access grant conflicts with existing state")
	case errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "explicit operator support-access authority is required")
	case errors.Is(err, ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "order chat support access is unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "order chat support access operation failed")
	}
}
