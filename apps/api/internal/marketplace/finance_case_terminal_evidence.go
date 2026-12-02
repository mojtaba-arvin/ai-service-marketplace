package marketplace

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

var ErrFinanceCaseTerminalEvidenceInvalid = errors.New("invalid finance case terminal evidence")

const (
	FinanceCaseTerminalWithdrawn = "withdrawn"
	FinanceCaseTerminalWon       = "won"

	FinanceCaseTerminalEvidenceWebhook  = "authenticated_webhook"
	FinanceCaseTerminalEvidenceReadOnly = "authoritative_read_only_query"
)

// FinanceCaseTerminalEvidence is returned only by a verifier/query adapter
// after authenticating the provider's evidence. The unexported verified bit
// prevents callers outside this package from manufacturing trusted evidence.
type FinanceCaseTerminalEvidence struct {
	ProviderCode          string
	ProviderEventID       string
	ProviderIdempotencyKey string
	ProviderReference     string
	Outcome               string
	AmountMinor           int64
	Currency              string
	ObservedAt            time.Time
	VerifiedAt            time.Time
	Source                string
	CredentialVersion     string
	EvidenceDigest        string
	verified              bool
}

// FinanceCaseTerminalEvidenceVerifier authenticates the exact raw webhook
// payload. Implementations must reject unknown keys, invalid signatures,
// stale events and unsupported provider terminal states.
type FinanceCaseTerminalEvidenceVerifier interface {
	VerifyFinanceCaseTerminalEvidence(context.Context, []byte, string) (FinanceCaseTerminalEvidence, error)
}

// FinanceCaseTerminalEvidenceQuery is read-only. Implementations must query
// the existing provider reference/idempotency key and return only authoritative
// evidence; they must never submit or mutate a payment operation.
type FinanceCaseTerminalEvidenceQuery interface {
	QueryFinanceCaseTerminalEvidence(context.Context, string, string, string, int64, string) (FinanceCaseTerminalEvidence, error)
}

// FinanceCaseTerminalJournalEvidence represents a separately reconciled
// journal that reverses the already-reconciled chargeback case. It is not
// satisfied by the original capture journal or by the chargeback's own journal.
type FinanceCaseTerminalJournalEvidence struct {
	TenantID              string
	CaseID                string
	SourceAttributionID   string
	SourceJournalID       string
	OriginalCaseJournalID string
	JournalID             string
	Outcome               string
	AmountMinor           int64
	Currency              string
	Reconciled            bool
	ReconciledAt          time.Time
}

func validateFinanceCaseTerminalEvidence(
	c FinanceCase,
	e FinanceCaseTerminalEvidence,
	j FinanceCaseTerminalJournalEvidence,
) error {
	if !e.verified || c.ID == "" || c.TenantID == "" ||
		c.CaseType != FinanceCaseChargeback || c.Status != FinanceCaseReconciled ||
		c.ProviderOutcome != "confirmed" || c.ReconciledJournalID == nil ||
		strings.TrimSpace(*c.ReconciledJournalID) == "" ||
		c.SourceAttributionID == "" || c.SourceJournalID == "" ||
		c.AmountMinor <= 0 || ValidateAmount(c.AmountMinor, c.Currency) != nil {
		return ErrFinanceCaseTerminalEvidenceInvalid
	}

	e.ProviderCode = strings.ToLower(strings.TrimSpace(e.ProviderCode))
	e.ProviderEventID = strings.TrimSpace(e.ProviderEventID)
	e.ProviderIdempotencyKey = strings.TrimSpace(e.ProviderIdempotencyKey)
	e.ProviderReference = strings.TrimSpace(e.ProviderReference)
	e.Currency = strings.ToUpper(strings.TrimSpace(e.Currency))
	e.Source = strings.TrimSpace(e.Source)
	e.CredentialVersion = strings.TrimSpace(e.CredentialVersion)
	e.EvidenceDigest = strings.ToLower(strings.TrimSpace(e.EvidenceDigest))

	if !validPaymentProviderCode(e.ProviderCode) || e.ProviderCode != c.ProviderCode ||
		e.ProviderEventID == "" || len(e.ProviderEventID) > 200 ||
		e.ProviderIdempotencyKey == "" || e.ProviderIdempotencyKey != c.ProviderIdempotencyKey ||
		len(e.ProviderIdempotencyKey) > 200 ||
		e.ProviderReference == "" || len(e.ProviderReference) > 200 ||
		(e.Outcome != FinanceCaseTerminalWithdrawn && e.Outcome != FinanceCaseTerminalWon) ||
		e.AmountMinor != c.AmountMinor || e.Currency != c.Currency ||
		e.ObservedAt.IsZero() || e.VerifiedAt.IsZero() ||
		e.CredentialVersion == "" || len(e.CredentialVersion) > 120 ||
		(e.Source != FinanceCaseTerminalEvidenceWebhook && e.Source != FinanceCaseTerminalEvidenceReadOnly) {
		return ErrFinanceCaseTerminalEvidenceInvalid
	}
	digest, err := hex.DecodeString(e.EvidenceDigest)
	if err != nil || len(digest) != 32 {
		return ErrFinanceCaseTerminalEvidenceInvalid
	}

	if !j.Reconciled || j.TenantID != c.TenantID || j.CaseID != c.ID ||
		j.SourceAttributionID != c.SourceAttributionID || j.SourceJournalID != c.SourceJournalID ||
		j.OriginalCaseJournalID != *c.ReconciledJournalID ||
		j.JournalID == "" || j.JournalID == c.SourceJournalID ||
		j.JournalID == *c.ReconciledJournalID ||
		j.Outcome != e.Outcome || j.AmountMinor != c.AmountMinor ||
		j.Currency != c.Currency || j.ReconciledAt.IsZero() {
		return ErrFinanceCaseTerminalEvidenceInvalid
	}
	return nil
}

// compareFinanceCaseTerminalEvidenceReplay enforces event-ID idempotency.
// Reusing the same provider event ID with a different payload digest is a
// conflict; an identical verified payload is a safe replay.
func compareFinanceCaseTerminalEvidenceReplay(
	existing FinanceCaseTerminalEvidence,
	incoming FinanceCaseTerminalEvidence,
) error {
	if !existing.verified || !incoming.verified ||
		existing.ProviderCode != incoming.ProviderCode ||
		existing.ProviderEventID == "" || existing.ProviderEventID != incoming.ProviderEventID {
		return ErrFinanceCaseConflict
	}
	if existing.EvidenceDigest != incoming.EvidenceDigest {
		return ErrFinanceCaseWebhookConflict
	}
	return nil
}
