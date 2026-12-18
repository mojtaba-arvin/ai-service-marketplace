package main

import (
	"testing"
)

func TestIdentityRetentionMigrationCreatesAppendOnlyAudit(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	_, err := pool.Exec(ctx, `
		INSERT INTO identity_retention_cleanup_audit (
			id, record_class, record_digest, policy_id, policy_version,
			outcome, reason_code, claim_token, attempt_number, worker_version
		) VALUES (
			'0123456789abcdef0123456789abcdef',
			'otp_challenge',
			repeat('a', 64),
			'adopter-policy',
			'v1',
			'skipped',
			'protected_reference',
			'abcdef0123456789abcdef0123456789',
			1,
			'test'
		)
	`)
	if err != nil {
		t.Fatalf("insert cleanup audit event: %v", err)
	}

	for _, statement := range []string{
		`UPDATE identity_retention_cleanup_audit SET outcome='deleted'`,
		`DELETE FROM identity_retention_cleanup_audit`,
		`TRUNCATE identity_retention_cleanup_audit`,
	} {
		if _, err := pool.Exec(ctx, statement); err == nil {
			t.Fatalf("append-only audit accepted forbidden statement: %s", statement)
		}
	}

	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM identity_retention_cleanup_audit").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("audit row count = %d, want 1", count)
	}
}
