package marketplace

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func identityRetentionTestPolicy(now time.Time, rules ...IdentityRetentionRule) IdentityRetentionPolicy {
	return IdentityRetentionPolicy{
		PolicyID: "adopter-identity-retention", Version: "v1",
		EffectiveAt: now.Add(-time.Hour), ApprovedBy: "privacy-owner",
		EvidenceRef: "https://example.invalid/policies/identity-retention-v1",
		Rules: rules,
	}
}

func TestParseIdentityRetentionPolicyRequiresExplicitAdopterPolicy(t *testing.T) {
	if _, err := ParseIdentityRetentionPolicy(nil); !errors.Is(err, ErrIdentityRetentionPolicyUnconfigured) {
		t.Fatalf("empty policy should fail closed, got %v", err)
	}
	valid := `{"policy_id":"p1","version":"v1","effective_at":"2026-12-01T00:00:00Z","approved_by":"owner","evidence_ref":"policy-ref","rules":[{"record_class":"otp_challenge","retention_seconds":3600}]}`
	if _, err := ParseIdentityRetentionPolicy([]byte(valid)); err != nil {
		t.Fatalf("valid explicit policy rejected: %v", err)
	}
	if _, err := ParseIdentityRetentionPolicy([]byte(strings.TrimSuffix(valid, "}") + `,"default_retention_seconds":3600}`)); !errors.Is(err, ErrIdentityRetentionPolicyUnconfigured) {
		t.Fatalf("unknown fields must fail closed, got %v", err)
	}
	if _, err := ParseIdentityRetentionPolicy([]byte(valid + ` {}`)); !errors.Is(err, ErrIdentityRetentionPolicyUnconfigured) {
		t.Fatalf("trailing JSON must fail closed, got %v", err)
	}
	duplicateKey := strings.Replace(valid, `"policy_id":"p1"`, `"policy_id":"p1","policy_id":"p2"`, 1)
	if _, err := ParseIdentityRetentionPolicy([]byte(duplicateKey)); !errors.Is(err, ErrIdentityRetentionPolicyUnconfigured) {
		t.Fatalf("duplicate JSON object keys must fail closed, got %v", err)
	}
}

func TestValidateIdentityRetentionPolicyRejectsAmbiguousRules(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		rules []IdentityRetentionRule
	}{
		{name: "missing rules"},
		{name: "duplicate class", rules: []IdentityRetentionRule{{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 1}, {RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 2}}},
		{name: "unsupported class", rules: []IdentityRetentionRule{{RecordClass: "phone_identity", RetentionSeconds: 1}}},
		{name: "zero duration", rules: []IdentityRetentionRule{{RecordClass: IdentityRetentionOTPChallenge}}},
		{name: "negative duration", rules: []IdentityRetentionRule{{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: -1}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy := identityRetentionTestPolicy(now, test.rules...)
			if err := ValidateIdentityRetentionPolicy(policy); !errors.Is(err, ErrIdentityRetentionPolicyUnconfigured) {
				t.Fatalf("invalid policy should fail closed, got %v", err)
			}
		})
	}
}

