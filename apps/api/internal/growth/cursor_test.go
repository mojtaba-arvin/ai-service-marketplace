package growth

import (
	"errors"
	"testing"
	"time"
)

func TestScheduleCursorKeepsSameOccurrenceAcrossFailures(t *testing.T) {
	cursor := ScheduleCursor{
		SubscriptionID: "subscription-1",
		Policy: RecurrencePolicy{
			Reference: "package-version-17",
			Version: 1,
			IntervalUnit: IntervalWeek,
			IntervalCount: 1,
			TimeZone: "UTC",
			Consent: testConsentScope(),
		},
		AnchorAt: time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC),
		NextOrdinal: 1,
	}
	first, err := cursor.Current()
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []OccurrenceStatus{OccurrenceRetryableFailed, OccurrenceTerminalFailed, OccurrenceConsentBlocked} {
		failed := first
		failed.Status = status
		if err := cursor.AdvanceAfter(failed); !errors.Is(err, ErrCursorAdvanceRequiresCreation) {
			t.Fatalf("advance after %q error = %v", status, err)
		}
		retry, err := cursor.Current()
		if err != nil {
			t.Fatal(err)
		}
		if retry.IdempotencyKey != first.IdempotencyKey || !retry.ScheduledAt.Equal(first.ScheduledAt) {
			t.Fatalf("retry changed occurrence identity: first=%+v retry=%+v", first, retry)
		}
	}
}

func TestScheduleCursorAdvancesOnlyAfterCreatedOrder(t *testing.T) {
	cursor := ScheduleCursor{
		SubscriptionID: "subscription-1",
		Policy: RecurrencePolicy{
			Reference: "package-version-17",
			Version: 1,
			IntervalUnit: IntervalDay,
			IntervalCount: 2,
			TimeZone: "UTC",
			Consent: testConsentScope(),
		},
		AnchorAt: time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC),
		NextOrdinal: 1,
	}
	first, err := cursor.Current()
	if err != nil {
		t.Fatal(err)
	}
	created := first
	created.Status = OccurrenceCreated
	if err := cursor.AdvanceAfter(created); err != nil {
		t.Fatal(err)
	}
	if err := cursor.AdvanceAfter(created); !errors.Is(err, ErrInvalidOccurrence) {
		t.Fatalf("duplicate advance error = %v, want ErrInvalidOccurrence", err)
	}
	second, err := cursor.Current()
	if err != nil {
		t.Fatal(err)
	}
	if second.Ordinal != first.Ordinal+1 || !second.ScheduledAt.Equal(first.ScheduledAt.Add(48*time.Hour)) {
		t.Fatalf("second occurrence = %+v, want ordinal+1 and 48h later", second)
	}
	if second.IdempotencyKey == first.IdempotencyKey {
		t.Fatal("advancing cursor must produce a new occurrence key")
	}
}

func TestScheduleCursorDueUsesUTCInstant(t *testing.T) {
	cursor := ScheduleCursor{
		SubscriptionID: "subscription-1",
		Policy: RecurrencePolicy{
			Reference: "package-version-17",
			Version: 1,
			IntervalUnit: IntervalDay,
			IntervalCount: 1,
			TimeZone: "UTC",
			Consent: testConsentScope(),
		},
		AnchorAt: time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC),
		NextOrdinal: 1,
	}
	dueAt := time.Date(2026, time.January, 2, 9, 0, 0, 0, time.UTC)
	if _, err := cursor.Due(dueAt.Add(-time.Nanosecond)); !errors.Is(err, ErrCursorNotDue) {
		t.Fatalf("early due check error = %v, want ErrCursorNotDue", err)
	}
	if occurrence, err := cursor.Due(dueAt); err != nil || !occurrence.ScheduledAt.Equal(dueAt) {
		t.Fatalf("due occurrence = %+v, error = %v", occurrence, err)
	}
}

func TestScheduleCursorRejectsOrdinalOutsidePostgresBigint(t *testing.T) {
	cursor := ScheduleCursor{
		SubscriptionID: "subscription-1",
		Policy: RecurrencePolicy{
			Reference: "package-version-17",
			Version: 1,
			IntervalUnit: IntervalDay,
			IntervalCount: 1,
			TimeZone: "UTC",
			Consent: testConsentScope(),
		},
		AnchorAt: time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC),
		NextOrdinal: maxOccurrenceOrdinal + 1,
	}
	if _, err := cursor.Current(); !errors.Is(err, ErrCursorExhausted) {
		t.Fatalf("out-of-range ordinal error = %v, want ErrCursorExhausted", err)
	}
}
