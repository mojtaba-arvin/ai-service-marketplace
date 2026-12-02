package marketplace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func applyInvoiceStoreMigrations(t *testing.T, pool *pgxpool.Pool, ctx context.Context) {
	t.Helper()
	for _, name := range []string{"004_catalog.sql", "005_pricing.sql", "006_provider_eligibility.sql", "018_dispatch_offers.sql", "059_b2b_webhook_delivery.sql",
		"060_finance_invoice_snapshots.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

func TestFinanceInvoiceStoreAuthorizationReplayAndTenantScope(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	applyInvoiceStoreMigrations(t, pool, ctx)
	store := &Store{DB: pool}

	tenant := "invoice-store-" + newTestID(t)
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	suffix := newTestID(t)[:8]
	categoryID, menuID, priceID := "store-category-"+suffix, "store-menu-"+suffix, "store-price-"+suffix
	if _, err := pool.Exec(ctx, "INSERT INTO service_categories(id,slug,display_name) VALUES($1,$2,'Store test service')", categoryID, "store-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO service_price_menus(id,category_id,service_code) VALUES($1,$2,$3)", menuID, categoryID, "store-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency) VALUES($1,$2,1,1000,'OMR')", priceID, menuID); err != nil {
		t.Fatal(err)
	}
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	if _, err := pool.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", orderID, priceID); err != nil {
		t.Fatal(err)
	}
	op, sourceJournalID := createSucceededOrderCapture(t, ctx, pool, store, customer, orderID,
		"store-capture-"+suffix, "storecapture"+suffix, 1000, "OMR")
	attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}

	approver := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceTaxConfigApprove)
	approverID := approver.SubjectID
	manager := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceTaxConfigManage)
	issuer := seedFinanceApplicationOperator(t, ctx, pool, tenant,
		ActionFinanceInvoiceIssue, ActionFinanceInvoiceRead, ActionFinanceInvoiceCorrect, ActionFinanceInvoiceExport)
	unauthorized := seedFinanceApplicationOperator(t, ctx, pool, tenant)
	now := time.Now().UTC().Truncate(time.Second)
	rule1 := InvoiceTaxRule{
		ID: "store-tax-rule-" + suffix + "-v1", Version: 1, MarketID: "OM",
		JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat", Currency: "OMR",
		RateNumerator: 5, RateDenominator: 100, RoundingMode: InvoiceRoundHalfUp,
		EffectiveFrom: now.Add(-time.Hour), ApprovedBy: approverID,
		ApprovalReference: "adopter-approved-tax-policy-" + suffix, ApprovedAt: now.Add(-30 * time.Minute),
	}
	rule1Until := now.Add(time.Hour)
	rule1.EffectiveUntil = &rule1Until
	if err = store.CreateInvoiceTaxRuleRevision(ctx, manager, tenant, rule1); err != nil {
		t.Fatalf("create approved tax rule: %v", err)
	}
	if _, err = store.ResolveInvoiceTaxRules(ctx, unauthorized, []InvoiceTaxInput{{
		MarketID: "OM", JurisdictionCode: "OM", TaxCategory: "standard",
		ComponentCode: "vat", Currency: "OMR", TaxableMinor: 1000, CalculatedAt: now,
	}}, false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("tax rule resolution without issue grant must fail: %v", err)
	}
	taxInput := InvoiceTaxInput{
		MarketID: "OM", JurisdictionCode: "OM", TaxCategory: "standard",
		ComponentCode: "vat", Currency: "OMR", TaxableMinor: 1000, CalculatedAt: now,
	}
	rules, err := store.ResolveInvoiceTaxRules(ctx, issuer, []InvoiceTaxInput{taxInput}, false)
	if err != nil || len(rules) != 1 || rules[0].ID != rule1.ID {
		t.Fatalf("exact approved tax rule resolution failed: rules=%#v err=%v", rules, err)
	}
	if _, err = store.ResolveInvoiceTaxRules(ctx, issuer, []InvoiceTaxInput{{
		MarketID: "OM", JurisdictionCode: "OM", TaxCategory: "missing",
		ComponentCode: "vat", Currency: "OMR", TaxableMinor: 1000, CalculatedAt: now,
	}}, false); !errors.Is(err, ErrInvoiceTaxConfigurationMissing) {
		t.Fatalf("missing exact tax policy must fail closed: %v", err)
	}

	buildInput := func(id, key string, issuedAt time.Time, taxInput InvoiceTaxInput, taxRules []InvoiceTaxRule) InvoiceBuildInput {
		return InvoiceBuildInput{
			ID: id, IdempotencyKey: key, Version: 1, IssuedAt: issuedAt, IssuerReference: "issuer-" + suffix,
			Source: InvoiceSourceSnapshot{
				TenantID: tenant, CustomerReference: customer.SubjectID, OrderID: orderID,
				PriceVersionID: priceID, OrderAmountMinor: 1000, OrderCurrency: "OMR",
				PriceAmountMinor: 1000, PriceCurrency: "OMR",
				LedgerBillableAmountMinor: 1000, LedgerCurrency: "OMR",
				LedgerSemantics: "verified_order_capture_billable",
				LedgerJournalIDs: []string{sourceJournalID}, PaymentOperationIDs: []string{op.ID},
				Lines: []InvoiceLineInput{{
					SourceLineID: "source-line-" + suffix, Position: 0,
					Description: "Approved source order line", Quantity: 1, UnitMinor: 1000, Currency: "OMR",
				}},
			},
			TaxInputs: []InvoiceTaxInput{taxInput}, TaxRules: taxRules,
		}
	}
	invoiceInput := buildInput("store-invoice-"+suffix, "store-idempotency-"+suffix, now, taxInput, rules)
	if _, err = store.CreateInvoiceSnapshot(ctx, manager, invoiceInput, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("tax manager without invoice-issue grant must not issue: %v", err)
	}
	created, err := store.CreateInvoiceSnapshot(ctx, issuer, invoiceInput, attribution.ID, op.ID, sourceJournalID)
	if err != nil {
		t.Fatalf("create invoice snapshot: %v", err)
	}
	if created.TotalMinor != 1050 || created.TaxTotalMinor != 50 || created.Status != "snapshot" {
		t.Fatalf("unexpected invoice snapshot: %#v", created)
	}
	loaded, err := store.GetInvoiceSnapshot(ctx, issuer, created.ID)
	if err != nil || loaded.RequestHash != created.RequestHash || len(loaded.Lines) != 1 ||
		len(loaded.TaxComponents) != 1 || len(loaded.LedgerJournalIDs) != 1 ||
		loaded.PaymentOperationIDs[0] != op.ID {
		t.Fatalf("invoice read did not reconstruct immutable provenance: record=%#v err=%v", loaded, err)
	}
	replayed, err := store.CreateInvoiceSnapshot(ctx, issuer, invoiceInput, attribution.ID, op.ID, sourceJournalID)
	if err != nil || replayed.ID != created.ID {
		t.Fatalf("same idempotency request must replay original snapshot: record=%#v err=%v", replayed, err)
	}
	changed := buildInput("candidate-"+suffix, "store-idempotency-"+suffix, now, taxInput, rules)
	changed.Source.Lines[0].Description = "Changed source description"
	if _, err = store.CreateInvoiceSnapshot(ctx, issuer, changed, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrInvoiceIdempotencyConflict) {
		t.Fatalf("changed request payload must conflict: %v", err)
	}
	if _, err = store.GetInvoiceSnapshot(ctx, unauthorized, created.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("invoice read without read grant must fail: %v", err)
	}
	otherTenant := "invoice-other-" + newTestID(t)
	otherReader := seedFinanceApplicationOperator(t, ctx, pool, otherTenant, ActionFinanceInvoiceRead)
	if _, err = store.GetInvoiceSnapshot(ctx, otherReader, created.ID); !errors.Is(err, ErrInvoiceNotFound) {
		t.Fatalf("cross-tenant invoice read must not disclose record: %v", err)
	}
	exports, err := store.ListInvoiceSnapshots(ctx, issuer, 10)
	if err != nil || len(exports) != 1 || exports[0].ID != created.ID {
		t.Fatalf("bounded tenant export failed: records=%#v err=%v", exports, err)
	}
	if _, err = store.ListInvoiceSnapshots(ctx, unauthorized, 10); !errors.Is(err, ErrForbidden) {
		t.Fatalf("export without export grant must fail: %v", err)
	}

	rule2 := InvoiceTaxRule{
		ID: "store-tax-rule-" + suffix + "-v2", Version: 2, MarketID: "OM",
		JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat", Currency: "OMR",
		RateNumerator: 25, RateDenominator: 1000, RoundingMode: InvoiceRoundHalfUp,
		EffectiveFrom: now.Add(time.Hour), ApprovedBy: approverID,
		ApprovalReference: "adopter-approved-tax-policy-v2-" + suffix,
		ApprovedAt: now.Add(50 * time.Minute),
	}
	if err = store.CreateInvoiceTaxRuleRevision(ctx, manager, tenant, rule2); err != nil {
		t.Fatalf("create second approved tax rule revision: %v", err)
	}
	correctionTaxInput := taxInput
	correctionTaxInput.CalculatedAt = now.Add(2 * time.Hour)
	correctionRules, err := store.ResolveInvoiceTaxRules(ctx, issuer, []InvoiceTaxInput{correctionTaxInput}, true)
	if err != nil || len(correctionRules) != 1 || correctionRules[0].ID != rule2.ID {
		t.Fatalf("correction must resolve the exact later tax-rule revision: rules=%#v err=%v", correctionRules, err)
	}
	compensationJournalID := createOrderPaymentAttributionJournal(t, ctx, pool, store, 25, "OMR", "storecomp"+suffix)
	correctionInput := invoiceInput
	correctionInput.ID = "store-correction-" + suffix
	correctionInput.IdempotencyKey = "store-correction-key-" + suffix
	correctionInput.Version = 2
	correctionInput.IssuedAt = now.Add(2 * time.Hour)
	correctionInput.TaxInputs = []InvoiceTaxInput{correctionTaxInput}
	correctionInput.TaxRules = correctionRules
	correctionInput.CorrectionOfID = created.ID
	correctionInput.CorrectionReason = "approved partial tax correction"
	correctionInput.FinancialCorrection = true
	correctionInput.CompensatingJournalIDs = []string{compensationJournalID}
	corrected, err := store.CreateInvoiceSnapshot(ctx, issuer, correctionInput, attribution.ID, op.ID, sourceJournalID)
	if err != nil || corrected.TotalMinor != 1025 || corrected.CorrectionOfID != created.ID {
		t.Fatalf("authorized financial correction failed: record=%#v err=%v", corrected, err)
	}
	loadedCorrection, err := store.GetInvoiceSnapshot(ctx, issuer, corrected.ID)
	if err != nil || len(loadedCorrection.CompensatingJournalIDs) != 1 ||
		loadedCorrection.CompensatingJournalIDs[0] != compensationJournalID {
		t.Fatalf("correction journal evidence was not persisted: record=%#v err=%v", loadedCorrection, err)
	}
	exports, err = store.ListInvoiceSnapshots(ctx, issuer, 10)
	if err != nil || len(exports) != 2 {
		t.Fatalf("tenant export should include original and correction snapshots: count=%d err=%v", len(exports), err)
	}
}


