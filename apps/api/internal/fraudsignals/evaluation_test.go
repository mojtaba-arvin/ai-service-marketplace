package fraudsignals

import (
	"errors"
	"testing"
)

func signalForEvaluation() Signal {
	request := validRequest()
	return Signal{
		ID: request.SignalID, TenantID: request.TenantID, OrderID: request.OrderID,
		Kind: request.Kind, AssessmentMode: AssessmentDeterministic,
		Confidence: request.Confidence, Features: request.Features, Evidence: request.Evidence,
		RequiresHumanReview: true,
	}
}

func evaluationDataset() EvaluationDataset {
	return EvaluationDataset{
		Version: "1.0.0", FalsePositiveReviewVersion: "1.0.0",
		Cases: []EvaluationCase{
			{ID: "benign-payment", ExpectedSignal: false, Critical: true},
			{ID: "repeated-retries", ExpectedSignal: true, RequiredFeatureCodes: []string{"repeated_retry_pattern"}, Critical: true},
		},
	}
}

func TestEvaluateReportsVersionedSyntheticCases(t *testing.T) {
	report, err := Evaluate(evaluationDataset(), map[string]*Signal{
		"benign-payment": nil,
		"repeated-retries": func() *Signal { signal := signalForEvaluation(); return &signal }(),
	}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed || report.DatasetVersion != "1.0.0" ||
		report.FalsePositiveReviewVersion != "1.0.0" ||
		report.TruePositives != 1 || report.TrueNegatives != 1 ||
		report.Precision != 1 || report.Recall != 1 {
		t.Fatalf("unexpected evaluation report: %#v", report)
	}
}

func TestEvaluateKeepsGateClosedForFalsePositive(t *testing.T) {
	report, err := Evaluate(evaluationDataset(), map[string]*Signal{
		"benign-payment": func() *Signal { signal := signalForEvaluation(); return &signal }(),
		"repeated-retries": func() *Signal { signal := signalForEvaluation(); return &signal }(),
	}, testNow)
	if !errors.Is(err, ErrEvaluationRegression) {
		t.Fatalf("false positive did not fail evaluation: %v", err)
	}
	if report.Passed || report.FalsePositives != 1 ||
		len(report.FalsePositiveReviewCases) != 1 ||
		report.FalsePositiveReviewCases[0] != "benign-payment" {
		t.Fatalf("false positive was not surfaced for review: %#v", report)
	}
}

func TestEvaluateCriticalMissingSignalFails(t *testing.T) {
	report, err := Evaluate(evaluationDataset(), map[string]*Signal{
		"benign-payment": nil,
		"repeated-retries": nil,
	}, testNow)
	if !errors.Is(err, ErrEvaluationRegression) || report.Passed ||
		len(report.CriticalFailures) != 1 || report.CriticalFailures[0] != "repeated-retries" {
		t.Fatalf("critical miss did not fail closed: report=%#v err=%v", report, err)
	}
}


func TestEvaluateFailsOnMissingRequiredFeatureWithoutDistortingRecall(t *testing.T) {
	signal := signalForEvaluation()
	signal.Features = []FeatureContribution{{
		Code: "other_pattern", Direction: "context_only",
		Value: 0.1, Weight: 0.2, Confidence: 0.5, Explanation: "Synthetic unrelated context",
	}}
	report, err := Evaluate(evaluationDataset(), map[string]*Signal{
		"benign-payment": nil,
		"repeated-retries": &signal,
	}, testNow)
	if !errors.Is(err, ErrEvaluationRegression) {
		t.Fatalf("incomplete feature explanation passed: %v", err)
	}
	if report.TruePositives != 1 || report.FalseNegatives != 0 ||
		report.Precision != 1 || report.Recall != 1 || report.Passed ||
		len(report.FeatureCompletenessFailures) != 1 ||
		report.FeatureCompletenessFailures[0] != "repeated-retries" {
		t.Fatalf("detection metrics were distorted or missing features not surfaced: %#v", report)
	}
}

func TestEvaluateRejectsUnknownPrediction(t *testing.T) {
	_, err := Evaluate(evaluationDataset(), map[string]*Signal{"not-in-dataset": nil}, testNow)
	if err == nil {
		t.Fatal("unknown prediction must be rejected")
	}
}
