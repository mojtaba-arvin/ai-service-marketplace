package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeFinanceCaseTerminalEvidenceVerifier struct {
	evidence FinanceCaseTerminalEvidence
	signature string
}

func (f fakeFinanceCaseTerminalEvidenceVerifier) VerifyFinanceCaseTerminalEvidence(_ context.Context, _ []byte, signature string) (FinanceCaseTerminalEvidence, error) {
	if signature != f.signature { return FinanceCaseTerminalEvidence{}, ErrFinanceCaseTerminalEvidenceInvalid }
	return f.evidence, nil
}

type fakeFinanceCaseTerminalEvidenceQuery struct {
	evidence FinanceCaseTerminalEvidence
	providerCode, providerReference, idempotencyKey, currency string
	amount int64
	calls int
}

func (f *fakeFinanceCaseTerminalEvidenceQuery) QueryFinanceCaseTerminalEvidence(_ context.Context, providerCode, providerReference, idempotencyKey string, amount int64, currency string) (FinanceCaseTerminalEvidence, error) {
	f.calls++
	if providerCode != f.providerCode || providerReference != f.providerReference ||
		idempotencyKey != f.idempotencyKey || amount != f.amount || currency != f.currency {
		return FinanceCaseTerminalEvidence{}, ErrFinanceCaseTerminalEvidenceInvalid
	}
	return f.evidence, nil
}

