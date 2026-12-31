package marketplace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type evidenceRestoreKeyRing struct {
	ActiveKeyID string
	Keys        map[string]string
}

// TestEvidenceRestoreRehearsalPostgres exercises the coordinated recovery
// boundary with disposable PostgreSQL schemas, a copied encrypted volume and
// a copied key ring. It is not evidence of an adopter's off-host backup policy.
func TestEvidenceRestoreRehearsalPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano()
	sourceSchema := fmt.Sprintf("evidence_restore_source_%d", stamp)
	backupSchema := fmt.Sprintf("evidence_restore_backup_%d", stamp)
	restoreSchema := fmt.Sprintf("evidence_restore_target_%d", stamp)

	sourceDB := openEvidenceRestoreSchema(t, ctx, admin, dsn, sourceSchema)
	backupDB := openEvidenceRestoreSchema(t, ctx, admin, dsn, backupSchema)
	restoreDB := openEvidenceRestoreSchema(t, ctx, admin, dsn, restoreSchema)
	defer func() {
		sourceDB.Close()
		backupDB.Close()
		restoreDB.Close()
		for _, schema := range []string{sourceSchema, backupSchema, restoreSchema} {
			_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		}
		admin.Close()
	}()

	sourceService := testEvidenceService(t)
	sourceStorage := &FilesystemEvidenceStorage{Root: filepath.Join(t.TempDir(), "source-volume")}
	sourceService.Storage = sourceStorage
	sourceService.ActiveKeyID = "key-v1"
	if err = sourceStorage.ensurePrivateRoot(); err != nil {
		t.Fatal(err)
	}

	incidentID := "11111111111111111111111111111111"
	credentialID := "22222222222222222222222222222222"
	tombstoneID := "33333333333333333333333333333333"
	incidentPlaintext := []byte("synthetic incident evidence for restore rehearsal")
	credentialPlaintext := []byte("synthetic credential evidence for restore rehearsal")
	now := time.Now().UTC()
	expiry := now.Add(30 * 24 * time.Hour).Truncate(time.Microsecond)

	incidentCiphertext, err := sourceService.encrypt(incidentID, "application/pdf", incidentPlaintext)
	if err != nil {
		t.Fatal(err)
	}
	if err = sourceStorage.Put(ctx, incidentID, incidentCiphertext); err != nil {
		t.Fatal(err)
	}
	credentialCiphertext, err := sourceService.encrypt(credentialID, "application/pdf", credentialPlaintext)
	if err != nil {
		t.Fatal(err)
	}
	if err = sourceStorage.Put(ctx, credentialID, credentialCiphertext); err != nil {
		t.Fatal(err)
	}

	_, err = sourceDB.Exec(ctx, `
		INSERT INTO incident_evidence
			(id,tenant_id,report_id,media_type,retention_expires_at,legal_hold,deletion_state)
		VALUES($1,'tenant-a','report-a','application/pdf',$2,true,'active')
	`, incidentID, expiry)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.Exec(ctx, `
		INSERT INTO incident_evidence
			(id,tenant_id,report_id,media_type,retention_expires_at,legal_hold,deletion_state,deleted_at)
		VALUES($1,'tenant-a','report-a','application/pdf',NULL,false,'deleted',$2)
	`, tombstoneID, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.Exec(ctx, `
		INSERT INTO trust_credential_evidence
			(id,tenant_id,media_type,retention_expires_at,legal_hold,deletion_state)
		VALUES($1,'tenant-a','application/pdf',NULL,false,'active')
	`, credentialID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.Exec(ctx, `
		INSERT INTO incident_evidence_access_events
			(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
		VALUES('tenant-a','report-a',$1,'reporter-a','upload','success','clean_upload',1)
	`, incidentID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sourceDB.Exec(ctx, `
		INSERT INTO trust_credential_evidence_access_events
			(id,evidence_id,credential_id,tenant_id,actor_kind,actor_identity_id,action,outcome,reason)
		VALUES('source-trust-audit',$1,'credential-a','tenant-a','operator','reviewer-a','evidence_list','success','authorized_review')
	`, credentialID)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a database backup and restore by copying the evidence metadata
	// and append-only audit tables through a separate backup schema.
	if err = copyEvidenceRestoreTables(ctx, admin, sourceSchema, backupSchema); err != nil {
		t.Fatal(err)
	}
	if err = copyEvidenceRestoreTables(ctx, admin, backupSchema, restoreSchema); err != nil {
		t.Fatal(err)
	}

	backupRoot := filepath.Join(t.TempDir(), "evidence-backup")
	backupStorage := &FilesystemEvidenceStorage{Root: filepath.Join(backupRoot, "volume")}
	restoredStorage := &FilesystemEvidenceStorage{Root: filepath.Join(t.TempDir(), "restored-volume")}
	if err = backupStorage.ensurePrivateRoot(); err != nil {
		t.Fatal(err)
	}
	if err = restoredStorage.ensurePrivateRoot(); err != nil {
		t.Fatal(err)
	}
	if err = copyEvidenceRestoreObjects(ctx, sourceStorage, backupStorage, incidentID, credentialID); err != nil {
		t.Fatal(err)
	}
	if err = copyEvidenceRestoreObjects(ctx, backupStorage, restoredStorage, incidentID, credentialID); err != nil {
		t.Fatal(err)
	}

	// The key-ring snapshot is written only to a private disposable directory.
	// It contains test keys, never production key material.
	keyRingBackup := evidenceRestoreKeyRing{
		ActiveKeyID: sourceService.ActiveKeyID,
		Keys:        make(map[string]string, len(sourceService.Keys)),
	}
	for id, key := range sourceService.Keys {
		keyRingBackup.Keys[id] = hex.EncodeToString(key)
	}
	keyRingBytes, err := json.Marshal(keyRingBackup)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(backupRoot, 0700); err != nil {
		t.Fatal(err)
	}
	keyRingPath := filepath.Join(backupRoot, "keyring.json")
	if err = os.WriteFile(keyRingPath, keyRingBytes, 0600); err != nil {
		t.Fatal(err)
	}
	keyInfo, err := os.Stat(keyRingPath)
	if err != nil {
		t.Fatal(err)
	}
	if keyInfo.Mode().Perm() != 0600 {
		t.Fatalf("key-ring backup permissions=%o, want 600", keyInfo.Mode().Perm())
	}
	restoredKeyBytes, err := os.ReadFile(keyRingPath)
	if err != nil {
		t.Fatal(err)
	}
	var restoredSnapshot evidenceRestoreKeyRing
	if err = json.Unmarshal(restoredKeyBytes, &restoredSnapshot); err != nil {
		t.Fatal(err)
	}
	restoredKeys := make(map[string][]byte, len(restoredSnapshot.Keys))
	for id, encoded := range restoredSnapshot.Keys {
		key, decodeErr := hex.DecodeString(encoded)
		if decodeErr != nil || len(key) != 32 {
			t.Fatalf("restored key %q is invalid", id)
		}
		restoredKeys[id] = key
	}

	restoredService := *sourceService
	restoredService.Storage = restoredStorage
	restoredService.Keys = restoredKeys
	restoredService.ActiveKeyID = restoredSnapshot.ActiveKeyID
	for _, item := range []struct {
		id        string
		plaintext []byte
	}{
		{incidentID, incidentPlaintext},
		{credentialID, credentialPlaintext},
	} {
		ciphertext, getErr := restoredStorage.Get(ctx, item.id, restoredService.MaxBytes+256)
		if getErr != nil {
			t.Fatal(getErr)
		}
		if bytes.Contains(ciphertext, item.plaintext) {
			t.Fatal("restored evidence volume contains plaintext")
		}
		plaintext, decryptErr := restoredService.decrypt(item.id, "application/pdf", ciphertext)
		if decryptErr != nil {
			t.Fatal(decryptErr)
		}
		if !bytes.Equal(plaintext, item.plaintext) {
			t.Fatalf("restored evidence %s differs from source", item.id)
		}
	}

	// Restoring the volume without its historical key ring must fail closed.
	withoutHistoricalKey := restoredService
	withoutHistoricalKey.Keys = map[string][]byte{"key-v2": restoredKeys["key-v2"]}
	if _, err = withoutHistoricalKey.decrypt(incidentID, "application/pdf", incidentCiphertext); err == nil {
		t.Fatal("restore without the historical key ring must fail closed")
	}

	// Verify metadata, retention/legal-hold state, permanent tombstones and
	// pre-backup audit rows survived the database restore.
	var tenantID, reportID string
	var restoredExpiry time.Time
	var legalHold bool
	if err = restoreDB.QueryRow(ctx, `
		SELECT tenant_id,report_id,retention_expires_at,legal_hold
		FROM incident_evidence WHERE id=$1
	`, incidentID).Scan(&tenantID, &reportID, &restoredExpiry, &legalHold); err != nil {
		t.Fatal(err)
	}
	if tenantID != "tenant-a" || reportID != "report-a" || !restoredExpiry.Equal(expiry) || !legalHold {
		t.Fatalf("restored incident metadata mismatch: tenant=%q report=%q expiry=%s legal_hold=%v", tenantID, reportID, restoredExpiry, legalHold)
	}
	var expiryIsNull bool
	if err = restoreDB.QueryRow(ctx, "SELECT retention_expires_at IS NULL FROM trust_credential_evidence WHERE id=$1", credentialID).Scan(&expiryIsNull); err != nil {
		t.Fatal(err)
	}
	if !expiryIsNull {
		t.Fatal("restore must preserve unconfigured credential-evidence expiry as NULL")
	}
	var tombstoneState string
	var deletedAt *time.Time
	if err = restoreDB.QueryRow(ctx, "SELECT deletion_state,deleted_at FROM incident_evidence WHERE id=$1", tombstoneID).Scan(&tombstoneState, &deletedAt); err != nil {
		t.Fatal(err)
	}
	if tombstoneState != "deleted" || deletedAt == nil {
		t.Fatalf("restored tombstone state=%q deleted_at=%v", tombstoneState, deletedAt)
	}
	var originalAudit int
	if err = restoreDB.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_access_events WHERE action='upload' AND evidence_id=$1", incidentID).Scan(&originalAudit); err != nil {
		t.Fatal(err)
	}
	if originalAudit != 1 {
		t.Fatalf("restored incident audit rows=%d, want 1", originalAudit)
	}
	if err = restoreDB.QueryRow(ctx, "SELECT count(*) FROM trust_credential_evidence_access_events WHERE id='source-trust-audit' AND evidence_id=$1", credentialID).Scan(&originalAudit); err != nil {
		t.Fatal(err)
	}
	if originalAudit != 1 {
		t.Fatalf("restored trust audit rows=%d, want 1", originalAudit)
	}

	// Rotate only after the restored metadata, encrypted volume and key ring
	// agree. Historical keys remain available until every object is verified.
	restoredService.ActiveKeyID = "key-v2"
	worker := &EvidenceKeyRotationWorker{DB: restoreDB, Service: &restoredService, BatchSize: 10}
	changed, err := worker.RunAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if changed != 2 {
		t.Fatalf("restored key rotation changed=%d, want 2 objects", changed)
	}
	newKeyOnly := restoredService
	newKeyOnly.Keys = map[string][]byte{"key-v2": restoredKeys["key-v2"]}
	for _, item := range []struct {
		id        string
		plaintext []byte
	}{
		{incidentID, incidentPlaintext},
		{credentialID, credentialPlaintext},
	} {
		keyID, keyErr := restoredService.StoredKeyID(ctx, item.id)
		if keyErr != nil {
			t.Fatal(keyErr)
		}
		if keyID != "key-v2" {
			t.Fatalf("restored object %s key ID=%q, want key-v2", item.id, keyID)
		}
		ciphertext, getErr := restoredStorage.Get(ctx, item.id, restoredService.MaxBytes+256)
		if getErr != nil {
			t.Fatal(getErr)
		}
		plaintext, decryptErr := newKeyOnly.decrypt(item.id, "application/pdf", ciphertext)
		if decryptErr != nil {
			t.Fatal(decryptErr)
		}
		if !bytes.Equal(plaintext, item.plaintext) {
			t.Fatalf("post-rotation evidence %s differs from source", item.id)
		}
	}

	var started, completed int
	if err = restoreDB.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_access_events WHERE action='key_reencryption_started' AND outcome='success'").Scan(&started); err != nil {
		t.Fatal(err)
	}
	if err = restoreDB.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_access_events WHERE action='key_reencrypted' AND outcome='success'").Scan(&completed); err != nil {
		t.Fatal(err)
	}
	if started != 1 || completed != 1 {
		t.Fatalf("restored incident rotation audit started=%d completed=%d", started, completed)
	}
	if err = restoreDB.QueryRow(ctx, "SELECT count(*) FROM trust_credential_evidence_access_events WHERE action='key_reencryption_started' AND outcome='success'").Scan(&started); err != nil {
		t.Fatal(err)
	}
	if err = restoreDB.QueryRow(ctx, "SELECT count(*) FROM trust_credential_evidence_access_events WHERE action='key_reencrypted' AND outcome='success'").Scan(&completed); err != nil {
		t.Fatal(err)
	}
	if started != 1 || completed != 1 {
		t.Fatalf("restored trust rotation audit started=%d completed=%d", started, completed)
	}

	// The source remains untouched; the restore rehearsal must not mutate the
	// original evidence volume or source metadata.
	sourceKeyID, err := sourceService.StoredKeyID(ctx, incidentID)
	if err != nil {
		t.Fatal(err)
	}
	if sourceKeyID != "key-v1" {
		t.Fatalf("source object key ID=%q, want key-v1", sourceKeyID)
	}
	var sourceState string
	if err = sourceDB.QueryRow(ctx, "SELECT deletion_state FROM incident_evidence WHERE id=$1", incidentID).Scan(&sourceState); err != nil {
		t.Fatal(err)
	}
	if sourceState != "active" {
		t.Fatalf("source evidence state=%q, want active", sourceState)
	}
}

