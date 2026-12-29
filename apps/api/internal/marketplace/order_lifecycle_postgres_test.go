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

func TestOrderLifecycleTenantIsolationAndConcurrentTransitionsPostgres(t *testing.T) {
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
		"001_walking_skeleton.sql",
		"002_identity.sql",
		"004_catalog.sql",
		"005_pricing.sql",
		"015_order_schedule.sql",
		"022_identity_memberships.sql",
		"023_order_tenant_scope.sql",
		"096_order_lifecycle_state_machine.sql",
	} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	customerID := "lifecycle-customer-" + suffix
	operatorID := "lifecycle-operator-" + suffix
	for i, id := range []string{customerID, operatorID} {
		phone := fmt.Sprintf("+1994%011d", (time.Now().UnixNano()+int64(i))%100_000_000_000)
		if _, err = pool.Exec(ctx, `
			INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)
		`, id, phone); err != nil {
			t.Fatalf("insert identity %s: %v", id, err)
		}
	}
	orderID := "lifecycle-order-" + suffix
	tenantID := "lifecycle-tenant-" + suffix
	if _, err = pool.Exec(ctx, `
		INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id)
		VALUES($1,$2,$3,1200,'USD','requested',$4)
	`, orderID, customerID, orderID, tenantID); err != nil {
		t.Fatalf("insert order: %v", err)
	}

	customer := Actor{SubjectID: customerID, TenantID: tenantID, Role: RoleCustomer}
	operator := Actor{SubjectID: operatorID, TenantID: tenantID, Role: RoleOperator}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = recordOrderLifecycleTransitionTx(ctx, tx, customer, orderID, OrderLifecycleRequested, OrderLifecycleRequested, "order_created"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("record initial lifecycle state: %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var initialCount int
	var initialFrom *string
	var initialState, initialActor, initialRole, initialReason string
	if err = pool.QueryRow(ctx, `
		SELECT count(*),min(from_state),min(to_state),min(actor_identity_id),min(actor_role),min(reason_code)
		FROM order_lifecycle_audit WHERE order_id=$1
	`, orderID).Scan(&initialCount, &initialFrom, &initialState, &initialActor, &initialRole, &initialReason); err != nil {
		t.Fatal(err)
	}
	if initialCount != 1 || initialFrom != nil || initialState != string(OrderLifecycleRequested) ||
		initialActor != customerID || initialRole != string(RoleCustomer) || initialReason != "order_created" {
		t.Fatalf("unexpected initial audit: count=%d from=%v to=%s actor=%s role=%s reason=%s",
			initialCount, initialFrom, initialState, initialActor, initialRole, initialReason)
	}

	crossTenant := operator
	crossTenant.TenantID = "another-tenant-" + suffix
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = recordOrderLifecycleTransitionTx(ctx, tx, crossTenant, orderID, OrderLifecycleRequested, OrderLifecycleMatching, "dispatch_matching_started")
	_ = tx.Rollback(ctx)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant transition error = %v, want ErrForbidden", err)
	}

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = recordOrderLifecycleTransitionTx(ctx, tx, operator, orderID, OrderLifecycleRequested, OrderLifecycleSettled, "premature_settlement")
	_ = tx.Rollback(ctx)
	if !errors.Is(err, ErrInvalidOrderLifecycleTransition) {
		t.Fatalf("invalid transition error = %v, want ErrInvalidOrderLifecycleTransition", err)
	}

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = recordOrderLifecycleTransitionTx(ctx, tx, operator, orderID, OrderLifecycleRequested, OrderLifecycleMatching, "dispatch_matching_started"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("record matching state: %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	staleTx, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	staleErr := recordOrderLifecycleTransitionTx(ctx, staleTx, operator, orderID, OrderLifecycleRequested, OrderLifecycleOffered, "stale_offer_attempt")
	_ = staleTx.Rollback(ctx)
	if !errors.Is(staleErr, ErrStaleOrderLifecycleTransition) {
		t.Fatalf("stale source transition error = %v, want ErrStaleOrderLifecycleTransition", staleErr)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			concurrentTx, beginErr := pool.Begin(ctx)
			if beginErr != nil {
				results <- beginErr
				return
			}
			transitionErr := recordOrderLifecycleTransitionTx(ctx, concurrentTx, operator, orderID, OrderLifecycleMatching, OrderLifecycleOffered, "dispatch_offers_created")
			if transitionErr != nil {
				_ = concurrentTx.Rollback(ctx)
				results <- transitionErr
				return
			}
			results <- concurrentTx.Commit(ctx)
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	successes, stale := 0, 0
	for result := range results {
		switch {
		case result == nil:
			successes++
		case errors.Is(result, ErrStaleOrderLifecycleTransition):
			stale++
		default:
			t.Fatalf("unexpected concurrent transition result: %v", result)
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("concurrent transition results: successes=%d stale=%d, want 1 each", successes, stale)
	}

	terminalTx, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	if err = recordOrderLifecycleTransitionTx(ctx, terminalTx, customer, orderID, OrderLifecycleOffered, OrderLifecycleCancelledCustomer, "customer_cancelled"); err != nil {
		_ = terminalTx.Rollback(ctx)
		t.Fatalf("record terminal cancellation: %v", err)
	}
	if err = terminalTx.Commit(ctx); err != nil { t.Fatal(err) }

	reopenTx, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	reopenErr := recordOrderLifecycleTransitionTx(ctx, reopenTx, customer, orderID, OrderLifecycleCancelledCustomer, OrderLifecycleRequested, "terminal_reopen_attempt")
	_ = reopenTx.Rollback(ctx)
	if !errors.Is(reopenErr, ErrInvalidOrderLifecycleTransition) {
		t.Fatalf("terminal reopen error = %v, want ErrInvalidOrderLifecycleTransition", reopenErr)
	}

	var auditCount int
	if err = pool.QueryRow(ctx, `
		SELECT count(*) FROM order_lifecycle_audit WHERE tenant_id=$1 AND order_id=$2
	`, tenantID, orderID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 4 {
		t.Fatalf("audit row count=%d, want exactly 4 committed transitions", auditCount)
	}
	var publicStatus string
	if err = pool.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1`, orderID).Scan(&publicStatus); err != nil {
		t.Fatal(err)
	}
	if publicStatus != "requested" {
		t.Fatalf("internal transitions changed public status to %q", publicStatus)
	}
	var lifecycleEvents int
	if err = pool.QueryRow(ctx, `
		SELECT count(*) FROM outbox_events
		WHERE aggregate_id=$1 AND event_type LIKE 'order.lifecycle%'
	`, orderID).Scan(&lifecycleEvents); err != nil {
		t.Fatal(err)
	}
	if lifecycleEvents != 0 {
		t.Fatalf("internal lifecycle emitted %d external lifecycle events", lifecycleEvents)
	}
}
