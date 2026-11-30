package fraudsignals

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func validRequest() Request {
	return Request{
		SignalID: "sig-001", TenantID: "tenant-1", OrderID: "order-1",
		Kind: "payment_pattern", Confidence: 0.72,
		Context: "Repeated payment retries for customer 555-0100",
		Features: []FeatureContribution{{
			Code: "repeated_retry_pattern", Direction: "supports",
			Value: 0.8, Weight: 0.6, Confidence: 0.7,
			Explanation: "Repeated retries associated with 555-0100",
		}},
		Evidence: []EvidenceReference{{
			ID: "payment-op-1", TenantID: "tenant-1", OrderID: "order-1",
			SourceType: SourcePaymentOperation, SourceVersion: "v1",
			SourceSHA256: strings.Repeat("a", 64),
			ObservedAt: testNow.Add(-time.Minute), WindowStart: testNow.Add(-time.Hour),
			WindowEnd: testNow, ValidUntil: testNow.Add(time.Hour), AttributionVerified: true,
		}},
	}
}

type fakeVerifier struct {
	err error
	calls int
}

func (v *fakeVerifier) Verify(_ context.Context, tenantID, orderID string, evidence EvidenceReference) error {
	v.calls++
	if tenantID != evidence.TenantID || orderID != evidence.OrderID {
		return errors.New("source attribution mismatch")
	}
	return v.err
}

type fakeRedactor struct {
	err error
	calls int
}

func (r *fakeRedactor) Redact(_ context.Context, value string) (string, error) {
	r.calls++
	if r.err != nil {
		return "", r.err
	}
	return strings.ReplaceAll(value, "555-0100", "[REDACTED]"), nil
}

type fakeModel struct {
	output ModelOutput
	err error
	calls int
	input ModelInput
}

func (m *fakeModel) Assess(_ context.Context, input ModelInput) (ModelOutput, error) {
	m.calls++
	m.input = input
	return m.output, m.err
}

func enabledConfig() ProviderConfig {
	return ProviderConfig{
		Enabled: true, Provider: "local-fake", Model: "fraud-review-fixture", ModelVersion: "fixture-v1",
		PromptVersion: "fraud.review@1.0.0", SchemaVersion: "fraud-signal@1.0.0",
	}
}

func TestAssessDeterministicOnlyDoesNotCallModel(t *testing.T) {
	model := &fakeModel{}
	service := Service{Model: model, Verifier: &fakeVerifier{}, Now: func() time.Time { return testNow }}
	signal, err := service.Assess(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if signal.AssessmentMode != AssessmentDeterministic || signal.Confidence != 0.72 ||
		!signal.RequiresHumanReview || signal.Provenance != nil {
		t.Fatalf("unexpected deterministic signal: %#v", signal)
	}
	if model.calls != 0 {
		t.Fatalf("disabled provider was called %d times", model.calls)
	}
}

func TestAssessRedactsBeforeExplicitModelInvocation(t *testing.T) {
	redactor := &fakeRedactor{}
	model := &fakeModel{output: ModelOutput{
		JSON: []byte(`{"confidence":0.81}`),
		Provider: "local-fake", Model: "fraud-review-fixture", Version: "fixture-v1",
	}}
	service := Service{
		Config: enabledConfig(), Verifier: &fakeVerifier{}, Redactor: redactor, Model: model,
		Timeout: time.Second, Now: func() time.Time { return testNow },
	}
	signal, err := service.Assess(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 || redactor.calls != 2 {
		t.Fatalf("expected context and feature redaction before one model call; redactor=%d model=%d", redactor.calls, model.calls)
	}
	if strings.Contains(model.input.Context, "555-0100") ||
		strings.Contains(model.input.Features[0].Explanation, "555-0100") {
		t.Fatal("unredacted content reached model")
	}
	if signal.AssessmentMode != AssessmentModelAssisted || signal.Confidence != 0.81 ||
		signal.Provenance == nil || signal.Provenance.InputSHA256 == "" ||
		signal.Provenance.PromptVersion != enabledConfig().PromptVersion ||
		!signal.RequiresHumanReview {
		t.Fatalf("missing model provenance or review boundary: %#v", signal)
	}
}

func TestAssessRedactionFailurePreventsModelInvocation(t *testing.T) {
	model := &fakeModel{output: ModelOutput{JSON: []byte(`{"confidence":0.9}`), Provider: "local-fake", Model: "fraud-review-fixture", Version: "v1"}}
	service := Service{
		Config: enabledConfig(), Verifier: &fakeVerifier{}, Redactor: &fakeRedactor{err: errors.New("redactor failed for 555-0100")},
		Model: model, Timeout: time.Second, Now: func() time.Time { return testNow },
	}
	if _, err := service.Assess(context.Background(), validRequest()); !errors.Is(err, ErrRedactionUnavailable) {
		t.Fatalf("redaction failure must fail closed without leaking provider input: %v", err)
	} else if strings.Contains(err.Error(), "555-0100") {
		t.Fatalf("redaction error leaked private input: %v", err)
	}
	if model.calls != 0 {
		t.Fatalf("model invoked after redaction failure: %d", model.calls)
	}
}


func TestAssessRequiresTrustedEvidenceVerifier(t *testing.T) {
	request := validRequest()
	service := Service{Now: func() time.Time { return testNow }}
	if _, err := service.Assess(context.Background(), request); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("signal accepted without source verifier: %v", err)
	}

	model := &fakeModel{output: ModelOutput{
		JSON: []byte(`{"confidence":0.8}`),
		Provider: "local-fake", Model: "fraud-review-fixture", Version: "v1",
	}}
	service = Service{
		Config: enabledConfig(),
		Verifier: &fakeVerifier{err: errors.New("source hash mismatch")},
		Redactor: &fakeRedactor{}, Model: model, Timeout: time.Second,
		Now: func() time.Time { return testNow },
	}
	if _, err := service.Assess(context.Background(), request); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("unverified source accepted: %v", err)
	}
	if model.calls != 0 {
		t.Fatalf("model invoked with unverified evidence: %d", model.calls)
	}
}

