package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
)

type consentPolicyResponse struct {
	Purpose string `json:"purpose"`
	Version string `json:"version"`
	DocumentSHA256 string `json:"document_sha256"`
	PublishedAt time.Time `json:"published_at"`
}

type consentRecordResponse struct {
	ID string `json:"id"`
	Purpose string `json:"purpose"`
	PolicyVersion string `json:"policy_version"`
	PolicyPublishedAt time.Time `json:"policy_published_at"`
	DocumentSHA256 string `json:"document_sha256"`
	GrantedAt time.Time `json:"granted_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	RevocationReason string `json:"revocation_reason,omitempty"`
	PolicyAvailable bool `json:"policy_available"`
	Active bool `json:"active"`
}

func (h *Handler) serveConsent(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v1/consents" && !strings.HasPrefix(r.URL.Path, "/v1/consents/") {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.Consent == nil {
		writeError(w, http.StatusServiceUnavailable, "consent service is not configured")
		return true
	}

	switch {
	case r.URL.Path == "/v1/consents/policy" && r.Method == http.MethodGet:
		h.getConsentPolicy(w, r)
	case r.URL.Path == "/v1/consents/current" && r.Method == http.MethodGet:
		h.getCurrentConsent(w, r)
	case r.URL.Path == "/v1/consents" && r.Method == http.MethodPost:
		h.grantConsent(w, r)
	case consentRevokeID(r.URL.Path) != "" && r.Method == http.MethodPost:
		h.revokeConsent(w, r, consentRevokeID(r.URL.Path))
	case consentRevokeID(r.URL.Path) != "":
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	case r.URL.Path == "/v1/consents/policy" || r.URL.Path == "/v1/consents/current" || r.URL.Path == "/v1/consents":
		w.Header().Set("Allow", allowedConsentMethods(r.URL.Path))
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	default:
		writeError(w, http.StatusNotFound, "not found")
	}
	return true
}

func allowedConsentMethods(path string) string {
	switch path {
	case "/v1/consents/policy", "/v1/consents/current":
		return http.MethodGet
	case "/v1/consents":
		return http.MethodPost
	default:
		return ""
	}
}

func consentRevokeID(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 4 || parts[0] != "v1" || parts[1] != "consents" ||
		parts[2] == "" || parts[3] != "revoke" {
		return ""
	}
	return parts[2]
}

func (h *Handler) consentTenantID(r *http.Request) string {
	tenantID := strings.TrimSpace(r.Header.Get("X-Tenant-ID"))
	if tenantID == "" {
		tenantID = strings.TrimSpace(h.DefaultTenantID)
	}
	return tenantID
}

func (h *Handler) consentActor(r *http.Request) (consent.Actor, error) {
	return h.consentActorForPurpose(r, "")
}

func (h *Handler) consentActorForPurpose(r *http.Request, purpose string) (consent.Actor, error) {
	principal, err := h.principal(r)
	if err != nil {
		return consent.Actor{}, err
	}
	tenantID := h.consentTenantID(r)
	if tenantID == "" {
		return consent.Actor{}, consent.ErrInvalidRequest
	}
	role := RoleCustomer
	if purpose == consent.PurposeProfessionalLocationTracking || purpose == consent.PurposeOrderContactRelayProfessional {
		role = RoleProfessional
	}
	if h.TestMode {
		if h.TestModeRole != "" && h.TestModeRole != role {
			return consent.Actor{}, consent.ErrUnauthorized
		}
		return consent.Actor{TenantID: tenantID, IdentityID: principal.IdentityID}, nil
	}
	if h.Store == nil {
		return consent.Actor{}, consent.ErrUnauthorized
	}
	actor, err := h.Store.ResolveActor(r.Context(), principal.IdentityID, tenantID, role)
	if err != nil {
		return consent.Actor{}, consent.ErrUnauthorized
	}
	return consent.Actor{TenantID: actor.TenantID, IdentityID: actor.SubjectID}, nil
}

// Revocation remains available to the authenticated subject even after the
// market or customer membership is disabled. The repository enforces that the
// consent ID belongs to this exact tenant and identity.
func (h *Handler) consentRevocationActor(r *http.Request) (consent.Actor, error) {
	principal, err := h.principal(r)
	if err != nil {
		return consent.Actor{}, err
	}
	tenantID := h.organizationTenant(r)
	if tenantID == "" {
		return consent.Actor{}, consent.ErrInvalidRequest
	}
	return consent.Actor{TenantID: tenantID, IdentityID: principal.IdentityID}, nil
}

func consentScopeInputsPresent(scope consent.Scope) bool {
	return strings.TrimSpace(scope.MarketID) != "" &&
		strings.TrimSpace(scope.Locale) != "" &&
		strings.TrimSpace(scope.Purpose) != ""
}

func (h *Handler) consentMarketAvailableWithContext(ctx context.Context, scope consent.Scope) bool {
	if strings.TrimSpace(scope.TenantID) == "" || strings.TrimSpace(scope.MarketID) == "" ||
		strings.TrimSpace(scope.Locale) == "" || strings.TrimSpace(scope.Purpose) == "" {
		return false
	}
	if h.TestMode {
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		return false
	}
	market, err := h.Store.GetMarket(ctx, scope.MarketID)
	if err != nil || !market.Enabled {
		return false
	}
	var localeEnabled bool
	if err := h.Store.DB.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM market_locales WHERE market_code=$1 AND locale=$2
		)
	`, scope.MarketID, scope.Locale).Scan(&localeEnabled); err != nil {
		return false
	}
	return localeEnabled
}

