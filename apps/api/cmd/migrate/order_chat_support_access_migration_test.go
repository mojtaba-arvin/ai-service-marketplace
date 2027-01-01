package main

import (
	"strings"
	"testing"
)

func TestOrderChatSupportAccessMigrationRegistersExplicitGrantAndAuditSchema(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply complete migration sequence: %v", err)
	}
	if len(migrationFiles) == 0 || migrationFiles[len(migrationFiles)-1] != "103_order_chat_retention_cleanup_runs.sql" {
		t.Fatalf("migration 103 is not the final registered migration: %v", migrationFiles)
	}
	var recorded bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", "101_order_chat_support_access.sql").Scan(&recorded); err != nil || !recorded {
		t.Fatalf("migration 101 recorded=%v err=%v", recorded, err)
	}
	for _, table := range []string{"order_chat_support_access", "order_chat_support_access_events"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s exists=%v err=%v", table, exists, err)
		}
	}
	var rateLimitsTable bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "order_chat_rate_limits").Scan(&rateLimitsTable); err != nil || !rateLimitsTable {
		t.Fatalf("order_chat_rate_limits exists=%v err=%v", rateLimitsTable, err)
	}
	for _, column := range []string{"tenant_id", "order_id", "identity_id", "operation", "window_started_at", "request_count", "expires_at"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='order_chat_rate_limits' AND column_name=$1)", column).Scan(&exists); err != nil || !exists {
			t.Fatalf("rate-limit column %s exists=%v err=%v", column, exists, err)
		}
	}
	var cleanupRunsTable bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "order_chat_retention_cleanup_runs").Scan(&cleanupRunsTable); err != nil || !cleanupRunsTable {
		t.Fatalf("order_chat_retention_cleanup_runs exists=%v err=%v", cleanupRunsTable, err)
	}
	for _, column := range []string{"run_id", "policy_versions", "batch_limit", "dry_run", "eligible_count", "deleted_count", "has_more", "created_at"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='order_chat_retention_cleanup_runs' AND column_name=$1)", column).Scan(&exists); err != nil || !exists {
			t.Fatalf("cleanup run column %s exists=%v err=%v", column, exists, err)
		}
	}
	var contentColumns int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='order_chat_retention_cleanup_runs' AND column_name IN ('message_id','body','contact_value')").Scan(&contentColumns); err != nil || contentColumns != 0 {
		t.Fatalf("cleanup run evidence content columns=%d err=%v, want none", contentColumns, err)
	}
	for _, trigger := range []string{"order_chat_retention_cleanup_runs_immutable", "order_chat_retention_cleanup_runs_no_truncate"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='order_chat_retention_cleanup_runs'::regclass AND tgname=$1 AND NOT tgisinternal)", trigger).Scan(&exists); err != nil || !exists {
			t.Fatalf("cleanup run trigger %s exists=%v err=%v", trigger, exists, err)
		}
	}
	for _, table := range []string{"order_chat_messages", "order_chat_audit_events"} {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema=current_schema() AND table_name=$1 AND column_name='support_access_grant_id'
			)
		`, table).Scan(&exists); err != nil || !exists {
			t.Fatalf("%s support_access_grant_id exists=%v err=%v", table, exists, err)
		}
	}
	for _, constraint := range []struct {
		name, required string
	}{
		{"support_agent_action_grants_action_check", "support:order_chat:read"},
		{"support_agent_action_grants_action_check", "support:order_chat:send"},
		{"operator_action_grants_action_check", "order_chat:support:grant"},
	} {
		var definition string
		if err := pool.QueryRow(ctx, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname=$1 AND connamespace=current_schema()::regnamespace", constraint.name).Scan(&definition); err != nil {
			t.Fatalf("read constraint %s: %v", constraint.name, err)
		}
		if !strings.Contains(definition, constraint.required) {
			t.Fatalf("constraint %s does not include %q: %s", constraint.name, constraint.required, definition)
		}
	}
	for _, trigger := range []struct {
		table, name string
	}{
		{"order_chat_support_access", "order_chat_support_access_guard"},
		{"order_chat_support_access", "order_chat_support_access_no_truncate"},
		{"order_chat_support_access_events", "order_chat_support_access_events_insert_guard"},
		{"order_chat_support_access_events", "order_chat_support_access_events_immutable"},
		{"order_chat_support_access_events", "order_chat_support_access_events_no_truncate"},
	} {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_trigger
				WHERE tgrelid=$1::regclass AND tgname=$2 AND NOT tgisinternal
			)
		`, trigger.table, trigger.name).Scan(&exists); err != nil || !exists {
			t.Fatalf("trigger %s on %s exists=%v err=%v", trigger.name, trigger.table, exists, err)
		}
	}
}
