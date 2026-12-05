package marketplace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func prepareProfessionalCRMSchema(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	for _, name := range []string{
		"004_catalog.sql", "005_pricing.sql", "006_provider_eligibility.sql",
		"008_catalog_localization.sql", "018_dispatch_offers.sql",
		"045_finance_case_workflows.sql", "047_professional_export_audits.sql",
		"056_finance_case_settlement_mappings.sql", "058_chargeback_terminal_reversal_mapping.sql", "061_finance_case_terminal_evidence.sql",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil { t.Fatalf("read %s: %v", name, err) }
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
}

type testProfessionalExportAuditor struct {
	mu sync.Mutex
	records map[string]ProfessionalExportAuditRecord
	createdAt map[string]time.Time
}

func (a *testProfessionalExportAuditor) RecordOrReplay(_ context.Context, tx pgx.Tx, record ProfessionalExportAuditRecord) (time.Time, error) {
	if tx == nil {
		return time.Time{}, errors.New("audit must share the export transaction")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, ok := a.records[record.ExportID]; ok {
		if existing != record {
			return time.Time{}, ErrProfessionalExportIdempotencyConflict
		}
		return a.createdAt[record.ExportID], nil
	}
	created := time.Now().UTC()
	a.records[record.ExportID] = record
	a.createdAt[record.ExportID] = created
	return created, nil
}

func TestProfessionalCRMPrivacyAndBounds(t *testing.T) {
	if got := maskProfessionalContact("+96899123456"); got != "••••••••56" {
		t.Fatalf("masked phone = %q", got)
	}
	if got := maskProfessionalContact("not-a-phone"); got != "" {
		t.Fatalf("invalid phone must not be exposed: %q", got)
	}
	if _, err := professionalCRMLimit(-1); !errors.Is(err, ErrProfessionalCRMInput) {
		t.Fatalf("negative CRM limit must fail: %v", err)
	}
	if _, err := professionalCRMLimit(professionalCRMMaxLimit + 1); !errors.Is(err, ErrProfessionalCRMInput) {
		t.Fatalf("excessive CRM limit must fail: %v", err)
	}
	if err := validateProfessionalPeriod(time.Now(), time.Now().Add(-time.Hour)); !errors.Is(err, ErrProfessionalCRMInput) {
		t.Fatalf("reversed report period must fail: %v", err)
	}
	if err := authorizeProfessionalCRM(Actor{SubjectID: "p", TenantID: "t", Role: RoleCustomer}); !errors.Is(err, ErrProfessionalCRMForbidden) {
		t.Fatalf("non-professional role must fail closed: %v", err)
	}
}

func TestProfessionalCSVRedactsContactAndMoney(t *testing.T) {
	now := time.Now().UTC()
	country, region, city, area := "OM", "Muscat", "Muscat", "Al-Khuwair"
	data, err := professionalCSV([]ProfessionalCRMJob{{
		OrderID: "order-safe", Status: "completed", CreatedAt: now,
		CountryCode: &country, RegionCode: &region, CityCode: &city, AreaCode: &area,
		CustomerPhoneMasked: "••••••••56",
	}})
	if err != nil {
		t.Fatal(err)
	}
	output := string(data)
	for _, forbidden := range []string{"••••", "phone", "amount_minor", "currency", "OMR"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("CSV unexpectedly contains sensitive/contact or financial field %q: %s", forbidden, output)
		}
	}
	if !strings.Contains(output, "order-safe") {
		t.Fatalf("CSV omitted the authorized job identifier: %s", output)
	}
	formula := " =1+1"
	formulaData, err := professionalCSV([]ProfessionalCRMJob{{OrderID: "formula-safe", AreaCode: &formula, CreatedAt: now}})
	if err != nil || !strings.Contains(string(formulaData), "' =1+1") {
		t.Fatalf("spreadsheet formula cells must be neutralized: %s err=%v", formulaData, err)
	}
	tooLarge := []ProfessionalCRMJob{{OrderID: strings.Repeat("x", professionalExportMaxBytes)}}
	if _, err = professionalCSV(tooLarge); !errors.Is(err, ErrProfessionalExportTooLarge) {
		t.Fatalf("oversized CSV must be rejected: %v", err)
	}
}

func TestProfessionalCRMIsolationReportsAndExportAuditContractPostgres(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	prepareProfessionalCRMSchema(t, ctx, pool)
	var err error

	id := func() string {
		value, idErr := newID()
		if idErr != nil {
			t.Fatal(idErr)
		}
		return value
	}
	tenantA, tenantB := "crm-a-"+id(), "crm-b-"+id()
	professionalA, professionalOther, professionalB := id(), id(), id()
	customerA, customerOther, customerB := id(), id(), id()
	customerPhone := "+19985551234"
	for i, identity := range []string{professionalA, professionalOther, professionalB, customerA, customerOther, customerB} {
		phone := fmt.Sprintf("+1998%011d", (time.Now().UnixNano()+int64(i))%100_000_000_000)
		if identity == customerA {
			phone = customerPhone
		}
		if _, err = pool.Exec(ctx, `INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`, identity, phone); err != nil {
			t.Fatal(err)
		}
	}
	providerAID, providerOtherID, providerBID := "provider-a-"+id(), "provider-other-"+id(), "provider-b-"+id()
	for _, provider := range []struct{ id, identity, tenant string }{
		{id: providerAID, identity: professionalA, tenant: tenantA},
		{id: providerOtherID, identity: professionalOther, tenant: tenantA},
		{id: providerBID, identity: professionalB, tenant: tenantB},
	} {
		if _, err = pool.Exec(ctx, `
			INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name)
			VALUES($1,$2,$3,'CRM integration professional')
		`, provider.id, provider.identity, provider.tenant); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	insertOrder := func(customer, key, currency, tenant, provider string, created time.Time) string {
		orderID := "crm-order-"+id()
		_, insertErr := pool.Exec(ctx, `
			INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,
				tenant_id,assigned_provider_id,created_at,updated_at)
			VALUES($1,$2,$3,12345,$4,'completed',$5,NULLIF($6,''),$7,$7)
		`, orderID, customer, key, currency, tenant, provider, created)
		if insertErr != nil {
			t.Fatal(insertErr)
		}
		return orderID
	}
	orderOMR := insertOrder(customerA, "crm-a-omr-"+id(), "OMR", tenantA, providerAID, now.Add(-3*time.Minute))
	orderUSD := insertOrder(customerA, "crm-a-usd-"+id(), "USD", tenantA, providerAID, now.Add(-2*time.Minute))
	otherProviderOrder := insertOrder(customerOther, "crm-other-"+id(), "OMR", tenantA, providerOtherID, now.Add(-time.Minute))
	crossTenantOrder := insertOrder(customerB, "crm-b-"+id(), "OMR", tenantB, providerBID, now)
	unassignedOrder := insertOrder(customerA, "crm-unassigned-"+id(), "OMR", tenantA, "", now)

	actor := Actor{SubjectID: professionalA, TenantID: tenantA, Role: RoleProfessional}
	store := &Store{DB: pool}
	page, err := store.ListProfessionalCRM(ctx, actor, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || !page.HasMore || page.NextCursor == nil {
		t.Fatalf("expected a bounded first page: %#v", page)
	}
	if page.Items[0].CustomerPhoneMasked != "••••••••34" {
		t.Fatalf("customer contact must be masked to the final two digits: %#v", page.Items[0])
	}
	secondPage, err := store.ListProfessionalCRM(ctx, actor, 10, page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondPage.Items) != 1 || secondPage.HasMore {
		t.Fatalf("expected only the second assigned job: %#v", secondPage)
	}
	seen := map[string]bool{page.Items[0].OrderID: true, secondPage.Items[0].OrderID: true}
	if !seen[orderOMR] || !seen[orderUSD] || seen[otherProviderOrder] || seen[crossTenantOrder] || seen[unassignedOrder] {
		t.Fatalf("CRM crossed tenant/assignment boundary or omitted assigned work: %#v", seen)
	}
	if _, err = store.GetProfessionalCRMJob(ctx, actor, crossTenantOrder); !errors.Is(err, ErrProfessionalCRMJobNotFound) {
		t.Fatalf("cross-tenant job must be indistinguishable from missing: %v", err)
	}
	if _, err = store.GetProfessionalCRMJob(ctx, actor, unassignedOrder); !errors.Is(err, ErrProfessionalCRMJobNotFound) {
		t.Fatalf("unassigned job must not be visible: %v", err)
	}
	if _, err = store.GetProfessionalCRMJob(ctx, actor, otherProviderOrder); !errors.Is(err, ErrProfessionalCRMJobNotFound) {
		t.Fatalf("job assigned to another same-tenant professional must not be visible: %v", err)
	}
	otherTenantPage, err := store.ListProfessionalCRM(ctx, Actor{SubjectID: professionalA, TenantID: tenantB, Role: RoleProfessional}, 10, nil)
	if err != nil || len(otherTenantPage.Items) != 0 {
		t.Fatalf("professional without a tenant-B provider assignment must see no jobs: %#v %v", otherTenantPage, err)
	}

	from, to := now.Add(-time.Hour), now.Add(time.Hour)
	report, err := store.GetProfessionalIncomeReport(ctx, actor, from, to, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !report.IncomeAttributionAvailable || report.IncludedSources != 0 || len(report.Sources) != 0 || len(report.TotalsByCurrency) != 0 || report.ExcludedCount != 2 || len(report.ExcludedOrders) != 2 {
		t.Fatalf("missing professional payable allocation must be explicit and excluded: %#v", report)
	}
	currencies := map[string]bool{}
	for _, item := range report.ExcludedOrders {
		currencies[item.Currency] = true
		if item.Status != "professional_income_unavailable" || item.Reason != "missing_order_payment_attribution" {
			t.Fatalf("income attribution gap must have a reason: %#v", item)
		}
	}
	if !currencies["OMR"] || !currencies["USD"] {
		t.Fatalf("source currencies must remain distinct, got %#v", currencies)
	}

	var journalsBefore, entriesBefore, paymentsBefore, paymentEventsBefore, linksBefore int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM ledger_journals").Scan(&journalsBefore); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM ledger_entries").Scan(&entriesBefore); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_operations").Scan(&paymentsBefore); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_operation_events").Scan(&paymentEventsBefore); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_ledger_links").Scan(&linksBefore); err != nil {
		t.Fatal(err)
	}
	exportRequest := ProfessionalCRMExportRequest{
		IdempotencyKey: "crm-export-"+id(), From: from, To: to, Limit: 10,
	}
	auditor := store.ProfessionalExportAuditor()
	exported, err := store.ExportProfessionalCRM(ctx, actor, exportRequest, auditor)
	if err != nil { t.Fatal(err) }
	if exported.Rows != 2 || len(exported.CSV) == 0 || bytes.Contains(exported.CSV, []byte(customerPhone)) {
		t.Fatalf("export must be bounded and redact contact data: %#v", exported)
	}
	replayed, err := store.ExportProfessionalCRM(ctx, actor, exportRequest, auditor)
	if err != nil { t.Fatalf("same export request should replay idempotently: %v", err) }
	if replayed.ID != exported.ID || replayed.SHA256 != exported.SHA256 ||
		!bytes.Equal(replayed.CSV, exported.CSV) || !replayed.CreatedAt.Equal(exported.CreatedAt) {
		t.Fatalf("export replay changed its result: first=%#v replay=%#v", exported, replayed)
	}
	var concurrent sync.WaitGroup
	concurrentErrs:=make(chan error,4)
	for range 4 {
		concurrent.Add(1)
		go func(){
			defer concurrent.Done()
			got,exportErr:=store.ExportProfessionalCRM(ctx,actor,exportRequest,auditor)
			if exportErr!=nil { concurrentErrs<-exportErr;return }
			if got.ID!=exported.ID || got.SHA256!=exported.SHA256 || !got.CreatedAt.Equal(exported.CreatedAt) {
				concurrentErrs<-fmt.Errorf("concurrent replay returned different audit metadata")
			}
		}()
	}
	concurrent.Wait();close(concurrentErrs)
	for concurrentErr:=range concurrentErrs { t.Fatal(concurrentErr) }
	changedRequest := exportRequest
	changedRequest.Limit = 9
	if _, err = store.ExportProfessionalCRM(ctx, actor, changedRequest, auditor); !errors.Is(err, ErrProfessionalExportIdempotencyConflict) {
		t.Fatalf("same key with changed request must conflict: %v", err)
	}
	_ = insertOrder(customerA,"crm-audit-content-change-"+id(),"OMR",tenantA,providerAID,now.Add(-30*time.Second))
	if _,err=store.ExportProfessionalCRM(ctx,actor,exportRequest,auditor);!errors.Is(err,ErrProfessionalExportIdempotencyConflict) {
		t.Fatalf("same key with changed export content must conflict: %v",err)
	}
	var audit ProfessionalExportAuditRecord
	var auditCreatedAt time.Time
	if err = pool.QueryRow(ctx,`
		SELECT export_id,tenant_id,actor_identity_id,request_sha256,content_sha256,
			row_count,format,period_start,period_end,created_at
		FROM professional_export_audits WHERE export_id=$1
	`,exported.ID).Scan(&audit.ExportID,&audit.TenantID,&audit.ActorIdentityID,&audit.RequestSHA256,
		&audit.ContentSHA256,&audit.Rows,&audit.Format,&audit.PeriodStart,&audit.PeriodEnd,&auditCreatedAt);err!=nil{t.Fatal(err)}
	if !auditCreatedAt.Equal(exported.CreatedAt) || audit.TenantID!=tenantA ||
		audit.ActorIdentityID!=professionalA || audit.ContentSHA256!=exported.SHA256 ||
		audit.Rows!=2 || audit.Format!="csv" {
		t.Fatalf("audit record must contain scoped metadata and hashes only: %#v",audit)
	}
	if _,err=pool.Exec(ctx,`UPDATE professional_export_audits SET row_count=row_count+1 WHERE export_id=$1`,exported.ID);err==nil {
		t.Fatal("professional export audit update unexpectedly succeeded")
	}
	if _,err=pool.Exec(ctx,`DELETE FROM professional_export_audits WHERE export_id=$1`,exported.ID);err==nil {
		t.Fatal("professional export audit delete unexpectedly succeeded")
	}
	if _,err=pool.Exec(ctx,`TRUNCATE professional_export_audits`);err==nil {
		t.Fatal("professional export audit truncate unexpectedly succeeded")
	}
	crossActorRecord:=audit
	crossActorRecord.ActorIdentityID=professionalOther
	crossActorTx,beginErr:=pool.Begin(ctx);if beginErr!=nil{t.Fatal(beginErr)}
	if _,auditErr:=auditor.RecordOrReplay(ctx,crossActorTx,crossActorRecord);!errors.Is(auditErr,ErrProfessionalExportIdempotencyConflict) {
		_ = crossActorTx.Rollback(ctx)
		t.Fatalf("cross-actor replay must conflict: %v",auditErr)
	}
	_ = crossActorTx.Rollback(ctx)
	crossTenantRecord:=audit
	crossTenantRecord.TenantID=tenantB
	crossTenantTx,beginErr:=pool.Begin(ctx);if beginErr!=nil{t.Fatal(beginErr)}
	if _,auditErr:=auditor.RecordOrReplay(ctx,crossTenantTx,crossTenantRecord);!errors.Is(auditErr,ErrProfessionalExportIdempotencyConflict) {
		_ = crossTenantTx.Rollback(ctx)
		t.Fatalf("cross-tenant replay must conflict: %v",auditErr)
	}
	_ = crossTenantTx.Rollback(ctx)
	rollbackRecord:=audit
	rollbackRecord.ExportID=professionalExportID(actor,"rollback-"+id())
	rollbackTx,beginErr:=pool.Begin(ctx);if beginErr!=nil{t.Fatal(beginErr)}
	if _,auditErr:=auditor.RecordOrReplay(ctx,rollbackTx,rollbackRecord);auditErr!=nil {
		_ = rollbackTx.Rollback(ctx)
		t.Fatal(auditErr)
	}
	if err=rollbackTx.Rollback(ctx);err!=nil{t.Fatal(err)}
	var rolledBackCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM professional_export_audits WHERE export_id=$1`,rollbackRecord.ExportID).Scan(&rolledBackCount);err!=nil{t.Fatal(err)}
	if rolledBackCount!=0{t.Fatalf("caller transaction rollback left %d export audit rows",rolledBackCount)}
	var bodyColumns int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='professional_export_audits' AND column_name IN ('csv','csv_body','payload','customer_phone','payment_data')`).Scan(&bodyColumns);err!=nil{t.Fatal(err)}
	if bodyColumns!=0{t.Fatalf("export audit table contains %d forbidden body/PII columns",bodyColumns)}

	if _, err = store.ExportProfessionalCRM(ctx, actor, exportRequest, nil); !errors.Is(err, ErrProfessionalExportAuditUnavailable) {
		t.Fatalf("exports must fail closed without an audit adapter: %v", err)
	}
	var journalsAfter, entriesAfter, paymentsAfter, paymentEventsAfter, linksAfter int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM ledger_journals").Scan(&journalsAfter); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM ledger_entries").Scan(&entriesAfter); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_operations").Scan(&paymentsAfter); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_operation_events").Scan(&paymentEventsAfter); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_ledger_links").Scan(&linksAfter); err != nil {
		t.Fatal(err)
	}
	if journalsAfter != journalsBefore || entriesAfter != entriesBefore || paymentsAfter != paymentsBefore ||
		paymentEventsAfter != paymentEventsBefore || linksAfter != linksBefore {
		t.Fatalf("CRM/report/export mutated Finance records: journals %d→%d entries %d→%d payments %d→%d payment events %d→%d links %d→%d",
			journalsBefore, journalsAfter, entriesBefore, entriesAfter, paymentsBefore, paymentsAfter,
			paymentEventsBefore, paymentEventsAfter, linksBefore, linksAfter)
	}
}


