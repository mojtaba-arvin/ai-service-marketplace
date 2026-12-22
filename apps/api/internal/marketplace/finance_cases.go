package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrFinanceCaseNotFound = errors.New("finance case not found")
	ErrFinanceCaseInput = errors.New("invalid finance case input")
	ErrFinanceCaseConflict = errors.New("finance case idempotency or state conflict")
	ErrFinanceCaseWebhookConflict = errors.New("finance case webhook event ID reused with different payload")
	ErrFinanceCaseExposureExceeded = errors.New("finance case cumulative exposure exceeds captured amount")
)

const (
	FinanceCasePayout = "payout"
	FinanceCaseRefund = "refund"
	FinanceCaseChargeback = "chargeback"
	FinanceCasePayoutReversal = "payout_reversal"

	FinanceCaseRequested = "requested"
	FinanceCaseAccepted = "accepted"
	FinanceCaseProviderConfirmed = "provider_confirmed"
	FinanceCaseFailed = "failed"
	FinanceCaseReconciled = "reconciled"
)

type FinanceCase struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	CaseType string `json:"case_type"`
	OrderID string `json:"order_id"`
	SourcePaymentOperationID string `json:"source_payment_operation_id"`
	SourceAttributionID string `json:"source_attribution_id"`
	SourceJournalID string `json:"source_journal_id"`
	ProviderCode string `json:"provider_code"`
	ProviderIdempotencyKey string `json:"provider_idempotency_key"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	Status string `json:"status"`
	ProviderOutcome string `json:"provider_outcome"`
	RequestedByIdentityID string `json:"requested_by_identity_id"`
	AcceptedByIdentityID *string `json:"accepted_by_identity_id,omitempty"`
	AcceptanceReason string `json:"acceptance_reason,omitempty"`
	RequestReason string `json:"request_reason"`
	FailureCode string `json:"failure_code,omitempty"`
	ReversalOfCaseID *string `json:"reversal_of_case_id,omitempty"`
	ReconciledJournalID *string `json:"reconciled_journal_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type FinanceCaseInput struct {
	CaseType string
	OrderID string
	SourcePaymentOperationID string
	SourceJournalID string
	ProviderCode string
	ProviderIdempotencyKey string
	AmountMinor int64
	Currency string
	ReversalOfCaseID string
	Reason string
}

type FinanceCaseWebhook struct {
	EventID string `json:"event_id"`
	ProviderCode string `json:"provider_code"`
	ProviderIdempotencyKey string `json:"provider_idempotency_key"`
	Outcome string `json:"outcome"` // confirmed or failed; never infer from HTTP response status.
	ProviderReference string `json:"provider_reference,omitempty"`
	AmountMinor int64 `json:"amount_minor"`
	Currency string `json:"currency"`
	FailureCode string `json:"failure_code,omitempty"`
}

type FinanceCaseWebhookVerifier interface {
	VerifyFinanceCaseWebhook(context.Context, []byte, string) (FinanceCaseWebhook, error)
}

func scanFinanceCase(row pgx.Row) (FinanceCase, error) {
	var c FinanceCase
	err := row.Scan(&c.ID,&c.TenantID,&c.CaseType,&c.OrderID,&c.SourcePaymentOperationID,&c.SourceAttributionID,
		&c.SourceJournalID,&c.ProviderCode,&c.ProviderIdempotencyKey,&c.AmountMinor,&c.Currency,
		&c.Status,&c.ProviderOutcome,&c.RequestedByIdentityID,&c.AcceptedByIdentityID,
		&c.AcceptanceReason,&c.RequestReason,&c.FailureCode,&c.ReversalOfCaseID,&c.ReconciledJournalID,
		&c.CreatedAt,&c.UpdatedAt)
	return c, err
}

const financeCaseColumns = `id,tenant_id,case_type,order_id,source_payment_operation_id,source_attribution_id,source_journal_id,
	provider_code,provider_idempotency_key,amount_minor,currency,status,provider_outcome,
	requested_by_identity_id,accepted_by_identity_id,acceptance_reason,request_reason,failure_code,
	reversal_of_case_id,reconciled_journal_id,created_at,updated_at`

