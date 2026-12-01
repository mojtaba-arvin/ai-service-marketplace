package financerules

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestScheduleAndActivationRespectEffectiveUntil(t *testing.T) {
	service, repo := setupFinanceLifecycle()
	rule := baseRule()
	effectiveUntil := service.now().Add(2 * time.Hour)
	rule.EffectiveUntil = &effectiveUntil

	draft, err := service.CreateDraft(context.Background(), Actor{TenantID: "tenant", IdentityID: "author"}, rule, "bounded effective interval")
	if err != nil {
		t.Fatal(err)
	}
	approved, err := service.Approve(context.Background(), Actor{TenantID: "tenant", IdentityID: "reviewer"}, draft.Rule.ID, 1, "approval-1", "reviewed")
	if err != nil {
		t.Fatal(err)
	}

	for _, scheduledFor := range []time.Time{effectiveUntil, effectiveUntil.Add(time.Second)} {
		if _, err := service.Schedule(context.Background(), Actor{TenantID: "tenant", IdentityID: "publisher"}, approved.Rule.ID, 1, scheduledFor, "outside effective interval"); !errors.Is(err, ErrInvalidRule) {
			t.Fatalf("schedule at/after effective_until was accepted (%s): %v", scheduledFor, err)
		}
	}

	validSchedule := effectiveUntil.Add(-time.Minute)
	if _, err := service.Schedule(context.Background(), Actor{TenantID: "tenant", IdentityID: "publisher"}, approved.Rule.ID, 1, validSchedule, "within effective interval"); err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}
	service.Now = func() time.Time { return effectiveUntil.Add(time.Minute) }
	activated, err := service.ActivateDue(context.Background(), 10)
	if err != nil || activated != 0 {
		t.Fatalf("expired rule activated: count=%d err=%v", activated, err)
	}
	if got := repo.records[key(approved.Rule.ID, 1)].Rule.Status; got != StatusScheduled {
		t.Fatalf("expired scheduled rule changed status: %s", got)
	}
}

func TestPreviewOfActiveRuleIsExplicitlyReadOnly(t *testing.T) {
	service, repo := setupFinanceLifecycle()
	rule := baseRule()
	rule.Status = StatusActive
	approvedAt := rule.EffectiveFrom.Add(-time.Minute)
	rule.ApprovalID = "independent-approval"
	rule.ApprovedAt = &approvedAt
	repo.records[key(rule.ID, 1)] = Record{
		TenantID: "tenant", Rule: rule, CreatedBy: "author",
		ApprovedBy: "reviewer", PublishedBy: "publisher",
	}
	beforeTransitions := len(repo.transitions)

	result, err := service.Preview(context.Background(), Actor{TenantID: "tenant", IdentityID: "reader"}, rule.ID, 1, Input{
		MarketID: "OM", Currency: "OMR", At: rule.EffectiveFrom.Add(time.Minute),
		BasisMinor: 1000, SourceID: "active-rule-preview",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.PreviewOnly {
		t.Fatal("preview of an active rule was not marked read-only")
	}
	if len(repo.transitions) != beforeTransitions {
		t.Fatal("preview changed lifecycle state")
	}
}
