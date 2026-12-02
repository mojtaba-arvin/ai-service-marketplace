package marketplace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func applyInvoiceStoreMigrations(t *testing.T, pool interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}, ctx context.Context) {
	t.Helper()
	for _, name := range []string{"004_catalog.sql", "005_pricing.sql", "059_finance_invoice_snapshots.sql"} {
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
		"store-capture-"+suffix, "store-capture-"+suffix, 1000, "OMR")
	attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}

	approverID := newTestIdentity(t, ctx, pool)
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
}
