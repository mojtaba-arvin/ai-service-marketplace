// Package financerules evaluates explicit, market-scoped financial rules.
// It contains no default rates or legal/tax policy and never moves money.
package financerules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"
)

var (
	ErrInvalidRule = errors.New("invalid finance rule")
	ErrNoApplicableRule = errors.New("no active finance rule applies")
	ErrAmbiguousRule = errors.New("finance rule precedence is ambiguous")
	ErrInvalidInput = errors.New("invalid finance calculation input")
	ErrOverflow = errors.New("finance calculation exceeds integer minor-unit range")
)

type Kind string

const (
	Commission Kind = "commission"
	Reward Kind = "reward"
	Penalty Kind = "penalty"
	Coupon Kind = "coupon"
	Credit Kind = "credit"
)

type Basis string

const (
	FixedMinor Basis = "fixed_minor"
	Percentage Basis = "percentage"
)

type Rounding string

const (
	HalfUp Rounding = "half_up"
	Down Rounding = "down"
	Up Rounding = "up"
)

type RuleStatus string

const (
	StatusDraft RuleStatus = "draft"
	StatusPreview RuleStatus = "preview"
	StatusApproved RuleStatus = "approved"
	StatusScheduled RuleStatus = "scheduled"
	StatusActive RuleStatus = "active"
	StatusRetired RuleStatus = "retired"
)

type ValueClass string

const (
	Cash ValueClass = "cash"
	NonCashEntitlement ValueClass = "non_cash_entitlement"
)

type EntitlementExpiryPolicy string

const (
	EntitlementExpiryNone EntitlementExpiryPolicy = "none"
	EntitlementExpiryAfterDuration EntitlementExpiryPolicy = "after_duration"
)

// MaxEntitlementExpiryDurationSeconds is the largest duration representable
// by time.Duration without nanosecond overflow.
const MaxEntitlementExpiryDurationSeconds int64 = (1<<63 - 1) / int64(time.Second)

type Rule struct {
	ID string `json:"id"`
	Version int `json:"version"`
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	Kind Kind `json:"kind"`
	ValueClass ValueClass `json:"value_class"`
	// Legacy non-cash versions may omit expiry policy and retain no-expiry
	// behavior. New non-cash versions must explicitly choose none or after_duration.
	// Cash rules must leave both fields empty.
	EntitlementExpiryPolicy EntitlementExpiryPolicy `json:"entitlement_expiry_policy,omitempty"`
	EntitlementExpiryDurationSeconds *int64 `json:"entitlement_expiry_duration_seconds,omitempty"`
	Status RuleStatus `json:"status"`
	Basis Basis `json:"basis"`
	// Rate is adopter-supplied basis points for Percentage or minor units for FixedMinor.
	// Zero is a valid explicit value; no market/legal default is inferred.
	Rate int64 `json:"rate"`
	Rounding Rounding `json:"rounding"`
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil *time.Time `json:"effective_until,omitempty"`
	Priority int `json:"priority"`
	MinimumMinor *int64 `json:"minimum_minor,omitempty"`
	MaximumMinor *int64 `json:"maximum_minor,omitempty"`
	Provenance string `json:"provenance"`
	ApprovalID string `json:"approval_id,omitempty"`
	ApprovedAt *time.Time `json:"approved_at,omitempty"`
}

type Input struct {
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	At time.Time `json:"at"`
	BasisMinor int64 `json:"basis_minor"`
	SourceID string `json:"source_id"`
}

type Result struct {
	RuleID string `json:"rule_id"`
	RuleVersion int `json:"rule_version"`
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	Kind Kind `json:"kind"`
	ValueClass ValueClass `json:"value_class"`
	BasisMinor int64 `json:"basis_minor"`
	AmountMinor int64 `json:"amount_minor"`
	PreviewOnly bool `json:"preview_only"`
	InputHash string `json:"input_hash"`
	ApplicationHash string `json:"application_hash"`
	RuleSnapshot json.RawMessage `json:"rule_snapshot"`
}

