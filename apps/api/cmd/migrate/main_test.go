package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func migrationTestPool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("create admin pool: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Fatalf("ping PostgreSQL: %v", err)
	}

	schema := fmt.Sprintf("migration_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatalf("create isolated schema: %v", err)
	}

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("parse test database URL: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("create schema-scoped pool: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	return pool, schema
}

func migrationTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func migrationDirectory(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func migrationHistoryCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&count); err != nil {
		t.Fatalf("count migration history: %v", err)
	}
	return count
}

func TestRunAppliesMigrationsOnceAndSkipsCompletedVersions(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	dir := migrationDirectory(t)

	if err := runWithPool(ctx, pool, migrationFiles, dir); err != nil {
		t.Fatalf("initial migration run: %v", err)
	}
	if got := migrationHistoryCount(t, ctx, pool); got != len(migrationFiles) {
		t.Fatalf("recorded migration count = %d, want %d", got, len(migrationFiles))
	}

	if err := runWithPool(ctx, pool, migrationFiles, dir); err != nil {
		t.Fatalf("migration replay: %v", err)
	}
	if got := migrationHistoryCount(t, ctx, pool); got != len(migrationFiles) {
		t.Fatalf("replay changed migration history count to %d, want %d", got, len(migrationFiles))
	}
}

func TestRunBootstrapsLegacySchemaWithoutMigrationHistory(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	dir := migrationDirectory(t)

	// Simulate a database created by the previous API-startup migration path:
	// all migrations through 077 exist, before escrow migration 078, but schema_migrations has never been created.
	for _, name := range migrationFiles {
		if name == "078_finance_order_escrow_holds.sql" {
			break
		}
		sql, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read legacy migration %s: %v", name, err)
		}
		if _, err := pool.Exec(ctx, string(sql), pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Fatalf("apply legacy migration %s: %v", name, err)
		}
	}

	if err := runWithPool(ctx, pool, migrationFiles, dir); err != nil {
		t.Fatalf("bootstrap legacy schema: %v", err)
	}
	if got := migrationHistoryCount(t, ctx, pool); got != len(migrationFiles) {
		t.Fatalf("legacy bootstrap recorded %d versions, want %d", got, len(migrationFiles))
	}
}

func TestRunSerializesConcurrentInvocations(t *testing.T) {
	pool, schema := migrationTestPool(t)
	ctx := migrationTestContext(t)
	dir := migrationDirectory(t)

	config, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	secondPool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("create second migration pool: %v", err)
	}
	t.Cleanup(secondPool.Close)

	results := make(chan error, 2)
	go func() { results <- runWithPool(ctx, pool, migrationFiles, dir) }()
	go func() { results <- runWithPool(ctx, secondPool, migrationFiles, dir) }()
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatalf("concurrent migration invocation %d: %v", i+1, err)
		}
	}
	if got := migrationHistoryCount(t, ctx, pool); got != len(migrationFiles) {
		t.Fatalf("concurrent runs recorded %d versions, want %d", got, len(migrationFiles))
	}
}

func TestRunRollsBackFailedMigrationAndCanRetry(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "001_retryable.sql")

	broken := "CREATE TABLE rollback_probe (id integer PRIMARY KEY); INSERT INTO missing_table(id) VALUES (1);"
	if err := os.WriteFile(file, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runWithPool(ctx, pool, []string{"001_retryable.sql"}, dir); err == nil {
		t.Fatal("expected the invalid migration to fail")
	}

	var tableExists, versionRecorded bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('rollback_probe') IS NOT NULL").Scan(&tableExists); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)", "001_retryable.sql").Scan(&versionRecorded); err != nil {
		t.Fatal(err)
	}
	if tableExists || versionRecorded {
		t.Fatalf("failed migration was not rolled back: table_exists=%v version_recorded=%v", tableExists, versionRecorded)
	}

	if err := os.WriteFile(file, []byte("CREATE TABLE rollback_probe (id integer PRIMARY KEY);"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runWithPool(ctx, pool, []string{"001_retryable.sql"}, dir); err != nil {
		t.Fatalf("retry after correcting failed migration: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT to_regclass('rollback_probe') IS NOT NULL").Scan(&tableExists); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)", "001_retryable.sql").Scan(&versionRecorded); err != nil {
		t.Fatal(err)
	}
	if !tableExists || !versionRecorded {
		t.Fatalf("successful retry was not committed: table_exists=%v version_recorded=%v", tableExists, versionRecorded)
	}
}


