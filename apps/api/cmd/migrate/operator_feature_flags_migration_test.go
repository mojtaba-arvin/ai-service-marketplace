package main

import "testing"

func TestOperatorFeatureFlagMigrationCreatesVersionedAuditedSettings(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply complete migration sequence: %v", err)
	}

	for _, table := range []string{"operator_feature_flag_settings", "operator_feature_flag_audit"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration did not create %s", table)
		}
	}

	for _, item := range []struct{ table, column string }{
		{"operator_feature_flag_settings", "scope_key"},
		{"operator_feature_flag_settings", "version"},
		{"operator_feature_flag_settings", "last_reason"},
		{"operator_feature_flag_audit", "before_value"},
		{"operator_feature_flag_audit", "after_value"},
		{"operator_feature_flag_audit", "previous_version"},
		{"operator_feature_flag_audit", "new_version"},
	} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name=$2)", item.table, item.column).Scan(&exists); err != nil {
			t.Fatalf("check %s.%s: %v", item.table, item.column, err)
		}
		if !exists {
			t.Fatalf("migration did not add %s.%s", item.table, item.column)
		}
	}

	for _, trigger := range []string{
		"operator_feature_flag_settings_guard",
		"operator_feature_flag_settings_no_truncate",
		"operator_feature_flag_audit_insert_guard",
		"operator_feature_flag_audit_immutable",
		"operator_feature_flag_audit_no_truncate",
		"operator_feature_flag_setting_audit_required",
	} {
		var exists bool
		query := "SELECT EXISTS (SELECT 1 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE t.tgname=$1 AND n.nspname=current_schema() AND NOT t.tgisinternal)"
		if err := pool.QueryRow(ctx, query, trigger).Scan(&exists); err != nil {
			t.Fatalf("check trigger %s: %v", trigger, err)
		}
		if !exists {
			t.Fatalf("migration did not create trigger %s", trigger)
		}
	}

	for _, index := range []string{"operator_feature_flag_settings_target_idx", "operator_feature_flag_audit_scope_idx"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname=current_schema() AND indexname=$1)", index).Scan(&exists); err != nil {
			t.Fatalf("check index %s: %v", index, err)
		}
		if !exists {
			t.Fatalf("migration did not create index %s", index)
		}
	}
}