func TestEvaluateIdentityRetentionUsesExactRetentionBoundary(t *testing.T) {
	terminalAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	policy := identityRetentionTestPolicy(terminalAt, IdentityRetentionRule{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 3600})
	candidate := IdentityRetentionCandidate{RecordClass: IdentityRetentionOTPChallenge, TerminalState: IdentityRetentionStateConsumed, TerminalAt: &terminalAt}

	before := terminalAt.Add(time.Hour - time.Nanosecond)
	decision, err := EvaluateIdentityRetention(policy, candidate, before)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonRetentionNotElapsed {
		t.Fatalf("before cutoff should remain ineligible: decision=%#v err=%v", decision, err)
	}

	at := terminalAt.Add(time.Hour)
	decision, err = EvaluateIdentityRetention(policy, candidate, at)
	if err != nil || !decision.Eligible || decision.Reason != IdentityRetentionReasonEligible {
		t.Fatalf("exact cutoff should be eligible: decision=%#v err=%v", decision, err)
	}

	after := at.Add(time.Nanosecond)
	decision, err = EvaluateIdentityRetention(policy, candidate, after)
	if err != nil || !decision.Eligible {
		t.Fatalf("after cutoff should remain eligible: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateIdentityRetentionIsProspectiveAndRequiresTerminalState(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	policy := identityRetentionTestPolicy(now, IdentityRetentionRule{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 1})
	oldTerminal := policy.EffectiveAt.Add(-time.Second)
	candidate := IdentityRetentionCandidate{RecordClass: IdentityRetentionOTPChallenge, TerminalState: IdentityRetentionStateConsumed, TerminalAt: &oldTerminal}
	decision, err := EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonRecordPredatesPolicy {
		t.Fatalf("policy must not retroactively classify old records: decision=%#v err=%v", decision, err)
	}

	candidate.TerminalAt = &now
	candidate.TerminalState = "active"
	decision, err = EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonTerminalStateRequired {
		t.Fatalf("non-terminal record must be preserved: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateIdentityRetentionRequiresClosedSessionReplayWindowAndNoReferences(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	policy := identityRetentionTestPolicy(now, IdentityRetentionRule{RecordClass: IdentityRetentionAuthSession, RetentionSeconds: 1})
	terminalAt := policy.EffectiveAt
	replayUntil := now.Add(-time.Second)
	candidate := IdentityRetentionCandidate{RecordClass: IdentityRetentionAuthSession, TerminalState: IdentityRetentionStateRevoked, TerminalAt: &terminalAt, ReplayWindowUntil: &replayUntil}

	decision, err := EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || !decision.Eligible {
		t.Fatalf("fully terminal session should be eligible: decision=%#v err=%v", decision, err)
	}
	candidate.ReplayWindowUntil = nil
	decision, err = EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonReplayWindowUnknown {
		t.Fatalf("unknown replay window must preserve session: decision=%#v err=%v", decision, err)
	}
	candidate.ReplayWindowUntil = &replayUntil
	candidate.HasActiveSessionReference = true
	decision, err = EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonActiveSessionReference {
		t.Fatalf("active session reference must preserve session: decision=%#v err=%v", decision, err)
	}
	candidate.HasActiveSessionReference = false
	candidate.HasProtectedReference = true
	decision, err = EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonProtectedReference {
		t.Fatalf("protected reference must preserve session: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateIdentityRetentionFailsClosedWithoutClassPolicy(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	policy := identityRetentionTestPolicy(now, IdentityRetentionRule{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 3600})
	terminalAt := now.Add(-24 * time.Hour)
	candidate := IdentityRetentionCandidate{RecordClass: IdentityRetentionAuthSession, TerminalState: IdentityRetentionStateRevoked, TerminalAt: &terminalAt}
	decision, err := EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonPolicyMissing {
		t.Fatalf("missing class policy must fail closed: decision=%#v err=%v", decision, err)
	}
}

func TestEvaluateIdentityRetentionPreservesOTPReferenceEvidence(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	policy := identityRetentionTestPolicy(now, IdentityRetentionRule{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 1})
	terminalAt := now.Add(-time.Hour)
	candidate := IdentityRetentionCandidate{
		RecordClass: IdentityRetentionOTPChallenge,
		TerminalState: IdentityRetentionStateInvalidated,
		TerminalAt: &terminalAt,
		HasProtectedReference: true,
	}
	decision, err := EvaluateIdentityRetention(policy, candidate, now)
	if err != nil || decision.Eligible || decision.Reason != IdentityRetentionReasonProtectedReference {
		t.Fatalf("protected OTP evidence must be preserved: decision=%#v err=%v", decision, err)
	}
}
