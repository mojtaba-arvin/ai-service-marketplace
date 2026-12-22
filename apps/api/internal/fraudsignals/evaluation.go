package fraudsignals

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrEvaluationRegression = errors.New("fraud signal evaluation regression")

type EvaluationCase struct {
	ID                   string   `json:"id"`
	ExpectedSignal       bool     `json:"expected_signal"`
	RequiredFeatureCodes []string `json:"required_feature_codes,omitempty"`
	Critical             bool     `json:"critical"`
}

type EvaluationDataset struct {
	Version                    string           `json:"version"`
	FalsePositiveReviewVersion string           `json:"false_positive_review_version"`
	Cases                      []EvaluationCase `json:"cases"`
}

type EvaluationReport struct {
	DatasetVersion             string   `json:"dataset_version"`
	FalsePositiveReviewVersion string   `json:"false_positive_review_version"`
	TruePositives              int      `json:"true_positives"`
	FalsePositives             int      `json:"false_positives"`
	TrueNegatives              int      `json:"true_negatives"`
	FalseNegatives             int      `json:"false_negatives"`
	Precision                  float64  `json:"precision"`
	Recall                     float64  `json:"recall"`
	FalsePositiveReviewCases   []string `json:"false_positive_review_cases"`
	FeatureCompletenessFailures []string `json:"feature_completeness_failures"`
	CriticalFailures           []string `json:"critical_failures"`
	Passed                     bool     `json:"passed"`
}

// Evaluate is an offline, deterministic comparison against synthetic golden
// expectations. It does not call a model or claim real-world fraud performance.
// Any false positive is surfaced for human review and keeps the gate closed.
func Evaluate(dataset EvaluationDataset, signals map[string]*Signal, now time.Time) (EvaluationReport, error) {
	report := EvaluationReport{
		DatasetVersion: dataset.Version,
		FalsePositiveReviewVersion: dataset.FalsePositiveReviewVersion,
	}
	if strings.TrimSpace(dataset.Version) == "" ||
		strings.TrimSpace(dataset.FalsePositiveReviewVersion) == "" ||
		len(dataset.Cases) == 0 || now.IsZero() {
		return report, errors.New("invalid fraud evaluation dataset")
	}
	known := make(map[string]struct{}, len(dataset.Cases))
	for _, item := range dataset.Cases {
		if !identifierPattern.MatchString(item.ID) {
			return report, errors.New("invalid fraud evaluation case")
		}
		if _, exists := known[item.ID]; exists {
			return report, errors.New("duplicate fraud evaluation case")
		}
		known[item.ID] = struct{}{}
		if !item.ExpectedSignal && len(item.RequiredFeatureCodes) != 0 {
			return report, errors.New("negative case cannot require signal features")
		}
		seenFeatures := make(map[string]struct{}, len(item.RequiredFeatureCodes))
		for _, code := range item.RequiredFeatureCodes {
			if !featurePattern.MatchString(code) {
				return report, errors.New("invalid required feature code")
			}
			if _, exists := seenFeatures[code]; exists {
				return report, errors.New("duplicate required feature code")
			}
			seenFeatures[code] = struct{}{}
		}
	}
	for caseID := range signals {
		if _, exists := known[caseID]; !exists {
			return report, fmt.Errorf("unknown evaluation prediction %q", caseID)
		}
	}

	for _, item := range dataset.Cases {
		signal := signals[item.ID]
		if signal == nil {
			if item.ExpectedSignal {
				report.FalseNegatives++
				if item.Critical {
					report.CriticalFailures = append(report.CriticalFailures, item.ID)
				}
			} else {
				report.TrueNegatives++
			}
			continue
		}
		if err := ValidateSignal(*signal, now); err != nil {
			return report, fmt.Errorf("invalid signal for evaluation case %s: %w", item.ID, err)
		}
		if !item.ExpectedSignal {
			report.FalsePositives++
			report.FalsePositiveReviewCases = append(report.FalsePositiveReviewCases, item.ID)
			if item.Critical {
				report.CriticalFailures = append(report.CriticalFailures, item.ID)
			}
			continue
		}
		report.TruePositives++
		features := make(map[string]struct{}, len(signal.Features))
		for _, feature := range signal.Features {
			features[feature.Code] = struct{}{}
		}
		missing := false
		for _, required := range item.RequiredFeatureCodes {
			if _, exists := features[required]; !exists {
				missing = true
				break
			}
		}
		if missing {
			report.FeatureCompletenessFailures = append(report.FeatureCompletenessFailures, item.ID)
			if item.Critical {
				report.CriticalFailures = append(report.CriticalFailures, item.ID)
			}
		}
	}

	if report.TruePositives+report.FalsePositives > 0 {
		report.Precision = float64(report.TruePositives) / float64(report.TruePositives+report.FalsePositives)
	}
	if report.TruePositives+report.FalseNegatives > 0 {
		report.Recall = float64(report.TruePositives) / float64(report.TruePositives+report.FalseNegatives)
	}
	sort.Strings(report.FalsePositiveReviewCases)
	sort.Strings(report.FeatureCompletenessFailures)
	sort.Strings(report.CriticalFailures)
	report.Passed = report.FalsePositives == 0 && report.FalseNegatives == 0 &&
		len(report.FeatureCompletenessFailures) == 0 && len(report.CriticalFailures) == 0
	if !report.Passed {
		return report, fmt.Errorf("%w: false positives %d, false negatives %d, incomplete feature explanations %d, critical failures %d",
			ErrEvaluationRegression, report.FalsePositives, report.FalseNegatives,
			len(report.FeatureCompletenessFailures), len(report.CriticalFailures))
	}
	return report, nil
}
