package marketplace

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func validProfessionalTrackingPolicy() ProfessionalTrackingPolicy {
	return ProfessionalTrackingPolicy{
		PolicyID: "location-policy-v1",
		Version: "v1",
		MarketCode: "OM",
		Locale: "en-OM",
		EffectiveAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		ApprovedBy: "approved-policy-owner",
		EvidenceRef: "evidence:tracking-policy",
		LegalBasisRef: "legal-basis:tracking-purpose",
		FreshnessSeconds: 300,
		RetentionSeconds: 3600,
		MaxClockSkewSeconds: 30,
		MaxAccuracyMeters: 50,
		CollectionEnabled: true,
		CustomerDisplayEnabled: true,
		SupportAccessEnabled: true,
		SupportAccessMaxDurationSeconds: 900,
		ArrivalObservationEnabled: true,
	}
}

func validProfessionalLocationPoint(now time.Time) ProfessionalLocationPoint {
	return ProfessionalLocationPoint{
		Latitude: 23.5880,
		Longitude: 58.3829,
		AccuracyMeters: 12,
		CapturedAt: now.Add(-10 * time.Second),
	}
}

func TestParseProfessionalTrackingPolicyRequiresExplicitApprovedPolicy(t *testing.T) {
	if _, err := ParseProfessionalTrackingPolicy(nil); !errors.Is(err, ErrProfessionalTrackingPolicyUnconfigured) {
		t.Fatalf("missing policy must fail closed, got %v", err)
	}
	encoded, err := json.Marshal(validProfessionalTrackingPolicy())
	if err != nil {
		t.Fatal(err)
	}
	policy, err := ParseProfessionalTrackingPolicy(encoded)
	if err != nil {
		t.Fatalf("valid approved policy rejected: %v", err)
	}
	if policy.RetentionSeconds != 3600 || policy.FreshnessSeconds != 300 || policy.LegalBasisRef == "" {
		t.Fatalf("policy controls were not preserved: %#v", policy)
	}
}

func TestParseProfessionalTrackingPolicyRejectsUnknownDuplicateAndTrailingFields(t *testing.T) {
	valid := strings.TrimSuffix(string(mustProfessionalTrackingJSON(t, validProfessionalTrackingPolicy())), "}")
	cases := []string{
		valid + `, "freshnes_seconds": 30}`,
		`{"policy_id":"a","policy_id":"b"}`,
		string(mustProfessionalTrackingJSON(t, validProfessionalTrackingPolicy())) + ` {}`,
	}
	for i, input := range cases {
		if _, err := ParseProfessionalTrackingPolicy([]byte(input)); !errors.Is(err, ErrProfessionalTrackingPolicyUnconfigured) {
			t.Fatalf("invalid policy case %d must fail closed, got %v", i, err)
		}
	}
}

func TestValidateProfessionalTrackingPolicyRejectsMissingLegalBasisAndInvalidBounds(t *testing.T) {
	policy := validProfessionalTrackingPolicy()
	policy.LegalBasisRef = ""
	if err := ValidateProfessionalTrackingPolicy(policy); !errors.Is(err, ErrProfessionalTrackingPolicyUnconfigured) {
		t.Fatalf("missing legal basis must fail closed, got %v", err)
	}
	policy = validProfessionalTrackingPolicy()
	policy.RetentionSeconds = policy.FreshnessSeconds - 1
	if err := ValidateProfessionalTrackingPolicy(policy); !errors.Is(err, ErrProfessionalTrackingPolicyUnconfigured) {
		t.Fatalf("retention shorter than freshness must be rejected, got %v", err)
	}
	policy = validProfessionalTrackingPolicy()
	policy.MaxAccuracyMeters = math.NaN()
	if err := ValidateProfessionalTrackingPolicy(policy); !errors.Is(err, ErrProfessionalTrackingPolicyUnconfigured) {
		t.Fatalf("non-finite accuracy policy must be rejected, got %v", err)
	}
}

func TestEvaluateProfessionalLocationUpdateAcceptsFreshOrderedPoint(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	last := now.Add(-20 * time.Second)
	decision, err := EvaluateProfessionalLocationUpdate(
		validProfessionalTrackingPolicy(), validProfessionalLocationPoint(now), now, &last,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !decision.Eligible || decision.Reason != ProfessionalTrackingReasonEligible ||
		!decision.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("valid point should be accepted with policy-bounded expiry: %#v", decision)
	}
}

