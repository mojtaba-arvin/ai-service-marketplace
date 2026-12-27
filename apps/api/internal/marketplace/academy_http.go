package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func (h *Handler) serveProfessionalAcademy(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimSuffix(strings.TrimSpace(r.URL.Path), "/")
	const modulePath = "/v1/operator/academy/modules"
	const assessmentPath = "/v1/operator/academy/assessments"
	const learnerPrefix = "/v1/professional/academy/assessments/"
	if path != modulePath && path != assessmentPath && !strings.HasPrefix(path, learnerPrefix) {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if h.TestMode {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "professional Academy is unavailable")
		return true
	}

	if path == modulePath {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		actor, err := h.actorForRole(r, RoleOperator)
		if err != nil {
			writeError(w, http.StatusForbidden, "active operator membership is required")
			return true
		}
		var input AcademyModulePublishRequest
		if err = decodeAcademyJSON(w, r, &input); err != nil {
			writeAcademyDecodeError(w, err)
			return true
		}
		module, err := h.Store.PublishAcademyModuleVersion(r.Context(), actor, input)
		if err != nil {
			writeAcademyError(w, err)
			return true
		}
		writeJSON(w, http.StatusCreated, module)
		return true
	}

	if path == assessmentPath {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		actor, err := h.actorForRole(r, RoleOperator)
		if err != nil {
			writeError(w, http.StatusForbidden, "active operator membership is required")
			return true
		}
		var input AcademyAssessmentPublishRequest
		if err = decodeAcademyJSON(w, r, &input); err != nil {
			writeAcademyDecodeError(w, err)
			return true
		}
		assessment, err := h.Store.PublishAcademyAssessment(r.Context(), actor, input)
		if err != nil {
			writeAcademyError(w, err)
			return true
		}
		writeJSON(w, http.StatusCreated, assessment)
		return true
	}

	actor, err := h.actorForRole(r, RoleProfessional)
	if err != nil {
		writeError(w, http.StatusForbidden, "active professional membership is required")
		return true
	}
	parts := strings.Split(strings.TrimPrefix(path, learnerPrefix), "/")
	if len(parts) != 2 && len(parts) != 3 {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if parts[0] == "" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	version, parseErr := strconv.ParseInt(parts[1], 10, 64)
	if parseErr != nil || version < 1 {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if len(parts) == 2 {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		projection, getErr := h.Store.GetAcademyAssessment(r.Context(), actor.TenantID, parts[0], version)
		if getErr != nil {
			writeAcademyError(w, getErr)
			return true
		}
		writeJSON(w, http.StatusOK, projection)
		return true
	}
	if parts[2] != "attempts" {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return true
	}
	var submission AcademyAttemptSubmission
	if err = decodeAcademyJSON(w, r, &submission); err != nil {
		writeAcademyDecodeError(w, err)
		return true
	}
	result, submitErr := h.Store.SubmitAcademyAttempt(
		r.Context(), actor, parts[0], version, submission, r.Header.Get("Idempotency-Key"), h.Evidence,
	)
	if submitErr != nil {
		writeAcademyError(w, submitErr)
		return true
	}
	status := http.StatusCreated
	if result.Replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
	return true
}

func decodeAcademyJSON(w http.ResponseWriter, r *http.Request, target any) error {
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

func writeAcademyDecodeError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "Academy request body exceeds 1 MiB")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid Academy request")
}

func writeAcademyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "Academy operation is not authorized")
	case errors.Is(err, ErrAcademyAssessmentNotFound):
		writeError(w, http.StatusNotFound, "Academy assessment not found")
	case errors.Is(err, ErrAcademyInput):
		writeError(w, http.StatusBadRequest, "invalid Academy input or unavailable assessment")
	case errors.Is(err, ErrAcademyAttemptConflict):
		writeError(w, http.StatusConflict, "assessment idempotency key was reused with different content")
	case errors.Is(err, ErrAcademyAttemptLimit):
		writeError(w, http.StatusConflict, "assessment attempt limit reached")
	case errors.Is(err, ErrTrustPolicyUnavailable), errors.Is(err, ErrTrustEvidenceUnavailable):
		writeError(w, http.StatusServiceUnavailable, "Trust evidence is unavailable; the Academy result remains review-required")
	default:
		writeError(w, http.StatusInternalServerError, "Academy operation failed")
	}
}
