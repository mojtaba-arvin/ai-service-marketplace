package fraudsignals

import (
	"encoding/json"
	"os"
	"testing"
)

func TestGoldenDatasetV1IsSyntheticAndEvaluable(t *testing.T) {
	raw, err := os.ReadFile("golden/v1/dataset.json")
	if err != nil {
		t.Fatal(err)
	}
	var dataset EvaluationDataset
	if err := json.Unmarshal(raw, &dataset); err != nil {
		t.Fatal(err)
	}
	if dataset.Version != "1.0.0" || dataset.FalsePositiveReviewVersion != "1.0.0" || len(dataset.Cases) != 4 {
		t.Fatalf("unexpected golden dataset metadata: %#v", dataset)
	}

	retry := signalForEvaluation()
	duplicate := signalForEvaluation()
	duplicate.ID = "sig-duplicate"
	duplicate.Features = append([]FeatureContribution(nil), duplicate.Features...)
	duplicate.Features[0].Code = "duplicate_payment_attempt"
	report, err := Evaluate(dataset, map[string]*Signal{
		"benign-single-payment": nil,
		"synthetic-repeated-retries": &retry,
		"synthetic-unattributed-ledger": nil,
		"synthetic-duplicate-payment-attempt": &duplicate,
	}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed || report.TruePositives != 2 || report.TrueNegatives != 2 {
		t.Fatalf("unexpected golden evaluation: %#v", report)
	}
}
