package main

import (
	"context"
	"strings"
	"testing"
)

func TestOrderReviewMigrationCreatesTenantScopedAuditedTablesAndExplicitGrants(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	for _, table := range []string{"order_reviews", "order_review_appeals", "order_review_events"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("inspect %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration did not create %s", table)
		}
	}

	var grantConstraint, eventConstraint string
	if err := pool.QueryRow(ctx, `
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid='operator_action_grants'::regclass
		  AND conname='operator_action_grants_action_check'
	`).Scan(&grantConstraint); err != nil {
		t.Fatalf("read operator grant allowlist: %v", err)
	}
	if !strings.Contains(grantConstraint, "trust:reviews:moderate") ||
		!strings.Contains(grantConstraint, "trust:reviews:appeal") {
		t.Fatalf("review permissions missing from grant allowlist: %s", grantConstraint)
	}
	if err := pool.QueryRow(ctx, `
		SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid='operator_permission_events'::regclass
		  AND conname='operator_permission_events_action_check'
	`).Scan(&eventConstraint); err != nil {
		t.Fatalf("read operator permission event allowlist: %v", err)
	}
	if !strings.Contains(eventConstraint, "trust:reviews:moderate") ||
		!strings.Contains(eventConstraint, "trust:reviews:appeal") {
		t.Fatalf("review permissions missing from permission-event allowlist: %s", eventConstraint)
	}

	for _, trigger := range []string{
		"order_review_event_insert_guard",
		"order_review_events_immutable",
		"order_review_events_no_truncate",
		"order_review_identity_audit_guard",
		"order_review_appeal_identity_audit_guard",
		"order_review_appeals_no_delete",
		"order_review_appeals_no_truncate",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM pg_trigger
				WHERE tgname=$1 AND NOT tgisinternal
			)
		`, trigger).Scan(&exists); err != nil {
			t.Fatalf("inspect trigger %s: %v", trigger, err)
		}
		if !exists {
			t.Fatalf("migration did not install trigger %s", trigger)
		}
	}

	var grants int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM operator_action_grants
		WHERE action IN ('trust:reviews:moderate','trust:reviews:appeal')
	`).Scan(&grants); err != nil {
		t.Fatalf("inspect default review grants: %v", err)
	}
	if grants != 0 {
		t.Fatalf("migration unexpectedly created %d review grants", grants)
	}

	var recorded bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='097_order_reviews.sql')
	`).Scan(&recorded); err != nil {
		t.Fatalf("inspect migration history: %v", err)
	}
	if !recorded {
		t.Fatal("order review migration was not recorded")
	}
	_ = context.Background()
}