func (h *Handler) getConsentPolicy(w http.ResponseWriter, r *http.Request) {
	actor, err := h.consentActorForPurpose(r, r.URL.Query().Get("purpose"))
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	scope := consent.Scope{TenantID: actor.TenantID, MarketID: r.URL.Query().Get("market_id"),
		Locale: r.URL.Query().Get("locale"), Purpose: r.URL.Query().Get("purpose")}
	if !consentScopeInputsPresent(scope) {
		writeError(w, http.StatusBadRequest, "market_id, locale, and purpose are required")
		return
	}
	if !h.consentMarketAvailableWithContext(r.Context(), scope) {
		writeError(w, http.StatusConflict, "market, locale, or current consent policy is unavailable")
		return
	}
	policy, err := h.Consent.CurrentPolicy(r.Context(), scope)
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, consentPolicyResponse{Purpose: policy.Purpose, Version: policy.Version,
		DocumentSHA256: policy.DocumentSHA256, PublishedAt: policy.PublishedAt})
}

func (h *Handler) getCurrentConsent(w http.ResponseWriter, r *http.Request) {
	actor, err := h.consentActorForPurpose(r, r.URL.Query().Get("purpose"))
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	scope := consent.Scope{TenantID: actor.TenantID, MarketID: r.URL.Query().Get("market_id"),
		Locale: r.URL.Query().Get("locale"), Purpose: r.URL.Query().Get("purpose")}
	current, err := h.Consent.Current(r.Context(), scope, actor.IdentityID)
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	policyAvailable := false
	active := false
	if h.consentMarketAvailableWithContext(r.Context(), scope) {
		if _, policyErr := h.Consent.CurrentPolicy(r.Context(), scope); policyErr == nil {
			policyAvailable = true
			_, requireErr := h.Consent.Require(r.Context(), scope, actor.IdentityID)
			active = requireErr == nil
		}
	}
	writeJSON(w, http.StatusOK, consentRecordResponse{ID: current.ID, Purpose: current.Purpose,
		PolicyVersion: current.PolicyVersion, PolicyPublishedAt: current.PolicyPublishedAt,
		DocumentSHA256: current.DocumentSHA256, GrantedAt: current.GrantedAt,
		RevokedAt: current.RevokedAt, RevocationReason: current.RevocationReason,
		PolicyAvailable: policyAvailable, Active: active})
}

