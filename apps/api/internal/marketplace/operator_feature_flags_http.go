package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

type operatorFeatureFlagListResponse struct {
	TenantID   string                   `json:"tenant_id"`
	MarketCode string                   `json:"market_code,omitempty"`
	CategoryID string                   `json:"category_id,omitempty"`
	Scope      FeatureFlagScope         `json:"scope"`
	Flags      []OperatorFeatureFlagView `json:"flags"`
}

type operatorFeatureFlagWriteRequest struct {
	Key             string `json:"key"`
	MarketCode      string `json:"market_code,omitempty"`
	CategoryID      string `json:"category_id,omitempty"`
	Value           *bool  `json:"value"`
	ExpectedVersion *int64 `json:"expected_version"`
	Reason          string `json:"reason"`
}

type operatorFeatureFlagWriteResponse struct {
	Setting FeatureFlagSetting    `json:"setting"`
	Audit   FeatureFlagAuditEvent `json:"audit"`
}

type operatorFeatureFlagAuditResponse struct {
	Key    string                  `json:"key"`
	Events []FeatureFlagAuditEvent `json:"events"`
}

func featureFlagHTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrSessionInvalid):
		return http.StatusUnauthorized
	case errors.Is(err, ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, ErrFeatureFlagVersionConflict):
		return http.StatusConflict
	case errors.Is(err, ErrFeatureFlagUnknownKey),
		errors.Is(err, ErrFeatureFlagInvalidInput),
		errors.Is(err, ErrFeatureFlagInvalidSnapshot),
		errors.Is(err, ErrFeatureFlagUnsupportedTarget),
		errors.Is(err, ErrFeatureFlagTargetUnavailable):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func writeFeatureFlagError(w http.ResponseWriter, err error) {
	status := featureFlagHTTPStatus(err)
	message := "feature flag operation failed"
	if status == http.StatusBadRequest {
		message = err.Error()
	} else if status == http.StatusUnauthorized {
		message = "authenticated platform operator session required"
	} else if status == http.StatusForbidden {
		message = "platform market:configure authorization required"
	} else if status == http.StatusConflict {
		message = "feature flag version is stale; reload before retrying"
	}
	writeError(w, status, message)
}

func featureFlagTargetFromQuery(actor Actor, r *http.Request, allowed ...string) (FeatureFlagTarget, FeatureFlagScope, error) {
	query := r.URL.Query()
	allow := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allow[key] = true
	}
	for key, values := range query {
		if !allow[key] || len(values) != 1 {
			return FeatureFlagTarget{}, "", ErrFeatureFlagInvalidInput
		}
	}
	target := FeatureFlagTarget{
		TenantID: actor.TenantID,
		MarketCode: strings.TrimSpace(query.Get("market_code")),
		CategoryID: strings.TrimSpace(query.Get("category_id")),
	}
	return target.normalized()
}

func (h *Handler) serveOperatorFeatureFlags(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "Cookie, Authorization")
	actor, err := h.platformOperatorForRequest(r)
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	target, scope, err := featureFlagTargetFromQuery(actor, r, "market_code", "category_id")
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	views, err := h.Store.ListOperatorFeatureFlags(r.Context(), actor, target)
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, operatorFeatureFlagListResponse{
		TenantID: target.TenantID, MarketCode: target.MarketCode,
		CategoryID: target.CategoryID, Scope: scope, Flags: views,
	})
}

func (h *Handler) writeOperatorFeatureFlag(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "Cookie, Authorization")
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "application/json is required")
		return
	}
	actor, err := h.platformOperatorForRequest(r)
	if err != nil {
		writeError(w, http.StatusForbidden, "platform operator authorization required")
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	var request operatorFeatureFlagWriteRequest
	if err = decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid feature flag request")
		return
	}
	if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request must contain exactly one JSON object")
		return
	}
	if request.Value == nil || request.ExpectedVersion == nil || *request.ExpectedVersion < 0 ||
		strings.TrimSpace(request.Key) == "" || strings.TrimSpace(request.Reason) == "" {
		writeError(w, http.StatusBadRequest, ErrFeatureFlagInvalidInput.Error())
		return
	}
	target, _, err := (FeatureFlagTarget{
		TenantID: actor.TenantID, MarketCode: request.MarketCode, CategoryID: request.CategoryID,
	}).normalized()
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	setting, audit, err := h.Store.SetOperatorFeatureFlag(r.Context(), actor, FeatureFlagMutation{
		ActorID: actor.SubjectID, ActorTenantID: actor.TenantID, Key: request.Key, Target: target,
		Value: *request.Value, ExpectedVersion: *request.ExpectedVersion, Reason: request.Reason,
	})
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, operatorFeatureFlagWriteResponse{Setting: setting, Audit: audit})
}

func (h *Handler) serveOperatorFeatureFlagAudit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "Cookie, Authorization")
	actor, err := h.platformOperatorForRequest(r)
	if err != nil {
		writeError(w, http.StatusForbidden, "platform operator authorization required")
		return
	}
	target, _, err := featureFlagTargetFromQuery(actor, r, "key", "market_code", "category_id")
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeError(w, http.StatusBadRequest, ErrFeatureFlagInvalidInput.Error())
		return
	}
	events, err := h.Store.ListOperatorFeatureFlagAudit(r.Context(), actor, key, target)
	if err != nil {
		writeFeatureFlagError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, operatorFeatureFlagAuditResponse{Key: key, Events: events})
}
