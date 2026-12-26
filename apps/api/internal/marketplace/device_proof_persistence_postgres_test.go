package marketplace

import (
	"context"
	"crypto/sha256"
	"errors"
	"encoding/hex"
	"fmt"
	"strings"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)


type deterministicOfflineDeviceProofVerifier struct {
	now time.Time
}

func (v deterministicOfflineDeviceProofVerifier) Verify(_ context.Context, challenge DeviceProofChallenge, assertion []byte) (DeviceProofVerification, error) {
	if string(assertion) != "offline-proof-v1" {
		return DeviceProofVerification{}, ErrDeviceProofRejected
	}
	digest := sha256.Sum256(assertion)
	return DeviceProofVerification{
		Purpose: challenge.Purpose,
		Verified: true,
		IdentityID: challenge.IdentityID,
		SessionID: challenge.SessionID,
		DeviceID: challenge.DeviceID,
		Action: challenge.Action,
		Nonce: challenge.Nonce,
		PolicyVersion: challenge.PolicyVersion,
		ProviderID: challenge.ProviderID,
		ProofType: challenge.ProofType,
		VerifiedAt: v.now,
		ExpiresAt: v.now.Add(30*time.Second),
		EvidenceRef: "offline-verifier:" + hex.EncodeToString(digest[:]),
	}, nil
}

func deviceProofPostgresFixture(t *testing.T) (*pgxpool.Pool, context.Context, string, string, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil { t.Fatal(err) }
	schema := fmt.Sprintf("device_proof_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close(); t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil { t.Fatal(err) }
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	for _, name := range []string{"002_identity.sql", "003_sessions.sql", "025_auth_devices.sql", "083_identity_privacy_device_trust.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil { t.Fatal(readErr) }
		if _, err = execMigrationScript(ctx, pool, raw); err != nil { t.Fatalf("apply %s: %v", name, err) }
	}
	identityID, err := newID()
	if err != nil { t.Fatal(err) }
	sessionID, err := newID()
	if err != nil { t.Fatal(err) }
	deviceID, err := newID()
	if err != nil { t.Fatal(err) }
	phone := fmt.Sprintf("+1993%011d", time.Now().UnixNano()%100000000000)
	if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)", identityID, phone); err != nil { t.Fatal(err) }
	accessHash := sha256.Sum256([]byte("access:" + sessionID))
	refreshHash := sha256.Sum256([]byte("refresh:" + sessionID))
 	if _, err = pool.Exec(ctx, "INSERT INTO auth_devices(id,identity_id,label) VALUES($1,$2,'test device')", deviceID, identityID); err != nil { t.Fatal(err) }
	if _, err = pool.Exec(ctx, `
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at,device_id)
		VALUES($1,$2,$3,$4,$5,now()+interval '15 minutes',now()+interval '1 day',$6)
	`, sessionID, "family-"+sessionID, identityID, accessHash[:], refreshHash[:], deviceID); err != nil { t.Fatal(err) }
	return pool, ctx, identityID, sessionID, deviceID
}

func deviceProofFixture(identityID, sessionID, deviceID, nonce string, now time.Time) (DeviceProofChallenge, DeviceProofVerification) {
	challenge := DeviceProofChallenge{
		Purpose: DeviceProofPurposeTrust, IdentityID: identityID, SessionID: sessionID, DeviceID: deviceID,
		Action: "device.trust", Nonce: nonce, PolicyVersion: "policy-v1",
		ProviderID: "configured-verifier", ProofType: "adopter-proof-v1", ExpiresAt: now.Add(time.Minute),
	}
	verified := DeviceProofVerification{
		Purpose: challenge.Purpose, Verified: true, IdentityID: identityID, SessionID: sessionID,
		DeviceID: deviceID, Action: challenge.Action, Nonce: nonce, PolicyVersion: challenge.PolicyVersion,
		ProviderID: challenge.ProviderID, ProofType: challenge.ProofType, VerifiedAt: now,
		ExpiresAt: now.Add(30*time.Second), EvidenceRef: "opaque-evidence-reference",
	}
	return challenge, verified
}