func TestProfessionalIncomeReportUsesFinancePayableAllocationsPostgres(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	prepareProfessionalCRMSchema(t, ctx, pool)
	store := &Store{DB: pool}

	tenant := "crm-income-" + newTestID(t)
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	professionalIdentity := newTestIdentity(t, ctx, pool)
	providerID := "crm-income-provider-" + newTestID(t)
	if _, err := pool.Exec(ctx, `INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name)
		VALUES($1,$2,$3,'Professional income test provider')`, providerID, professionalIdentity, tenant); err != nil {
		t.Fatal(err)
	}
	professional := Actor{SubjectID: professionalIdentity, TenantID: tenant, Role: RoleProfessional}
	requester := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceCaseManage)
	approver := seedFinanceApplicationOperator(t, ctx, pool, tenant,
		ActionFinanceCaseManage, ActionFinanceCaseSettlementMappingsManage)

	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "US", "USD", true)
	now := time.Now().UTC().Truncate(time.Microsecond)
	insertAssignedOrder := func(currency, market string) string {
		orderID := "crm-income-order-" + newTestID(t)
		if _, err := pool.Exec(ctx, `INSERT INTO orders(
			id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,
			assigned_provider_id,scheduled_at,country_code,region_code,city_code,area_code,created_at,updated_at
		) VALUES($1,$2,$3,12345,$4,'requested',$5,$6,now(),$7,'muscat','muscat','al-khuwair',$8,$8)`,
			orderID, customer.SubjectID, "income-order-key-"+orderID, currency, tenant, providerID, market, now); err != nil {
			t.Fatal(err)
		}
		return orderID
	}
	orderOMR := insertAssignedOrder("OMR", "OM")
	orderUSD := insertAssignedOrder("USD", "US")
	orderGrossOnly := insertAssignedOrder("OMR", "OM")
	orderMissingAttribution := insertAssignedOrder("OMR", "OM")

	captureOMR, captureJournalOMR := createSucceededOrderCapture(t, ctx, pool, store, customer,
		orderOMR, "income-capture-"+orderOMR, "income-omr-"+newTestID(t), 12345, "OMR")
	attributionOMR, err := store.AttributeSuccessfulOrderCapture(ctx, captureOMR.ID)
	if err != nil { t.Fatal(err) }
	captureUSD, captureJournalUSD := createSucceededOrderCapture(t, ctx, pool, store, customer,
		orderUSD, "income-capture-"+orderUSD, "income-usd-"+newTestID(t), 12345, "USD")
	attributionUSD, err := store.AttributeSuccessfulOrderCapture(ctx, captureUSD.ID)
	if err != nil { t.Fatal(err) }
	captureGrossOnly, grossCaptureJournal := createSucceededOrderCapture(t, ctx, pool, store, customer,
		orderGrossOnly, "income-capture-"+orderGrossOnly, "income-gross-"+newTestID(t), 12345, "OMR")
	if _, err = store.AttributeSuccessfulOrderCapture(ctx, captureGrossOnly.ID); err != nil { t.Fatal(err) }

	suffix := newTestID(t)[:8]
	payableOMR, err := store.CreateLedgerAccount(ctx, "crm_income_payable_omr_"+suffix, "OMR", "credit")
	if err != nil { t.Fatal(err) }
	cashOMR, err := store.CreateLedgerAccount(ctx, "crm_income_cash_omr_"+suffix, "OMR", "debit")
	if err != nil { t.Fatal(err) }
	payableUSD, err := store.CreateLedgerAccount(ctx, "crm_income_payable_usd_"+suffix, "USD", "credit")
	if err != nil { t.Fatal(err) }
	cashUSD, err := store.CreateLedgerAccount(ctx, "crm_income_cash_usd_"+suffix, "USD", "debit")
	if err != nil { t.Fatal(err) }

	payoutMappingOMR, err := store.CreateFinanceCaseSettlementMapping(ctx, approver, FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCasePayout,
		DebitAccountID: payableOMR.ID, CreditAccountID: cashOMR.ID,
		DebitAccountRole: FinanceSettlementRoleProfessionalPayable, CreditAccountRole: FinanceSettlementRoleCashClearing,
	}, "Professional OMR payout settlement mapping")
	if err != nil { t.Fatal(err) }
	reversalMappingOMR, err := store.CreateFinanceCaseSettlementMapping(ctx, approver, FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCasePayoutReversal,
		DebitAccountID: cashOMR.ID, CreditAccountID: payableOMR.ID,
		DebitAccountRole: FinanceSettlementRoleCashClearing, CreditAccountRole: FinanceSettlementRoleProfessionalPayable,
		ReversesMappingID: payoutMappingOMR.ID,
	}, "Exact inverse of professional OMR payout mapping")
	if err != nil { t.Fatal(err) }
	payoutMappingUSD, err := store.CreateFinanceCaseSettlementMapping(ctx, approver, FinanceCaseSettlementMappingInput{
		MarketID: "US", Currency: "USD", CaseType: FinanceCasePayout,
		DebitAccountID: payableUSD.ID, CreditAccountID: cashUSD.ID,
		DebitAccountRole: FinanceSettlementRoleProfessionalPayable, CreditAccountRole: FinanceSettlementRoleCashClearing,
	}, "Professional USD payout settlement mapping")
	if err != nil { t.Fatal(err) }

	fakeProvider := NewFakePaymentProvider(FakeProviderSuccess, []byte("offline-crm-income-webhook-secret-at-least-32-bytes"))
	verifier := PaymentProviderFinanceCaseWebhookVerifier{Provider: fakeProvider, ProviderCode: "fake"}
	createReconciledPayout := func(orderID string, operation PaymentOperation, sourceJournal string, amount int64,
		currency string, payable, cash LedgerAccount) (FinanceCase, string) {
		key := "crm-professional-payout-" + orderID
		input := FinanceCaseInput{CaseType: FinanceCasePayout, OrderID: orderID,
			SourcePaymentOperationID: operation.ID, SourceJournalID: sourceJournal, ProviderCode: "fake",
			ProviderIdempotencyKey: key, AmountMinor: amount, Currency: currency,
			Reason: "Approved professional payable allocation"}
		financeCase, _, createErr := store.CreateFinanceCase(ctx, requester, input)
		if createErr != nil { t.Fatalf("create payout case: %v", createErr) }
		financeCase, createErr = store.AcceptFinanceCase(ctx, approver, financeCase.ID, "Approve payout allocation")
		if createErr != nil { t.Fatalf("accept payout case: %v", createErr) }
		event := PaymentWebhook{EventID: "evt-" + key, OperationKey: key, Status: "succeeded",
			ExternalReference: "provider-" + key, AmountMinor: amount, Currency: currency}
		payload, signature := signedFinanceCaseWebhook(t, fakeProvider, event)
		financeCase, _, createErr = store.ApplyFinanceCaseWebhook(ctx, verifier, payload, signature)
		if createErr != nil { t.Fatalf("confirm payout case: %v", createErr) }
		journal, createErr := store.PostJournal(ctx, "crm-income-payout-journal-"+orderID, currency,
			"Professional payable settlement", []JournalLine{
				{AccountCode: payable.Code, Side: "debit", AmountMinor: amount, Currency: currency},
				{AccountCode: cash.Code, Side: "credit", AmountMinor: amount, Currency: currency},
			})
		if createErr != nil { t.Fatalf("post payout journal: %v", createErr) }
		financeCase, createErr = store.ReconcileFinanceCase(ctx, approver, financeCase.ID, journal.ID,
			"Finance payout case and balanced journal match")
		if createErr != nil || financeCase.Status != FinanceCaseReconciled {
			t.Fatalf("reconcile payout case: %+v err=%v", financeCase, createErr)
		}
		return financeCase, journal.ID
	}
	payoutOMR, payoutJournalOMR := createReconciledPayout(orderOMR, captureOMR, captureJournalOMR, 8000, "OMR", payableOMR, cashOMR)
	payoutUSD, payoutJournalUSD := createReconciledPayout(orderUSD, captureUSD, captureJournalUSD, 6000, "USD", payableUSD, cashUSD)
	replayedPayout, created, err := store.CreateFinanceCase(ctx, requester, FinanceCaseInput{
		CaseType: FinanceCasePayout, OrderID: orderOMR, SourcePaymentOperationID: captureOMR.ID,
		SourceJournalID: captureJournalOMR, ProviderCode: "fake",
		ProviderIdempotencyKey: "crm-professional-payout-" + orderOMR,
		AmountMinor: 8000, Currency: "OMR", Reason: "Approved professional payable allocation",
	})
	if err != nil || created || replayedPayout.ID != payoutOMR.ID {
		t.Fatalf("identical Finance payout request must replay without creating another allocation: %#v created=%v err=%v", replayedPayout, created, err)
	}

	reversalKey := "crm-professional-payout-reversal-" + orderOMR
	reversalInput := FinanceCaseInput{CaseType: FinanceCasePayoutReversal, OrderID: orderOMR,
		SourcePaymentOperationID: captureOMR.ID, SourceJournalID: captureJournalOMR, ProviderCode: "fake",
		ProviderIdempotencyKey: reversalKey, AmountMinor: 8000, Currency: "OMR",
		ReversalOfCaseID: payoutOMR.ID, Reason: "Approved full professional payout reversal"}
	reversal, _, err := store.CreateFinanceCase(ctx, requester, reversalInput)
	if err != nil { t.Fatalf("create payout reversal: %v", err) }
	reversal, err = store.AcceptFinanceCase(ctx, approver, reversal.ID, "Approve full payout reversal")
	if err != nil { t.Fatal(err) }
	reversalEvent := PaymentWebhook{EventID: "evt-" + reversalKey, OperationKey: reversalKey, Status: "succeeded",
		ExternalReference: "provider-" + reversalKey, AmountMinor: 8000, Currency: "OMR"}
	reversalPayload, reversalSignature := signedFinanceCaseWebhook(t, fakeProvider, reversalEvent)
	reversal, _, err = store.ApplyFinanceCaseWebhook(ctx, verifier, reversalPayload, reversalSignature)
	if err != nil { t.Fatal(err) }
	compensation, err := store.ReverseJournal(ctx, "crm-income-reverse-journal-"+orderOMR, payoutJournalOMR, "Full payout reversal")
	if err != nil { t.Fatal(err) }
	reversal, err = store.ReconcileFinanceCase(ctx, approver, reversal.ID, compensation.ID, "Exact payout reversal journal reconciled")
	if err != nil || reversal.Status != FinanceCaseReconciled { t.Fatalf("reconcile payout reversal: %+v err=%v", reversal, err) }

	unknownKey := "crm-professional-unknown-payout-" + orderUSD
	unknownInput := FinanceCaseInput{CaseType: FinanceCasePayout, OrderID: orderUSD,
		SourcePaymentOperationID: captureUSD.ID, SourceJournalID: captureJournalUSD, ProviderCode: "fake",
		ProviderIdempotencyKey: unknownKey, AmountMinor: 500, Currency: "USD", Reason: "Provider outcome unknown"}
	unknownCase, _, err := store.CreateFinanceCase(ctx, requester, unknownInput)
	if err != nil { t.Fatal(err) }
	unknownCase, err = store.AcceptFinanceCase(ctx, approver, unknownCase.ID, "Approve unknown outcome test")
	if err != nil { t.Fatal(err) }
	unknownCase, err = store.MarkFinanceCaseProviderUnknown(ctx, approver, unknownCase.ID, "Provider status could not be verified")
	if err != nil { t.Fatal(err) }

	unreconciledKey := "crm-professional-unreconciled-payout-" + orderUSD
	unreconciledInput := FinanceCaseInput{CaseType: FinanceCasePayout, OrderID: orderUSD,
		SourcePaymentOperationID: captureUSD.ID, SourceJournalID: captureJournalUSD, ProviderCode: "fake",
		ProviderIdempotencyKey: unreconciledKey, AmountMinor: 300, Currency: "USD",
		Reason: "Confirmed provider outcome without matching ledger reconciliation"}
	unreconciledCase, _, err := store.CreateFinanceCase(ctx, requester, unreconciledInput)
	if err != nil { t.Fatal(err) }
	unreconciledCase, err = store.AcceptFinanceCase(ctx, approver, unreconciledCase.ID, "Approve unreconciled payout test")
	if err != nil { t.Fatal(err) }
	unreconciledEvent := PaymentWebhook{EventID: "evt-" + unreconciledKey, OperationKey: unreconciledKey,
		Status: "succeeded", ExternalReference: "provider-" + unreconciledKey, AmountMinor: 300, Currency: "USD"}
	unreconciledPayload, unreconciledSignature := signedFinanceCaseWebhook(t, fakeProvider, unreconciledEvent)
	unreconciledCase, _, err = store.ApplyFinanceCaseWebhook(ctx, verifier, unreconciledPayload, unreconciledSignature)
	if err != nil { t.Fatal(err) }

	for _, input := range []FinanceCaseInput{
		{CaseType: FinanceCaseRefund, OrderID: orderUSD, SourcePaymentOperationID: captureUSD.ID,
			SourceJournalID: captureJournalUSD, ProviderCode: "fake", ProviderIdempotencyKey: "crm-refund-"+orderUSD,
			AmountMinor: 1000, Currency: "USD", Reason: "Refund must not be professional income"},
		{CaseType: FinanceCaseChargeback, OrderID: orderUSD, SourcePaymentOperationID: captureUSD.ID,
			SourceJournalID: captureJournalUSD, ProviderCode: "fake", ProviderIdempotencyKey: "crm-chargeback-"+orderUSD,
			AmountMinor: 500, Currency: "USD", Reason: "Chargeback must not be professional income"},
	} {
		if _, _, err = store.CreateFinanceCase(ctx, requester, input); err != nil {
			t.Fatalf("create excluded %s case: %v", input.CaseType, err)
		}
	}

	from, to := now.Add(-time.Hour), now.Add(time.Hour)
	var journalsBefore, entriesBefore, paymentsBefore, paymentEventsBefore, linksBefore int
	for query, destination := range map[string]*int{
		"SELECT count(*) FROM ledger_journals": &journalsBefore,
		"SELECT count(*) FROM ledger_entries": &entriesBefore,
		"SELECT count(*) FROM payment_operations": &paymentsBefore,
		"SELECT count(*) FROM payment_operation_events": &paymentEventsBefore,
		"SELECT count(*) FROM payment_ledger_links": &linksBefore,
	} {
		if err = pool.QueryRow(ctx, query).Scan(destination); err != nil { t.Fatal(err) }
	}
	report, err := store.GetProfessionalIncomeReport(ctx, professional, from, to, 50)
	if err != nil { t.Fatal(err) }
	if !report.IncomeAttributionAvailable || report.IncludedSources != 3 || len(report.Sources) != 3 ||
		len(report.TotalsByCurrency) != 2 || len(report.ExcludedSources) != 4 ||
		len(report.ExcludedOrders) != 2 || report.ExcludedCount != 6 {
		t.Fatalf("unexpected Finance-backed professional income report: %#v", report)
	}
	if report.TotalsByCurrency[0].Currency != "OMR" || report.TotalsByCurrency[0].TotalMinor != 0 ||
		report.TotalsByCurrency[0].SourceCount != 2 ||
		report.TotalsByCurrency[1].Currency != "USD" || report.TotalsByCurrency[1].TotalMinor != 6000 ||
		report.TotalsByCurrency[1].SourceCount != 1 {
		t.Fatalf("income must be netted per currency without mixed-currency aggregation: %#v", report.TotalsByCurrency)
	}
	seenPayoutOMR, seenReversalOMR, seenPayoutUSD := false, false, false
	for _, source := range report.Sources {
		switch source.CaseID {
		case payoutOMR.ID:
			seenPayoutOMR = source.SignedAmountMinor == 8000 && !source.IsReversal &&
				source.SourceAttributionID == attributionOMR.ID && source.SourceJournalID == captureJournalOMR &&
				source.PayoutJournalID == payoutJournalOMR && source.SettlementMappingID == payoutMappingOMR.ID
		case reversal.ID:
			seenReversalOMR = source.SignedAmountMinor == -8000 && source.IsReversal &&
				source.ReversalOfCaseID == payoutOMR.ID && source.PayoutJournalID == compensation.ID &&
				source.SettlementMappingID == reversalMappingOMR.ID
		case payoutUSD.ID:
			seenPayoutUSD = source.SignedAmountMinor == 6000 && !source.IsReversal &&
				source.SourceAttributionID == attributionUSD.ID && source.SourceJournalID == captureJournalUSD &&
				source.PayoutJournalID == payoutJournalUSD && source.SettlementMappingID == payoutMappingUSD.ID
		}
	}
	if !seenPayoutOMR || !seenReversalOMR || !seenPayoutUSD {
		t.Fatalf("report source provenance or reversal sign is incorrect: %#v", report.Sources)
	}
	seenUnknown, seenUnreconciled, seenRefund, seenChargeback := false, false, false, false
	for _, excluded := range report.ExcludedSources {
		switch excluded.CaseID {
		case unknownCase.ID:
			seenUnknown = excluded.Reason == "provider_outcome_unknown"
		case unreconciledCase.ID:
			seenUnreconciled = excluded.Reason == "payout_not_reconciled"
		case "": 
		case payoutOMR.ID, reversal.ID, payoutUSD.ID:
			t.Fatalf("included payout source was also excluded: %#v", excluded)
		default:
			if excluded.CaseType == FinanceCaseRefund && excluded.Reason == "not_professional_payout" { seenRefund = true }
			if excluded.CaseType == FinanceCaseChargeback && excluded.Reason == "not_professional_payout" { seenChargeback = true }
		}
	}
	if !seenUnknown || !seenUnreconciled || !seenRefund || !seenChargeback {
		t.Fatalf("unknown, refund and chargeback sources must be explicitly excluded: %#v", report.ExcludedSources)
	}
	seenMissingAttribution, seenGrossOnly := false, false
	for _, excluded := range report.ExcludedOrders {
		if excluded.OrderID == orderMissingAttribution { seenMissingAttribution = excluded.Reason == "missing_order_payment_attribution" }
		if excluded.OrderID == orderGrossOnly { seenGrossOnly = excluded.Reason == "verified_gross_capture_without_payable_allocation_in_report_window" }
	}
	if !seenMissingAttribution || !seenGrossOnly {
		t.Fatalf("missing attribution must remain distinct from verified gross capture without payable allocation: %#v", report.ExcludedOrders)
	}
	repeatedReport, err := store.GetProfessionalIncomeReport(ctx, professional, from, to, 50)
	if err != nil || !reflect.DeepEqual(repeatedReport, report) {
		t.Fatalf("repeated read-only report must be deterministic and idempotent: first=%#v repeated=%#v err=%v", report, repeatedReport, err)
	}
	otherProfessionalIdentity := newTestIdentity(t, ctx, pool)
	otherProviderID := "crm-income-other-provider-" + newTestID(t)
	if _, err = pool.Exec(ctx, `INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name)
		VALUES($1,$2,$3,'Unassigned professional')`, otherProviderID, otherProfessionalIdentity, tenant); err != nil {
		t.Fatal(err)
	}
	otherProfessionalReport, err := store.GetProfessionalIncomeReport(ctx,
		Actor{SubjectID: otherProfessionalIdentity, TenantID: tenant, Role: RoleProfessional}, from, to, 50)
	if err != nil || len(otherProfessionalReport.Sources) != 0 || len(otherProfessionalReport.ExcludedSources) != 0 ||
		len(otherProfessionalReport.ExcludedOrders) != 0 || len(otherProfessionalReport.TotalsByCurrency) != 0 {
		t.Fatalf("same-tenant unassigned professional must not see another provider's income: %#v err=%v", otherProfessionalReport, err)
	}
	crossTenantReport, err := store.GetProfessionalIncomeReport(ctx,
		Actor{SubjectID: professionalIdentity, TenantID: tenant + "-other", Role: RoleProfessional}, from, to, 50)
	if err != nil || len(crossTenantReport.Sources) != 0 || len(crossTenantReport.ExcludedSources) != 0 ||
		len(crossTenantReport.ExcludedOrders) != 0 || len(crossTenantReport.TotalsByCurrency) != 0 {
		t.Fatalf("cross-tenant professional income must be isolated: %#v err=%v", crossTenantReport, err)
	}
	var journalsAfter, entriesAfter, paymentsAfter, paymentEventsAfter, linksAfter int
	for query, destination := range map[string]*int{
		"SELECT count(*) FROM ledger_journals": &journalsAfter,
		"SELECT count(*) FROM ledger_entries": &entriesAfter,
		"SELECT count(*) FROM payment_operations": &paymentsAfter,
		"SELECT count(*) FROM payment_operation_events": &paymentEventsAfter,
		"SELECT count(*) FROM payment_ledger_links": &linksAfter,
	} {
		if err = pool.QueryRow(ctx, query).Scan(destination); err != nil { t.Fatal(err) }
	}
	if journalsAfter != journalsBefore || entriesAfter != entriesBefore || paymentsAfter != paymentsBefore ||
		paymentEventsAfter != paymentEventsBefore || linksAfter != linksBefore {
		t.Fatal("professional income report mutated Finance or payment records")
	}
	if grossCaptureJournal == "" { t.Fatal("gross-only capture journal fixture was not created") }
}
