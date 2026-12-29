package reviews

import (
	"errors"
	"testing"
	"time"
)

func TestDefaultPolicyValidation(t *testing.T) {
	policy := DefaultPolicy()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	completed := now.AddDate(-5, 0, 0)

	if err := policy.ValidateSubmission(Submission{Rating: 1}, completed, now); err != nil {
		t.Fatalf("old completed order should not expire without a configured window: %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 5}, completed, now); err != nil {
		t.Fatalf("maximum rating should be accepted: %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 0}, completed, now); !errors.Is(err, ErrInvalidRating) {
		t.Fatalf("rating below minimum: got %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 6}, completed, now); !errors.Is(err, ErrInvalidRating) {
		t.Fatalf("rating above maximum: got %v", err)
	}
}

func TestPolicyValidatesTextAndPrivateEvidenceBounds(t *testing.T) {
	policy := DefaultPolicy()
	now := time.Now()
	text := make([]rune, policy.MaxTextRunes)
	for i := range text {
		text[i] = 'a'
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4, Text: string(text)}, now, now); err != nil {
		t.Fatalf("text at limit should pass: %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4, Text: string(text) + "a"}, now, now); !errors.Is(err, ErrReviewTextTooLong) {
		t.Fatalf("text above limit: got %v", err)
	}
	refs := []string{"private-ev-0001", "private-ev-0002", "private-ev-0003", "private-ev-0004", "private-ev-0005"}
	if err := policy.ValidateSubmission(Submission{Rating: 4, EvidenceRefs: refs}, now, now); err != nil {
		t.Fatalf("five opaque refs should pass: %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4, EvidenceRefs: append(refs, "private-ev-0006")}, now, now); !errors.Is(err, ErrTooManyEvidenceRefs) {
		t.Fatalf("too many evidence refs: got %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4, EvidenceRefs: []string{"short"}}, now, now); !errors.Is(err, ErrInvalidEvidenceRef) {
		t.Fatalf("short evidence ref: got %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4, EvidenceRefs: []string{"private-ev-0001", "private-ev-0001"}}, now, now); !errors.Is(err, ErrInvalidEvidenceRef) {
		t.Fatalf("duplicate evidence ref: got %v", err)
	}
}

func TestPolicyRejectsUnconfiguredDimensionsAndAcceptsConfiguredOnes(t *testing.T) {
	policy := DefaultPolicy()
	now := time.Now()
	input := Submission{Rating: 4, Dimensions: map[string]int{"quality": 5}}
	if err := policy.ValidateSubmission(input, now, now); !errors.Is(err, ErrUnsupportedDimension) {
		t.Fatalf("unconfigured dimension: got %v", err)
	}
	policy.SupportedDimensions["quality"] = struct{}{}
	if err := policy.ValidateSubmission(input, now, now); err != nil {
		t.Fatalf("configured dimension should pass: %v", err)
	}
	input.Dimensions["quality"] = 6
	if err := policy.ValidateSubmission(input, now, now); !errors.Is(err, ErrInvalidRating) {
		t.Fatalf("dimension rating out of range: got %v", err)
	}
}

func TestExplicitReviewWindowIsEnforced(t *testing.T) {
	days := 14
	policy := DefaultPolicy()
	policy.ReviewWindowDays = &days
	completed := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := policy.ValidateSubmission(Submission{Rating: 4}, completed, completed.Add(13*24*time.Hour)); err != nil {
		t.Fatalf("submission within explicit window should pass: %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4}, completed, completed.Add(15*24*time.Hour)); !errors.Is(err, ErrReviewWindowClosed) {
		t.Fatalf("submission outside explicit window: got %v", err)
	}
	if err := policy.ValidateSubmission(Submission{Rating: 4}, time.Time{}, completed); !errors.Is(err, ErrReviewWindowClosed) {
		t.Fatalf("missing completion timestamp with configured window: got %v", err)
	}
}

func TestPairPublicationRequiresBothApprovedAndNoActiveDispute(t *testing.T) {
	customer := ReviewState{Exists: true, ModerationStatus: ModerationApproved, PublicationStatus: PublicationPendingPair}
	professional := ReviewState{Exists: true, ModerationStatus: ModerationApproved, PublicationStatus: PublicationPendingPair}
	if !CanPublishPair(customer, professional, OrderStateConfirmed) {
		t.Fatal("approved bilateral pair should be publishable")
	}
	if CanPublishPair(customer, ReviewState{}, OrderStateConfirmed) {
		t.Fatal("one-sided review must not publish")
	}
	if CanPublishPair(customer, ReviewState{Exists: true, ModerationStatus: ModerationPending, PublicationStatus: PublicationPendingPair}, OrderStateConfirmed) {
		t.Fatal("pending moderation must hold the pair")
	}
	if CanPublishPair(customer, professional, OrderStateDisputed) {
		t.Fatal("active dispute must hold the pair")
	}
	for _, state := range []string{"REQUESTED", "ACCEPTED", "IN_PROGRESS", "COMPLETED_BY_PRO", "", "CANCELLED_CUSTOMER"} {
		if CanPublishPair(customer, professional, state) {
			t.Fatalf("ineligible order state %q must not publish a review pair", state)
		}
	}
	if !CanPublishPair(customer, professional, OrderStateResolved) {
		t.Fatal("resolved completed order should release the review pair")
	}
	professional.PublicationStatus = PublicationWithdrawn
	if CanPublishPair(customer, professional, OrderStateResolved) {
		t.Fatal("withdrawn side must hold the pair")
	}
}

func TestCompletedOrderStates(t *testing.T) {
	for _, state := range []string{OrderStateConfirmed, OrderStateAutoConfirmed, OrderStateSettled, OrderStateDisputed, OrderStateResolved} {
		if !IsCompletedOrderState(state) {
			t.Errorf("%s should be review-eligible", state)
		}
	}
	for _, state := range []string{"PENDING", "ACCEPTED", "COMPLETED_BY_PRO", "CANCELLED", ""} {
		if IsCompletedOrderState(state) {
			t.Errorf("%s should not be review-eligible", state)
		}
	}
}

func TestNormalizeStrictRejectsDuplicateNormalizedDimensions(t *testing.T) {
	policy:=DefaultPolicy()
	policy.SupportedDimensions["quality"]=struct{}{}
	_,err:=policy.NormalizeStrict(Submission{
		Rating:5,
		Dimensions:map[string]int{"quality":5," quality ":4},
	})
	if !errors.Is(err,ErrDuplicateReviewDimension) {
		t.Fatalf("duplicate normalized dimension error=%v, want ErrDuplicateReviewDimension",err)
	}
}

func TestNormalizeStrictCanonicalizesTextAndEvidenceOrder(t *testing.T) {
	policy:=DefaultPolicy()
	got,err:=policy.NormalizeStrict(Submission{
		Rating:5,Text:"  good work  ",
		EvidenceRefs:[]string{"private-ev-0002"," private-ev-0001 "},
	})
	if err!=nil { t.Fatal(err) }
	if got.Text!="good work" { t.Fatalf("normalized text=%q",got.Text) }
	if got.Dimensions==nil { t.Fatal("nil dimensions must normalize to an empty object") }
	if len(got.EvidenceRefs)!=2||got.EvidenceRefs[0]!="private-ev-0001"||got.EvidenceRefs[1]!="private-ev-0002" {
		t.Fatalf("evidence refs were not canonicalized: %#v",got.EvidenceRefs)
	}
}