func TestConsumeDeviceProofTxPersistsOneUseTrustAndRevocation(t *testing.T) {
	pool, ctx, identityID, sessionID, deviceID := deviceProofPostgresFixture(t)
	store := &Store{DB: pool}
	now := time.Now().UTC()
	challenge, verified := deviceProofFixture(identityID, sessionID, deviceID, "nonce-success", now)

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { t.Fatal(err) }
	if err = store.ConsumeDeviceProofTx(ctx, tx, challenge, verified); err != nil { t.Fatalf("consume proof: %v", err) }
	if err = tx.Commit(ctx); err != nil { t.Fatal(err) }

	var uses, trusted int
	nonceHash := sha256.Sum256([]byte(challenge.Nonce))
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM auth_device_proof_uses WHERE nonce_sha256=$1", nonceHash[:]).Scan(&uses); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM auth_device_trust WHERE device_id=$1 AND revoked_at IS NULL", deviceID).Scan(&trusted); err != nil { t.Fatal(err) }
	if uses != 1 || trusted != 1 { t.Fatalf("proof persistence mismatch: uses=%d trusted=%d", uses, trusted) }
	if err = store.ConsumeDeviceProof(ctx, challenge, verified); err != ErrDeviceProofReplay { t.Fatalf("replayed nonce should fail, got %v", err) }

	if _, err = pool.Exec(ctx, "UPDATE auth_devices SET revoked_at=now() WHERE id=$1", deviceID); err != nil { t.Fatal(err) }
	var revoked bool
	if err = pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM auth_device_trust WHERE device_id=$1", deviceID).Scan(&revoked); err != nil { t.Fatal(err) }
	if !revoked { t.Fatal("device revocation did not invalidate trusted-device state") }

	otherChallenge, otherVerified := deviceProofFixture(identityID, sessionID, deviceID, "nonce-after-revoke", time.Now().UTC())
	if err = store.ConsumeDeviceProof(ctx, otherChallenge, otherVerified); err != ErrDeviceProofContext { t.Fatalf("revoked device must reject proof: %v", err) }
}

func TestConsumeDeviceProofTxRollsBackNonceWithOwningMutation(t *testing.T) {
	pool, ctx, identityID, sessionID, deviceID := deviceProofPostgresFixture(t)
	store := &Store{DB: pool}
	challenge, verified := deviceProofFixture(identityID, sessionID, deviceID, "nonce-rollback", time.Now().UTC())
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { t.Fatal(err) }
	if err = store.ConsumeDeviceProofTx(ctx, tx, challenge, verified); err != nil { t.Fatal(err) }
	if err = tx.Rollback(ctx); err != nil { t.Fatal(err) }
	if err = store.ConsumeDeviceProof(ctx, challenge, verified); err != nil {
		t.Fatalf("rolled-back proof nonce should be reusable with the protected mutation retry: %v", err)
	}
}

func TestVerifyBoundDeviceProofUsesDeterministicOfflineVerifier(t *testing.T) {
	pool, ctx, identityID, sessionID, deviceID := deviceProofPostgresFixture(t)
	store := &Store{DB:pool}
	now := time.Now().UTC()
	challenge, _ := deviceProofFixture(identityID,sessionID,deviceID,"nonce-offline-verifier",now)
	challenge.ProviderID="offline-test-verifier"
	challenge.ProofType="offline-proof-v1"
	policy:=DeviceProofPolicy{
		Version:challenge.PolicyVersion,
		Actions:map[string]DeviceProofRequirement{
			challenge.Action:{Purpose:challenge.Purpose,ProviderID:challenge.ProviderID,ProofType:challenge.ProofType,MaxAge:time.Minute},
		},
	}
	verifier:=deterministicOfflineDeviceProofVerifier{now:now}
	verified,err:=VerifyBoundDeviceProof(ctx,policy,challenge,[]byte("offline-proof-v1"),verifier,store,now)
	if err!=nil || !verified.Verified || !strings.HasPrefix(verified.EvidenceRef,"offline-verifier:") {
		t.Fatalf("offline verifier did not produce bound proof: verified=%+v err=%v",verified,err)
	}
	if _,err=VerifyBoundDeviceProof(ctx,policy,challenge,[]byte("offline-proof-v1"),verifier,store,now); !errors.Is(err,ErrDeviceProofReplay) {
		t.Fatalf("one-use proof replay should be rejected, got %v",err)
	}
	if _,err=VerifyBoundDeviceProof(ctx,policy,challenge,[]byte("offline-proof-v1"),nil,store,now); err!=ErrDeviceProofRejected {
		t.Fatalf("missing production verifier must fail closed, got %v",err)
	}
}
