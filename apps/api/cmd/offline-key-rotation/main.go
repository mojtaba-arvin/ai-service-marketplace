package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

func main() {
	if os.Getenv("OFFLINE_SYNC_ROTATION_CONFIRM") != "REENCRYPT_OFFLINE_SYNC_COMMANDS" {
		log.Fatal("set OFFLINE_SYNC_ROTATION_CONFIRM=REENCRYPT_OFFLINE_SYNC_COMMANDS to run the bounded re-encryption utility")
	}
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	rotationID := strings.TrimSpace(os.Getenv("OFFLINE_SYNC_ROTATION_ID"))
	if rotationID == "" || len(rotationID) > 120 {
		log.Fatal("OFFLINE_SYNC_ROTATION_ID is required and must be at most 120 characters")
	}
	batchSize := 100
	if raw := strings.TrimSpace(os.Getenv("OFFLINE_SYNC_ROTATION_BATCH_SIZE")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 1000 {
			log.Fatal("OFFLINE_SYNC_ROTATION_BATCH_SIZE must be between 1 and 1000")
		}
		batchSize = parsed
	}
	legacyKey := optional32ByteSecret("OFFLINE_SYNC_ENCRYPTION_KEY")
	keyRing, err := marketplace.ParseOfflineSyncKeyRing(
		strings.TrimSpace(os.Getenv("OFFLINE_SYNC_ENCRYPTION_KEYS")),
		strings.TrimSpace(os.Getenv("OFFLINE_SYNC_ACTIVE_KEY_ID")),
		legacyKey,
	)
	if err != nil {
		log.Fatalf("offline sync key ring is invalid: %v", err)
	}
	if keyRing == nil || keyRing.ActiveKeyID() == "" {
		log.Fatal("offline sync active key ring is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatalf("configure database pool: %v", err)
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	store := &marketplace.Store{DB: pool}

	total := 0
	for {
		count, batchErr := marketplace.ReencryptOfflineSyncCommands(ctx, store, keyRing, rotationID, batchSize)
		if batchErr != nil {
			log.Fatalf("offline sync re-encryption batch failed after %d rows: %v", total, batchErr)
		}
		if count == 0 {
			break
		}
		total += count
		log.Printf("offline sync key rotation committed batch=%d total=%d", count, total)
	}
	keyIDs, err := marketplace.OfflineSyncKeyIDsInUse(ctx, store)
	if err != nil {
		log.Fatalf("inspect live offline sync key IDs: %v", err)
	}
	log.Printf("offline sync re-encryption complete rotation_id=%s rows=%d active_key_id=%s live_key_ids=%v", rotationID, total, keyRing.ActiveKeyID(), keyIDs)
	log.Printf("No key was retired. Verify all database backups and restore points independently before removing any old key from the secret manager.")
}

func optional32ByteSecret(name string) []byte {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		log.Fatal(errors.New(name + " must be base64 for exactly 32 bytes"))
	}
	return decoded
}
