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

const professionalTrackingAPIBase = "/v1"

// professionalTrackingHTTPService keeps the HTTP adapter independently testable
// while the production implementation remains the Orders-backed service.
type professionalTrackingHTTPService interface {
	PolicyForOrder(context.Context, string, string) (ProfessionalTrackingOrderContext, ProfessionalTrackingPolicy, error)
	SubmitLocation(context.Context, Actor, string, string, ProfessionalLocationPoint) (ProfessionalTrackingLocationUpdate, bool, error)
	ReadLocation(context.Context, Actor, string, string) (ProfessionalTrackingLocationView, error)
	RecordArrival(context.Context, Actor, string, string) (ProfessionalArrivalObservationResult, bool, error)
}

type professionalTrackingLocationRequest struct {
	Latitude float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	AccuracyMeters float64 `json:"accuracy_meters"`
	CapturedAt time.Time `json:"captured_at"`
}

type professionalTrackingSupportGrantRequest struct {
	SupportIdentityID string `json:"support_identity_id"`
	ReasonCode string `json:"reason_code"`
	ExpiresAt time.Time `json:"expires_at"`
}

type professionalTrackingSupportRevokeRequest struct {
	ReasonCode string `json:"reason_code"`
}

type professionalTrackingSupportAccessView struct {
	ID string `json:"id"`
	OrderID string `json:"order_id"`
	AssignmentID string `json:"assignment_id"`
	SupportIdentityID string `json:"support_identity_id"`
	ReasonCode string `json:"reason_code"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	RevokeReasonCode string `json:"revoke_reason_code,omitempty"`
}

func (h *Handler) serveProfessionalTracking(w http.ResponseWriter, r *http.Request) bool {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 5 || parts[0] != "v1" || parts[2] != "orders" || parts[3] == "" || len(parts[3]) > 200 {
		return false
	}
	roleName := parts[1]
	if roleName != "customer" && roleName != "professional" && roleName != "support" && roleName != "operator" {
		return false
	}
	if parts[4] != "tracking" {
		return false
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if h.ProfessionalTracking == nil {
		writeError(w, http.StatusServiceUnavailable, "professional tracking is unavailable")
		return true
	}
	orderID := parts[3]

	if len(parts) == 5 && r.Method == http.MethodGet && parts[4] == "tracking" {
		role := map[string]Role{"customer": RoleCustomer, "professional": RoleProfessional, "support": RoleSupport}[roleName]
		if role == "" {
			writeError(w, http.StatusNotFound, "not found")
			return true
		}
		actor, err := h.actorForRole(r, role)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		grantID := ""
		if role == RoleSupport {
			grantID = strings.TrimSpace(r.URL.Query().Get("grant_id"))
			if grantID == "" {
				writeError(w, http.StatusBadRequest, "grant_id is required")
				return true
			}
		}
		location, err := h.ProfessionalTracking.ReadLocation(r.Context(), actor, orderID, grantID)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, location)
		return true
	}

	if roleName == "professional" && len(parts) == 6 && parts[4] == "tracking" && parts[5] == "location" && r.Method == http.MethodPost {
		actor, err := h.actorForRole(r, RoleProfessional)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		var request professionalTrackingLocationRequest
		if err = decodeProfessionalTrackingJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid professional tracking location")
			return true
		}
		update, replayed, err := h.ProfessionalTracking.SubmitLocation(r.Context(), actor, orderID, r.Header.Get("Idempotency-Key"), ProfessionalLocationPoint{
			Latitude: request.Latitude,
			Longitude: request.Longitude,
			AccuracyMeters: request.AccuracyMeters,
			CapturedAt: request.CapturedAt.UTC(),
		})
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		status := http.StatusCreated
		if replayed {
			status = http.StatusOK
		}
		writeJSON(w, status, map[string]any{
			"id": update.ID,
			"captured_at": update.CapturedAt.UTC(),
			"received_at": update.ReceivedAt.UTC(),
			"expires_at": update.ExpiresAt.UTC(),
			"replayed": replayed,
		})
		return true
	}

	if roleName == "professional" && len(parts) == 6 && parts[4] == "tracking" && parts[5] == "arrival" && r.Method == http.MethodPost {
		actor, err := h.actorForRole(r, RoleProfessional)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		result, replayed, err := h.ProfessionalTracking.RecordArrival(r.Context(), actor, orderID, r.Header.Get("Idempotency-Key"))
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		status := http.StatusCreated
		if replayed {
			status = http.StatusOK
		}
		writeJSON(w, status, map[string]any{
			"observed_at": result.ObservedAt.UTC(),
			"duration_seconds": result.DurationSeconds,
			"source_version": result.SourceVersion,
			"consent_policy_version": result.ConsentPolicyVersion,
			"replayed": replayed,
		})
		return true
	}

	if roleName == "operator" && len(parts) == 6 && parts[4] == "tracking" && parts[5] == "support-access" && r.Method == http.MethodPost {
		actor, err := h.actorForRole(r, RoleOperator)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		var request professionalTrackingSupportGrantRequest
		if err = decodeProfessionalTrackingJSON(r, &request); err != nil || request.ExpiresAt.IsZero() {
			writeError(w, http.StatusBadRequest, "invalid professional tracking support grant")
			return true
		}
		_, policy, err := h.ProfessionalTracking.PolicyForOrder(r.Context(), actor.TenantID, orderID)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		if h.Store == nil {
			writeError(w, http.StatusServiceUnavailable, "professional tracking support access is unavailable")
			return true
		}
		grant, replayed, err := h.Store.GrantProfessionalTrackingSupportAccess(
			r.Context(), actor, orderID, request.SupportIdentityID, request.ReasonCode,
			r.Header.Get("Idempotency-Key"), request.ExpiresAt, policy,
		)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		status := http.StatusCreated
		if replayed {
			status = http.StatusOK
		}
		writeJSON(w, status, professionalTrackingSupportAccessView{
			ID: grant.ID, OrderID: grant.OrderID, AssignmentID: grant.AssignmentID,
			SupportIdentityID: grant.SupportIdentityID, ReasonCode: grant.ReasonCode,
			ExpiresAt: grant.ExpiresAt.UTC(), CreatedAt: grant.CreatedAt.UTC(),
		})
		return true
	}

	if roleName == "operator" && len(parts) == 8 && parts[4] == "tracking" &&
		parts[5] == "support-access" && parts[6] != "" && parts[7] == "revoke" &&
		r.Method == http.MethodPost {
		actor, err := h.actorForRole(r, RoleOperator)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		var request professionalTrackingSupportRevokeRequest
		if err = decodeProfessionalTrackingJSON(r, &request); err != nil {
			writeError(w, http.StatusBadRequest, "invalid professional tracking support revocation")
			return true
		}
		if h.Store == nil {
			writeError(w, http.StatusServiceUnavailable, "professional tracking support access is unavailable")
			return true
		}
		grant, err := h.Store.RevokeProfessionalTrackingSupportAccess(r.Context(), actor, orderID, parts[6], request.ReasonCode)
		if err != nil {
			writeProfessionalTrackingError(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, professionalTrackingSupportAccessView{
			ID: grant.ID, OrderID: grant.OrderID, AssignmentID: grant.AssignmentID,
			SupportIdentityID: grant.SupportIdentityID, ReasonCode: grant.ReasonCode,
			ExpiresAt: grant.ExpiresAt.UTC(), CreatedAt: grant.CreatedAt.UTC(),
			RevokedAt: grant.RevokedAt, RevokeReasonCode: grant.RevokeReasonCode,
		})
		return true
	}
	return false
}

func decodeProfessionalTrackingJSON(r *http.Request, target any) error {
	if r == nil || r.Body == nil || target == nil {
		return errors.New("request body is required")
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("request must contain exactly one JSON value")
	}
	return nil
}

func writeProfessionalTrackingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrProfessionalTrackingAccessDenied), errors.Is(err, consent.ErrUnauthorized), errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "professional tracking access denied")
	case errors.Is(err, ErrProfessionalTrackingSupportGrantNotFound), errors.Is(err, ErrOrderNotFound):
		writeError(w, http.StatusNotFound, "professional tracking resource not found")
	case errors.Is(err, ErrProfessionalTrackingIdempotencyConflict),
		errors.Is(err, ErrProfessionalTrackingUpdateOutOfOrder), errors.Is(err, consent.ErrConsentRequired),
		errors.Is(err, consent.ErrPolicyVersionMismatch):
		writeError(w, http.StatusConflict, "professional tracking request conflicts with current state or consent")
	case errors.Is(err, ErrProfessionalTrackingUnavailable), errors.Is(err, consent.ErrPolicyUnavailable),
		errors.Is(err, consent.ErrInvalidRequest):
		writeError(w, http.StatusServiceUnavailable, "professional tracking is unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "professional tracking request failed")
	}
}

