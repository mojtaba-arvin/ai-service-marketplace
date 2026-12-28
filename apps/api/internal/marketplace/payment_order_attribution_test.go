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

func newOrderPaymentAttributionPool(t *testing.T) (*pgxpool.Pool, func()) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
		return nil, func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "payment_order_attribution_" + fmt.Sprint(time.Now().UnixNano())
	if _, err = adminPool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		adminPool.Close()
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
		"001_walking_skeleton.sql",
		"002_identity.sql",
		"007_market_config.sql",
		"009_ledger_accounts.sql",
		"010_ledger_idempotency_reversal.sql",
		"011_payment_adapter_contract.sql",
		"012_settlement_reconciliation.sql",
		"015_order_schedule.sql",
		"022_identity_memberships.sql", "052_identity_membership_lifecycle.sql",
		"023_order_tenant_scope.sql",
		"033_incident_report_intake.sql",
		"042_order_payment_attribution.sql",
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
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		adminPool.Close()
	}
	return pool, cleanup
}

func seedOrderPaymentAttributionMarket(t *testing.T, ctx context.Context, pool *pgxpool.Pool, code, currency string, enabled bool) {
	t.Helper()
	_, err := pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES($1,'en-OM',$2,'Asia/Muscat','test-v1',$3)
		ON CONFLICT(code) DO NOTHING
	`, code, currency, enabled)
	if err != nil {
		t.Fatal(err)
	}
}

func seedOrderPaymentAttributionOrder(
	t *testing.T, ctx context.Context, pool *pgxpool.Pool,
	tenantID, customerID, status, countryCode, currency string, amount int64,
) string {
	t.Helper()
	orderID := "order-" + newTestID(t)
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders
			(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,
			 scheduled_at,country_code,region_code,city_code,area_code)
		VALUES($1,$2,$3,$4,$5,$6,$7,now(),$8,'muscat','muscat','al-khuwair')
	`, orderID, customerID, "order-key-"+orderID, amount, currency, status, tenantID, countryCode); err != nil {
		t.Fatal(err)
	}
	return orderID
}

