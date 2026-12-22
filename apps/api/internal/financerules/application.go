package financerules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrApplicationConflict   = errors.New("finance rule application idempotency conflict")
	ErrApplicationDenied     = errors.New("finance rule application denied")
	ErrApplicationUnavailable = errors.New("finance rule application unavailable")
)

const ActionApply Action = "finance:rules:apply"

type EffectKind string

const (
	EffectNoop        EffectKind = "no_effect"
	EffectCash        EffectKind = "cash_journal"
	EffectEntitlement EffectKind = "non_cash_entitlement"
)

const EntitlementIssued = "issued"

type ApplicationCommand struct {
	Actor          Actor
	RuleID         string
	RuleVersion    int
	SourceID       string
	IdempotencyKey string
	Reason         string
}

// SourceAttribution is returned only by the trusted server-side resolver.
// Verified means the resolver has checked the source order and any required
// payment/journal attribution; callers must never populate this from a request.
type SourceAttribution struct {
	TenantID        string
	AttributionID   string
	Verified        bool
	Input           Input
}

type SourceResolver interface {
	Resolve(context.Context, string, string) (SourceAttribution, error)
}

type CashJournalRequest struct {
	IdempotencyKey  string
	TenantID        string
	MarketID        string
	SourceOrderID   string
	AttributionID   string
	RuleID          string
	RuleVersion     int
	Kind            Kind
	Currency        string
	AmountMinor     int64
	Reason          string
	RuleSnapshot    json.RawMessage
}

type EntitlementIssueRequest struct {
	IdempotencyKey  string
	TenantID        string
	MarketID        string
	SourceOrderID   string
	AttributionID   string
	RuleID          string
	RuleVersion     int
	Kind            Kind
	Currency        string
	ValueMinor      int64
	State           string
	Reason          string
	RuleSnapshot    json.RawMessage
}

type ApplicationEffect struct {
	Kind        EffectKind
	Cash        *CashJournalRequest
	Entitlement *EntitlementIssueRequest
}

type ApplicationRecord struct {
	ID               string
	TenantID         string
	IdempotencyKey   string
	Fingerprint      string
	ActorID          string
	SourceOrderID    string
	SourceAttributionID string
	RuleID           string
	RuleVersion      int
	MarketID         string
	Currency         string
	AmountMinor      int64
	EffectKind       EffectKind
	JournalID        string
	EntitlementID    string
	InputHash        string
	ApplicationHash string
	RuleSnapshot     json.RawMessage
	Reason           string
	AppliedAt        time.Time
}

// ApplicationRepository is the atomic persistence boundary owned by the
// shared integration coordinator. Apply must enforce a unique (tenant_id,
// idempotency_key), return the original record for an identical fingerprint,
// and reject a changed fingerprint. In the same transaction it must create
// a balanced immutable journal for EffectCash, issue one non-cash entitlement
// for EffectEntitlement, or persist only the application for EffectNoop.
// Missing account mappings or unavailable ledger integration must fail closed.
// Journal/entitlement creation and application provenance must never be split
// into independently committed effects.
type ApplicationRepository interface {
	Apply(context.Context, ApplicationRecord, ApplicationEffect) (ApplicationRecord, bool, error)
}

// ApplicationIdempotencyLookup is an optional fast path for returning an
// already-committed application before revalidating mutable market/order state.
// The repository remains responsible for transactional idempotency in Apply.
type ApplicationIdempotencyLookup interface {
	GetByIdempotencyKey(context.Context, string, string) (ApplicationRecord, error)
}

type ApplicationService struct {
	Rules        Repository
	Applications ApplicationRepository
	Sources      SourceResolver
	Grants       GrantChecker
	Markets      MarketEligibility
	Now          func() time.Time
}

func (s ApplicationService) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s ApplicationService) authorize(ctx context.Context, actor Actor) error {
	if s.Grants == nil || strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.IdentityID) == "" {
		return ErrApplicationDenied
	}
	allowed, err := s.Grants.HasGrant(ctx, actor.TenantID, actor.IdentityID, ActionApply)
	if err != nil || !allowed {
		return ErrApplicationDenied
	}
	return nil
}

