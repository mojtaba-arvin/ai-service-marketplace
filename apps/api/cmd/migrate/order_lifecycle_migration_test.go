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
	lifecycleMigrationIndex := -1
	for i, name := range migrationFiles {
		if name == "096_order_lifecycle_state_machine.sql" {
			lifecycleMigrationIndex = i
			break
		}
	}
	if lifecycleMigrationIndex < 0 {
		t.Fatal("096_order_lifecycle_state_machine.sql not found in migration files")
	}
	// Apply only the migrations before 096 so the legacy rows below exist
	// before the lifecycle backfill runs. Newer migrations (including 097)
	// must not move this fixture past the migration under test.
	if err := runWithPool(ctx, pool, migrationFiles[:lifecycleMigrationIndex], dir); err != nil {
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
		{"lifecycle-accepted-" + suffix, "accepted"},
		{"lifecycle-in-progress-" + suffix, "in_progress"},
		{"lifecycle-completed-" + suffix, "completed"},
		{"lifecycle-cancelled-" + suffix, "cancelled"},
		{"lifecycle-disputed-" + suffix, "disputed"},
		{"lifecycle-customer-cancelled-" + suffix, "requested"},
	}
	for _, order := range orders[:6] {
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
	`, orders[3].id, identityID); err != nil {
		t.Fatalf("insert legacy completion evidence: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('US','en-US','USD','UTC','lifecycle-v1',true)
	`); err != nil {
		t.Fatalf("insert cancellation market: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,
		                   scheduled_at,country_code,region_code,city_code,area_code)
		VALUES($1,$2,$3,1200,'USD','requested',$4,now()+interval '1 day','US','CA','San Francisco','Downtown')
	`, orders[6].id, identityID, orders[6].id, "tenant-"+suffix); err != nil {
		t.Fatalf("insert customer-cancelled legacy order: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO cancellation_policies(
			id,market_code,policy_version,actor_role,from_status,cutoff_minutes,
			fee_basis_points,effective_from,created_by_identity_id
		) VALUES($1,'US','lifecycle-v1','customer','requested',1440,0,now()-interval '1 day',$2)
	`, "lifecycle-policy-"+suffix, identityID); err != nil {
		t.Fatalf("insert cancellation policy: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO order_cancellations(
			id,order_id,actor_identity_id,actor_role,idempotency_key,request_hash,
			market_code,policy_version,from_status,currency,amount_minor,fee_minor,refund_minor,reason
		) VALUES($1,$2,$3,'customer',$4,decode(repeat('ab',32),'hex'),
		         'US','lifecycle-v1','requested','USD',1200,0,1200,'legacy cancellation evidence')
	`, "lifecycle-cancel-evidence-"+suffix, orders[6].id, identityID, "legacy-cancel-"+suffix); err != nil {
		t.Fatalf("insert legacy cancellation evidence: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE orders SET status='cancelled' WHERE id=$1`, orders[6].id); err != nil {
		t.Fatalf("apply legacy cancellation status: %v", err)
	}

	if err := runWithPool(ctx, pool, []string{migrationFiles[lifecycleMigrationIndex]}, dir); err != nil {
		t.Fatalf("apply lifecycle migration: %v", err)
	}

	for _, expected := range []struct {
		orderID   string
		fromState string
		state     string
		role      string
		reason    string
		actorID   string
	}{
		{orders[0].id, "", "REQUESTED", "system", "legacy_backfill", ""},
		{orders[1].id, "", "ACCEPTED", "system", "legacy_backfill", ""},
		{orders[2].id, "", "IN_PROGRESS", "system", "legacy_backfill", ""},
		{orders[3].id, "COMPLETED_BY_PRO", "CONFIRMED", "customer", "legacy_completion_approval", identityID},
		{orders[4].id, "", "CANCELLED_SYSTEM", "system", "legacy_backfill", ""},
		{orders[5].id, "", "DISPUTED", "system", "legacy_backfill", ""},
		{orders[6].id, "REQUESTED", "CANCELLED_CUSTOMER", "customer", "legacy_cancellation_evidence", identityID},
	} {
		var state, role, reason string
		var actorID, fromState *string
		if err := pool.QueryRow(ctx, `
			SELECT a.from_state,o.internal_state,a.actor_role,a.reason_code,a.actor_identity_id
			FROM orders o JOIN order_lifecycle_audit a ON a.order_id=o.id
			WHERE o.id=$1
		`, expected.orderID).Scan(&fromState, &state, &role, &reason, &actorID); err != nil {
			t.Fatalf("read backfill audit for %s: %v", expected.orderID, err)
		}
		actualActorID, actualFromState := "", ""
		if actorID != nil { actualActorID = *actorID }
		if fromState != nil { actualFromState = *fromState }
		if state != expected.state || actualFromState != expected.fromState || role != expected.role || reason != expected.reason || actualActorID != expected.actorID {
			t.Fatalf("unexpected backfill for %s: from=%s state=%s role=%s reason=%s actor=%s", expected.orderID, actualFromState, state, role, reason, actualActorID)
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