func Validate(r Rule) error {
	validKind := r.Kind == Commission || r.Kind == Reward || r.Kind == Penalty || r.Kind == Coupon || r.Kind == Credit
	validStatus := r.Status == StatusDraft || r.Status == StatusPreview || r.Status == StatusApproved ||
		r.Status == StatusScheduled || r.Status == StatusActive || r.Status == StatusRetired
	requiresApproval := r.Status == StatusApproved || r.Status == StatusScheduled ||
		r.Status == StatusActive || r.Status == StatusRetired
	if strings.TrimSpace(r.ID) == "" || len(r.ID) > 120 || r.Version < 1 ||
		!validMarket(r.MarketID) || !validCurrency(r.Currency) || !validKind ||
		(r.ValueClass != Cash && r.ValueClass != NonCashEntitlement) || !validStatus ||
		(r.Basis != FixedMinor && r.Basis != Percentage) || r.Rate < 0 ||
		r.EffectiveFrom.IsZero() || strings.TrimSpace(r.Provenance) == "" || len(strings.TrimSpace(r.Provenance)) > 2000 ||
		(r.Rounding != HalfUp && r.Rounding != Down && r.Rounding != Up) {
		return ErrInvalidRule
	}
	if requiresApproval && (strings.TrimSpace(r.ApprovalID) == "" || len(strings.TrimSpace(r.ApprovalID)) > 200 || r.ApprovedAt == nil || r.ApprovedAt.IsZero() || r.ApprovedAt.After(r.EffectiveFrom)) {
		return ErrInvalidRule
	}
	if !requiresApproval && (r.ApprovalID != "" || r.ApprovedAt != nil) {
		return ErrInvalidRule
	}
	if r.EffectiveUntil != nil && !r.EffectiveUntil.After(r.EffectiveFrom) {
		return ErrInvalidRule
	}
	if r.MinimumMinor != nil && *r.MinimumMinor < 0 {
		return ErrInvalidRule
	}
	if r.MaximumMinor != nil && *r.MaximumMinor < 0 {
		return ErrInvalidRule
	}
	if r.MinimumMinor != nil && r.MaximumMinor != nil && *r.MinimumMinor > *r.MaximumMinor {
		return ErrInvalidRule
	}
	if err:=validateEntitlementExpiryPolicy(r,false);err!=nil{return err}
	return nil
}

// ValidateForAuthoring rejects legacy-implicit expiry policy on new rule
// versions. Validate remains compatible with already-persisted legacy versions.
func ValidateForAuthoring(r Rule) error {
	if err:=Validate(r);err!=nil{return err}
	return validateEntitlementExpiryPolicy(r,true)
}

func validateEntitlementExpiryPolicy(r Rule, requireExplicit bool) error {
	switch r.ValueClass {
	case Cash:
		if r.EntitlementExpiryPolicy!=""||r.EntitlementExpiryDurationSeconds!=nil{return ErrInvalidRule}
	case NonCashEntitlement:
		switch r.EntitlementExpiryPolicy {
		case "":
			if requireExplicit||r.EntitlementExpiryDurationSeconds!=nil{return ErrInvalidRule}
		case EntitlementExpiryNone:
			if r.EntitlementExpiryDurationSeconds!=nil{return ErrInvalidRule}
		case EntitlementExpiryAfterDuration:
			if r.EntitlementExpiryDurationSeconds==nil||*r.EntitlementExpiryDurationSeconds<1||
				*r.EntitlementExpiryDurationSeconds>MaxEntitlementExpiryDurationSeconds{return ErrInvalidRule}
		default:
			return ErrInvalidRule
		}
	default:
		return ErrInvalidRule
	}
	return nil
}

func validMarket(s string) bool {
	if len(s) < 2 || len(s) > 8 { return false }
	for _, c := range s { if c < 'A' || c > 'Z' { return false } }
	return true
}

func validCurrency(s string) bool {
	if len(s) != 3 { return false }
	for _, c := range s { if c < 'A' || c > 'Z' { return false } }
	return true
}

func withinEffectiveInterval(r Rule, at time.Time) bool {
	return !at.Before(r.EffectiveFrom) && (r.EffectiveUntil == nil || at.Before(*r.EffectiveUntil))
}

