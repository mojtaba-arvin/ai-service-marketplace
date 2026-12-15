package marketplace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIdentityRetentionPreviewIsBoundedReadOnlyAndPIISafe(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, name := range []string{"002_identity.sql", "003_sessions.sql", "025_auth_devices.sql"} {
		migration, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err := execMigrationScript(ctx, pool, migration); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}

	var databaseNow time.Time
	if err := pool.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
		t.Fatal(err)
	}
	store := &Store{DB: pool}
	pepper := []byte("identity-retention-preview-pepper-material-32-bytes")

	expiredPhone := fmt.Sprintf("+1998%011d", time.Now().UnixNano()%100_000_000_000)
	expiredID, err := store.CreateOTPChallenge(ctx, expiredPhone, "112233", pepper, 5*time.Minute, 3)
	if err != nil {
		t.Fatalf("create expired challenge: %v", err)
	}
	createdAt := databaseNow.Add(-500 * 24 * time.Hour)
	expiresAt := databaseNow.Add(-499 * 24 * time.Hour)
	if _, err := pool.Exec(ctx, "UPDATE otp_challenges SET created_at=$2, expires_at=$3 WHERE id=$1", expiredID, createdAt, expiresAt); err != nil {
		t.Fatal(err)
	}

	activePhone := fmt.Sprintf("+1997%011d", time.Now().UnixNano()%100_000_000_000)
	activeID, err := store.CreateOTPChallenge(ctx, activePhone, "223344", pepper, 5*time.Minute, 3)
	if err != nil {
		t.Fatalf("create active challenge: %v", err)
	}

	protectedPhone := fmt.Sprintf("+1996%011d", time.Now().UnixNano()%100_000_000_000)
	protectedID, err := store.CreateOTPChallenge(ctx, protectedPhone, "334455", pepper, 5*time.Minute, 3)
	if err != nil {
		t.Fatalf("create protected challenge: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE otp_challenges
		SET created_at=$2, invalidated_at=$3
		WHERE id=$1
	`, protectedID, databaseNow.Add(-10*time.Minute), databaseNow.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}

	var identityID string
	if err := pool.QueryRow(ctx, "SELECT phone_identity_id FROM otp_challenges WHERE id=$1", expiredID).Scan(&identityID); err != nil {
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
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_sessions(
			id, family_id, phone_identity_id, access_token_hash, refresh_token_hash,
			access_expires_at, refresh_expires_at, revoked_at
		)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
	`, sessionID, familyID, identityID, accessHash[:], refreshHash[:],
		databaseNow.Add(-500*24*time.Hour), databaseNow.Add(-499*24*time.Hour),
		databaseNow.Add(-500*24*time.Hour)); err != nil {
		t.Fatalf("insert terminal session family: %v", err)
	}

	activeSessionID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	activeFamilyID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	activeAccessHash := sha256.Sum256([]byte("access:" + activeSessionID))
	activeRefreshHash := sha256.Sum256([]byte("refresh:" + activeSessionID))
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_sessions(
			id, family_id, phone_identity_id, access_token_hash, refresh_token_hash,
			access_expires_at, refresh_expires_at
		)
		VALUES($1,$2,$3,$4,$5,$6,$7)
	`, activeSessionID, activeFamilyID, identityID, activeAccessHash[:], activeRefreshHash[:],
		databaseNow.Add(time.Hour), databaseNow.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert active session family: %v", err)
	}

	policy := IdentityRetentionPolicy{
		PolicyID: "preview-test-policy", Version: "v1",
		EffectiveAt: databaseNow.Add(-501 * 24 * time.Hour),
		ApprovedBy: "test-owner", EvidenceRef: "test-policy-evidence",
		Rules: []IdentityRetentionRule{
			{RecordClass: IdentityRetentionOTPChallenge, RetentionSeconds: 1},
			{RecordClass: IdentityRetentionAuthSession, RetentionSeconds: 1},
		},
	}
	preview, err := store.PreviewIdentityRetention(ctx, policy, 10000)
	if err != nil {
		t.Fatalf("preview identity retention: %v", err)
	}
	otp := preview.ByRecordClass[IdentityRetentionOTPChallenge]
	if otp.Eligible < 1 {
		t.Fatalf("old terminal OTP challenge should be preview-eligible: %#v", otp)
	}
	if otp.Skipped[IdentityRetentionReasonTerminalTimeMissing] < 1 {
		t.Fatalf("active OTP challenge must remain ineligible: %#v", otp)
	}
	if otp.Skipped[IdentityRetentionReasonProtectedReference] < 1 {
		t.Fatalf("recent OTP issuance must preserve rate-limit evidence: %#v", otp)
	}
	sessions := preview.ByRecordClass[IdentityRetentionAuthSession]
	if sessions.Inspected < 2 {
		t.Fatalf("terminal and active session families were not inspected: %#v", sessions)
	}
	if sessions.Skipped[IdentityRetentionReasonTerminalTimeFuture] < 1 {
		t.Fatalf("active session family must remain ineligible: %#v", sessions)
	}
	if sessions.Eligible == 0 && sessions.Skipped[IdentityRetentionReasonProtectedReference] == 0 {
		t.Fatalf("session family must be either eligible or fail-closed as protected: %#v", sessions)
	}

	bounded, err := store.PreviewIdentityRetention(ctx, policy, 1)
	if err != nil {
		t.Fatalf("bounded preview: %v", err)
	}
	if !bounded.Truncated[IdentityRetentionOTPChallenge] || bounded.ByRecordClass[IdentityRetentionOTPChallenge].Inspected != 1 {
		t.Fatalf("preview must honor and report its per-class bound: %#v", bounded)
	}

	rendered := fmt.Sprintf("%+v", preview)
	for _, secret := range []string{expiredPhone, activePhone, protectedPhone, expiredID, activeID, protectedID, sessionID, familyID, activeSessionID, activeFamilyID} {
		if strings.Contains(rendered, secret) {
			t.Fatalf("preview leaked a record or identity reference: %s", secret)
		}
	}
	var retainedOTP, retainedSession, retainedActiveSession int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM otp_challenges WHERE id IN ($1,$2,$3)", expiredID, activeID, protectedID).Scan(&retainedOTP); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE id=$1", sessionID).Scan(&retainedSession); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE id=$1", activeSessionID).Scan(&retainedActiveSession); err != nil {
		t.Fatal(err)
	}
	if retainedOTP != 3 || retainedSession != 1 || retainedActiveSession != 1 {
		t.Fatalf("read-only preview changed source rows: otp=%d sessions=%d active_sessions=%d", retainedOTP, retainedSession, retainedActiveSession)
	}

	if _, err := store.PreviewIdentityRetention(ctx, policy, 0); err == nil {
		t.Fatal("zero preview limit must be rejected")
	}
}
