package marketplace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func identityRetentionCleanupTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	adminPool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(adminPool.Close)
	schemaID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	schemaName := "identity_retention_test_" + schemaID
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := adminPool.Exec(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE"); err != nil {
			t.Errorf("drop isolated identity-retention test schema: %v", err)
		}
	})
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schemaName + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, name := range []string{
		"002_identity.sql",
		"003_sessions.sql",
		"071_identity_retention_cleanup.sql",
	} {
		sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := execMigrationScript(ctx, pool, sql); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	return &Store{DB: pool}, ctx
}

func identityRetentionCleanupTestPolicy(now time.Time) IdentityRetentionPolicy {
	return IdentityRetentionPolicy{
		PolicyID: "cleanup-integration-policy",
		Version: "v1",
		EffectiveAt: now.Add(-72 * time.Hour),
		ApprovedBy: "test-adopter",
		EvidenceRef: "test-policy-approval",
		Rules: []IdentityRetentionRule{
			{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 1},
			{RecordClass: IdentityRetentionAuthSession, RetentionSeconds: 1},
		},
	}
}

func TestIdentityRetentionCleanupClaimsAndDeletesWithExplicitPolicy(t *testing.T) {
	store, ctx := identityRetentionCleanupTestStore(t)
	now := time.Now().UTC()
	policy := identityRetentionCleanupTestPolicy(now)
	phone := fmt.Sprintf("+1998%011d", time.Now().UnixNano()%100_000_000_000)
	id, err := store.CreateOTPChallenge(ctx, phone, "112233", []byte("identity-retention-cleanup-pepper-material"), 5*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "UPDATE otp_challenges SET created_at=$2, expires_at=$3 WHERE id=$1", id, now.Add(-48*time.Hour), now.Add(-47*time.Hour)); err != nil {
		t.Fatal(err)
	}

	batch, err := store.ClaimIdentityRetentionCleanupBatch(ctx, policy, 10, time.Minute)
	if err != nil {
		t.Fatalf("claim cleanup batch: %v", err)
	}
	if batch.Inspected != 1 || batch.Claimed != 1 || len(batch.Claims) != 1 {
		t.Fatalf("unexpected claim batch: %+v", batch)
	}
	claim := batch.Claims[0]
	if claim.RecordClass != IdentityRetentionOTPChallenge || claim.RecordRef != id {
		t.Fatalf("unexpected internal claim target: %+v", claim)
	}

	outcome, err := store.ExecuteIdentityRetentionCleanupClaim(ctx, claim.ClaimToken, policy)
	if err != nil {
		t.Fatalf("execute cleanup claim: %v", err)
	}
	if outcome != "deleted" {
		t.Fatalf("cleanup outcome = %q, want deleted", outcome)
	}
	var remaining int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM otp_challenges WHERE id=$1", id).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("eligible OTP challenge remains after committed cleanup: %d", remaining)
	}
	digest := sha256.Sum256([]byte(IdentityRetentionOTPChallenge + "\x00" + id))
	var auditCount int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM identity_retention_cleanup_audit WHERE record_digest=$1 AND outcome='deleted'", fmt.Sprintf("%x", digest)).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("append-only deletion audit count = %d, want 1", auditCount)
	}
	if _, err := store.ExecuteIdentityRetentionCleanupClaim(ctx, claim.ClaimToken, policy); err != ErrIdentityRetentionCleanupClaimUnavailable {
		t.Fatalf("replayed claim error = %v, want unavailable", err)
	}
}