func (h *Handler) grantConsent(w http.ResponseWriter, r *http.Request) {
	var command consent.GrantCommand
	if err := decodeConsentJSON(w, r, &command); err != nil {
		writeError(w, http.StatusBadRequest, "invalid consent request")
		return
	}
	actor, err := h.consentActorForPurpose(r, command.Purpose)
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	command.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	scope := consent.Scope{TenantID: actor.TenantID, MarketID: command.MarketID,
		Locale: command.Locale, Purpose: command.Purpose}
	if !consentScopeInputsPresent(scope) {
		writeError(w, http.StatusBadRequest, "market_id, locale, and purpose are required")
		return
	}
	if !h.consentMarketAvailableWithContext(r.Context(), scope) {
		writeError(w, http.StatusConflict, "market, locale, or current consent policy is unavailable")
		return
	}
	record, replayed, err := h.Consent.Grant(r.Context(), actor, command)
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, consentRecordResponse{ID: record.ID, Purpose: record.Purpose,
		PolicyVersion: record.PolicyVersion, PolicyPublishedAt: record.PolicyPublishedAt,
		DocumentSHA256: record.DocumentSHA256, GrantedAt: record.GrantedAt,
		PolicyAvailable: true, Active: record.RevokedAt == nil})
}

func (h *Handler) revokeConsent(w http.ResponseWriter, r *http.Request, consentID string) {
	actor, err := h.consentRevocationActor(r)
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	var command consent.RevokeCommand
	if err = decodeConsentJSON(w, r, &command); err != nil {
		writeError(w, http.StatusBadRequest, "invalid consent request")
		return
	}
	command.ConsentID = consentID
	command.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	record, _, err := h.Consent.Revoke(r.Context(), actor, command)
	if err != nil {
		h.writeConsentError(w, err)
		return
	}
	scope := consent.Scope{TenantID: actor.TenantID, MarketID: command.MarketID,
		Locale: command.Locale, Purpose: command.Purpose}
	policyAvailable := false
	if h.consentMarketAvailableWithContext(r.Context(), scope) {
		if _, policyErr := h.Consent.CurrentPolicy(r.Context(), scope); policyErr == nil {
			policyAvailable = true
		}
	}
	writeJSON(w, http.StatusOK, consentRecordResponse{ID: record.ID, Purpose: record.Purpose,
		PolicyVersion: record.PolicyVersion, PolicyPublishedAt: record.PolicyPublishedAt,
		DocumentSHA256: record.DocumentSHA256, GrantedAt: record.GrantedAt,
		RevokedAt: record.RevokedAt, RevocationReason: record.RevocationReason,
		PolicyAvailable: policyAvailable, Active: false})
}

func (h *Handler) writeConsentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSessionInvalid):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, consent.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, "invalid consent request")
	case errors.Is(err, consent.ErrUnauthorized):
		writeError(w, http.StatusForbidden, "consent action is not authorized")
	case errors.Is(err, consent.ErrPolicyUnavailable), errors.Is(err, consent.ErrPolicyVersionMismatch):
		writeError(w, http.StatusConflict, "current consent policy is unavailable or changed")
	case errors.Is(err, consent.ErrConsentRequired):
		writeError(w, http.StatusForbidden, "current purpose-specific consent is required")
	case errors.Is(err, consent.ErrConflict):
		writeError(w, http.StatusConflict, "consent request conflicts with an existing outcome")
	case errors.Is(err, consent.ErrNotFound):
		writeError(w, http.StatusNotFound, "consent record not found")
	default:
		writeError(w, http.StatusInternalServerError, "could not process consent request")
	}
}

func decodeConsentJSON(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return consent.ErrInvalidRequest
	}
	return nil
}
