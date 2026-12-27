package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFinanceInvoicesHTTPUsesApprovedPolicyAndTenantScopedStore(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	for _, name := range []string{"003_sessions.sql", "025_auth_devices.sql"} {
		migration, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err := execMigrationScript(ctx, pool, migration); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	applyInvoiceStoreMigrations(t, pool, ctx)
	store := &Store{DB: pool}
	tenant := platformTenantID
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	suffix := newTestID(t)[:8]
	categoryID, menuID, priceID := "invoice-http-category-"+suffix, "invoice-http-menu-"+suffix, "invoice-http-price-"+suffix
	if _, err := pool.Exec(ctx, "INSERT INTO service_categories(id,slug,display_name) VALUES($1,$2,'Invoice HTTP test service')", categoryID, "invoice-http-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO service_price_menus(id,category_id,service_code) VALUES($1,$2,$3)", menuID, categoryID, "invoice-http-service-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency) VALUES($1,$2,1,1000,'OMR')", priceID, menuID); err != nil {
		t.Fatal(err)
	}
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	if _, err := pool.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", orderID, priceID); err != nil {
		t.Fatal(err)
	}
	unattributedOrderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 1000)
	if _, err := pool.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", unattributedOrderID, priceID); err != nil {
		t.Fatal(err)
	}
	op, sourceJournalID := createSucceededOrderCapture(t, ctx, pool, store, customer, orderID,
		"invoice-http-capture-"+suffix, "invoicehttpcapture"+suffix, 1000, "OMR")
	attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}

	approver := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceTaxConfigApprove)
	manager := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceTaxConfigManage)
	issuer := seedFinanceApplicationOperator(t, ctx, pool, tenant,
		ActionFinanceInvoiceIssue, ActionFinanceInvoiceRead, ActionFinanceInvoiceCorrect, ActionFinanceInvoiceExport)
	unauthorized := seedFinanceApplicationOperator(t, ctx, pool, tenant)
	now := time.Now().UTC().Truncate(time.Second)
	rule := InvoiceTaxRule{
		ID: "invoice-http-tax-"+suffix, Version: 1, MarketID: "OM",
		JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat", Currency: "OMR",
		RateNumerator: 5, RateDenominator: 100, RoundingMode: InvoiceRoundHalfUp,
		EffectiveFrom: now.Add(-time.Hour), ApprovedBy: approver.SubjectID,
		ApprovalReference: "adopter-approved-invoice-http-test-"+suffix, ApprovedAt: now.Add(-30 * time.Minute),
	}
	if err := store.CreateInvoiceTaxRuleRevision(ctx, manager, tenant, rule); err != nil {
		t.Fatalf("create explicitly approved tax rule: %v", err)
	}

	phoneFor := func(actor Actor) string {
		t.Helper()
		var phone string
		if err := pool.QueryRow(ctx, "SELECT phone_e164 FROM phone_identities WHERE id=$1", actor.SubjectID).Scan(&phone); err != nil {
			t.Fatal(err)
		}
		return phone
	}
	pepper := []byte("invoice-http-session-pepper-at-least-32-bytes")
	tokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: phoneFor(issuer)}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	unauthorizedTokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: phoneFor(unauthorized)}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	resolver := invoicePolicyResolverFunc(func(_ context.Context, tenantID string, source InvoiceSourceSnapshot, marketCode string, at time.Time) (InvoiceIssuePolicy, error) {
		if tenantID != tenant || marketCode != "OM" || source.OrderCurrency != "OMR" || source.OrderAmountMinor != 1000 ||
			len(source.Lines) != 1 || source.Lines[0].Description != "invoice-http-service-"+suffix || at.IsZero() {
			t.Fatalf("policy resolver received untrusted source context: tenant=%s market=%s source=%+v", tenantID, marketCode, source)
		}
		return InvoiceIssuePolicy{
			IssuerReference: "approved-issuer-http-"+suffix,
			TaxInputs: []InvoiceTaxInput{{JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat", TaxableMinor: source.OrderAmountMinor}},
		}, nil
	})
	handler := &Handler{Store: store, SessionPepper: pepper, InvoicePolicyResolver: resolver}
	call := func(target *Handler, method, path, token string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		if payload != nil {
			if err := json.NewEncoder(&body).Encode(payload); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Tenant-ID", tenant)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		target.ServeHTTP(response, req)
		return response
	}

	unauthenticated := call(handler, http.MethodGet, invoiceAPIBase, "", nil)
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated invoice request status=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}
	wrongTenantRequest := httptest.NewRequest(http.MethodGet, invoiceAPIBase+"/"+ "missing", nil)
	wrongTenantRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	wrongTenantRequest.Header.Set("X-Tenant-ID", "unassigned-tenant-"+suffix)
	wrongTenantResponse := httptest.NewRecorder()
	handler.ServeHTTP(wrongTenantResponse, wrongTenantRequest)
	if wrongTenantResponse.Code != http.StatusForbidden {
		t.Fatalf("X-Tenant-ID must select context only and require active membership: status=%d body=%s", wrongTenantResponse.Code, wrongTenantResponse.Body.String())
	}
	disabled := &Handler{Store: store, SessionPepper: pepper}
	disabledResponse := call(disabled, http.MethodPost, invoiceAPIBase, tokens.AccessToken, map[string]string{
		"order_id": orderID, "idempotency_key": "invoice-disabled-"+suffix,
	})
	if disabledResponse.Code != http.StatusServiceUnavailable {
		t.Fatalf("invoice issuance without an approved issuer/tax resolver must fail closed: status=%d body=%s", disabledResponse.Code, disabledResponse.Body.String())
	}
	missingTaxRuleHandler := &Handler{
		Store: store, SessionPepper: pepper,
		InvoicePolicyResolver: invoicePolicyResolverFunc(func(_ context.Context, _ string, source InvoiceSourceSnapshot, _ string, _ time.Time) (InvoiceIssuePolicy, error) {
			return InvoiceIssuePolicy{
				IssuerReference: "approved-issuer-http-"+suffix,
				TaxInputs: []InvoiceTaxInput{{JurisdictionCode: "OM", TaxCategory: "unconfigured-category", ComponentCode: "vat", TaxableMinor: source.OrderAmountMinor}},
			}, nil
		}),
	}
	missingTaxRule := call(missingTaxRuleHandler, http.MethodPost, invoiceAPIBase, tokens.AccessToken, map[string]string{
		"order_id": orderID, "idempotency_key": "invoice-missing-tax-rule-"+suffix,
	})
	if missingTaxRule.Code != http.StatusServiceUnavailable {
		t.Fatalf("invoice issuance without an exact approved tax rule must fail closed: status=%d body=%s", missingTaxRule.Code, missingTaxRule.Body.String())
	}

	denied := call(handler, http.MethodPost, invoiceAPIBase, unauthorizedTokens.AccessToken, map[string]string{
		"order_id": orderID, "idempotency_key": "invoice-denied-"+suffix,
	})
	if denied.Code != http.StatusForbidden {
		t.Fatalf("invoice issue without explicit grant status=%d body=%s", denied.Code, denied.Body.String())
	}
	unattributed := call(handler, http.MethodPost, invoiceAPIBase, tokens.AccessToken, map[string]string{
		"order_id": unattributedOrderID, "idempotency_key": "invoice-unattributed-"+suffix,
	})
	if unattributed.Code != http.StatusConflict {
		t.Fatalf("invoice issue without one verified successful capture attribution must fail closed: status=%d body=%s", unattributed.Code, unattributed.Body.String())
	}
	invalid := call(handler, http.MethodPost, invoiceAPIBase, tokens.AccessToken, map[string]any{
		"order_id": orderID, "idempotency_key": "invoice-invalid-"+suffix, "tenant_id": tenant,
	})
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("client-supplied tenant context must be rejected: status=%d body=%s", invalid.Code, invalid.Body.String())
	}

	idempotencyKey := "invoice-http-idempotency-"+suffix
	created := call(handler, http.MethodPost, invoiceAPIBase, tokens.AccessToken, map[string]string{
		"order_id": orderID, "idempotency_key": idempotencyKey,
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create invoice status=%d body=%s", created.Code, created.Body.String())
	}
	if created.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("invoice responses must not be cached")
	}
	var record invoiceSnapshotResponse
	if err := json.Unmarshal(created.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.ID == "" || record.SourceOrderID != orderID || record.TenantID != tenant ||
		record.PriceVersionID != priceID || record.SubtotalMinor != 1000 || record.TaxTotalMinor != 50 ||
		record.TotalMinor != 1050 || record.IssuerReference != "approved-issuer-http-"+suffix ||
		len(record.Lines) != 1 || len(record.TaxComponents) != 1 || record.TaxComponents[0].TaxMinor != 50 {
		t.Fatalf("invoice must be built from persisted order/price/payment attribution: %+v", record)
	}
	if strings.Contains(created.Body.String(), "approval_reference") ||
		strings.Contains(created.Body.String(), "rate_numerator") ||
		strings.Contains(created.Body.String(), "approved_by") ||
		strings.Contains(created.Body.String(), "payment_operation_ids") ||
		strings.Contains(created.Body.String(), "ledger_journal_ids") ||
		strings.Contains(created.Body.String(), "request_hash") {
		t.Fatalf("invoice HTTP projection leaked internal tax or payment provenance: %s", created.Body.String())
	}
	var storedAttribution, storedPayment, storedJournal string
	if err = pool.QueryRow(ctx, `
		SELECT source_attribution_id,source_payment_operation_id,source_journal_id
		FROM finance_invoices WHERE id=$1 AND tenant_id=$2
	`, record.ID, tenant).Scan(&storedAttribution, &storedPayment, &storedJournal); err != nil {
		t.Fatal(err)
	}
	if storedAttribution != attribution.ID || storedPayment != op.ID || storedJournal != sourceJournalID {
		t.Fatalf("persisted invoice must bind the exact source attribution: attribution=%s payment=%s journal=%s", storedAttribution, storedPayment, storedJournal)
	}

	replayed := call(handler, http.MethodPost, invoiceAPIBase, tokens.AccessToken, map[string]string{
		"order_id": orderID, "idempotency_key": idempotencyKey,
	})
	if replayed.Code != http.StatusCreated {
		t.Fatalf("exact invoice replay status=%d body=%s", replayed.Code, replayed.Body.String())
	}
	var replayRecord invoiceSnapshotResponse
	if err := json.Unmarshal(replayed.Body.Bytes(), &replayRecord); err != nil || replayRecord.ID != record.ID {
		t.Fatalf("same-key exact replay must return original invoice: record=%+v err=%v", replayRecord, err)
	}

	read := call(handler, http.MethodGet, invoiceAPIBase+"/"+record.ID, tokens.AccessToken, nil)
	if read.Code != http.StatusOK {
		t.Fatalf("read invoice status=%d body=%s", read.Code, read.Body.String())
	}
	listed := call(handler, http.MethodGet, invoiceAPIBase+"?limit=10", tokens.AccessToken, nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("bounded invoice export status=%d body=%s", listed.Code, listed.Body.String())
	}
	invalidLimit := call(handler, http.MethodGet, invoiceAPIBase+"?limit=101", tokens.AccessToken, nil)
	if invalidLimit.Code != http.StatusBadRequest {
		t.Fatalf("unbounded invoice export limit must be rejected: status=%d", invalidLimit.Code)
	}

	correction := call(handler, http.MethodPost, invoiceAPIBase+"/"+record.ID+"/corrections", tokens.AccessToken, map[string]any{
		"idempotency_key": "invoice-http-correction-"+suffix, "reason": "corrected issuer presentation",
	})
	if correction.Code != http.StatusCreated {
		t.Fatalf("create invoice correction status=%d body=%s", correction.Code, correction.Body.String())
	}
	var corrected invoiceSnapshotResponse
	if err := json.Unmarshal(correction.Body.Bytes(), &corrected); err != nil {
		t.Fatal(err)
	}
	if corrected.Version != 2 || corrected.CorrectionOfID != record.ID || corrected.CorrectionReason != "corrected issuer presentation" ||
		corrected.SourceOrderID != orderID || corrected.SubtotalMinor != record.SubtotalMinor {
		t.Fatalf("correction must append a new immutable version of the same source: %+v", corrected)
	}
	invalidFinancialCorrection := call(handler, http.MethodPost, invoiceAPIBase+"/"+record.ID+"/corrections", tokens.AccessToken, map[string]any{
		"idempotency_key": "invoice-http-invalid-correction-"+suffix, "reason": "missing compensating evidence",
		"financial_correction": true,
	})
	if invalidFinancialCorrection.Code != http.StatusBadRequest {
		t.Fatalf("financial correction without compensating journals must be rejected: status=%d", invalidFinancialCorrection.Code)
	}
	financialEvidenceUnavailable := call(handler, http.MethodPost, invoiceAPIBase+"/"+record.ID+"/corrections", tokens.AccessToken, map[string]any{
		"idempotency_key": "invoice-http-unverified-financial-correction-"+suffix,
		"reason": "compensation evidence must be verified",
		"financial_correction": true,
		"compensating_journal_ids": []string{"unverified-journal-"+suffix},
	})
	if financialEvidenceUnavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("financial correction without trusted evidence resolver must fail closed: status=%d body=%s", financialEvidenceUnavailable.Code, financialEvidenceUnavailable.Body.String())
	}

	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_invoices WHERE tenant_id=$1 AND order_id=$2", tenant, orderID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("expected one initial and one correction snapshot, got %d", count)
	}
}
