package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func applyProfessionalInvoiceHTTPSessionMigrations(t *testing.T, ctx context.Context, store *Store) {
	t.Helper()
	for _, name := range []string{"003_sessions.sql", "025_auth_devices.sql"} {
		migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = execMigrationScript(ctx, store.DB, migration); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

func assignProfessionalInvoiceOrder(t *testing.T, ctx context.Context, store *Store, tenant, orderID, providerID, suffix string, now time.Time) {
	t.Helper()
	var customerID string
	if err := store.DB.QueryRow(ctx, "SELECT customer_id FROM orders WHERE tenant_id=$1 AND id=$2", tenant, orderID).Scan(&customerID); err != nil {
		t.Fatal(err)
	}
	roundID := "professional-invoice-round-" + suffix
	offerID := "professional-invoice-offer-" + suffix
	assignmentID := "professional-invoice-assignment-" + suffix
	if _, err := store.DB.Exec(ctx, `
		INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id)
		VALUES($1,$2,1,1,1,$3,$4)
	`, roundID, orderID, now.Add(3*time.Hour), customerID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, `
		INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat',$7)
	`, offerID, roundID, orderID, providerID, now.Add(time.Hour), now.Add(2*time.Hour), now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "UPDATE dispatch_offers SET status='accepted',decided_at=$2 WHERE id=$1", offerID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id) VALUES($1,$2,$3,$4)", assignmentID, orderID, providerID, offerID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "UPDATE orders SET assigned_provider_id=$2 WHERE id=$1", orderID, providerID); err != nil {
		t.Fatal(err)
	}
}

func TestProfessionalInvoiceHTTPAssignmentScopedRequestAndRead(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	store := &Store{DB: pool}
	applyProfessionalInvoiceHTTPSessionMigrations(t, ctx, store)
	applyInvoiceStoreMigrations(t, pool, ctx)

	suffix := fmt.Sprint(time.Now().UnixNano())
	tenant := platformTenantID
	seedOrderPaymentAttributionMarket(t, ctx, store.DB, "OM", "OMR", true)

	professionalID := newTestIdentity(t, ctx, store.DB)
	if err := store.EnsureIdentityMembership(ctx, professionalID, tenant, RoleProfessional); err != nil {
		t.Fatal(err)
	}
	otherProfessionalID := newTestIdentity(t, ctx, store.DB)
	if err := store.EnsureIdentityMembership(ctx, otherProfessionalID, tenant, RoleProfessional); err != nil {
		t.Fatal(err)
	}
	providerID := "professional-invoice-provider-" + suffix
	otherProviderID := "professional-invoice-other-provider-" + suffix
	now := time.Now().UTC().Truncate(time.Second)
	for _, item := range []struct{ id, identity string }{
		{providerID, professionalID}, {otherProviderID, otherProfessionalID},
	} {
		if _, err := store.DB.Exec(ctx, `
			INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
			VALUES($1,$2,$3,'Verified invoice professional',true,$4,$2)
		`, item.id, item.identity, tenant, now); err != nil {
			t.Fatal(err)
		}
	}

	categoryID, menuID, priceID := "professional-invoice-category-"+suffix, "professional-invoice-menu-"+suffix, "professional-invoice-price-"+suffix
	serviceCode := "professional-invoice-service-" + suffix
	if _, err := store.DB.Exec(ctx, "INSERT INTO service_categories(id,slug,display_name) VALUES($1,$2,'Professional Invoice HTTP')", categoryID, "professional-invoice-category-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "INSERT INTO service_price_menus(id,category_id,service_code) VALUES($1,$2,$3)", menuID, categoryID, serviceCode); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency) VALUES($1,$2,1,5000,'OMR')", priceID, menuID); err != nil {
		t.Fatal(err)
	}
	makeOrder := func(orderSuffix string, assigned bool) string {
		t.Helper()
		customer := seedOrderPaymentAttributionCustomer(t, ctx, store.DB, tenant)
		orderID := seedOrderPaymentAttributionOrder(t, ctx, store.DB, tenant, customer.SubjectID, "requested", "OM", "OMR", 5000)
		if _, updateErr := store.DB.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", orderID, priceID); updateErr != nil {
			t.Fatal(updateErr)
		}
		if assigned {
			assignProfessionalInvoiceOrder(t, ctx, store, tenant, orderID, providerID, orderSuffix, now)
		}
		op, _ := createSucceededOrderCapture(t, ctx, store.DB, store, customer, orderID,
			"professional-invoice-capture-"+orderSuffix, "professionalinvoice"+orderSuffix, 5000, "OMR")
		if _, attrErr := store.AttributeSuccessfulOrderCapture(ctx, op.ID); attrErr != nil {
			t.Fatalf("attribute professional invoice capture: %v", attrErr)
		}
		return orderID
	}
	orderID := makeOrder(suffix+"-one", true)
	secondOrderID := makeOrder(suffix+"-two", true)
	unassignedOrderID := makeOrder(suffix+"-unassigned", false)
	unattributedCustomer := seedOrderPaymentAttributionCustomer(t, ctx, store.DB, tenant)
	unattributedOrderID := seedOrderPaymentAttributionOrder(t, ctx, store.DB, tenant, unattributedCustomer.SubjectID, "requested", "OM", "OMR", 5000)
	if _, err := store.DB.Exec(ctx, "UPDATE orders SET price_version_id=$2 WHERE id=$1", unattributedOrderID, priceID); err != nil {
		t.Fatal(err)
	}
	assignProfessionalInvoiceOrder(t, ctx, store, tenant, unattributedOrderID, providerID, suffix+"-unattributed", now)

	approver := seedFinanceApplicationOperator(t, ctx, store.DB, tenant, ActionFinanceTaxConfigApprove)
	manager := seedFinanceApplicationOperator(t, ctx, store.DB, tenant, ActionFinanceTaxConfigManage)
	issuer := seedFinanceApplicationOperator(t, ctx, store.DB, tenant,
		ActionFinanceInvoiceIssue, ActionFinanceInvoiceRead, ActionFinanceInvoiceCorrect, ActionFinanceInvoiceExport)
	rule := InvoiceTaxRule{
		ID: "professional-invoice-http-tax-" + suffix, Version: 1, MarketID: "OM",
		JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat", Currency: "OMR",
		RateNumerator: 5, RateDenominator: 100, RoundingMode: InvoiceRoundHalfUp,
		EffectiveFrom: now.Add(-time.Hour), ApprovedBy: approver.SubjectID,
		ApprovalReference: "adopter-approved-professional-invoice-http-" + suffix, ApprovedAt: now.Add(-30 * time.Minute),
	}
	if err := store.CreateInvoiceTaxRuleRevision(ctx, manager, tenant, rule); err != nil {
		t.Fatalf("create approved invoice tax rule: %v", err)
	}

	phoneFor := func(identityID string) string {
		t.Helper()
		var phone string
		if err := store.DB.QueryRow(ctx, "SELECT phone_e164 FROM phone_identities WHERE id=$1", identityID).Scan(&phone); err != nil {
			t.Fatal(err)
		}
		return phone
	}
	pepper := []byte("professional-invoice-http-session-pepper-at-least-32-bytes")
	professionalTokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: phoneFor(professionalID)}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	otherTokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: phoneFor(otherProfessionalID)}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	operatorTokens, err := store.IssueSession(ctx, VerifiedIdentity{phone: phoneFor(issuer.SubjectID)}, pepper, 15*time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	resolver := invoicePolicyResolverFunc(func(_ context.Context, tenantID string, source InvoiceSourceSnapshot, marketCode string, at time.Time) (InvoiceIssuePolicy, error) {
		if tenantID != tenant || marketCode != "OM" || source.OrderCurrency != "OMR" ||
			source.OrderAmountMinor != 5000 || len(source.Lines) != 1 || at.IsZero() {
			t.Fatalf("policy resolver received untrusted professional source: tenant=%s market=%s source=%+v", tenantID, marketCode, source)
		}
		return InvoiceIssuePolicy{
			IssuerReference: "approved-professional-issuer-" + suffix,
			TaxInputs: []InvoiceTaxInput{{
				JurisdictionCode: "OM", TaxCategory: "standard", ComponentCode: "vat",
				TaxableMinor: source.OrderAmountMinor,
			}},
		}, nil
	})
	handler := &Handler{
		Store: store, SessionPepper: pepper, DefaultTenantID: tenant,
		InvoicePolicyResolver: resolver,
	}
	call := func(target *Handler, method, path, token string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		if payload != nil {
			if err := json.NewEncoder(&body).Encode(payload); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &body)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		target.ServeHTTP(rec, req)
		return rec
	}

	requestPayload := map[string]string{"order_id": orderID, "idempotency_key": "professional-invoice-request-" + suffix}
	created := call(handler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken, requestPayload)
	if created.Code != http.StatusCreated {
		t.Fatalf("professional invoice request status=%d body=%s", created.Code, created.Body.String())
	}
	if created.Header().Get("Cache-Control") != "no-store" || created.Header().Get("Location") == "" {
		t.Fatalf("professional invoice request missing no-store or Location header: %#v", created.Header())
	}
	var first invoiceSnapshotResponse
	if err := json.Unmarshal(created.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.ID == "" || first.SourceOrderID != orderID || first.Status != "snapshot" ||
		len(first.TaxComponents) != 1 || first.TaxComponents[0].TaxMinor != 250 {
		t.Fatalf("unexpected professional invoice request snapshot: %+v", first)
	}
	for _, secret := range []string{"payment_operation_ids", "ledger_journal_ids", "approval_reference", "rate_numerator", "approved_by", "request_hash"} {
		if strings.Contains(created.Body.String(), secret) {
			t.Fatalf("professional invoice response leaked %q: %s", secret, created.Body.String())
		}
	}

	replay := call(handler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken, requestPayload)
	if replay.Code != http.StatusCreated {
		t.Fatalf("idempotent professional request status=%d body=%s", replay.Code, replay.Body.String())
	}
	var replayed invoiceSnapshotResponse
	if err := json.Unmarshal(replay.Body.Bytes(), &replayed); err != nil {
		t.Fatal(err)
	}
	if replayed.ID != first.ID || replayed.Version != first.Version {
		t.Fatalf("idempotent replay created a new snapshot: first=%+v replay=%+v", first, replayed)
	}

	changedPayload := map[string]string{"order_id": secondOrderID, "idempotency_key": requestPayload["idempotency_key"]}
	conflict := call(handler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken, changedPayload)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("changed request payload must conflict: status=%d body=%s", conflict.Code, conflict.Body.String())
	}

	detail := call(handler, http.MethodGet, professionalInvoicesPath+"/"+first.ID, professionalTokens.AccessToken, nil)
	if detail.Code != http.StatusOK || detail.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("professional invoice detail status=%d body=%s headers=%#v", detail.Code, detail.Body.String(), detail.Header())
	}

	list := call(handler, http.MethodGet, professionalInvoicesPath+"?limit=10", professionalTokens.AccessToken, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("professional invoice list status=%d body=%s", list.Code, list.Body.String())
	}
	var listed []invoiceSnapshotResponse
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != first.ID {
		t.Fatalf("professional invoice list is not assignment-scoped: %+v", listed)
	}

	correctionPayload := invoiceCorrectionRequest{
		IdempotencyKey: "professional-visible-correction-" + suffix,
		Reason: "approved non-financial correction for assigned order",
		FinancialCorrection: false,
	}
	correction := call(handler, http.MethodPost, invoiceAPIBase+"/"+first.ID+"/corrections", operatorTokens.AccessToken, correctionPayload)
	if correction.Code != http.StatusCreated {
		t.Fatalf("Finance operator correction status=%d body=%s", correction.Code, correction.Body.String())
	}
	var corrected invoiceSnapshotResponse
	if err := json.Unmarshal(correction.Body.Bytes(), &corrected); err != nil {
		t.Fatal(err)
	}
	if corrected.CorrectionOfID != first.ID || corrected.FinancialCorrection {
		t.Fatalf("unexpected linked correction record: %+v", corrected)
	}

	professionalCorrection := call(handler, http.MethodGet, professionalInvoicesPath+"/"+corrected.ID, professionalTokens.AccessToken, nil)
	if professionalCorrection.Code != http.StatusOK {
		t.Fatalf("professional cannot read linked correction: status=%d body=%s", professionalCorrection.Code, professionalCorrection.Body.String())
	}
	afterCorrection := call(handler, http.MethodGet, professionalInvoicesPath+"?limit=10", professionalTokens.AccessToken, nil)
	if afterCorrection.Code != http.StatusOK {
		t.Fatalf("professional invoice list after correction status=%d body=%s", afterCorrection.Code, afterCorrection.Body.String())
	}
	if err := json.Unmarshal(afterCorrection.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 {
		t.Fatalf("professional invoice list must include immutable correction version: %+v", listed)
	}

	otherDetail := call(handler, http.MethodGet, professionalInvoicesPath+"/"+first.ID, otherTokens.AccessToken, nil)
	if otherDetail.Code != http.StatusNotFound {
		t.Fatalf("unassigned professional must not read another professional's invoice: status=%d body=%s", otherDetail.Code, otherDetail.Body.String())
	}
	otherList := call(handler, http.MethodGet, professionalInvoicesPath, otherTokens.AccessToken, nil)
	if otherList.Code != http.StatusOK {
		t.Fatalf("unassigned professional list status=%d body=%s", otherList.Code, otherList.Body.String())
	}
	var otherListed []invoiceSnapshotResponse
	if err := json.Unmarshal(otherList.Body.Bytes(), &otherListed); err != nil {
		t.Fatal(err)
	}
	if len(otherListed) != 0 {
		t.Fatalf("unassigned professional received tenant-wide invoice data: %+v", otherListed)
	}

	unassigned := call(handler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken,
		map[string]string{"order_id": unassignedOrderID, "idempotency_key": "unassigned-" + suffix})
	if unassigned.Code != http.StatusForbidden {
		t.Fatalf("professional request for unassigned order status=%d body=%s", unassigned.Code, unassigned.Body.String())
	}
	unattributed := call(handler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken,
		map[string]string{"order_id": unattributedOrderID, "idempotency_key": "unattributed-" + suffix})
	if unattributed.Code != http.StatusConflict {
		t.Fatalf("professional request without successful capture attribution must fail closed: status=%d body=%s", unattributed.Code, unattributed.Body.String())
	}
	professionalCorrectionAttempt := call(handler, http.MethodPost, professionalInvoicesPath+"/"+first.ID+"/corrections", professionalTokens.AccessToken,
		map[string]any{"idempotency_key": "not-allowed", "reason": "must be Finance-only"})
	if professionalCorrectionAttempt.Code != http.StatusForbidden {
		t.Fatalf("professional must not create corrections: status=%d body=%s", professionalCorrectionAttempt.Code, professionalCorrectionAttempt.Body.String())
	}

	noPolicyHandler := &Handler{Store: store, SessionPepper: pepper, DefaultTenantID: tenant}
	noPolicy := call(noPolicyHandler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken,
		map[string]string{"order_id": secondOrderID, "idempotency_key": "missing-policy-" + suffix})
	if noPolicy.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing adopter policy must fail closed: status=%d body=%s", noPolicy.Code, noPolicy.Body.String())
	}

	badPolicyHandler := &Handler{Store: store, SessionPepper: pepper, DefaultTenantID: tenant,
		InvoicePolicyResolver: invoicePolicyResolverFunc(func(_ context.Context, _ string, source InvoiceSourceSnapshot, _ string, _ time.Time) (InvoiceIssuePolicy, error) {
			return InvoiceIssuePolicy{
				IssuerReference: "approved-professional-issuer-" + suffix,
				TaxInputs: []InvoiceTaxInput{{
					JurisdictionCode: "OM", TaxCategory: "unconfigured-professional-category",
					ComponentCode: "vat", TaxableMinor: source.OrderAmountMinor,
				}},
			}, nil
		}),
	}
	badPolicy := call(badPolicyHandler, http.MethodPost, professionalInvoiceRequestPath, professionalTokens.AccessToken,
		map[string]string{"order_id": secondOrderID, "idempotency_key": "missing-tax-rule-" + suffix})
	if badPolicy.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing approved tax rule must fail closed: status=%d body=%s", badPolicy.Code, badPolicy.Body.String())
	}
}