// Apply evaluates one explicitly active, tenant-scoped rule and submits an
// immutable effect plan through the idempotent repository boundary. It does
// not choose ledger accounts, infer policy, or call an external provider.
func (s ApplicationService) Apply(ctx context.Context, command ApplicationCommand) (ApplicationRecord, bool, error) {
	if err := s.authorize(ctx, command.Actor); err != nil {
		return ApplicationRecord{}, false, err
	}
	if s.Rules == nil || s.Applications == nil || s.Sources == nil || s.Markets == nil ||
		strings.TrimSpace(command.RuleID) == "" || command.RuleVersion < 1 ||
		command.SourceID == "" || strings.TrimSpace(command.SourceID) != command.SourceID ||
		len(command.SourceID) > 200 || command.IdempotencyKey == "" ||
		strings.TrimSpace(command.IdempotencyKey) != command.IdempotencyKey ||
		len(command.IdempotencyKey) > 200 {
		return ApplicationRecord{}, false, ErrInvalidInput
	}
	reason := strings.TrimSpace(command.Reason)
	if reason == "" || len(reason) > 500 {
		return ApplicationRecord{}, false, ErrInvalidInput
	}

	// A committed application is immutable evidence. Replay it before checking
	// current market enablement, order state or rule publication status; those
	// mutable conditions must not make a safe retry manufacture a new effect.
	if lookup, ok := s.Applications.(ApplicationIdempotencyLookup); ok {
		existing, lookupErr := lookup.GetByIdempotencyKey(ctx, command.Actor.TenantID, command.IdempotencyKey)
		if lookupErr == nil {
			if existing.TenantID != command.Actor.TenantID || existing.IdempotencyKey != command.IdempotencyKey ||
				existing.ActorID != command.Actor.IdentityID || existing.SourceOrderID != command.SourceID ||
				existing.RuleID != command.RuleID || existing.RuleVersion != command.RuleVersion ||
				existing.Reason != reason {
				return ApplicationRecord{}, false, ErrApplicationConflict
			}
			return existing, true, nil
		}
		if !errors.Is(lookupErr, ErrApplicationUnavailable) {
			return ApplicationRecord{}, false, lookupErr
		}
	}

	source, err := s.Sources.Resolve(ctx, command.Actor.TenantID, command.SourceID)
	if err != nil {
		return ApplicationRecord{}, false, err
	}
	if !source.Verified || source.TenantID != command.Actor.TenantID ||
		source.AttributionID == "" || strings.TrimSpace(source.AttributionID) != source.AttributionID ||
		source.Input.SourceID != command.SourceID || source.Input.At.IsZero() || source.Input.BasisMinor < 0 {
		return ApplicationRecord{}, false, ErrInvalidInput
	}

	record, err := s.Rules.Get(ctx, command.Actor.TenantID, command.RuleID, command.RuleVersion)
	if err != nil {
		return ApplicationRecord{}, false, err
	}
	if record.TenantID != command.Actor.TenantID || record.Rule.ID != command.RuleID ||
		record.Rule.Version != command.RuleVersion || record.Rule.Status != StatusActive {
		return ApplicationRecord{}, false, ErrInvalidRule
	}
	enabled, err := s.Markets.Enabled(ctx, command.Actor.TenantID, record.Rule.MarketID)
	if err != nil || !enabled {
		return ApplicationRecord{}, false, ErrApplicationUnavailable
	}
	if source.Input.MarketID != record.Rule.MarketID || source.Input.Currency != record.Rule.Currency {
		return ApplicationRecord{}, false, ErrInvalidInput
	}
	result, err := Calculate(record.Rule, source.Input)
	if err != nil {
		return ApplicationRecord{}, false, err
	}
	if result.PreviewOnly {
		return ApplicationRecord{}, false, ErrInvalidRule
	}

	fingerprint, err := applicationFingerprint(command.Actor.TenantID, command.Actor.IdentityID,
		command.SourceID, source.AttributionID, reason, record.Rule, result)
	if err != nil {
		return ApplicationRecord{}, false, err
	}
	effectKey := stableEffectKey(command.Actor.TenantID, command.IdempotencyKey)
	effect := ApplicationEffect{Kind: EffectNoop}
	switch {
	case result.AmountMinor == 0:
		// Record zero-value outcomes without manufacturing a zero-value journal
		// or an entitlement that has no value.
	case record.Rule.ValueClass == Cash:
		effect.Kind = EffectCash
		effect.Cash = &CashJournalRequest{
			IdempotencyKey: effectKey, TenantID: command.Actor.TenantID,
			MarketID: record.Rule.MarketID, SourceOrderID: command.SourceID,
			AttributionID: source.AttributionID, RuleID: record.Rule.ID,
			RuleVersion: record.Rule.Version, Kind: record.Rule.Kind,
			Currency: record.Rule.Currency, AmountMinor: result.AmountMinor,
			Reason: reason, RuleSnapshot: append(json.RawMessage(nil), result.RuleSnapshot...),
		}
	case record.Rule.ValueClass == NonCashEntitlement:
		effect.Kind = EffectEntitlement
		effect.Entitlement = &EntitlementIssueRequest{
			IdempotencyKey: effectKey, TenantID: command.Actor.TenantID,
			MarketID: record.Rule.MarketID, SourceOrderID: command.SourceID,
			AttributionID: source.AttributionID, RuleID: record.Rule.ID,
			RuleVersion: record.Rule.Version, Kind: record.Rule.Kind,
			Currency: record.Rule.Currency, ValueMinor: result.AmountMinor,
			State: EntitlementIssued, Reason: reason,
			RuleSnapshot: append(json.RawMessage(nil), result.RuleSnapshot...),
		}
	default:
		return ApplicationRecord{}, false, ErrInvalidRule
	}

	application := ApplicationRecord{
		TenantID: command.Actor.TenantID, IdempotencyKey: command.IdempotencyKey,
		Fingerprint: fingerprint, ActorID: command.Actor.IdentityID,
		SourceOrderID: command.SourceID, SourceAttributionID: source.AttributionID,
		RuleID: record.Rule.ID, RuleVersion: record.Rule.Version,
		MarketID: record.Rule.MarketID, Currency: record.Rule.Currency,
		AmountMinor: result.AmountMinor, EffectKind: effect.Kind,
		InputHash: result.InputHash, ApplicationHash: result.ApplicationHash,
		RuleSnapshot: append(json.RawMessage(nil), result.RuleSnapshot...),
		Reason: reason, AppliedAt: s.now(),
	}
	applied, replayed, err := s.Applications.Apply(ctx, application, effect)
	if err != nil {
		return ApplicationRecord{}, false, err
	}
	if applied.TenantID != application.TenantID || applied.IdempotencyKey != application.IdempotencyKey ||
		applied.Fingerprint != application.Fingerprint || applied.RuleID != application.RuleID ||
		applied.RuleVersion != application.RuleVersion || applied.EffectKind != application.EffectKind {
		return ApplicationRecord{}, false, fmt.Errorf("%w: repository returned mismatched application", ErrApplicationConflict)
	}
	if effect.Kind == EffectCash && applied.JournalID == "" {
		return ApplicationRecord{}, false, ErrApplicationUnavailable
	}
	if effect.Kind == EffectEntitlement && applied.EntitlementID == "" {
		return ApplicationRecord{}, false, ErrApplicationUnavailable
	}
	return applied, replayed, nil
}

func applicationFingerprint(tenantID, actorID, sourceID, attributionID, reason string, rule Rule, result Result) (string, error) {
	payload := struct {
		TenantID        string `json:"tenant_id"`
		ActorID         string `json:"actor_id"`
		MarketID        string `json:"market_id"`
		SourceID        string `json:"source_id"`
		AttributionID   string `json:"attribution_id"`
		RuleID          string `json:"rule_id"`
		RuleVersion     int    `json:"rule_version"`
		InputHash       string `json:"input_hash"`
		ApplicationHash string `json:"application_hash"`
		Reason          string `json:"reason"`
	}{
		TenantID: tenantID, ActorID: actorID, MarketID: rule.MarketID,
		SourceID: sourceID, AttributionID: attributionID,
		RuleID: rule.ID, RuleVersion: rule.Version,
		InputHash: result.InputHash, ApplicationHash: result.ApplicationHash, Reason: reason,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func stableEffectKey(tenantID, idempotencyKey string) string {
	sum := sha256.Sum256([]byte(tenantID + "\x00" + idempotencyKey))
	return "finance-rule-" + hex.EncodeToString(sum[:])
}
