package marketplace

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (h *Handler) createReferralToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Referrals == nil {
		writeError(w, http.StatusServiceUnavailable, "referral service is unavailable")
		return
	}
	actor, err := h.actorForRole(r, RoleCustomer)
	if err != nil {
		writeError(w, http.StatusForbidden, "customer membership is required")
		return
	}
	var in struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	id, token, expiresAt, err := h.Referrals.CreateReferralToken(r.Context(), actor, in.ExpiresAt)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrForbidden) { status = http.StatusForbidden }
		if errors.Is(err, ErrReferralTokenExpiry) { status = http.StatusUnprocessableEntity }
		if errors.Is(err, ErrReferralServiceUnavailable) { status = http.StatusServiceUnavailable }
		writeError(w, status, "referral token could not be created")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token_id": id,
		"token": token,
		"expires_at": expiresAt,
	})
}

func (h *Handler) validateReferralToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Referrals == nil {
		writeError(w, http.StatusServiceUnavailable, "referral service is unavailable")
		return
	}
	actor, err := h.actorForRole(r, RoleCustomer)
	if err != nil {
		writeError(w, http.StatusForbidden, "customer membership is required")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil || strings.TrimSpace(in.Token) == "" {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := h.Referrals.ValidateReferralToken(r.Context(), actor, in.Token); err != nil {
		if errors.Is(err, ErrReferralTokenInvalid) || errors.Is(err, ErrReferralSelfReferral) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"valid": false})
			return
		}
		if errors.Is(err, ErrReferralServiceUnavailable) { writeError(w, http.StatusServiceUnavailable, "referral service is unavailable"); return }
		writeError(w, http.StatusInternalServerError, "could not validate referral token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": true})
}

func (h *Handler) disableReferralToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Referrals == nil {
		writeError(w, http.StatusServiceUnavailable, "referral service is unavailable")
		return
	}
	actor, err := h.actorForRole(r, RoleCustomer)
	if err != nil {
		writeError(w, http.StatusForbidden, "customer membership is required")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/growth/referrals/tokens/")
	if id == "" || strings.Contains(id, "/") || len(id) > 200 {
		writeError(w, http.StatusNotFound, "referral token not found")
		return
	}
	if err := h.Referrals.DisableReferralToken(r.Context(), actor, id); err != nil {
		if errors.Is(err, ErrReferralTokenNotFound) || errors.Is(err, ErrReferralTokenInvalid) { writeError(w, http.StatusNotFound, "referral token not found"); return }
		if errors.Is(err, ErrForbidden) { writeError(w, http.StatusForbidden, "customer membership is required"); return }
		if errors.Is(err, ErrReferralServiceUnavailable) { writeError(w, http.StatusServiceUnavailable, "referral service is unavailable"); return }
		writeError(w, http.StatusInternalServerError, "could not disable referral token")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
