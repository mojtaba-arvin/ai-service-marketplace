package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/professionaloffline"
)

func (h *Handler) serveProfessionalOfflineSync(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v1/professional/offline-sync" {
		return false
	}
	if r.Method != http.MethodPost || h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "offline sync is unavailable")
		return true
	}
	keyRing := h.OfflineSyncKeyRing
	if keyRing == nil {
		var parseErr error
		keyRing, parseErr = ParseOfflineSyncKeyRing("", "", h.OfflineSyncEncryptionKey)
		if parseErr != nil {
			writeError(w, http.StatusServiceUnavailable, "offline sync encryption is not configured")
			return true
		}
	}
	if keyRing == nil || keyRing.ActiveKeyID() == "" {
		writeError(w, http.StatusServiceUnavailable, "offline sync encryption is not configured")
		return true
	}
	principal, err := h.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return true
	}
	actor, err := h.Store.ResolveActor(r.Context(), principal.IdentityID, h.DefaultTenantID, RoleProfessional)
	if err != nil {
		writeError(w, http.StatusForbidden, "active professional membership is required")
		return true
	}
	var input struct {
		Commands []professionaloffline.Command `json:"commands"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, professionaloffline.MaxQueueBytes))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid offline sync request")
		return true
	}
	if decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "request must contain one JSON object")
		return true
	}
	applier := postgresProfessionalOfflineApplier{store:h.Store,keyRing:keyRing}
	results, err := professionaloffline.SyncBatch(r.Context(), professionaloffline.Principal{
		IdentityID:principal.IdentityID,TenantID:actor.TenantID,SessionID:principal.SessionID,
	}, input.Commands, applier)
	if err != nil {
		status := offlineSyncErrorStatus(err)
		if errors.Is(err, professionaloffline.ErrInvalidCommand) || errors.Is(err, professionaloffline.ErrQueueLimit) {
			writeError(w, status, "invalid offline command batch")
		} else {
			writeError(w, status, "offline sync could not be authorized or processed")
		}
		return true
	}
	writeJSON(w, http.StatusOK, map[string]any{"results":results})
	return true
}
