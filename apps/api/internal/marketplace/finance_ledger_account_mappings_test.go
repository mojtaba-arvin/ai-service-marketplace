package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func newFinanceLedgerMappingPool(t *testing.T) (*pgxpool.Pool, func()) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
		return nil, func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "finance_ledger_mapping_" + fmt.Sprint(time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"001_walking_skeleton.sql", "002_identity.sql", "007_market_config.sql",
		"009_ledger_accounts.sql", "010_ledger_idempotency_reversal.sql",
		"011_payment_adapter_contract.sql", "012_settlement_reconciliation.sql",
		"015_order_schedule.sql", "022_identity_memberships.sql", "023_order_tenant_scope.sql",
		"029_order_completion_approval.sql", "031_operator_action_grants.sql", "032_operator_permission_event_integrity.sql",
		"033_incident_report_intake.sql", "040_finance_rule_lifecycle.sql",
		"041_operator_audit_read_grant.sql", "042_order_payment_attribution.sql", "052_identity_membership_lifecycle.sql",
		"043_finance_ledger_account_mappings.sql",
		"078_finance_order_escrow_holds.sql",
	"096_order_lifecycle_state_machine.sql",} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	cleanup := func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	}
	return pool, cleanup
}

func seedFinanceLedgerMappingOperator(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID string) Actor {
	t.Helper()
	identityID := newTestIdentity(t, ctx, pool)
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')
	`, "membership-"+newTestID(t), identityID, tenantID); err != nil {
		t.Fatal(err)
	}
	return Actor{SubjectID: identityID, TenantID: tenantID, Role: RoleOperator}
}

func seedFinanceLedgerMappingMarket(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en-OM','OMR','Asia/Muscat','mapping-test-v1',false)
	`); err != nil {
		t.Fatal(err)
	}
}

func seedFinanceLedgerMappingAccounts(t *testing.T, ctx context.Context, store *Store, suffix string) (LedgerAccount, LedgerAccount) {
	t.Helper()
	debit, err := store.CreateLedgerAccount(ctx, "mapping_debit_"+suffix, "OMR", "debit")
	if err != nil {
		t.Fatal(err)
	}
	credit, err := store.CreateLedgerAccount(ctx, "mapping_credit_"+suffix, "OMR", "credit")
	if err != nil {
		t.Fatal(err)
	}
	return debit, credit
}