func TestEvaluateProfessionalLocationUpdateFailsClosedForStaleFutureAndOutOfOrderPoints(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	policy := validProfessionalTrackingPolicy()

	stale := validProfessionalLocationPoint(now)
	stale.CapturedAt = now.Add(-301 * time.Second)
	decision, err := EvaluateProfessionalLocationUpdate(policy, stale, now, nil)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonUpdateStale {
		t.Fatalf("stale point must be rejected: decision=%#v err=%v", decision, err)
	}

	future := validProfessionalLocationPoint(now)
	future.CapturedAt = now.Add(31 * time.Second)
	decision, err = EvaluateProfessionalLocationUpdate(policy, future, now, nil)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonTimestampFuture {
		t.Fatalf("future point must be rejected: decision=%#v err=%v", decision, err)
	}

	outOfOrder := validProfessionalLocationPoint(now)
	last := now.Add(-5 * time.Second)
	decision, err = EvaluateProfessionalLocationUpdate(policy, outOfOrder, now, &last)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonUpdateOutOfOrder {
		t.Fatalf("out-of-order point must be rejected: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateProfessionalLocationUpdateFailsClosedForInvalidCoordinatesAndAccuracy(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	policy := validProfessionalTrackingPolicy()

	point := validProfessionalLocationPoint(now)
	point.Latitude = 91
	decision, err := EvaluateProfessionalLocationUpdate(policy, point, now, nil)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonCoordinatesInvalid {
		t.Fatalf("invalid latitude must be rejected: decision=%#v err=%v", decision, err)
	}

	point = validProfessionalLocationPoint(now)
	point.AccuracyMeters = 51
	decision, err = EvaluateProfessionalLocationUpdate(policy, point, now, nil)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonAccuracyOutOfPolicy {
		t.Fatalf("out-of-policy accuracy must be rejected: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateProfessionalLocationUpdateHonorsCollectionDisabledPolicy(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	policy := validProfessionalTrackingPolicy()
	policy.CollectionEnabled = false
	decision, err := EvaluateProfessionalLocationUpdate(policy, validProfessionalLocationPoint(now), now, nil)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonCollectionDisabled {
		t.Fatalf("disabled collection policy must fail closed: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateProfessionalLocationUpdateRequiresEffectivePolicyAndDatabaseTime(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	policy := validProfessionalTrackingPolicy()
	policy.EffectiveAt = now.Add(time.Hour)
	decision, err := EvaluateProfessionalLocationUpdate(policy, validProfessionalLocationPoint(now), now, nil)
	if err != nil || decision.Eligible || decision.Reason != ProfessionalTrackingReasonPolicyNotEffective {
		t.Fatalf("future policy must not authorize collection: decision=%#v err=%v", decision, err)
	}
	if _, err = EvaluateProfessionalLocationUpdate(policy, validProfessionalLocationPoint(now), time.Time{}, nil); !errors.Is(err, ErrProfessionalTrackingInputInvalid) {
		t.Fatalf("missing database time must be rejected, got %v", err)
	}
}

func TestProfessionalLocationPointRedactsCoordinatesWhenFormattedOrSerialized(t *testing.T) {
	point := validProfessionalLocationPoint(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	encoded, err := json.Marshal(point)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "23.588") || strings.Contains(string(encoded), "58.3829") {
		t.Fatalf("JSON serialization leaked coordinates: %s", encoded)
	}
	if strings.Contains(point.String(), "23.588") || strings.Contains(point.GoString(), "58.3829") {
		t.Fatal("string formatting leaked coordinates")
	}
}

func mustProfessionalTrackingJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}


func TestProfessionalTrackingPolicyExpiryMustFollowEffectiveAt(t *testing.T) {
	policy := validProfessionalTrackingPolicy()
	policy.ExpiresAt = policy.EffectiveAt.Add(-time.Second)
	if err := ValidateProfessionalTrackingPolicy(policy); !errors.Is(err, ErrProfessionalTrackingPolicyUnconfigured) {
		t.Fatalf("policy expiry before effective time must be rejected, got %v", err)
	}

	policy.ExpiresAt = policy.EffectiveAt.Add(time.Hour)
	if err := ValidateProfessionalTrackingPolicy(policy); err != nil {
		t.Fatalf("policy expiry after effective time should be accepted: %v", err)
	}
	encoded, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseProfessionalTrackingPolicy(encoded)
	if err != nil || !parsed.ExpiresAt.Equal(policy.ExpiresAt) {
		t.Fatalf("policy expiry was not preserved: parsed=%#v err=%v", parsed, err)
	}
}
