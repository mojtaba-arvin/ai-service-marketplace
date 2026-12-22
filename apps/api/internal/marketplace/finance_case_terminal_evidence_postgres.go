package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ApplyFinanceCaseTerminalEvidence accepts only a verifier-authenticated raw
// webhook. The payload digest is recomputed here so the persisted digest cannot
// be supplied independently of the bytes that were authenticated.
func (s *Store) ApplyFinanceCaseTerminalEvidence(
	ctx context.Context,
	verifier FinanceCaseTerminalEvidenceVerifier,
	tenantID, caseID string,
	payload []byte,
	signature, reversalJournalID string,
) (FinanceCase, bool, error) {
	if verifier == nil || len(payload) == 0 || len(payload) > 1<<20 || len(signature) > 4096 || strings.TrimSpace(signature) == "" {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	evidence, err := verifier.VerifyFinanceCaseTerminalEvidence(ctx, payload, signature)
	if err != nil {
		return FinanceCase{}, false, err
	}
	digest := sha256.Sum256(payload)
	if evidence.EvidenceDigest != hex.EncodeToString(digest[:]) {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	evidence.Source = FinanceCaseTerminalEvidenceWebhook
	evidence = newVerifiedFinanceCaseTerminalEvidence(evidence)
	return s.recordFinanceCaseTerminalEvidence(ctx, tenantID, caseID, evidence, reversalJournalID)
}

// QueryFinanceCaseTerminalEvidence is the read-only recovery path for a timed-out
// webhook. The injected adapter must query the exact original provider reference
// and idempotency key; this method never submits or retries a payment operation.
func (s *Store) QueryFinanceCaseTerminalEvidence(
	ctx context.Context,
	query FinanceCaseTerminalEvidenceQuery,
	tenantID, caseID, reversalJournalID string,
) (FinanceCase, bool, error) {
	tenantID, caseID = strings.TrimSpace(tenantID), strings.TrimSpace(caseID)
	if query == nil || tenantID == "" || caseID == "" {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	c, err := scanFinanceCase(s.DB.QueryRow(ctx, `SELECT `+financeCaseColumns+`
		FROM finance_cases WHERE id=$1 AND tenant_id=$2`, caseID, tenantID))
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrFinanceCaseNotFound) {
		return FinanceCase{}, false, ErrFinanceCaseNotFound
	}
	if err != nil {
		return FinanceCase{}, false, err
	}
	if c.CaseType != FinanceCaseChargeback || c.Status != FinanceCaseReconciled ||
		c.ProviderOutcome != "confirmed" || c.ReconciledJournalID == nil {
		return FinanceCase{}, false, ErrFinanceCaseConflict
	}
	var providerReference string
	err = s.DB.QueryRow(ctx, `SELECT COALESCE(details->>'provider_reference','')
		FROM finance_case_events
		WHERE case_id=$1 AND tenant_id=$2 AND event_type='provider_confirmed'
		ORDER BY created_at DESC,id DESC LIMIT 1`, c.ID, c.TenantID).Scan(&providerReference)
	if err != nil || providerReference == "" {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, err }
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	evidence, err := query.QueryFinanceCaseTerminalEvidence(
		ctx, c.ProviderCode, providerReference, c.ProviderIdempotencyKey, c.AmountMinor, c.Currency,
	)
	if err != nil {
		return FinanceCase{}, false, err
	}
	evidence.Source = FinanceCaseTerminalEvidenceReadOnly
	evidence = newVerifiedFinanceCaseTerminalEvidence(evidence)
	return s.recordFinanceCaseTerminalEvidence(ctx, tenantID, caseID, evidence, reversalJournalID)
}

func (s *Store) recordFinanceCaseTerminalEvidence(
	ctx context.Context,
	tenantID, caseID string,
	evidence FinanceCaseTerminalEvidence,
	reversalJournalID string,
) (FinanceCase, bool, error) {
	tenantID, caseID = strings.TrimSpace(tenantID), strings.TrimSpace(caseID)
	reversalJournalID = strings.TrimSpace(reversalJournalID)
	if tenantID == "" || caseID == "" || reversalJournalID == "" || !evidence.verified {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}

	// Read the immutable attribution key first, then acquire locks in the same
	// attribution-before-case order as CreateFinanceCase. This serializes
	// exposure release against new reservations without introducing a lock cycle.
	var attributionID string
	err := s.DB.QueryRow(ctx, `SELECT source_attribution_id FROM finance_cases
		WHERE id=$1 AND tenant_id=$2`, caseID, tenantID).Scan(&attributionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return FinanceCase{}, false, ErrFinanceCaseNotFound
	}
	if err != nil { return FinanceCase{}, false, err }

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return FinanceCase{}, false, err }
	defer tx.Rollback(ctx)

	var attrTenant, attrOrder, attrOperation, attrJournal, attrMarket, attrCurrency string
	var attrAmount int64
	err = tx.QueryRow(ctx, `SELECT tenant_id,order_id,operation_id,journal_id,market_code,amount_minor,currency
		FROM payment_order_attributions WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,
		attributionID, tenantID).Scan(
		&attrTenant, &attrOrder, &attrOperation, &attrJournal, &attrMarket, &attrAmount, &attrCurrency,
	)
	if errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid }
	if err != nil { return FinanceCase{}, false, err }

	c, err := scanFinanceCase(tx.QueryRow(ctx, `SELECT `+financeCaseColumns+`
		FROM finance_cases WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, caseID, tenantID))
	if errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, ErrFinanceCaseNotFound }
	if err != nil { return FinanceCase{}, false, err }
	if c.CaseType != FinanceCaseChargeback || c.Status != FinanceCaseReconciled ||
		c.ProviderOutcome != "confirmed" || c.ReconciledJournalID == nil ||
		strings.TrimSpace(*c.ReconciledJournalID) == "" ||
		c.SourceAttributionID != attributionID || c.TenantID != attrTenant ||
		c.OrderID != attrOrder || c.SourcePaymentOperationID != attrOperation ||
		c.SourceJournalID != attrJournal || c.Currency != attrCurrency ||
		c.AmountMinor > attrAmount {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	var orderMarket string
	err = tx.QueryRow(ctx, "SELECT country_code FROM orders WHERE id=$1 AND tenant_id=$2 FOR SHARE", c.OrderID, c.TenantID).Scan(&orderMarket)
	if err != nil { return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid }
	if orderMarket != attrMarket { return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid }

	var originalProviderReference string
	err = tx.QueryRow(ctx, `SELECT COALESCE(details->>'provider_reference','')
		FROM finance_case_events
		WHERE case_id=$1 AND tenant_id=$2 AND event_type='provider_confirmed'
		ORDER BY created_at DESC,id DESC LIMIT 1`, c.ID, c.TenantID).Scan(&originalProviderReference)
	if err != nil || originalProviderReference == "" {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, err }
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	if evidence.ProviderReference != originalProviderReference ||
		evidence.ProviderCode != c.ProviderCode ||
		evidence.ProviderIdempotencyKey != c.ProviderIdempotencyKey {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}

	// Event IDs are unique across ordinary case webhooks and terminal evidence.
	var priorReceipt int
	err = tx.QueryRow(ctx, `SELECT 1 FROM finance_case_webhook_receipts
		WHERE provider_code=$1 AND event_id=$2`, evidence.ProviderCode, evidence.ProviderEventID).Scan(&priorReceipt)
	if err == nil { return FinanceCase{}, false, ErrFinanceCaseConflict }
	if err != nil && !errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, err }

	var priorCase, priorTenant, priorJournal, priorOutcome, priorReference, priorKey, priorCurrency string
	var priorDigest []byte
	var priorAmount int64
	err = tx.QueryRow(ctx, `SELECT case_id,tenant_id,reversal_journal_id,terminal_outcome,evidence_digest,
		provider_reference,provider_idempotency_key,amount_minor,currency
		FROM finance_case_terminal_evidence
		WHERE provider_code=$1 AND provider_event_id=$2 FOR UPDATE`,
		evidence.ProviderCode, evidence.ProviderEventID).Scan(
		&priorCase, &priorTenant, &priorJournal, &priorOutcome, &priorDigest,
		&priorReference, &priorKey, &priorAmount, &priorCurrency,
	)
	if err == nil {
		digest, _ := hex.DecodeString(evidence.EvidenceDigest)
		if priorCase == c.ID && priorTenant == c.TenantID && priorJournal == reversalJournalID &&
			priorOutcome == evidence.Outcome && priorReference == evidence.ProviderReference &&
			priorKey == evidence.ProviderIdempotencyKey && priorAmount == evidence.AmountMinor &&
			priorCurrency == evidence.Currency && string(priorDigest) == string(digest) {
			if commitErr := tx.Commit(ctx); commitErr != nil { return FinanceCase{}, false, commitErr }
			return c, true, nil
		}
		return FinanceCase{}, false, ErrFinanceCaseWebhookConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, err }

	var existingEvidenceID string
	err = tx.QueryRow(ctx, `SELECT id FROM finance_case_terminal_evidence
		WHERE case_id=$1 AND tenant_id=$2 FOR UPDATE`, c.ID, c.TenantID).Scan(&existingEvidenceID)
	if err == nil { return FinanceCase{}, false, ErrFinanceCaseConflict }
	if err != nil && !errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, err }

	var originalMappingID string
	err = tx.QueryRow(ctx, `SELECT settlement_mapping_id FROM finance_case_ledger_links
		WHERE case_id=$1 AND tenant_id=$2 AND journal_id=$3`,
		c.ID, c.TenantID, *c.ReconciledJournalID).Scan(&originalMappingID)
	if err != nil || strings.TrimSpace(originalMappingID) == "" {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { return FinanceCase{}, false, err }
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}

	mapping, err := ResolveFinanceCaseSettlementMappingTx(
		ctx, tx, c.TenantID, orderMarket, c.Currency, FinanceCaseChargebackTerminalReversal, originalMappingID,
	)
	if err != nil { return FinanceCase{}, false, err }

	rows, err := tx.Query(ctx, `SELECT j.currency,j.reversal_of_id,e.account_code,e.side,e.amount_minor
		FROM ledger_journals j JOIN ledger_entries e ON e.journal_id=j.id
		WHERE j.id=$1 ORDER BY e.id FOR SHARE OF j,e`, reversalJournalID)
	if err != nil { return FinanceCase{}, false, err }
	type terminalJournalLine struct { accountCode, side string; amount int64 }
	lines := make([]terminalJournalLine, 0, 3)
	var journalCurrency string
	var reversalOf *string
	var debitTotal, creditTotal int64
	debitFound, creditFound := false, false
	for rows.Next() {
		var currency, accountCode, side string
		var amount int64
		var rowReversal *string
		if scanErr := rows.Scan(&currency, &rowReversal, &accountCode, &side, &amount); scanErr != nil {
			rows.Close(); return FinanceCase{}, false, scanErr
		}
		if len(lines) == 0 { journalCurrency, reversalOf = currency, rowReversal }
		lines = append(lines, terminalJournalLine{accountCode: accountCode, side: side, amount: amount})
		if side == "debit" { debitTotal += amount }
		if side == "credit" { creditTotal += amount }
	}
	if err = rows.Err(); err != nil { rows.Close(); return FinanceCase{}, false, err }
	rows.Close()
	if len(lines) != 2 || journalCurrency != c.Currency || reversalOf == nil ||
		*reversalOf != *c.ReconciledJournalID || debitTotal != c.AmountMinor || creditTotal != c.AmountMinor {
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	for _, line := range lines {
		if line.side == "debit" && line.accountCode == mapping.DebitAccountCode && line.amount == c.AmountMinor && !debitFound {
			debitFound = true; continue
		}
		if line.side == "credit" && line.accountCode == mapping.CreditAccountCode && line.amount == c.AmountMinor && !creditFound {
			creditFound = true; continue
		}
		return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid
	}
	if !debitFound || !creditFound { return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid }

	journalEvidence := FinanceCaseTerminalJournalEvidence{
		TenantID: c.TenantID, CaseID: c.ID, SourceAttributionID: c.SourceAttributionID,
		SourceJournalID: c.SourceJournalID, OriginalCaseJournalID: *c.ReconciledJournalID,
		SettlementMappingID: mapping.ID, JournalID: reversalJournalID,
		Outcome: evidence.Outcome, AmountMinor: c.AmountMinor, Currency: c.Currency,
		Reconciled: true, ReconciledAt: time.Now().UTC(),
	}
	if err = validateFinanceCaseTerminalEvidence(c, evidence, journalEvidence); err != nil {
		return FinanceCase{}, false, err
	}
	digest, err := hex.DecodeString(evidence.EvidenceDigest)
	if err != nil || len(digest) != 32 { return FinanceCase{}, false, ErrFinanceCaseTerminalEvidenceInvalid }
	id, err := newID()
	if err != nil { return FinanceCase{}, false, err }
	if _, err = tx.Exec(ctx, `INSERT INTO finance_case_terminal_evidence
		(id,case_id,tenant_id,provider_code,provider_event_id,provider_idempotency_key,provider_reference,
		 terminal_outcome,amount_minor,currency,observed_at,verified_at,evidence_source,credential_version,
		 evidence_digest,source_attribution_id,source_journal_id,original_case_journal_id,
		 reversal_journal_id,settlement_mapping_id,reconciled_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		id,c.ID,c.TenantID,evidence.ProviderCode,evidence.ProviderEventID,evidence.ProviderIdempotencyKey,
		evidence.ProviderReference,evidence.Outcome,evidence.AmountMinor,evidence.Currency,evidence.ObservedAt,
		evidence.VerifiedAt,evidence.Source,evidence.CredentialVersion,digest,c.SourceAttributionID,
		c.SourceJournalID,*c.ReconciledJournalID,reversalJournalID,mapping.ID,journalEvidence.ReconciledAt); err != nil {
		return FinanceCase{}, false, err
	}

	eventType := "chargeback_terminal_withdrawn"
	if evidence.Outcome == FinanceCaseTerminalWon { eventType = "chargeback_terminal_won" }
	details, _ := json.Marshal(map[string]string{
		"provider_event_id": evidence.ProviderEventID,
		"provider_reference": evidence.ProviderReference,
		"reversal_journal_id": reversalJournalID,
		"settlement_mapping_id": mapping.ID,
		"evidence_source": evidence.Source,
		"credential_version": evidence.CredentialVersion,
	})
	eventID, err := newID()
	if err != nil { return FinanceCase{}, false, err }
	if _, err = tx.Exec(ctx, `INSERT INTO finance_case_events
		(id,case_id,tenant_id,event_type,from_status,to_status,actor_identity_id,reason,details)
		VALUES($1,$2,$3,$4,'reconciled','reconciled',NULL,'authenticated provider terminal evidence',$5::jsonb)`,
		eventID,c.ID,c.TenantID,eventType,details); err != nil {
		return FinanceCase{}, false, err
	}
	if err = tx.Commit(ctx); err != nil { return FinanceCase{}, false, err }
	return c, false, nil
}
