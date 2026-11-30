package fraudsignals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type Request struct {
	SignalID   string
	TenantID   string
	OrderID    string
	Kind       string
	Confidence float64
	Context    string
	Features   []FeatureContribution
	Evidence   []EvidenceReference
}

type Redactor interface {
	Redact(context.Context, string) (string, error)
}

// EvidenceVerifier must resolve the source record through its owning module and
// verify tenant/order attribution, source version/hash and validity. A caller-
// supplied AttributionVerified flag is not, by itself, proof of attribution.
type EvidenceVerifier interface {
	Verify(context.Context, string, string, EvidenceReference) error
}

type ModelEvidence struct {
	ID           string    `json:"id"`
	SourceType   SourceType `json:"source_type"`
	SourceVersion string   `json:"source_version"`
	SourceSHA256 string    `json:"source_sha256"`
	ObservedAt   time.Time `json:"observed_at"`
	WindowStart  time.Time `json:"window_start"`
	WindowEnd    time.Time `json:"window_end"`
}

type ModelInput struct {
	Context  string                `json:"context"`
	Features []FeatureContribution `json:"features"`
	Evidence []ModelEvidence       `json:"evidence"`
}

type ModelOutput struct {
	JSON     []byte
	Provider string
	Model    string
	Version  string
}

type Model interface {
	Assess(context.Context, ModelInput) (ModelOutput, error)
}

type modelAssessment struct {
	Confidence *float64 `json:"confidence"`
}

type Service struct {
	Config   ProviderConfig
	Verifier EvidenceVerifier
	Redactor Redactor
	Model    Model
	Timeout  time.Duration
	Now      func() time.Time
}

// Assess validates deterministic evidence and feature contributions before
// optionally asking an explicitly configured model to assess confidence.
// With inference disabled, it returns the deterministic-only signal and never
// calls a provider. The package has no mutation or financial command interface.
func (s Service) Assess(ctx context.Context, request Request) (Signal, error) {
	if err := validateProviderConfig(s.Config); err != nil {
		return Signal{}, err
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	current := now().UTC()
	signal := Signal{
		ID: request.SignalID, TenantID: request.TenantID, OrderID: request.OrderID,
		Kind: request.Kind, AssessmentMode: AssessmentDeterministic,
		Confidence: request.Confidence, Features: append([]FeatureContribution(nil), request.Features...),
		Evidence: append([]EvidenceReference(nil), request.Evidence...),
		RequiresHumanReview: true,
	}
	if err := ValidateSignal(signal, current); err != nil {
		return Signal{}, err
	}
	if s.Verifier == nil {
		return Signal{}, ErrInvalidSignal
	}
	for _, evidence := range signal.Evidence {
		if err := s.Verifier.Verify(ctx, signal.TenantID, signal.OrderID, evidence); err != nil {
			return Signal{}, fmt.Errorf("%w: evidence verification failed: %v", ErrInvalidSignal, err)
		}
	}
	if !s.Config.Enabled {
		return signal, nil
	}
	if s.Model == nil || s.Redactor == nil || s.Timeout <= 0 ||
		strings.TrimSpace(request.Context) == "" || len(request.Context) > 8000 {
		return Signal{}, ErrInvalidProviderConfig
	}

	redactedContext, err := s.Redactor.Redact(ctx, strings.TrimSpace(request.Context))
	if err != nil {
		return Signal{}, fmt.Errorf("redact fraud signal context: %w", err)
	}
	redactedContext = strings.TrimSpace(redactedContext)
	if redactedContext == "" || len(redactedContext) > 8000 {
		return Signal{}, ErrInvalidSignal
	}

	features := append([]FeatureContribution(nil), request.Features...)
	for i := range features {
		features[i].Explanation, err = s.Redactor.Redact(ctx, features[i].Explanation)
		if err != nil {
			return Signal{}, fmt.Errorf("redact fraud feature explanation: %w", err)
		}
		features[i].Explanation = strings.TrimSpace(features[i].Explanation)
		if features[i].Explanation == "" || len(features[i].Explanation) > 500 {
			return Signal{}, ErrInvalidSignal
		}
	}
	evidence := make([]ModelEvidence, 0, len(request.Evidence))
	evidenceIDs := make([]string, 0, len(request.Evidence))
	for _, item := range request.Evidence {
		evidence = append(evidence, ModelEvidence{
			ID: item.ID, SourceType: item.SourceType, SourceVersion: item.SourceVersion,
			SourceSHA256: item.SourceSHA256, ObservedAt: item.ObservedAt,
			WindowStart: item.WindowStart, WindowEnd: item.WindowEnd,
		})
		evidenceIDs = append(evidenceIDs, item.ID)
	}
	input := ModelInput{Context: redactedContext, Features: features, Evidence: evidence}
	encodedInput, err := json.Marshal(input)
	if err != nil {
		return Signal{}, fmt.Errorf("encode redacted fraud assessment input: %w", err)
	}
	fingerprint := sha256.Sum256(encodedInput)

	modelCtx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	output, err := s.Model.Assess(modelCtx, input)
	if err != nil {
		return Signal{}, fmt.Errorf("%w: %v", ErrProviderUnavailable, err)
	}
	if err := modelCtx.Err(); err != nil {
		return Signal{}, fmt.Errorf("%w: %v", ErrProviderUnavailable, err)
	}
	if len(output.JSON) == 0 || len(output.JSON) > 8*1024 ||
		output.Provider != s.Config.Provider || output.Model != s.Config.Model ||
		output.Version != s.Config.ModelVersion ||
		!validMetadata(output.Provider) || !validMetadata(output.Model) ||
		!validMetadata(output.Version) {
		return Signal{}, ErrInvalidModelOutput
	}
	decoder := json.NewDecoder(bytes.NewReader(output.JSON))
	decoder.DisallowUnknownFields()
	var assessment modelAssessment
	if err := decoder.Decode(&assessment); err != nil {
		return Signal{}, fmt.Errorf("%w: %v", ErrInvalidModelOutput, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Signal{}, fmt.Errorf("%w: trailing JSON", ErrInvalidModelOutput)
	}
	if assessment.Confidence == nil || !finiteUnit(*assessment.Confidence) {
		return Signal{}, ErrInvalidModelOutput
	}

	signal.Confidence = *assessment.Confidence
	signal.Features = features
	signal.AssessmentMode = AssessmentModelAssisted
	signal.Provenance = &Provenance{
		Provider: output.Provider, Model: output.Model, ModelVersion: output.Version,
		PromptVersion: s.Config.PromptVersion, SchemaVersion: s.Config.SchemaVersion,
		InputSHA256: hex.EncodeToString(fingerprint[:]), EvidenceIDs: evidenceIDs,
		GeneratedAt: current,
	}
	if err := ValidateSignal(signal, current); err != nil {
		return Signal{}, err
	}
	return signal, nil
}
