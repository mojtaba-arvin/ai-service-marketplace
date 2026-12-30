package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
)

var (
	ErrProfessionalTrackingPolicyUnconfigured = errors.New("professional tracking policy is unconfigured")
	ErrProfessionalTrackingInputInvalid       = errors.New("professional tracking input is invalid")
)

const (
	ProfessionalTrackingConsentPurpose              = consent.PurposeProfessionalLocationTracking
	ProfessionalTrackingReasonEligible               = "eligible"
	ProfessionalTrackingReasonCollectionDisabled     = "collection_disabled"
	ProfessionalTrackingReasonPolicyNotEffective     = "policy_not_effective"
	ProfessionalTrackingReasonPolicyExpired         = "policy_expired"
	ProfessionalTrackingReasonCoordinatesInvalid    = "coordinates_invalid"
	ProfessionalTrackingReasonAccuracyOutOfPolicy    = "accuracy_out_of_policy"
	ProfessionalTrackingReasonTimestampFuture       = "timestamp_future"
	ProfessionalTrackingReasonUpdateStale           = "location_update_stale"
	ProfessionalTrackingReasonUpdateOutOfOrder       = "location_update_out_of_order"
)

var (
	professionalTrackingPolicyIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,79}$`)
	professionalTrackingMarketPattern   = regexp.MustCompile(`^[A-Z]{2,8}$`)
	professionalTrackingLocalePattern   = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)
	professionalTrackingVersionPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	maxProfessionalTrackingSeconds      = int64(1<<63-1) / int64(time.Second)
)

// ProfessionalTrackingPolicy is adopter-supplied. The repository deliberately
// provides no retention, freshness, accuracy, legal-basis, or jurisdiction
// defaults. A policy is unusable until its approval provenance is explicit.
type ProfessionalTrackingPolicy struct {
	PolicyID             string    `json:"policy_id"`
	Version              string    `json:"version"`
	MarketCode           string    `json:"market_code"`
	Locale               string    `json:"locale"`
	EffectiveAt          time.Time `json:"effective_at"`
	ExpiresAt            time.Time `json:"expires_at,omitempty"`
	ApprovedBy           string    `json:"approved_by"`
	EvidenceRef          string    `json:"evidence_ref"`
	LegalBasisRef         string    `json:"legal_basis_ref"`
	FreshnessSeconds     int64     `json:"freshness_seconds"`
	RetentionSeconds     int64     `json:"retention_seconds"`
	MaxClockSkewSeconds  int64     `json:"max_clock_skew_seconds"`
	MaxAccuracyMeters    float64   `json:"max_accuracy_meters"`
	CollectionEnabled bool `json:"collection_enabled"`
	CustomerDisplayEnabled bool `json:"customer_display_enabled"`
	SupportAccessEnabled bool `json:"support_access_enabled"`
	SupportAccessMaxDurationSeconds int64 `json:"support_access_max_duration_seconds"`
	ArrivalObservationEnabled bool `json:"arrival_observation_enabled"`
}

type ProfessionalLocationPoint struct {
	Latitude      float64
	Longitude     float64
	AccuracyMeters float64
	CapturedAt    time.Time
}

type ProfessionalTrackingDecision struct {
	Eligible  bool
	Reason    string
	ExpiresAt time.Time
}

// ParseProfessionalTrackingPolicy rejects unknown, duplicate, or trailing
// fields so a misspelled retention/freshness control cannot weaken the policy.
func ParseProfessionalTrackingPolicy(data []byte) (ProfessionalTrackingPolicy, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return ProfessionalTrackingPolicy{}, ErrProfessionalTrackingPolicyUnconfigured
	}
	if err := rejectDuplicateIdentityPolicyKeys(data); err != nil {
		return ProfessionalTrackingPolicy{}, fmt.Errorf("%w: invalid policy document", ErrProfessionalTrackingPolicyUnconfigured)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var policy ProfessionalTrackingPolicy
	if err := decoder.Decode(&policy); err != nil {
		return ProfessionalTrackingPolicy{}, fmt.Errorf("%w: invalid policy document", ErrProfessionalTrackingPolicyUnconfigured)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ProfessionalTrackingPolicy{}, fmt.Errorf("%w: trailing policy data", ErrProfessionalTrackingPolicyUnconfigured)
	}
	if err := ValidateProfessionalTrackingPolicy(policy); err != nil {
		return ProfessionalTrackingPolicy{}, err
	}
	return policy, nil
}

func ValidateProfessionalTrackingPolicy(policy ProfessionalTrackingPolicy) error {
	if policy.PolicyID != strings.TrimSpace(policy.PolicyID) ||
		!professionalTrackingPolicyIDPattern.MatchString(policy.PolicyID) ||
		policy.Version != strings.TrimSpace(policy.Version) ||
		!professionalTrackingVersionPattern.MatchString(policy.Version) ||
		!professionalTrackingMarketPattern.MatchString(policy.MarketCode) ||
		!professionalTrackingLocalePattern.MatchString(policy.Locale) ||
		policy.EffectiveAt.IsZero() ||
		(!policy.ExpiresAt.IsZero() && !policy.ExpiresAt.After(policy.EffectiveAt)) ||
		strings.TrimSpace(policy.ApprovedBy) == "" || len(policy.ApprovedBy) > 120 ||
		policy.ApprovedBy != strings.TrimSpace(policy.ApprovedBy) ||
		strings.TrimSpace(policy.EvidenceRef) == "" || policy.EvidenceRef != strings.TrimSpace(policy.EvidenceRef) || len(policy.EvidenceRef) > 500 ||
		strings.TrimSpace(policy.LegalBasisRef) == "" || policy.LegalBasisRef != strings.TrimSpace(policy.LegalBasisRef) || len(policy.LegalBasisRef) > 500 ||
		policy.FreshnessSeconds <= 0 ||
		policy.RetentionSeconds < policy.FreshnessSeconds ||
		policy.MaxClockSkewSeconds < 0 ||
		policy.FreshnessSeconds > maxProfessionalTrackingSeconds ||
		policy.RetentionSeconds > maxProfessionalTrackingSeconds ||
		policy.MaxClockSkewSeconds > maxProfessionalTrackingSeconds ||
		policy.SupportAccessMaxDurationSeconds < 0 ||
		policy.SupportAccessMaxDurationSeconds > maxProfessionalTrackingSeconds ||
		(policy.SupportAccessEnabled && policy.SupportAccessMaxDurationSeconds <= 0) ||
		math.IsNaN(policy.MaxAccuracyMeters) || math.IsInf(policy.MaxAccuracyMeters, 0) ||
		policy.MaxAccuracyMeters <= 0 {
		return ErrProfessionalTrackingPolicyUnconfigured
	}
	return nil
}

// EvaluateProfessionalLocationUpdate is deterministic and side-effect free.
// It never stores or returns coordinates; callers must encrypt accepted points
// and keep only the returned reason/expiry metadata in ordinary logs.
func EvaluateProfessionalLocationUpdate(
	policy ProfessionalTrackingPolicy,
	point ProfessionalLocationPoint,
	databaseNow time.Time,
	lastCapturedAt *time.Time,
) (ProfessionalTrackingDecision, error) {
	if err := ValidateProfessionalTrackingPolicy(policy); err != nil {
		return ProfessionalTrackingDecision{}, err
	}
	if databaseNow.IsZero() || point.CapturedAt.IsZero() {
		return ProfessionalTrackingDecision{}, ErrProfessionalTrackingInputInvalid
	}
	decision := ProfessionalTrackingDecision{Reason: ProfessionalTrackingReasonEligible}
	now := databaseNow.UTC()
	capturedAt := point.CapturedAt.UTC()
	if now.Before(policy.EffectiveAt.UTC()) {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonPolicyNotEffective
		return decision, nil
	}
	if !policy.ExpiresAt.IsZero() && !now.Before(policy.ExpiresAt.UTC()) {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonPolicyExpired
		return decision, nil
	}
	if !policy.CollectionEnabled {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonCollectionDisabled
		return decision, nil
	}
	if math.IsNaN(point.Latitude) || math.IsInf(point.Latitude, 0) ||
		math.IsNaN(point.Longitude) || math.IsInf(point.Longitude, 0) ||
		point.Latitude < -90 || point.Latitude > 90 ||
		point.Longitude < -180 || point.Longitude > 180 {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonCoordinatesInvalid
		return decision, nil
	}
	if math.IsNaN(point.AccuracyMeters) || math.IsInf(point.AccuracyMeters, 0) ||
		point.AccuracyMeters <= 0 || point.AccuracyMeters > policy.MaxAccuracyMeters {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonAccuracyOutOfPolicy
		return decision, nil
	}
	if capturedAt.After(now.Add(time.Duration(policy.MaxClockSkewSeconds) * time.Second)) {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonTimestampFuture
		return decision, nil
	}
	if capturedAt.Before(now.Add(-time.Duration(policy.FreshnessSeconds) * time.Second)) {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonUpdateStale
		return decision, nil
	}
	if lastCapturedAt != nil && !lastCapturedAt.IsZero() && !capturedAt.After(lastCapturedAt.UTC()) {
		decision.Eligible = false
		decision.Reason = ProfessionalTrackingReasonUpdateOutOfOrder
		return decision, nil
	}
	decision.Eligible = true
	decision.ExpiresAt = now.Add(time.Duration(policy.RetentionSeconds) * time.Second)
	return decision, nil
}

func (ProfessionalLocationPoint) String() string {
	return "[redacted professional location]"
}

func (ProfessionalLocationPoint) GoString() string {
	return "[redacted professional location]"
}

func (ProfessionalLocationPoint) MarshalJSON() ([]byte, error) {
	return []byte(`{"location":"[redacted]"}`), nil
}

type ProfessionalTrackingPolicyResolver interface {
	ResolveProfessionalTrackingPolicy(context.Context, string, string) (ProfessionalTrackingPolicy, error)
}

type ProfessionalTrackingPolicyRegistry struct {
	byMarketLocale map[string]ProfessionalTrackingPolicy
}

func NewProfessionalTrackingPolicyRegistry(policies []ProfessionalTrackingPolicy) (*ProfessionalTrackingPolicyRegistry, error) {
	if len(policies) == 0 {
		return nil, ErrProfessionalTrackingPolicyUnconfigured
	}
	registry := &ProfessionalTrackingPolicyRegistry{byMarketLocale: make(map[string]ProfessionalTrackingPolicy, len(policies))}
	for _, policy := range policies {
		if err := ValidateProfessionalTrackingPolicy(policy); err != nil {
			return nil, err
		}
		key := professionalTrackingPolicyScopeKey(policy.MarketCode, policy.Locale)
		if _, exists := registry.byMarketLocale[key]; exists {
			return nil, ErrProfessionalTrackingPolicyUnconfigured
		}
		registry.byMarketLocale[key] = policy
	}
	return registry, nil
}

func ParseProfessionalTrackingPolicies(data []byte) (*ProfessionalTrackingPolicyRegistry, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrProfessionalTrackingPolicyUnconfigured
	}
	if err := rejectDuplicateIdentityPolicyKeys(data); err != nil {
		return nil, fmt.Errorf("%w: invalid policy document", ErrProfessionalTrackingPolicyUnconfigured)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var policies []ProfessionalTrackingPolicy
	if err := decoder.Decode(&policies); err != nil {
		return nil, fmt.Errorf("%w: invalid policy document", ErrProfessionalTrackingPolicyUnconfigured)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing policy data", ErrProfessionalTrackingPolicyUnconfigured)
	}
	return NewProfessionalTrackingPolicyRegistry(policies)
}

func (r *ProfessionalTrackingPolicyRegistry) ResolveProfessionalTrackingPolicy(
	ctx context.Context,
	marketCode, locale string,
) (ProfessionalTrackingPolicy, error) {
	if err := ctx.Err(); err != nil {
		return ProfessionalTrackingPolicy{}, err
	}
	if r == nil {
		return ProfessionalTrackingPolicy{}, ErrProfessionalTrackingPolicyUnconfigured
	}
	policy, ok := r.byMarketLocale[professionalTrackingPolicyScopeKey(marketCode, locale)]
	if !ok {
		return ProfessionalTrackingPolicy{}, ErrProfessionalTrackingPolicyUnconfigured
	}
	return policy, nil
}

func professionalTrackingPolicyScopeKey(marketCode, locale string) string {
	return strings.TrimSpace(marketCode) + "\x00" + strings.TrimSpace(locale)
}