func applyFinanceTerminalMigrations(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	for _, name := range []string{
		"045_finance_case_workflows.sql",
		"056_finance_case_settlement_mappings.sql",
		"058_chargeback_terminal_reversal_mapping.sql",
		"061_finance_case_terminal_evidence.sql",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil { t.Fatalf("read %s: %v", name, err) }
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

func TestFinanceCaseTerminalEvidenceReleasesExposureOnlyAfterAuthenticatedReconciledReversalPostgres(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	applyFinanceTerminalMigrations(t, ctx, pool)
	store := &Store{DB: pool}
	tenant := "terminal-evidence-" + newTestID(t)
	requester := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceCaseManage)
	approver := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceCaseManage, ActionFinanceCaseSettlementMappingsManage)
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)

	createConfirmedChargeback := func(suffix string, amount int64) (FinanceCase, string, string, FinanceCaseSettlementMapping, FinanceCaseSettlementMapping) {
		t.Helper()
		orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
		op, sourceJournalID := createSucceededOrderCapture(t, ctx, pool, store, customer, orderID,
			"capture-"+suffix, "terminal-"+suffix, 1000, "OMR")
		if _, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID); err != nil { t.Fatal(err) }
		chargebackAccount, err := store.CreateLedgerAccount(ctx, "terminal_chargeback_"+suffix, "OMR", "debit")
		if err != nil { t.Fatal(err) }
		cashAccount, err := store.CreateLedgerAccount(ctx, "terminal_cash_"+suffix, "OMR", "debit")
		if err != nil { t.Fatal(err) }
		originalMapping, err := store.CreateFinanceCaseSettlementMapping(ctx, approver, FinanceCaseSettlementMappingInput{
			MarketID: "OM", Currency: "OMR", CaseType: FinanceCaseChargeback,
			DebitAccountID: chargebackAccount.ID, CreditAccountID: cashAccount.ID,
			DebitAccountRole: FinanceSettlementRoleChargebackExpense,
			CreditAccountRole: FinanceSettlementRoleCashClearing,
		}, "approved chargeback mapping "+suffix)
		if err != nil { t.Fatalf("create original chargeback mapping: %v", err) }
		reversalMapping, err := store.CreateFinanceCaseSettlementMapping(ctx, approver, FinanceCaseSettlementMappingInput{
			MarketID: "OM", Currency: "OMR", CaseType: FinanceCaseChargebackTerminalReversal,
			DebitAccountID: cashAccount.ID, CreditAccountID: chargebackAccount.ID,
			DebitAccountRole: FinanceSettlementRoleCashClearing,
			CreditAccountRole: FinanceSettlementRoleChargebackExpense,
			ReversesMappingID: originalMapping.ID,
		}, "exact inverse chargeback terminal mapping "+suffix)
		if err != nil { t.Fatalf("create terminal reversal mapping: %v", err) }
		input := FinanceCaseInput{CaseType: FinanceCaseChargeback, OrderID: orderID,
			SourcePaymentOperationID: op.ID, SourceJournalID: sourceJournalID, ProviderCode: "fake",
			ProviderIdempotencyKey: "chargeback-"+suffix, AmountMinor: amount, Currency: "OMR",
			Reason: "provider chargeback"}
		charge, created, err := store.CreateFinanceCase(ctx, requester, input)
		if err != nil || !created { t.Fatalf("create chargeback: %+v created=%v err=%v", charge, created, err) }
		charge, err = store.AcceptFinanceCase(ctx, approver, charge.ID, "acknowledge chargeback")
		if err != nil { t.Fatal(err) }
		fake := NewFakePaymentProvider(FakeProviderSuccess, []byte("offline-terminal-webhook-secret-at-least-32-bytes"))
		verifier := PaymentProviderFinanceCaseWebhookVerifier{Provider: fake, ProviderCode: "fake"}
		providerReference := "provider-chargeback-"+suffix
		event := PaymentWebhook{EventID: "chargeback-open-"+suffix, OperationKey: input.ProviderIdempotencyKey,
			Status: "succeeded", ExternalReference: providerReference, AmountMinor: amount, Currency: "OMR"}
		payload, signature := signedFinanceCaseWebhook(t, fake, event)
		charge, _, err = store.ApplyFinanceCaseWebhook(ctx, verifier, payload, signature)
		if err != nil || charge.Status != FinanceCaseProviderConfirmed { t.Fatalf("confirm chargeback: %+v %v", charge, err) }
		originalJournal, err := store.PostJournal(ctx, "terminal-original-"+suffix, "OMR", "chargeback settlement", []JournalLine{
			{AccountCode: chargebackAccount.Code, Side: "debit", AmountMinor: amount, Currency: "OMR"},
			{AccountCode: cashAccount.Code, Side: "credit", AmountMinor: amount, Currency: "OMR"},
		})
		if err != nil { t.Fatal(err) }
		charge, err = store.ReconcileFinanceCase(ctx, approver, charge.ID, originalJournal.ID, "reconcile original chargeback")
		if err != nil || charge.Status != FinanceCaseReconciled { t.Fatalf("reconcile original chargeback: %+v %v", charge, err) }
		return charge, providerReference, originalJournal.ID, originalMapping, reversalMapping
	}

	charge, providerReference, originalJournalID, _, reversalMapping := createConfirmedChargeback("withdrawn", 700)
	reversal, err := store.ReverseJournal(ctx, "terminal-reversal-withdrawn", originalJournalID, "provider withdrew chargeback")
	if err != nil { t.Fatal(err) }
	payload := []byte(`{"event":"chargeback-withdrawn","case":"terminal-evidence"}`)
	digest := sha256.Sum256(payload)
	now := time.Now().UTC()
	evidence := FinanceCaseTerminalEvidence{
		ProviderCode: "fake", ProviderEventID: "terminal-withdrawn-"+charge.ID,
		ProviderIdempotencyKey: charge.ProviderIdempotencyKey, ProviderReference: providerReference,
		Outcome: FinanceCaseTerminalWithdrawn, AmountMinor: charge.AmountMinor, Currency: charge.Currency,
		ObservedAt: now.Add(-time.Minute), VerifiedAt: now, CredentialVersion: "offline-key-v1",
		EvidenceDigest: hex.EncodeToString(digest[:]),
	}
	verifier := fakeFinanceCaseTerminalEvidenceVerifier{evidence: evidence, signature: "verified"}
	first, duplicate, err := store.ApplyFinanceCaseTerminalEvidence(ctx, verifier, tenant, charge.ID, payload, "verified", reversal.ID)
	if err != nil || duplicate || first.ID != charge.ID || first.Status != FinanceCaseReconciled {
		t.Fatalf("apply authenticated terminal evidence: %+v duplicate=%v err=%v", first, duplicate, err)
	}
	replay, duplicate, err := store.ApplyFinanceCaseTerminalEvidence(ctx, verifier, tenant, charge.ID, payload, "verified", reversal.ID)
	if err != nil || !duplicate || replay.ID != charge.ID {
		t.Fatalf("identical terminal event must be idempotent: %+v duplicate=%v err=%v", replay, duplicate, err)
	}
	changedPayload := []byte(`{"event":"chargeback-withdrawn","case":"tampered"}`)
	changedDigest := sha256.Sum256(changedPayload)
	changedEvidence := evidence
	changedEvidence.EvidenceDigest = hex.EncodeToString(changedDigest[:])
	changedVerifier := fakeFinanceCaseTerminalEvidenceVerifier{evidence: changedEvidence, signature: "verified"}
	if _, _, err = store.ApplyFinanceCaseTerminalEvidence(ctx, changedVerifier, tenant, charge.ID, changedPayload, "verified", reversal.ID); !errors.Is(err, ErrFinanceCaseWebhookConflict) {
		t.Fatalf("same provider event with changed evidence digest must conflict: %v", err)
	}

	var evidenceRows, terminalEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_case_terminal_evidence WHERE case_id=$1", charge.ID).Scan(&evidenceRows); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_case_events WHERE case_id=$1 AND event_type='chargeback_terminal_withdrawn'", charge.ID).Scan(&terminalEvents); err != nil { t.Fatal(err) }
	if evidenceRows != 1 || terminalEvents != 1 { t.Fatalf("terminal evidence/event must be recorded once: evidence=%d events=%d", evidenceRows, terminalEvents) }
	var linkedTerminalMapping string
	if err = pool.QueryRow(ctx, "SELECT settlement_mapping_id FROM finance_case_terminal_evidence WHERE case_id=$1", charge.ID).Scan(&linkedTerminalMapping); err != nil { t.Fatal(err) }
	if linkedTerminalMapping != reversalMapping.ID { t.Fatalf("terminal evidence used mapping %q, want exact inverse %q", linkedTerminalMapping, reversalMapping.ID) }
	if _, err = pool.Exec(ctx, "UPDATE finance_case_terminal_evidence SET provider_reference='tampered' WHERE case_id=$1", charge.ID); err == nil { t.Fatal("terminal evidence must be append-only") }
	if _, err = pool.Exec(ctx, "DELETE FROM finance_case_terminal_evidence WHERE case_id=$1", charge.ID); err == nil { t.Fatal("terminal evidence must not be deleted") }
	if _, err = pool.Exec(ctx, "TRUNCATE finance_case_terminal_evidence"); err == nil { t.Fatal("terminal evidence must not be truncated") }

	// A terminal outcome plus its exact mapping-backed reversal releases the
	// original chargeback reservation once; it does not create or move money.
	newChargeback := FinanceCaseInput{CaseType: FinanceCaseChargeback, OrderID: charge.OrderID,
		SourcePaymentOperationID: charge.SourcePaymentOperationID, SourceJournalID: charge.SourceJournalID,
		ProviderCode: "fake", ProviderIdempotencyKey: "after-terminal-"+charge.ID,
		AmountMinor: 1000, Currency: "OMR", Reason: "new chargeback after verified terminal outcome"}
	if _, created, err := store.CreateFinanceCase(ctx, requester, newChargeback); err != nil || !created {
		t.Fatalf("verified terminal outcome should release exactly the prior reservation: created=%v err=%v", created, err)
	}

	// An ordinary provider failure is not terminal evidence and keeps the full
	// reservation. It cannot be used to call the terminal evidence path.
	failedOrder := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	failedOperation, failedSourceJournal := createSucceededOrderCapture(t, ctx, pool, store, customer, failedOrder,
		"capture-failed-"+failedOrder, "terminal-failed-"+failedOrder, 1000, "OMR")
	if _, err = store.AttributeSuccessfulOrderCapture(ctx, failedOperation.ID); err != nil { t.Fatal(err) }
	failedInput := FinanceCaseInput{CaseType: FinanceCaseChargeback, OrderID: failedOrder,
		SourcePaymentOperationID: failedOperation.ID, SourceJournalID: failedSourceJournal, ProviderCode: "fake",
		ProviderIdempotencyKey: "chargeback-failed-"+failedOrder, AmountMinor: 700, Currency: "OMR",
		Reason: "failed provider chargeback"}
	failed, _, err := store.CreateFinanceCase(ctx, requester, failedInput)
	if err != nil { t.Fatal(err) }
	failed, err = store.AcceptFinanceCase(ctx, approver, failed.ID, "acknowledge failed chargeback test")
	if err != nil { t.Fatal(err) }
	failedProvider := NewFakePaymentProvider(FakeProviderSuccess, []byte("offline-terminal-webhook-secret-at-least-32-bytes"))
	failedVerifier := PaymentProviderFinanceCaseWebhookVerifier{Provider: failedProvider, ProviderCode: "fake"}
	failedEvent := PaymentWebhook{EventID: "failed-chargeback-"+failedOrder, OperationKey: failedInput.ProviderIdempotencyKey,
		Status: "failed", FailureCode: "provider_declined", AmountMinor: 700, Currency: "OMR"}
	failedPayload, failedSignature := signedFinanceCaseWebhook(t, failedProvider, failedEvent)
	failed, _, err = store.ApplyFinanceCaseWebhook(ctx, failedVerifier, failedPayload, failedSignature)
	if err != nil || failed.Status != FinanceCaseFailed { t.Fatalf("record ordinary provider failure: %+v %v", failed, err) }
	failedEvidence := evidence
	failedEvidence.ProviderEventID = "terminal-failed-" + failed.ID
	failedEvidence.ProviderIdempotencyKey = failed.ProviderIdempotencyKey
	failedEvidence.ProviderReference = "provider-chargeback-failed"
	failedEvidence.EvidenceDigest = hex.EncodeToString(digest[:])
	if _, _, err = store.ApplyFinanceCaseTerminalEvidence(ctx, fakeFinanceCaseTerminalEvidenceVerifier{evidence: failedEvidence, signature: "verified"}, tenant, failed.ID, payload, "verified", reversal.ID); !errors.Is(err, ErrFinanceCaseTerminalEvidenceInvalid) {
		t.Fatalf("generic failed case must never release exposure: %v", err)
	}
	tooMuch := FinanceCaseInput{CaseType: FinanceCaseRefund, OrderID: failed.OrderID,
		SourcePaymentOperationID: failed.SourcePaymentOperationID, SourceJournalID: failed.SourceJournalID,
		ProviderCode: "fake", ProviderIdempotencyKey: "over-after-failure-" + failed.ID,
		AmountMinor: 400, Currency: "OMR", Reason: "failed chargeback remains reserved"}
	if _, _, err = store.CreateFinanceCase(ctx, requester, tooMuch); !errors.Is(err, ErrFinanceCaseExposureExceeded) {
		t.Fatalf("generic failed chargeback must remain reserved: %v", err)
	}

	// The read-only query path is idempotent and uses the exact provider
	// reference and case idempotency key; it does not submit a provider request.
	query := &fakeFinanceCaseTerminalEvidenceQuery{
		evidence: evidence, providerCode: "fake", providerReference: providerReference,
		idempotencyKey: charge.ProviderIdempotencyKey, amount: charge.AmountMinor, currency: charge.Currency,
	}
	queried, duplicate, err := store.QueryFinanceCaseTerminalEvidence(ctx, query, tenant, charge.ID, reversal.ID)
	if err != nil || !duplicate || queried.ID != charge.ID || query.calls != 1 {
		t.Fatalf("read-only provider query replay: %+v duplicate=%v calls=%d err=%v", queried, duplicate, query.calls, err)
	}
	if _, _, err = store.QueryFinanceCaseTerminalEvidence(ctx, query, "other-tenant", charge.ID, reversal.ID); !errors.Is(err, ErrFinanceCaseNotFound) {
		t.Fatalf("cross-tenant terminal query must be hidden: %v", err)
	}
}
