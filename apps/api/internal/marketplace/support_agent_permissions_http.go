package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const supportAgentPermissionsPath = "/v1/operator/support-agent-permissions"

func (h *Handler) serveSupportAgentPermissions(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	if path != supportAgentPermissionsPath && !strings.HasPrefix(path, supportAgentPermissionsPath+"/") {
		return false
	}
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "support-agent permissions are unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "operator membership is required")
		return true
	}

	if r.Method == http.MethodGet && path == supportAgentPermissionsPath {
		grants, listErr := h.Store.ListSupportAgentActionGrants(r.Context(), actor)
		if errors.Is(listErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "operator permission-management grant is required")
			return true
		}
		if listErr != nil {
			writeError(w, http.StatusInternalServerError, "could not list support-agent permissions")
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
		return true
	}

	if r.Method == http.MethodPost && path == supportAgentPermissionsPath+"/grants" {
		var input struct {
			IdentityID string `json:"identity_id"`
			Action string `json:"action"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, "invalid support-agent grant request")
			return true
		}
		grant, grantErr := h.Store.GrantSupportAgentAction(r.Context(), actor, input.IdentityID, Action(input.Action), input.Reason)
		switch {
		case errors.Is(grantErr, ErrForbidden):
			writeError(w, http.StatusForbidden, "explicit permission-manager authority and an active same-tenant support agent are required")
		case errors.Is(grantErr, ErrSupportAgentGrantInput):
			writeError(w, http.StatusBadRequest, "invalid support-agent grant fields or action")
		case errors.Is(grantErr, ErrSupportAgentGrantExists):
			writeError(w, http.StatusConflict, "an active grant for this support agent and action already exists")
		case grantErr != nil:
			writeError(w, http.StatusInternalServerError, "could not grant support-agent permission")
		default:
			writeJSON(w, http.StatusCreated, map[string]any{"grant": grant})
		}
		return true
	}

	if r.Method == http.MethodPost && strings.HasPrefix(path, supportAgentPermissionsPath+"/grants/") && strings.HasSuffix(path, "/revoke") {
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) != 6 || parts[4] == "" || parts[5] != "revoke" {
			writeError(w, http.StatusNotFound, "not found")
			return true
		}
		var input struct {
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, "invalid support-agent revocation request")
			return true
		}
		grant, revokeErr := h.Store.RevokeSupportAgentAction(r.Context(), actor, parts[4], input.Reason)
		switch {
		case errors.Is(revokeErr, ErrForbidden):
			writeError(w, http.StatusForbidden, "explicit permission-manager authority is required; self-revocation is not allowed")
		case errors.Is(revokeErr, ErrSupportAgentGrantInput):
			writeError(w, http.StatusBadRequest, "a non-empty revocation reason is required")
		case errors.Is(revokeErr, ErrSupportAgentGrantNotFound):
			writeError(w, http.StatusNotFound, "support-agent permission grant not found")
		case revokeErr != nil:
			writeError(w, http.StatusInternalServerError, "could not revoke support-agent permission")
		default:
			writeJSON(w, http.StatusOK, map[string]any{"grant": grant})
		}
		return true
	}

	writeError(w, http.StatusNotFound, "not found")
	return true
}