func TestIdentityRetentionCleanupPreservesRateLimitAndUnknownSessionDependencies(t *testing.T) {
	store, ctx := identityRetentionCleanupTestStore(t)
	now := time.Now().UTC()
	policy := identityRetentionCleanupTestPolicy(now)
	phone := fmt.Sprintf("+1997%011d", time.Now().UnixNano()%100_000_000_000)
	otpID, err := store.CreateOTPChallenge(ctx, phone, "223344", []byte("identity-retention-cleanup-pepper-material"), 5*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "UPDATE otp_challenges SET created_at=$2, invalidated_at=$3 WHERE id=$1", otpID, now.Add(-5*time.Minute), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	var identityID string
	if err := store.DB.QueryRow(ctx, "SELECT phone_identity_id FROM otp_challenges WHERE id=$1", otpID).Scan(&identityID); err != nil {
		t.Fatal(err)
	}
	sessionID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	familyID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	accessHash := sha256.Sum256([]byte("access:" + sessionID))
	refreshHash := sha256.Sum256([]byte("refresh:" + sessionID))
	if _, err := store.DB.Exec(ctx, `
		INSERT INTO auth_sessions(
			id, family_id, phone_identity_id, access_token_hash, refresh_token_hash,
			access_expires_at, refresh_expires_at, revoked_at
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
	`, sessionID, familyID, identityID, accessHash[:], refreshHash[:],
		now.Add(-48*time.Hour), now.Add(-47*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	batch, err := store.ClaimIdentityRetentionCleanupBatch(ctx, policy, 10, time.Minute)
	if err != nil {
		t.Fatalf("claim protected batch: %v", err)
	}
	if batch.Claimed != 0 || batch.Skipped != 2 {
		t.Fatalf("protected records must not be claimed: %+v", batch)
	}
	var otpCount, sessionCount int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM otp_challenges WHERE id=$1", otpID).Scan(&otpCount); err != nil {
		t.Fatal(err)
	}
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE family_id=$1", familyID).Scan(&sessionCount); err != nil {
		t.Fatal(err)
	}
	if otpCount != 1 || sessionCount != 1 {
		t.Fatalf("protected records were modified: otp=%d sessions=%d", otpCount, sessionCount)
	}
	recheck, err := store.ClaimIdentityRetentionCleanupBatch(ctx, policy, 10, time.Minute)
	if err != nil {
		t.Fatalf("recheck deferred records: %v", err)
	}
	if recheck.Inspected != 0 || recheck.Claimed != 0 || recheck.Skipped != 0 {
		t.Fatalf("deferred protected records must not consume the next batch: %+v", recheck)
	}
}


func TestIdentityRetentionCleanupAuditFailurePreventsDeletion(t *testing.T) {
	store, ctx := identityRetentionCleanupTestStore(t)
	now := time.Now().UTC()
	policy := identityRetentionCleanupTestPolicy(now)
	phone := fmt.Sprintf("+1996%011d", time.Now().UnixNano()%100_000_000_000)
	id, err := store.CreateOTPChallenge(ctx, phone, "334455", []byte("identity-retention-cleanup-pepper-material"), 5*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "UPDATE otp_challenges SET created_at=$2, expires_at=$3 WHERE id=$1", id, now.Add(-48*time.Hour), now.Add(-47*time.Hour)); err != nil {
		t.Fatal(err)
	}
	batch, err := store.ClaimIdentityRetentionCleanupBatch(ctx, policy, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Claims) != 1 {
		t.Fatalf("claims = %d, want 1", len(batch.Claims))
	}
	_, err = store.DB.Exec(ctx, `
		CREATE FUNCTION reject_identity_retention_cleanup_audit()
		RETURNS trigger LANGUAGE plpgsql AS $body$
		BEGIN
			RAISE EXCEPTION 'injected audit storage failure';
		END;
		$body$
	`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, `
		CREATE TRIGGER reject_identity_retention_cleanup_audit
		BEFORE INSERT ON identity_retention_cleanup_audit
		FOR EACH ROW EXECUTE FUNCTION reject_identity_retention_cleanup_audit()
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExecuteIdentityRetentionCleanupClaim(ctx, batch.Claims[0].ClaimToken, policy); err == nil {
		t.Fatal("cleanup succeeded while audit persistence was unavailable")
	}
	var remaining int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM otp_challenges WHERE id=$1", id).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 1 {
		t.Fatalf("OTP challenge was deleted without an audit record: remaining=%d", remaining)
	}
	if _, err := store.DB.Exec(ctx, "DROP TRIGGER reject_identity_retention_cleanup_audit ON identity_retention_cleanup_audit"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "DROP FUNCTION reject_identity_retention_cleanup_audit()"); err != nil {
		t.Fatal(err)
	}
	if err := store.FailIdentityRetentionCleanupClaim(ctx, batch.Claims[0].ClaimToken); err != nil {
		t.Fatalf("record retryable failure: %v", err)
	}
	var failures int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM identity_retention_cleanup_audit WHERE outcome='retryable_failure'").Scan(&failures); err != nil {
		t.Fatal(err)
	}
	if failures != 1 {
		t.Fatalf("retryable audit count = %d, want 1", failures)
	}
}


func TestIdentityRetentionCleanupDeletesUnreferencedTerminalSessionFamily(t *testing.T) {
	store, ctx := identityRetentionCleanupTestStore(t)
	now := time.Now().UTC()
	policy := identityRetentionCleanupTestPolicy(now)
	phone := fmt.Sprintf("+1995%011d", time.Now().UnixNano()%100_000_000_000)
	otpID, err := store.CreateOTPChallenge(ctx, phone, "445566", []byte("identity-retention-cleanup-pepper-material"), 5*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "UPDATE otp_challenges SET created_at=$2, invalidated_at=$3 WHERE id=$1", otpID, now.Add(-5*time.Minute), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	var identityID string
	if err := store.DB.QueryRow(ctx, "SELECT phone_identity_id FROM otp_challenges WHERE id=$1", otpID).Scan(&identityID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, "CREATE UNIQUE INDEX auth_sessions_id_identity_unique ON auth_sessions(id,phone_identity_id)"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, `
		CREATE TABLE professional_offline_commands (
			id text PRIMARY KEY,
			session_id text NOT NULL,
			identity_id text NOT NULL,
			FOREIGN KEY (session_id,identity_id)
				REFERENCES auth_sessions(id,phone_identity_id) ON DELETE RESTRICT
		)
	`); err != nil {
		t.Fatal(err)
	}
	sessionID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	familyID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	accessHash := sha256.Sum256([]byte("access:" + sessionID))
	refreshHash := sha256.Sum256([]byte("refresh:" + sessionID))
	if _, err := store.DB.Exec(ctx, `
		INSERT INTO auth_sessions(
			id, family_id, phone_identity_id, access_token_hash, refresh_token_hash,
			access_expires_at, refresh_expires_at, revoked_at
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
	`, sessionID, familyID, identityID, accessHash[:], refreshHash[:],
		now.Add(-48*time.Hour), now.Add(-47*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	batch, err := store.ClaimIdentityRetentionCleanupBatch(ctx, policy, 10, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Claimed != 1 || len(batch.Claims) != 1 || batch.Claims[0].RecordClass != IdentityRetentionAuthSession {
		t.Fatalf("unreferenced terminal session family was not claimed: %+v", batch)
	}
	outcome, err := store.ExecuteIdentityRetentionCleanupClaim(ctx, batch.Claims[0].ClaimToken, policy)
	if err != nil {
		t.Fatalf("execute terminal session family cleanup: %v", err)
	}
	if outcome != "deleted" {
		t.Fatalf("session family cleanup outcome = %q, want deleted", outcome)
	}
	var remaining int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE family_id=$1", familyID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("eligible terminal session family remains: %d", remaining)
	}
	var auditCount int
	if err := store.DB.QueryRow(ctx, "SELECT count(*) FROM identity_retention_cleanup_audit WHERE record_class=$1 AND outcome='deleted'", IdentityRetentionAuthSession).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("session deletion audit count = %d, want 1", auditCount)
	}
}
