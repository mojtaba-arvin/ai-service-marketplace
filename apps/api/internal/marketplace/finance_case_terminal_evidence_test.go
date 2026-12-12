package marketplace

import (
	"errors"
	"testing"
	"time"
)

func terminalEvidenceFixture() (FinanceCase, FinanceCaseTerminalEvidence, FinanceCaseTerminalJournalEvidence) {
	caseJournal := "chargeback-journal-1"
	c := FinanceCase{
		ID: "case-1", TenantID: "tenant-1", CaseType: FinanceCaseChargeback,
		SourceAttributionID: "attribution-1", SourceJournalID: "capture-journal-1",
		ProviderCode: "provider_a", ProviderIdempotencyKey: "chargeback-key-1",
		AmountMinor: 12500, Currency: "OMR", Status: FinanceCaseReconciled,
		ProviderOutcome: "confirmed", ReconciledJournalID: &caseJournal,
	}
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	e := FinanceCaseTerminalEvidence{
		ProviderCode: "provider_a", ProviderEventID: "event-1",
		ProviderIdempotencyKey: "chargeback-key-1", ProviderReference: "dispute-1",
		Outcome: FinanceCaseTerminalWithdrawn, AmountMinor: 12500, Currency: "OMR",
		ObservedAt: now.Add(-time.Minute), VerifiedAt: now,
		Source: FinanceCaseTerminalEvidenceWebhook, CredentialVersion: "key-v2",
		EvidenceDigest: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		verified: true,
	}
	j := FinanceCaseTerminalJournalEvidence{
		TenantID: "tenant-1", CaseID: "case-1", SourceAttributionID: "attribution-1",
		SourceJournalID: "capture-journal-1", OriginalCaseJournalID: caseJournal, SettlementMappingID: "mapping-1",
		JournalID: "terminal-reversal-journal-1", Outcome: FinanceCaseTerminalWithdrawn,
		AmountMinor: 12500, Currency: "OMR", Reconciled: true, ReconciledAt: now.Add(time.Second),
	}
	return c, e, j
}

func TestFinanceCaseTerminalEvidenceAcceptsWithdrawnAndWonOnlyWithReconciledLinkedJournal(t *testing.T) {
	for _, outcome := range []string{FinanceCaseTerminalWithdrawn, FinanceCaseTerminalWon} {
		t.Run(outcome, func(t *testing.T) {
			c, e, j := terminalEvidenceFixture()
			e.Outcome, j.Outcome = outcome, outcome
			if err := validateFinanceCaseTerminalEvidence(c, e, j); err != nil {
				t.Fatalf("valid terminal evidence rejected: %v", err)
			}
		})
	}
}

func TestFinanceCaseTerminalEvidenceFailsClosed(t *testing.T) {
	tests := []struct {
		name string
		mutate func(*FinanceCase, *FinanceCaseTerminalEvidence, *FinanceCaseTerminalJournalEvidence)
	}{
		{name: "unauthenticated", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.verified = false }},
		{name: "generic failure is not terminal", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.Outcome = "failed" }},
		{name: "unknown is not terminal", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.Outcome = "unknown" }},
		{name: "wrong case type", mutate: func(c *FinanceCase, _ *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { c.CaseType = FinanceCaseRefund }},
		{name: "case not reconciled", mutate: func(c *FinanceCase, _ *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { c.Status = FinanceCaseProviderConfirmed }},
		{name: "case generic outcome not confirmed", mutate: func(c *FinanceCase, _ *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { c.ProviderOutcome = "failed" }},
		{name: "wrong provider", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ProviderCode = "provider_b" }},
		{name: "wrong idempotency key", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ProviderIdempotencyKey = "other" }},
		{name: "missing event ID", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ProviderEventID = "" }},
		{name: "missing provider reference", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ProviderReference = "" }},
		{name: "invalid digest", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.EvidenceDigest = "not-a-digest" }},
		{name: "missing credential version", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.CredentialVersion = "" }},
		{name: "unsupported evidence source", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.Source = "generic_callback" }},
		{name: "noncanonical provider code", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ProviderCode = "PROVIDER_A" }},
		{name: "noncanonical event ID", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ProviderEventID = " event-1 " }},
		{name: "noncanonical currency", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.Currency = "omr" }},
		{name: "missing verification time", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.VerifiedAt = time.Time{} }},
		{name: "observed after verification", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.ObservedAt = e.VerifiedAt.Add(time.Second) }},
		{name: "wrong provider amount", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.AmountMinor-- }},
		{name: "wrong provider currency", mutate: func(_ *FinanceCase, e *FinanceCaseTerminalEvidence, _ *FinanceCaseTerminalJournalEvidence) { e.Currency = "USD" }},
		{name: "missing journal", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.Reconciled = false }},
		{name: "missing settlement mapping", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.SettlementMappingID = "" }},
		{name: "cross tenant journal", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.TenantID = "tenant-2" }},
		{name: "wrong case journal link", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.OriginalCaseJournalID = "other-journal" }},
		{name: "wrong source attribution", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.SourceAttributionID = "other-attribution" }},
		{name: "wrong original source journal", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.SourceJournalID = "other-source" }},
		{name: "wrong reversal amount", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.AmountMinor-- }},
		{name: "wrong outcome journal", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.Outcome = FinanceCaseTerminalWon }},
		{name: "missing reconciliation time", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.ReconciledAt = time.Time{} }},
		{name: "reuse original source journal", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.JournalID = j.SourceJournalID }},
		{name: "reuse chargeback journal", mutate: func(c *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.JournalID = *c.ReconciledJournalID }},
		{name: "blank reversal journal ID", mutate: func(_ *FinanceCase, _ *FinanceCaseTerminalEvidence, j *FinanceCaseTerminalJournalEvidence) { j.JournalID = " " }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, e, j := terminalEvidenceFixture()
			tt.mutate(&c, &e, &j)
			if err := validateFinanceCaseTerminalEvidence(c, e, j); !errors.Is(err, ErrFinanceCaseTerminalEvidenceInvalid) {
				t.Fatalf("invalid terminal evidence accepted: %v", err)
			}
		})
	}
}

func TestFinanceCaseTerminalEvidenceReplayRequiresSameProviderEventAndDigest(t *testing.T) {
	_, existing, _ := terminalEvidenceFixture()
	incoming := existing
	if err := compareFinanceCaseTerminalEvidenceReplay(existing, incoming); err != nil {
		t.Fatalf("identical replay rejected: %v", err)
	}
	incoming.EvidenceDigest = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	if err := compareFinanceCaseTerminalEvidenceReplay(existing, incoming); !errors.Is(err, ErrFinanceCaseWebhookConflict) {
		t.Fatalf("same event ID with different payload digest was accepted: %v", err)
	}
	incoming = existing
	incoming.ProviderEventID = "other-event"
	if err := compareFinanceCaseTerminalEvidenceReplay(existing, incoming); !errors.Is(err, ErrFinanceCaseConflict) {
		t.Fatalf("different provider event was accepted as replay: %v", err)
	}
}
