package verification

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

type fakeAdapter struct {
	result ProviderResult
	request Request
	err error
}

func (f *fakeAdapter) Check(_ context.Context, request Request) (ProviderResult, error) {
	f.request = request
	return f.result, f.err
}

func testSetup(t *testing.T, outcome Outcome) (Service, Policy, Requirement, *fakeAdapter, time.Time) {
	t.Helper()
	registry, err := marketconfig.New([]marketconfig.Config{{
		MarketID: "OM", Locale: "en-OM", Currency: "OMR",
		TimeZone: "Asia/Muscat", PolicyVersion: "om-trust-v1",
	}})
	if err != nil { t.Fatal(err) }
	matrix, err := marketconfig.NewMatrix(registry, []marketconfig.AdapterConfig{{
		MarketID: "OM", Locale: "en-OM", PolicyVersion: "om-trust-v1",
		Adapter: "screening", Capabilities: []string{"identity_check"},
	}})
	if err != nil { t.Fatal(err) }
	requirement := Requirement{
		CheckID: "identity_check", AdapterID: "screening",
		Capability: "identity_check", ConsentMode: ConsentRequired,
		RecheckAfter: 30 * 24 * time.Hour,
	}
	policy := Policy{
		TenantRef: "tenant-1", MarketID: "OM", Locale: "en-OM", PolicyVersion: "om-trust-v1",
		ServiceRisk: "standard", Requirements: []Requirement{requirement},
	}
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{result: ProviderResult{
		Outcome: outcome, EvidenceRef: "private://evidence/check-123",
		ProviderReference: "provider-check-123", CheckedAt: now.Add(-time.Hour),
		ExpiresAt: now.Add(30 * 24 * time.Hour),
	}}
	return Service{Registry: registry, Matrix: matrix, Adapters: map[string]Adapter{"screening": adapter}},
		policy, requirement, adapter, now
}

func validConsent(now time.Time) *Consent {
	return &Consent{
		SubjectRef: "subject:123", Purpose: "identity_check",
		EvidenceRef: "private://consent/record-123", PolicyVersion: "consent-document-v7",
		GrantedAt: now.Add(-2 * time.Hour),
	}
}

func TestRunCheckUsesExactMarketCapabilityAndMinimizedRequest(t *testing.T) {
	service, policy, requirement, adapter, now := testSetup(t, OutcomeClear)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "idempotency-123", validConsent(now), now)
	if err != nil { t.Fatal(err) }
	if credential.Status != StatusVerified { t.Fatalf("status = %q", credential.Status) }
	if adapter.request.SubjectRef != "subject:123" || adapter.request.ConsentEvidenceRef == "" {
		t.Fatalf("provider request did not carry opaque subject and consent references: %+v", adapter.request)
	}
	if credential.ConsentEvidenceRef != adapter.request.ConsentEvidenceRef ||
		len(credential.Events) != 1 || credential.Events[0].ConsentEvidenceRef != adapter.request.ConsentEvidenceRef {
		t.Fatalf("credential and event must preserve opaque consent provenance: credential=%+v events=%+v", credential, credential.Events)
	}
	if adapter.request.IdempotencyKey != "idempotency-123" || adapter.request.PolicyVersion != policy.PolicyVersion {
		t.Fatalf("provider request lost idempotency or policy provenance: %+v", adapter.request)
	}
	if credential.ReviewDueAt.After(credential.ExpiresAt) {
		t.Fatal("review due time must not exceed provider evidence expiry")
	}
}

func TestRunCheckRequiresExplicitConsentAndConfiguredAdapter(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeClear)
	if _, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-123", nil, now); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("missing consent error = %v", err)
	}
	lateConsent := validConsent(now)
	lateConsent.GrantedAt = now.Add(-30 * time.Minute)
	if _, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "late-key", lateConsent, now); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("consent granted after provider check error = %v", err)
	}
	delete(service.Adapters, requirement.AdapterID)
	if _, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-123", validConsent(now), now); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("missing adapter error = %v", err)
	}
}

