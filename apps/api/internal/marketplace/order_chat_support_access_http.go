package marketplace

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const orderChatSupportAccessPath = "/v1/operator/orders/"

type orderChatSupportAccessGrantRequest struct {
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
	suffix := strings.Trim(strings.TrimPrefix(r.URL.Path, orderChatSupportAccessPath), "/")
	parts := strings.Split(suffix, "/")
	isGrantPath := len(parts) == 3 && parts[0] != "" && parts[1] == "chat" && parts[2] == "support-access"
	isRevokePath := len(parts) == 5 && parts[0] != "" && parts[1] == "chat" &&
		parts[2] == "support-access" && parts[3] != "" && parts[4] == "revoke"
	if !isGrantPath && !isRevokePath {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not supported")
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
	orderID := parts[0]
	if isGrantPath {
		var request orderChatSupportAccessGrantRequest
		if err := decodeOrderChatSupportAccessJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid order chat support access grant")
			return true
		}
		grant, replayed, err := h.Store.GrantOrderChatSupportAccess(r.Context(), actor, OrderChatSupportAccessGrantInput{
			OrderID: orderID, SupportIdentityID: request.SupportIdentityID,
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

	var request orderChatSupportAccessRevokeRequest
	if err := decodeOrderChatSupportAccessJSON(r, &request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid order chat support access revocation")
		return true
	}
	grant, replayed, err := h.Store.RevokeOrderChatSupportAccess(r.Context(), actor, OrderChatSupportAccessRevokeInput{
		OrderID: orderID, GrantID: parts[3], ReasonCode: request.ReasonCode,
		IdempotencyKey: r.Header.Get("Idempotency-Key"),
	})
	if err != nil {
		writeOrderChatSupportAccessError(w, err)
		return true
	}
	writeJSON(w, http.StatusOK, map[string]any{"grant": grant, "replayed": replayed})
	return true
}

func decodeOrderChatSupportAccessJSON(r *http.Request, target any) error {
	if r == nil || r.Body == nil || target == nil {
		return errors.New("request body is required")
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 16*1024+1))
	if err != nil {
		return err
	}
	if len(data) > 16*1024 {
		return errors.New("request body exceeds 16 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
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
	case errors.Is(err, ErrOrderChatSupportAccessUnavailable):
		writeError(w, http.StatusServiceUnavailable, "order chat support access is unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "order chat support access operation failed")
	}
}
