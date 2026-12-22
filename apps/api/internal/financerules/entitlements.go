package financerules

import (
	"context"
	"strings"
	"time"
)

type EntitlementState string

const (
	EntitlementStateIssued   EntitlementState = EntitlementIssued
	EntitlementStateRedeemed EntitlementState = "redeemed"
	EntitlementStateExpired  EntitlementState = "expired"
	EntitlementStateRevoked  EntitlementState = "revoked"
)

const (
	ActionRedeemEntitlement Action = "finance:entitlements:redeem"
	ActionExpireEntitlement Action = "finance:entitlements:expire"
	ActionRevokeEntitlement Action = "finance:entitlements:revoke"
)

type EntitlementRecord struct {
	ID                  string
	TenantID            string
	Kind                Kind
	ValueClass          ValueClass
	ValueMinor          int64
	Currency            string
	RuleID              string
	RuleVersion         int
	SourceOrderID       string
	SourceAttributionID string
	State               EntitlementState
	ExpiresAt           *time.Time
	IssuedAt            time.Time
	RedeemedAt          time.Time
	ExpiredAt           time.Time
	RevokedAt           time.Time
}

type EntitlementTransition struct {
	TenantID      string
	EntitlementID string
	Expected      EntitlementState
	Next          EntitlementState
	ActorID       string
	Reason        string
	At            time.Time
}

// EntitlementRepository must compare the expected state under a row lock and
// append the transition event in the same transaction. Value, currency, rule,
// source attribution and expiry are immutable after issuance.
type EntitlementRepository interface {
	GetEntitlement(context.Context, string, string) (EntitlementRecord, error)
	TransitionEntitlement(context.Context, EntitlementTransition) (EntitlementRecord, error)
}

type EntitlementService struct {
	Repository EntitlementRepository
	Grants     GrantChecker
	Now        func() time.Time
}

func (s EntitlementService) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s EntitlementService) authorize(ctx context.Context, actor Actor, action Action) error {
	if s.Grants == nil || strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.IdentityID) == "" {
		return ErrApplicationDenied
	}
	allowed, err := s.Grants.HasGrant(ctx, actor.TenantID, actor.IdentityID, action)
	if err != nil || !allowed {
		return ErrApplicationDenied
	}
	return nil
}

func (s EntitlementService) Redeem(ctx context.Context, actor Actor, entitlementID, reason string) (EntitlementRecord, error) {
	return s.transition(ctx, actor, entitlementID, reason, ActionRedeemEntitlement,
		EntitlementStateIssued, EntitlementStateRedeemed, func(record EntitlementRecord, now time.Time) error {
			if record.ExpiresAt != nil && !now.Before(*record.ExpiresAt) {
				return ErrLifecycleConflict
			}
			return nil
		})
}

// Expire is explicit: it never invents an expiry date. Only an entitlement
// carrying an adopter-supplied ExpiresAt can be expired, and only once due.
func (s EntitlementService) Expire(ctx context.Context, actor Actor, entitlementID, reason string) (EntitlementRecord, error) {
	return s.transition(ctx, actor, entitlementID, reason, ActionExpireEntitlement,
		EntitlementStateIssued, EntitlementStateExpired, func(record EntitlementRecord, now time.Time) error {
			if record.ExpiresAt == nil || now.Before(*record.ExpiresAt) {
				return ErrLifecycleConflict
			}
			return nil
		})
}

func (s EntitlementService) Revoke(ctx context.Context, actor Actor, entitlementID, reason string) (EntitlementRecord, error) {
	return s.transition(ctx, actor, entitlementID, reason, ActionRevokeEntitlement,
		EntitlementStateIssued, EntitlementStateRevoked, nil)
}

func (s EntitlementService) transition(
	ctx context.Context,
	actor Actor,
	entitlementID string,
	reason string,
	action Action,
	expected EntitlementState,
	next EntitlementState,
	validate func(EntitlementRecord, time.Time) error,
) (EntitlementRecord, error) {
	if err := s.authorize(ctx, actor, action); err != nil {
		return EntitlementRecord{}, err
	}
	if s.Repository == nil || strings.TrimSpace(entitlementID) == "" {
		return EntitlementRecord{}, ErrInvalidInput
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return EntitlementRecord{}, ErrInvalidInput
	}
	record, err := s.Repository.GetEntitlement(ctx, actor.TenantID, entitlementID)
	if err != nil {
		return EntitlementRecord{}, err
	}
	if record.TenantID != actor.TenantID || record.ID != entitlementID ||
		record.ValueClass != NonCashEntitlement || record.State != expected ||
		record.ValueMinor < 0 || !validCurrency(record.Currency) ||
		record.RuleID == "" || record.RuleVersion < 1 ||
		record.SourceOrderID == "" || record.SourceAttributionID == "" {
		return EntitlementRecord{}, ErrLifecycleConflict
	}
	now := s.now()
	if validate != nil {
		if err := validate(record, now); err != nil {
			return EntitlementRecord{}, err
		}
	}
	return s.Repository.TransitionEntitlement(ctx, EntitlementTransition{
		TenantID: actor.TenantID, EntitlementID: entitlementID,
		Expected: expected, Next: next, ActorID: actor.IdentityID,
		Reason: reason, At: now,
	})
}
