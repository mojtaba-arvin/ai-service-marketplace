package main

import "testing"

func TestDispatchRankingMigrationCreatesVersionedPolicyAndExposureSchema(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply complete migration sequence: %v", err)
	}

	for _, table := range []string{"dispatch_ranking_configs", "dispatch_ranking_config_audit"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration did not create %s", table)
		}
	}

	for _, item := range []struct{ table, column string }{
		{"dispatch_rounds", "ranking_config_id"},
		{"dispatch_rounds", "ranking_version"},
		{"dispatch_round_candidate_evidence", "ranking_config_id"},
		{"dispatch_round_candidate_evidence", "ranking_version"},
		{"dispatch_offers", "offered_at"},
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
		"dispatch_ranking_config_guard",
		"dispatch_ranking_config_audit_immutable",
		"dispatch_ranking_config_audit_no_truncate",
		"dispatch_ranking_config_audit_insert_guard",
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

	var activeScopeIndex bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname=current_schema() AND indexname='dispatch_ranking_one_active_scope_idx')").Scan(&activeScopeIndex); err != nil {
		t.Fatal(err)
	}
	if !activeScopeIndex {
		t.Fatal("migration did not create the one-active-policy-per-scope index")
	}
}
