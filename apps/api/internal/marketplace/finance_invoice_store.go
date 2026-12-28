package marketplace

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrInvoiceNotFound = errors.New("invoice snapshot not found")
var ErrInvoiceCorrectionConflict = errors.New("invoice correction version changed concurrently")

// CreateInvoiceTaxRuleRevision stores only an explicitly approved adopter
// revision. PostgreSQL enforces sequential versions, non-overlapping effective
// windows, dual control and append-only history.
func (s *Store) CreateInvoiceTaxRuleRevision(ctx context.Context, actor Actor, tenantID string, rule InvoiceTaxRule) error {
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" || tenantID != actor.TenantID || actor.Role != RoleOperator ||
		rule.Version > int64(1<<31-1) || validateInvoiceTaxRule(rule) != nil {
		return ErrInvoiceTaxConfigurationInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: tenantID}, ActionFinanceTaxConfigManage); err != nil {
		return err
	}
	if rule.ApprovedBy == actor.SubjectID {
		return ErrInvoiceTaxConfigurationInvalid
	}
	approver := Actor{SubjectID: rule.ApprovedBy, TenantID: tenantID, Role: RoleOperator}
	if err = authorizeOperatorTx(ctx, tx, approver, Resource{TenantID: tenantID}, ActionFinanceTaxConfigApprove); err != nil {
		return ErrInvoiceTaxConfigurationInvalid
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO finance_invoice_tax_rule_revisions
			(id,tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,
			 version,rate_numerator,rate_denominator,rounding_mode,effective_from,effective_until,
			 approved_by,approval_reference,approved_at,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
	`, rule.ID, tenantID, rule.MarketID, rule.JurisdictionCode, rule.TaxCategory,
		rule.ComponentCode, rule.Currency, rule.Version, rule.RateNumerator, rule.RateDenominator,
		string(rule.RoundingMode), rule.EffectiveFrom.UTC(), nullableInvoiceTime(rule.EffectiveUntil),
		rule.ApprovedBy, rule.ApprovalReference, rule.ApprovedAt.UTC(), actor.SubjectID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ResolveInvoiceTaxRules performs exact-key, effective-time resolution. It
// never falls back to another market, jurisdiction, category, component or
// currency and requires an explicit issue/correction grant.
func (s *Store) ResolveInvoiceTaxRules(ctx context.Context, actor Actor, inputs []InvoiceTaxInput, forCorrection bool) ([]InvoiceTaxRule, error) {
	if actor.Role != RoleOperator || len(inputs) == 0 || len(inputs) > 100 {
		return nil, ErrInvoiceTaxConfigurationInvalid
	}
	action := ActionFinanceInvoiceIssue
	if forCorrection {
		action = ActionFinanceInvoiceCorrect
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, action); err != nil {
		return nil, err
	}
	rules, err := resolveInvoiceTaxRulesTx(ctx, tx, actor.TenantID, inputs)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return rules, nil
}

func resolveInvoiceTaxRulesTx(ctx context.Context, tx pgx.Tx, tenantID string, inputs []InvoiceTaxInput) ([]InvoiceTaxRule, error) {
	if len(inputs) == 0 || len(inputs) > 100 {
		return nil, ErrInvoiceTaxConfigurationInvalid
	}
	rules := make([]InvoiceTaxRule, 0, len(inputs))
	for _, input := range inputs {
		if strings.TrimSpace(input.MarketID) == "" || strings.TrimSpace(input.JurisdictionCode) == "" ||
			strings.TrimSpace(input.TaxCategory) == "" || strings.TrimSpace(input.ComponentCode) == "" ||
			input.CalculatedAt.IsZero() || ValidateAmount(1, input.Currency) != nil {
			return nil, ErrInvoiceTaxConfigurationInvalid
		}
		rows, err := tx.Query(ctx, `
			SELECT id,version,market_code,jurisdiction_code,tax_category,component_code,currency,
			       rate_numerator,rate_denominator,rounding_mode,effective_from,effective_until,
			       approved_by,approval_reference,approved_at
			FROM finance_invoice_tax_rule_revisions
			WHERE tenant_id=$1 AND market_code=$2 AND jurisdiction_code=$3
			  AND tax_category=$4 AND component_code=$5 AND currency=$6
			  AND effective_from<=$7 AND (effective_until IS NULL OR effective_until>$7)
			  AND approved_at<=$7
			ORDER BY version DESC
			LIMIT 2
			FOR SHARE
		`, tenantID, input.MarketID, input.JurisdictionCode, input.TaxCategory,
			input.ComponentCode, input.Currency, input.CalculatedAt.UTC())
		if err != nil {
			return nil, err
		}
		matches := make([]InvoiceTaxRule, 0, 2)
		for rows.Next() {
			var rule InvoiceTaxRule
			var rounding string
			if err = rows.Scan(&rule.ID, &rule.Version, &rule.MarketID, &rule.JurisdictionCode,
				&rule.TaxCategory, &rule.ComponentCode, &rule.Currency, &rule.RateNumerator,
				&rule.RateDenominator, &rounding, &rule.EffectiveFrom, &rule.EffectiveUntil,
				&rule.ApprovedBy, &rule.ApprovalReference, &rule.ApprovedAt); err != nil {
				rows.Close()
				return nil, err
			}
			rule.RoundingMode = InvoiceRoundingMode(rounding)
			matches = append(matches, rule)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(matches) == 0 {
			return nil, ErrInvoiceTaxConfigurationMissing
		}
		if len(matches) != 1 {
			return nil, ErrInvoiceTaxConfigurationAmbiguous
		}
		rules = append(rules, matches[0])
	}
	return rules, nil
}

func (s *Store) resolveProfessionalInvoiceTaxRules(ctx context.Context, actor Actor, input InvoiceBuildInput) ([]InvoiceTaxRule, error) {
	if actor.Role != RoleProfessional || actor.SubjectID == "" || actor.TenantID == "" ||
		input.Source.TenantID != actor.TenantID {
		return nil, ErrForbidden
	}
	if input.Source.OrderID == "" || len(input.TaxInputs) == 0 || len(input.TaxInputs) > 100 {
		return nil, ErrInvoiceTaxConfigurationInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var customerID, priceVersionID, orderCurrency, orderMarket string
	var orderAmount int64
	err = tx.QueryRow(ctx, `
		SELECT o.customer_id,o.price_version_id,o.amount_minor,o.currency,o.country_code::text
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$3 AND p.tenant_id=o.tenant_id
		WHERE o.id=$1 AND o.tenant_id=$2
		  AND p.active=true AND p.verified_at IS NOT NULL
		FOR UPDATE OF o,p
	`, input.Source.OrderID, actor.TenantID, actor.SubjectID).Scan(
		&customerID, &priceVersionID, &orderAmount, &orderCurrency, &orderMarket)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	if customerID != input.Source.CustomerReference || priceVersionID != input.Source.PriceVersionID ||
		orderAmount != input.Source.OrderAmountMinor || orderCurrency != input.Source.OrderCurrency {
		return nil, ErrInvoiceSourceMismatch
	}
	for _, taxInput := range input.TaxInputs {
		if taxInput.MarketID != orderMarket || taxInput.Currency != orderCurrency ||
			taxInput.TaxableMinor > orderAmount {
			return nil, ErrInvoiceTaxConfigurationInvalid
		}
	}
	rules, err := resolveInvoiceTaxRulesTx(ctx, tx, actor.TenantID, input.TaxInputs)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return rules, nil
}

// CreateInvoiceSnapshot atomically authorizes, verifies source attribution,
// writes the immutable invoice snapshot and all provenance children. The
// payment operation and attribution journal must be the exact source capture.
func (s *Store) CreateInvoiceSnapshot(
	ctx context.Context,
	actor Actor,
	input InvoiceBuildInput,
	sourceAttributionID string,
	paymentOperationID string,
	sourceJournalID string,
) (InvoiceRecord, error) {
	return s.createInvoiceSnapshot(ctx, actor, input, sourceAttributionID, paymentOperationID, sourceJournalID, false)
}

// CreateProfessionalInvoiceRequest uses the same Finance-owned immutable
// snapshot and audit path as operator issuance, but authorizes only the
// professional currently assigned to the exact source order. It never grants
// tenant-wide invoice permissions and does not permit corrections.
func (s *Store) CreateProfessionalInvoiceRequest(
	ctx context.Context,
	actor Actor,
	input InvoiceBuildInput,
	sourceAttributionID string,
	paymentOperationID string,
	sourceJournalID string,
) (InvoiceRecord, error) {
	if actor.Role != RoleProfessional || strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" {
		return InvoiceRecord{}, ErrForbidden
	}
	if input.CorrectionOfID != "" || input.Version != 1 || input.FinancialCorrection {
		return InvoiceRecord{}, ErrForbidden
	}
	if len(input.TaxInputs) == 0 {
		return InvoiceRecord{}, ErrInvoiceTaxConfigurationMissing
	}
	// Professionals cannot choose an effective date to select a historical or
	// future tax rule. Finance stamps the request and tax calculation itself.
	issuedAt := time.Now().UTC()
	input.IssuedAt = issuedAt
	for i := range input.TaxInputs {
		input.TaxInputs[i].CalculatedAt = issuedAt
	}
	if len(input.TaxRules) != 0 {
		return InvoiceRecord{}, ErrInvoiceTaxConfigurationInvalid
	}
	rules, err := s.resolveProfessionalInvoiceTaxRules(ctx, actor, input)
	if err != nil {
		return InvoiceRecord{}, err
	}
	input.TaxRules = rules
	return s.createInvoiceSnapshot(ctx, actor, input, sourceAttributionID, paymentOperationID, sourceJournalID, true)
}

// invoiceSourceForProfessional derives the invoice source only for the
// active, verified professional currently assigned to the exact order. The
// subsequent CreateProfessionalInvoiceRequest call rechecks assignment and
// source invariants in its own transaction before persisting the snapshot.
func (s *Store) invoiceSourceForProfessional(
	ctx context.Context,
	actor Actor,
	orderID string,
) (InvoiceSourceSnapshot, string, string, string, string, error) {
	orderID = strings.TrimSpace(orderID)
	if actor.Role != RoleProfessional || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" || orderID == "" {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleProfessional); err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}

	var customerID, priceVersionID, orderCurrency, marketCode string
	var priceCurrency, serviceCode string
	var orderAmount, priceAmount int64
	err = tx.QueryRow(ctx, `
		SELECT o.customer_id,o.price_version_id,o.amount_minor,o.currency,o.country_code::text,
		       v.amount_minor,v.currency,m.service_code
		FROM orders o
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.identity_id=$3 AND p.tenant_id=o.tenant_id
		 AND p.active=true AND p.verified_at IS NOT NULL
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		WHERE o.id=$1 AND o.tenant_id=$2
		FOR SHARE OF o,p,v,m
	`, orderID, actor.TenantID, actor.SubjectID).Scan(
		&customerID, &priceVersionID, &orderAmount, &orderCurrency, &marketCode,
		&priceAmount, &priceCurrency, &serviceCode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrForbidden
	}
	if err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}

	var attributionID, paymentOperationID, journalID, attributionCurrency, attributionMarket string
	var attributedAmount int64
	err = tx.QueryRow(ctx, `
		SELECT id,operation_id,journal_id,amount_minor,currency,market_code
		FROM payment_order_attributions
		WHERE tenant_id=$1 AND order_id=$2
		FOR SHARE
	`, actor.TenantID, orderID).Scan(
		&attributionID, &paymentOperationID, &journalID, &attributedAmount,
		&attributionCurrency, &attributionMarket,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrInvoiceSourceMismatch
	}
	if err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	if customerID == "" || priceVersionID == "" || serviceCode == "" || marketCode == "" ||
		orderAmount <= 0 || orderAmount != priceAmount || orderAmount != attributedAmount ||
		orderCurrency != priceCurrency || orderCurrency != attributionCurrency ||
		marketCode != attributionMarket || attributionID == "" || paymentOperationID == "" || journalID == "" {
		return InvoiceSourceSnapshot{}, "", "", "", "", ErrInvoiceSourceMismatch
	}
	if err = tx.Commit(ctx); err != nil {
		return InvoiceSourceSnapshot{}, "", "", "", "", err
	}
	source := InvoiceSourceSnapshot{
		TenantID: actor.TenantID, CustomerReference: customerID, OrderID: orderID,
		PriceVersionID: priceVersionID, OrderAmountMinor: orderAmount, OrderCurrency: orderCurrency,
		PriceAmountMinor: priceAmount, PriceCurrency: priceCurrency,
		LedgerBillableAmountMinor: attributedAmount, LedgerCurrency: attributionCurrency,
		LedgerSemantics: InvoiceLedgerSemanticsVerifiedOrderCaptureBillable,
		LedgerJournalIDs: []string{journalID}, PaymentOperationIDs: []string{paymentOperationID},
		Lines: []InvoiceLineInput{{
			SourceLineID: priceVersionID, Position: 0, Description: serviceCode,
			Quantity: 1, UnitMinor: priceAmount, Currency: priceCurrency,
		}},
	}
	return source, marketCode, attributionID, paymentOperationID, journalID, nil
}

func (s *Store) createInvoiceSnapshot(
	ctx context.Context,
	actor Actor,
	input InvoiceBuildInput,
	sourceAttributionID string,
	paymentOperationID string,
	sourceJournalID string,
	professionalRequest bool,
) (InvoiceRecord, error) {
	record, err := BuildInvoiceRecord(input)
	if err != nil {
		return InvoiceRecord{}, err
	}
	sourceAttributionID = strings.TrimSpace(sourceAttributionID)
	paymentOperationID = strings.TrimSpace(paymentOperationID)
	sourceJournalID = strings.TrimSpace(sourceJournalID)
	if (professionalRequest && actor.Role != RoleProfessional) ||
		(!professionalRequest && actor.Role != RoleOperator) ||
		actor.SubjectID == "" || actor.TenantID == "" || record.TenantID != actor.TenantID {
		return InvoiceRecord{}, ErrForbidden
	}
	if professionalRequest && (record.CorrectionOfID != "" || record.Version != 1 || record.FinancialCorrection) {
		return InvoiceRecord{}, ErrForbidden
	}
	if record.Version > int64(1<<31-1) || sourceAttributionID == "" ||
		paymentOperationID == "" || sourceJournalID == "" ||
		len(record.PaymentOperationIDs) != 1 || record.PaymentOperationIDs[0] != paymentOperationID ||
		len(record.LedgerJournalIDs) != 1 || record.LedgerJournalIDs[0] != sourceJournalID ||
		len(record.TaxComponents) == 0 {
		return InvoiceRecord{}, ErrInvoiceSourceMismatch
	}
	marketCode := record.TaxComponents[0].MarketID
	if marketCode == "" {
		return InvoiceRecord{}, ErrInvoiceTaxConfigurationInvalid
	}
	for _, component := range record.TaxComponents {
		if component.MarketID != marketCode || component.Currency != record.Currency {
			return InvoiceRecord{}, ErrInvoiceSourceMismatch
		}
	}
	requestHash, err := hex.DecodeString(record.RequestHash)
	if err != nil || len(requestHash) != 32 {
		return InvoiceRecord{}, ErrInvoiceInvalid
	}
	action := ActionFinanceInvoiceIssue
	if record.CorrectionOfID != "" {
		action = ActionFinanceInvoiceCorrect
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InvoiceRecord{}, err
	}
	defer tx.Rollback(ctx)
	if professionalRequest {
		var customerID, priceVersionID, orderCurrency, orderMarket string
		var orderAmount int64
		err = tx.QueryRow(ctx, `
			SELECT o.customer_id,o.price_version_id,o.amount_minor,o.currency,o.country_code::text
			FROM orders o
			JOIN provider_profiles p
			  ON p.id=o.assigned_provider_id AND p.identity_id=$3 AND p.tenant_id=o.tenant_id
			WHERE o.id=$1 AND o.tenant_id=$2
			  AND p.active=true AND p.verified_at IS NOT NULL
			FOR UPDATE OF o,p
		`, record.SourceOrderID, record.TenantID, actor.SubjectID).Scan(
			&customerID, &priceVersionID, &orderAmount, &orderCurrency, &orderMarket)
		if errors.Is(err, pgx.ErrNoRows) {
			return InvoiceRecord{}, ErrForbidden
		}
		if err != nil {
			return InvoiceRecord{}, err
		}
		if customerID != record.CustomerReference || priceVersionID != record.PriceVersionID ||
			orderAmount != record.SubtotalMinor || orderCurrency != record.Currency || orderMarket != marketCode {
			return InvoiceRecord{}, ErrInvoiceSourceMismatch
		}
	} else if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: record.TenantID}, action); err != nil {
		return InvoiceRecord{}, err
	}
	lockKey := record.TenantID + "|" + record.IssuerReference + "|" + record.IdempotencyKey
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", lockKey); err != nil {
		return InvoiceRecord{}, err
	}
	var existingID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM finance_invoices
		WHERE tenant_id=$1 AND created_by=$2 AND idempotency_key=$3
		FOR SHARE
	`, record.TenantID, actor.SubjectID, record.IdempotencyKey).Scan(&existingID)
	if err == nil {
		existing, loadErr := getInvoiceSnapshotTx(ctx, tx, record.TenantID, existingID)
		if loadErr != nil {
			return InvoiceRecord{}, loadErr
		}
		if CheckInvoiceIdempotency(existing, record) != nil {
			return InvoiceRecord{}, ErrInvoiceIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return InvoiceRecord{}, err
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return InvoiceRecord{}, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO finance_invoices
			(id,tenant_id,order_id,customer_identity_id,price_version_id,market_code,
			 source_attribution_id,source_payment_operation_id,source_journal_id,currency,
			 version,issuer_reference,subtotal_minor,tax_total_minor,total_minor,ledger_semantics,
			 idempotency_key,request_hash,correction_of_id,correction_reason,financial_correction,
			 created_by,issued_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,
			$17,$18,$19,$20,$21,$22,$23)
	`, record.ID, record.TenantID, record.SourceOrderID, record.CustomerReference,
		record.PriceVersionID, marketCode, sourceAttributionID, paymentOperationID,
		sourceJournalID, record.Currency, record.Version, record.IssuerReference,
		record.SubtotalMinor, record.TaxTotalMinor, record.TotalMinor, record.LedgerSemantics,
		record.IdempotencyKey, requestHash, nullableInvoiceString(record.CorrectionOfID),
		record.CorrectionReason, record.FinancialCorrection, actor.SubjectID, record.IssuedAt.UTC())
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch pgErr.ConstraintName {
			case "finance_invoices_tenant_id_order_id_version_key":
				return InvoiceRecord{}, ErrInvoiceCorrectionConflict
			case "finance_invoices_tenant_id_issuer_reference_idempotency_key_key":
				return InvoiceRecord{}, ErrInvoiceIdempotencyConflict
			}
		}
		return InvoiceRecord{}, err
	}

	for _, journalID := range record.LedgerJournalIDs {
		_, err = tx.Exec(ctx, `
			INSERT INTO finance_invoice_source_journals
				(id,invoice_id,tenant_id,journal_id,is_attribution_source)
			VALUES($1,$2,$3,$4,$5)
		`, invoiceSourceJournalID(record.ID, journalID), record.ID, record.TenantID,
			journalID, journalID == sourceJournalID)
		if err != nil {
			return InvoiceRecord{}, err
		}
	}
	for _, line := range record.Lines {
		_, err = tx.Exec(ctx, `
			INSERT INTO finance_invoice_lines
				(id,invoice_id,tenant_id,source_line_id,position,description,quantity,unit_minor,line_minor,currency)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		`, invoiceLineID(record.ID, line.SourceLineID), record.ID, record.TenantID,
			line.SourceLineID, line.Position, line.Description, line.Quantity, line.UnitMinor,
			line.LineMinor, line.Currency)
		if err != nil {
			return InvoiceRecord{}, err
		}
	}
	for _, component := range record.TaxComponents {
		_, err = tx.Exec(ctx, `
			INSERT INTO finance_invoice_tax_components
				(id,invoice_id,tenant_id,tax_rule_revision_id,market_code,jurisdiction_code,
				 tax_category,component_code,currency,rule_version,taxable_minor,rate_numerator,
				 rate_denominator,rounding_mode,effective_from,effective_until,approved_by,
				 approval_reference,approved_at,tax_minor,calculated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
		`, invoiceTaxComponentID(record.ID, component.ComponentCode), record.ID, record.TenantID,
			component.RuleID, component.MarketID, component.JurisdictionCode, component.TaxCategory,
			component.ComponentCode, component.Currency, component.RuleVersion, component.TaxableMinor,
			component.RateNumerator, component.RateDenominator, string(component.RoundingMode),
			component.EffectiveFrom.UTC(), nullableInvoiceTime(component.EffectiveUntil),
			component.ApprovedBy, component.ApprovalReference, component.ApprovedAt.UTC(),
			component.TaxMinor, component.CalculatedAt.UTC())
		if err != nil {
			return InvoiceRecord{}, err
		}
	}
	for _, journalID := range record.CompensatingJournalIDs {
		var currency string
		if err = tx.QueryRow(ctx, "SELECT currency FROM ledger_journals WHERE id=$1 FOR SHARE", journalID).Scan(&currency); err != nil {
			return InvoiceRecord{}, err
		}
		var debitTotal, creditTotal int64
		if err = tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(amount_minor) FILTER(WHERE side='debit'),0)::bigint,
			       COALESCE(SUM(amount_minor) FILTER(WHERE side='credit'),0)::bigint
			FROM ledger_entries WHERE journal_id=$1
		`, journalID).Scan(&debitTotal, &creditTotal); err != nil {
			return InvoiceRecord{}, err
		}
		if debitTotal <= 0 || debitTotal != creditTotal || currency != record.Currency {
			return InvoiceRecord{}, ErrInvoiceSourceMismatch
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO finance_invoice_correction_journals
				(id,invoice_id,tenant_id,journal_id,amount_minor,currency)
			VALUES($1,$2,$3,$4,$5,$6)
		`, invoiceCorrectionJournalID(record.ID, journalID), record.ID, record.TenantID,
			journalID, debitTotal, currency)
		if err != nil {
			return InvoiceRecord{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return InvoiceRecord{}, err
	}
	return record, nil
}

// GetInvoiceSnapshot returns a tenant-scoped immutable snapshot to an operator
// with an explicit read grant.
func (s *Store) GetInvoiceSnapshot(ctx context.Context, actor Actor, invoiceID string) (InvoiceRecord, error) {
	if actor.Role != RoleOperator || actor.TenantID == "" || strings.TrimSpace(invoiceID) == "" {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InvoiceRecord{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceInvoiceRead); err != nil {
		return InvoiceRecord{}, err
	}
	record, err := getInvoiceSnapshotTx(ctx, tx, actor.TenantID, invoiceID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return InvoiceRecord{}, err
	}
	return record, nil
}

// GetProfessionalInvoiceSnapshot returns a snapshot only while the
// authenticated professional remains active, verified, and assigned to the
// exact source order. Cross-tenant and unassigned IDs are indistinguishable
// from missing invoices.
func (s *Store) GetProfessionalInvoiceSnapshot(ctx context.Context, actor Actor, invoiceID string) (InvoiceRecord, error) {
	if actor.Role != RoleProfessional || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(invoiceID) == "" {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InvoiceRecord{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleProfessional); err != nil {
		return InvoiceRecord{}, err
	}
	var matchedID string
	err = tx.QueryRow(ctx, `
		SELECT f.id
		FROM finance_invoices f
		JOIN orders o ON o.id=f.order_id AND o.tenant_id=f.tenant_id
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.tenant_id=o.tenant_id
		 AND p.identity_id=$3 AND p.active=true AND p.verified_at IS NOT NULL
		WHERE f.id=$1 AND f.tenant_id=$2
		FOR SHARE OF f,o,p
	`, invoiceID, actor.TenantID, actor.SubjectID).Scan(&matchedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	if err != nil {
		return InvoiceRecord{}, err
	}
	record, err := getInvoiceSnapshotTx(ctx, tx, actor.TenantID, matchedID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return InvoiceRecord{}, err
	}
	return record, nil
}

// ListProfessionalInvoiceSnapshots returns all immutable versions and linked
// corrections for orders currently assigned to the active, verified
// professional. It never grants tenant-wide Finance invoice visibility.
func (s *Store) ListProfessionalInvoiceSnapshots(ctx context.Context, actor Actor, limit int) ([]InvoiceRecord, error) {
	if actor.Role != RoleProfessional || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" {
		return nil, ErrForbidden
	}
	if limit < 1 || limit > 100 {
		return nil, ErrInvoiceInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleProfessional); err != nil {
		return nil, err
	}
	var providerID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM provider_profiles
		WHERE tenant_id=$1 AND identity_id=$2 AND active=true AND verified_at IS NOT NULL
		FOR SHARE
	`, actor.TenantID, actor.SubjectID).Scan(&providerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT f.id
		FROM finance_invoices f
		JOIN orders o ON o.id=f.order_id AND o.tenant_id=f.tenant_id
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id AND p.tenant_id=o.tenant_id
		 AND p.identity_id=$2 AND p.active=true AND p.verified_at IS NOT NULL
		WHERE f.tenant_id=$1
		ORDER BY f.issued_at DESC,f.id DESC
		LIMIT $3
		FOR SHARE OF f,o,p
	`, actor.TenantID, actor.SubjectID, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	records := make([]InvoiceRecord, 0, len(ids))
	for _, id := range ids {
		record, loadErr := getInvoiceSnapshotTx(ctx, tx, actor.TenantID, id)
		if loadErr != nil {
			return nil, loadErr
		}
		records = append(records, record)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return records, nil
}

// GetLatestInvoiceSnapshotForCorrection resolves the current immutable
// version for the order referenced by an existing invoice. It requires the
// correction grant and keeps the entire lookup tenant-scoped.
func (s *Store) GetLatestInvoiceSnapshotForCorrection(ctx context.Context, actor Actor, invoiceID string) (InvoiceRecord, error) {
	if actor.Role != RoleOperator || actor.TenantID == "" || strings.TrimSpace(invoiceID) == "" {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return InvoiceRecord{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceInvoiceCorrect); err != nil {
		return InvoiceRecord{}, err
	}
	var orderID string
	err = tx.QueryRow(ctx, `
		SELECT order_id FROM finance_invoices
		WHERE id=$1 AND tenant_id=$2
	`, invoiceID, actor.TenantID).Scan(&orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	if err != nil {
		return InvoiceRecord{}, err
	}
	var latestID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM finance_invoices
		WHERE tenant_id=$1 AND order_id=$2
		ORDER BY version DESC
		LIMIT 1
		FOR SHARE
	`, actor.TenantID, orderID).Scan(&latestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	if err != nil {
		return InvoiceRecord{}, err
	}
	record, err := getInvoiceSnapshotTx(ctx, tx, actor.TenantID, latestID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return InvoiceRecord{}, err
	}
	return record, nil
}

// ListInvoiceSnapshots is the bounded tenant export boundary. It does not
// expose invoice tables to callers and requires a distinct export grant.
func (s *Store) ListInvoiceSnapshots(ctx context.Context, actor Actor, limit int) ([]InvoiceRecord, error) {
	if actor.Role != RoleOperator || actor.TenantID == "" || limit < 1 || limit > 100 {
		return nil, ErrInvoiceInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionFinanceInvoiceExport); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT id FROM finance_invoices
		WHERE tenant_id=$1
		ORDER BY issued_at DESC,id DESC
		LIMIT $2
	`, actor.TenantID, limit)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	records := make([]InvoiceRecord, 0, len(ids))
	for _, id := range ids {
		record, loadErr := getInvoiceSnapshotTx(ctx, tx, actor.TenantID, id)
		if loadErr != nil {
			return nil, loadErr
		}
		records = append(records, record)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return records, nil
}

func getInvoiceSnapshotTx(ctx context.Context, tx pgx.Tx, tenantID, invoiceID string) (InvoiceRecord, error) {
	var record InvoiceRecord
	var customerID, sourcePaymentOperationID, sourceJournalID string
	var correctionOf *string
	var financialCorrection bool
	var requestHash []byte
	err := tx.QueryRow(ctx, `
		SELECT id,idempotency_key,version,status,issued_at,issuer_reference,tenant_id,
		       customer_identity_id,order_id,price_version_id,currency,subtotal_minor,
		       tax_total_minor,total_minor,ledger_semantics,correction_of_id,
		       correction_reason,financial_correction,request_hash,
		       source_payment_operation_id,source_journal_id
		FROM finance_invoices
		WHERE id=$1 AND tenant_id=$2
	`, invoiceID, tenantID).Scan(
		&record.ID, &record.IdempotencyKey, &record.Version, &record.Status, &record.IssuedAt,
		&record.IssuerReference, &record.TenantID, &customerID, &record.SourceOrderID,
		&record.PriceVersionID, &record.Currency, &record.SubtotalMinor, &record.TaxTotalMinor,
		&record.TotalMinor, &record.LedgerSemantics, &correctionOf, &record.CorrectionReason,
		&financialCorrection, &requestHash, &sourcePaymentOperationID, &sourceJournalID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InvoiceRecord{}, ErrInvoiceNotFound
	}
	if err != nil {
		return InvoiceRecord{}, err
	}
	record.CustomerReference = customerID
	record.CorrectionOfID = dereferenceInvoiceString(correctionOf)
	record.FinancialCorrection = financialCorrection
	record.RequestHash = hex.EncodeToString(requestHash)
	record.PaymentOperationIDs = []string{sourcePaymentOperationID}

	journalRows, err := tx.Query(ctx, `
		SELECT journal_id FROM finance_invoice_source_journals
		WHERE invoice_id=$1 AND tenant_id=$2
		ORDER BY journal_id
	`, invoiceID, tenantID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	record.LedgerJournalIDs = make([]string, 0)
	for journalRows.Next() {
		var id string
		if err = journalRows.Scan(&id); err != nil {
			journalRows.Close()
			return InvoiceRecord{}, err
		}
		record.LedgerJournalIDs = append(record.LedgerJournalIDs, id)
	}
	err = journalRows.Err()
	journalRows.Close()
	if err != nil {
		return InvoiceRecord{}, err
	}
	if !containsInvoiceReference(record.LedgerJournalIDs, sourceJournalID) {
		return InvoiceRecord{}, ErrInvoiceSourceMismatch
	}

	lineRows, err := tx.Query(ctx, `
		SELECT source_line_id,position,description,quantity,unit_minor,line_minor,currency
		FROM finance_invoice_lines WHERE invoice_id=$1 AND tenant_id=$2
		ORDER BY position,source_line_id
	`, invoiceID, tenantID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	record.Lines = make([]InvoiceLine, 0)
	for lineRows.Next() {
		var line InvoiceLine
		if err = lineRows.Scan(&line.SourceLineID, &line.Position, &line.Description,
			&line.Quantity, &line.UnitMinor, &line.LineMinor, &line.Currency); err != nil {
			lineRows.Close()
			return InvoiceRecord{}, err
		}
		record.Lines = append(record.Lines, line)
	}
	err = lineRows.Err()
	lineRows.Close()
	if err != nil {
		return InvoiceRecord{}, err
	}

	taxRows, err := tx.Query(ctx, `
		SELECT tax_rule_revision_id,rule_version,market_code,jurisdiction_code,tax_category,
		       component_code,currency,taxable_minor,rate_numerator,rate_denominator,
		       rounding_mode,effective_from,effective_until,approved_by,approval_reference,
		       approved_at,tax_minor,calculated_at
		FROM finance_invoice_tax_components
		WHERE invoice_id=$1 AND tenant_id=$2
		ORDER BY component_code
	`, invoiceID, tenantID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	record.TaxComponents = make([]InvoiceTaxComponent, 0)
	for taxRows.Next() {
		var component InvoiceTaxComponent
		var rounding string
		if err = taxRows.Scan(&component.RuleID, &component.RuleVersion, &component.MarketID,
			&component.JurisdictionCode, &component.TaxCategory, &component.ComponentCode,
			&component.Currency, &component.TaxableMinor, &component.RateNumerator,
			&component.RateDenominator, &rounding, &component.EffectiveFrom, &component.EffectiveUntil,
			&component.ApprovedBy, &component.ApprovalReference, &component.ApprovedAt,
			&component.TaxMinor, &component.CalculatedAt); err != nil {
			taxRows.Close()
			return InvoiceRecord{}, err
		}
		component.RoundingMode = InvoiceRoundingMode(rounding)
		record.TaxComponents = append(record.TaxComponents, component)
	}
	err = taxRows.Err()
	taxRows.Close()
	if err != nil {
		return InvoiceRecord{}, err
	}

	correctionRows, err := tx.Query(ctx, `
		SELECT journal_id FROM finance_invoice_correction_journals
		WHERE invoice_id=$1 AND tenant_id=$2
		ORDER BY journal_id
	`, invoiceID, tenantID)
	if err != nil {
		return InvoiceRecord{}, err
	}
	record.CompensatingJournalIDs = make([]string, 0)
	for correctionRows.Next() {
		var id string
		if err = correctionRows.Scan(&id); err != nil {
			correctionRows.Close()
			return InvoiceRecord{}, err
		}
		record.CompensatingJournalIDs = append(record.CompensatingJournalIDs, id)
	}
	err = correctionRows.Err()
	correctionRows.Close()
	if err != nil {
		return InvoiceRecord{}, err
	}
	return record, nil
}

func invoiceSourceJournalID(invoiceID, journalID string) string {
	return invoiceID + ":source:" + journalID
}

func invoiceLineID(invoiceID, sourceLineID string) string {
	return invoiceID + ":line:" + sourceLineID
}

func invoiceTaxComponentID(invoiceID, componentCode string) string {
	return invoiceID + ":tax:" + componentCode
}

func invoiceCorrectionJournalID(invoiceID, journalID string) string {
	return invoiceID + ":correction:" + journalID
}

func containsInvoiceReference(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func nullableInvoiceString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableInvoiceTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC()
}

func dereferenceInvoiceString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
