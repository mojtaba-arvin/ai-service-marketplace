package marketplace

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
)

var (
	ErrReferralServiceUnavailable = errors.New("referral service is unavailable")
	ErrReferralTokenInvalid = errors.New("invalid referral token")
	ErrReferralTokenExpiry = errors.New("referral token expiry must be explicitly set in the future")
	ErrReferralSelfReferral = errors.New("self-referral is not eligible")
	ErrReferralTokenNotFound = errors.New("referral token not found")
	ErrReferralNotEligible = errors.New("referral token is not eligible for this customer's first order")
)

type ReferralAttributor interface {
	CreateReferralToken(context.Context, Actor, time.Time) (string, string, time.Time, error)
	ValidateReferralToken(context.Context, Actor, string) error
	DisableReferralToken(context.Context, Actor, string) error
	AttributeFirstOrder(context.Context, pgx.Tx, Actor, Order, string) error
}

// CreateScheduledOrderWithReferral keeps Orders authoritative for order
// creation and first-order detection. Growth receives the same transaction
// only to append its own attribution and eligibility-claim records.
func (s *Store) CreateScheduledOrderWithReferral(
	ctx context.Context,
	actor Actor,
	idempotencyKey, menuID string,
	scheduledAt time.Time,
	country, region, city, area, savedAddressID string,
	answersJSON []byte,
	referralToken string,
	attributor ReferralAttributor,
) (Order, bool, error) {
	referralToken = strings.TrimSpace(referralToken)
	if referralToken == "" {
		return s.CreateScheduledOrderWithAddressAndAnswers(ctx, actor, idempotencyKey, menuID,
			scheduledAt, country, region, city, area, savedAddressID, answersJSON)
	}
	if attributor == nil {
		return Order{}, false, ErrReferralServiceUnavailable
	}
	fingerprint := sha256.Sum256([]byte(referralToken))
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Order{}, false, err
	}
	defer tx.Rollback(ctx)

	order, created, err := s.createScheduledOrderWithTx(ctx, tx, actor, idempotencyKey, menuID, "",
		scheduledAt, country, region, city, area, savedAddressID, answersJSON, true, fingerprint[:], "", false, nil, "", "", "")
	if err != nil {
		return Order{}, false, err
	}
	if created {
		if err = attributor.AttributeFirstOrder(ctx, tx, actor, order, referralToken); err != nil {
			return Order{}, false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Order{}, false, err
	}
	return order, created, nil
}

type growthReferralAdapter struct {
	repository *growth.ReferralPostgresRepository
}

func NewGrowthReferralAttributor(db *pgxpool.Pool) (ReferralAttributor, error) {
	repository, err := growth.NewReferralPostgresRepository(db)
	if err != nil {
		return nil, mapGrowthReferralError(err)
	}
	return &growthReferralAdapter{repository: repository}, nil
}

func growthReferralActor(actor Actor) growth.ReferralActor {
	return growth.ReferralActor{SubjectID: actor.SubjectID, TenantID: actor.TenantID, Role: string(actor.Role)}
}

func mapGrowthReferralError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, growth.ErrReferralServiceUnavailable):
		return ErrReferralServiceUnavailable
	case errors.Is(err, growth.ErrReferralForbidden):
		return ErrForbidden
	case errors.Is(err, growth.ErrInvalidReferralExpiry):
		return ErrReferralTokenExpiry
	case errors.Is(err, growth.ErrReferralSelfReferral):
		return ErrReferralSelfReferral
	case errors.Is(err, growth.ErrInvalidReferralToken):
		return ErrReferralTokenInvalid
	case errors.Is(err, growth.ErrReferralTokenNotFound):
		return ErrReferralTokenNotFound
	default:
		return err
	}
}

func (a *growthReferralAdapter) CreateReferralToken(ctx context.Context, actor Actor, expiresAt time.Time) (string, string, time.Time, error) {
	if a == nil || a.repository == nil {
		return "", "", time.Time{}, ErrReferralServiceUnavailable
	}
	id, token, expiry, err := a.repository.CreateReferralToken(ctx, growthReferralActor(actor), expiresAt)
	return id, token, expiry, mapGrowthReferralError(err)
}

func (a *growthReferralAdapter) ValidateReferralToken(ctx context.Context, actor Actor, token string) error {
	if a == nil || a.repository == nil {
		return ErrReferralServiceUnavailable
	}
	return mapGrowthReferralError(a.repository.ValidateReferralToken(ctx, growthReferralActor(actor), token))
}

func (a *growthReferralAdapter) DisableReferralToken(ctx context.Context, actor Actor, tokenID string) error {
	if a == nil || a.repository == nil {
		return ErrReferralServiceUnavailable
	}
	return mapGrowthReferralError(a.repository.DisableReferralToken(ctx, growthReferralActor(actor), tokenID))
}

func (a *growthReferralAdapter) AttributeFirstOrder(ctx context.Context, tx pgx.Tx, actor Actor, order Order, token string) error {
	if a == nil || a.repository == nil {
		return ErrReferralServiceUnavailable
	}
	growthOrder := growth.ReferralOrder{ID: order.ID, CustomerID: order.CustomerID}
	return mapGrowthReferralError(a.repository.AttributeFirstOrder(ctx, tx, growthReferralActor(actor), growthOrder, token))
}