func TestAcademyMigrationsCreateImmutableTablesAndPublisherGrant(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	for _, table := range []string{
		"academy_modules",
		"academy_module_versions",
		"academy_assessments",
		"academy_assessment_skills",
		"academy_assessment_questions",
		"academy_attempts",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration did not create %s", table)
		}
	}

	for _, constraint := range []string{"operator_action_grants_action_check", "operator_permission_events_action_check"} {
		var definition string
		if err := pool.QueryRow(ctx, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname=$1 AND connamespace=current_schema()::regnamespace", constraint).Scan(&definition); err != nil {
			t.Fatalf("read %s: %v", constraint, err)
		}
		if !strings.Contains(definition, "academy:publish") {
			t.Fatalf("%s does not allow academy:publish: %s", constraint, definition)
		}
	}

	for _, trigger := range []string{
		"academy_modules_immutable",
		"academy_module_versions_immutable",
		"academy_assessments_immutable",
		"academy_assessment_skills_immutable",
		"academy_assessment_questions_immutable",
		"academy_attempts_immutable",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE t.tgname=$1 AND n.nspname=current_schema() AND NOT t.tgisinternal)", trigger).Scan(&exists); err != nil {
			t.Fatalf("check trigger %s: %v", trigger, err)
		}
		if !exists {
			t.Fatalf("migration did not create trigger %s", trigger)
		}
	}
}

func TestMigrationFilesMatchDisk(t *testing.T) {
	dir := migrationDirectory(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read migration directory: %v", err)
	}
	var actual []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			actual = append(actual, entry.Name())
		}
	}
	if !reflect.DeepEqual(actual, migrationFiles) {
		t.Fatalf("migrationFiles drifted from disk: configured=%v disk=%v", migrationFiles, actual)
	}
}

func TestTrustCredentialMigrationCreatesAuditedTablesAndGrants(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	for _, table := range []string{
		"trust_credential_reviews",
		"trust_credential_evidence",
		"trust_credential_events",
		"trust_credential_evidence_access_events",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("check %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration did not create %s", table)
		}
	}

	for _, constraint := range []string{"operator_action_grants_action_check", "operator_permission_events_action_check"} {
		var definition string
		if err := pool.QueryRow(ctx, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname=$1 AND connamespace=current_schema()::regnamespace", constraint).Scan(&definition); err != nil {
			t.Fatalf("read %s: %v", constraint, err)
		}
		for _, action := range []string{"trust:credentials:review", "trust:evidence:manage", "academy:publish"} {
			if !strings.Contains(definition, action) {
				t.Fatalf("%s does not allow %s: %s", constraint, action, definition)
			}
		}
	}

	for _, trigger := range []string{
		"trust_credential_events_immutable",
		"trust_credential_evidence_access_events_immutable",
		"trust_credential_state_change_requires_event",
		"trust_credential_identity_immutable",
		"trust_credential_evidence_identity_immutable",
		"trust_credential_evidence_subject_scope",
		"trust_credential_review_subject_scope",
		"trust_credential_event_consent_scope",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE t.tgname=$1 AND n.nspname=current_schema() AND NOT t.tgisinternal)", trigger).Scan(&exists); err != nil {
			t.Fatalf("check trigger %s: %v", trigger, err)
		}
		if !exists {
			t.Fatalf("migration did not create trigger %s", trigger)
		}
	}
}

func TestSupportEscalationRequestMigrationAddsGrantAndImmutableReason(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	var columnExists bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='support_escalation_candidates'
			  AND column_name='request_reason'
		)
	`).Scan(&columnExists); err != nil {
		t.Fatal(err)
	}
	if !columnExists {
		t.Fatal("migration 094 did not add support_escalation_candidates.request_reason")
	}
	for _, constraint := range []string{"support_agent_action_grants_action_check", "support_agent_permission_events_action_check"} {
		var definition string
		if err := pool.QueryRow(ctx, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname=$1 AND connamespace=current_schema()::regnamespace", constraint).Scan(&definition); err != nil {
			t.Fatalf("read %s: %v", constraint, err)
		}
		if !strings.Contains(definition, "support:escalation:request") {
			t.Fatalf("%s omits the dedicated request action: %s", constraint, definition)
		}
	}
	var triggerExists bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid
			JOIN pg_namespace n ON n.oid=c.relnamespace
			WHERE t.tgname='support_escalation_candidates_request_reason_guard'
			  AND n.nspname=current_schema() AND NOT t.tgisinternal
		)
	`).Scan(&triggerExists); err != nil {
		t.Fatal(err)
	}
	if !triggerExists {
		t.Fatal("migration 094 did not install the immutable request-reason trigger")
	}
	var defaultGrants int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM support_agent_action_grants WHERE action='support:escalation:request' AND revoked_at IS NULL").Scan(&defaultGrants); err != nil {
		t.Fatal(err)
	}
	if defaultGrants != 0 {
		t.Fatalf("migration must not grant request authority by default: %d", defaultGrants)
	}
}

