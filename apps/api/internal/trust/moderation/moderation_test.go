package moderation

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

func validPolicy() Policy {
	return Policy{
		Version:        "tenant-policy-v1",
		ReasonCodes:    []string{"policy_violation", "insufficient_context"},
		Actions: []Action{
			{Code: "no_change", Disposition: DispositionUnchanged},
			{Code: "limit_visibility", Disposition: DispositionLimited},
			{Code: "hide_from_public", Disposition: DispositionHidden},
		},
		AppealsEnabled: boolPtr(true),
	}
}

func validCase() Case {
	return Case{
		ID:                     "case-1",
		TenantID:               "tenant-1",
		SourceType:             "order_review",
		SourceID:               "review-1",
		SourceVersion:          "v1",
		SourceHash:             "hash",
		SourceAuthorIdentityID: "author-1",
		PolicyVersion:          "tenant-policy-v1",
		Status:                 CaseUnderReview,
		Disposition:            DispositionUnchanged,
	}
}

func TestDecodePolicyDocumentRequiresExplicitAdopterPolicy(t *testing.T) {
	t.Run("valid explicit policy", func(t *testing.T) {
		raw, err := json.Marshal(validPolicy())
		if err != nil {
			t.Fatal(err)
		}
		policy, canonical, hash, err := DecodePolicyDocument(raw)
		if err != nil {
			t.Fatalf("DecodePolicyDocument: %v", err)
		}
		if policy.Version != "tenant-policy-v1" || len(canonical) == 0 || len(hash) != 64 {
			t.Fatalf("unexpected canonical policy result: %#v %q %q", policy, canonical, hash)
		}
	})

	t.Run("appeals setting must be explicit", func(t *testing.T) {
		raw := []byte(`{"version":"tenant-policy-v1","reason_codes":["policy_violation"],"actions":[{"code":"hide","disposition":"hidden"}]}`)
		if _, _, _, err := DecodePolicyDocument(raw); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy, got %v", err)
		}
	})

	t.Run("unknown policy fields are rejected", func(t *testing.T) {
		raw := []byte(`{"version":"tenant-policy-v1","reason_codes":["policy_violation"],"actions":[{"code":"hide","disposition":"hidden"}],"appeals_enabled":true,"appeal_limit":1}`)
		if _, _, _, err := DecodePolicyDocument(raw); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy, got %v", err)
		}
	})

	t.Run("empty reason taxonomy is rejected", func(t *testing.T) {
		policy := validPolicy()
		policy.ReasonCodes = nil
		if err := policy.Validate(); !errors.Is(err, ErrInvalidPolicy) {
			t.Fatalf("expected ErrInvalidPolicy, got %v", err)
		}
	})
}

func TestCanonicalSourcePayloadIsStableAndObjectOnly(t *testing.T) {
	first, firstHash, err := CanonicalSourcePayload(json.RawMessage(`{"z":2,"a":{"y":true,"x":"value"}}`))
	if err != nil {
		t.Fatal(err)
	}
	second, secondHash, err := CanonicalSourcePayload(json.RawMessage(`{ "a": { "x": "value", "y": true }, "z": 2 }`))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) || firstHash != secondHash {
		t.Fatalf("canonical payload mismatch: %s %s / %s %s", first, firstHash, second, secondHash)
	}
	if _, _, err := CanonicalSourcePayload(json.RawMessage(`["not","an","object"]`)); !errors.Is(err, ErrInvalidSourceSnapshot) {
		t.Fatalf("expected object-only validation, got %v", err)
	}
	if _, _, err := CanonicalSourcePayload(json.RawMessage(`{"ok":true} {"extra":true}`)); !errors.Is(err, ErrInvalidSourceSnapshot) {
		t.Fatalf("expected trailing-content rejection, got %v", err)
	}
}

func TestSourceSnapshotRequiresTrustedProvenance(t *testing.T) {
	snapshot := SourceSnapshot{
		TenantID:         "tenant-1",
		SourceType:       "order_review",
		SourceID:         "review-1",
		Version:          "revision-3",
		AuthorIdentityID: "author-1",
		Payload:          json.RawMessage(`{"text":"review body","rating":4}`),
		CapturedAt:       time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
	}
	canonical, hash, err := snapshot.Validate()
	if err != nil {
		t.Fatal(err)
	}
	if len(canonical) == 0 || len(hash) != 64 {
		t.Fatalf("expected canonical payload and SHA-256, got %q %q", canonical, hash)
	}
	snapshot.AuthorIdentityID = ""
	if _, _, err := snapshot.Validate(); !errors.Is(err, ErrInvalidSourceSnapshot) {
		t.Fatalf("expected missing provenance rejection, got %v", err)
	}
}