func seedFinanceLedgerMappingAuthority(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *Store, tenantID string) (Actor, Actor, Actor) {
	t.Helper()
	admin := seedFinanceLedgerMappingOperator(t, ctx, pool, tenantID)
	target := seedFinanceLedgerMappingOperator(t, ctx, pool, tenantID)
	outsider := seedFinanceLedgerMappingOperator(t, ctx, pool, tenantID)
	bootstrapID := "bootstrap-" + newTestID(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO operator_action_grants
			(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,'operator:permissions:manage','system_bootstrap','Finance mapping test administrator')
	`, bootstrapID, admin.SubjectID, tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO operator_permission_events
			(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,'operator:permissions:manage','granted','system_bootstrap',
			'Finance mapping test administrator','{"active":true}'::jsonb)
	`, bootstrapID, tenantID, admin.SubjectID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GrantOperatorAction(ctx, admin, tenantID, target.SubjectID, ActionFinanceAccountsManage, "Manage explicit cash ledger mappings"); err != nil {
		t.Fatal(err)
	}
	return admin, target, outsider
}

func TestFinanceLedgerAccountMappingLifecycleAndTenantScopePostgres(t *testing.T) {
	pool, cleanup := newFinanceLedgerMappingPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "finance-map-" + newTestID(t)
	seedFinanceLedgerMappingMarket(t, ctx, pool)
	admin, operator, outsider := seedFinanceLedgerMappingAuthority(t, ctx, pool, store, tenantID)
	debit, credit := seedFinanceLedgerMappingAccounts(t, ctx, store, newTestID(t))
	input := FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "commission", ValueClass: "cash",
		DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
	}

	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, outsider, input, "No grant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("operator without finance:accounts:manage must be denied: %v", err)
	}
	crossTenant := operator
	crossTenant.TenantID = "other-tenant"
	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, crossTenant, input, "Cross tenant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant mapping must be denied: %v", err)
	}
	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, input, ""); !errors.Is(err, ErrFinanceLedgerAccountMappingInput) {
		t.Fatalf("empty reason must be rejected: %v", err)
	}
	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "commission", ValueClass: "non_cash_entitlement",
		DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
	}, "Non-cash must not use ledger mappings"); !errors.Is(err, ErrFinanceLedgerAccountMappingInput) {
		t.Fatalf("non-cash entitlement mapping must be rejected: %v", err)
	}
	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "unknown", ValueClass: "cash",
		DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
	}, "Unknown rule kind"); !errors.Is(err, ErrFinanceLedgerAccountMappingInput) {
		t.Fatalf("unknown rule kind must be rejected: %v", err)
	}
	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "commission", ValueClass: "cash",
		DebitAccountCode: debit.Code, CreditAccountCode: debit.Code,
	}, "Same account"); !errors.Is(err, ErrFinanceLedgerAccountMappingInput) {
		t.Fatalf("same debit and credit account must be rejected: %v", err)
	}

	mapping, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, input, "Explicit adopter-approved account mapping")
	if err != nil {
		t.Fatalf("create explicit mapping: %v", err)
	}
	if mapping.ID == "" || mapping.TenantID != tenantID || mapping.Status != "active" ||
		mapping.DebitAccountCode != debit.Code || mapping.CreditAccountCode != credit.Code {
		t.Fatalf("unexpected mapping: %+v", mapping)
	}
	resolved, err := store.ResolveFinanceLedgerAccountMapping(ctx, tenantID, "OM", "OMR", "commission", "cash")
	if err != nil || resolved.ID != mapping.ID {
		t.Fatalf("exact same-tenant mapping must resolve even when market is disabled for new orders: %+v %v", resolved, err)
	}
	if _, err = store.ResolveFinanceLedgerAccountMapping(ctx, "other-tenant", "OM", "OMR", "commission", "cash"); !errors.Is(err, ErrFinanceLedgerAccountMappingUnavailable) {
		t.Fatalf("mapping must not cross tenant boundary: %v", err)
	}
	if _, err = store.CreateFinanceLedgerAccountMapping(ctx, operator, input, "Duplicate active key"); !errors.Is(err, ErrFinanceLedgerAccountMappingExists) {
		t.Fatalf("duplicate active mapping key must conflict: %v", err)
	}

	disabled, err := store.DisableFinanceLedgerAccountMapping(ctx, operator, mapping.ID, "Account mapping replaced")
	if err != nil || disabled.Status != "disabled" || disabled.DisabledAt == nil || disabled.DisabledBy == nil {
		t.Fatalf("one-way disable failed: %+v %v", disabled, err)
	}
	if _, err = store.DisableFinanceLedgerAccountMapping(ctx, operator, mapping.ID, "Repeated disable"); !errors.Is(err, ErrFinanceLedgerAccountMappingDisabled) {
		t.Fatalf("mapping cannot be disabled twice: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_ledger_account_mappings SET status='active',disabled_at=NULL,disabled_by=NULL,disable_reason=NULL WHERE id=$1", mapping.ID); err == nil {
		t.Fatal("disabled mapping cannot be re-enabled")
	}
	if _, err = store.ResolveFinanceLedgerAccountMapping(ctx, tenantID, "OM", "OMR", "commission", "cash"); !errors.Is(err, ErrFinanceLedgerAccountMappingUnavailable) {
		t.Fatalf("disabled mapping must fail closed: %v", err)
	}

	replacementDebit, replacementCredit := seedFinanceLedgerMappingAccounts(t, ctx, store, newTestID(t))
	replacement, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "commission", ValueClass: "cash",
		DebitAccountCode: replacementDebit.Code, CreditAccountCode: replacementCredit.Code,
	}, "Replace revoked mapping")
	if err != nil {
		t.Fatalf("new mapping may replace disabled mapping: %v", err)
	}
	if resolved, err = store.ResolveFinanceLedgerAccountMapping(ctx, tenantID, "OM", "OMR", "commission", "cash"); err != nil || resolved.ID != replacement.ID {
		t.Fatalf("replacement mapping should resolve: %+v %v", resolved, err)
	}

	if err = store.SetLedgerAccountEnabled(ctx, replacementDebit.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ResolveFinanceLedgerAccountMapping(ctx, tenantID, "OM", "OMR", "commission", "cash"); !errors.Is(err, ErrFinanceLedgerAccountMappingUnavailable) {
		t.Fatalf("mapping with a subsequently disabled account is stale and must fail closed: %v", err)
	}

	var mappingEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_ledger_account_mapping_events WHERE tenant_id=$1", tenantID).Scan(&mappingEvents); err != nil {
		t.Fatal(err)
	}
	if mappingEvents != 3 {
		t.Fatalf("create/disable/replacement must produce three append-only events; got %d", mappingEvents)
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_ledger_account_mappings SET debit_account_code='tampered' WHERE id=$1", mapping.ID); err == nil {
		t.Fatal("mapping definition update must be rejected")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM finance_ledger_account_mappings WHERE id=$1", mapping.ID); err == nil {
		t.Fatal("mapping deletion must be rejected")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM finance_ledger_account_mapping_events WHERE tenant_id=$1", tenantID); err == nil {
		t.Fatal("mapping audit deletion must be rejected")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE finance_ledger_account_mapping_events"); err == nil {
		t.Fatal("mapping audit truncate must be rejected")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE finance_ledger_account_mapping_events, finance_ledger_account_mappings"); err == nil {
		t.Fatal("mapping history truncate must be rejected")
	}
	_ = admin
}

