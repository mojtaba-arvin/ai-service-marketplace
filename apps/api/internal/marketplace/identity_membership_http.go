package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const identityMembershipsPath = "/v1/operator/identity-memberships"

func decodeIdentityMembershipBody(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("request must contain one JSON object")
	}
	return nil
}

func writeIdentityMembershipError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrMembershipSelfTarget), errors.Is(err, ErrMembershipOperatorRoleProtected):
		writeError(w, http.StatusForbidden, "explicit same-tenant identity membership manager authority is required")
	case errors.Is(err, ErrMembershipNotFound), errors.Is(err, ErrMembershipTargetNotFound):
		writeError(w, http.StatusNotFound, "identity membership or target identity not found")
	case errors.Is(err, ErrMembershipVersionConflict), errors.Is(err, ErrMembershipIdempotencyConflict), errors.Is(err, ErrMembershipStateConflict), errors.Is(err, ErrLastActiveOperator):
		writeError(w, http.StatusConflict, "identity membership state or version conflict")
	default:
		writeError(w, http.StatusInternalServerError, "identity membership operation failed")
	}
}

func (h *Handler) serveIdentityMemberships(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	if path != identityMembershipsPath && !strings.HasPrefix(path, identityMembershipsPath+"/") {
		return false
	}
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "identity memberships are unavailable")
		return true
	}
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "active operator membership is required")
		return true
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && r.Method == http.MethodGet {
		items, listErr := h.Store.ListIdentityMemberships(r.Context(), actor)
		if listErr != nil {
			writeIdentityMembershipError(w, listErr)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"memberships": items})
		return true
	}
	if len(parts) == 4 && parts[3] == "grants" && r.Method == http.MethodPost {
		var input struct {
			IdentityID string `json:"identity_id"`
			Role Role `json:"role"`
			ExpectedVersion int64 `json:"expected_version"`
			IdempotencyKey string `json:"idempotency_key"`
			Reason string `json:"reason"`
		}
		if err = decodeIdentityMembershipBody(w, r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid identity membership grant request")
			return true
		}
		item, grantErr := h.Store.GrantIdentityMembership(r.Context(), actor, input.IdentityID, input.Role, input.ExpectedVersion, input.IdempotencyKey, input.Reason)
		if grantErr != nil {
			writeIdentityMembershipError(w, grantErr)
			return true
		}
		writeJSON(w, http.StatusCreated, map[string]any{"membership": item})
		return true
	}
	if len(parts) == 5 && parts[3] != "" && r.Method == http.MethodPost {
		membershipID, action := parts[3], parts[4]
		var input struct {
			Role Role `json:"role,omitempty"`
			ExpectedVersion int64 `json:"expected_version"`
			TargetExpectedVersion int64 `json:"target_expected_version,omitempty"`
			IdempotencyKey string `json:"idempotency_key"`
			Reason string `json:"reason"`
		}
		if err = decodeIdentityMembershipBody(w, r, &input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid identity membership transition request")
			return true
		}
		var item IdentityMembershipRecord
		switch action {
		case "suspend":
			item, err = h.Store.SuspendIdentityMembership(r.Context(), actor, membershipID, input.ExpectedVersion, input.IdempotencyKey, input.Reason)
		case "reactivate":
			item, err = h.Store.ReactivateIdentityMembership(r.Context(), actor, membershipID, input.ExpectedVersion, input.IdempotencyKey, input.Reason)
		case "revoke":
			item, err = h.Store.RevokeIdentityMembership(r.Context(), actor, membershipID, input.ExpectedVersion, input.IdempotencyKey, input.Reason)
		case "change-role":
			item, err = h.Store.ChangeIdentityMembershipRole(r.Context(), actor, membershipID, input.Role, input.ExpectedVersion, input.TargetExpectedVersion, input.IdempotencyKey, input.Reason)
		default:
			writeError(w, http.StatusNotFound, "not found")
			return true
		}
		if err != nil {
			writeIdentityMembershipError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"membership": item})
		return true
	}
	writeError(w, http.StatusNotFound, "not found")
	return true
}
