package marketplace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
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
	ArrivedAt *time.Time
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
		order.AssignmentID == "" || order.State != OrderLifecycleState(ProfessionalTrackingStateArrived) ||
		order.EnRouteAt == nil || order.EnRouteAt.IsZero() ||
		order.ArrivedAt == nil || order.ArrivedAt.IsZero() {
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


type ProfessionalTrackingLocationUpdate struct {
	ID string
	CapturedAt time.Time
	ReceivedAt time.Time
	ExpiresAt time.Time
}

type ProfessionalTrackingLocationView struct {
	Latitude float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	AccuracyMeters float64 `json:"accuracy_meters"`
	CapturedAt time.Time `json:"captured_at"`
	ReceivedAt time.Time `json:"received_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ProfessionalTrackingService struct {
	Store *Store
	Policies ProfessionalTrackingPolicyResolver
	Cipher ProfessionalTrackingCipher
	Consent *consent.Service
}

func (s *ProfessionalTrackingService) resolveOrderPolicy(ctx context.Context, tenantID, orderID string) (ProfessionalTrackingOrderContext, ProfessionalTrackingPolicy, error) {
	if s == nil || s.Store == nil || s.Policies == nil || s.Cipher == nil || s.Consent == nil {
		return ProfessionalTrackingOrderContext{}, ProfessionalTrackingPolicy{}, ErrProfessionalTrackingUnavailable
	}
	order, err := s.Store.GetProfessionalTrackingOrderContext(ctx, strings.TrimSpace(tenantID), strings.TrimSpace(orderID))
	if err != nil {
		return ProfessionalTrackingOrderContext{}, ProfessionalTrackingPolicy{}, err
	}
	policy, err := s.Policies.ResolveProfessionalTrackingPolicy(ctx, order.MarketCode, order.Locale)
	if err != nil || ValidateProfessionalTrackingPolicy(policy) != nil ||
		policy.MarketCode != order.MarketCode || policy.Locale != order.Locale {
		return ProfessionalTrackingOrderContext{}, ProfessionalTrackingPolicy{}, ErrProfessionalTrackingUnavailable
	}
	return order, policy, nil
}

func (s *ProfessionalTrackingService) SubmitLocation(
	ctx context.Context,
	actor Actor,
	orderID, idempotencyKey string,
	point ProfessionalLocationPoint,
) (ProfessionalTrackingLocationUpdate, bool, error) {
	order, policy, err := s.resolveOrderPolicy(ctx, actor.TenantID, orderID)
	if err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	return s.Store.SaveProfessionalTrackingLocationUpdate(ctx, actor, order.OrderID, idempotencyKey, point, policy, s.Cipher, s.Consent)
}

func (s *ProfessionalTrackingService) ReadLocation(
	ctx context.Context,
	actor Actor,
	orderID, supportGrantID string,
) (ProfessionalTrackingLocationView, error) {
	order, policy, err := s.resolveOrderPolicy(ctx, actor.TenantID, orderID)
	if err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	return s.Store.ReadProfessionalTrackingLocation(ctx, actor, order.OrderID, supportGrantID, policy, s.Cipher, s.Consent)
}

func (s *ProfessionalTrackingService) PolicyForOrder(ctx context.Context, tenantID, orderID string) (ProfessionalTrackingOrderContext, ProfessionalTrackingPolicy, error) {
	return s.resolveOrderPolicy(ctx, tenantID, orderID)
}


type ProfessionalArrivalObservationResult struct {
	ObservedAt time.Time
	DurationSeconds int64
	SourceVersion string
	ConsentPolicyVersion string
}

func (s *ProfessionalTrackingService) RecordArrival(
	ctx context.Context,
	actor Actor,
	orderID, idempotencyKey string,
) (ProfessionalArrivalObservationResult, bool, error) {
	order, policy, err := s.resolveOrderPolicy(ctx, actor.TenantID, orderID)
	if err != nil {
		return ProfessionalArrivalObservationResult{}, false, err
	}
	return s.Store.RecordProfessionalArrivalObservation(ctx, actor, order.OrderID, idempotencyKey, policy, s.Consent)
}
