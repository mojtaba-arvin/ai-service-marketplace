// Package fraudsignals defines a tenant-scoped, evidence-grounded advisory
// boundary for payment-pattern and leakage signals. It cannot perform actions.
package fraudsignals

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalidSignal = errors.New("invalid fraud signal")
	ErrInvalidProviderConfig = errors.New("invalid fraud signal provider configuration")
	ErrRedactionUnavailable = errors.New("fraud signal redaction unavailable")
	ErrProviderUnavailable = errors.New("fraud signal provider unavailable")
	ErrInvalidModelOutput = errors.New("invalid fraud signal model output")
)

type SourceType string

const (
	SourcePaymentOperation SourceType = "payment_operation"
	SourceDisputeCase      SourceType = "dispute_case"
	SourceOrderEvent       SourceType = "order_event"
	SourceLedgerJournal    SourceType = "ledger_journal"
)

type AssessmentMode string

const (
	AssessmentDeterministic AssessmentMode = "deterministic_only"
	AssessmentModelAssisted AssessmentMode = "model_assisted"
)

type EvidenceReference struct {
	ID                  string    `json:"id"`
	TenantID            string    `json:"tenant_id"`
	OrderID             string    `json:"order_id"`
	SourceType          SourceType `json:"source_type"`
	SourceVersion       string    `json:"source_version"`
	SourceSHA256        string    `json:"source_sha256"`
	ObservedAt          time.Time `json:"observed_at"`
	WindowStart         time.Time `json:"window_start"`
	WindowEnd           time.Time `json:"window_end"`
	ValidUntil          time.Time `json:"valid_until"`
	AttributionVerified bool      `json:"attribution_verified"`
}

type FeatureContribution struct {
	Code        string  `json:"code"`
	Direction   string  `json:"direction"`
	Value       float64 `json:"value"`
	Weight      float64 `json:"weight"`
	Confidence  float64 `json:"confidence"`
	Explanation string  `json:"explanation"`
}

type Provenance struct {
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	ModelVersion  string    `json:"model_version"`
	PromptVersion string    `json:"prompt_version"`
	SchemaVersion string    `json:"schema_version"`
	InputSHA256   string    `json:"input_sha256"`
	EvidenceIDs   []string  `json:"evidence_ids"`
	GeneratedAt   time.Time `json:"generated_at"`
}

type Signal struct {
	ID                  string               `json:"id"`
	TenantID            string               `json:"tenant_id"`
	OrderID             string               `json:"order_id"`
	Kind                string               `json:"kind"`
	AssessmentMode      AssessmentMode       `json:"assessment_mode"`
	Confidence          float64              `json:"confidence"`
	Features            []FeatureContribution `json:"features"`
	Evidence            []EvidenceReference  `json:"evidence"`
	Provenance          *Provenance          `json:"provenance,omitempty"`
	RequiresHumanReview bool                 `json:"requires_human_review"`
}

type ProviderConfig struct {
	Enabled       bool
	Provider      string
	Model         string
	ModelVersion  string
	PromptVersion string
	SchemaVersion string
}

var (
	identifierPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)
	featurePattern   = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)
	sha256Pattern    = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func validMetadata(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && len(value) <= 128 &&
		!strings.ContainsAny(value, "\r\n\x00")
}

func validateProviderConfig(config ProviderConfig) error {
	if !config.Enabled {
		if config.Provider != "" || config.Model != "" || config.ModelVersion != "" || config.PromptVersion != "" || config.SchemaVersion != "" {
			return ErrInvalidProviderConfig
		}
		return nil
	}
	if !validMetadata(config.Provider) || !validMetadata(config.Model) ||
		!validMetadata(config.ModelVersion) || !validMetadata(config.PromptVersion) || !validMetadata(config.SchemaVersion) {
		return ErrInvalidProviderConfig
	}
	return nil
}