func openEvidenceRestoreSchema(t *testing.T, ctx context.Context, admin *pgxpool.Pool, dsn, schema string) *pgxpool.Pool {
	t.Helper()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, `
		CREATE TABLE incident_evidence (
			id text PRIMARY KEY,
			tenant_id text NOT NULL,
			report_id text NOT NULL,
			media_type text NOT NULL,
			retention_expires_at timestamptz,
			legal_hold boolean NOT NULL DEFAULT false,
			deletion_state text NOT NULL,
			deleted_at timestamptz
		);
		CREATE TABLE trust_credential_evidence (
			id text PRIMARY KEY,
			tenant_id text NOT NULL,
			media_type text NOT NULL,
			retention_expires_at timestamptz,
			legal_hold boolean NOT NULL DEFAULT false,
			deletion_state text NOT NULL,
			deleted_at timestamptz,
			created_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE incident_evidence_access_events (
			id bigserial PRIMARY KEY,
			tenant_id text,
			report_id text,
			evidence_id text,
			actor_identity_id text,
			action text,
			outcome text,
			reason_category text,
			attempt integer NOT NULL DEFAULT 0,
			created_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE trust_credential_evidence_access_events (
			id text PRIMARY KEY,
			evidence_id text NOT NULL,
			credential_id text,
			tenant_id text NOT NULL,
			actor_kind text NOT NULL,
			actor_identity_id text,
			action text NOT NULL,
			outcome text NOT NULL,
			reason text NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TABLE incident_evidence_orphans (
			fingerprint text PRIMARY KEY,
			status text NOT NULL,
			first_seen_at timestamptz NOT NULL DEFAULT now(),
			last_seen_at timestamptz NOT NULL DEFAULT now(),
			observation_count integer NOT NULL DEFAULT 1,
			linked_at timestamptz
		);
		CREATE TABLE incident_evidence_orphan_events (
			id bigserial PRIMARY KEY,
			fingerprint text NOT NULL,
			action text NOT NULL,
			actor_identity_id text NOT NULL,
			reason_category text NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now()
		);
	`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	return db
}

