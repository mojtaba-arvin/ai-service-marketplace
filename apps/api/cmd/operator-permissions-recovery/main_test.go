package main

import (
    "context"
    "crypto/ed25519"
    "crypto/rand"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "os"
    "strings"
    "sync"
    "path/filepath"
    "testing"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

type recoveryTestFixture struct {
    pool *pgxpool.Pool
    input recoveryInput
    cleanup func()
}

func newRecoveryTestFixture(t *testing.T) recoveryTestFixture {
    t.Helper()
    dsn := os.Getenv("TEST_DATABASE_URL")
    if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
    ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
    admin, err := pgxpool.New(ctx, dsn)
    if err != nil { cancel(); t.Fatal(err) }
    schema := fmt.Sprintf("permission_recovery_test_%d", time.Now().UnixNano())
    if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil { admin.Close(); cancel(); t.Fatal(err) }
    config, err := pgxpool.ParseConfig(dsn)
    if err != nil { t.Fatal(err) }
    config.ConnConfig.RuntimeParams["search_path"] = schema
    pool, err := pgxpool.NewWithConfig(ctx, config)
    if err != nil { t.Fatal(err) }

    for _, name := range []string{"001_walking_skeleton.sql", "002_identity.sql", "022_identity_memberships.sql", "031_operator_action_grants.sql", "052_identity_membership_lifecycle.sql", "053_operator_permission_recovery.sql"} {
        raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
        if readErr != nil { t.Fatal(readErr) }
        if _, err = pool.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); err != nil { t.Fatalf("apply %s: %v", name, err) }
    }
    tenantID, targetID, approverID := "recovery-test-tenant", "recovery-target", "recovery-approver"
    for i, id := range []string{targetID, approverID} {
        phone := fmt.Sprintf("+1996%011d", time.Now().UnixNano()%100_000_000_000+int64(i))
        if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", id, phone); err != nil { t.Fatal(err) }
    }
    if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES('recovery-membership',$1,$2,'operator')", targetID, tenantID); err != nil { t.Fatal(err) }
    if _, err = pool.Exec(ctx, "INSERT INTO operator_permission_bootstraps(tenant_id,bootstrap_identity_id,manifest_sha256,grants_count,created_by) VALUES($1,$2,$3,1,'system_bootstrap')", tenantID, targetID, strings.Repeat("a",64)); err != nil { t.Fatal(err) }

    publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
    if err != nil { t.Fatal(err) }
    now := time.Now().UTC().Truncate(time.Second)
    manifest := marketplace.OperatorPermissionRecoveryManifest{
        Version: 1, RecoveryID: "recovery-approval-001",
        Nonce: base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
        TenantID: tenantID, TargetOperatorIdentityID: targetID, Action: recoveryAction,
        ApproverIdentityID: approverID, IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(5*time.Minute),
        Reason: "independent deployment owner approval",
    }
    raw, err := json.Marshal(manifest)
    if err != nil { t.Fatal(err) }
    signature := base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, raw))
    input := recoveryInput{TenantID:tenantID, TargetID:targetID, Manifest:raw, Signature:signature, PublicKey:publicKey}
    cleanup := func() { pool.Close(); _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); admin.Close(); cancel() }
    return recoveryTestFixture{pool:pool,input:input,cleanup:cleanup}
}

func TestRecoveryPreviewCommitAndReplayProtection(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    ctx := context.Background()
    preview, err := recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC())
    if err != nil || !preview { t.Fatalf("expected read-only eligible preview, got preview=%v err=%v", preview, err) }
    var count int
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants").Scan(&count); err != nil || count != 0 { t.Fatalf("preview changed grants: count=%d err=%v", count, err) }
    f.input.Confirm = recoveryConfirmation(f.input.TenantID, f.input.TargetID)
    preview, err = recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC())
    if err != nil || preview { t.Fatalf("expected committed recovery, got preview=%v err=%v", preview, err) }
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants WHERE tenant_id=$1 AND action=$2 AND revoked_at IS NULL", f.input.TenantID, recoveryAction).Scan(&count); err != nil || count != 1 { t.Fatalf("expected exactly one active manager grant: count=%d err=%v", count, err) }
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_permission_recovery_events WHERE tenant_id=$1", f.input.TenantID).Scan(&count); err != nil || count != 1 { t.Fatalf("expected exactly one recovery event: count=%d err=%v", count, err) }
    if _, err = recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC()); err == nil { t.Fatal("replayed signed approval unexpectedly succeeded") }
}