func TestStartReviewAndApplyDecisionEnforcePolicyAndSeparation(t *testing.T) {
	reported := validCase()
	reported.Status = CaseReported
	reviewing, err := StartReview(reported)
	if err != nil || reviewing.Status != CaseUnderReview {
		t.Fatalf("StartReview = %#v, %v", reviewing, err)
	}
	if _, err := StartReview(reviewing); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected invalid transition, got %v", err)
	}

	policy := validPolicy()
	if _, err := ApplyDecision(reviewing, policy, "author-1", "hide_from_public", "policy_violation", "detail"); !errors.Is(err, ErrIndependentReviewerRequired) {
		t.Fatalf("author must not moderate own content, got %v", err)
	}
	if _, err := ApplyDecision(reviewing, policy, "moderator-1", "unknown_action", "policy_violation", "detail"); !errors.Is(err, ErrActionCodeNotAllowed) {
		t.Fatalf("expected action allowlist enforcement, got %v", err)
	}
	if _, err := ApplyDecision(reviewing, policy, "moderator-1", "hide_from_public", "unknown_reason", "detail"); !errors.Is(err, ErrReasonCodeNotAllowed) {
		t.Fatalf("expected reason allowlist enforcement, got %v", err)
	}

	actioned, err := ApplyDecision(reviewing, policy, "moderator-1", "limit_visibility", "policy_violation", "detail")
	if err != nil {
		t.Fatal(err)
	}
	if actioned.Status != CaseActioned || actioned.Disposition != DispositionLimited || actioned.DecisionVersion != 1 {
		t.Fatalf("unexpected actioned case: %#v", actioned)
	}
	dismissed, err := ApplyDecision(reviewing, policy, "moderator-2", "no_change", "insufficient_context", "")
	if err != nil {
		t.Fatal(err)
	}
	if dismissed.Status != CaseDismissed || dismissed.Disposition != DispositionUnchanged {
		t.Fatalf("unchanged action must dismiss without altering source: %#v", dismissed)
	}
}

func TestAppealSubmissionAndIndependentReviewerDecision(t *testing.T) {
	policy := validPolicy()
	caseRecord, err := ApplyDecision(validCase(), policy, "moderator-1", "hide_from_public", "policy_violation", "reason")
	if err != nil {
		t.Fatal(err)
	}
	if err := CanSubmitAppeal(caseRecord, policy, "someone-else"); !errors.Is(err, ErrIndependentReviewerRequired) {
		t.Fatalf("only the affected author may appeal, got %v", err)
	}
	if err := CanSubmitAppeal(caseRecord, policy, "author-1"); err != nil {
		t.Fatalf("author appeal rejected: %v", err)
	}
	disabled := policy
	disabled.AppealsEnabled = boolPtr(false)
	if err := CanSubmitAppeal(caseRecord, disabled, "author-1"); !errors.Is(err, ErrPolicyAppealsDisabled) {
		t.Fatalf("expected policy-controlled appeal availability, got %v", err)
	}

	appeal := Appeal{
		ID:                          "appeal-1",
		TenantID:                    "tenant-1",
		CaseID:                      caseRecord.ID,
		CaseDecisionVersion:         caseRecord.DecisionVersion,
		AppellantIdentityID:         "author-1",
		OriginalModeratorIdentityID: "moderator-1",
		Status:                      AppealPending,
	}
	for _, reviewer := range []string{"", "author-1", "moderator-1"} {
		if _, err := AssignAppeal(appeal, caseRecord, reviewer); !errors.Is(err, ErrIndependentReviewerRequired) {
			t.Fatalf("reviewer %q should be rejected, got %v", reviewer, err)
		}
	}
	assigned, err := AssignAppeal(appeal, caseRecord, "appeal-reviewer-1")
	if err != nil || assigned.Status != AppealAssigned {
		t.Fatalf("AssignAppeal = %#v, %v", assigned, err)
	}
	if _, _, err := DecideAppeal(assigned, caseRecord, policy, "moderator-1", AppealDecisionReverse, "policy_violation", ""); !errors.Is(err, ErrAppealNotAssigned) {
		t.Fatalf("original moderator must not decide appeal, got %v", err)
	}
	if _, _, err := DecideAppeal(assigned, caseRecord, policy, "appeal-reviewer-2", AppealDecisionReverse, "policy_violation", ""); !errors.Is(err, ErrAppealNotAssigned) {
		t.Fatalf("only assigned reviewer may decide appeal, got %v", err)
	}
	reversed, restored, err := DecideAppeal(assigned, caseRecord, policy, "appeal-reviewer-1", AppealDecisionReverse, "insufficient_context", "independent review")
	if err != nil {
		t.Fatal(err)
	}
	if reversed.Status != AppealReversed || restored.Status != CaseDismissed ||
		restored.Disposition != DispositionUnchanged || restored.ActionCode != "" ||
		restored.DecisionVersion != caseRecord.DecisionVersion+1 {
		t.Fatalf("appeal reversal did not restore neutral visibility: appeal=%#v case=%#v", reversed, restored)
	}
}

