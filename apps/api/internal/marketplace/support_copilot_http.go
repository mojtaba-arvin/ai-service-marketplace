package marketplace

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/supportcopilot"
)

const supportCopilotCasePrefix = "/v1/support/cases/"

func (h *Handler) serveSupportCopilot(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, supportCopilotCasePrefix) {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, supportCopilotCasePrefix), "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] != "copilot" || parts[2] != "suggestion" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	caseID := strings.TrimSpace(parts[0])
	if len(caseID) > 200 || caseID == "." || caseID == ".." {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h == nil || h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "support copilot is unavailable")
		return true
	}
	principal, err := h.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return true
	}
	if principal.SessionID == "test-session" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	actor, err := h.Store.ResolveActor(r.Context(), principal.IdentityID, h.DefaultTenantID, RoleSupport)
	if err != nil {
		writeError(w, http.StatusForbidden, "active support membership is required")
		return true
	}
	service := h.SupportCopilot
	if service == nil {
		service = &supportcopilot.Service{
			Repository: SupportCopilotRepository{Store: h.Store},
			Policy: supportcopilot.DisabledInferencePolicy{},
		}
	}
	suggestion, err := service.Suggest(r.Context(), supportcopilot.Actor{
		TenantID: actor.TenantID, IdentityID: actor.SubjectID,
	}, caseID)
	if err != nil {
		switch {
		case errors.Is(err, supportcopilot.ErrInvalidInput):
			writeError(w, http.StatusBadRequest, "invalid support copilot request")
		case errors.Is(err, supportcopilot.ErrForbidden):
			writeError(w, http.StatusForbidden, "support case access is not permitted")
		case errors.Is(err, supportcopilot.ErrNotFound):
			writeError(w, http.StatusNotFound, "support case not found")
		default:
			writeError(w, http.StatusServiceUnavailable, "support copilot is unavailable")
		}
		return true
	}
	writeJSON(w, http.StatusOK, suggestion)
	return true
}
