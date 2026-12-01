package financerules

import (
	"context"
	"testing"
	"time"
)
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

