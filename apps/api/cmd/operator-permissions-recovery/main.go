package main

import (
    "context"
    "crypto/ed25519"
    "crypto/rand"
    "encoding/base64"
    "encoding/hex"
    "errors"
    "fmt"
    "log"
    "os"
    "strings"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

const recoveryAction = "operator:permissions:manage"

func newRecoveryID() (string, error) {
    var raw [16]byte
    if _, err := rand.Read(raw[:]); err != nil { return "", err }
    return hex.EncodeToString(raw[:]), nil
}

type recoveryInput struct {
    TenantID string
    TargetID string
    Manifest []byte
    Signature string
    PublicKey ed25519.PublicKey
    Confirm string
}

func recoveryConfirmation(tenantID, targetID string) string {
    return tenantID + "/" + targetID + "/" + recoveryAction
}

func recoverPermissionManager(ctx context.Context, pool *pgxpool.Pool, input recoveryInput, now time.Time) (bool, error) {
    tenantID, targetID := strings.TrimSpace(input.TenantID), strings.TrimSpace(input.TargetID)
    if tenantID == "" || targetID == "" || len(tenantID) > 120 || len(targetID) > 200 {
        return false, errors.New("RECOVERY_TENANT_ID and RECOVERY_TARGET_OPERATOR_ID are required and bounded")
    }
    expected := marketplace.OperatorPermissionRecoveryExpectation{
        TenantID: tenantID, TargetOperatorIdentityID: targetID, Action: recoveryAction,
    }
    verified, err := marketplace.VerifyOperatorPermissionRecoveryManifest(input.Manifest, input.Signature, input.PublicKey, expected, now)
    if err != nil { return false, err }

    preview := input.Confirm == ""
    if !preview && input.Confirm != recoveryConfirmation(tenantID, targetID) {
        return false, errors.New("RECOVERY_CONFIRM must exactly match tenant/target/action")
    }
    if preview {
        var bootstrapExists, targetEligible, managerExists bool
        if err = pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM operator_permission_bootstraps WHERE tenant_id=$1)", tenantID).Scan(&bootstrapExists); err != nil { return false, err }
        if err = pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM identity_memberships WHERE tenant_id=$1 AND identity_id=$2 AND role='operator' AND status='active')", tenantID, targetID).Scan(&targetEligible); err != nil { return false, err }
        if err = pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM operator_action_grants WHERE tenant_id=$1 AND action=$2 AND revoked_at IS NULL)", tenantID, recoveryAction).Scan(&managerExists); err != nil { return false, err }
        if !bootstrapExists || !targetEligible || managerExists {
            return false, errors.New("recovery preview denied: tenant bootstrap, active target operator, and absence of an active manager are required")
        }
        var replay bool
        if err = pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM operator_permission_recovery_events WHERE recovery_id=$1 OR nonce_sha256=$2)", verified.Manifest.RecoveryID, verified.NonceSHA256).Scan(&replay); err != nil { return false, err }
        if replay { return false, errors.New("recovery approval has already been used") }
        return true, nil
    }

    tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
    if err != nil { return false, fmt.Errorf("begin recovery transaction: %w", err) }
    defer tx.Rollback(ctx)
    if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "operator-permissions-bootstrap:"+tenantID); err != nil {
        return false, fmt.Errorf("lock tenant recovery: %w", err)
    }
    var bootstrapExists bool
    if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM operator_permission_bootstraps WHERE tenant_id=$1)", tenantID).Scan(&bootstrapExists); err != nil { return false, err }
    if !bootstrapExists { return false, errors.New("tenant has no existing one-time bootstrap marker") }
    var targetMembershipID string
    err = tx.QueryRow(ctx, "SELECT id FROM identity_memberships WHERE tenant_id=$1 AND identity_id=$2 AND role='operator' AND status='active' FOR SHARE", tenantID, targetID).Scan(&targetMembershipID)
    if errors.Is(err, pgx.ErrNoRows) { return false, errors.New("target must have an active operator membership in the exact tenant") }
    if err != nil { return false, err }
    var activeManagerGrantID string
    err = tx.QueryRow(ctx, "SELECT id FROM operator_action_grants WHERE tenant_id=$1 AND action=$2 AND revoked_at IS NULL FOR SHARE", tenantID, recoveryAction).Scan(&activeManagerGrantID)
    if err == nil { return false, errors.New("tenant already has an active permission manager") }
    if !errors.Is(err, pgx.ErrNoRows) { return false, err }

    recoveryID, err := newRecoveryID()
    if err != nil { return false, err }
    grantID, err := newRecoveryID()
    if err != nil { return false, err }
    _, err = tx.Exec(ctx, `
        INSERT INTO operator_permission_recovery_events
            (id,recovery_id,nonce_sha256,tenant_id,target_identity_id,approver_identity_id,action,reason,public_key_fingerprint,manifest_sha256)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
    `, recoveryID, verified.Manifest.RecoveryID, verified.NonceSHA256, tenantID, targetID,
        verified.Manifest.ApproverIdentityID, recoveryAction, verified.Manifest.Reason,
        verified.PublicKeyFingerprint, verified.ManifestSHA256)
    if err != nil { return false, fmt.Errorf("persist one-time recovery evidence: %w", err) }
    _, err = tx.Exec(ctx, `
        INSERT INTO operator_action_grants
            (id,identity_id,tenant_id,action,granted_by_kind,granted_by_identity_id,grant_reason)
        VALUES($1,$2,$3,$4,'deployment_recovery',NULL,$5)
    `, grantID, targetID, tenantID, recoveryAction, verified.Manifest.Reason)
    if err != nil { return false, fmt.Errorf("create permission manager grant: %w", err) }
    if err = tx.Commit(ctx); err != nil { return false, fmt.Errorf("commit permission recovery: %w", err) }
    return false, nil
}

