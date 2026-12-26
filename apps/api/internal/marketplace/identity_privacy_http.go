package marketplace

import (
	"errors"
	"net/http"
	"strings"
)

func (h *Handler) serveIdentityPrivacy(w http.ResponseWriter, r *http.Request) bool {
	const prefix = "/v1/auth/privacy/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		return false
	}
	if h.Store == nil || h.Privacy == nil || h.Privacy.Store == nil || h.Privacy.Store != h.Store {
		writeError(w, http.StatusServiceUnavailable, "privacy service is not configured")
		return true
	}
	principal, err := h.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return true
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if r.Method == http.MethodPost && len(parts) == 1 && (parts[0] == "exports" || parts[0] == "deletions") {
		if r.ContentLength != 0 {
			writeError(w, http.StatusBadRequest, "request body is not accepted")
			return true
		}
		idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if len(idempotencyKey) < 8 || len(idempotencyKey) > 200 {
			writeError(w, http.StatusBadRequest, "a bounded Idempotency-Key header is required")
			return true
		}
		var request PrivacyRequest
		if parts[0] == "exports" {
			request, err = h.Privacy.RequestExport(r.Context(), principal.IdentityID, idempotencyKey)
		} else {
			request, err = h.Privacy.RequestDeletion(r.Context(), principal.IdentityID, idempotencyKey)
		}
		if err != nil && !errors.Is(err, ErrPrivacyExportIncomplete) && !errors.Is(err, ErrPrivacyDeletionIncomplete) {
			switch {
			case errors.Is(err, ErrPrivacyRequestConflict):
				writeError(w, http.StatusConflict, "idempotency key was already used for a different request")
			case errors.Is(err, ErrPrivacyPolicyMissing), errors.Is(err, ErrPrivacyAdapterMissing):
				writeError(w, http.StatusServiceUnavailable, "required privacy policy or provider capability is not configured")
			default:
				writeError(w, http.StatusInternalServerError, "privacy request could not be persisted")
			}
			return true
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"request": request})
		return true
	}
	if r.Method == http.MethodGet && len(parts) == 2 && parts[0] == "requests" && parts[1] != "" {
		request, getErr := h.Store.GetPrivacyRequest(r.Context(), principal.IdentityID, parts[1])
		if errors.Is(getErr, ErrPrivacyRequestNotFound) {
			writeError(w, http.StatusNotFound, "privacy request not found")
		} else if getErr != nil {
			writeError(w, http.StatusInternalServerError, "privacy request could not be read")
		} else {
			writeJSON(w, http.StatusOK, map[string]any{"request": request})
		}
		return true
	}
	if r.Method == http.MethodGet && len(parts) == 2 && parts[0] == "exports" && parts[1] != "" {
		payload, downloadErr := h.Privacy.DownloadExport(r.Context(), principal.IdentityID, parts[1])
		if errors.Is(downloadErr, ErrPrivacyRequestNotFound) {
			writeError(w, http.StatusNotFound, "privacy export not found")
			return true
		}
		if errors.Is(downloadErr, ErrPrivacyExportIncomplete) {
			writeError(w, http.StatusConflict, "privacy export is incomplete, expired, or unavailable")
			return true
		}
		if errors.Is(downloadErr, ErrPrivacyPolicyMissing) {
			writeError(w, http.StatusServiceUnavailable, "private encrypted export storage is not configured")
			return true
		}
		if downloadErr != nil {
			writeError(w, http.StatusInternalServerError, "privacy export could not be retrieved")
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="privacy-export.json"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
		return true
	}
	writeError(w, http.StatusNotFound, "not found")
	return true
}
