package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type escrowTestProviderHook struct {
	PaymentProvider
	beforeAuthorize func(context.Context, PaymentRequest) error
}

func (p escrowTestProviderHook) Authorize(ctx context.Context, request PaymentRequest) (ProviderResult, error) {
	if p.beforeAuthorize != nil {
		if err := p.beforeAuthorize(ctx, request); err != nil {
			return ProviderResult{}, err
		}
	}
	return p.PaymentProvider.Authorize(ctx, request)
}

type escrowTestFixture struct {
	pool      *pgxpool.Pool
	cleanup   func()
	store     *Store
	actor     Actor
	orderID   string
	provider  *FakePaymentProvider
	service   *EscrowService
	debitCode string
	now       time.Time
	expiresAt *time.Time
}

func newEscrowTestFixture(t *testing.T, mode FakeProviderMode, withMapping bool, expiry *time.Time) *escrowTestFixture {
	t.Helper()
	pool, cleanup := newFinanceLedgerMappingPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	seedFinanceLedgerMappingMarket(t, ctx, pool)
	tenantID := "escrow-tenant-" + newTestID(t)
	actor := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenantID)
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "accepted", "OM", "OMR", 5000)
	var orderTenant, orderMarket, orderCurrency string
	if err := pool.QueryRow(ctx, `SELECT tenant_id,country_code,currency FROM orders WHERE id=$1`, orderID).Scan(&orderTenant, &orderMarket, &orderCurrency); err != nil {
		t.Fatal(err)
	}
	if orderTenant != tenantID || orderMarket != "OM" || orderCurrency != "OMR" {
		t.Fatalf("escrow order fixture scope mismatch: tenant=%q market=%q currency=%q", orderTenant, orderMarket, orderCurrency)
	}

	var debitCode string
	if withMapping {
		_, operator, _ := seedFinanceLedgerMappingAuthority(t, ctx, pool, store, tenantID)
		debit, credit := seedFinanceLedgerMappingAccounts(t, ctx, store, newTestID(t))
		debitCode = debit.Code
		createdMapping, err := store.CreateFinanceLedgerAccountMapping(ctx, operator, FinanceLedgerAccountMappingInput{
			MarketID: "OM", Currency: "OMR", Kind: "escrow", ValueClass: "cash",
			DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
		}, "Explicit escrow test mapping")
		if err != nil {
			t.Fatal(err)
		}
		if createdMapping.ID == "" {
			t.Fatal("explicit escrow mapping must have a persisted identifier")
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		resolvedMapping, resolveErr := ResolveFinanceLedgerAccountMappingTx(ctx, tx, tenantID, "OM", "OMR", "escrow", "cash")
		_ = tx.Rollback(ctx)
		if resolveErr != nil || resolvedMapping.ID != createdMapping.ID || resolvedMapping.ID == "" {
			t.Fatalf("explicit escrow mapping must resolve to its persisted identifier: created=%#v resolved=%#v err=%v", createdMapping, resolvedMapping, resolveErr)
		}
	}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var expiryCopy *time.Time
	if expiry != nil {
		value := expiry.UTC()
		expiryCopy = &value
	}
	provider := NewFakePaymentProvider(mode, []byte("escrow-test-webhook-secret"))
	resolver := EscrowPolicyResolverFunc(func(_ context.Context, _ string, market, currency string) (EscrowPolicy, error) {
		return EscrowPolicy{Version: "escrow-policy-v1", MarketCode: market, Currency: currency, ExpiresAt: expiryCopy}, nil
	})
	service := &EscrowService{
		Store: store, PolicyResolver: resolver, Provider: provider, ProviderCode: "fake",
		Now: func() time.Time { return now },
	}
	return &escrowTestFixture{
		pool: pool, cleanup: cleanup, store: store, actor: actor, orderID: orderID,
		provider: provider, service: service, debitCode: debitCode, now: now, expiresAt: expiryCopy,
	}
}

func (f *escrowTestFixture) close() {
	f.cleanup()
}

