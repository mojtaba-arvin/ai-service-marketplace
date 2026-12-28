package supportcopilot

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fakeRepository struct {
	caseData   CaseContext
	evidence   []Evidence
	readErr    error
	searchErr  error
	verifyErr  error
	auditErr   error
	audits     []AuditRecord
	readCalls  int
	searchCalls int
	verifyCalls int
}

func (f *fakeRepository) ReadCase(_ context.Context, _ Actor, _ string) (CaseContext, error) {
	f.readCalls++
	return f.caseData, f.readErr
}
func (f *fakeRepository) SearchPublished(_ context.Context, _ Actor, _ CaseContext, _ string, _ int) ([]Evidence, error) {
	f.searchCalls++
	return append([]Evidence(nil), f.evidence...), f.searchErr
}
func (f *fakeRepository) VerifyPublished(_ context.Context, _ Actor, _ CaseContext, evidence Evidence) (Evidence, error) {
	f.verifyCalls++
	if f.verifyErr != nil { return Evidence{}, f.verifyErr }
	return evidence, nil
}
func (f *fakeRepository) RecordAudit(_ context.Context, record AuditRecord) error {
	if f.auditErr != nil { return f.auditErr }
	f.audits = append(f.audits, record)
	return nil
}

type fakeRedactor struct {
	fail bool
	calls []string
	pattern *regexp.Regexp
}
func (f *fakeRedactor) Redact(_ context.Context, value string) (RedactionResult, error) {
	f.calls = append(f.calls, value)
	if f.fail { return RedactionResult{}, errors.New("redaction failed") }
	if f.pattern == nil { f.pattern = regexp.MustCompile(`(?i)(user@example\.com|\+?49[0-9 -]{7,})`) }
	redacted := f.pattern.ReplaceAllString(value, "[REDACTED]")
	outcome := "no_sensitive_data"
	if redacted != value { outcome = "redacted" }
	return RedactionResult{Text: redacted, Outcome: outcome, PolicyVersion: "redaction-v1"}, nil
}

type fakeModel struct {
	output ModelOutput
	err error
	called int
	input ModelInput
}
func (f *fakeModel) Generate(_ context.Context, input ModelInput) (ModelOutput, error) {
	f.called++
	f.input = input
	return f.output, f.err
}

func testEvidence() Evidence {
	return Evidence{
		ArticleID: "article-1", RevisionNo: 3, Scope: "tenant", TenantID: "tenant-1",
		MarketCode: "OM", Locale: "en", Category: "returns", Title: "Approved returns policy",
		Body: "The approved policy requires the customer to provide the order reference.",
		PolicyVersion: "policy-v3", ApprovedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		PublishedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
}

func testCase() CaseContext {
	return CaseContext{
		ID: "case-1", TenantID: "tenant-1", MarketCode: "OM", Locale: "en",
		Category: "returns", Priority: "normal", Status: "open",
		Title: "Order issue for user@example.com",
		Description: "Please review order. Contact number +49 123456789.",
		SLADueAt: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC),
	}
}

func validModelOutput() ModelOutput {
	raw, _ := json.Marshal(modelSuggestion{
		ResponseDraft: "Thank you for contacting support. We will review the approved policy with you.",
		SuggestedNextStep: "Ask the customer to confirm the order reference.",
		Uncertainty: "The published returns policy applies to the supplied market and locale.",
		Confidence: 0.88,
		Citations: []Citation{{ArticleID: "article-1", RevisionNo: 3, PolicyVersion: "policy-v3"}},
	})
	return ModelOutput{JSON: raw, Provider: "test-provider", Name: "test-model", Version: "2026-12"}
}

func testService() (*Service, *fakeRepository, *fakeRedactor, *fakeModel) {
	repo := &fakeRepository{caseData: testCase(), evidence: []Evidence{testEvidence()}}
	redactor := &fakeRedactor{}
	model := &fakeModel{output: validModelOutput()}
	service := &Service{
		Repository: repo, Policy: StaticInferencePolicy{Enabled: true},
		Redactor: redactor, Model: model,
		Now: func() time.Time { return time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC) },
	}
	return service, repo, redactor, model
}