func (s *Store) CreateFinanceCase(ctx context.Context, actor Actor, in FinanceCaseInput) (FinanceCase, bool, error) {
	in.CaseType = strings.ToLower(strings.TrimSpace(in.CaseType))
	in.OrderID = strings.TrimSpace(in.OrderID)
	in.SourcePaymentOperationID = strings.TrimSpace(in.SourcePaymentOperationID)
	in.SourceJournalID = strings.TrimSpace(in.SourceJournalID)
	in.ProviderCode = strings.ToLower(strings.TrimSpace(in.ProviderCode))
	in.ProviderIdempotencyKey = strings.TrimSpace(in.ProviderIdempotencyKey)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.ReversalOfCaseID = strings.TrimSpace(in.ReversalOfCaseID)
	in.Reason = strings.TrimSpace(in.Reason)
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		(in.CaseType != FinanceCasePayout && in.CaseType != FinanceCaseRefund &&
			in.CaseType != FinanceCaseChargeback && in.CaseType != FinanceCasePayoutReversal) ||
		in.OrderID == "" || in.SourcePaymentOperationID == "" || in.SourceJournalID == "" ||
		!validPaymentProviderCode(in.ProviderCode) || in.ProviderIdempotencyKey == "" ||
		len(in.ProviderIdempotencyKey) > 200 || ValidateAmount(in.AmountMinor,in.Currency) != nil ||
		in.Reason == "" || len(in.Reason) > 500 ||
		(in.CaseType == FinanceCasePayoutReversal) != (in.ReversalOfCaseID != "") {
		return FinanceCase{}, false, ErrFinanceCaseInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return FinanceCase{}, false, err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionFinanceCaseManage); err != nil {
		return FinanceCase{}, false, err
	}

	// Resolve the exact, immutable attribution created by FIN-009. Never bind
	// legacy payment operations here and never infer an order from amount or actor.
	var orderTenant string
	err = tx.QueryRow(ctx,`SELECT tenant_id FROM orders WHERE id=$1 FOR SHARE`,in.OrderID).Scan(&orderTenant)
	if errors.Is(err,pgx.ErrNoRows) { return FinanceCase{},false,ErrForbidden }
	if err != nil { return FinanceCase{},false,err }
	if orderTenant != actor.TenantID { return FinanceCase{},false,ErrForbidden }
	var sourceAttributionID, attrTenant, attrOrder, attrOperation, attrJournal, attrCurrency string
	var attrAmount int64
	var opType, opStatus string
	err = tx.QueryRow(ctx,`SELECT a.id,a.tenant_id,a.order_id,a.operation_id,a.journal_id,
		a.amount_minor,a.currency,p.operation_type,p.status
		FROM payment_order_attributions a
		JOIN payment_operations p ON p.id=a.operation_id
		WHERE a.tenant_id=$1 AND a.order_id=$2 AND a.operation_id=$3 AND a.journal_id=$4
		FOR UPDATE OF a FOR SHARE OF p`,actor.TenantID,in.OrderID,in.SourcePaymentOperationID,in.SourceJournalID).Scan(
		&sourceAttributionID,&attrTenant,&attrOrder,&attrOperation,&attrJournal,&attrAmount,
		&attrCurrency,&opType,&opStatus)
	if errors.Is(err,pgx.ErrNoRows) { return FinanceCase{},false,ErrFinanceCaseInput }
	if err != nil { return FinanceCase{},false,err }
	if attrTenant != actor.TenantID || attrOrder != in.OrderID ||
		attrOperation != in.SourcePaymentOperationID || attrJournal != in.SourceJournalID ||
		opType != "capture" || opStatus != "succeeded" ||
		attrCurrency != in.Currency || in.AmountMinor > attrAmount {
		return FinanceCase{},false,ErrFinanceCaseInput
	}

	// Resolve idempotency before reserving exposure: a same-request replay
	// returns the original case and must never reserve its amount twice.
	existing, existingErr := scanFinanceCase(tx.QueryRow(ctx,`SELECT `+financeCaseColumns+`
		FROM finance_cases WHERE provider_code=$1 AND provider_idempotency_key=$2 FOR SHARE`,
		in.ProviderCode,in.ProviderIdempotencyKey))
	if existingErr == nil {
		if existing.TenantID != actor.TenantID || existing.CaseType != in.CaseType ||
			existing.OrderID != in.OrderID || existing.SourcePaymentOperationID != in.SourcePaymentOperationID ||
			existing.SourceAttributionID != sourceAttributionID || existing.SourceJournalID != in.SourceJournalID ||
			existing.AmountMinor != in.AmountMinor || existing.Currency != in.Currency ||
			existing.RequestReason != in.Reason || existing.ReversalOfCaseIDValue() != in.ReversalOfCaseID {
			return FinanceCase{},false,ErrPaymentIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil { return FinanceCase{},false,err }
		return existing,false,nil
	}
	if !errors.Is(existingErr,pgx.ErrNoRows) { return FinanceCase{},false,existingErr }

	if in.CaseType != FinanceCasePayoutReversal {
		var reserved int64
		err = tx.QueryRow(ctx,`SELECT COALESCE(SUM(
			CASE
				WHEN case_type IN ('payout','refund') AND status<>'failed' THEN amount_minor
				WHEN case_type='chargeback' AND EXISTS (
					SELECT 1 FROM finance_case_terminal_evidence terminal
					WHERE terminal.case_id=finance_cases.id AND terminal.tenant_id=finance_cases.tenant_id
				) THEN 0
				WHEN case_type='chargeback' THEN amount_minor
				WHEN case_type='payout_reversal' AND status='reconciled' THEN -amount_minor
				ELSE 0
			END
		)::bigint,0)
			FROM finance_cases WHERE source_attribution_id=$1`,sourceAttributionID).Scan(&reserved)
		if err != nil { return FinanceCase{},false,err }
		if reserved < 0 || reserved > attrAmount || in.AmountMinor > attrAmount-reserved {
			return FinanceCase{},false,ErrFinanceCaseExposureExceeded
		}
	}

	if in.CaseType == FinanceCasePayoutReversal {
		var originalTenant, originalType, originalStatus, originalOrder, originalJournal, originalPayment string
		var originalAmount int64
		err = tx.QueryRow(ctx,`SELECT tenant_id,case_type,status,order_id,source_journal_id,source_payment_operation_id,amount_minor
			FROM finance_cases WHERE id=$1 FOR SHARE`,in.ReversalOfCaseID).
			Scan(&originalTenant,&originalType,&originalStatus,&originalOrder,&originalJournal,&originalPayment,&originalAmount)
		if errors.Is(err,pgx.ErrNoRows) { return FinanceCase{},false,ErrFinanceCaseInput }
		if err != nil { return FinanceCase{},false,err }
		if originalTenant != actor.TenantID || originalType != FinanceCasePayout ||
			originalStatus != FinanceCaseReconciled || originalOrder != in.OrderID ||
			originalJournal != in.SourceJournalID || originalPayment != in.SourcePaymentOperationID || in.AmountMinor != originalAmount { return FinanceCase{},false,ErrFinanceCaseInput }
	}

	id, err := newID()
	if err != nil { return FinanceCase{},false,err }
	c, err := scanFinanceCase(tx.QueryRow(ctx,`INSERT INTO finance_cases
		(id,tenant_id,case_type,order_id,source_payment_operation_id,source_attribution_id,source_journal_id,
		 provider_code,provider_idempotency_key,amount_minor,currency,requested_by_identity_id,request_reason,reversal_of_case_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''))
		ON CONFLICT(provider_code,provider_idempotency_key) DO NOTHING
		RETURNING `+financeCaseColumns,
		id,actor.TenantID,in.CaseType,in.OrderID,in.SourcePaymentOperationID,sourceAttributionID,in.SourceJournalID,
		in.ProviderCode,in.ProviderIdempotencyKey,in.AmountMinor,in.Currency,actor.SubjectID,in.Reason,in.ReversalOfCaseID))
	created := err == nil
	if errors.Is(err,pgx.ErrNoRows) {
		c,err = scanFinanceCase(tx.QueryRow(ctx,`SELECT `+financeCaseColumns+`
			FROM finance_cases WHERE provider_code=$1 AND provider_idempotency_key=$2 FOR SHARE`,in.ProviderCode,in.ProviderIdempotencyKey))
		if err != nil { return FinanceCase{},false,err }
		if c.TenantID != actor.TenantID || c.CaseType != in.CaseType || c.OrderID != in.OrderID ||
			c.SourcePaymentOperationID != in.SourcePaymentOperationID || c.SourceAttributionID != sourceAttributionID || c.SourceJournalID != in.SourceJournalID ||
			c.AmountMinor != in.AmountMinor || c.Currency != in.Currency || c.RequestReason != in.Reason || c.ReversalOfCaseIDValue() != in.ReversalOfCaseID {
			return FinanceCase{},false,ErrPaymentIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil { return FinanceCase{},false,err }
		return c,false,nil
	}
	if err != nil { return FinanceCase{},false,err }
	if _,err = tx.Exec(ctx,`INSERT INTO finance_case_events
		(id,case_id,tenant_id,event_type,from_status,to_status,actor_identity_id,reason)
		VALUES($1,$2,$3,'requested',NULL,'requested',$4,$5)`,id,c.ID,actor.TenantID,actor.SubjectID,in.Reason); err != nil {
		return FinanceCase{},false,err
	}
	if err = tx.Commit(ctx); err != nil { return FinanceCase{},false,err }
	return c,created,nil
}

func (c FinanceCase) ReversalOfCaseIDValue() string {
	if c.ReversalOfCaseID == nil { return "" }
	return *c.ReversalOfCaseID
}

func (s *Store) AcceptFinanceCase(ctx context.Context, actor Actor, caseID, reason string) (FinanceCase,error) {
	caseID = strings.TrimSpace(caseID)
	reason = strings.TrimSpace(reason)
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" || caseID == "" || reason == "" || len(reason) > 500 {
		return FinanceCase{},ErrForbidden
	}
	tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err != nil { return FinanceCase{},err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionFinanceCaseManage); err != nil {
		return FinanceCase{},err
	}
	c,err := scanFinanceCase(tx.QueryRow(ctx,`SELECT `+financeCaseColumns+`
		FROM finance_cases WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,caseID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows) { return FinanceCase{},ErrFinanceCaseNotFound }
	if err != nil { return FinanceCase{},err }
	if c.Status != FinanceCaseRequested || c.RequestedByIdentityID == actor.SubjectID { return FinanceCase{},ErrFinanceCaseConflict }
	eventID,idErr := newID()
	if idErr != nil { return FinanceCase{},idErr }
	_,err = tx.Exec(ctx,`UPDATE finance_cases SET status='accepted',accepted_by_identity_id=$2,
		acceptance_reason=$3,updated_at=now() WHERE id=$1`,caseID,actor.SubjectID,reason)
	if err != nil { return FinanceCase{},err }
	if _,err = tx.Exec(ctx,`INSERT INTO finance_case_events
		(id,case_id,tenant_id,event_type,from_status,to_status,actor_identity_id,reason)
		VALUES($1,$2,$3,'accepted','requested','accepted',$4,$5)`,eventID,caseID,actor.TenantID,actor.SubjectID,reason); err != nil {
		return FinanceCase{},err
	}
	if err = tx.Commit(ctx); err != nil { return FinanceCase{},err }
	c.Status = FinanceCaseAccepted
	c.AcceptedByIdentityID = &actor.SubjectID
	c.AcceptanceReason = reason
	return c,nil
}


func (s *Store) ApplyFinanceCaseWebhook(ctx context.Context, verifier FinanceCaseWebhookVerifier, payload []byte, signature string) (FinanceCase,bool,error) {
	if verifier == nil { return FinanceCase{},false,ErrFinanceCaseInput }
	event,err := verifier.VerifyFinanceCaseWebhook(ctx,payload,signature)
	if err != nil { return FinanceCase{},false,err }
	event.ProviderCode = strings.ToLower(strings.TrimSpace(event.ProviderCode))
	event.Currency = strings.ToUpper(strings.TrimSpace(event.Currency))
	if !validPaymentProviderCode(event.ProviderCode) ||
		event.EventID == "" || event.EventID != strings.TrimSpace(event.EventID) || len(event.EventID) > 200 ||
		event.ProviderIdempotencyKey == "" || event.ProviderIdempotencyKey != strings.TrimSpace(event.ProviderIdempotencyKey) || len(event.ProviderIdempotencyKey) > 200 ||
		(event.Outcome != "confirmed" && event.Outcome != "failed") ||
		event.ProviderReference != strings.TrimSpace(event.ProviderReference) || len(event.ProviderReference) > 200 ||
		event.FailureCode != strings.TrimSpace(event.FailureCode) || len(event.FailureCode) > 200 ||
		(event.Outcome == "confirmed" && (event.ProviderReference == "" || event.FailureCode != "")) ||
		(event.Outcome == "failed" && (event.FailureCode == "" || event.ProviderReference != "")) ||
		ValidateAmount(event.AmountMinor,event.Currency) != nil {
		return FinanceCase{},false,ErrFinanceCaseInput
	}
	hash := sha256.Sum256(payload)
	tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err != nil { return FinanceCase{},false,err }
	defer tx.Rollback(ctx)
	c,err := scanFinanceCase(tx.QueryRow(ctx,`SELECT `+financeCaseColumns+`
		FROM finance_cases WHERE provider_code=$1 AND provider_idempotency_key=$2 FOR UPDATE`,
		event.ProviderCode,event.ProviderIdempotencyKey))
	if errors.Is(err,pgx.ErrNoRows) { return FinanceCase{},false,ErrFinanceCaseNotFound }
	if err != nil { return FinanceCase{},false,err }
	if c.AmountMinor != event.AmountMinor || c.Currency != event.Currency { return FinanceCase{},false,ErrFinanceCaseConflict }

	receiptID,err := newID()
	if err != nil { return FinanceCase{},false,err }
	duplicate,err := recordWebhookReceiptTx(ctx,tx,
		`INSERT INTO finance_case_webhook_receipts
			(id,provider_code,event_id,case_id,tenant_id,payload_hash)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(provider_code,event_id) DO NOTHING`,
		`SELECT payload_hash FROM finance_case_webhook_receipts
			WHERE provider_code=$1 AND event_id=$2 FOR UPDATE`,
			[]any{receiptID,event.ProviderCode,event.EventID,c.ID,c.TenantID,hash[:]},
			[]any{event.ProviderCode,event.EventID},
			hash[:],
			ErrFinanceCaseWebhookConflict,
		)
	if err != nil { return FinanceCase{},false,err }
	if duplicate {
		if err = tx.Commit(ctx); err != nil { return FinanceCase{},false,err }
		return c,true,nil
	}

	if c.Status != FinanceCaseAccepted { return FinanceCase{},false,ErrFinanceCaseConflict }
	next,eventType,providerOutcome := FinanceCaseProviderConfirmed,"provider_confirmed","confirmed"
	if event.Outcome == "failed" {
		next,eventType,providerOutcome = FinanceCaseFailed,"failed","failed"
		if strings.TrimSpace(event.FailureCode) == "" { return FinanceCase{},false,ErrFinanceCaseInput }
	}
	_,err = tx.Exec(ctx,`UPDATE finance_cases SET status=$2,provider_outcome=$3,failure_code=$4,updated_at=now()
		WHERE id=$1`,c.ID,next,providerOutcome,event.FailureCode)
	if err != nil { return FinanceCase{},false,err }
	details,_ := json.Marshal(map[string]string{"provider_reference":event.ProviderReference})
	if _,err = tx.Exec(ctx,`INSERT INTO finance_case_events
		(id,case_id,tenant_id,event_type,from_status,to_status,reason,details)
		VALUES($1,$2,$3,$4,'accepted',$5,'authenticated provider callback',$6::jsonb)`,
		receiptID,c.ID,c.TenantID,eventType,next,details); err != nil { return FinanceCase{},false,err }
	if err = tx.Commit(ctx); err != nil { return FinanceCase{},false,err }
	c.Status = next
	c.ProviderOutcome = providerOutcome
	c.FailureCode = event.FailureCode
	return c,false,nil
}

func recordFinanceCaseReconciliation(
	ctx context.Context,
	tx pgx.Tx,
	c FinanceCase,
	actor Actor,
	recordedJournalID, requestedJournalID, outcome string,
	mapping *FinanceCaseSettlementMapping,
	actualDebit, actualCredit int64,
	actualCurrency, actualDebitAccounts, actualCreditAccounts, reason string,
) error {
	id,err:=newID()
	if err!=nil{return err}
	mappingID,expectedDebitID,expectedCreditID:="","",""
	if mapping!=nil{
		mappingID=mapping.ID
		expectedDebitID=mapping.DebitAccountID
		expectedCreditID=mapping.CreditAccountID
	}
	_,err=tx.Exec(ctx,`INSERT INTO finance_case_reconciliation_checks
		(id,case_id,tenant_id,journal_id,requested_journal_id,outcome,expected_amount_minor,expected_currency,
		 actual_debit_minor,actual_credit_minor,actual_currency,actor_identity_id,reason,
		 settlement_mapping_id,expected_debit_account_id,expected_credit_account_id,
		 actual_debit_account_code,actual_credit_account_code)
		VALUES($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,NULLIF($11,''),$12,$13,
		 NULLIF($14,''),$15,$16,$17,$18)`,
		id,c.ID,c.TenantID,recordedJournalID,requestedJournalID,outcome,c.AmountMinor,c.Currency,
		actualDebit,actualCredit,actualCurrency,actor.SubjectID,reason,
		mappingID,expectedDebitID,expectedCreditID,actualDebitAccounts,actualCreditAccounts)
	return err
}

func (s *Store) ReconcileFinanceCase(ctx context.Context, actor Actor, caseID, journalID, reason string) (FinanceCase,error) {
	caseID=strings.TrimSpace(caseID)
	journalID=strings.TrimSpace(journalID)
	reason=strings.TrimSpace(reason)
	if actor.Role!=RoleOperator||actor.SubjectID==""||actor.TenantID==""||caseID==""||journalID==""||reason==""||len(reason)>500{
		return FinanceCase{},ErrFinanceCaseInput
	}
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil{return FinanceCase{},err}
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionFinanceCaseManage);err!=nil{return FinanceCase{},err}
	c,err:=scanFinanceCase(tx.QueryRow(ctx,`SELECT `+financeCaseColumns+`
		FROM finance_cases WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,caseID,actor.TenantID))
	if errors.Is(err,pgx.ErrNoRows){return FinanceCase{},ErrFinanceCaseNotFound}
	if err!=nil{return FinanceCase{},err}
	if c.Status!=FinanceCaseProviderConfirmed{return FinanceCase{},ErrFinanceCaseConflict}

	var marketID string
	err=tx.QueryRow(ctx,`SELECT country_code FROM orders WHERE id=$1 AND tenant_id=$2 FOR SHARE`,
		c.OrderID,c.TenantID).Scan(&marketID)
	if errors.Is(err,pgx.ErrNoRows){
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,"",journalID,"mapping_unavailable",nil,0,0,"","","",reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}
	if err!=nil{return FinanceCase{},err}

	originalJournalID:=""
	originalMappingID:=""
	if c.CaseType==FinanceCasePayoutReversal{
		var originalJournal,originalMapping *string
		var originalAmount int64
		var originalCurrency string
		err=tx.QueryRow(ctx,`SELECT fc.reconciled_journal_id,l.settlement_mapping_id,fc.amount_minor,fc.currency
			FROM finance_cases fc
			JOIN finance_case_ledger_links l ON l.case_id=fc.id AND l.tenant_id=fc.tenant_id
				AND l.journal_id=fc.reconciled_journal_id
			WHERE fc.id=$1 AND fc.tenant_id=$2 AND fc.order_id=$3
				AND fc.source_payment_operation_id=$4 AND fc.case_type='payout' AND fc.status='reconciled'
			FOR SHARE OF fc,l`,c.ReversalOfCaseIDValue(),c.TenantID,c.OrderID,c.SourcePaymentOperationID).
			Scan(&originalJournal,&originalMapping,&originalAmount,&originalCurrency)
		if errors.Is(err,pgx.ErrNoRows){
			if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,"",journalID,"reversal_mismatch",nil,0,0,"","","",reason);recErr!=nil{return FinanceCase{},recErr}
			if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
			return FinanceCase{},ErrFinanceCaseConflict
		}
		if err!=nil{return FinanceCase{},err}
		if originalJournal==nil||*originalJournal==""||originalAmount!=c.AmountMinor||originalCurrency!=c.Currency{
			if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,"",journalID,"reversal_mismatch",nil,0,0,"","","",reason);recErr!=nil{return FinanceCase{},recErr}
			if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
			return FinanceCase{},ErrFinanceCaseConflict
		}
		if originalMapping==nil||*originalMapping==""{
			if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,"",journalID,"mapping_unavailable",nil,0,0,"","","",reason);recErr!=nil{return FinanceCase{},recErr}
			if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
			return FinanceCase{},ErrFinanceCaseConflict
		}
		originalJournalID=*originalJournal
		originalMappingID=*originalMapping
	}

	mapping,err:=ResolveFinanceCaseSettlementMappingTx(ctx,tx,c.TenantID,marketID,c.Currency,c.CaseType,originalMappingID)
	if errors.Is(err,ErrFinanceCaseSettlementMappingUnavailable){
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,"",journalID,"mapping_unavailable",nil,0,0,"","","",reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}
	if err!=nil{return FinanceCase{},err}

	rows,err:=tx.Query(ctx,`SELECT j.currency,j.reversal_of_id,e.account_code,e.side,e.amount_minor
		FROM ledger_journals j
		JOIN ledger_entries e ON e.journal_id=j.id
		WHERE j.id=$1
		ORDER BY e.id
		FOR SHARE OF j,e`,journalID)
	if err!=nil{return FinanceCase{},err}
	type journalLine struct{accountCode,side string;amount int64}
	lines:=make([]journalLine,0,3)
	var currency string
	var reversalOf *string
	var debitTotal,creditTotal int64
	debitAccounts,creditAccounts:=make([]string,0,2),make([]string,0,2)
	for rows.Next(){
		var rowCurrency,accountCode,side string
		var rowReversal *string
		var amount int64
		if scanErr:=rows.Scan(&rowCurrency,&rowReversal,&accountCode,&side,&amount);scanErr!=nil{
			rows.Close()
			return FinanceCase{},scanErr
		}
		if len(lines)==0{currency=rowCurrency;reversalOf=rowReversal}
		lines=append(lines,journalLine{accountCode:accountCode,side:side,amount:amount})
		if side=="debit"{debitTotal+=amount;debitAccounts=append(debitAccounts,accountCode)}
		if side=="credit"{creditTotal+=amount;creditAccounts=append(creditAccounts,accountCode)}
	}
	if err=rows.Err();err!=nil{rows.Close();return FinanceCase{},err}
	rows.Close()
	if len(lines)==0{
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,"",journalID,"missing_journal",&mapping,0,0,"","","",reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}

	actualDebitAccounts:=strings.Join(debitAccounts,",")
	actualCreditAccounts:=strings.Join(creditAccounts,",")
	if currency!=c.Currency{
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"currency_mismatch",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}
	if debitTotal!=c.AmountMinor||creditTotal!=c.AmountMinor{
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"amount_mismatch",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}

	if len(lines)!=2{
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"journal_line_mismatch",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}
	debitFound,creditFound:=false,false
	exactLines:=true
	for _,line:=range lines{
		if line.side=="debit"&&line.accountCode==mapping.DebitAccountCode&&line.amount==c.AmountMinor&&!debitFound{debitFound=true;continue}
		if line.side=="credit"&&line.accountCode==mapping.CreditAccountCode&&line.amount==c.AmountMinor&&!creditFound{creditFound=true;continue}
		exactLines=false
		break
	}
	exactLines=exactLines&&debitFound&&creditFound
	if !exactLines{
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"account_mismatch",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}

	if c.CaseType==FinanceCasePayoutReversal{
		if reversalOf==nil||*reversalOf!=originalJournalID{
			if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"reversal_mismatch",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);recErr!=nil{return FinanceCase{},recErr}
			if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
			return FinanceCase{},ErrFinanceCaseConflict
		}
	}else if reversalOf!=nil{
		if recErr:=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"reversal_mismatch",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);recErr!=nil{return FinanceCase{},recErr}
		if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
		return FinanceCase{},ErrFinanceCaseConflict
	}

	linkID,err:=newID()
	if err!=nil{return FinanceCase{},err}
	if _,err=tx.Exec(ctx,`INSERT INTO finance_case_ledger_links
		(id,case_id,journal_id,tenant_id,amount_minor,currency,settlement_mapping_id)
		VALUES($1,$2,$3,$4,$5,$6,$7)`,
		linkID,c.ID,journalID,c.TenantID,c.AmountMinor,c.Currency,mapping.ID);err!=nil{return FinanceCase{},err}
	if err=recordFinanceCaseReconciliation(ctx,tx,c,actor,journalID,journalID,"matched",&mapping,debitTotal,creditTotal,currency,actualDebitAccounts,actualCreditAccounts,reason);err!=nil{return FinanceCase{},err}
	_,err=tx.Exec(ctx,`UPDATE finance_cases SET status='reconciled',reconciled_journal_id=$2,updated_at=now()
		WHERE id=$1`,c.ID,journalID)
	if err!=nil{return FinanceCase{},err}
	eventID,err:=newID()
	if err!=nil{return FinanceCase{},err}
	if _,err=tx.Exec(ctx,`INSERT INTO finance_case_events
		(id,case_id,tenant_id,event_type,from_status,to_status,actor_identity_id,reason)
		VALUES($1,$2,$3,'reconciled','provider_confirmed','reconciled',$4,$5)`,
		eventID,c.ID,c.TenantID,actor.SubjectID,reason);err!=nil{return FinanceCase{},err}
	if err=tx.Commit(ctx);err!=nil{return FinanceCase{},err}
	c.Status=FinanceCaseReconciled
	c.ReconciledJournalID=&journalID
	return c,nil
}