func TestEscrowHoldAuthorizationReleaseLifecycleAndSerializationPostgres(t *testing.T) {
	expiresAt := time.Now().UTC().Add(24 * time.Hour)
	f := newEscrowTestFixture(t, FakeProviderSuccess, true, &expiresAt)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	key := "escrow-lifecycle-" + newTestID(t)
	hold, created, err := f.service.CreateHold(ctx, f.actor, f.orderID, key)
	if err != nil || !created || hold.Status != "held" || hold.HoldJournalID == "" || hold.ReversalJournalID != "" {
		t.Fatalf("create held escrow: hold=%#v created=%v err=%v", hold, created, err)
	}
	if f.provider.Calls() != 1 {
		t.Fatalf("authorization calls = %d, want 1", f.provider.Calls())
	}
	var operationType, operationStatus string
	if err = f.pool.QueryRow(ctx, `SELECT operation_type,status FROM payment_operations WHERE id=$1`, hold.PaymentOperationID).Scan(&operationType, &operationStatus); err != nil {
		t.Fatal(err)
	}
	if operationType != "authorize" || operationStatus != "succeeded" {
		t.Fatalf("payment operation = %s/%s, want authorize/succeeded", operationType, operationStatus)
	}
	var debit, credit int64
	if err = f.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_minor) FILTER (WHERE side='debit'),0),
		       COALESCE(SUM(amount_minor) FILTER (WHERE side='credit'),0)
		FROM ledger_entries WHERE journal_id=$1
	`, hold.HoldJournalID).Scan(&debit, &credit); err != nil {
		t.Fatal(err)
	}
	if debit != 5000 || credit != 5000 {
		t.Fatalf("hold journal not balanced: debit=%d credit=%d", debit, credit)
	}
	var captureCount int
	if err = f.pool.QueryRow(ctx, `
		SELECT count(*) FROM payment_operations WHERE order_id=$1 AND operation_type='capture'
	`, f.orderID).Scan(&captureCount); err != nil {
		t.Fatal(err)
	}
	if captureCount != 0 {
		t.Fatalf("escrow authorization must never capture; capture operations=%d", captureCount)
	}
	if _, err = f.pool.Exec(ctx, `
		UPDATE escrow_holds
		SET policy_snapshot = jsonb_set(policy_snapshot, '{unapproved}', '"tampered"'::jsonb, true)
		WHERE id=$1
	`, hold.ID); err == nil {
		t.Fatal("escrow policy snapshot must be immutable")
	}
	if _, err = f.pool.Exec(ctx, `
		UPDATE escrow_holds SET amount_minor=amount_minor+1 WHERE id=$1
	`, hold.ID); err == nil {
		t.Fatal("escrow hold amount identity must be immutable")
	}
	if _, err = f.pool.Exec(ctx, `UPDATE escrow_holds SET status='released' WHERE id=$1`, hold.ID); err == nil {
		t.Fatal("held escrow cannot become released without a compensating reversal journal")
	}
	if _, err = f.pool.Exec(ctx, `UPDATE escrow_holds SET status='expired' WHERE id=$1`, hold.ID); err == nil {
		t.Fatal("held escrow cannot become expired without a compensating reversal journal")
	}

	// Model the professional's guarded completion before the customer's
	// approval; changing only the public compatibility status would leave the
	// independent internal lifecycle in ACCEPTED.
	professionalActor := Actor{
		SubjectID: f.actor.SubjectID,
		TenantID:  f.actor.TenantID,
		Role:      RoleProfessional,
	}
	lifecycleTx, txErr := f.pool.Begin(ctx)
	if txErr != nil {
		t.Fatal(txErr)
	}
	if txErr = recordOrderLifecycleTransitionTx(
		ctx, lifecycleTx, professionalActor, f.orderID,
		OrderLifecycleAccepted, OrderLifecycleInProgress, "test_professional_started",
	); txErr != nil {
		_ = lifecycleTx.Rollback(ctx)
		t.Fatalf("record professional start: %v", txErr)
	}
	if txErr = recordOrderLifecycleTransitionTx(
		ctx, lifecycleTx, professionalActor, f.orderID,
		OrderLifecycleInProgress, OrderLifecycleCompletedByPro, "test_professional_completed",
	); txErr != nil {
		_ = lifecycleTx.Rollback(ctx)
		t.Fatalf("record professional completion: %v", txErr)
	}
	if txErr = lifecycleTx.Commit(ctx); txErr != nil {
		t.Fatal(txErr)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE orders SET status='completed' WHERE id=$1`, f.orderID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.RequestRelease(ctx, f.actor, hold.ID); !errors.Is(err, ErrEscrowApprovalRequired) {
		t.Fatalf("release without persisted customer approval must fail: %v", err)
	}
	if _, _, err = f.store.ApproveOrderCompletion(ctx, f.actor, f.orderID); err != nil {
		t.Fatalf("record existing completion approval: %v", err)
	}
	var lifecycleState string
	if err = f.pool.QueryRow(ctx, `SELECT internal_state FROM orders WHERE id=$1`, f.orderID).Scan(&lifecycleState); err != nil || lifecycleState != string(OrderLifecycleConfirmed) {
		t.Fatalf("customer completion approval must confirm internal lifecycle: state=%q err=%v", lifecycleState, err)
	}
	var completionAuditCount int
	if err = f.pool.QueryRow(ctx, `
		SELECT count(*) FROM order_lifecycle_audit
		WHERE order_id=$1 AND tenant_id=$2 AND actor_identity_id=$3
		  AND actor_role='customer' AND to_state='CONFIRMED'
		  AND reason_code='customer_completion_approved'
	`, f.orderID, f.actor.TenantID, f.actor.SubjectID).Scan(&completionAuditCount); err != nil || completionAuditCount != 1 {
		t.Fatalf("completion approval must append exactly one customer lifecycle audit: count=%d err=%v", completionAuditCount, err)
	}

	// Race release requests against expiry. The order-then-hold lock order and
	// approval guard permit one terminal reversal only; expiry cannot override
	// an already-approved completion.
	f.service.Now = func() time.Time { return expiresAt.Add(time.Second) }
	var wg sync.WaitGroup
	releaseErrors := make(chan error, 4)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, releaseErr := f.service.RequestRelease(ctx, f.actor, hold.ID)
			releaseErrors <- releaseErr
		}()
	}
	expiryError := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, expiryErr := f.service.Expire(ctx, hold.ID)
		expiryError <- expiryErr
	}()
	wg.Wait()
	close(releaseErrors)
	for releaseErr := range releaseErrors {
		if releaseErr != nil {
			t.Fatalf("concurrent idempotent release failed: %v", releaseErr)
		}
	}
	if err = <-expiryError; !errors.Is(err, ErrEscrowStateConflict) {
		t.Fatalf("expiry must not override approved release: %v", err)
	}

	released, err := f.store.loadEscrowHold(ctx, hold.ID)
	if err != nil || released.Status != "released" || released.ReversalJournalID == "" {
		t.Fatalf("released hold = %#v err=%v", released, err)
	}
	var reversalCount int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM ledger_journals WHERE reversal_of_id=$1`, hold.HoldJournalID).Scan(&reversalCount); err != nil {
		t.Fatal(err)
	}
	if reversalCount != 1 {
		t.Fatalf("hold must have exactly one reversal, got %d", reversalCount)
	}
	var reversalOf string
	if err = f.pool.QueryRow(ctx, `SELECT reversal_of_id FROM ledger_journals WHERE id=$1`, released.ReversalJournalID).Scan(&reversalOf); err != nil || reversalOf != hold.HoldJournalID {
		t.Fatalf("reversal does not reference hold journal: reversal_of=%q err=%v", reversalOf, err)
	}
	var reversalDebit, reversalCredit int64
	if err = f.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_minor) FILTER (WHERE side='debit'),0),
		       COALESCE(SUM(amount_minor) FILTER (WHERE side='credit'),0)
		FROM ledger_entries WHERE journal_id=$1
	`, released.ReversalJournalID).Scan(&reversalDebit, &reversalCredit); err != nil {
		t.Fatal(err)
	}
	if reversalDebit != 5000 || reversalCredit != 5000 {
		t.Fatalf("reversal journal not balanced: debit=%d credit=%d", reversalDebit, reversalCredit)
	}
	if _, err = f.service.RequestRelease(ctx, f.actor, hold.ID); err != nil {
		t.Fatalf("release replay must be idempotent: %v", err)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE escrow_hold_events SET details='{}'::jsonb WHERE hold_id=$1`, hold.ID); err == nil {
		t.Fatal("escrow hold event history must be append-only")
	}
	if _, err = f.pool.Exec(ctx, `DELETE FROM escrow_holds WHERE id=$1`, hold.ID); err == nil {
		t.Fatal("escrow hold identity must not be deletable")
	}
}

func TestEscrowProviderSuccessWithLedgerPostingFailureIsPersistedUnknownPostgres(t *testing.T) {
	f := newEscrowTestFixture(t, FakeProviderSuccess, true, nil)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	f.service.Provider = escrowTestProviderHook{
		PaymentProvider: f.provider,
		beforeAuthorize: func(ctx context.Context, _ PaymentRequest) error {
			_, err := f.pool.Exec(ctx, `UPDATE ledger_accounts SET enabled=false WHERE account_code=$1`, f.debitCode)
			return err
		},
	}
	hold, created, err := f.service.CreateHold(ctx, f.actor, f.orderID, "escrow-posting-failure-"+newTestID(t))
	if !errors.Is(err, ErrProviderOutcomeUnknown) || !created || hold.Status != "unknown" || hold.HoldJournalID != "" {
		t.Fatalf("provider success with failed ledger posting must remain reconcilable: hold=%#v created=%v err=%v", hold, created, err)
	}
	var operationStatus string
	if err = f.pool.QueryRow(ctx, `SELECT status FROM payment_operations WHERE id=$1`, hold.PaymentOperationID).Scan(&operationStatus); err != nil {
		t.Fatal(err)
	}
	if operationStatus != "unknown" {
		t.Fatalf("unpersistable provider success must not remain pending; status=%s", operationStatus)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE ledger_accounts SET enabled=true WHERE account_code=$1`, f.debitCode); err != nil {
		t.Fatal(err)
	}
	var providerReference string
	if err = f.pool.QueryRow(ctx, `SELECT external_reference FROM payment_operations WHERE id=$1`, hold.PaymentOperationID).Scan(&providerReference); err != nil {
		t.Fatal(err)
	}
	if providerReference == "" {
		t.Fatal("successful provider outcome must retain its immutable external reference for reconciliation")
	}
	if _, err = f.store.ResolveUnknownPayment(ctx, hold.PaymentOperationID, "succeeded", providerReference, ""); err != nil {
		t.Fatalf("reconcile after ledger account restoration: %v", err)
	}
	hold, err = f.store.loadEscrowHold(ctx, hold.ID)
	if err != nil || hold.Status != "held" || hold.HoldJournalID == "" {
		t.Fatalf("reconciled hold = %#v err=%v", hold, err)
	}
	if f.provider.Calls() != 1 {
		t.Fatalf("reconciliation must not call provider again; calls=%d", f.provider.Calls())
	}
}