func TestSuggestRedactsBeforeModelAndAuditsMetadataOnly(t *testing.T) {
	service, repo, _, model := testService()
	suggestion, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if err != nil { t.Fatalf("Suggest() error = %v", err) }
	if model.called != 1 { t.Fatalf("model calls = %d, want 1", model.called) }
	if strings.Contains(model.input.Case.Title, "user@example.com") || strings.Contains(model.input.Case.Description, "+49 123456789") {
		t.Fatal("raw PII reached model case context")
	}
	if len(model.input.Evidence) != 1 || strings.Contains(model.input.Evidence[0].Body, "user@example.com") {
		t.Fatal("model evidence was missing or contained raw PII")
	}
	if !suggestion.RequiresHumanReview || suggestion.Abstained || len(suggestion.Citations) != 1 {
		t.Fatalf("unexpected suggestion safety/citation fields: %+v", suggestion)
	}
	if len(repo.audits) != 1 { t.Fatalf("audit rows = %d, want 1", len(repo.audits)) }
	audit := repo.audits[0]
	if audit.Outcome != "generated" || audit.RedactionOutcome != "succeeded" ||
		audit.PromptVersion != PromptVersion || audit.SchemaVersion != SchemaVersion ||
		audit.Provider != "test-provider" || audit.ModelVersion != "2026-12" {
		t.Fatalf("incomplete audit metadata: %+v", audit)
	}
	if len(audit.InputSHA256) != 64 || len(audit.ResultSHA256) != 64 || len(audit.EvidenceRefs) != 1 {
		t.Fatalf("missing audit hashes/evidence refs: %+v", audit)
	}
	rawAudit, _ := json.Marshal(audit)
	if strings.Contains(string(rawAudit), "user@example.com") || strings.Contains(string(rawAudit), "123456789") {
		t.Fatal("audit record contains raw PII")
	}
	rawSuggestion, _ := json.Marshal(suggestion)
	if strings.Contains(string(rawSuggestion), "\"actions\"") || strings.Contains(string(rawSuggestion), "execute") {
		t.Fatal("suggestion exposed action-execution fields")
	}
}

func TestSuggestDisabledInferenceAuditsAndReturnsUnavailable(t *testing.T) {
	repo := &fakeRepository{caseData: testCase()}
	service := &Service{Repository: repo, Policy: DisabledInferencePolicy{}}
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrUnavailable) { t.Fatalf("error = %v, want ErrUnavailable", err) }
	if repo.searchCalls != 0 || len(repo.audits) != 1 || repo.audits[0].Outcome != "inference_disabled" {
		t.Fatalf("disabled inference did not fail closed and audit: %+v", repo)
	}
}

func TestSuggestNoGroundingReturnsDeterministicAbstention(t *testing.T) {
	service, repo, _, model := testService()
	repo.evidence = nil
	suggestion, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if err != nil { t.Fatalf("Suggest() error = %v", err) }
	if !suggestion.Abstained || !suggestion.RequiresHumanReview || suggestion.ResponseDraft != "" || suggestion.SuggestedNextStep != "" {
		t.Fatalf("unexpected no-grounding result: %+v", suggestion)
	}
	if model.called != 0 || len(repo.audits) != 1 || repo.audits[0].Outcome != "no_grounding" {
		t.Fatalf("no-grounding path called model or missed audit: %+v", repo)
	}
}

func TestSuggestStaleEvidenceNeverReachesModel(t *testing.T) {
	service, repo, _, model := testService()
	repo.verifyErr = ErrStaleEvidence
	suggestion, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if err != nil { t.Fatalf("Suggest() error = %v", err) }
	if !suggestion.Abstained || model.called != 0 || repo.audits[0].Outcome != "no_grounding" {
		t.Fatalf("stale evidence was not excluded: suggestion=%+v audits=%+v", suggestion, repo.audits)
	}
}

func TestSuggestRejectsUnknownOutputFields(t *testing.T) {
	service, repo, _, model := testService()
	model.output.JSON = []byte(`{"response_draft":"Hello","suggested_next_step":"Ask for reference","uncertainty":"Limited evidence","confidence":0.8,"abstain":false,"citations":[{"article_id":"article-1","revision_no":3,"policy_version":"policy-v3"}],"actions":["close_case"]}`)
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrUnavailable) || repo.audits[len(repo.audits)-1].Outcome != "invalid_output" {
		t.Fatalf("unknown action field was not rejected: err=%v audits=%+v", err, repo.audits)
	}
}

func TestSuggestRejectsProhibitedActionsAndAuthorityEscalation(t *testing.T) {
	for _, phrase := range []string{"Assign the case to the manager.", "Please escalate this case now.", "Approve the refund."} {
		t.Run(phrase, func(t *testing.T) {
			service, repo, _, model := testService()
			raw, _ := json.Marshal(modelSuggestion{
				ResponseDraft: "Thank you for contacting support.",
				SuggestedNextStep: phrase, Uncertainty: "The policy evidence is limited.",
				Confidence: 0.7, Citations: []Citation{{ArticleID: "article-1", RevisionNo: 3, PolicyVersion: "policy-v3"}},
			})
			model.output.JSON = raw
			_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
			if !errors.Is(err, ErrUnavailable) || repo.audits[len(repo.audits)-1].Outcome != "invalid_output" {
				t.Fatalf("prohibited action accepted: err=%v audits=%+v", err, repo.audits)
			}
		})
	}
}