func TestRecoveryAuditFailureRollsBackManagerGrant(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    ctx := context.Background()
    if _, err := f.pool.Exec(ctx, `CREATE FUNCTION reject_recovery_test_event() RETURNS trigger LANGUAGE plpgsql AS $recovery$ BEGIN RAISE EXCEPTION 'injected audit failure'; END $recoverypackage main

import (
    "context"
    "crypto/ed25519"
    "crypto/rand"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "os"
    "strings"
    "path/filepath"
    "testing"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

type recoveryTestFixture struct {
    pool *pgxpool.Pool
    input recoveryInput
    cleanup func()
}

func newRecoveryTestFixture(t *testing.T) recoveryTestFixture {
    t.Helper()
    dsn := os.Getenv("TEST_DATABASE_URL")
    if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
    ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
    admin, err := pgxpool.New(ctx, dsn)
    if err != nil { cancel(); t.Fatal(err) }
    schema := fmt.Sprintf("permission_recovery_test_%d", time.Now().UnixNano())
    if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil { admin.Close(); cancel(); t.Fatal(err) }
    config, err := pgxpool.ParseConfig(dsn)
    if err != nil { t.Fatal(err) }
    config.ConnConfig.RuntimeParams["search_path"] = schema
    pool, err := pgxpool.NewWithConfig(ctx, config)
    if err != nil { t.Fatal(err) }

    for _, name := range []string{"001_walking_skeleton.sql", "002_identity.sql", "022_identity_memberships.sql", "031_operator_action_grants.sql", "052_identity_membership_lifecycle.sql", "053_operator_permission_recovery.sql"} {
        raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
        if readErr != nil { t.Fatal(readErr) }
        if _, err = pool.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); err != nil { t.Fatalf("apply %s: %v", name, err) }
    }
    tenantID, targetID, approverID := "recovery-test-tenant", "recovery-target", "recovery-approver"
    for i, id := range []string{targetID, approverID} {
        phone := fmt.Sprintf("+1996%011d", time.Now().UnixNano()%100_000_000_000+int64(i))
        if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", id, phone); err != nil { t.Fatal(err) }
    }
    if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES('recovery-membership',$1,$2,'operator')", targetID, tenantID); err != nil { t.Fatal(err) }
    if _, err = pool.Exec(ctx, "INSERT INTO operator_permission_bootstraps(tenant_id,bootstrap_identity_id,manifest_sha256,grants_count,created_by) VALUES($1,$2,$3,1,'system_bootstrap')", tenantID, targetID, strings.Repeat("a",64)); err != nil { t.Fatal(err) }

    publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
    if err != nil { t.Fatal(err) }
    now := time.Now().UTC().Truncate(time.Second)
    manifest := marketplace.OperatorPermissionRecoveryManifest{
        Version: 1, RecoveryID: "recovery-approval-001",
        Nonce: base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
        TenantID: tenantID, TargetOperatorIdentityID: targetID, Action: recoveryAction,
        ApproverIdentityID: approverID, IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(5*time.Minute),
        Reason: "independent deployment owner approval",
    }
    raw, err := json.Marshal(manifest)
    if err != nil { t.Fatal(err) }
    signature := base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, raw))
    input := recoveryInput{TenantID:tenantID, TargetID:targetID, Manifest:raw, Signature:signature, PublicKey:publicKey}
    cleanup := func() { pool.Close(); _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); admin.Close(); cancel() }
    return recoveryTestFixture{pool:pool,input:input,cleanup:cleanup}
}

func TestRecoveryPreviewCommitAndReplayProtection(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    ctx := context.Background()
    preview, err := recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC())
    if err != nil || !preview { t.Fatalf("expected read-only eligible preview, got preview=%v err=%v", preview, err) }
    var count int
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants").Scan(&count); err != nil || count != 0 { t.Fatalf("preview changed grants: count=%d err=%v", count, err) }
    f.input.Confirm = recoveryConfirmation(f.input.TenantID, f.input.TargetID)
    preview, err = recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC())
    if err != nil || preview { t.Fatalf("expected committed recovery, got preview=%v err=%v", preview, err) }
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants WHERE tenant_id=$1 AND action=$2 AND revoked_at IS NULL", f.input.TenantID, recoveryAction).Scan(&count); err != nil || count != 1 { t.Fatalf("expected exactly one active manager grant: count=%d err=%v", count, err) }
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_permission_recovery_events WHERE tenant_id=$1", f.input.TenantID).Scan(&count); err != nil || count != 1 { t.Fatalf("expected exactly one recovery event: count=%d err=%v", count, err) }
    if _, err = recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC()); err == nil { t.Fatal("replayed signed approval unexpectedly succeeded") }
}

func TestRecoveryAuditFailureRollsBackManagerGrant(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    ctx := context.Background()
, pgx.QueryExecModeSimpleProtocol); err != nil { t.Fatal(err) }
    if _, err := f.pool.Exec(ctx, "CREATE TRIGGER reject_recovery_test_event BEFORE INSERT ON operator_permission_recovery_events FOR EACH ROW EXECUTE FUNCTION reject_recovery_test_event()"); err != nil { t.Fatal(err) }
    f.input.Confirm = recoveryConfirmation(f.input.TenantID, f.input.TargetID)
    if _, err := recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC()); err == nil { t.Fatal("recovery unexpectedly succeeded with failing audit") }
    var count int
    if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants WHERE tenant_id=$1 AND action=$2", f.input.TenantID, recoveryAction).Scan(&count); err != nil || count != 0 { t.Fatalf("grant escaped failed audit transaction: count=%d err=%v", count, err) }
}

func TestRecoveryEventRejectsMutationAndTruncate(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    ctx := context.Background()
    f.input.Confirm = recoveryConfirmation(f.input.TenantID, f.input.TargetID)
    if _, err := recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC()); err != nil { t.Fatal(err) }
    if _, err := f.pool.Exec(ctx, "UPDATE operator_permission_recovery_events SET reason='rewritten'"); err == nil { t.Fatal("recovery event UPDATE unexpectedly succeeded") }
    if _, err := f.pool.Exec(ctx, "DELETE FROM operator_permission_recovery_events"); err == nil { t.Fatal("recovery event DELETE unexpectedly succeeded") }
    if _, err := f.pool.Exec(ctx, "TRUNCATE operator_permission_recovery_events"); err == nil { t.Fatal("recovery event TRUNCATE unexpectedly succeeded") }
}


func TestRecoverySerializesConcurrentReplayAttempts(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    f.input.Confirm = recoveryConfirmation(f.input.TenantID, f.input.TargetID)
    ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second); defer cancel()
    const attempts = 2
    var wg sync.WaitGroup
    errs := make(chan error, attempts)
    for i := 0; i < attempts; i++ {
        wg.Add(1)
        go func() {
            defer wg.Done()
            _, err := recoverPermissionManager(ctx, f.pool, f.input, time.Now().UTC())
            errs <- err
        }()
    }
    wg.Wait()
    close(errs)
    successes := 0
    for err := range errs { if err == nil { successes++ } }
    if successes != 1 { t.Fatalf("exactly one concurrent recovery must commit, got %d successes", successes) }
    var grants, events int
    if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants WHERE tenant_id=$1 AND action=$2 AND revoked_at IS NULL", f.input.TenantID, recoveryAction).Scan(&grants); err != nil { t.Fatal(err) }
    if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_permission_recovery_events WHERE tenant_id=$1", f.input.TenantID).Scan(&events); err != nil { t.Fatal(err) }
    if grants != 1 || events != 1 { t.Fatalf("concurrent recovery duplicated grant/evidence: grants=%d events=%d", grants, events) }
}

func TestRecoveryRejectsCrossTenantTargetWithoutMembership(t *testing.T) {
    f := newRecoveryTestFixture(t); defer f.cleanup()
    ctx := context.Background()
    otherTenant := "another-recovery-tenant"
    if _, err := f.pool.Exec(ctx, "INSERT INTO operator_permission_bootstraps(tenant_id,bootstrap_identity_id,manifest_sha256,grants_count,created_by) VALUES($1,$2,$3,1,'system_bootstrap')", otherTenant, f.input.TargetID, strings.Repeat("b",64)); err != nil { t.Fatal(err) }
    publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
    if err != nil { t.Fatal(err) }
    now := time.Now().UTC().Truncate(time.Second)
    manifest := marketplace.OperatorPermissionRecoveryManifest{
        Version: 1, RecoveryID: "cross-tenant-recovery-approval",
        Nonce: base64.RawURLEncoding.EncodeToString([]byte("abcdef0123456789abcdef0123456789")),
        TenantID: otherTenant, TargetOperatorIdentityID: f.input.TargetID, Action: recoveryAction,
        ApproverIdentityID: "recovery-approver", IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(5*time.Minute),
        Reason: "independent deployment owner approval",
    }
    raw, err := json.Marshal(manifest)
    if err != nil { t.Fatal(err) }
    f.input.TenantID = otherTenant
    f.input.Manifest = raw
    f.input.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, raw))
    f.input.PublicKey = publicKey
    f.input.Confirm = recoveryConfirmation(otherTenant, f.input.TargetID)
    if _, err = recoverPermissionManager(ctx, f.pool, f.input, now); err == nil { t.Fatal("cross-tenant target without membership unexpectedly received a grant") }
    var grants int
    if err = f.pool.QueryRow(ctx, "SELECT count(*) FROM operator_action_grants WHERE tenant_id=$1 AND action=$2", otherTenant, recoveryAction).Scan(&grants); err != nil || grants != 0 { t.Fatalf("cross-tenant attempt created grant: count=%d err=%v", grants, err) }
}