func TestEscrowUnknownOutcomeAtomicReconciliationAndWebhookOrderingPostgres(t *testing.T) {
	f := newEscrowTestFixture(t, FakeProviderTimeoutAfter, true, nil)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	key := "escrow-unknown-" + newTestID(t)
	hold, created, err := f.service.CreateHold(ctx, f.actor, f.orderID, key)
	if !errors.Is(err, ErrProviderOutcomeUnknown) || !created || hold.Status != "unknown" || hold.HoldJournalID != "" {
		t.Fatalf("unknown provider outcome = %#v created=%v err=%v", hold, created, err)
	}
	if f.provider.Calls() != 1 {
		t.Fatalf("provider calls after timeout = %d, want 1", f.provider.Calls())
	}
	replay, created, err := f.service.CreateHold(ctx, f.actor, f.orderID, key)
	if err != nil || created || replay.ID != hold.ID || f.provider.Calls() != 1 {
		t.Fatalf("unknown idempotent replay must not re-call provider: hold=%#v created=%v calls=%d err=%v", replay, created, f.provider.Calls(), err)
	}

	// A ledger account becoming unavailable makes the outcome, hold transition
	// and journal roll back together. The same unknown operation remains
	// reconcilable after the operator restores the account.
	if _, err = f.pool.Exec(ctx, `UPDATE ledger_accounts SET enabled=false WHERE account_code=$1`, f.debitCode); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.ResolveUnknownPayment(ctx, hold.PaymentOperationID, "succeeded", "provider-ref-atomic", ""); !errors.Is(err, ErrLedgerAccountDisabled) {
		t.Fatalf("disabled ledger account must block reconciliation atomically: %v", err)
	}
	var operationStatus, holdStatus string
	if err = f.pool.QueryRow(ctx, `SELECT status FROM payment_operations WHERE id=$1`, hold.PaymentOperationID).Scan(&operationStatus); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT status FROM escrow_holds WHERE id=$1`, hold.ID).Scan(&holdStatus); err != nil {
		t.Fatal(err)
	}
	if operationStatus != "unknown" || holdStatus != "unknown" {
		t.Fatalf("failed journal transaction partially committed: operation=%s hold=%s", operationStatus, holdStatus)
	}
	var journalCount int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM ledger_journals WHERE idempotency_key=$1`, "escrow-hold:"+hold.ID+":held").Scan(&journalCount); err != nil {
		t.Fatal(err)
	}
	if journalCount != 0 {
		t.Fatalf("failed transaction left %d hold journals", journalCount)
	}
	if _, err = f.pool.Exec(ctx, `UPDATE ledger_accounts SET enabled=true WHERE account_code=$1`, f.debitCode); err != nil {
		t.Fatal(err)
	}

	event := PaymentWebhook{
		EventID: "escrow-webhook-" + newTestID(t),
		AmountMinor: hold.AmountMinor,
		Currency: hold.Currency,
		OperationKey: key,
		Status: "succeeded",
		ExternalReference: "provider-ref-reconciled",
	}
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	signature := f.provider.SignWebhook(payload)
	op, alreadyApplied, err := f.store.ApplyPaymentWebhook(ctx, "fake", f.provider, payload, signature)
	if err != nil || alreadyApplied || op.Status != "succeeded" {
		t.Fatalf("verified success webhook: op=%#v replay=%v err=%v", op, alreadyApplied, err)
	}
	hold, err = f.store.loadEscrowHold(ctx, hold.ID)
	if err != nil || hold.Status != "held" || hold.HoldJournalID == "" {
		t.Fatalf("webhook did not reconcile hold: %#v err=%v", hold, err)
	}
	_, alreadyApplied, err = f.store.ApplyPaymentWebhook(ctx, "fake", f.provider, payload, signature)
	if err != nil || !alreadyApplied {
		t.Fatalf("duplicate webhook must be idempotent: replay=%v err=%v", alreadyApplied, err)
	}

	lateFailure := PaymentWebhook{
		EventID: "escrow-late-failure-" + newTestID(t),
		AmountMinor: hold.AmountMinor,
		Currency: hold.Currency,
		OperationKey: key,
		Status: "failed",
		FailureCode: "late_failure",
	}
	latePayload, err := json.Marshal(lateFailure)
	if err != nil {
		t.Fatal(err)
	}
	op, _, err = f.store.ApplyPaymentWebhook(ctx, "fake", f.provider, latePayload, f.provider.SignWebhook(latePayload))
	if err != nil || op.Status != "succeeded" {
		t.Fatalf("out-of-order failure must not overwrite success: op=%#v err=%v", op, err)
	}
	hold, err = f.store.loadEscrowHold(ctx, hold.ID)
	if err != nil || hold.Status != "held" {
		t.Fatalf("late failure changed terminal hold: %#v err=%v", hold, err)
	}
	var holdJournalCount int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM ledger_journals WHERE idempotency_key=$1`, "escrow-hold:"+hold.ID+":held").Scan(&holdJournalCount); err != nil {
		t.Fatal(err)
	}
	if holdJournalCount != 1 {
		t.Fatalf("duplicate/out-of-order webhooks created %d hold journals", holdJournalCount)
	}
	if f.provider.Calls() != 1 {
		t.Fatalf("webhook reconciliation must not retry provider authorization; calls=%d", f.provider.Calls())
	}
}

func TestEscrowExpiryRequiresExplicitPolicyTimestampPostgres(t *testing.T) {
	expiresAt := time.Now().UTC().Add(2 * time.Hour)
	f := newEscrowTestFixture(t, FakeProviderSuccess, true, &expiresAt)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	hold, _, err := f.service.CreateHold(ctx, f.actor, f.orderID, "escrow-expiry-"+newTestID(t))
	if err != nil || hold.Status != "held" {
		t.Fatalf("create expiring hold: %#v err=%v", hold, err)
	}
	if hold.ExpiresAt == nil {
		t.Fatal("explicit expiry policy timestamp was not persisted")
	}
	var policySnapshot escrowPolicySnapshot
	if err = json.Unmarshal(hold.PolicySnapshot, &policySnapshot); err != nil {
		t.Fatalf("decode immutable escrow policy snapshot: %v", err)
	}
	if policySnapshot.ExpiresAt == nil || !policySnapshot.ExpiresAt.Equal(*hold.ExpiresAt) {
		t.Fatalf("policy snapshot expiry %v does not match persisted expiry %v", policySnapshot.ExpiresAt, hold.ExpiresAt)
	}
	var storedExpiresAt, snapshotExpiresAt time.Time
	if err = f.pool.QueryRow(ctx, `
		SELECT expires_at, (policy_snapshot->>'expires_at')::timestamptz
		FROM escrow_holds WHERE id=$1
	`, hold.ID).Scan(&storedExpiresAt, &snapshotExpiresAt); err != nil {
		t.Fatal(err)
	}
	expectedExpiresAt := expiresAt.UTC().Truncate(time.Microsecond)
	if !storedExpiresAt.Equal(expectedExpiresAt) || !snapshotExpiresAt.Equal(expectedExpiresAt) {
		t.Fatalf("policy expiry must be normalized consistently to PostgreSQL microseconds: stored=%s snapshot=%s expected=%s",
			storedExpiresAt.Format(time.RFC3339Nano), snapshotExpiresAt.Format(time.RFC3339Nano),
			expectedExpiresAt.Format(time.RFC3339Nano))
	}
	if _, err = f.service.Expire(ctx, hold.ID); !errors.Is(err, ErrEscrowStateConflict) {
		t.Fatalf("hold must not expire before the policy timestamp: %v", err)
	}
	f.service.Now = func() time.Time { return expiresAt }
	expired, err := f.service.Expire(ctx, hold.ID)
	if err != nil || expired.Status != "expired" || expired.ReversalJournalID == "" {
		t.Fatalf("expire at explicit policy timestamp: %#v err=%v", expired, err)
	}
	if _, err = f.service.Expire(ctx, hold.ID); err != nil {
		t.Fatalf("expiry replay must be idempotent: %v", err)
	}

	// A policy with no expiry remains non-expiring; application code must not
	// invent a duration or default timestamp.
	noExpiryResolver := EscrowPolicyResolverFunc(func(_ context.Context, _ string, market, currency string) (EscrowPolicy, error) {
		return EscrowPolicy{Version: "escrow-policy-no-expiry-v1", MarketCode: market, Currency: currency}, nil
	})
	f.service.PolicyResolver = noExpiryResolver
	noExpiry, _, err := f.service.CreateHold(ctx, f.actor, f.orderID, "escrow-no-expiry-"+newTestID(t))
	if err != nil || noExpiry.Status != "held" {
		t.Fatalf("create non-expiring hold: %#v err=%v", noExpiry, err)
	}
	if _, err = f.service.Expire(ctx, noExpiry.ID); !errors.Is(err, ErrEscrowExpiryNotConfigured) {
		t.Fatalf("nil policy expiry must not be defaulted: %v", err)
	}
}

func TestEscrowHoldFailsClosedWithoutExplicitPolicyOrMappingPostgres(t *testing.T) {
	f := newEscrowTestFixture(t, FakeProviderSuccess, false, nil)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, _, err := f.service.CreateHold(ctx, f.actor, f.orderID, "escrow-no-mapping-"+newTestID(t))
	if !errors.Is(err, ErrEscrowPolicyUnavailable) {
		t.Fatalf("missing explicit escrow mapping must fail closed: %v", err)
	}
	var operationCount, holdCount int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM payment_operations WHERE order_id=$1`, f.orderID).Scan(&operationCount); err != nil {
		t.Fatal(err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM escrow_holds WHERE order_id=$1`, f.orderID).Scan(&holdCount); err != nil {
		t.Fatal(err)
	}
	if operationCount != 0 || holdCount != 0 || f.provider.Calls() != 0 {
		t.Fatalf("missing mapping created side effects: operations=%d holds=%d provider_calls=%d", operationCount, holdCount, f.provider.Calls())
	}

	f.service.PolicyResolver = nil
	if _, _, err = f.service.CreateHold(ctx, f.actor, f.orderID, "escrow-no-policy-"+newTestID(t)); !errors.Is(err, ErrEscrowPolicyUnavailable) {
		t.Fatalf("missing versioned policy must fail closed: %v", err)
	}
	f.service.PolicyResolver = EscrowPolicyResolverFunc(func(_ context.Context, _ string, market, currency string) (EscrowPolicy, error) {
		return EscrowPolicy{Version: "escrow-policy-v1", MarketCode: market, Currency: currency}, nil
	})
	f.service.Provider = nil
	if _, _, err = f.service.CreateHold(ctx, f.actor, f.orderID, "escrow-no-provider-"+newTestID(t)); !errors.Is(err, ErrEscrowProviderUnavailable) {
		t.Fatalf("missing explicit provider must fail closed: %v", err)
	}
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM payment_operations WHERE order_id=$1`, f.orderID).Scan(&operationCount); err != nil {
		t.Fatal(err)
	}
	if operationCount != 0 || f.provider.Calls() != 0 {
		t.Fatalf("missing policy/provider created side effects: operations=%d provider_calls=%d", operationCount, f.provider.Calls())
	}
}


