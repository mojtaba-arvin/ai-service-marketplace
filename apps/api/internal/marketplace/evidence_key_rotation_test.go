package marketplace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEvidenceKeyRotationWorkerPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil { t.Fatal(err) }
	defer admin.Close()
	schema := fmt.Sprintf("evidence_key_rotation_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil { t.Fatal(err) }
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil { t.Fatal(err) }
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil { t.Fatal(err) }
	defer db.Close()
	_, err = db.Exec(ctx, `CREATE TABLE incident_evidence(
		id text PRIMARY KEY,tenant_id text NOT NULL,report_id text NOT NULL,media_type text NOT NULL,
		deletion_state text NOT NULL)`)
	if err != nil { t.Fatal(err) }
	// The production orphan inventory spans both incident and professional
	// credential evidence; keep the isolated fixture schema representative.
	_, err = db.Exec(ctx, `CREATE TABLE trust_credential_evidence(
		id text PRIMARY KEY,tenant_id text NOT NULL,media_type text NOT NULL,
		deletion_state text NOT NULL,created_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil { t.Fatal(err) }
	_, err = db.Exec(ctx, `CREATE TABLE trust_credential_evidence_access_events(
		id text PRIMARY KEY,evidence_id text NOT NULL,credential_id text,tenant_id text NOT NULL,
		actor_kind text NOT NULL,actor_identity_id text,action text NOT NULL,outcome text NOT NULL,
		reason text NOT NULL,created_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil { t.Fatal(err) }
	_, err = db.Exec(ctx, `CREATE TABLE incident_evidence_access_events(
		id bigserial PRIMARY KEY,tenant_id text,report_id text,evidence_id text,actor_identity_id text,
		action text,outcome text,reason_category text,attempt integer NOT NULL DEFAULT 0,created_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil { t.Fatal(err) }
	_, err = db.Exec(ctx, `CREATE TABLE incident_evidence_orphans(fingerprint text PRIMARY KEY,status text NOT NULL)`)
	if err != nil { t.Fatal(err) }

	service := testEvidenceService(t)
	storage := &FilesystemEvidenceStorage{Root: filepath.Join(t.TempDir(), "rotation")}
	service.Storage = storage
	id := "1234567890abcdef1234567890abcdef"
	trustID := "abcdef1234567890abcdef1234567890"
	plaintext := []byte("key rotation preserves private evidence")
	trustPlaintext := []byte("key rotation preserves professional credential evidence")
	oldService := *service
	oldService.ActiveKeyID = "key-v1"
	ciphertext, err := oldService.encrypt(id, "application/pdf", plaintext)
	if err != nil { t.Fatal(err) }
	if err = storage.Put(ctx, id, ciphertext); err != nil { t.Fatal(err) }
	trustCiphertext, err := oldService.encrypt(trustID, "application/pdf", trustPlaintext)
	if err != nil { t.Fatal(err) }
	if err = storage.Put(ctx, trustID, trustCiphertext); err != nil { t.Fatal(err) }
	_, err = db.Exec(ctx, "INSERT INTO incident_evidence(id,tenant_id,report_id,media_type,deletion_state) VALUES($1,'tenant-a','report-a','application/pdf','active')", id)
	if err != nil { t.Fatal(err) }
	_, err = db.Exec(ctx, "INSERT INTO trust_credential_evidence(id,tenant_id,media_type,deletion_state) VALUES($1,'tenant-a','application/pdf','active')", trustID)
	if err != nil { t.Fatal(err) }

	_, err = db.Exec(ctx, "INSERT INTO incident_evidence_orphans(fingerprint,status) VALUES($1,'pending_review')", fmt.Sprintf("%064x", 1))
	if err != nil { t.Fatal(err) }
	worker := &EvidenceKeyRotationWorker{DB: db, Service: service, BatchSize: 1}
	if _, err = worker.RunAll(ctx); err == nil { t.Fatal("pending orphan inventory must block key rotation") }
	if _, err = db.Exec(ctx, "UPDATE incident_evidence_orphans SET status='linked'"); err != nil { t.Fatal(err) }

	changed, err := worker.RunAll(ctx)
	if err != nil { t.Fatal(err) }
	if changed != 2 { t.Fatalf("re-encrypted=%d, want incident and credential evidence (2)", changed) }
	stored, err := storage.Get(ctx, id, service.MaxBytes+256)
	if err != nil { t.Fatal(err) }
	keyID, err := evidenceEnvelopeKeyID(stored)
	if err != nil { t.Fatal(err) }
	if keyID != "key-v2" { t.Fatalf("stored key ID=%q, want key-v2", keyID) }
	newKeyOnly := *service
	newKeyOnly.Keys = map[string][]byte{"key-v2": service.Keys["key-v2"]}
	decrypted, err := newKeyOnly.decrypt(id, "application/pdf", stored)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(decrypted, plaintext) { t.Fatal("restored plaintext differs after key rotation") }
	trustStored, err := storage.Get(ctx, trustID, service.MaxBytes+256)
	if err != nil { t.Fatal(err) }
	trustKeyID, err := evidenceEnvelopeKeyID(trustStored)
	if err != nil { t.Fatal(err) }
	if trustKeyID != "key-v2" { t.Fatalf("trust evidence key ID=%q, want key-v2", trustKeyID) }
	trustDecrypted, err := newKeyOnly.decrypt(trustID, "application/pdf", trustStored)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(trustDecrypted, trustPlaintext) { t.Fatal("trust evidence plaintext differs after key rotation") }
	var started, completed int
	if err = db.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_access_events WHERE action='key_reencryption_started' AND outcome='success'").Scan(&started); err != nil { t.Fatal(err) }
	if err = db.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_access_events WHERE action='key_reencrypted' AND outcome='success'").Scan(&completed); err != nil { t.Fatal(err) }
	if started != 1 || completed != 1 { t.Fatalf("rotation audit started=%d completed=%d", started, completed) }
	if err = db.QueryRow(ctx, "SELECT count(*) FROM trust_credential_evidence_access_events WHERE action='key_reencryption_started' AND outcome='success'").Scan(&started); err != nil { t.Fatal(err) }
	if err = db.QueryRow(ctx, "SELECT count(*) FROM trust_credential_evidence_access_events WHERE action='key_reencrypted' AND outcome='success'").Scan(&completed); err != nil { t.Fatal(err) }
	if started != 1 || completed != 1 { t.Fatalf("trust rotation audit started=%d completed=%d", started, completed) }
	changed, err = worker.RunAll(ctx)
	if err != nil { t.Fatal(err) }
	if changed != 0 { t.Fatalf("idempotent re-run changed=%d, want 0", changed) }
}