func TestFinanceLedgerAccountMappingConcurrentCreateAndRollbackPostgres(t *testing.T) {
	pool, cleanup := newFinanceLedgerMappingPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "finance-map-race-" + newTestID(t)
	seedFinanceLedgerMappingMarket(t, ctx, pool)
	_, operator, _ := seedFinanceLedgerMappingAuthority(t, ctx, pool, store, tenantID)
	debit, credit := seedFinanceLedgerMappingAccounts(t, ctx, store, newTestID(t))
	input := FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "reward", ValueClass: "cash",
		DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
	}
	const workers = 5
	var wg sync.WaitGroup
	var successCount, conflictCount int
	var mu sync.Mutex
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, input, "Concurrent explicit mapping")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				successCount++
			} else if errors.Is(err, ErrFinanceLedgerAccountMappingExists) {
				conflictCount++
			} else {
				t.Errorf("unexpected concurrent create error: %v", err)
			}
		}()
	}
	wg.Wait()
	if successCount != 1 || conflictCount != workers-1 {
		t.Fatalf("unique active mapping must serialize concurrent creates: success=%d conflicts=%d", successCount, conflictCount)
	}

	// Force the audit append to fail after the mapping INSERT; the transaction
	// must roll back the mapping rather than leave an unaudited active row.
	if _, err := pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION fail_finance_mapping_event_test() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'injected audit failure'; END $$;
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		CREATE TRIGGER fail_finance_mapping_event_test BEFORE INSERT ON finance_ledger_account_mapping_events
		FOR EACH ROW EXECUTE FUNCTION fail_finance_mapping_event_test()
	`); err != nil {
		t.Fatal(err)
	}
	rollbackDebit, rollbackCredit := seedFinanceLedgerMappingAccounts(t, ctx, store, newTestID(t))
	rollbackInput := FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "coupon", ValueClass: "cash",
		DebitAccountCode: rollbackDebit.Code, CreditAccountCode: rollbackCredit.Code,
	}
	if _, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, rollbackInput, "Must rollback"); err == nil {
		t.Fatal("injected audit failure should fail mapping creation")
	}
	_, _ = pool.Exec(ctx, "DROP TRIGGER fail_finance_mapping_event_test ON finance_ledger_account_mapping_events")
	_, _ = pool.Exec(ctx, "DROP FUNCTION fail_finance_mapping_event_test()")
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM finance_ledger_account_mappings
		WHERE tenant_id=$1 AND market_id='OM' AND currency='OMR' AND kind='coupon' AND value_class='cash'
	`, tenantID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("mapping row must roll back with failed audit append; got %d", count)
	}
}


func TestFinanceLedgerEscrowMappingKindRequiresExplicitOperatorConfiguration(t *testing.T) {
	pool, cleanup := newFinanceLedgerMappingPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "finance-escrow-" + newTestID(t)
	seedFinanceLedgerMappingMarket(t, ctx, pool)
	_, operator, _ := seedFinanceLedgerMappingAuthority(t, ctx, pool, store, tenantID)
	debit, credit := seedFinanceLedgerMappingAccounts(t, ctx, store, newTestID(t))

	mapping, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "escrow", ValueClass: "cash",
		DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
	}, "Explicit adopter-approved escrow hold mapping")
	if err != nil {
		t.Fatalf("create explicit escrow mapping: %v", err)
	}
	if mapping.Kind != "escrow" || mapping.Status != "active" || mapping.TenantID != tenantID {
		t.Fatalf("unexpected escrow mapping: %#v", mapping)
	}
}