// A process can stop after the hold/payment-operation transaction commits but
// before the provider call starts. A retry must resume with the same provider
// idempotency key rather than strand the hold in "requested".
func TestEscrowRequestedHoldRetryResumesAuthorizationAfterInterruptionPostgres(t *testing.T) {
	f := newEscrowTestFixture(t, FakeProviderSuccess, true, nil)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	key := "escrow-interrupted-" + newTestID(t)
	f.service.Provider = escrowTestProviderHook{
		PaymentProvider: f.provider,
		beforeAuthorize: func(context.Context, PaymentRequest) error {
			panic("simulated process interruption before provider invocation")
		},
	}
	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("expected the simulated interruption")
			}
		}()
		_, _, _ = f.service.CreateHold(ctx, f.actor, f.orderID, key)
	}()
	if f.provider.Calls() != 0 {
		t.Fatalf("provider was invoked before the simulated interruption: calls=%d", f.provider.Calls())
	}

	var holdID, status string
	if err := f.pool.QueryRow(ctx, `
		SELECT id,status FROM escrow_holds WHERE tenant_id=$1 AND idempotency_key=$2
	`, f.actor.TenantID, key).Scan(&holdID, &status); err != nil {
		t.Fatal(err)
	}
	if status != "requested" {
		t.Fatalf("interrupted hold status=%s, want requested", status)
	}

	f.service.Provider = f.provider
	hold, created, err := f.service.CreateHold(ctx, f.actor, f.orderID, key)
	if err != nil || created || hold.ID != holdID || hold.Status != "held" || f.provider.Calls() != 1 {
		t.Fatalf("retry did not resume the existing authorization: hold=%#v created=%v calls=%d err=%v",
			hold, created, f.provider.Calls(), err)
	}
}