func TestRunCheckRejectsUnknownMarketCapabilityAndInvalidProviderEvidence(t *testing.T) {
	service, policy, requirement, adapter, now := testSetup(t, OutcomeClear)
	policy.Locale = "fr-OM"
	if _, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-123", validConsent(now), now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("unknown locale error = %v", err)
	}
	policy.Locale = "en-OM"
	adapter.result.EvidenceRef = "https://public.example/document"
	if _, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-123", validConsent(now), now); !errors.Is(err, ErrInvalidProviderResult) {
		t.Fatalf("public evidence reference error = %v", err)
	}
}

func TestAdverseResultRequiresHumanReviewAndBlocksDispatch(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeAdverse)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-123", validConsent(now), now)
	if err != nil { t.Fatal(err) }
	if credential.Status != StatusReviewRequired { t.Fatalf("status = %q", credential.Status) }
	if err := EvaluateDispatch(policy, []Credential{credential}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("adverse result dispatch error = %v", err)
	}
	if _, err := Review(credential, "operator:1", "Reviewed evidence", ReviewApprove, false, now); !errors.Is(err, ErrReviewUnauthorized) {
		t.Fatalf("unauthorized review error = %v", err)
	}
	if _, err := Review(credential, credential.SubjectRef, "Self review", ReviewApprove, true, now); !errors.Is(err, ErrReviewUnauthorized) {
		t.Fatalf("self review error = %v", err)
	}
	approved, err := Review(credential, "operator:1", "Reviewed evidence", ReviewApprove, true, now)
	if err != nil { t.Fatal(err) }
	if approved.Status != StatusVerified || len(approved.Events) != 2 || approved.Events[1].ActorRef != "operator:1" {
		t.Fatalf("review decision was not audited: %+v", approved)
	}
	if err := EvaluateDispatch(policy, []Credential{approved}, now); err != nil {
		t.Fatalf("approved credential should be dispatchable: %v", err)
	}
	missingConsent := approved
	missingConsent.ConsentEvidenceRef = ""
	if err := EvaluateDispatch(policy, []Credential{missingConsent}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("missing consent provenance should be denied: %v", err)
	}
	missingReviewer := approved
	missingReviewer.ReviewerRef = ""
	if err := EvaluateDispatch(policy, []Credential{missingReviewer}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("adverse result without reviewer provenance should be denied: %v", err)
	}
	secondRequirement := Requirement{CheckID: "safety_check", AdapterID: "screening", Capability: "identity_check", ConsentMode: ConsentNotRequired, RecheckAfter: 30 * 24 * time.Hour}
	policy.Requirements = append(policy.Requirements, secondRequirement)
	mixedSubject := approved
	mixedSubject.CheckID = secondRequirement.CheckID
	mixedSubject.SubjectRef = "subject:other"
	if err := EvaluateDispatch(policy, []Credential{approved, mixedSubject}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("mixed-subject credentials should be denied: %v", err)
	}
}

func TestDispatchFailsClosedForFailedRevokedExpiredAndReviewDueCredentials(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeClear)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-123", validConsent(now), now)
	if err != nil { t.Fatal(err) }
	if err := EvaluateDispatch(policy, []Credential{credential}, now); err != nil { t.Fatal(err) }

	failed := credential
	failed.Status = StatusFailed
	if err := EvaluateDispatch(policy, []Credential{failed}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("failed credential error = %v", err)
	}
	revoked, err := Review(credential, "operator:1", "Credential revoked", ReviewRevoke, true, now)
	if err != nil { t.Fatal(err) }
	if err := EvaluateDispatch(policy, []Credential{revoked}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("revoked credential error = %v", err)
	}
	if err := EvaluateDispatch(policy, []Credential{credential}, credential.ExpiresAt); !errors.Is(err, ErrCredentialExpired) {
		t.Fatalf("expired credential error = %v", err)
	}
	if err := EvaluateDispatch(policy, []Credential{credential}, credential.ReviewDueAt); !errors.Is(err, ErrCredentialReviewDue) {
		t.Fatalf("review-due credential error = %v", err)
	}
}

func TestPolicyRejectsMissingConsentPolicyAndUnconfiguredCapability(t *testing.T) {
	service, policy, requirement, _, _ := testSetup(t, OutcomeClear)
	requirement.ConsentMode = ""
	policy.Requirements = []Requirement{requirement}
	if err := policy.Validate(service.Registry, service.Matrix); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("implicit consent policy error = %v", err)
	}
	requirement.ConsentMode = ConsentRequired
	requirement.Capability = "criminal_records"
	policy.Requirements = []Requirement{requirement}
	if err := policy.Validate(service.Registry, service.Matrix); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("unconfigured capability error = %v", err)
	}
}