func copyEvidenceRestoreTables(ctx context.Context, db *pgxpool.Pool, sourceSchema, targetSchema string) error {
	tables := []string{
		"incident_evidence",
		"trust_credential_evidence",
		"incident_evidence_access_events",
		"trust_credential_evidence_access_events",
		"incident_evidence_orphans",
		"incident_evidence_orphan_events",
	}
	for _, table := range tables {
		query := fmt.Sprintf("INSERT INTO %s.%s SELECT * FROM %s.%s", targetSchema, table, sourceSchema, table)
		if _, err := db.Exec(ctx, query); err != nil {
			return fmt.Errorf("restore evidence table %s: %w", table, err)
		}
	}
	for _, table := range []string{"incident_evidence_access_events", "incident_evidence_orphan_events"} {
		query := fmt.Sprintf(
			"SELECT setval(pg_get_serial_sequence('%s.%s','id'), COALESCE((SELECT max(id) FROM %s.%s),1), true)",
			targetSchema, table, targetSchema, table,
		)
		if _, err := db.Exec(ctx, query); err != nil {
			return fmt.Errorf("restore evidence audit sequence %s: %w", table, err)
		}
	}
	return nil
}

func copyEvidenceRestoreObjects(ctx context.Context, source, target *FilesystemEvidenceStorage, ids ...string) error {
	if err := source.ensurePrivateRoot(); err != nil {
		return err
	}
	if err := target.ensurePrivateRoot(); err != nil {
		return err
	}
	for _, id := range ids {
		sourcePath, err := source.objectPath(id)
		if err != nil {
			return err
		}
		targetPath, err := target.objectPath(id)
		if err != nil {
			return err
		}
		ciphertext, err := os.ReadFile(sourcePath)
		if err != nil {
			return err
		}
		if err = os.WriteFile(targetPath, ciphertext, 0600); err != nil {
			return err
		}
	}
	return nil
}