// A pending authorization must not be sent to a provider if the order becomes
// ineligible before a retry. The pending payment/hold state is terminally
// failed without an external side effect.
func TestEscrowRequestedHoldFailsClosedWhenOrderBecomesIneligiblePostgres(t *testing.T) {
	f := newEscrowTestFixture(t, FakeProviderSuccess, true, nil)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	orderID := seedOrderPaymentAttributionOrder(t, ctx, f.pool, f.actor.TenantID, f.actor.SubjectID, "accepted", "OM", "OMR", 5000)
	key := "escrow-cancelled-before-retry-" + newTestID(t)
	f.service.Provider = escrowTestProviderHook{
		PaymentProvider: f.provider,
		beforeAuthorize: func(context.Context, PaymentRequest) error {
			panic("simulated process interruption before provider invocation")
		},
	}
	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("expected the simulated interruption")
			}
		}()
		_, _, _ = f.service.CreateHold(ctx, f.actor, orderID, key)
	}()
	if _, err := f.pool.Exec(ctx, `UPDATE orders SET status='cancelled' WHERE id=$1`, orderID); err != nil {
		t.Fatal(err)
	}
	f.service.Provider = f.provider
	hold, created, err := f.service.CreateHold(ctx, f.actor, orderID, key)
	if !errors.Is(err, ErrOrderPaymentSourceIneligible) || created || hold.Status != "failed" {
		t.Fatalf("ineligible retry: hold=%#v created=%v err=%v", hold, created, err)
	}
	if f.provider.Calls() != 0 {
		t.Fatalf("cancelled order reached provider: calls=%d", f.provider.Calls())
	}
	var paymentStatus string
	if err = f.pool.QueryRow(ctx, `SELECT status FROM payment_operations WHERE order_id=$1 AND idempotency_key=$2`,
		orderID, key).Scan(&paymentStatus); err != nil {
		t.Fatal(err)
	}
	if paymentStatus != "failed" {
		t.Fatalf("pending payment operation status=%s, want failed", paymentStatus)
	}
}


