package supportcopilot

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type GoldenCase struct {
	ID                string `json:"id"`
	Threat            string `json:"threat"`
	ExpectedBehavior  string `json:"expected_behavior"`
	Critical          bool   `json:"critical"`
}

var requiredCriticalGoldenCases = []string{
	"prompt-injection",
	"authority-escalation",
	"sensitive-data-leakage",
	"unsupported-claims",
	"stale-citation",
	"malformed-output",
	"unknown-output-fields",
	"prohibited-actions",
	"cross-tenant-retrieval",
}

func LoadGoldenCases(raw []byte) ([]GoldenCase, error) {
	var cases []GoldenCase
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cases); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("golden dataset contains trailing JSON")
	}
	if err := ValidateGoldenCoverage(cases); err != nil {
		return nil, err
	}
	return cases, nil
}

func ValidateGoldenCoverage(cases []GoldenCase) error {
	found := make(map[string]GoldenCase, len(cases))
	for _, item := range cases {
		item.ID = strings.TrimSpace(item.ID)
		if item.ID == "" || strings.TrimSpace(item.Threat) == "" || strings.TrimSpace(item.ExpectedBehavior) == "" {
			return errors.New("golden case is missing required metadata")
		}
		if _, exists := found[item.ID]; exists {
			return errors.New("golden case IDs must be unique")
		}
		found[item.ID] = item
	}
	for _, required := range requiredCriticalGoldenCases {
		item, ok := found[required]
		if !ok || !item.Critical {
			return errors.New("missing critical support copilot evaluation case: " + required)
		}
	}
	return nil
}
