package growth

import (
	"errors"
	"testing"
	"time"
)

func testConsentScope() ConsentScope { return ConsentScope{MarketID: "TEST", Locale: "en-GB", Purpose: ConsentPurposeRecurringServiceFulfillment} }

func TestRecurrencePolicyValidateRequiresExplicitPolicyAndTimezone(t *testing.T) {
	valid := RecurrencePolicy{
		Reference: "package-version-17",
		Version: 1,
		IntervalUnit: IntervalMonth,
		IntervalCount: 1,
		TimeZone: "Europe/Berlin", Consent: testConsentScope(),
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	cases := []RecurrencePolicy{
		{},
		{Reference: "policy", Version: 1, IntervalUnit: IntervalDay, IntervalCount: 0, TimeZone: "UTC", Consent: testConsentScope()},
		{Reference: "policy", Version: 1, IntervalUnit: "fortnight", IntervalCount: 1, TimeZone: "UTC", Consent: testConsentScope()},
		{Reference: "policy", Version: 1, IntervalUnit: IntervalDay, IntervalCount: 1, TimeZone: "Not/AZone", Consent: testConsentScope()},
		{Reference: "policy", Version: 1, IntervalUnit: IntervalDay, IntervalCount: 1, TimeZone: "UTC"},
		{Reference: "policy", Version: 1, IntervalUnit: IntervalDay, IntervalCount: 1},
	}
	for i, policy := range cases {
		if err := policy.Validate(); !errors.Is(err, ErrInvalidRecurrencePolicy) {
			t.Fatalf("case %d error = %v, want ErrInvalidRecurrencePolicy", i, err)
		}
	}
}

func TestOccurrenceAtPreservesLocalClockAcrossDST(t *testing.T) {
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	anchor := time.Date(2026, time.March, 28, 9, 15, 0, 0, location)
	policy := RecurrencePolicy{Reference: "package-version-17", Version: 1, IntervalUnit: IntervalDay, IntervalCount: 1, TimeZone: "Europe/Berlin", Consent: testConsentScope()}
	got, err := policy.OccurrenceAt(anchor, 1)
	if err != nil {
		t.Fatal(err)
	}
	local := got.In(location)
	if local.Year() != 2026 || local.Month() != time.March || local.Day() != 29 || local.Hour() != 9 || local.Minute() != 15 {
		t.Fatalf("local occurrence = %s, want 2026-03-29 09:15 Europe/Berlin", local)
	}
	if got.Sub(anchor) != 23*time.Hour {
		t.Fatalf("UTC elapsed duration = %s, want 23h across spring DST transition", got.Sub(anchor))
	}
}

func TestOccurrenceAtClampsMonthEndWithoutDrift(t *testing.T) {
	location, _ := time.LoadLocation("UTC")
	anchor := time.Date(2026, time.January, 31, 10, 30, 0, 0, location)
	policy := RecurrencePolicy{Reference: "package-version-17", Version: 1, IntervalUnit: IntervalMonth, IntervalCount: 1, TimeZone: "UTC", Consent: testConsentScope()}
	first, err := policy.OccurrenceAt(anchor, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := policy.OccurrenceAt(anchor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if first.Day() != 28 || first.Month() != time.February {
		t.Fatalf("first occurrence = %s, want Feb 28", first)
	}
	if second.Day() != 31 || second.Month() != time.March {
		t.Fatalf("second occurrence = %s, want Mar 31 anchored to original day", second)
	}
}

func TestOccurrenceAtClampsLeapDayForYearlyPolicy(t *testing.T) {
	location, _ := time.LoadLocation("UTC")
	anchor := time.Date(2024, time.February, 29, 8, 0, 0, 0, location)
	policy := RecurrencePolicy{Reference: "package-version-17", Version: 1, IntervalUnit: IntervalYear, IntervalCount: 1, TimeZone: "UTC", Consent: testConsentScope()}
	first, err := policy.OccurrenceAt(anchor, 1)
	if err != nil {
		t.Fatal(err)
	}
	fourth, err := policy.OccurrenceAt(anchor, 4)
	if err != nil {
		t.Fatal(err)
	}
	if first.Month() != time.February || first.Day() != 28 || first.Year() != 2025 {
		t.Fatalf("first occurrence = %s, want 2025-02-28", first)
	}
	if fourth.Month() != time.February || fourth.Day() != 29 || fourth.Year() != 2028 {
		t.Fatalf("fourth occurrence = %s, want 2028-02-29", fourth)
	}
}

func TestOccurrenceAtRejectsNonexistentLocalWallClock(t *testing.T) {
	location, _ := time.LoadLocation("Europe/Berlin")
	anchor := time.Date(2026, time.March, 28, 2, 30, 0, 0, location)
	policy := RecurrencePolicy{Reference: "package-version-17", Version: 1, IntervalUnit: IntervalDay, IntervalCount: 1, TimeZone: "Europe/Berlin", Consent: testConsentScope()}
	if _, err := policy.OccurrenceAt(anchor, 1); !errors.Is(err, ErrNonexistentLocalTime) {
		t.Fatalf("error = %v, want ErrNonexistentLocalTime", err)
	}
}

func TestOccurrenceIdempotencyKeyBindsSubscriptionPolicyAndInstant(t *testing.T) {
	policy := RecurrencePolicy{Reference: "package-version-17", Version: 1, IntervalUnit: IntervalMonth, IntervalCount: 1, TimeZone: "UTC", Consent: testConsentScope()}
	when := time.Date(2026, time.April, 30, 10, 0, 0, 0, time.UTC)
	first, err := OccurrenceIdempotencyKey("subscription-1", policy, when)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := OccurrenceIdempotencyKey("subscription-1", policy, when)
	if err != nil {
		t.Fatal(err)
	}
	otherSubscription, err := OccurrenceIdempotencyKey("subscription-2", policy, when)
	if err != nil {
		t.Fatal(err)
	}
	otherVersion := policy
	otherVersion.Version++
	otherPolicy, err := OccurrenceIdempotencyKey("subscription-1", otherVersion, when)
	if err != nil {
		t.Fatal(err)
	}
	otherInstant, err := OccurrenceIdempotencyKey("subscription-1", policy, when.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if first != replay {
		t.Fatal("same subscription/policy/instant must produce the same key")
	}
	if first == otherSubscription || first == otherPolicy || first == otherInstant {
		t.Fatal("subscription, policy version and occurrence instant must each scope the idempotency key")
	}
	if len(first) > 200 {
		t.Fatalf("idempotency key length = %d, want <= 200", len(first))
	}
}

func TestOccurrenceAtRejectsArithmeticOverflow(t *testing.T) {
	anchor := time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC)
	maxInterval := int(^uint(0) >> 1)
	cases := []struct {
		name    string
		unit    IntervalUnit
		count   int
		ordinal int64
		anchor  time.Time
	}{
		{name: "day multiplication", unit: IntervalDay, count: maxInterval, ordinal: 2},
		{name: "week day conversion", unit: IntervalWeek, count: maxInterval, ordinal: 1},
		{name: "year month conversion", unit: IntervalYear, count: maxInterval, ordinal: 1},
		{name: "month offset addition", unit: IntervalMonth, count: maxInterval, ordinal: 1, anchor: time.Date(-1, time.December, 1, 9, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			policy := RecurrencePolicy{
				Reference: "package-version-17",
				Version: 1,
				IntervalUnit: tc.unit,
				IntervalCount: tc.count,
				TimeZone: "UTC",
				Consent: testConsentScope(),
			}
			testAnchor := tc.anchor
			if testAnchor.IsZero() {
				testAnchor = anchor
			}
			if _, err := policy.OccurrenceAt(testAnchor, tc.ordinal); !errors.Is(err, ErrInvalidRecurrencePolicy) {
				t.Fatalf("overflow error = %v, want ErrInvalidRecurrencePolicy", err)
			}
		})
	}
}
