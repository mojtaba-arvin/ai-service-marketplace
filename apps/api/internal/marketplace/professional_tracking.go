package marketplace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrProfessionalTrackingUnavailable = errors.New("professional tracking is unavailable")
	ErrProfessionalTrackingAccessDenied = errors.New("professional tracking access denied")
	ErrProfessionalTrackingSupportGrantNotFound = errors.New("professional tracking support grant not found")
	ErrProfessionalTrackingIdempotencyConflict = errors.New("professional tracking idempotency key conflict")
	ErrProfessionalTrackingUpdateOutOfOrder = errors.New("professional tracking update is out of order")
	ErrProfessionalTrackingSupportGrantInvalid = errors.New("professional tracking support grant is invalid")
)

const (
	ProfessionalTrackingStateEnRoute = "EN_ROUTE"
	ProfessionalTrackingStateArrived = "ARRIVED"
	ProfessionalTrackingSourceVersion = "professional-tracking-v1"
)

type ProfessionalTrackingOrderContext struct {
	TenantID string
	OrderID string
	CustomerIdentityID string
	AssignedProviderID string
	ProfessionalIdentityID string
	AssignmentID string
	State OrderLifecycleState
	MarketCode string
	Locale string
	MarketTimezone string
	TrafficClass string
	CategoryCode string
	CountryCode string
	RegionCode string
	CityCode string
	AreaCode string
	RegionKey string
	ScheduledAt time.Time
	AssignmentCreatedAt time.Time
	EnRouteAt *time.Time
}

type ProfessionalTrackingOrderReader interface {
	GetProfessionalTrackingOrderContext(context.Context, string, string) (ProfessionalTrackingOrderContext, error)
}

type ProfessionalTrackingSupportAccess struct {
	ID string
	TenantID string
	OrderID string
	AssignmentID string
	SupportIdentityID string
	GrantedByIdentityID string
	ReasonCode string
	ExpiresAt time.Time
	CreatedAt time.Time
	RevokedAt *time.Time
	RevokedByIdentityID *string
	RevokeReasonCode string
	IdempotencyKeyHash string `json:"-"`
	RequestFingerprint string `json:"-"`
}

type ProfessionalTrackingSupportAccessAuthorizer interface {
	AuthorizeProfessionalTrackingSupportAccessTx(context.Context, pgx.Tx, Actor, ProfessionalTrackingOrderContext, string) (ProfessionalTrackingSupportAccess, error)
}

func AuthorizeProfessionalTrackingWrite(actor Actor, order ProfessionalTrackingOrderContext, policy ProfessionalTrackingPolicy) error {
	if !policy.CollectionEnabled || actor.Role != RoleProfessional ||
		actor.TenantID == "" || actor.TenantID != order.TenantID ||
		actor.SubjectID == "" || actor.SubjectID != order.ProfessionalIdentityID ||
		order.AssignmentID == "" || order.State != OrderLifecycleState(ProfessionalTrackingStateEnRoute) {
		return ErrProfessionalTrackingAccessDenied
	}
	return Authorize(actor, Resource{
		TenantID: order.TenantID,
		AssignedProfessionalID: order.ProfessionalIdentityID,
	}, ActionOrderRead)
}

func AuthorizeProfessionalTrackingRead(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
	order ProfessionalTrackingOrderContext,
	policy ProfessionalTrackingPolicy,
	supportGrantID string,
	supportAuthorizer ProfessionalTrackingSupportAccessAuthorizer,
) (ProfessionalTrackingSupportAccess, error) {
	if !policy.CollectionEnabled || actor.TenantID == "" || actor.TenantID != order.TenantID ||
		order.AssignmentID == "" ||
		(order.State != OrderLifecycleState(ProfessionalTrackingStateEnRoute) &&
			order.State != OrderLifecycleState(ProfessionalTrackingStateArrived)) {
		return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
	}
	switch actor.Role {
	case RoleCustomer:
		if !policy.CustomerDisplayEnabled || actor.SubjectID == "" || actor.SubjectID != order.CustomerIdentityID {
			return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
		}
		if err := Authorize(actor, Resource{TenantID: order.TenantID, OwnerID: order.CustomerIdentityID}, ActionOrderRead); err != nil {
			return ProfessionalTrackingSupportAccess{}, err
		}
		return ProfessionalTrackingSupportAccess{}, nil
	case RoleProfessional:
		if actor.SubjectID == "" || actor.SubjectID != order.ProfessionalIdentityID {
			return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
		}
		if err := Authorize(actor, Resource{TenantID: order.TenantID, AssignedProfessionalID: order.ProfessionalIdentityID}, ActionOrderRead); err != nil {
			return ProfessionalTrackingSupportAccess{}, err
		}
		return ProfessionalTrackingSupportAccess{}, nil
	case RoleSupport:
		if !policy.SupportAccessEnabled || strings.TrimSpace(supportGrantID) == "" || supportAuthorizer == nil {
			return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
		}
		if err := Authorize(actor, Resource{TenantID: order.TenantID}, ActionSupportCaseRead); err != nil {
			return ProfessionalTrackingSupportAccess{}, err
		}
		return supportAuthorizer.AuthorizeProfessionalTrackingSupportAccessTx(ctx, tx, actor, order, supportGrantID)
	default:
		return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
	}
}

func AuthorizeProfessionalArrivalObservation(actor Actor, order ProfessionalTrackingOrderContext, policy ProfessionalTrackingPolicy) error {
	if !policy.CollectionEnabled || !policy.ArrivalObservationEnabled ||
		actor.Role != RoleProfessional || actor.TenantID == "" || actor.TenantID != order.TenantID ||
		actor.SubjectID == "" || actor.SubjectID != order.ProfessionalIdentityID ||
		order.AssignmentID == "" || order.State != OrderLifecycleState(ProfessionalTrackingStateEnRoute) ||
		order.EnRouteAt == nil || order.EnRouteAt.IsZero() {
		return ErrProfessionalTrackingAccessDenied
	}
	return Authorize(actor, Resource{
		TenantID: order.TenantID,
		AssignedProfessionalID: order.ProfessionalIdentityID,
	}, ActionOrderRead)
}

func professionalTrackingRegionKey(regionCode, cityCode, areaCode string) string {
	regionCode = strings.TrimSpace(regionCode)
	cityCode = strings.TrimSpace(cityCode)
	areaCode = strings.TrimSpace(areaCode)
	if regionCode == "" || cityCode == "" || areaCode == "" {
		return "unknown"
	}
	return regionCode + "/" + cityCode + "/" + areaCode
}
