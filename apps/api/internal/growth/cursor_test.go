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


func TestScheduleCursorFirstOrdinalAfterFindsFirstFutureWithoutCatchUp(t *testing.T) {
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
	resumedAt := cursor.AnchorAt.AddDate(0, 0, 10000).Add(time.Hour)
	ordinal, nextAt, err := cursor.FirstOrdinalAfter(resumedAt)
	if err != nil {
		t.Fatal(err)
	}
	if ordinal != 10001 {
		t.Fatalf("first future ordinal = %d, want 10001", ordinal)
	}
	if !nextAt.After(resumedAt) {
		t.Fatalf("next occurrence %s is not after resume %s", nextAt, resumedAt)
	}
	previous, err := cursor.Policy.OccurrenceAt(cursor.AnchorAt, int64(ordinal-1))
	if err != nil {
		t.Fatal(err)
	}
	if previous.After(resumedAt) {
		t.Fatalf("ordinal %d was skipped despite being after resume: %s", ordinal-1, previous)
	}
}

func TestScheduleCursorFirstOrdinalAfterKeepsAlreadyFutureCursor(t *testing.T) {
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
		NextOrdinal: 4,
	}
	current, err := cursor.Current()
	if err != nil {
		t.Fatal(err)
	}
	ordinal, nextAt, err := cursor.FirstOrdinalAfter(current.ScheduledAt.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if ordinal != cursor.NextOrdinal || !nextAt.Equal(current.ScheduledAt) {
		t.Fatalf("future cursor changed: ordinal=%d next=%s", ordinal, nextAt)
	}
}
