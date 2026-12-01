package marketplace

import (
	"errors"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

func TestFinanceRuleLifecyclePostgresRejectsScheduleAndActivationAfterEffectiveUntil(t *testing.T) {
	pool, ctx := financeRuleTestPool(t)
	tenant := "finance-expiry-" + time.Now().UTC().Format("150405.000000000")
	author := financeRuleTestActor(t, ctx, pool, tenant, ActionFinanceRulesAuthor)
	reviewer := financeRuleTestActor(t, ctx, pool, tenant, ActionFinanceRulesApprove)
	publisher := financeRuleTestActor(t, ctx, pool, tenant, ActionFinanceRulesPublish)
	if _, err := pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en-OM','OMR','Asia/Muscat','finance-expiry-test-v1',true)
	`); err != nil {
		t.Fatal(err)
	}

	store := &Store{DB: pool}
	now := time.Now().UTC().Truncate(time.Microsecond)
	clock := now
	service := financerules.Service{Repository: store, Grants: store, Markets: store, Now: func() time.Time { return clock }}
	ruleID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	effectiveUntil := now.Add(2 * time.Hour)
	rule := financerules.Rule{
		ID: ruleID, Version: 1, MarketID: "OM", Currency: "OMR",
		Kind: financerules.Commission, ValueClass: financerules.Cash, Status: financerules.StatusDraft,
		Basis: financerules.FixedMinor, Rate: 125, Rounding: financerules.HalfUp,
		EffectiveFrom: now.Add(10 * time.Minute), EffectiveUntil: &effectiveUntil,
		Priority: 1, Provenance: "adopter-policy:FIN-008/effective-window-test",
	}
	created, err := service.CreateDraft(ctx, financerules.Actor{TenantID: tenant, IdentityID: author.SubjectID}, rule, "bounded rule interval")
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	approved, err := service.Approve(ctx, financerules.Actor{TenantID: tenant, IdentityID: reviewer.SubjectID}, ruleID, 1, "expiry-approval", "reviewed bounded interval")
	if err != nil {
		t.Fatalf("approve draft: %v", err)
	}
	if created.Rule.ID != approved.Rule.ID {
		t.Fatal("approval changed rule identity")
	}

	for _, scheduledFor := range []time.Time{effectiveUntil, effectiveUntil.Add(time.Second)} {
		if _, err := service.Schedule(ctx, financerules.Actor{TenantID: tenant, IdentityID: publisher.SubjectID}, ruleID, 1, scheduledFor, "outside effective interval"); !errors.Is(err, financerules.ErrInvalidRule) {
			t.Fatalf("schedule at/after effective_until was accepted (%s): %v", scheduledFor, err)
		}
	}
	for _, scheduledFor := range []time.Time{effectiveUntil, effectiveUntil.Add(time.Second)} {
		_, err := store.Transition(ctx, financerules.Transition{
			TenantID: tenant, RuleID: ruleID, Version: 1,
			Expected: financerules.StatusApproved, Next: financerules.StatusScheduled,
			ActorID: publisher.SubjectID, Reason: "direct schedule boundary",
			At: now, ScheduledFor: scheduledFor,
		})
		if !errors.Is(err, financerules.ErrInvalidRule) {
			t.Fatalf("repository allowed schedule at/after effective_until (%s): %v", scheduledFor, err)
		}
	}
	validSchedule := now.Add(time.Hour)
	if _, err := service.Schedule(ctx, financerules.Actor{TenantID: tenant, IdentityID: publisher.SubjectID}, ruleID, 1, validSchedule, "within effective interval"); err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}

	clock = effectiveUntil.Add(time.Minute)
	activated, err := service.ActivateDue(ctx, 10)
	if err != nil || activated != 0 {
		t.Fatalf("expired rule activated: count=%d err=%v", activated, err)
	}
	current, err := store.Get(ctx, tenant, ruleID, 1)
	if err != nil || current.Rule.Status != financerules.StatusScheduled {
		t.Fatalf("expired rule left scheduled state: %+v err=%v", current, err)
	}
	_, err = store.Transition(ctx, financerules.Transition{
		TenantID: tenant, RuleID: ruleID, Version: 1,
		Expected: financerules.StatusScheduled, Next: financerules.StatusActive,
		ActorID: "system:finance-rule-scheduler", Reason: "direct expiry guard regression",
		At: clock,
	})
	if !errors.Is(err, financerules.ErrLifecycleConflict) {
		t.Fatalf("repository allowed direct activation after effective_until: %v", err)
	}
	var activationEvents int
	if err = pool.QueryRow(ctx, `
		SELECT count(*) FROM finance_rule_lifecycle_events
		WHERE tenant_id=$1 AND rule_id=$2 AND event_type='activated'
	`, tenant, ruleID).Scan(&activationEvents); err != nil {
		t.Fatal(err)
	}
	if activationEvents != 0 {
		t.Fatalf("expired rule produced activation audit events: %d", activationEvents)
	}
}
