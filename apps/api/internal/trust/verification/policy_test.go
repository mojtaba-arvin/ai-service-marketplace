package verification

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

type academyTestAdapter struct {
	request Request
}

func (a *academyTestAdapter) Check(_ context.Context, request Request) (ProviderResult, error) {
	a.request = request
	return ProviderResult{
		Outcome: OutcomeClear,
		EvidenceRef: "private://trust/evidence/0123456789abcdef",
		ProviderReference: "academy-assessment:attempt-reference",
		CheckedAt: request.CheckedAt,
	}, nil
}

func academyTestPolicy(t *testing.T) (Policy, *marketconfig.Registry, *marketconfig.Matrix) {
	t.Helper()
	registry, err := marketconfig.New([]marketconfig.Config{{
		MarketID: "OM", Locale: "en", Currency: "OMR", TimeZone: "Asia/Muscat", PolicyVersion: "policy-1",
	}})
	if err != nil {
		t.Fatal(err)
	}
	matrix, err := marketconfig.NewMatrix(registry, []marketconfig.AdapterConfig{{
		MarketID: "OM", Locale: "en", PolicyVersion: "policy-1",
		Adapter: AcademyAssessmentAdapterID, Capabilities: []string{AcademyAssessmentCapability},
	}})
	if err != nil {
		t.Fatal(err)
	}
	categoryID := "category-1"
	policy := Policy{
		TenantRef: "tenant-1", MarketID: "OM", Locale: "en", PolicyVersion: "policy-1", ServiceRisk: "restricted",
		Requirements: []Requirement{{
			CheckID: AcademyCheckID(categoryID), AdapterID: AcademyAssessmentAdapterID,
			Capability: AcademyAssessmentCapability, ConsentMode: ConsentNotRequired,
			CategoryID: categoryID, RecheckAfter: 24 * time.Hour,
			ExpiresAfter: 365 * 24 * time.Hour, RequiresReview: true,
		}},
	}
	return policy, registry, matrix
}

func TestAcademyPolicyRequiresExplicitExpiryAndReview(t *testing.T) {
	policy, registry, matrix := academyTestPolicy(t)
	if err := policy.Validate(registry, matrix); err != nil {
		t.Fatalf("valid Academy policy rejected: %v", err)
	}
	policy.Requirements[0].ExpiresAfter = 0
	if !errors.Is(policy.Validate(registry, matrix), ErrInvalidPolicy) {
		t.Fatal("Academy policy without explicit expiry was accepted")
	}
	policy.Requirements[0].ExpiresAfter = 365 * 24 * time.Hour
	policy.Requirements[0].RequiresReview = false
	if !errors.Is(policy.Validate(registry, matrix), ErrInvalidPolicy) {
		t.Fatal("Academy policy without human review was accepted")
	}
}

func TestAcademyClearResultRequiresHumanApprovalBeforeDispatch(t *testing.T) {
	policy, registry, matrix := academyTestPolicy(t)
	adapter := &academyTestAdapter{}
	service := Service{
		Registry: registry,
		Matrix: matrix,
		Adapters: map[string]Adapter{AcademyAssessmentAdapterID: adapter},
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	requirement := policy.Requirements[0]
	credential, err := service.RunCheck(context.Background(), policy, requirement, "professional-1", "academy-idempotency-1", nil, now)
	if err != nil {
		t.Fatalf("run Academy check: %v", err)
	}
	if credential.Status != StatusReviewRequired || !credential.RequiresReview {
		t.Fatalf("clear Academy result bypassed review: status=%s requires_review=%v", credential.Status, credential.RequiresReview)
	}
	if !credential.ExpiresAt.Equal(now.Add(requirement.ExpiresAfter)) {
		t.Fatalf("explicit expiry not applied: got %s", credential.ExpiresAt)
	}
	if adapter.request.TenantRef != policy.TenantRef || adapter.request.CategoryID != requirement.CategoryID || !adapter.request.CheckedAt.Equal(now) {
		t.Fatalf("adapter request missing scoped context: %+v", adapter.request)
	}
	if err := EvaluateDispatch(policy, []Credential{credential}, now.Add(time.Minute)); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("unreviewed Academy evidence became dispatchable: %v", err)
	}
	reviewed, err := Review(credential, "operator-1", "reviewed source evidence", ReviewApprove, true, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("approve Academy evidence: %v", err)
	}
	if err := EvaluateDispatch(policy, []Credential{reviewed}, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("reviewed Academy evidence should be dispatchable: %v", err)
	}
}

func TestRuntimeResolveScopesAcademyRequirementsByCategory(t *testing.T) {
	categoryOne := "category-1"
	categoryTwo := "category-2"
	global := Requirement{CheckID: "identity_check", AdapterID: "identity_provider", Capability: "identity", ConsentMode: ConsentNotRequired, RecheckAfter: 24 * time.Hour}
	first := Requirement{CheckID: AcademyCheckID(categoryOne), AdapterID: AcademyAssessmentAdapterID, Capability: AcademyAssessmentCapability, ConsentMode: ConsentNotRequired, CategoryID: categoryOne, RecheckAfter: 24 * time.Hour, ExpiresAfter: 365 * 24 * time.Hour, RequiresReview: true}
	second := Requirement{CheckID: AcademyCheckID(categoryTwo), AdapterID: AcademyAssessmentAdapterID, Capability: AcademyAssessmentCapability, ConsentMode: ConsentNotRequired, CategoryID: categoryTwo, RecheckAfter: 24 * time.Hour, ExpiresAfter: 365 * 24 * time.Hour, RequiresReview: true}
	runtime := &Runtime{
		riskByCategory: map[string]riskBinding{
			riskBindingKey("tenant-1", "OM", categoryOne): {ServiceRisk: "restricted", AcademyAssessmentRequired: true},
			riskBindingKey("tenant-1", "OM", categoryTwo): {ServiceRisk: "restricted", AcademyAssessmentRequired: true},
		},
		policies: map[policyKey]resolvedPolicy{
			{tenant: "tenant-1", market: "OM", locale: "en", risk: "restricted"}: {
				Policy: Policy{TenantRef: "tenant-1", MarketID: "OM", Locale: "en", PolicyVersion: "p1", ServiceRisk: "restricted", Requirements: []Requirement{global, first, second}},
				Available: true,
			},
		},
	}
	policy, restricted, available := runtime.Resolve("tenant-1", "OM", "en", categoryOne)
	if !restricted || !available || len(policy.Requirements) != 2 {
		t.Fatalf("unexpected category policy resolution: restricted=%v available=%v requirements=%+v", restricted, available, policy.Requirements)
	}
	for _, requirement := range policy.Requirements {
		if requirement.CategoryID == categoryTwo {
			t.Fatal("category-two Academy requirement leaked into category-one policy")
		}
	}
	runtime.policies[policyKey{tenant: "tenant-1", market: "OM", locale: "en", risk: "restricted"}] = resolvedPolicy{
		Policy: Policy{TenantRef: "tenant-1", MarketID: "OM", Locale: "en", PolicyVersion: "p1", ServiceRisk: "restricted", Requirements: []Requirement{global, second}},
		Available: true,
	}
	_, restricted, available = runtime.Resolve("tenant-1", "OM", "en", categoryOne)
	if !restricted || available {
		t.Fatal("required but missing category-specific Academy check did not fail closed")
	}
}
