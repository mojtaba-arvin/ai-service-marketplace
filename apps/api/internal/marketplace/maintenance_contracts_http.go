package marketplace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func decodeMaintenanceContractInput(r *http.Request, dst any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request body must contain one JSON value")
	}
	return nil
}

func writeMaintenanceContractError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrMaintenanceContractInput):
		writeError(w, http.StatusBadRequest, "invalid maintenance contract request")
	case errors.Is(err, ErrMaintenanceContractForbidden):
		writeError(w, http.StatusForbidden, "active organization owner or administrator authority is required")
	case errors.Is(err, ErrMaintenanceContractNotFound), errors.Is(err, ErrServicePackageVersionNotFound):
		writeError(w, http.StatusNotFound, "maintenance contract or referenced package version not found")
	case errors.Is(err, ErrMaintenanceContractConflict),
		errors.Is(err, ErrMaintenanceContractIdempotencyConflict),
		errors.Is(err, ErrMaintenanceContractSnapshotConflict),
		errors.Is(err, ErrServicePackageVersionConflict):
		writeError(w, http.StatusConflict, "maintenance contract state, version or idempotency conflict")
	default:
		writeError(w, http.StatusInternalServerError, "maintenance contract operation failed")
	}
}

func (h *Handler) serveMaintenanceContracts(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimRight(r.URL.Path, "/")
	if !strings.HasPrefix(path, "/v1/organizations/") {
		return false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != "v1" || parts[1] != "organizations" || parts[3] != "maintenance-contracts" {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if h.Store == nil || h.Store.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "maintenance contracts are unavailable")
		return true
	}
	principal, err := h.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return true
	}
	organizationID := strings.TrimSpace(parts[2])
	tenantID := h.organizationTenant(r)
	if organizationID == "" || tenantID == "" {
		writeError(w, http.StatusBadRequest, "organization and tenant are required")
		return true
	}
	if len(parts) == 4 {
		switch r.Method {
		case http.MethodGet:
			items, listErr := h.Store.ListMaintenanceContractsForIdentity(r.Context(), principal.IdentityID, tenantID, organizationID)
			if listErr != nil {
				writeMaintenanceContractError(w, listErr)
				return true
			}
			writeJSON(w, http.StatusOK, map[string]any{"contracts": items})
			return true
		case http.MethodPost:
			var in CreateMaintenanceContractInput
			if err = decodeMaintenanceContractInput(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid maintenance contract payload")
				return true
			}
			result, createErr := h.Store.CreateMaintenanceContract(r.Context(), principal.IdentityID, tenantID, organizationID, r.Header.Get("Idempotency-Key"), in)
			if createErr != nil {
				writeMaintenanceContractError(w, createErr)
				return true
			}
			status := http.StatusCreated
			if result.Replayed { status = http.StatusOK }
			writeJSON(w, status, result)
			return true
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
	}
	if len(parts) == 5 && parts[4] != "" && r.Method == http.MethodGet {
		detail, getErr := h.Store.GetMaintenanceContractForIdentity(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4])
		if getErr != nil {
			writeMaintenanceContractError(w, getErr)
			return true
		}
		writeJSON(w, http.StatusOK, detail)
		return true
	}
	if len(parts) == 6 && parts[4] != "" && parts[5] == "versions" && r.Method == http.MethodGet {
		versions, listErr := h.Store.ListMaintenanceContractVersionsForIdentity(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4])
		if listErr != nil {
			writeMaintenanceContractError(w, listErr)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
		return true
	}
	if len(parts) == 7 && parts[4] != "" && parts[5] == "versions" && parts[6] != "" && r.Method == http.MethodGet {
		version, getErr := h.Store.GetMaintenanceContractVersionForIdentity(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4], parts[6])
		if getErr != nil {
			writeMaintenanceContractError(w, getErr)
			return true
		}
		writeJSON(w, http.StatusOK, map[string]any{"version": version})
		return true
	}
	if len(parts) == 6 && parts[4] != "" && r.Method == http.MethodPost {
		switch parts[5] {
		case "revisions":
			var in ReviseMaintenanceContractInput
			if err = decodeMaintenanceContractInput(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid maintenance contract revision")
				return true
			}
			result, reviseErr := h.Store.ReviseMaintenanceContract(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4], r.Header.Get("Idempotency-Key"), in)
			if reviseErr != nil {
				writeMaintenanceContractError(w, reviseErr)
				return true
			}
			writeJSON(w, http.StatusOK, result)
			return true
		case "approve":
			var in MaintenanceContractVersionCommandInput
			if err = decodeMaintenanceContractInput(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid maintenance contract approval")
				return true
			}
			result, commandErr := h.Store.ApproveMaintenanceContract(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4], r.Header.Get("Idempotency-Key"), in)
			if commandErr != nil {
				writeMaintenanceContractError(w, commandErr)
				return true
			}
			writeJSON(w, http.StatusOK, result)
			return true
		case "suspend", "terminate":
			var in MaintenanceContractReasonCommandInput
			if err = decodeMaintenanceContractInput(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid maintenance contract transition")
				return true
			}
			var result MaintenanceContractCommandResult
			if parts[5] == "suspend" {
				result, err = h.Store.SuspendMaintenanceContract(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4], r.Header.Get("Idempotency-Key"), in)
			} else {
				result, err = h.Store.TerminateMaintenanceContract(r.Context(), principal.IdentityID, tenantID, organizationID, parts[4], r.Header.Get("Idempotency-Key"), in)
			}
			if err != nil {
				writeMaintenanceContractError(w, err)
				return true
			}
			writeJSON(w, http.StatusOK, result)
			return true
		default:
			writeError(w, http.StatusNotFound, "not found")
			return true
		}
	}
	writeError(w, http.StatusNotFound, "not found")
	return true
}
