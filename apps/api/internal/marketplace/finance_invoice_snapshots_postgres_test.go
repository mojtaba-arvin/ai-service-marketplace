package marketplace

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFinanceInvoiceSnapshotPersistencePostgres(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	for _, name := range []string{
		"004_catalog.sql",
		"005_pricing.sql",
		"059_b2b_webhook_delivery.sql",
		"060_finance_invoice_snapshots.sql",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "060_finance_invoice_snapshots.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = execMigrationScript(ctx, pool, raw); err != nil {
		t.Fatalf("migration 059 must be idempotent: %v", err)
	}

	var b2bGrantCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants WHERE action IN ('b2b:webhooks:read','b2b:webhooks:manage')").Scan(&b2bGrantCount); err != nil || b2bGrantCount != 0 {
		t.Fatalf("migration must not seed B2B webhook grants: count=%d err=%v", b2bGrantCount, err)
	}
	seedFinanceApplicationOperator(t, ctx, pool, "b2b-read-tenant-"+newTestID(t), Action("b2b:webhooks:read"))
	seedFinanceApplicationOperator(t, ctx, pool, "b2b-manage-tenant-"+newTestID(t), Action("b2b:webhooks:manage"))
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM operator_permission_events WHERE action IN ('b2b:webhooks:read','b2b:webhooks:manage')").Scan(&b2bGrantCount); err != nil || b2bGrantCount != 2 {
		t.Fatalf("migration 060 must preserve both explicit B2B actions in permission events: count=%d err=%v", b2bGrantCount, err)
	}

	store := &Store{DB: pool}
	tenant := "invoice-tenant-" + newTestID(t)
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	suffix := newTestID(t)[:8]
	categoryID, menuID, priceID := "invoice-category-"+suffix, "invoice-menu-"+suffix, "invoice-price-"+suffix
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_categories(id,slug,display_name)
		VALUES($1,$2,'Invoice test service')
	`, categoryID, "invoice-test-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_price_menus(id,category_id,service_code)
		VALUES($1,$2,$3)
	`, menuID, categoryID, "invoice-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
		VALUES($1,$2,1,1000,'OMR')
	`, priceID, menuID); err != nil {
		t.Fatal(err)
	}

	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	if _, err = pool.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", orderID, priceID); err != nil {
		t.Fatal(err)
	}
	op, sourceJournalID := createSucceededOrderCapture(t, ctx, pool, store, customer, orderID,
		"invoice-capture-"+suffix, "invoicecapture"+suffix, 1000, "OMR")
	attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil {
		t.Fatalf("attribute invoice source capture: %v", err)
	}

	creatorID, approverID := newTestIdentity(t, ctx, pool), newTestIdentity(t, ctx, pool)
	now := time.Now().UTC().Truncate(time.Second)
	rule1 := struct {
		id string
		from time.Time
		until time.Time
		numerator int64
		denominator int64
		version int
	}{
		id: "invoice-tax-rule-"+suffix+"-v1", from: now.Add(-2*time.Hour),
		until: now.Add(time.Hour), numerator: 5, denominator: 100, version: 1,
	}
	insertRule := func(ruleID string, version int, from time.Time, until *time.Time, numerator, denominator int64) error {
		_, insertErr := pool.Exec(ctx, `
			INSERT INTO finance_invoice_tax_rule_revisions
				(id,tenant_id,market_code,jurisdiction_code,tax_category,component_code,currency,
				 version,rate_numerator,rate_denominator,rounding_mode,effective_from,effective_until,
				 approved_by,approval_reference,approved_at,created_by)
			VALUES($1,$2,'OM','OM','standard','vat','OMR',$3,$4,$5,'half_up',$6,$7,$8,$9,$10,$11)
		`, ruleID, tenant, version, numerator, denominator, from, until,
			approverID, "adopter-approved-policy-"+ruleID, from.Add(-time.Minute), creatorID)
		return insertErr
	}
	if err = insertRule(rule1.id, rule1.version, rule1.from, &rule1.until, rule1.numerator, rule1.denominator); err != nil {
		t.Fatalf("insert explicitly approved tax rule: %v", err)
	}
	overlapUntil := now.Add(3 * time.Hour)
	if err = insertRule("invoice-tax-overlap-"+suffix, 2, now, &overlapUntil, 6, 100); err == nil {
		t.Fatal("overlapping tax-rule revisions must be rejected")
	}

	insertInvoice := func(invoiceID string, version int, correctionOf, correctionReason string, financialCorrection bool,
		ruleID string, ruleVersion int, ruleFrom time.Time, ruleUntil *time.Time,
		rateNumerator, rateDenominator, taxMinor int64, calculatedAt time.Time,
		compensationJournalID string, compensationMinor int64) error {
		total := int64(1000) + taxMinor
		var correctionOfArg any
		if correctionOf != "" {
			correctionOfArg = correctionOf
		}
		tx, beginErr := pool.Begin(ctx)
		if beginErr != nil {
			return beginErr
		}
		defer func() { _ = tx.Rollback(ctx) }()
		_, execErr := tx.Exec(ctx, `
			INSERT INTO finance_invoices
				(id,tenant_id,order_id,customer_identity_id,price_version_id,market_code,
				 source_attribution_id,source_payment_operation_id,source_journal_id,currency,
				 version,issuer_reference,subtotal_minor,tax_total_minor,total_minor,ledger_semantics,
				 idempotency_key,request_hash,correction_of_id,correction_reason,financial_correction,
				 created_by,issued_at)
			VALUES($1,$2,$3,$4,$5,'OM',$6,$7,$8,'OMR',$9,'approved issuer reference',
				1000,$10,$11,'verified_order_capture_billable',
				$12,$13,$14,$15,$16,$17,$18)
		`, invoiceID, tenant, orderID, customer.SubjectID, priceID, attribution.ID, op.ID,
			sourceJournalID, version, taxMinor, total, "invoice-idempotency-"+invoiceID,
			make([]byte, 32), correctionOfArg, correctionReason, financialCorrection,
			creatorID, calculatedAt)
		if execErr != nil {
			return execErr
		}
		_, execErr = tx.Exec(ctx, `
			INSERT INTO finance_invoice_source_journals
				(id,invoice_id,tenant_id,journal_id,is_attribution_source)
			VALUES($1,$2,$3,$4,true)
		`, "invoice-source-journal-"+invoiceID, invoiceID, tenant, sourceJournalID)
		if execErr != nil {
			return execErr
		}
		_, execErr = tx.Exec(ctx, `
			INSERT INTO finance_invoice_lines
				(id,invoice_id,tenant_id,source_line_id,position,description,quantity,unit_minor,line_minor,currency)
			VALUES($1,$2,$3,'source-line-1',0,'Approved source order line',1,1000,1000,'OMR')
		`, "invoice-line-"+invoiceID, invoiceID, tenant)
		if execErr != nil {
			return execErr
		}
		_, execErr = tx.Exec(ctx, `
			INSERT INTO finance_invoice_tax_components
				(id,invoice_id,tenant_id,tax_rule_revision_id,market_code,jurisdiction_code,
				 tax_category,component_code,currency,rule_version,taxable_minor,rate_numerator,
				 rate_denominator,rounding_mode,effective_from,effective_until,approved_by,
				 approval_reference,approved_at,tax_minor,calculated_at)
			VALUES($1,$2,$3,$4,'OM','OM','standard','vat','OMR',$5,1000,$6,$7,'half_up',
				$8,$9,$10,$11,$12,$13,$14)
		`, "invoice-tax-"+invoiceID, invoiceID, tenant, ruleID, ruleVersion,
			rateNumerator, rateDenominator, ruleFrom, ruleUntil, approverID,
			"adopter-approved-policy-"+ruleID, ruleFrom.Add(-time.Minute), taxMinor, calculatedAt)
		if execErr != nil {
			return execErr
		}
		if compensationJournalID != "" {
			_, execErr = tx.Exec(ctx, `
				INSERT INTO finance_invoice_correction_journals
					(id,invoice_id,tenant_id,journal_id,amount_minor,currency)
				VALUES($1,$2,$3,$4,$5,'OMR')
			`, "invoice-compensation-"+invoiceID, invoiceID, tenant, compensationJournalID, compensationMinor)
			if execErr != nil {
				return execErr
			}
		}
		return tx.Commit(ctx)
	}

	invoiceID := "invoice-" + suffix
	if err = insertInvoice(invoiceID, 1, "", "", false, rule1.id, 1, rule1.from, &rule1.until,
		5, 100, 50, now, "", 0); err != nil {
		t.Fatalf("persist complete invoice snapshot: %v", err)
	}
	var eventCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_invoice_events WHERE invoice_id=$1", invoiceID).Scan(&eventCount); err != nil || eventCount != 1 {
		t.Fatalf("invoice snapshot must emit immutable audit evidence: count=%d err=%v", eventCount, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_invoices SET issuer_reference='tampered' WHERE id=$1", invoiceID); err == nil {
		t.Fatal("invoice header must be append-only")
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_invoice_lines SET description='tampered' WHERE invoice_id=$1", invoiceID); err == nil {
		t.Fatal("invoice lines must be append-only")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM finance_invoice_tax_rule_revisions WHERE id=$1", rule1.id); err == nil {
		t.Fatal("approved tax-rule revisions must be append-only")
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_invoice_events SET reason='tampered' WHERE invoice_id=$1", invoiceID); err == nil {
		t.Fatal("invoice audit events must be append-only")
	}

	rule2ID := "invoice-tax-rule-"+suffix+"-v2"
	rule2From := rule1.until
	if err = insertRule(rule2ID, 2, rule2From, nil, 25, 1000); err != nil {
		t.Fatalf("insert adjacent non-overlapping tax rule revision: %v", err)
	}
	compensationJournalID := createOrderPaymentAttributionJournal(t, ctx, pool, store, 25, "OMR", "invoicecomp"+suffix)
	correctionID := "invoice-correction-" + suffix
	if err = insertInvoice(correctionID, 2, invoiceID, "Approved partial tax correction", true,
		rule2ID, 2, rule2From, nil, 25, 1000, 25, rule2From.Add(time.Hour),
		compensationJournalID, 25); err != nil {
		t.Fatalf("persist financial invoice correction with exact journal delta: %v", err)
	}
	var correctionEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_invoice_events WHERE invoice_id=$1 AND event_type='correction_created'", correctionID).Scan(&correctionEvents); err != nil || correctionEvents != 1 {
		t.Fatalf("invoice correction audit missing: count=%d err=%v", correctionEvents, err)
	}

	// A mismatched computed tax amount is rejected by the database even when
	// the application layer is bypassed.
	secondOrderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	if _, err = pool.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", secondOrderID, priceID); err != nil {
		t.Fatal(err)
	}
	secondOp, secondSourceJournal := createSucceededOrderCapture(t, ctx, pool, store, customer, secondOrderID,
		"invoice-capture-second-"+suffix, "invoicecapturesecond"+suffix, 1000, "OMR")
	secondAttribution, err := store.AttributeSuccessfulOrderCapture(ctx, secondOp.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = secondAttribution
	badID := "invoice-bad-tax-" + suffix
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO finance_invoices
			(id,tenant_id,order_id,customer_identity_id,price_version_id,market_code,
			 source_attribution_id,source_payment_operation_id,source_journal_id,currency,
			 version,issuer_reference,subtotal_minor,tax_total_minor,total_minor,ledger_semantics,
			 idempotency_key,request_hash,created_by,issued_at)
		VALUES($1,$2,$3,$4,$5,'OM',$6,$7,$8,'OMR',1,'approved issuer reference',
			1000,49,1049,'verified_order_capture_billable',$9,$10,$11,$12)
	`, badID, tenant, secondOrderID, customer.SubjectID, priceID, secondAttribution.ID,
		secondOp.ID, secondSourceJournal, "invoice-idempotency-"+badID, make([]byte, 32), creatorID, now)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO finance_invoice_lines
			(id,invoice_id,tenant_id,source_line_id,position,description,quantity,unit_minor,line_minor,currency)
		VALUES($1,$2,$3,'source-line-1',0,'Approved source order line',1,1000,1000,'OMR')
	`, "invoice-line-"+badID, badID, tenant)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO finance_invoice_tax_components
			(id,invoice_id,tenant_id,tax_rule_revision_id,market_code,jurisdiction_code,
			 tax_category,component_code,currency,rule_version,taxable_minor,rate_numerator,
			 rate_denominator,rounding_mode,effective_from,effective_until,approved_by,
			 approval_reference,approved_at,tax_minor,calculated_at)
		VALUES($1,$2,$3,$4,'OM','OM','standard','vat','OMR',1,1000,5,100,'half_up',
			$5,$6,$7,$8,$9,49,$10)
	`, "invoice-tax-"+badID, badID, tenant, rule1.id, rule1.from, rule1.until,
		approverID, "adopter-approved-policy-"+rule1.id, rule1.from.Add(-time.Minute), now)
	if err == nil {
		_ = tx.Rollback(ctx)
		t.Fatal("database must reject tax amount inconsistent with approved rule")
	}
	_ = tx.Rollback(ctx)

	if _, err = pool.Exec(ctx, "SELECT 1 FROM finance_invoices WHERE tenant_id=$1", tenant); err != nil {
		t.Fatal(err)
	}
}