func TestFailedProviderResultRequiresAuthorizedReview(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeFailed)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-failed", validConsent(now), now)
	if err != nil {
		t.Fatal(err)
	}
	if credential.Status != StatusFailed {
		t.Fatalf("failed provider result status = %q", credential.Status)
	}
	if err := EvaluateDispatch(policy, []Credential{credential}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("failed provider result dispatch error = %v", err)
	}
	if _, err := Review(credential, "operator:1", "False positive", ReviewApprove, false, now); !errors.Is(err, ErrReviewUnauthorized) {
		t.Fatalf("unauthorized failed-result review error = %v", err)
	}
	approved, err := Review(credential, "operator:1", "False positive verified", ReviewApprove, true, now)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != StatusVerified {
		t.Fatalf("approved failed-result status = %q", approved.Status)
	}
	if err := EvaluateDispatch(policy, []Credential{approved}, now); err != nil {
		t.Fatalf("reviewed credential should be dispatchable: %v", err)
	}
	missingReviewer := approved
	missingReviewer.ReviewerRef = ""
	if err := EvaluateDispatch(policy, []Credential{missingReviewer}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("failed result without reviewer provenance should be denied: %v", err)
	}
}

func TestAdvanceCredentialAuditsPeriodicRecheckAndExpiry(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeClear)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-recheck", validConsent(now), now)
	if err != nil {
		t.Fatal(err)
	}
	due, err := AdvanceCredential(credential, credential.ReviewDueAt)
	if err != nil {
		t.Fatal(err)
	}
	if due.Status != StatusRecheckDue || len(due.Events) != 2 || due.Events[1].Action != "recheck_due" {
		t.Fatalf("periodic recheck transition was not audited: %+v", due)
	}
	if err := EvaluateDispatch(policy, []Credential{due}, credential.ReviewDueAt); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("recheck-due credential dispatch error = %v", err)
	}
	repeated, err := AdvanceCredential(due, credential.ReviewDueAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(repeated.Events) != len(due.Events) {
		t.Fatal("repeated recheck scheduler delivery appended a duplicate event")
	}
	expired, err := AdvanceCredential(due, credential.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	if expired.Status != StatusExpired || len(expired.Events) != 3 || expired.Events[2].Action != "expired" {
		t.Fatalf("expiry transition was not audited: %+v", expired)
	}
}

func TestDispatchRejectsMalformedPolicyAndCredentialProvenance(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeClear)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-malformed", validConsent(now), now)
	if err != nil { t.Fatal(err) }

	missingTenant := policy
	missingTenant.TenantRef = ""
	if err := EvaluateDispatch(missingTenant, []Credential{credential}, now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("empty tenant policy error = %v", err)
	}
	duplicateRequirement := policy
	duplicateRequirement.Requirements = append(append([]Requirement(nil), policy.Requirements...), requirement)
	if err := EvaluateDispatch(duplicateRequirement, []Credential{credential}, now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("duplicate check requirement error = %v", err)
	}

	invalid := credential
	invalid.CheckedAt = time.Time{}
	if err := EvaluateDispatch(policy, []Credential{invalid}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("missing checked-at provenance error = %v", err)
	}
	invalid = credential
	invalid.EvidenceRef = "https://public.example/evidence"
	if err := EvaluateDispatch(policy, []Credential{invalid}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("public evidence reference error = %v", err)
	}
	invalid = credential
	invalid.ProviderReference = " "
	if err := EvaluateDispatch(policy, []Credential{invalid}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("empty provider reference error = %v", err)
	}
}

func TestDispatchRejectsCrossTenantCredential(t *testing.T) {
	service, policy, requirement, _, now := testSetup(t, OutcomeClear)
	credential, err := service.RunCheck(context.Background(), policy, requirement, "subject:123", "key-tenant", validConsent(now), now)
	if err != nil {
		t.Fatal(err)
	}
	credential.TenantRef = "tenant-2"
	if err := EvaluateDispatch(policy, []Credential{credential}, now); !errors.Is(err, ErrCredentialNotDispatchable) {
		t.Fatalf("cross-tenant credential dispatch error = %v", err)
	}
}
