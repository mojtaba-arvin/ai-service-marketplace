package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

func (h *Handler) serveTrustCredentials(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimSuffix(strings.TrimSpace(r.URL.Path), "/")
	const operatorPrefix = "/v1/operator/trust/credentials"
	if path != "/v1/professional/credential-checks" &&
		path != operatorPrefix && !strings.HasPrefix(path, operatorPrefix+"/") {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "trust credential verification is unavailable")
		return true
	}

	if path == "/v1/professional/credential-checks" {
		actor, err := h.actorForRole(r, RoleProfessional)
		if err != nil {
			writeError(w, http.StatusForbidden, "active professional membership is required")
			return true
		}
		switch r.Method {
		case http.MethodGet:
			items, listErr := h.Store.ListProfessionalTrustCredentials(r.Context(), actor)
			if listErr != nil {
				writeTrustCredentialError(w, listErr)
				return true
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": items})
			return true
		case http.MethodPost:
			var request TrustCredentialCheckRequest
			if err = decodeTrustCredentialJSON(w, r, &request); err != nil {
				writeTrustCredentialDecodeError(w, err, "invalid trust credential check request")
				return true
			}
			view, startErr := h.Store.StartTrustCredentialCheck(r.Context(), actor, request, r.Header.Get("Idempotency-Key"), h.Evidence)
			if startErr != nil {
				writeTrustCredentialError(w, startErr)
				return true
			}
			writeJSON(w, http.StatusCreated, view)
			return true
		default:
			w.Header().Set("Allow", "GET, POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
	}

	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "active operator membership is required")
		return true
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 4 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "trust" && parts[3] == "credentials" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		items, listErr := h.Store.ListTrustCredentialReviews(r.Context(), actor, r.URL.Query().Get("status"))
		if listErr != nil {
			writeTrustCredentialError(w, listErr)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return true
	}
	if len(parts) == 6 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "trust" &&
		parts[3] == "credentials" && parts[4] != "" && parts[5] == "events" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		items, listErr := h.Store.ListTrustCredentialEvents(r.Context(), actor, parts[4])
		if listErr != nil {
			writeTrustCredentialError(w, listErr)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return true
	}
	if len(parts) == 6 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "trust" &&
		parts[3] == "credentials" && parts[4] != "" && parts[5] == "evidence" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		mediaType, data, readErr := h.Store.ReadTrustCredentialEvidence(r.Context(), actor, parts[4], h.Evidence)
		if readErr != nil {
			writeTrustCredentialError(w, readErr)
			return true
		}
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Content-Disposition", "attachment; filename=credential-evidence")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		for i := range data {
			data[i] = 0
		}
		return true
	}
	if len(parts) == 7 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "trust" &&
		parts[3] == "credentials" && parts[4] != "" && parts[5] == "evidence" && parts[6] == "lifecycle" {
		if r.Method != http.MethodPatch {
			w.Header().Set("Allow", "PATCH")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		var update TrustCredentialEvidenceLifecycleUpdate
		if err = decodeTrustCredentialJSON(w, r, &update); err != nil {
			writeTrustCredentialDecodeError(w, err, "invalid evidence lifecycle request")
			return true
		}
		if err = h.Store.UpdateTrustCredentialEvidenceLifecycle(r.Context(), actor, parts[4], update); err != nil {
			writeTrustCredentialError(w, err)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	if len(parts) == 6 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "trust" &&
		parts[3] == "credentials" && parts[4] != "" && parts[5] == "review" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		var input struct {
			Decision string `json:"decision"`
			Reason string `json:"reason"`
		}
		if err = decodeTrustCredentialJSON(w, r, &input); err != nil {
			writeTrustCredentialDecodeError(w, err, "invalid credential review request")
			return true
		}
		decision := verification.ReviewDecision(strings.TrimSpace(input.Decision))
		if decision != verification.ReviewApprove && decision != verification.ReviewReject && decision != verification.ReviewRevoke {
			writeError(w, http.StatusBadRequest, "unsupported credential review decision")
			return true
		}
		view, reviewErr := h.Store.ReviewTrustCredential(r.Context(), actor, parts[4], decision, input.Reason)
		if reviewErr != nil {
			writeTrustCredentialError(w, reviewErr)
			return true
		}
		writeJSON(w, http.StatusOK, view)
		return true
	}

	writeError(w, http.StatusNotFound, "not found")
	return true
}

func decodeTrustCredentialJSON(w http.ResponseWriter, r *http.Request, target any) error {
	if r.Body == nil {
		return io.EOF
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("request must contain exactly one JSON value")
	}
	return nil
}

func writeTrustCredentialError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrTrustCredentialInternalSource), errors.Is(err, verification.ErrReviewUnauthorized), errors.Is(err, ErrTrustConsentRequired):
		writeError(w, http.StatusForbidden, "trust credential operation is not authorized or required consent is unavailable")
	case errors.Is(err, ErrTrustCredentialNotFound):
		writeError(w, http.StatusNotFound, "trust credential not found")
	case errors.Is(err, ErrTrustEvidenceNotAvailable):
		writeError(w, http.StatusGone, "trust evidence is no longer available")
	case errors.Is(err, ErrTrustEvidenceBusy), errors.Is(err, ErrTrustCredentialIdempotencyConflict), errors.Is(err, verification.ErrInvalidReview):
		writeError(w, http.StatusConflict, "trust credential lifecycle conflict")
	case errors.Is(err, ErrTrustCategoryNotRestricted):
		writeError(w, http.StatusBadRequest, "category has no configured trust credential requirement")
	case errors.Is(err, ErrTrustPolicyUnavailable), errors.Is(err, ErrTrustEvidenceUnavailable), errors.Is(err, verification.ErrProviderUnavailable):
		writeError(w, http.StatusServiceUnavailable, "trust credential policy, provider, or private evidence service is unavailable")
	case errors.Is(err, ErrTrustEvidenceInvalid):
		writeError(w, http.StatusBadRequest, "provider evidence did not satisfy private evidence requirements")
	default:
		writeError(w, http.StatusInternalServerError, "trust credential operation failed")
	}
}

func writeTrustCredentialDecodeError(w http.ResponseWriter, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "trust credential request body exceeds 1 MiB")
		return
	}
	writeError(w, http.StatusBadRequest, message)
}
