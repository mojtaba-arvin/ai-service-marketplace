package marketplace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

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
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, name := range []string{
		"001_walking_skeleton.sql", "002_identity.sql", "004_catalog.sql",
		"005_pricing.sql", "006_provider_eligibility.sql", "007_market_config.sql",
		"008_catalog_localization.sql", "015_order_schedule.sql",
		"018_dispatch_offers.sql", "022_identity_memberships.sql", "023_order_tenant_scope.sql",
		"009_ledger_accounts.sql", "010_ledger_idempotency_reversal.sql",
		"011_payment_adapter_contract.sql", "012_settlement_reconciliation.sql", "047_professional_export_audits.sql","052_identity_membership_lifecycle.sql",
	} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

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
	if report.IncomeAttributionAvailable || report.IncludedSources != 0 || report.ExcludedCount != 2 || len(report.ExcludedOrders) != 2 {
		t.Fatalf("missing professional payable allocation must be explicit and excluded: %#v", report)
	}
	currencies := map[string]bool{}
	for _, item := range report.ExcludedOrders {
		currencies[item.Currency] = true
		if item.Status != "professional_income_unavailable" || item.Reason == "" {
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