// Resolve selects only explicitly active rules in the exact market/currency scope.
// Highest priority wins; equal-priority overlap fails closed.
func Resolve(rules []Rule, market, currency string, at time.Time) (Rule, error) {
	if !validMarket(market) || !validCurrency(currency) || at.IsZero() {
		return Rule{}, ErrInvalidInput
	}
	var eligible []Rule
	for _, r := range rules {
		if err := Validate(r); err != nil {
			return Rule{}, fmt.Errorf("%w: %v", ErrInvalidRule, err)
		}
		if r.Status == StatusActive && r.MarketID == market && r.Currency == currency && withinEffectiveInterval(r, at) {
			eligible = append(eligible, r)
		}
	}
	if len(eligible) == 0 { return Rule{}, ErrNoApplicableRule }
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].Priority != eligible[j].Priority { return eligible[i].Priority > eligible[j].Priority }
		if eligible[i].ID != eligible[j].ID { return eligible[i].ID < eligible[j].ID }
		return eligible[i].Version < eligible[j].Version
	})
	if len(eligible) > 1 && eligible[0].Priority == eligible[1].Priority {
		return Rule{}, ErrAmbiguousRule
	}
	return eligible[0], nil
}

// Calculate is a deterministic preview/evaluation only. It never writes a ledger,
// redeems a coupon, issues a credit or otherwise moves money/value.
func Calculate(r Rule, in Input) (Result, error) {
	if err := Validate(r); err != nil { return Result{}, err }
	if r.Status == StatusRetired || in.MarketID != r.MarketID || in.Currency != r.Currency ||
		in.At.IsZero() || in.SourceID == "" || in.BasisMinor < 0 || !withinEffectiveInterval(r, in.At) {
		return Result{}, ErrInvalidInput
	}
	var amount *big.Int
	if r.Basis == FixedMinor {
		amount = big.NewInt(r.Rate)
	} else {
		product := new(big.Int).Mul(big.NewInt(in.BasisMinor), big.NewInt(r.Rate))
		denominator := big.NewInt(10000)
		quotient, remainder := new(big.Int).QuoRem(product, denominator, new(big.Int))
		switch r.Rounding {
		case HalfUp:
			if new(big.Int).Mul(remainder, big.NewInt(2)).Cmp(denominator) >= 0 { quotient.Add(quotient, big.NewInt(1)) }
		case Up:
			if remainder.Sign() > 0 { quotient.Add(quotient, big.NewInt(1)) }
		case Down:
		default:
			return Result{}, ErrInvalidRule
		}
		amount = quotient
	}
	if r.MinimumMinor != nil && amount.Cmp(big.NewInt(*r.MinimumMinor)) < 0 { amount = big.NewInt(*r.MinimumMinor) }
	if r.MaximumMinor != nil && amount.Cmp(big.NewInt(*r.MaximumMinor)) > 0 { amount = big.NewInt(*r.MaximumMinor) }
	if !amount.IsInt64() || amount.Sign() < 0 { return Result{}, ErrOverflow }

	snapshot, err := json.Marshal(r)
	if err != nil { return Result{}, err }
	canonicalInput := in
	canonicalInput.At = in.At.UTC()
	inputBytes, err := json.Marshal(canonicalInput)
	if err != nil { return Result{}, err }
	inputSum := sha256.Sum256(inputBytes)
	applicationBytes, err := json.Marshal(struct {
		Rule json.RawMessage `json:"rule"`
		Input json.RawMessage `json:"input"`
	}{Rule: snapshot, Input: inputBytes})
	if err != nil { return Result{}, err }
	applicationSum := sha256.Sum256(applicationBytes)
	return Result{
		RuleID: r.ID, RuleVersion: r.Version, MarketID: r.MarketID, Currency: r.Currency,
		Kind: r.Kind, ValueClass: r.ValueClass, BasisMinor: in.BasisMinor, AmountMinor: amount.Int64(),
		PreviewOnly: r.Status != StatusActive, InputHash: hex.EncodeToString(inputSum[:]),
		ApplicationHash: hex.EncodeToString(applicationSum[:]), RuleSnapshot: snapshot,
	}, nil
}