func (c FinanceCase) String() string { return fmt.Sprintf("finance case %s (%s)",c.ID,c.Status) }

type FinanceProfessionalPayableAllocation struct {
	CaseID string
	TenantID string
	ProfessionalIdentityID string
	ProviderID string
	CaseType string
	OrderID string
	SourcePaymentOperationID string
	SourceAttributionID string
	SourceJournalID string
	ReconciledJournalID string
	SettlementMappingID string
	ReversalOfCaseID string
	AmountMinor int64
	Currency string
	CaseUpdatedAt time.Time
	ReconciledAt *time.Time
	IsReversal bool
	Included bool
	ExclusionReason string
}

const financeProfessionalPayableAllocationMaxLimit = 500

var ErrFinanceProfessionalPayableAllocationForbidden = errors.New("professional payable allocation access denied")
var ErrFinanceProfessionalPayableAllocationInput = errors.New("invalid professional payable allocation query")
var ErrFinanceProfessionalPayableAllocationTooLarge = errors.New("professional payable allocation query exceeds its row limit")

// ListFinanceProfessionalPayableAllocations exposes Finance-owned payout
// evidence without exposing Finance tables to Professional CRM. It returns
// reconciled payouts and exact full payout reversals as separate source records;
// refunds, chargebacks and unconfirmed cases are explicit exclusions.
func (s *Store) ListFinanceProfessionalPayableAllocations(
	ctx context.Context,
	actor Actor,
	from, to time.Time,
	limit int,
) ([]FinanceProfessionalPayableAllocation, error) {
	if actor.Role != RoleProfessional || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" ||
		Authorize(actor, Resource{TenantID: actor.TenantID, AssignedProfessionalID: actor.SubjectID}, ActionOrderRead) != nil {
		return nil, ErrFinanceProfessionalPayableAllocationForbidden
	}
	if from.IsZero() || to.IsZero() || !to.After(from) || to.Sub(from) > 366*24*time.Hour ||
		limit < 1 || limit > financeProfessionalPayableAllocationMaxLimit {
		return nil, ErrFinanceProfessionalPayableAllocationInput
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT fc.id,fc.tenant_id,p.identity_id,p.id,fc.case_type,fc.order_id,fc.source_payment_operation_id,
			fc.source_attribution_id,fc.source_journal_id,fc.reconciled_journal_id,
			fc.reversal_of_case_id,fc.amount_minor,fc.currency,fc.status,fc.provider_outcome,fc.updated_at,o.country_code,
			l.journal_id,l.amount_minor,l.currency,l.settlement_mapping_id,
			rc.outcome,rc.settlement_mapping_id,rc.expected_amount_minor,rc.expected_currency,
			rc.actual_debit_minor,rc.actual_credit_minor,rc.actual_currency,rc.created_at,
			sm.id,sm.case_type,sm.market_id,sm.currency,sm.reverses_mapping_id,
			j.currency,j.reversal_of_id,
			COALESCE(le.line_count,0),COALESCE(le.debit_count,0),COALESCE(le.credit_count,0),
			COALESCE(le.debit_total,0),COALESCE(le.credit_total,0),
			original.id,original.reconciled_journal_id,original_link.settlement_mapping_id,original_link.amount_minor,original_link.currency
		FROM finance_cases fc
		JOIN orders o ON o.id=fc.order_id AND o.tenant_id=fc.tenant_id
		JOIN payment_order_attributions a
		  ON a.id=fc.source_attribution_id AND a.tenant_id=fc.tenant_id
			AND a.order_id=fc.order_id AND a.operation_id=fc.source_payment_operation_id
			AND a.journal_id=fc.source_journal_id AND a.currency=fc.currency
			AND a.amount_minor>=fc.amount_minor
		JOIN payment_operations po
		  ON po.id=a.operation_id AND po.operation_type='capture' AND po.status='succeeded'
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$1 AND p.tenant_id=$2
		LEFT JOIN finance_case_ledger_links l
		  ON l.case_id=fc.id AND l.tenant_id=fc.tenant_id AND l.journal_id=fc.reconciled_journal_id
		LEFT JOIN LATERAL (
			SELECT outcome,settlement_mapping_id,expected_amount_minor,expected_currency,
				actual_debit_minor,actual_credit_minor,actual_currency,created_at
			FROM finance_case_reconciliation_checks
			WHERE case_id=fc.id AND tenant_id=fc.tenant_id
				AND journal_id=fc.reconciled_journal_id AND outcome='matched'
			ORDER BY created_at DESC,id DESC LIMIT 1
		) rc ON TRUE
		LEFT JOIN finance_case_settlement_mappings sm
		  ON sm.id=l.settlement_mapping_id AND sm.tenant_id=fc.tenant_id
		LEFT JOIN ledger_journals j ON j.id=fc.reconciled_journal_id
		LEFT JOIN LATERAL (
			SELECT COUNT(*)::bigint AS line_count,
				COUNT(*) FILTER (WHERE side='debit')::bigint AS debit_count,
				COUNT(*) FILTER (WHERE side='credit')::bigint AS credit_count,
				COALESCE(SUM(amount_minor) FILTER (WHERE side='debit'),0)::bigint AS debit_total,
				COALESCE(SUM(amount_minor) FILTER (WHERE side='credit'),0)::bigint AS credit_total
			FROM ledger_entries WHERE journal_id=fc.reconciled_journal_id
		) le ON TRUE
		LEFT JOIN finance_cases original
		  ON original.id=fc.reversal_of_case_id AND original.tenant_id=fc.tenant_id
			AND original.case_type='payout' AND original.status='reconciled'
			AND original.order_id=fc.order_id
			AND original.source_payment_operation_id=fc.source_payment_operation_id
			AND original.source_attribution_id=fc.source_attribution_id
			AND original.amount_minor=fc.amount_minor AND original.currency=fc.currency
		LEFT JOIN finance_case_ledger_links original_link
		  ON original_link.case_id=original.id AND original_link.tenant_id=original.tenant_id
			AND original_link.journal_id=original.reconciled_journal_id
		WHERE fc.tenant_id=$2
			AND fc.case_type IN ('payout','payout_reversal','refund','chargeback')
			AND fc.updated_at >= $3 AND fc.updated_at < $4
		ORDER BY fc.updated_at DESC,fc.id DESC
		LIMIT $5
	`, actor.SubjectID, actor.TenantID, from.UTC(), to.UTC(), limit+1)
	if err != nil {
		return nil, err
	}
	allocations := make([]FinanceProfessionalPayableAllocation, 0, limit)
	for rows.Next() {
		var item FinanceProfessionalPayableAllocation
		var status, providerOutcome, orderMarket string
		var reconciledJournalID, reversalOfCaseID *string
		var linkJournal, linkCurrency, linkMapping *string
		var linkAmount *int64
		var checkOutcome, checkMapping, checkCurrency, actualCurrency *string
		var reconciledAt *time.Time
		var expectedAmount, actualDebit, actualCredit *int64
		var mappingID, mappingCaseType, mappingMarket, mappingCurrency, mappingReverses *string
		var journalCurrency, journalReversalOf *string
		var originalID, originalJournal, originalMapping, originalLinkCurrency *string
		var originalLinkAmount *int64
		var lineCount, debitCount, creditCount, debitTotal, creditTotal int64
		if err = rows.Scan(
			&item.CaseID,&item.TenantID,&item.ProfessionalIdentityID,&item.ProviderID,&item.CaseType,&item.OrderID,&item.SourcePaymentOperationID,
			&item.SourceAttributionID,&item.SourceJournalID,&reconciledJournalID,
			&reversalOfCaseID,&item.AmountMinor,&item.Currency,&status,&providerOutcome,&item.CaseUpdatedAt,&orderMarket,
			&linkJournal,&linkAmount,&linkCurrency,&linkMapping,
			&checkOutcome,&checkMapping,&expectedAmount,&checkCurrency,&actualDebit,&actualCredit,&actualCurrency,&reconciledAt,
			&mappingID,&mappingCaseType,&mappingMarket,&mappingCurrency,&mappingReverses,
			&journalCurrency,&journalReversalOf,
			&lineCount,&debitCount,&creditCount,&debitTotal,&creditTotal,
			&originalID,&originalJournal,&originalMapping,&originalLinkAmount,&originalLinkCurrency,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if reconciledJournalID != nil { item.ReconciledJournalID = *reconciledJournalID }
		item.ReconciledAt = reconciledAt
		if reversalOfCaseID != nil { item.ReversalOfCaseID = *reversalOfCaseID }
		if len(allocations) == limit {
			rows.Close()
			return nil, ErrFinanceProfessionalPayableAllocationTooLarge
		}
		item.IsReversal = item.ReversalOfCaseID != ""
		if providerOutcome == "unknown" {
			item.ExclusionReason = "provider_outcome_unknown"
		} else if status == FinanceCaseFailed {
			item.ExclusionReason = "provider_case_failed"
		} else if item.CaseType != FinanceCasePayout && item.CaseType != FinanceCasePayoutReversal {
			item.ExclusionReason = "not_professional_payout"
		} else if status != FinanceCaseReconciled || providerOutcome != "confirmed" {
			item.ExclusionReason = "payout_not_reconciled"
		} else if linkJournal == nil || *linkJournal != item.ReconciledJournalID ||
			linkAmount == nil || *linkAmount != item.AmountMinor ||
			linkCurrency == nil || *linkCurrency != item.Currency ||
			linkMapping == nil || *linkMapping == "" ||
			checkOutcome == nil || *checkOutcome != "matched" ||
			checkMapping == nil || *checkMapping != *linkMapping ||
			expectedAmount == nil || *expectedAmount != item.AmountMinor ||
			checkCurrency == nil || *checkCurrency != item.Currency ||
			actualDebit == nil || *actualDebit != item.AmountMinor ||
			actualCredit == nil || *actualCredit != item.AmountMinor ||
			actualCurrency == nil || *actualCurrency != item.Currency ||
			mappingID == nil || *mappingID != *linkMapping ||
			mappingCaseType == nil || *mappingCaseType != item.CaseType ||
			mappingMarket == nil || *mappingMarket != orderMarket || mappingCurrency == nil || *mappingCurrency != item.Currency ||
			journalCurrency == nil || *journalCurrency != item.Currency ||
			lineCount != 2 || debitCount != 1 || creditCount != 1 ||
			debitTotal != item.AmountMinor || creditTotal != item.AmountMinor {
			item.ExclusionReason = "allocation_evidence_incomplete"
		} else if item.CaseType == FinanceCasePayout {
			if item.ReversalOfCaseID != "" || mappingReverses != nil || journalReversalOf != nil {
				item.ExclusionReason = "payout_journal_or_mapping_mismatch"
			} else {
				item.Included = true
				item.SettlementMappingID = *linkMapping
			}
		} else if originalID == nil || *originalID == "" ||
			originalJournal == nil || *originalJournal == "" ||
			originalMapping == nil || *originalMapping == "" ||
			originalLinkAmount == nil || *originalLinkAmount != item.AmountMinor ||
			originalLinkCurrency == nil || *originalLinkCurrency != item.Currency ||
			journalReversalOf == nil || *journalReversalOf != *originalJournal ||
			mappingReverses == nil || *mappingReverses != *originalMapping {
			item.ExclusionReason = "payout_reversal_origin_unavailable"
		} else {
			item.Included = true
			item.SettlementMappingID = *linkMapping
		}
		allocations = append(allocations, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return allocations, nil
}
