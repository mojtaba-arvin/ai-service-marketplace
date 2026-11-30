package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrFinanceLedgerAccountMappingInput = errors.New("invalid finance ledger account mapping input")
	ErrFinanceLedgerAccountMappingNotFound = errors.New("finance ledger account mapping not found")
	ErrFinanceLedgerAccountMappingExists = errors.New("active finance ledger account mapping already exists")
	ErrFinanceLedgerAccountMappingDisabled = errors.New("finance ledger account mapping is already disabled")
	ErrFinanceLedgerAccountMappingUnavailable = errors.New("finance ledger account mapping is missing, stale or ambiguous")
)

type FinanceLedgerAccountMapping struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	Kind string `json:"kind"`
	ValueClass string `json:"value_class"`
	DebitAccountCode string `json:"debit_account_code"`
	CreditAccountCode string `json:"credit_account_code"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	CreatedBy string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
	DisabledBy *string `json:"disabled_by_identity_id,omitempty"`
	DisableReason string `json:"disable_reason,omitempty"`
}

type FinanceLedgerAccountMappingInput struct {
	MarketID string `json:"market_id"`
	Currency string `json:"currency"`
	Kind string `json:"kind"`
	ValueClass string `json:"value_class"`
	DebitAccountCode string `json:"debit_account_code"`
	CreditAccountCode string `json:"credit_account_code"`
}

func validFinanceLedgerMappingKind(kind string) bool {
	switch kind {
	case "commission", "reward", "penalty", "coupon", "credit":
		return true
	default:
		return false
	}
}

func scanFinanceLedgerAccountMapping(row pgx.Row) (FinanceLedgerAccountMapping, error) {
	var result FinanceLedgerAccountMapping
	var disabledReason *string
	err := row.Scan(&result.ID, &result.TenantID, &result.MarketID, &result.Currency,
		&result.Kind, &result.ValueClass, &result.DebitAccountCode, &result.CreditAccountCode,
		&result.Status, &result.Reason, &result.CreatedBy, &result.CreatedAt,
		&result.DisabledAt, &result.DisabledBy, &disabledReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingNotFound
	}
	if disabledReason != nil {
		result.DisableReason = *disabledReason
	}
	return result, err
}

func financeLedgerMappingState(mapping FinanceLedgerAccountMapping) map[string]any {
	return map[string]any{
		"id": mapping.ID, "tenant_id": mapping.TenantID, "market_id": mapping.MarketID,
		"currency": mapping.Currency, "kind": mapping.Kind, "value_class": mapping.ValueClass,
		"debit_account_code": mapping.DebitAccountCode, "credit_account_code": mapping.CreditAccountCode,
		"status": mapping.Status, "reason": mapping.Reason, "created_by": mapping.CreatedBy,
		"created_at": mapping.CreatedAt, "disabled_at": mapping.DisabledAt,
		"disabled_by": mapping.DisabledBy, "disable_reason": mapping.DisableReason,
	}
}

func validateFinanceLedgerMappingInput(input FinanceLedgerAccountMappingInput) (FinanceLedgerAccountMappingInput, error) {
	input.MarketID = strings.ToUpper(strings.TrimSpace(input.MarketID))
	input.Currency = strings.ToUpper(strings.TrimSpace(input.Currency))
	input.Kind = strings.ToLower(strings.TrimSpace(input.Kind))
	input.ValueClass = strings.ToLower(strings.TrimSpace(input.ValueClass))
	input.DebitAccountCode = strings.TrimSpace(input.DebitAccountCode)
	input.CreditAccountCode = strings.TrimSpace(input.CreditAccountCode)
	if len(input.MarketID) < 2 || len(input.MarketID) > 8 ||
		!validCurrencyCode(input.Currency) || !validFinanceLedgerMappingKind(input.Kind) ||
		input.ValueClass != "cash" || !ledgerAccountCodePattern.MatchString(input.DebitAccountCode) ||
		!ledgerAccountCodePattern.MatchString(input.CreditAccountCode) ||
		input.DebitAccountCode == input.CreditAccountCode {
		return FinanceLedgerAccountMappingInput{}, ErrFinanceLedgerAccountMappingInput
	}
	return input, nil
}

func validCurrencyCode(currency string) bool {
	if len(currency) != 3 {
		return false
	}
	for _, c := range currency {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}

func (s *Store) CreateFinanceLedgerAccountMapping(
	ctx context.Context,
	actor Actor,
	input FinanceLedgerAccountMappingInput,
	reason string,
) (FinanceLedgerAccountMapping, error) {
	input, err := validateFinanceLedgerMappingInput(input)
	reason = strings.TrimSpace(reason)
	if err != nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		reason == "" || len(reason) > 500 {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingInput
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceAccountsManage); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}

	var marketCurrency string
	err = tx.QueryRow(ctx, "SELECT currency FROM markets WHERE code=$1 FOR SHARE", input.MarketID).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && marketCurrency != input.Currency {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingInput
	}
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}

	var debitCurrency, debitNormalBalance string
	var debitEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT currency,normal_balance,enabled FROM ledger_accounts
		WHERE account_code=$1 AND currency=$2 FOR SHARE
	`, input.DebitAccountCode, input.Currency).Scan(&debitCurrency, &debitNormalBalance, &debitEnabled)
	if errors.Is(err, pgx.ErrNoRows) || err == nil &&
		(debitCurrency != input.Currency || !debitEnabled || debitNormalBalance != "debit") {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingInput
	}
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}

	var creditCurrency, creditNormalBalance string
	var creditEnabled bool
	err = tx.QueryRow(ctx, `
		SELECT currency,normal_balance,enabled FROM ledger_accounts
		WHERE account_code=$1 AND currency=$2 FOR SHARE
	`, input.CreditAccountCode, input.Currency).Scan(&creditCurrency, &creditNormalBalance, &creditEnabled)
	if errors.Is(err, pgx.ErrNoRows) || err == nil &&
		(creditCurrency != input.Currency || !creditEnabled || creditNormalBalance != "credit") {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingInput
	}
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}

	id, err := newID()
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	result, err := scanFinanceLedgerAccountMapping(tx.QueryRow(ctx, `
		INSERT INTO finance_ledger_account_mappings
			(id,tenant_id,market_id,currency,kind,value_class,debit_account_code,credit_account_code,
			 status,reason,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,'active',$9,$10)
		RETURNING id,tenant_id,market_id,currency,kind,value_class,debit_account_code,credit_account_code,
			status,reason,created_by,created_at,disabled_at,disabled_by,disable_reason
	`, id, actor.TenantID, input.MarketID, input.Currency, input.Kind, input.ValueClass,
		input.DebitAccountCode, input.CreditAccountCode, reason, actor.SubjectID))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			pgErr.ConstraintName == "finance_ledger_account_mapping_one_active_key_idx" {
			return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingExists
		}
		return FinanceLedgerAccountMapping{}, err
	}

	after, err := json.Marshal(financeLedgerMappingState(result))
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	eventID, err := newID()
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO finance_ledger_account_mapping_events
			(id,mapping_id,tenant_id,actor_identity_id,event_type,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,'created',$5,'{}'::jsonb,$6::jsonb)
	`, eventID, result.ID, result.TenantID, actor.SubjectID, reason, after); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	return result, nil
}

func (s *Store) DisableFinanceLedgerAccountMapping(
	ctx context.Context,
	actor Actor,
	mappingID, reason string,
) (FinanceLedgerAccountMapping, error) {
	mappingID = strings.TrimSpace(mappingID)
	reason = strings.TrimSpace(reason)
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		mappingID == "" || reason == "" || len(reason) > 500 {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceAccountsManage); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}

	before, err := scanFinanceLedgerAccountMapping(tx.QueryRow(ctx, `
		SELECT id,tenant_id,market_id,currency,kind,value_class,debit_account_code,credit_account_code,
			status,reason,created_by,created_at,disabled_at,disabled_by,disable_reason
		FROM finance_ledger_account_mappings
		WHERE id=$1 AND tenant_id=$2 FOR UPDATE
	`, mappingID, actor.TenantID))
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if before.Status != "active" {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingDisabled
	}
	after, err := scanFinanceLedgerAccountMapping(tx.QueryRow(ctx, `
		UPDATE finance_ledger_account_mappings
		SET status='disabled',disabled_at=now(),disabled_by=$2,disable_reason=$3
		WHERE id=$1 AND tenant_id=$4
		RETURNING id,tenant_id,market_id,currency,kind,value_class,debit_account_code,credit_account_code,
			status,reason,created_by,created_at,disabled_at,disabled_by,disable_reason
	`, mappingID, actor.SubjectID, reason, actor.TenantID))
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	beforeJSON, err := json.Marshal(financeLedgerMappingState(before))
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	afterJSON, err := json.Marshal(financeLedgerMappingState(after))
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	eventID, err := newID()
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO finance_ledger_account_mapping_events
			(id,mapping_id,tenant_id,actor_identity_id,event_type,reason,before_state,after_state)
		VALUES($1,$2,$3,$4,'disabled',$5,$6::jsonb,$7::jsonb)
	`, eventID, after.ID, after.TenantID, actor.SubjectID, reason, beforeJSON, afterJSON); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	return after, nil
}