func TestProfessionalInvoiceRequestRequiresCurrentAssignedProvider(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	applyInvoiceStoreMigrations(t, pool, ctx)
	store := &Store{DB: pool}

	tenant := "professional-invoice-" + newTestID(t)
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	suffix := newTestID(t)[:8]
	categoryID, menuID, priceID := "professional-invoice-category-"+suffix, "professional-invoice-menu-"+suffix, "professional-invoice-price-"+suffix
	if _, err := pool.Exec(ctx, "INSERT INTO service_categories(id,slug,display_name) VALUES($1,$2,'Professional invoice service')", categoryID, "professional-invoice-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO service_price_menus(id,category_id,service_code) VALUES($1,$2,$3)", menuID, categoryID, "professional-invoice-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency) VALUES($1,$2,1,1000,'OMR')", priceID, menuID); err != nil {
		t.Fatal(err)
	}
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	if _, err := pool.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", orderID, priceID); err != nil {
		t.Fatal(err)
	}

	professionalIdentity := newTestIdentity(t, ctx, pool)
	providerID := "professional-invoice-provider-" + suffix
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := pool.Exec(ctx, `
		INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
		VALUES($1,$2,$3,'Assigned invoice professional',true,$4,$2)
	`, providerID, professionalIdentity, tenant, now); err != nil {
		t.Fatal(err)
	}
	roundID, offerID, assignmentID := "professional-invoice-round-"+suffix, "professional-invoice-offer-"+suffix, "professional-invoice-assignment-"+suffix
	if _, err := pool.Exec(ctx, `
		INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id)
		VALUES($1,$2,1,1,1,$3,$4)
	`, roundID, orderID, now.Add(3*time.Hour), customer.SubjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat',$7)
	`, offerID, roundID, orderID, providerID, now.Add(time.Hour), now.Add(2*time.Hour), now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispatch_offers SET status='accepted',decided_at=$2 WHERE id=$1", offerID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id) VALUES($1,$2,$3,$4)", assignmentID, orderID, providerID, offerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE orders SET assigned_provider_id=$2 WHERE id=$1", orderID, providerID); err != nil {
		t.Fatal(err)
	}

	op, sourceJournalID := createSucceededOrderCapture(t, ctx, pool, store, customer, orderID,
		"professional-invoice-capture-"+suffix, "professionalinvoice"+suffix, 1000, "OMR")
	attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}

	approver := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceTaxConfigApprove)
	manager := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceTaxConfigManage)
	issuer := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceInvoiceIssue)
	rule := InvoiceTaxRule{
		ID: "professional-invoice-tax-rule-" + suffix, Version: 1, MarketID: "OM",
		JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat", Currency: "OMR",
		RateNumerator: 5, RateDenominator: 100, RoundingMode: InvoiceRoundHalfUp,
		EffectiveFrom: now.Add(-time.Hour), ApprovedBy: approver.SubjectID,
		ApprovalReference: "adopter-approved-professional-invoice-policy-" + suffix, ApprovedAt: now.Add(-30 * time.Minute),
	}
	if err = store.CreateInvoiceTaxRuleRevision(ctx, manager, tenant, rule); err != nil {
		t.Fatalf("create approved tax rule: %v", err)
	}
	taxInput := InvoiceTaxInput{
		MarketID: "OM", JurisdictionCode: "OM", TaxCategory: "standard",
		ComponentCode: "vat", Currency: "OMR", TaxableMinor: 1000, CalculatedAt: now,
	}
	rules, err := store.ResolveInvoiceTaxRules(ctx, issuer, []InvoiceTaxInput{taxInput}, false)
	if err != nil || len(rules) != 1 {
		t.Fatalf("resolve exact approved tax rule: rules=%#v err=%v", rules, err)
	}
	input := InvoiceBuildInput{
		ID: "professional-invoice-" + suffix, IdempotencyKey: "professional-invoice-key-" + suffix,
		Version: 1, IssuedAt: now, IssuerReference: "professional-issuer-" + suffix,
		Source: InvoiceSourceSnapshot{
			TenantID: tenant, CustomerReference: customer.SubjectID, OrderID: orderID,
			PriceVersionID: priceID, OrderAmountMinor: 1000, OrderCurrency: "OMR",
			PriceAmountMinor: 1000, PriceCurrency: "OMR",
			LedgerBillableAmountMinor: 1000, LedgerCurrency: "OMR",
			LedgerSemantics: InvoiceLedgerSemanticsVerifiedOrderCaptureBillable,
			LedgerJournalIDs: []string{sourceJournalID}, PaymentOperationIDs: []string{op.ID},
			Lines: []InvoiceLineInput{{
				SourceLineID: "professional-source-line-" + suffix, Position: 0,
				Description: "Approved source order line", Quantity: 1, UnitMinor: 1000, Currency: "OMR",
			}},
		},
		TaxInputs: []InvoiceTaxInput{taxInput},
	}
	professional := Actor{SubjectID: professionalIdentity, TenantID: tenant, Role: RoleProfessional}
	missingTaxInput := input
	missingTaxInput.TaxInputs = nil
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, professional, missingTaxInput, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrInvoiceTaxConfigurationMissing) {
		t.Fatalf("professional request without tax inputs must fail closed: %v", err)
	}
	callerRules := input
	callerRules.TaxRules = rules
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, professional, callerRules, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrInvoiceTaxConfigurationInvalid) {
		t.Fatalf("professional request must not accept caller-supplied tax-rule snapshots: %v", err)
	}
	missingTax := input
	missingTax.ID = "professional-invoice-missing-tax-" + suffix
	missingTax.IdempotencyKey = "professional-invoice-missing-tax-key-" + suffix
	missingTax.TaxInputs = []InvoiceTaxInput{taxInput}
	missingTax.TaxInputs[0].TaxCategory = "unconfigured"
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, professional, missingTax, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrInvoiceTaxConfigurationMissing) {
		t.Fatalf("professional request must fail closed when no approved tax policy exists: %v", err)
	}
	ambiguousTax := input
	ambiguousTax.ID = "professional-invoice-ambiguous-tax-" + suffix
	ambiguousTax.IdempotencyKey = "professional-invoice-ambiguous-tax-key-" + suffix
	ambiguousTax.TaxInputs = []InvoiceTaxInput{taxInput, taxInput}
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, professional, ambiguousTax, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrInvoiceTaxConfigurationAmbiguous) {
		t.Fatalf("professional request must reject ambiguous duplicate tax components: %v", err)
	}
	created, err := store.CreateProfessionalInvoiceRequest(ctx, professional, input, attribution.ID, op.ID, sourceJournalID)
	if err != nil {
		t.Fatalf("assigned professional invoice request: %v", err)
	}
	if created.Status != "snapshot" || created.TotalMinor != 1050 {
		t.Fatalf("unexpected professional invoice snapshot: %#v", created)
	}
	var createdBy, auditActor, eventType string
	if err = pool.QueryRow(ctx, "SELECT created_by FROM finance_invoices WHERE id=$1 AND tenant_id=$2", created.ID, tenant).Scan(&createdBy); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT actor_identity_id,event_type FROM finance_invoice_events WHERE invoice_id=$1 AND tenant_id=$2", created.ID, tenant).Scan(&auditActor, &eventType); err != nil {
		t.Fatal(err)
	}
	if createdBy != professionalIdentity || auditActor != professionalIdentity || eventType != "snapshot_created" {
		t.Fatalf("professional issuer identity was not preserved in invoice/audit provenance: created_by=%q actor=%q event=%q", createdBy, auditActor, eventType)
	}
	replayed, err := store.CreateProfessionalInvoiceRequest(ctx, professional, input, attribution.ID, op.ID, sourceJournalID)
	if err != nil || replayed.ID != created.ID {
		t.Fatalf("same professional idempotency request must replay: invoice=%#v err=%v", replayed, err)
	}

	correction := input
	correction.ID = "professional-invoice-correction-" + suffix
	correction.IdempotencyKey = "professional-invoice-correction-key-" + suffix
	correction.Version = 2
	correction.CorrectionOfID = created.ID
	correction.CorrectionReason = "professional correction is not permitted"
	correction.FinancialCorrection = true
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, professional, correction, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("professional must not create invoice corrections: %v", err)
	}

	otherIdentity := newTestIdentity(t, ctx, pool)
	otherProfessional := Actor{SubjectID: otherIdentity, TenantID: tenant, Role: RoleProfessional}
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, otherProfessional, input, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unassigned professional must not request the invoice: %v", err)
	}
	otherTenantProfessional := Actor{SubjectID: professionalIdentity, TenantID: "other-tenant-" + suffix, Role: RoleProfessional}
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, otherTenantProfessional, input, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant professional request must fail closed: %v", err)
	}

	otherProviderIdentity := newTestIdentity(t, ctx, pool)
	otherProviderID := "professional-invoice-reassigned-provider-" + suffix
	if _, err = pool.Exec(ctx, `
		INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
		VALUES($1,$2,$3,'Replacement assigned professional',true,$4,$2)
	`, otherProviderID, otherProviderIdentity, tenant, now); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE orders SET assigned_provider_id=$2 WHERE id=$1", orderID, otherProviderID); err == nil {
		t.Fatal("accepted provider assignment must be immutable")
	}
	if _, err = pool.Exec(ctx, "UPDATE provider_profiles SET active=false WHERE id=$1", providerID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateProfessionalInvoiceRequest(ctx, professional, input, attribution.ID, op.ID, sourceJournalID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("inactive formerly-assigned professional must not replay or read the invoice through request: %v", err)
	}
}
