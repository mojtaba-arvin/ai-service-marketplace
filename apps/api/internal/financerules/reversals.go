package financerules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrApplicationNotReversible = errors.New("finance rule application cannot be reversed")

const ActionReverseApplication Action = "finance:rules:reverse"

type ApplicationReversalCommand struct {
	Actor          Actor
	ApplicationID  string
	IdempotencyKey string
	Reason         string
}

type ApplicationReversal struct {
	ID                    string
	TenantID              string
	ApplicationID         string
	IdempotencyKey        string
	Fingerprint           string
	ActorID               string
	Reason                string
	ReversalJournalID     string
	RevokedEntitlementID  string
	CreatedAt             time.Time
}

type ApplicationLookup interface {
	GetApplication(context.Context, string, string) (ApplicationRecord, error)
}

// ApplicationReversalRepository must atomically append a reversal record and
// create a compensating immutable journal for cash applications, or revoke
// the original still-issued entitlement for non-cash applications. It must
// reject reversal of redeemed entitlements and never edit the original effect.
type ApplicationReversalRepository interface {
	Reverse(context.Context, ApplicationRecord, ApplicationReversal) (ApplicationReversal, bool, error)
}

type ApplicationReversalService struct {
	Applications ApplicationLookup
	Repository   ApplicationReversalRepository
	Grants       GrantChecker
	Now          func() time.Time
}

func (s ApplicationReversalService) Reverse(ctx context.Context, command ApplicationReversalCommand) (ApplicationReversal, bool, error) {
	if s.Grants == nil || strings.TrimSpace(command.Actor.TenantID) == "" ||
		strings.TrimSpace(command.Actor.IdentityID) == "" {
		return ApplicationReversal{}, false, ErrApplicationDenied
	}
	allowed, err := s.Grants.HasGrant(ctx, command.Actor.TenantID, command.Actor.IdentityID, ActionReverseApplication)
	if err != nil || !allowed {
		return ApplicationReversal{}, false, ErrApplicationDenied
	}
	if s.Applications == nil || s.Repository == nil || strings.TrimSpace(command.ApplicationID) == "" ||
		command.IdempotencyKey == "" || strings.TrimSpace(command.IdempotencyKey) != command.IdempotencyKey ||
		len(command.IdempotencyKey) > 200 {
		return ApplicationReversal{}, false, ErrInvalidInput
	}
	reason := strings.TrimSpace(command.Reason)
	if reason == "" || len(reason) > 500 {
		return ApplicationReversal{}, false, ErrInvalidInput
	}
	original, err := s.Applications.GetApplication(ctx, command.Actor.TenantID, command.ApplicationID)
	if err != nil {
		return ApplicationReversal{}, false, err
	}
	if original.TenantID != command.Actor.TenantID || original.ID != command.ApplicationID ||
		original.Fingerprint == "" || original.EffectKind == EffectNoop {
		return ApplicationReversal{}, false, ErrApplicationNotReversible
	}
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	payload, err := json.Marshal(struct {
		TenantID       string `json:"tenant_id"`
		ActorID        string `json:"actor_id"`
		ApplicationID  string `json:"application_id"`
		OriginalHash   string `json:"original_hash"`
		IdempotencyKey string `json:"idempotency_key"`
		Reason         string `json:"reason"`
	}{
		TenantID: command.Actor.TenantID, ActorID: command.Actor.IdentityID,
		ApplicationID: original.ID, OriginalHash: original.Fingerprint,
		IdempotencyKey: command.IdempotencyKey, Reason: reason,
	})
	if err != nil {
		return ApplicationReversal{}, false, err
	}
	fingerprint := sha256.Sum256(payload)
	effectKey := sha256.Sum256([]byte(command.Actor.TenantID + "\x00" + command.IdempotencyKey))
	reversal := ApplicationReversal{
		TenantID: command.Actor.TenantID, ApplicationID: original.ID,
		IdempotencyKey: command.IdempotencyKey, Fingerprint: hex.EncodeToString(fingerprint[:]),
		ActorID: command.Actor.IdentityID, Reason: reason, CreatedAt: now,
	}
	// The coordinator's transaction adapter uses this deterministic key for
	// the compensating journal or entitlement revocation event.
	reversal.ID = "finance-reversal-" + hex.EncodeToString(effectKey[:])
	result, replayed, err := s.Repository.Reverse(ctx, original, reversal)
	if err != nil {
		return ApplicationReversal{}, false, err
	}
	if result.TenantID != reversal.TenantID || result.ApplicationID != reversal.ApplicationID ||
		result.IdempotencyKey != reversal.IdempotencyKey || result.Fingerprint != reversal.Fingerprint {
		return ApplicationReversal{}, false, ErrApplicationConflict
	}
	switch original.EffectKind {
	case EffectCash:
		if original.JournalID == "" || result.ReversalJournalID == "" {
			return ApplicationReversal{}, false, ErrApplicationUnavailable
		}
	case EffectEntitlement:
		if original.EntitlementID == "" || result.RevokedEntitlementID != original.EntitlementID {
			return ApplicationReversal{}, false, ErrApplicationUnavailable
		}
	default:
		return ApplicationReversal{}, false, ErrApplicationNotReversible
	}
	return result, replayed, nil
}