// ResolveFinanceLedgerAccountMappingTx is intended for #597 to call inside the
// same transaction as the cash application and journal write. FOR SHARE keeps
// the mapping and both account rows stable against disablement during use.
func ResolveFinanceLedgerAccountMappingTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, marketID, currency, kind, valueClass string,
) (FinanceLedgerAccountMapping, error) {
	tenantID = strings.TrimSpace(tenantID)
	marketID = strings.ToUpper(strings.TrimSpace(marketID))
	currency = strings.ToUpper(strings.TrimSpace(currency))
	kind = strings.ToLower(strings.TrimSpace(kind))
	valueClass = strings.ToLower(strings.TrimSpace(valueClass))
	if tenantID == "" || marketID == "" || !validCurrencyCode(currency) ||
		!validFinanceLedgerMappingKind(kind) || valueClass != "cash" {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingUnavailable
	}
	rows, err := tx.Query(ctx, `
		SELECT m.id,m.tenant_id,m.market_id,m.currency,m.kind,m.value_class,
			m.debit_account_code,m.credit_account_code,m.status,m.reason,m.created_by,m.created_at,
			m.disabled_at,m.disabled_by,m.disable_reason,
			d.enabled,d.normal_balance,c.enabled,c.normal_balance
		FROM finance_ledger_account_mappings m
		JOIN ledger_accounts d ON d.account_code=m.debit_account_code AND d.currency=m.currency
		JOIN ledger_accounts c ON c.account_code=m.credit_account_code AND c.currency=m.currency
		WHERE m.tenant_id=$1 AND m.market_id=$2 AND m.currency=$3 AND m.kind=$4
			AND m.value_class=$5 AND m.status='active'
		FOR SHARE OF m,d,c
	`, tenantID, marketID, currency, kind, valueClass)
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	defer rows.Close()
	var result FinanceLedgerAccountMapping
	count := 0
	var debitEnabled, creditEnabled bool
	var debitNormalBalance, creditNormalBalance string
	var disabledReason *string
	for rows.Next() {
		count++
		if count > 1 {
			return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingUnavailable
		}
		if err = rows.Scan(&result.ID, &result.TenantID, &result.MarketID, &result.Currency,
			&result.Kind, &result.ValueClass, &result.DebitAccountCode, &result.CreditAccountCode,
			&result.Status, &result.Reason, &result.CreatedBy, &result.CreatedAt,
			&result.DisabledAt, &result.DisabledBy, &disabledReason,
			&debitEnabled, &debitNormalBalance, &creditEnabled, &creditNormalBalance); err != nil {
			return FinanceLedgerAccountMapping{}, err
		}
	}
	if err = rows.Err(); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if disabledReason != nil {
		result.DisableReason = *disabledReason
	}
	if count != 1 || !debitEnabled || !creditEnabled ||
		debitNormalBalance != "debit" || creditNormalBalance != "credit" ||
		result.DebitAccountCode == result.CreditAccountCode {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingUnavailable
	}
	var marketCurrency string
	err = tx.QueryRow(ctx, "SELECT currency FROM markets WHERE code=$1 FOR SHARE", marketID).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && marketCurrency != currency {
		return FinanceLedgerAccountMapping{}, ErrFinanceLedgerAccountMappingUnavailable
	}
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	return result, nil
}

func (s *Store) ResolveFinanceLedgerAccountMapping(
	ctx context.Context,
	tenantID, marketID, currency, kind, valueClass string,
) (FinanceLedgerAccountMapping, error) {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	defer tx.Rollback(ctx)
	result, err := ResolveFinanceLedgerAccountMappingTx(ctx, tx, tenantID, marketID, currency, kind, valueClass)
	if err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return FinanceLedgerAccountMapping{}, err
	}
	return result, nil
}
