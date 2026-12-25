package marketplace

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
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

	_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", actor.TenantID+"\x00"+actor.SubjectID)
	if err != nil { return Order{}, false, err }

	var replayExists bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM orders WHERE tenant_id=$1 AND customer_id=$2 AND idempotency_key=$3
	)`, actor.TenantID, actor.SubjectID, strings.TrimSpace(idempotencyKey)).Scan(&replayExists)
	if err != nil {
		return Order{}, false, err
	}
	if !replayExists {
		var hasPriorOrder bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM orders WHERE tenant_id=$1 AND customer_id=$2
		)`, actor.TenantID, actor.SubjectID).Scan(&hasPriorOrder)
		if err != nil {
			return Order{}, false, err
		}
		if hasPriorOrder {
			return Order{}, false, ErrReferralNotEligible
		}
	}

	order, created, err := s.createScheduledOrderWithTx(ctx, tx, actor, idempotencyKey, menuID, "",
		scheduledAt, country, region, city, area, savedAddressID, answersJSON, true, fingerprint[:])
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
