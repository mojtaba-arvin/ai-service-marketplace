package marketplace

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFinanceCaseSettlementMappingLifecyclePostgres(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "045_finance_case_workflows.sql"))
	if err != nil {
		t.Fatalf("read finance case migration: %v", err)
	}
	if _, err = execMigrationScript(ctx, pool, raw); err != nil {
		t.Fatalf("apply finance case migration: %v", err)
	}
	raw, err = os.ReadFile(filepath.Join("..", "..", "migrations", "056_finance_case_settlement_mappings.sql"))
	if err != nil {
		t.Fatalf("read settlement mapping migration: %v", err)
	}
	if _, err = execMigrationScript(ctx, pool, raw); err != nil {
		t.Fatalf("apply settlement mapping migration: %v", err)
	}
	tenant := "settlement-tenant-" + newTestID(t)
	operator := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceCaseSettlementMappingsManage)
	store := &Store{DB: pool}
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	suffix := newTestID(t)[:8]
	payable, err := store.CreateLedgerAccount(ctx, "settlement_payable_"+suffix, "OMR", "credit")
	if err != nil {
		t.Fatal(err)
	}
	cash, err := store.CreateLedgerAccount(ctx, "settlement_cash_"+suffix, "OMR", "debit")
	if err != nil {
		t.Fatal(err)
	}
	refund, err := store.CreateLedgerAccount(ctx, "settlement_refund_"+suffix, "OMR", "debit")
	if err != nil {
		t.Fatal(err)
	}
	chargeback, err := store.CreateLedgerAccount(ctx, "settlement_chargeback_"+suffix, "OMR", "debit")
	if err != nil {
		t.Fatal(err)
	}
	wrongNormal, err := store.CreateLedgerAccount(ctx, "settlement_wrong_"+suffix, "OMR", "debit")
	if err != nil {
		t.Fatal(err)
	}

	payoutInput := FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCasePayout,
		DebitAccountID: payable.ID, CreditAccountID: cash.ID,
		DebitAccountRole: FinanceSettlementRoleProfessionalPayable,
		CreditAccountRole: FinanceSettlementRoleCashClearing,
	}

	wrongNormalInput := payoutInput
	wrongNormalInput.DebitAccountID = wrongNormal.ID
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, wrongNormalInput, "wrong normal balance"); !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
		t.Fatalf("payout mapping with debit-normal payable account must fail: %v", err)
	}
	noGrant := seedFinanceApplicationOperator(t, ctx, pool, tenant)
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, noGrant, payoutInput, "missing explicit grant"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("settlement mapping requires dedicated explicit grant: %v", err)
	}
	seedOrderPaymentAttributionMarket(t, ctx, pool, "US", "USD", true)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "US", "USD", FinanceCasePayout, ""); !errors.Is(err, ErrFinanceCaseSettlementMappingUnavailable) {
		t.Fatalf("missing market/currency mapping must fail closed: %v", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	payout, err := store.CreateFinanceCaseSettlementMapping(ctx, operator, payoutInput, "approved payout mapping")
	if err != nil {
		t.Fatalf("create payout mapping: %v", err)
	}
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, payoutInput, "duplicate payout mapping"); !errors.Is(err, ErrFinanceCaseSettlementMappingExists) {
		t.Fatalf("duplicate active mapping must conflict: %v", err)
	}

	reversalInput := FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCasePayoutReversal,
		DebitAccountID: cash.ID, CreditAccountID: payable.ID,
		DebitAccountRole: FinanceSettlementRoleCashClearing,
		CreditAccountRole: FinanceSettlementRoleProfessionalPayable,
		ReversesMappingID: payout.ID,
	}
	reversal, err := store.CreateFinanceCaseSettlementMapping(ctx, operator, reversalInput, "exact inverse of payout mapping")
	if err != nil {
		t.Fatalf("create exact payout reversal mapping: %v", err)
	}
	wrongReversal := reversalInput
	wrongReversal.ReversesMappingID = "missing-original"
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, wrongReversal, "must reject unknown original"); !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
		t.Fatalf("reversal without exact original mapping must fail: %v", err)
	}
	wrongReversal = reversalInput
	wrongReversal.DebitAccountID = wrongNormal.ID
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, wrongReversal, "must reject wrong inverse"); !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
		t.Fatalf("reversal with non-inverse accounts must fail: %v", err)
	}

	refundInput := FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCaseRefund,
		DebitAccountID: refund.ID, CreditAccountID: cash.ID,
		DebitAccountRole: FinanceSettlementRoleSalesReturns,
		CreditAccountRole: FinanceSettlementRoleCashClearing,
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, createErr := store.CreateFinanceCaseSettlementMapping(ctx, operator, refundInput, "concurrent refund mapping")
			results <- createErr
		}()
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for createErr := range results {
		switch {
		case createErr == nil:
			successes++
		case errors.Is(createErr, ErrFinanceCaseSettlementMappingExists):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent mapping result: %v", createErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent mapping creation must have one winner, successes=%d conflicts=%d", successes, conflicts)
	}

	chargebackMapping, err := store.CreateFinanceCaseSettlementMapping(ctx, operator, FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCaseChargeback,
		DebitAccountID: chargeback.ID, CreditAccountID: cash.ID,
		DebitAccountRole: FinanceSettlementRoleChargebackExpense,
		CreditAccountRole: FinanceSettlementRoleCashClearing,
	}, "approved chargeback mapping")
	if err != nil {
		t.Fatalf("create chargeback mapping: %v", err)
	}

	// Migration 058 must preserve all existing payout/refund/chargeback mappings.
	raw, err = os.ReadFile(filepath.Join("..", "..", "migrations", "058_chargeback_terminal_reversal_mapping.sql"))
	if err != nil {
		t.Fatalf("read chargeback terminal reversal migration: %v", err)
	}
	if _, err = execMigrationScript(ctx, pool, raw); err != nil {
		t.Fatalf("apply chargeback terminal reversal migration: %v", err)
	}
	if _, err = execMigrationScript(ctx, pool, raw); err != nil {
		t.Fatalf("chargeback terminal reversal migration must be idempotent: %v", err)
	}

	chargebackReversalInput := FinanceCaseSettlementMappingInput{
		MarketID: "OM", Currency: "OMR", CaseType: FinanceCaseChargebackTerminalReversal,
		DebitAccountID: cash.ID, CreditAccountID: chargeback.ID,
		DebitAccountRole: FinanceSettlementRoleCashClearing,
		CreditAccountRole: FinanceSettlementRoleChargebackExpense,
		ReversesMappingID: chargebackMapping.ID,
	}
	type reversalCreateResult struct {
		mapping FinanceCaseSettlementMapping
		err error
	}
	reversalResults := make(chan reversalCreateResult, 2)
	var reversalWG sync.WaitGroup
	for i := 0; i < 2; i++ {
		reversalWG.Add(1)
		go func() {
			defer reversalWG.Done()
			mapping, createErr := store.CreateFinanceCaseSettlementMapping(ctx, operator, chargebackReversalInput, "exact inverse chargeback terminal reversal")
			reversalResults <- reversalCreateResult{mapping: mapping, err: createErr}
		}()
	}
	reversalWG.Wait()
	close(reversalResults)
	var chargebackReversal FinanceCaseSettlementMapping
	reversalSuccesses, reversalConflicts := 0, 0
	for result := range reversalResults {
		switch {
		case result.err == nil:
			reversalSuccesses++
			chargebackReversal = result.mapping
		case errors.Is(result.err, ErrFinanceCaseSettlementMappingExists):
			reversalConflicts++
		default:
			t.Fatalf("unexpected concurrent chargeback reversal result: %v", result.err)
		}
	}
	if reversalSuccesses != 1 || reversalConflicts != 1 {
		t.Fatalf("concurrent chargeback reversal mapping must have one winner, successes=%d conflicts=%d", reversalSuccesses, reversalConflicts)
	}
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, chargebackReversalInput, "duplicate chargeback terminal reversal"); !errors.Is(err, ErrFinanceCaseSettlementMappingExists) {
		t.Fatalf("duplicate active chargeback reversal mapping must conflict: %v", err)
	}
	wrongChargebackReversal := chargebackReversalInput
	wrongChargebackReversal.ReversesMappingID = payout.ID
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, wrongChargebackReversal, "wrong original mapping"); !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
		t.Fatalf("chargeback reversal must reference an original chargeback mapping: %v", err)
	}
	wrongChargebackReversal = chargebackReversalInput
	wrongChargebackReversal.DebitAccountID = wrongNormal.ID
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, operator, wrongChargebackReversal, "wrong inverse account"); !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
		t.Fatalf("chargeback reversal must use exact inverse accounts: %v", err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO finance_case_settlement_mappings
			(id,tenant_id,market_id,currency,case_type,debit_account_id,credit_account_id,
			 debit_account_role,credit_account_role,reverses_mapping_id,status,reason,created_by)
		VALUES($1,$2,'OM','OMR','chargeback_terminal_reversal',$3,$4,
			'cash_processor_clearing_asset','chargeback_expense',$5,'active','bypass app validator',$6)
	`, newTestID(t), tenant, wrongNormal.ID, chargeback.ID, chargebackMapping.ID, operator.SubjectID); err == nil {
		t.Fatal("database trigger must reject a non-inverse chargeback terminal mapping")
	}

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCasePayout, "")
	if err != nil || resolved.ID != payout.ID || resolved.DebitAccountCode != payable.Code || resolved.CreditAccountCode != cash.Code {
		t.Fatalf("resolve exact payout mapping: %+v %v", resolved, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCaseChargeback, "")
	if err != nil || resolved.ID != chargebackMapping.ID {
		t.Fatalf("resolve exact chargeback mapping: %+v %v", resolved, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCaseChargebackTerminalReversal, chargebackMapping.ID)
	if err != nil || resolved.ID != chargebackReversal.ID || resolved.ReversesMappingID == nil || *resolved.ReversesMappingID != chargebackMapping.ID {
		t.Fatalf("resolve exact chargeback terminal reversal mapping: %+v %v", resolved, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCaseChargebackTerminalReversal, payout.ID); !errors.Is(err, ErrFinanceCaseSettlementMappingUnavailable) {
		t.Fatalf("terminal reversal resolver must reject a non-chargeback original mapping: %v", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// A reversal mapping remains tied to the exact original payout mapping even
	// after that original mapping is disabled; it never falls back to a new one.
	if _, err = store.DisableFinanceCaseSettlementMapping(ctx, operator, payout.ID, "retired payout mapping"); err != nil {
		t.Fatalf("disable original payout mapping: %v", err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCasePayoutReversal, payout.ID)
	if err != nil || resolved.ID != reversal.ID {
		t.Fatalf("resolve reversal against disabled original mapping: %+v %v", resolved, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err = store.DisableFinanceCaseSettlementMapping(ctx, operator, payout.ID, "second disable"); !errors.Is(err, ErrFinanceCaseSettlementMappingDisabled) {
		t.Fatalf("mapping disable must be one-way: %v", err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCasePayout, ""); !errors.Is(err, ErrFinanceCaseSettlementMappingUnavailable) {
		t.Fatalf("disabled mapping must not resolve: %v", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// A new active payout mapping may replace a disabled mapping without
	// mutating the historical mapping referenced by its reversal.
	replacement, err := store.CreateFinanceCaseSettlementMapping(ctx, operator, payoutInput, "replacement payout mapping")
	if err != nil {
		t.Fatalf("create replacement payout mapping: %v", err)
	}
	if replacement.ID == payout.ID {
		t.Fatal("replacement mapping must have a new immutable identity")
	}

	otherTenant := "settlement-other-" + newTestID(t)
	otherOperator := seedFinanceApplicationOperator(t, ctx, pool, otherTenant, ActionFinanceCaseSettlementMappingsManage)
	if _, err = store.DisableFinanceCaseSettlementMapping(ctx, otherOperator, replacement.ID, "cross-tenant disable"); !errors.Is(err, ErrFinanceCaseSettlementMappingNotFound) {
		t.Fatalf("cross-tenant mapping access must be hidden: %v", err)
	}
	if _, err = store.CreateFinanceCaseSettlementMapping(ctx, otherOperator, chargebackReversalInput, "cross-tenant original mapping"); !errors.Is(err, ErrFinanceCaseSettlementMappingInput) {
		t.Fatalf("cross-tenant original mapping reference must fail closed: %v", err)
	}
	if _, err = store.DisableFinanceCaseSettlementMapping(ctx, operator, chargebackMapping.ID, "retired original chargeback mapping"); err != nil {
		t.Fatalf("disable original chargeback mapping: %v", err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCaseChargebackTerminalReversal, chargebackMapping.ID)
	if err != nil || resolved.ID != chargebackReversal.ID {
		t.Fatalf("terminal reversal must remain tied to its disabled original mapping: %+v %v", resolved, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DisableFinanceCaseSettlementMapping(ctx, operator, chargebackReversal.ID, "retire terminal reversal mapping"); err != nil {
		t.Fatalf("disable terminal reversal mapping: %v", err)
	}
	chargebackReversalReplacement, err := store.CreateFinanceCaseSettlementMapping(ctx, operator, chargebackReversalInput, "replacement terminal reversal mapping")
	if err != nil || chargebackReversalReplacement.ID == chargebackReversal.ID {
		t.Fatalf("replacement terminal reversal mapping must have a new identity: %+v %v", chargebackReversalReplacement, err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCaseChargebackTerminalReversal, chargebackMapping.ID)
	if err != nil || resolved.ID != chargebackReversalReplacement.ID {
		t.Fatalf("resolve replacement terminal reversal mapping: %+v %v", resolved, err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// Disabling a referenced ledger account makes the active mapping fail
	// closed at resolution time, even though its creation-time checks passed.
	if _, err = pool.Exec(ctx, "UPDATE ledger_accounts SET enabled=false WHERE id=$1", cash.ID); err != nil {
		t.Fatal(err)
	}
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ResolveFinanceCaseSettlementMappingTx(ctx, tx, tenant, "OM", "OMR", FinanceCaseChargeback, ""); !errors.Is(err, ErrFinanceCaseSettlementMappingUnavailable) {
		t.Fatalf("mapping with disabled account must not resolve: %v", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}


	var createdEvents, disabledEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_case_settlement_mapping_events WHERE tenant_id=$1 AND event_type='created'", tenant).Scan(&createdEvents); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_case_settlement_mapping_events WHERE tenant_id=$1 AND event_type='disabled'", tenant).Scan(&disabledEvents); err != nil {
		t.Fatal(err)
	}
	if createdEvents < 7 || disabledEvents != 3 {
		t.Fatalf("mapping lifecycle evidence incomplete: created=%d disabled=%d", createdEvents, disabledEvents)
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_case_settlement_mapping_events SET reason='tampered' WHERE tenant_id=$1", tenant); err == nil {
		t.Fatal("settlement mapping audit evidence must be append-only")
	}
	if _, err = pool.Exec(ctx, "UPDATE finance_case_settlement_mappings SET debit_account_id=$2 WHERE id=$1", replacement.ID, wrongNormal.ID); err == nil {
		t.Fatal("settlement mapping definition must be immutable")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM finance_case_settlement_mappings WHERE id=$1", replacement.ID); err == nil {
		t.Fatal("settlement mappings must not be deleted")
	}
}