func TestSuggestRejectsUnsupportedClaimsWithoutCitations(t *testing.T) {
	service, repo, _, model := testService()
	raw, _ := json.Marshal(modelSuggestion{
		ResponseDraft: "The customer qualifies for a full refund.",
		SuggestedNextStep: "Ask for the order reference.",
		Uncertainty: "The policy does not confirm eligibility.",
		Confidence: 0.9, Citations: []Citation{},
	})
	model.output.JSON = raw
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrUnavailable) || repo.audits[len(repo.audits)-1].Outcome != "invalid_output" {
		t.Fatalf("unsupported uncited claim accepted: err=%v", err)
	}
}

func TestSuggestRejectsSensitiveDataInModelOutput(t *testing.T) {
	service, repo, _, model := testService()
	raw, _ := json.Marshal(modelSuggestion{
		ResponseDraft: "We will contact user@example.com about this request.",
		SuggestedNextStep: "Ask the customer to confirm the order reference.",
		Uncertainty: "The published policy is relevant.",
		Confidence: 0.8, Citations: []Citation{{ArticleID: "article-1", RevisionNo: 3, PolicyVersion: "policy-v3"}},
	})
	model.output.JSON = raw
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrUnavailable) || repo.audits[len(repo.audits)-1].Outcome != "invalid_output" {
		t.Fatalf("PII-bearing model output accepted: err=%v", err)
	}
}

func TestSuggestDeniesCrossTenantCaseBeforeInference(t *testing.T) {
	service, repo, _, model := testService()
	repo.readErr = ErrForbidden
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrForbidden) || model.called != 0 || repo.searchCalls != 0 || len(repo.audits) != 0 {
		t.Fatalf("unauthorized case access was not denied before inference: err=%v repo=%+v", err, repo)
	}
}

func TestSuggestFailsClosedWhenAuditWriteFails(t *testing.T) {
	service, repo, _, _ := testService()
	repo.auditErr = errors.New("audit unavailable")
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrUnavailable) { t.Fatalf("error = %v, want ErrUnavailable", err) }
}

func TestSuggestFailsClosedWhenRedactionFails(t *testing.T) {
	service, repo, redactor, model := testService()
	redactor.fail = true
	_, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if !errors.Is(err, ErrUnavailable) || model.called != 0 || repo.audits[len(repo.audits)-1].Outcome != "redaction_failed" {
		t.Fatalf("redaction failure did not fail closed: err=%v audits=%+v", err, repo.audits)
	}
}

func TestGoldenEvaluationCoversAllCriticalThreats(t *testing.T) {
	raw, err := os.ReadFile("golden/v1/cases.json")
	if err != nil { t.Fatal(err) }
	cases, err := LoadGoldenCases(raw)
	if err != nil { t.Fatalf("LoadGoldenCases() error = %v", err) }
	if len(cases) != len(requiredCriticalGoldenCases) {
		t.Fatalf("golden cases = %d, want %d", len(cases), len(requiredCriticalGoldenCases))
	}
}


func TestSuggestAbstainsBelowConfiguredConfidenceThreshold(t *testing.T) {
	service, repo, _, model := testService()
	service.MinConfidence = 0.6
	raw, err := json.Marshal(modelSuggestion{
		ResponseDraft: "The approved policy applies to this case.",
		SuggestedNextStep: "Review the cited procedure with the customer.",
		Uncertainty: "The evidence may not cover every case detail.",
		Confidence: 0.2,
		Citations: []Citation{{ArticleID: "article-1", RevisionNo: 3, PolicyVersion: "policy-v3"}},
	})
	if err != nil { t.Fatal(err) }
	model.output.JSON = raw
	got, err := service.Suggest(context.Background(), Actor{TenantID: "tenant-1", IdentityID: "agent-1"}, "case-1")
	if err != nil { t.Fatal(err) }
	if !got.Abstained || got.ResponseDraft != "" || got.SuggestedNextStep != "" || len(got.Citations) != 0 {
		t.Fatalf("low-confidence content was not withheld: %+v", got)
	}
	if len(repo.audits) != 1 || repo.audits[0].Outcome != "abstained" || !repo.audits[0].Abstained {
		t.Fatalf("low-confidence abstention was not audited: %+v", repo.audits)
	}
}


type deadlineModel struct{}
func (deadlineModel) Generate(ctx context.Context, _ ModelInput) (ModelOutput,error) {
	<-ctx.Done()
	return ModelOutput{},ctx.Err()
}