func run(ctx context.Context, lookup func(string) string) error {
    dsn := lookup("DATABASE_URL")
    tenantID := lookup("RECOVERY_TENANT_ID")
    targetID := lookup("RECOVERY_TARGET_OPERATOR_ID")
    manifestPath := lookup("RECOVERY_MANIFEST_PATH")
    signature := lookup("RECOVERY_SIGNATURE")
    publicKeyRaw := lookup("OPERATOR_PERMISSION_RECOVERY_PUBLIC_KEY")
    if dsn == "" || tenantID == "" || targetID == "" || manifestPath == "" || signature == "" || publicKeyRaw == "" {
        return errors.New("DATABASE_URL, RECOVERY_TENANT_ID, RECOVERY_TARGET_OPERATOR_ID, RECOVERY_MANIFEST_PATH, RECOVERY_SIGNATURE and OPERATOR_PERMISSION_RECOVERY_PUBLIC_KEY are required")
    }
    publicKeyBytes, err := base64.RawURLEncoding.DecodeString(publicKeyRaw)
    if err != nil || len(publicKeyBytes) != ed25519.PublicKeySize { return errors.New("OPERATOR_PERMISSION_RECOVERY_PUBLIC_KEY must be a 32-byte unpadded base64url Ed25519 public key") }
    manifest, err := os.ReadFile(manifestPath)
    if err != nil { return fmt.Errorf("read recovery manifest: %w", err) }
    pool, err := pgxpool.New(ctx, dsn)
    if err != nil { return fmt.Errorf("configure database pool: %w", err) }
    defer pool.Close()
    if err = pool.Ping(ctx); err != nil { return fmt.Errorf("connect to database: %w", err) }
    preview, err := recoverPermissionManager(ctx, pool, recoveryInput{
        TenantID: tenantID, TargetID: targetID, Manifest: manifest, Signature: signature,
        PublicKey: ed25519.PublicKey(publicKeyBytes), Confirm: lookup("RECOVERY_CONFIRM"),
    }, time.Now().UTC())
    if err != nil { return err }
    if preview { log.Printf("recovery preview passed for tenant=%q target=%q action=%q; no changes made", tenantID, targetID, recoveryAction); return nil }
    log.Printf("permission manager recovery committed for tenant=%q target=%q action=%q", tenantID, targetID, recoveryAction)
    return nil
}

func main() {
    ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
    defer cancel()
    if err := run(ctx, os.Getenv); err != nil { log.Fatal(err) }
}
