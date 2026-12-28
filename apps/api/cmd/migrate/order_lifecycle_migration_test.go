package main

import (
	"fmt"
	"testing"
	"time"
)

func TestOrderLifecycleMigrationBackfillAndAuditImmutability(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	dir := migrationDirectory(t)
	if len(migrationFiles) < 2 {
		t.Fatal("expected lifecycle migration after the existing migration set")
	}
	if err := runWithPool(ctx, pool, migrationFiles[:len(migrationFiles)-1], dir); err != nil {
		t.Fatalf("apply legacy migrations: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	identityID := "lifecycle-backfill-identity-" + suffix
	phone := fmt.Sprintf("+1994%011d", time.Now().UnixNano()%100_000_000_000)
	if _, err := pool.Exec(ctx, `
		INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)
	`, identityID, phone); err != nil {
		t.Fatalf("insert legacy identity: %v", err)
	}

	orders := []struct {
		id     string
		status string
	}{
		{"lifecycle-requested-" + suffix, "requested"},
		{"lifecycle-completed-" + suffix, "completed"},
		{"lifecycle-cancelled-" + suffix, "cancelled"},
	}
	for _, order := range orders {
		if _, err := pool.Exec(ctx, `
			INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id)
			VALUES($1,$2,$3,1200,'USD',$4,$5)
		`, order.id, identityID, order.id, order.status, "tenant-"+suffix); err != nil {
			t.Fatalf("insert legacy order %s: %v", order.id, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO order_completion_approvals(order_id,customer_identity_id)
		VALUES($1,$2)
	`, orders[1].id, identityID); err != nil {
		t.Fatalf("insert legacy completion evidence: %v", err)
	}

	lifecycleMigration := migrationFiles[len(migrationFiles)-1]
	if err := runWithPool(ctx, pool, []string{lifecycleMigration}, dir); err != nil {
		t.Fatalf("apply lifecycle migration: %v", err)
	}

	for _, expected := range []struct {
		orderID string
		state   string
	}{
		{orders[0].id, "REQUESTED"},
		{orders[1].id, "CONFIRMED"},
		{orders[2].id, "CANCELLED_SYSTEM"},
	} {
		var state, role, reason string
		var actorID *string
		if err := pool.QueryRow(ctx, `
			SELECT o.internal_state,a.actor_role,a.reason_code,a.actor_identity_id
			FROM orders o JOIN order_lifecycle_audit a ON a.order_id=o.id
			WHERE o.id=$1 AND a.reason_code='legacy_backfill'
		`, expected.orderID).Scan(&state, &role, &reason, &actorID); err != nil {
			t.Fatalf("read backfill audit for %s: %v", expected.orderID, err)
		}
		if state != expected.state || role != "system" || reason != "legacy_backfill" || actorID != nil {
			t.Fatalf("unexpected backfill for %s: state=%s role=%s reason=%s actor=%v", expected.orderID, state, role, reason, actorID)
		}
	}

	if _, err := pool.Exec(ctx, `
		UPDATE order_lifecycle_audit SET reason_code='tampered'
		WHERE order_id=$1
	`, orders[0].id); err == nil {
		t.Fatal("expected audit UPDATE to be rejected")
	}
	if _, err := pool.Exec(ctx, `
		DELETE FROM order_lifecycle_audit WHERE order_id=$1
	`, orders[0].id); err == nil {
		t.Fatal("expected audit DELETE to be rejected")
	}
	if _, err := pool.Exec(ctx, `TRUNCATE order_lifecycle_audit`); err == nil {
		t.Fatal("expected audit TRUNCATE to be rejected")
	}
}
