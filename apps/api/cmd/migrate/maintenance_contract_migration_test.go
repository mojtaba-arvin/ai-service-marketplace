package main

import "testing"

func TestMaintenanceContractMigrationCreatesImmutableVersionedSchema(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	for _, table := range []string{
		"maintenance_contracts",
		"maintenance_contract_versions",
		"maintenance_contract_version_properties",
		"maintenance_contract_approvals",
		"maintenance_contract_audit_events",
		"maintenance_contract_commands",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration 105 did not create %s", table)
		}
	}

	for _, trigger := range []string{
		"maintenance_contracts_initial_state_guard",
		"maintenance_contracts_guard",
		"maintenance_contracts_no_delete",
		"maintenance_contracts_no_truncate",
		"maintenance_contract_versions_immutable",
		"maintenance_contract_version_properties_immutable",
		"maintenance_contract_version_properties_required",
		"maintenance_contract_approvals_immutable",
		"maintenance_contract_audit_events_immutable",
		"maintenance_contract_commands_immutable",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_trigger t
				JOIN pg_class c ON c.oid=t.tgrelid
				JOIN pg_namespace n ON n.oid=c.relnamespace
				WHERE t.tgname=$1 AND n.nspname=current_schema() AND NOT t.tgisinternal
			)
		`, trigger).Scan(&exists); err != nil {
			t.Fatalf("check trigger %s: %v", trigger, err)
		}
		if !exists {
			t.Fatalf("migration 105 did not create trigger %s", trigger)
		}
	}

	var deferrable, initiallyDeferred bool
	if err := pool.QueryRow(ctx, `
		SELECT condeferrable,condeferred FROM pg_constraint
		WHERE conname='maintenance_contracts_current_version_fk'
		  AND connamespace=current_schema()::regnamespace
	`).Scan(&deferrable, &initiallyDeferred); err != nil {
		t.Fatalf("read current-version foreign key: %v", err)
	}
	if !deferrable || !initiallyDeferred {
		t.Fatalf("current-version foreign key must be initially deferred: deferrable=%v initially_deferred=%v", deferrable, initiallyDeferred)
	}
}

func TestMaintenanceContractMigrationRegistryIncludesVersion105(t *testing.T) {
	found := false
	for _, name := range migrationFiles {
		if name == "105_maintenance_contracts.sql" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("migration registry does not include 105_maintenance_contracts.sql")
	}
}