func TestRunRejectsModifiedAppliedMigration(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "001_checksum.sql")
	original := "CREATE TABLE checksum_probe (id integer PRIMARY KEY);"
	if err := os.WriteFile(file, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	files := []string{"001_checksum.sql"}
	if err := runWithPool(ctx, pool, files, dir); err != nil {
		t.Fatalf("initial migration run: %v", err)
	}

	modified := "CREATE TABLE checksum_probe (id bigint PRIMARY KEY);"
	if err := os.WriteFile(file, []byte(modified), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runWithPool(ctx, pool, files, dir)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("modified applied migration error = %v, want checksum mismatch", err)
	}

	var recorded string
	if err := pool.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE version=$1", files[0]).Scan(&recorded); err != nil {
		t.Fatalf("read recorded checksum: %v", err)
	}
	if recorded != migrationChecksum([]byte(original)) {
		t.Fatalf("recorded checksum = %s, want %s", recorded, migrationChecksum([]byte(original)))
	}
	var columnType string
	if err := pool.QueryRow(ctx, `
		SELECT data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'checksum_probe' AND column_name = 'id'
	`).Scan(&columnType); err != nil {
		t.Fatalf("read original migration schema: %v", err)
	}
	if columnType != "integer" {
		t.Fatalf("modified migration was unexpectedly executed: column type = %s, want integer", columnType)
	}
}


func TestSupportCopilotAuditMigrationCreatesAppendOnlyMetadataTable(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('support_copilot_suggestion_audits') IS NOT NULL").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("migration 095 did not create support_copilot_suggestion_audits")
	}

	for _, trigger := range []string{"support_copilot_audits_immutable", "support_copilot_audits_no_truncate"} {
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
			t.Fatalf("migration 095 did not install %s", trigger)
		}
	}

	for _, forbidden := range []string{"raw_prompt", "case_description", "response_draft", "raw_model_output", "customer_text"} {
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema=current_schema()
				  AND table_name='support_copilot_suggestion_audits'
				  AND column_name=$1
			)
		`, forbidden).Scan(&exists); err != nil {
			t.Fatalf("check forbidden audit column %s: %v", forbidden, err)
		}
		if exists {
			t.Fatalf("audit table must not persist raw content column %s", forbidden)
		}
	}
}


func TestOrderChatMigrationCreatesScopedAppendOnlyTables(t *testing.T) {
	pool, _ := migrationTestPool(t)
	ctx := migrationTestContext(t)
	if err := runWithPool(ctx, pool, migrationFiles, migrationDirectory(t)); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	for _, table := range []string{"order_chat_messages", "order_chat_audit_events"} {
		var exists bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatalf("check table %s: %v", table, err)
		}
		if !exists {
			t.Fatalf("migration 100 did not create %s", table)
		}
	}

	for _, trigger := range []string{
		"order_chat_messages_insert_guard",
		"order_chat_messages_immutable",
		"order_chat_messages_no_truncate",
		"order_chat_audit_insert_guard",
		"order_chat_audit_events_immutable",
		"order_chat_audit_events_no_truncate",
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
			t.Fatalf("migration 100 did not install %s", trigger)
		}
	}

	for _, forbidden := range []string{"body", "message_body", "raw_contact", "email", "phone", "content"} {
		var exists bool
		if err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema=current_schema()
				  AND table_name='order_chat_audit_events'
				  AND column_name=$1
			)
		`, forbidden).Scan(&exists); err != nil {
			t.Fatalf("check forbidden audit column %s: %v", forbidden, err)
		}
		if exists {
			t.Fatalf("order chat audit must not persist message/contact content column %s", forbidden)
		}
	}

	var uniqueIndex bool
	if err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_indexes
			WHERE schemaname=current_schema()
			  AND tablename='order_chat_messages'
			  AND indexdef ILIKE 'CREATE UNIQUE INDEX%'
			  AND indexdef ILIKE '%tenant_id, order_id, sender_identity_id, client_message_id%'
		)
	`).Scan(&uniqueIndex); err != nil {
		t.Fatalf("check message idempotency index: %v", err)
	}
	if !uniqueIndex {
		t.Fatal("order chat messages must have a tenant/order/sender/client-message idempotency index")
	}

	var retentionPolicyTable bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('order_chat_retention_policies') IS NOT NULL").Scan(&retentionPolicyTable); err != nil {
		t.Fatal(err)
	}
	if retentionPolicyTable {
		t.Fatal("migration must not invent or seed a retention policy")
	}

	_, err := pool.Exec(ctx, `
		INSERT INTO order_chat_messages (
			id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role,
			client_message_id, payload_sha256, body, retention_policy_version, created_at, expires_at
		) VALUES (
			repeat('a',32), 'tenant-a', 'order-a', 'state-1', repeat('b',32), 'customer',
			'client-message-1', repeat('c',64), 'hello', 'explicit-policy-v1', now(), now()+interval '1 day'
		)
	`)
	if err == nil || !strings.Contains(err.Error(), "write context") {
		t.Fatalf("unscoped message insert error = %v, want chat write-context rejection", err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO order_chat_audit_events (
			tenant_id, order_id, order_state_version, actor_identity_id, actor_role,
			action, outcome, reason_code
		) VALUES ('tenant-a','order-a','state-1',repeat('b',32),'customer','message_history_read','success','bounded_page')
	`)
	if err == nil || !strings.Contains(err.Error(), "audit context") {
		t.Fatalf("unscoped audit insert error = %v, want chat audit-context rejection", err)
	}
}