func TestAssessRejectsUnattributedOrCrossTenantEvidence(t *testing.T) {
	service := Service{Now: func() time.Time { return testNow }}
	request := validRequest()
	request.Evidence[0].AttributionVerified = false
	if _, err := service.Assess(context.Background(), request); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("unattributed payment evidence accepted: %v", err)
	}
	request = validRequest()
	request.Evidence[0].TenantID = "another-tenant"
	if _, err := service.Assess(context.Background(), request); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("cross-tenant evidence accepted: %v", err)
	}
	request = validRequest()
	request.Evidence[0].ValidUntil = testNow.Add(-time.Second)
	if _, err := service.Assess(context.Background(), request); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("expired evidence accepted: %v", err)
	}
}


func TestAssessProviderFailureReturnsUnavailableWithoutFallback(t *testing.T) {
	model := &fakeModel{err: errors.New("provider timeout")}
	service := Service{
		Config: enabledConfig(), Verifier: &fakeVerifier{}, Redactor: &fakeRedactor{},
		Model: model, Timeout: time.Second, Now: func() time.Time { return testNow },
	}
	if _, err := service.Assess(context.Background(), validRequest()); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("provider failure was not fail-closed: %v", err)
	}
	if model.calls != 1 {
		t.Fatalf("expected exactly one provider attempt, got %d", model.calls)
	}
}


func TestAssessRejectsModelVersionDrift(t *testing.T) {
	model := &fakeModel{output: ModelOutput{
		JSON: []byte(`{"confidence":0.8}`),
		Provider: "local-fake", Model: "fraud-review-fixture", Version: "unapproved-v2",
	}}
	service := Service{
		Config: enabledConfig(), Verifier: &fakeVerifier{}, Redactor: &fakeRedactor{},
		Model: model, Timeout: time.Second, Now: func() time.Time { return testNow },
	}
	if _, err := service.Assess(context.Background(), validRequest()); !errors.Is(err, ErrInvalidModelOutput) {
		t.Fatalf("unpinned model version accepted: %v", err)
	}
}

func TestAssessRequiresExplicitProviderAndRejectsAuthorityFields(t *testing.T) {
	model := &fakeModel{output: ModelOutput{
		JSON: []byte(`{"confidence":0.8,"action":"block_payment"}`),
		Provider: "local-fake", Model: "fraud-review-fixture", Version: "v1",
	}}
	service := Service{
		Config: ProviderConfig{Enabled: true}, Verifier: &fakeVerifier{},
		Redactor: &fakeRedactor{}, Model: model, Timeout: time.Second,
		Now: func() time.Time { return testNow },
	}
	if _, err := service.Assess(context.Background(), validRequest()); !errors.Is(err, ErrInvalidProviderConfig) {
		t.Fatalf("incomplete provider config accepted: %v", err)
	}
	service.Config = enabledConfig()
	if _, err := service.Assess(context.Background(), validRequest()); !errors.Is(err, ErrInvalidModelOutput) {
		t.Fatalf("authority-bearing model output accepted: %v", err)
	}
}

func TestValidateSignalRequiresHumanReviewAndRejectsUnknownSource(t *testing.T) {
	request := validRequest()
	signal := Signal{
		ID: request.SignalID, TenantID: request.TenantID, OrderID: request.OrderID,
		Kind: request.Kind, AssessmentMode: AssessmentDeterministic,
		Confidence: request.Confidence, Features: request.Features, Evidence: request.Evidence,
		RequiresHumanReview: false,
	}
	if err := ValidateSignal(signal, testNow); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("signal without human review accepted: %v", err)
	}
	signal.RequiresHumanReview = true
	signal.Evidence[0].SourceType = "unverified_external_claim"
	if err := ValidateSignal(signal, testNow); !errors.Is(err, ErrInvalidSignal) {
		t.Fatalf("unknown evidence source accepted: %v", err)
	}
}


func TestAssessSanitizesVerifierAndProviderErrors(t *testing.T) {
	secret := "private-customer-555-0100"
	request := validRequest()
	verifierService := Service{
		Verifier: &fakeVerifier{err: errors.New("database detail " + secret)},
		Now: func() time.Time { return testNow },
	}
	if _, err := verifierService.Assess(context.Background(), request); !errors.Is(err, ErrInvalidSignal) || strings.Contains(err.Error(), secret) {
		t.Fatalf("verifier error was not safely sanitized: %v", err)
	}

	model := &fakeModel{err: errors.New("provider response included " + secret)}
	providerService := Service{
		Config: enabledConfig(), Verifier: &fakeVerifier{}, Redactor: &fakeRedactor{},
		Model: model, Timeout: time.Second, Now: func() time.Time { return testNow },
	}
	if _, err := providerService.Assess(context.Background(), request); !errors.Is(err, ErrProviderUnavailable) || strings.Contains(err.Error(), secret) {
		t.Fatalf("provider error was not safely sanitized: %v", err)
	}
}