func seedOrderPaymentAttributionCustomer(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID string) Actor {
	t.Helper()
	customerID := newTestIdentity(t, ctx, pool)
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'customer')
	`, "membership-"+newTestID(t), customerID, tenantID); err != nil {
		t.Fatal(err)
	}
	return Actor{SubjectID: customerID, TenantID: tenantID, Role: RoleCustomer}
}

func createOrderPaymentAttributionJournal(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *Store, amount int64, currency, suffix string) string {
	t.Helper()
	cash, err := store.CreateLedgerAccount(ctx, "attr_cash_"+suffix, currency, "debit")
	if err != nil {
		t.Fatal(err)
	}
	payable, err := store.CreateLedgerAccount(ctx, "attr_payable_"+suffix, currency, "credit")
	if err != nil {
		t.Fatal(err)
	}
	journal, err := store.PostJournal(ctx, "attr-journal-"+suffix, currency, "Verified order capture", []JournalLine{
		{AccountCode: cash.Code, Side: "debit", AmountMinor: amount, Currency: currency},
		{AccountCode: payable.Code, Side: "credit", AmountMinor: amount, Currency: currency},
	})
	if err != nil {
		t.Fatal(err)
	}
	return journal.ID
}

func createSucceededOrderCapture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *Store, actor Actor, orderID, key, suffix string, amount int64, currency string) (PaymentOperation, string) {
	t.Helper()
	op, created, err := store.BeginOrderPaymentCapture(ctx, actor, orderID, "fake", key)
	if err != nil || !created || op.OperationType != "capture" || op.AmountMinor != amount || op.Currency != currency {
		t.Fatalf("begin order capture: %#v created=%v err=%v", op, created, err)
	}
	op, err = store.RecordPaymentOutcome(ctx, op.ID, "succeeded", "provider-ref-"+suffix, "")
	if err != nil {
		t.Fatalf("record successful capture: %v", err)
	}
	journalID := createOrderPaymentAttributionJournal(t, ctx, pool, store, amount, currency, suffix)
	if err = store.LinkPaymentOperationToJournal(ctx, op.ID, journalID); err != nil {
		t.Fatalf("link capture to journal: %v", err)
	}
	return op, journalID
}

func TestOrderPaymentAttributionPostgres(t *testing.T) {
	pool, cleanup := newOrderPaymentAttributionPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "tenant-" + newTestID(t)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", false)
	actor := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenantID)
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000)

	op, created, err := store.BeginOrderPaymentCapture(ctx, actor, orderID, "fake", "order-capture-"+newTestID(t))
	if err != nil || !created || op.OperationType != "capture" || op.AmountMinor != 5000 || op.Currency != "OMR" {
		t.Fatalf("begin order capture: %#v created=%v err=%v", op, created, err)
	}
	replay, created, err := store.BeginOrderPaymentCapture(ctx, actor, orderID, "fake", op.IdempotencyKey)
	if err != nil || created || replay.ID != op.ID {
		t.Fatalf("identical order capture must replay: %#v created=%v err=%v", replay, created, err)
	}
	otherOrder := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000)
	if _, _, err = store.BeginOrderPaymentCapture(ctx, actor, otherOrder, "fake", op.IdempotencyKey); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("same idempotency key cannot be rebound to another order: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE payment_operations SET order_id=$2 WHERE id=$1", op.ID, otherOrder); err == nil {
		t.Fatal("payment operation order attribution must be immutable")
	}
	if _, _, err = store.BeginPaymentOperation(ctx, "fake", "capture", op.IdempotencyKey, 5000, "OMR"); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("generic payment path must not replay an order-bound operation: %v", err)
	}
	op, err = store.RecordPaymentOutcome(ctx, op.ID, "succeeded", "provider-ref-"+newTestID(t), "")
	if err != nil {
		t.Fatal(err)
	}
	journalID := createOrderPaymentAttributionJournal(t, ctx, pool, store, 5000, "OMR", newTestID(t))
	if err = store.LinkPaymentOperationToJournal(ctx, op.ID, journalID); err != nil {
		t.Fatal(err)
	}

	attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil {
		t.Fatalf("attribute successful capture: %v", err)
	}
	if attribution.ID == "" || attribution.TenantID != tenantID || attribution.OrderID != orderID ||
		attribution.OperationID != op.ID || attribution.JournalID != journalID ||
		attribution.MarketCode != "OM" || attribution.AmountMinor != 5000 || attribution.Currency != "OMR" {
		t.Fatalf("unexpected immutable attribution: %+v", attribution)
	}
	replayed, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
	if err != nil || replayed.ID != attribution.ID {
		t.Fatalf("attribution replay must return the same opaque ID: %+v %v", replayed, err)
	}
	var rows, events int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_order_attributions WHERE tenant_id=$1 AND order_id=$2", tenantID, orderID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_order_attribution_events WHERE attribution_id=$1", attribution.ID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || events != 1 {
		t.Fatalf("attribution and audit must be one immutable row each; rows=%d events=%d", rows, events)
	}
	if _, err = pool.Exec(ctx, "UPDATE payment_order_attributions SET amount_minor=1 WHERE id=$1", attribution.ID); err == nil {
		t.Fatal("attribution update must be rejected")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM payment_order_attribution_events WHERE attribution_id=$1", attribution.ID); err == nil {
		t.Fatal("attribution audit deletion must be rejected")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE payment_order_attribution_events, payment_order_attributions"); err == nil {
		t.Fatal("attribution truncate must be rejected")
	}
}

func TestOrderPaymentAttributionFailsClosedForInvalidSourcesPostgres(t *testing.T) {
	pool, cleanup := newOrderPaymentAttributionPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "tenant-" + newTestID(t)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "US", "USD", true)
	actor := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenantID)

	cancelled := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "cancelled", "OM", "OMR", 5000)
	if _, _, err := store.BeginOrderPaymentCapture(ctx, actor, cancelled, "fake", "cancelled-"+newTestID(t)); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("cancelled order must not create a capture source: %v", err)
	}
	disputed := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "disputed", "OM", "OMR", 5000)
	if _, _, err := store.BeginOrderPaymentCapture(ctx, actor, disputed, "fake", "disputed-"+newTestID(t)); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("disputed order must not create a capture source: %v", err)
	}
	missingMarket := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "GB", "GBP", 5000)
	if _, _, err := store.BeginOrderPaymentCapture(ctx, actor, missingMarket, "fake", "missing-market-"+newTestID(t)); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("missing market mapping must fail closed: %v", err)
	}
	marketCurrencyMismatch := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "US", "OMR", 5000)
	if _, _, err := store.BeginOrderPaymentCapture(ctx, actor, marketCurrencyMismatch, "fake", "market-currency-"+newTestID(t)); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("market/order currency mismatch must fail closed: %v", err)
	}
	wrongTenant := Actor{SubjectID: actor.SubjectID, TenantID: "other-tenant", Role: RoleCustomer}
	if _, _, err := store.BeginOrderPaymentCapture(ctx, wrongTenant, seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000), "fake", "wrong-tenant-"+newTestID(t)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("wrong-tenant actor must fail closed: %v", err)
	}

	unknownOrder := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000)
	unknown, created, err := store.BeginOrderPaymentCapture(ctx, actor, unknownOrder, "fake", "unknown-"+newTestID(t))
	if err != nil || !created {
		t.Fatalf("begin unknown outcome operation: %#v %v", unknown, err)
	}
	unknown, err = store.RecordPaymentOutcome(ctx, unknown.ID, "unknown", "", "provider_timeout")
	if err != nil || unknown.Status != "unknown" {
		t.Fatalf("record unknown provider outcome: %#v %v", unknown, err)
	}
	if _, err = store.AttributeSuccessfulOrderCapture(ctx, unknown.ID); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("unknown provider outcome must not be attributed: %v", err)
	}
	if _, created, err = store.BeginOrderPaymentCapture(ctx, actor, unknownOrder, "fake", "unknown-retry-"+newTestID(t)); !errors.Is(err, ErrOrderPaymentAttributionConflict) || created {
		t.Fatalf("unknown outcome must block a second capture until reconciled: created=%v err=%v", created, err)
	}
	withoutLedgerOrder := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "accepted", "OM", "OMR", 5000)
	withoutLedger, created, err := store.BeginOrderPaymentCapture(ctx, actor, withoutLedgerOrder, "fake", "no-ledger-"+newTestID(t))
	if err != nil || !created {
		t.Fatalf("begin capture without ledger: %#v %v", withoutLedger, err)
	}
	if _, err = store.RecordPaymentOutcome(ctx, withoutLedger.ID, "succeeded", "provider-ref-no-ledger", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AttributeSuccessfulOrderCapture(ctx, withoutLedger.ID); !errors.Is(err, ErrOrderPaymentSourceIneligible) {
		t.Fatalf("successful capture without an immutable ledger link must not be attributed: %v", err)
	}
	failedOrder := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000)
	failedOp, created, err := store.BeginOrderPaymentCapture(ctx, actor, failedOrder, "fake", "failed-"+newTestID(t))
	if err != nil || !created {
		t.Fatalf("begin failed capture: %#v created=%v err=%v", failedOp, created, err)
	}
	if _, err = store.RecordPaymentOutcome(ctx, failedOp.ID, "failed", "", "provider_declined"); err != nil {
		t.Fatal(err)
	}
	if _, created, err = store.BeginOrderPaymentCapture(ctx, actor, failedOrder, "fake", "retry-after-failure-"+newTestID(t)); err != nil || !created {
		t.Fatalf("known failed capture may be retried with a new idempotency key: created=%v err=%v", created, err)
	}

	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM payment_order_attributions").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("invalid sources must not create attribution rows; got %d", count)
	}
}

func TestOrderPaymentAttributionConcurrencyAndCompetingCapturePostgres(t *testing.T) {
	pool, cleanup := newOrderPaymentAttributionPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "tenant-" + newTestID(t)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", false)
	actor := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenantID)
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "accepted", "OM", "OMR", 5000)
	op, journalID := createSucceededOrderCapture(t, ctx, pool, store, actor, orderID, "concurrent-"+newTestID(t), newTestID(t), 5000, "OMR")
	_ = journalID

	const workers = 6
	var wg sync.WaitGroup
	results := make(chan OrderPaymentAttribution, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			attribution, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID)
			if err != nil {
				errs <- err
				return
			}
			results <- attribution
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent idempotent attribution: %v", err)
	}
	var firstID string
	for attribution := range results {
		if firstID == "" {
			firstID = attribution.ID
		} else if attribution.ID != firstID {
			t.Fatalf("concurrent replay returned different attribution IDs: %s vs %s", firstID, attribution.ID)
		}
	}

	if _, created, err := store.BeginOrderPaymentCapture(ctx, actor, orderID, "fake", "competing-"+newTestID(t)); !errors.Is(err, ErrOrderPaymentAttributionConflict) || created {
		t.Fatalf("a second live capture must not replace the authoritative source: created=%v err=%v", created, err)
	}
}


func TestBeginOrderPaymentAuthorizationIsIdempotentAndOrderScoped(t *testing.T) {
	pool, cleanup := newOrderPaymentAttributionPool(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &Store{DB: pool}
	tenantID := "tenant-" + newTestID(t)
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", false)
	actor := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenantID)
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000)

	op, created, err := store.BeginOrderPaymentAuthorization(ctx, actor, orderID, "fake", "order-authorize-"+newTestID(t))
	if err != nil || !created || op.OperationType != "authorize" || op.AmountMinor != 5000 || op.Currency != "OMR" || op.Status != "pending" {
		t.Fatalf("begin order authorization: %#v created=%v err=%v", op, created, err)
	}
	replay, created, err := store.BeginOrderPaymentAuthorization(ctx, actor, orderID, "fake", op.IdempotencyKey)
	if err != nil || created || replay.ID != op.ID {
		t.Fatalf("identical authorization must replay: %#v created=%v err=%v", replay, created, err)
	}
	otherOrder := seedOrderPaymentAttributionOrder(t, ctx, pool, tenantID, actor.SubjectID, "requested", "OM", "OMR", 5000)
	if _, _, err = store.BeginOrderPaymentAuthorization(ctx, actor, otherOrder, "fake", op.IdempotencyKey); !errors.Is(err, ErrPaymentIdempotencyConflict) {
		t.Fatalf("authorization key must not be reused for another order: %v", err)
	}
	var operationType string
	if err = pool.QueryRow(ctx, `SELECT operation_type FROM payment_operations WHERE id=$1`, op.ID).Scan(&operationType); err != nil || operationType != "authorize" {
		t.Fatalf("persisted operation type = %q err=%v", operationType, err)
	}
}