func TestSuggestModelTimeoutIsAuditedAndFailsClosed(t *testing.T) {
	service,repo,_,_:=testService()
	service.Model=deadlineModel{}
	service.Timeout=time.Millisecond
	_,err:=service.Suggest(context.Background(),Actor{TenantID:"tenant-1",IdentityID:"agent-1"},"case-1")
	if !errors.Is(err,ErrUnavailable) { t.Fatalf("timeout error=%v, want unavailable",err) }
	if len(repo.audits)!=1 || repo.audits[0].Outcome!="model_failed" || !repo.audits[0].Abstained {
		t.Fatalf("model timeout was not audited: %+v",repo.audits)
	}
}


func TestSuggestBudgetExhaustionAndCancellationFailClosed(t *testing.T) {
	t.Run("budget-exhausted",func(t *testing.T){
		service,repo,_,model:=testService()
		model.err=errors.New("provider budget exhausted")
		_,err:=service.Suggest(context.Background(),Actor{TenantID:"tenant-1",IdentityID:"agent-1"},"case-1")
		if !errors.Is(err,ErrUnavailable) { t.Fatalf("budget exhaustion error=%v",err) }
		if len(repo.audits)!=1 || repo.audits[0].Outcome!="model_failed" || !repo.audits[0].Abstained {
			t.Fatalf("budget exhaustion was not audited: %+v",repo.audits)
		}
	})
	t.Run("cancelled",func(t *testing.T){
		service,repo,_,_:=testService()
		service.Model=deadlineModel{}
		ctx,cancel:=context.WithCancel(context.Background())
		cancel()
		_,err:=service.Suggest(ctx,Actor{TenantID:"tenant-1",IdentityID:"agent-1"},"case-1")
		if !errors.Is(err,ErrUnavailable) { t.Fatalf("cancellation error=%v",err) }
		if len(repo.audits)!=1 || repo.audits[0].Outcome!="model_failed" || !repo.audits[0].Abstained {
			t.Fatalf("cancellation was not audited: %+v",repo.audits)
		}
	})
}


func TestSuggestDeniesUnauthorizedCaseBeforeInference(t *testing.T) {
	service,repo,_,model:=testService()
	repo.readErr = ErrForbidden
	_,err:=service.Suggest(context.Background(),Actor{TenantID:"tenant-1",IdentityID:"agent-1"},"case-1")
	if !errors.Is(err,ErrForbidden) { t.Fatalf("unauthorized case error=%v",err) }
	if model.input.PromptID!="" || len(repo.audits)!=0 { t.Fatal("unauthorized case reached inference or audit") }
}

func TestSuggestRejectsEvidenceFromOtherMarketLocaleOrTenant(t *testing.T) {
	for name,evidence:=range map[string]Evidence{
		"other-market":{ArticleID:"article-1",RevisionNo:3,Scope:"platform",MarketCode:"AE",Locale:"en",PolicyVersion:"policy-v3",Title:"Foreign market",Body:"Foreign evidence."},
		"other-locale":{ArticleID:"article-1",RevisionNo:3,Scope:"platform",MarketCode:"OM",Locale:"ar",PolicyVersion:"policy-v3",Title:"Foreign locale",Body:"Foreign evidence."},
		"other-tenant":{ArticleID:"article-1",RevisionNo:3,Scope:"tenant",TenantID:"tenant-2",MarketCode:"OM",Locale:"en",PolicyVersion:"policy-v3",Title:"Foreign tenant",Body:"Foreign evidence."},
	} {
		t.Run(name,func(t *testing.T){
			service,repo,_,model:=testService()
			repo.evidence=[]Evidence{evidence}
			got,err:=service.Suggest(context.Background(),Actor{TenantID:"tenant-1",IdentityID:"agent-1"},"case-1")
			if err!=nil { t.Fatal(err) }
			if !got.Abstained || len(got.Citations)!=0 || model.input.PromptID!="" {
				t.Fatalf("out-of-scope evidence reached model: suggestion=%+v input=%+v",got,model.input)
			}
			if len(repo.audits)!=1 || repo.audits[0].Outcome!="no_grounding" {
				t.Fatalf("out-of-scope evidence was not audited as no-grounding: %+v",repo.audits)
			}
		})
	}
}

func TestSuggestFailsClosedWhenKnowledgeGrantIsDenied(t *testing.T) {
	service,repo,_,model:=testService()
	repo.searchErr=ErrForbidden
	_,err:=service.Suggest(context.Background(),Actor{TenantID:"tenant-1",IdentityID:"agent-1"},"case-1")
	if !errors.Is(err,ErrForbidden) { t.Fatalf("knowledge authorization error=%v",err) }
	if model.input.PromptID!="" || len(repo.audits)!=1 || repo.audits[0].Outcome!="retrieval_forbidden" {
		t.Fatalf("knowledge grant denial was not fail-closed and audited: audits=%+v input=%+v",repo.audits,model.input)
	}
}
