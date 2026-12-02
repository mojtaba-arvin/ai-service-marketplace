package marketplace

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrFinanceCaseSettlementMappingInput = errors.New("invalid finance case settlement mapping input")
	ErrFinanceCaseSettlementMappingNotFound = errors.New("finance case settlement mapping not found")
	ErrFinanceCaseSettlementMappingExists = errors.New("active finance case settlement mapping already exists")
	ErrFinanceCaseSettlementMappingDisabled = errors.New("finance case settlement mapping is already disabled")
	ErrFinanceCaseSettlementMappingUnavailable = errors.New("finance case settlement mapping is missing, stale or ambiguous")
)

type FinanceCaseSettlementMapping struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	CaseType string `json:"case_type"`
	DebitAccountID string `json:"debit_account_id"`
	CreditAccountID string `json:"credit_account_id"`
	DebitAccountRole string `json:"debit_account_role"`
	CreditAccountRole string `json:"credit_account_role"`
	ReversesMappingID *string `json:"reverses_mapping_id,omitempty"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	CreatedBy string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
	DisabledBy *string `json:"disabled_by_identity_id,omitempty"`
	DisableReason string `json:"disable_reason,omitempty"`
	DebitAccountCode string `json:"-"`
	CreditAccountCode string `json:"-"`
}

type FinanceCaseSettlementMappingInput struct {
	MarketID string
	Currency string
	CaseType string
	DebitAccountID string
	CreditAccountID string
	DebitAccountRole string
	CreditAccountRole string
	ReversesMappingID string
}

const (
	FinanceCaseChargebackTerminalReversal = "chargeback_terminal_reversal"

	FinanceSettlementRoleProfessionalPayable = "professional_payable_liability"
	FinanceSettlementRoleCashClearing = "cash_processor_clearing_asset"
	FinanceSettlementRoleSalesReturns = "sales_returns_contra_revenue"
	FinanceSettlementRoleRefundExpense = "refund_expense"
	FinanceSettlementRoleChargebackExpense = "chargeback_expense"
)

func validateFinanceCaseSettlementMappingInput(input FinanceCaseSettlementMappingInput) (FinanceCaseSettlementMappingInput, error) {
	input.MarketID = strings.ToUpper(strings.TrimSpace(input.MarketID))
	input.Currency = strings.ToUpper(strings.TrimSpace(input.Currency))
	input.CaseType = strings.ToLower(strings.TrimSpace(input.CaseType))
	input.DebitAccountID = strings.TrimSpace(input.DebitAccountID)
	input.CreditAccountID = strings.TrimSpace(input.CreditAccountID)
	input.DebitAccountRole = strings.ToLower(strings.TrimSpace(input.DebitAccountRole))
	input.CreditAccountRole = strings.ToLower(strings.TrimSpace(input.CreditAccountRole))
	input.ReversesMappingID = strings.TrimSpace(input.ReversesMappingID)

	if !validFinanceMarketCode(input.MarketID) || !validCurrencyCode(input.Currency) ||
		input.DebitAccountID == "" || len(input.DebitAccountID) > 120 ||
		input.CreditAccountID == "" || len(input.CreditAccountID) > 120 ||
		input.DebitAccountID == input.CreditAccountID {
		return FinanceCaseSettlementMappingInput{}, ErrFinanceCaseSettlementMappingInput
	}

	validRoles := false
	switch input.CaseType {
	case FinanceCasePayout:
		validRoles = input.DebitAccountRole == FinanceSettlementRoleProfessionalPayable &&
			input.CreditAccountRole == FinanceSettlementRoleCashClearing && input.ReversesMappingID == ""
	case FinanceCaseRefund:
		validRoles = (input.DebitAccountRole == FinanceSettlementRoleSalesReturns ||
			input.DebitAccountRole == FinanceSettlementRoleRefundExpense) &&
			input.CreditAccountRole == FinanceSettlementRoleCashClearing && input.ReversesMappingID == ""
	case FinanceCaseChargeback:
		validRoles = input.DebitAccountRole == FinanceSettlementRoleChargebackExpense &&
			input.CreditAccountRole == FinanceSettlementRoleCashClearing && input.ReversesMappingID == ""
	case FinanceCasePayoutReversal:
		validRoles = input.DebitAccountRole == FinanceSettlementRoleCashClearing &&
			input.CreditAccountRole == FinanceSettlementRoleProfessionalPayable &&
			input.ReversesMappingID != "" && len(input.ReversesMappingID) <= 120
	case FinanceCaseChargebackTerminalReversal:
		validRoles = input.DebitAccountRole == FinanceSettlementRoleCashClearing &&
			input.CreditAccountRole == FinanceSettlementRoleChargebackExpense &&
			input.ReversesMappingID != "" && len(input.ReversesMappingID) <= 120
	}
	if !validRoles {
		return FinanceCaseSettlementMappingInput{}, ErrFinanceCaseSettlementMappingInput
	}
	return input, nil
}


func validateFinanceCaseChargebackTerminalReversalMapping(
	tenantID string,
	input FinanceCaseSettlementMappingInput,
	original FinanceCaseSettlementMapping,
) error {
	if strings.TrimSpace(tenantID) == "" || original.TenantID != tenantID ||
		input.CaseType != FinanceCaseChargebackTerminalReversal ||
		original.CaseType != FinanceCaseChargeback ||
		original.DebitAccountRole != FinanceSettlementRoleChargebackExpense ||
		original.CreditAccountRole != FinanceSettlementRoleCashClearing ||
		input.ReversesMappingID == "" || input.ReversesMappingID != original.ID ||
		input.MarketID != original.MarketID || input.Currency != original.Currency ||
		input.DebitAccountID != original.CreditAccountID ||
		input.CreditAccountID != original.DebitAccountID ||
		input.DebitAccountRole != original.CreditAccountRole ||
		input.CreditAccountRole != original.DebitAccountRole {
		return ErrFinanceCaseSettlementMappingInput
	}
	return nil
}

func financeCaseSettlementNormalBalances(caseType string) (string, string, bool) {
	switch caseType {
	case FinanceCasePayout:
		// Decrease the professional-payable liability and the cash/clearing asset.
		return "credit", "debit", true
	case FinanceCaseRefund, FinanceCaseChargeback:
		// Debit the approved contra-revenue/expense account and credit cash.
		return "debit", "debit", true
	case FinanceCasePayoutReversal:
		// Exact inverse of payout: debit cash and credit professional payable.
		return "debit", "credit", true
	case FinanceCaseChargebackTerminalReversal:
		// Exact inverse of chargeback: debit cash and credit chargeback expense.
		return "debit", "debit", true
	default:
		return "", "", false
	}
}

func scanFinanceCaseSettlementMapping(row pgx.Row) (FinanceCaseSettlementMapping, error) {
	var result FinanceCaseSettlementMapping
	var reversesMappingID, disableReason *string
	err := row.Scan(
		&result.ID, &result.TenantID, &result.MarketID, &result.Currency, &result.CaseType,
		&result.DebitAccountID, &result.CreditAccountID, &result.DebitAccountRole,
		&result.CreditAccountRole, &reversesMappingID, &result.Status, &result.Reason,
		&result.CreatedBy, &result.CreatedAt, &result.DisabledAt, &result.DisabledBy, &disableReason,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingNotFound
	}
	if reversesMappingID != nil {
		result.ReversesMappingID = reversesMappingID
	}
	if disableReason != nil {
		result.DisableReason = *disableReason
	}
	return result, err
}

const financeCaseSettlementMappingColumns = `id,tenant_id,market_id,currency,case_type,
	debit_account_id,credit_account_id,debit_account_role,credit_account_role,reverses_mapping_id,
	status,reason,created_by,created_at,disabled_at,disabled_by,disable_reason`

func (s *Store) CreateFinanceCaseSettlementMapping(
	ctx context.Context,
	actor Actor,
	input FinanceCaseSettlementMappingInput,
	reason string,
) (FinanceCaseSettlementMapping, error) {
	input, err := validateFinanceCaseSettlementMappingInput(input)
	reason = strings.TrimSpace(reason)
	if err != nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		reason == "" || len(reason) > 500 {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceCaseSettlementMappingsManage); err != nil {
		return FinanceCaseSettlementMapping{}, err
	}

	var marketCurrency string
	err = tx.QueryRow(ctx, "SELECT currency FROM markets WHERE code=$1 FOR SHARE", input.MarketID).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && marketCurrency != input.Currency {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
	}
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}

	debitNormal, creditNormal, ok := financeCaseSettlementNormalBalances(input.CaseType)
	if !ok {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
	}
	var debitCurrency, debitNormalBalance string
	var debitEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT currency,normal_balance,enabled FROM ledger_accounts WHERE id=$1 FOR SHARE
	`, input.DebitAccountID).Scan(&debitCurrency, &debitNormalBalance, &debitEnabled)
	if errors.Is(err, pgx.ErrNoRows) || err == nil &&
		(debitCurrency != input.Currency || !debitEnabled || debitNormalBalance != debitNormal) {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
	}
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}

	var creditCurrency, creditNormalBalance string
	var creditEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT currency,normal_balance,enabled FROM ledger_accounts WHERE id=$1 FOR SHARE
	`, input.CreditAccountID).Scan(&creditCurrency, &creditNormalBalance, &creditEnabled)
	if errors.Is(err, pgx.ErrNoRows) || err == nil &&
		(creditCurrency != input.Currency || !creditEnabled || creditNormalBalance != creditNormal) {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
	}
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}

	if input.CaseType == FinanceCasePayoutReversal {
		original, scanErr := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
			SELECT `+financeCaseSettlementMappingColumns+`
			FROM finance_case_settlement_mappings
			WHERE id=$1 AND tenant_id=$2 FOR SHARE
		`, input.ReversesMappingID, actor.TenantID))
		if scanErr != nil || original.CaseType != FinanceCasePayout ||
			original.MarketID != input.MarketID || original.Currency != input.Currency ||
			input.DebitAccountID != original.CreditAccountID ||
			input.CreditAccountID != original.DebitAccountID ||
			input.DebitAccountRole != original.CreditAccountRole ||
			input.CreditAccountRole != original.DebitAccountRole {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
		}
	} else if input.CaseType == FinanceCaseChargebackTerminalReversal {
		original, scanErr := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
			SELECT `+financeCaseSettlementMappingColumns+`
			FROM finance_case_settlement_mappings
			WHERE id=$1 AND tenant_id=$2 FOR SHARE
		`, input.ReversesMappingID, actor.TenantID))
		if scanErr != nil || validateFinanceCaseChargebackTerminalReversalMapping(actor.TenantID, input, original) != nil {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
		}
	}

	id, err := newID()
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	result, err := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
		INSERT INTO finance_case_settlement_mappings
			(id,tenant_id,market_id,currency,case_type,debit_account_id,credit_account_id,
			 debit_account_role,credit_account_role,reverses_mapping_id,status,reason,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),'active',$11,$12)
		RETURNING `+financeCaseSettlementMappingColumns,
		id, actor.TenantID, input.MarketID, input.Currency, input.CaseType,
		input.DebitAccountID, input.CreditAccountID, input.DebitAccountRole,
		input.CreditAccountRole, input.ReversesMappingID, reason, actor.SubjectID,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			(pgErr.ConstraintName == "finance_case_settlement_mapping_one_active_key_idx" ||
				pgErr.ConstraintName == "finance_case_settlement_mapping_one_active_reversal_idx") {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingExists
		}
		return FinanceCaseSettlementMapping{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	return result, nil
}

func (s *Store) DisableFinanceCaseSettlementMapping(
	ctx context.Context,
	actor Actor,
	mappingID, reason string,
) (FinanceCaseSettlementMapping, error) {
	mappingID = strings.TrimSpace(mappingID)
	reason = strings.TrimSpace(reason)
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		mappingID == "" || reason == "" || len(reason) > 500 {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingInput
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceCaseSettlementMappingsManage); err != nil {
		return FinanceCaseSettlementMapping{}, err
	}

	before, err := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
		SELECT `+financeCaseSettlementMappingColumns+`
		FROM finance_case_settlement_mappings
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, mappingID, actor.TenantID))
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	if before.Status != "active" {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingDisabled
	}
	after, err := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
		UPDATE finance_case_settlement_mappings
		SET status='disabled',disabled_at=now(),disabled_by=$2,disable_reason=$3
		WHERE id=$1 AND tenant_id=$4
		RETURNING `+financeCaseSettlementMappingColumns,
		mappingID, actor.SubjectID, reason, actor.TenantID,
	))
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	return after, nil
}

// ResolveFinanceCaseSettlementMappingTx locks the exact mapping and both ledger
// accounts in the reconciliation transaction. originalMappingID is required
// for payout and chargeback terminal reversals; there is no fallback mapping.
func ResolveFinanceCaseSettlementMappingTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, marketID, currency, caseType, originalMappingID string,
) (FinanceCaseSettlementMapping, error) {
	tenantID = strings.TrimSpace(tenantID)
	marketID = strings.ToUpper(strings.TrimSpace(marketID))
	currency = strings.ToUpper(strings.TrimSpace(currency))
	caseType = strings.ToLower(strings.TrimSpace(caseType))
	originalMappingID = strings.TrimSpace(originalMappingID)
	if tenantID == "" || !validFinanceMarketCode(marketID) || !validCurrencyCode(currency) {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
	}
	isReversal := caseType == FinanceCasePayoutReversal || caseType == FinanceCaseChargebackTerminalReversal
	if isReversal && originalMappingID == "" || !isReversal && originalMappingID != "" {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
	}
	debitNormal, creditNormal, ok := financeCaseSettlementNormalBalances(caseType)
	if !ok {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
	}

	var marketCurrency string
	err := tx.QueryRow(ctx, "SELECT currency FROM markets WHERE code=$1 FOR SHARE", marketID).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && marketCurrency != currency {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
	}
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}

	var result FinanceCaseSettlementMapping
	var reversesMappingID, disableReason *string
	var debitCurrency, debitNormalBalance, debitAccountCode string
	var debitEnabled bool
	var creditCurrency, creditNormalBalance, creditAccountCode string
	var creditEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT m.id,m.tenant_id,m.market_id,m.currency,m.case_type,
			m.debit_account_id,m.credit_account_id,m.debit_account_role,m.credit_account_role,
			m.reverses_mapping_id,m.status,m.reason,m.created_by,m.created_at,m.disabled_at,m.disabled_by,m.disable_reason,
			d.account_code,d.currency,d.normal_balance,d.enabled,
			c.account_code,c.currency,c.normal_balance,c.enabled
		FROM finance_case_settlement_mappings m
		JOIN ledger_accounts d ON d.id=m.debit_account_id
		JOIN ledger_accounts c ON c.id=m.credit_account_id
		WHERE m.tenant_id=$1 AND m.market_id=$2 AND m.currency=$3
			AND m.case_type=$4 AND m.status='active'
			AND (($5='' AND m.reverses_mapping_id IS NULL) OR m.reverses_mapping_id=$5)
		FOR SHARE OF m,d,c
	`, tenantID, marketID, currency, caseType, originalMappingID).Scan(
		&result.ID,&result.TenantID,&result.MarketID,&result.Currency,&result.CaseType,
		&result.DebitAccountID,&result.CreditAccountID,&result.DebitAccountRole,&result.CreditAccountRole,
		&reversesMappingID,&result.Status,&result.Reason,&result.CreatedBy,&result.CreatedAt,
		&result.DisabledAt,&result.DisabledBy,&disableReason,
		&debitAccountCode,&debitCurrency,&debitNormalBalance,&debitEnabled,
		&creditAccountCode,&creditCurrency,&creditNormalBalance,&creditEnabled,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
	}
	if err != nil {
		return FinanceCaseSettlementMapping{}, err
	}
	if reversesMappingID != nil {
		result.ReversesMappingID = reversesMappingID
	}
	if disableReason != nil {
		result.DisableReason = *disableReason
	}
	result.DebitAccountCode = debitAccountCode
	result.CreditAccountCode = creditAccountCode

	if !debitEnabled || !creditEnabled || debitCurrency != currency || creditCurrency != currency ||
		debitNormalBalance != debitNormal || creditNormalBalance != creditNormal ||
		result.DebitAccountID == result.CreditAccountID {
		return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
	}
	switch caseType {
	case FinanceCasePayout:
		if result.DebitAccountRole != FinanceSettlementRoleProfessionalPayable ||
			result.CreditAccountRole != FinanceSettlementRoleCashClearing || result.ReversesMappingID != nil {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
	case FinanceCaseRefund:
		if (result.DebitAccountRole != FinanceSettlementRoleSalesReturns &&
			result.DebitAccountRole != FinanceSettlementRoleRefundExpense) ||
			result.CreditAccountRole != FinanceSettlementRoleCashClearing || result.ReversesMappingID != nil {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
	case FinanceCaseChargeback:
		if result.DebitAccountRole != FinanceSettlementRoleChargebackExpense ||
			result.CreditAccountRole != FinanceSettlementRoleCashClearing || result.ReversesMappingID != nil {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
	case FinanceCasePayoutReversal:
		if result.DebitAccountRole != FinanceSettlementRoleCashClearing ||
			result.CreditAccountRole != FinanceSettlementRoleProfessionalPayable ||
			result.ReversesMappingID == nil || *result.ReversesMappingID != originalMappingID {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
		original, originalErr := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
			SELECT `+financeCaseSettlementMappingColumns+`
			FROM finance_case_settlement_mappings
			WHERE id=$1 AND tenant_id=$2 FOR SHARE
		`, originalMappingID, tenantID))
		if originalErr != nil || original.CaseType != FinanceCasePayout ||
			original.MarketID != marketID || original.Currency != currency ||
			result.DebitAccountID != original.CreditAccountID ||
			result.CreditAccountID != original.DebitAccountID ||
			result.DebitAccountRole != original.CreditAccountRole ||
			result.CreditAccountRole != original.DebitAccountRole {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
	}
	case FinanceCaseChargebackTerminalReversal:
		if result.DebitAccountRole != FinanceSettlementRoleCashClearing ||
			result.CreditAccountRole != FinanceSettlementRoleChargebackExpense ||
			result.ReversesMappingID == nil || *result.ReversesMappingID != originalMappingID {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
		original, originalErr := scanFinanceCaseSettlementMapping(tx.QueryRow(ctx, `
			SELECT `+financeCaseSettlementMappingColumns+`
			FROM finance_case_settlement_mappings
			WHERE id=$1 AND tenant_id=$2 FOR SHARE
		`, originalMappingID, tenantID))
		input := FinanceCaseSettlementMappingInput{
			MarketID: marketID, Currency: currency, CaseType: caseType,
			DebitAccountID: result.DebitAccountID, CreditAccountID: result.CreditAccountID,
			DebitAccountRole: result.DebitAccountRole, CreditAccountRole: result.CreditAccountRole,
			ReversesMappingID: originalMappingID,
		}
		if originalErr != nil || validateFinanceCaseChargebackTerminalReversalMapping(tenantID, input, original) != nil {
			return FinanceCaseSettlementMapping{}, ErrFinanceCaseSettlementMappingUnavailable
		}
	}
	return result, nil
}