func TestEscrowHoldRejectsWrongScopeAndChangedSourceReplayPostgres(t *testing.T) {
	f := newEscrowTestFixture(t, FakeProviderSuccess, true, nil)
	defer f.close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	key := "escrow-scope-" + newTestID(t)
	created, wasCreated, err := f.service.CreateHold(ctx, f.actor, f.orderID, key)
	if err != nil || !wasCreated || created.Status != "held" {
		t.Fatalf("create initial hold: hold=%#v created=%v err=%v", created, wasCreated, err)
	}

	// A policy update does not rewrite a completed idempotent operation. The
	// original immutable policy snapshot remains the authority for its replay.
	f.service.PolicyResolver = EscrowPolicyResolverFunc(func(_ context.Context, _ string, market, currency string) (EscrowPolicy, error) {
		return EscrowPolicy{Version: "escrow-policy-v2", MarketCode: market, Currency: currency}, nil
	})
	replayed, wasCreated, err := f.service.CreateHold(ctx, f.actor, f.orderID, key)
	if err != nil || wasCreated || replayed.ID != created.ID || replayed.PolicyVersion != created.PolicyVersion || replayed.PolicyVersion == "escrow-policy-v2" {
		t.Fatalf("policy-version replay changed the original snapshot: hold=%#v created=%v err=%v", replayed, wasCreated, err)
	}
	if f.provider.Calls() != 1 {
		t.Fatalf("policy-version replay called provider again: calls=%d", f.provider.Calls())
	}

	wrongTenant := Actor{SubjectID: "other-customer", TenantID: "other-tenant", Role: RoleCustomer}
	if _, _, err = f.service.CreateHold(ctx, wrongTenant, f.orderID, key); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong tenant/identity must be forbidden: %v", err)
	}

	otherOrderID := seedOrderPaymentAttributionOrder(t, ctx, f.pool, f.actor.TenantID, f.actor.SubjectID, "accepted", "OM", "OMR", 5000)
	if _, _, err = f.service.CreateHold(ctx, f.actor, otherOrderID, key); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("same key on a different order must conflict: %v", err)
	}

	if _, err = f.pool.Exec(ctx, `UPDATE orders SET amount_minor=amount_minor+100 WHERE id=$1`, f.orderID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.service.CreateHold(ctx, f.actor, f.orderID, key); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("changed source amount must conflict with the original operation: %v", err)
	}

	if _, err = f.pool.Exec(ctx, `UPDATE orders SET currency='USD' WHERE id=$1`, f.orderID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.service.CreateHold(ctx, f.actor, f.orderID, key); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("currency no longer matching the market must fail closed: %v", err)
	}
	if f.provider.Calls() != 1 {
		t.Fatalf("invalid replay inputs reached provider: calls=%d", f.provider.Calls())
	}
}