func TestAppealUpholdPreservesModerationDisposition(t *testing.T) {
	policy := validPolicy()
	caseRecord, err := ApplyDecision(validCase(), policy, "moderator-1", "limit_visibility", "policy_violation", "")
	if err != nil {
		t.Fatal(err)
	}
	appeal, err := AssignAppeal(Appeal{
		ID:                          "appeal-2",
		CaseDecisionVersion:         caseRecord.DecisionVersion,
		AppellantIdentityID:         "author-1",
		OriginalModeratorIdentityID: "moderator-1",
		Status:                      AppealPending,
	}, caseRecord, "appeal-reviewer-2")
	if err != nil {
		t.Fatal(err)
	}
	decided, unchanged, err := DecideAppeal(appeal, caseRecord, policy, "appeal-reviewer-2", AppealDecisionUphold, "policy_violation", "independent review")
	if err != nil {
		t.Fatal(err)
	}
	if decided.Status != AppealUpheld || unchanged.Status != CaseActioned || unchanged.Disposition != DispositionLimited {
		t.Fatalf("upheld appeal changed moderation disposition: appeal=%#v case=%#v", decided, unchanged)
	}
}


func TestAppealsAreVersionedWithoutAnAdopterUnspecifiedLimit(t *testing.T) {
	policy:=validPolicy()
	caseRecord,err:=ApplyDecision(validCase(),policy,"moderator-1","hide_from_public","policy_violation","initial decision")
	if err!=nil{t.Fatal(err)}
	first:=Appeal{ID:"appeal-first",CaseID:caseRecord.ID,CaseDecisionVersion:caseRecord.DecisionVersion,
		AppellantIdentityID:"author-1",OriginalModeratorIdentityID:"moderator-1",Status:AppealPending}
	second:=Appeal{ID:"appeal-second",CaseID:caseRecord.ID,CaseDecisionVersion:caseRecord.DecisionVersion,
		AppellantIdentityID:"author-1",OriginalModeratorIdentityID:"moderator-1",Status:AppealPending}
	assignedFirst,err:=AssignAppeal(first,caseRecord,"reviewer-1")
	if err!=nil{t.Fatal(err)}
	assignedSecond,err:=AssignAppeal(second,caseRecord,"reviewer-2")
	if err!=nil{t.Fatalf("second appeal was unexpectedly limited: %v",err)}
	upheld,nextCase,err:=DecideAppeal(assignedFirst,caseRecord,policy,"reviewer-1",AppealDecisionUphold,"policy_violation","independent review")
	if err!=nil{t.Fatal(err)}
	if upheld.Status!=AppealUpheld||nextCase.DecisionVersion!=caseRecord.DecisionVersion+1||nextCase.Status!=CaseActioned{
		t.Fatalf("upheld appeal did not advance decision version: appeal=%#v case=%#v",upheld,nextCase)
	}
	if _,_,err=DecideAppeal(assignedSecond,nextCase,policy,"reviewer-2",AppealDecisionReverse,"policy_violation","stale review");!errors.Is(err,ErrInvalidTransition){
		t.Fatalf("stale appeal must not decide a newer case version, got %v",err)
	}
	superseded,err:=SupersedeAppeal(assignedSecond)
	if err!=nil||superseded.Status!=AppealSuperseded{
		t.Fatalf("stale appeal was not superseded: %#v %v",superseded,err)
	}
	newVersionAppeal:=Appeal{ID:"appeal-third",CaseID:caseRecord.ID,CaseDecisionVersion:nextCase.DecisionVersion,
		AppellantIdentityID:"author-1",OriginalModeratorIdentityID:"moderator-1",Status:AppealPending}
	if _,err=AssignAppeal(newVersionAppeal,nextCase,"reviewer-3");err!=nil{
		t.Fatalf("new appeal against the new decision version was blocked: %v",err)
	}
}