func ValidateSignal(signal Signal, now time.Time) error {
	if !identifierPattern.MatchString(signal.ID) || !identifierPattern.MatchString(signal.TenantID) ||
		!identifierPattern.MatchString(signal.OrderID) || !validMetadata(signal.Kind) ||
		(signal.Kind != "payment_pattern" && signal.Kind != "leakage_pattern") ||
		!finiteUnit(signal.Confidence) || !signal.RequiresHumanReview ||
		len(signal.Evidence) == 0 || len(signal.Evidence) > 32 ||
		len(signal.Features) == 0 || len(signal.Features) > 32 || now.IsZero() {
		return ErrInvalidSignal
	}

	evidenceIDs := make(map[string]struct{}, len(signal.Evidence))
	for _, evidence := range signal.Evidence {
		if !identifierPattern.MatchString(evidence.ID) ||
			!identifierPattern.MatchString(evidence.TenantID) ||
			!identifierPattern.MatchString(evidence.OrderID) ||
			evidence.TenantID != signal.TenantID || evidence.OrderID != signal.OrderID ||
			!validMetadata(evidence.SourceVersion) || !sha256Pattern.MatchString(evidence.SourceSHA256) ||
			evidence.ObservedAt.IsZero() || evidence.WindowStart.IsZero() ||
			evidence.WindowEnd.IsZero() || evidence.ValidUntil.IsZero() ||
			evidence.WindowStart.After(evidence.ObservedAt) ||
			evidence.ObservedAt.After(evidence.WindowEnd) ||
			evidence.ValidUntil.Before(evidence.ObservedAt) ||
			now.After(evidence.ValidUntil) || evidence.ObservedAt.After(now) ||
			!validSourceType(evidence.SourceType) {
			return ErrInvalidSignal
		}
		if (evidence.SourceType == SourcePaymentOperation || evidence.SourceType == SourceLedgerJournal) &&
			!evidence.AttributionVerified {
			return ErrInvalidSignal
		}
		if _, exists := evidenceIDs[evidence.ID]; exists {
			return ErrInvalidSignal
		}
		evidenceIDs[evidence.ID] = struct{}{}
	}

	featureCodes := make(map[string]struct{}, len(signal.Features))
	for _, feature := range signal.Features {
		if !featurePattern.MatchString(feature.Code) ||
			(feature.Direction != "supports" && feature.Direction != "contradicts" && feature.Direction != "context_only") ||
			!finiteUnit(feature.Weight) || !finiteUnit(feature.Confidence) ||
			math.IsNaN(feature.Value) || math.IsInf(feature.Value, 0) ||
			feature.Value < -1 || feature.Value > 1 ||
			strings.TrimSpace(feature.Explanation) == "" || len(feature.Explanation) > 500 {
			return ErrInvalidSignal
		}
		if _, exists := featureCodes[feature.Code]; exists {
			return ErrInvalidSignal
		}
		featureCodes[feature.Code] = struct{}{}
	}

	switch signal.AssessmentMode {
	case AssessmentDeterministic:
		if signal.Provenance != nil {
			return ErrInvalidSignal
		}
	case AssessmentModelAssisted:
		if signal.Provenance == nil || !validMetadata(signal.Provenance.Provider) ||
			!validMetadata(signal.Provenance.Model) || !validMetadata(signal.Provenance.ModelVersion) ||
			!validMetadata(signal.Provenance.PromptVersion) || !validMetadata(signal.Provenance.SchemaVersion) ||
			!sha256Pattern.MatchString(signal.Provenance.InputSHA256) ||
			signal.Provenance.GeneratedAt.IsZero() || signal.Provenance.GeneratedAt.After(now) ||
			!sameEvidenceIDs(signal.Provenance.EvidenceIDs, evidenceIDs) {
			return ErrInvalidSignal
		}
	default:
		return ErrInvalidSignal
	}
	return nil
}

func finiteUnit(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

func validSourceType(source SourceType) bool {
	switch source {
	case SourcePaymentOperation, SourceDisputeCase, SourceOrderEvent, SourceLedgerJournal:
		return true
	default:
		return false
	}
}

func sameEvidenceIDs(values []string, expected map[string]struct{}) bool {
	if len(values) != len(expected) {
		return false
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := expected[value]; !ok {
			return false
		}
		if _, duplicate := seen[value]; duplicate {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}
