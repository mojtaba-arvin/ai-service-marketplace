package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

func envInt(name string, def, min, max int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		log.Fatalf("%s is outside allowed bounds", name)
	}
	return value
}

func main() {
	if strings.TrimSpace(os.Getenv("EVIDENCE_KEY_ROTATION_CONFIRM_OFFLINE")) != "true" {
		log.Fatal("set EVIDENCE_KEY_ROTATION_CONFIRM_OFFLINE=true only after stopping API and retention-worker writes")
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	service, err := marketplace.NewEvidenceServiceFromEnv()
	if err != nil {
		log.Fatal("configure evidence key ring (category=configuration_failure)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal("configure database connection")
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		log.Fatal("evidence key rotation database unavailable")
	}
	worker := &marketplace.EvidenceKeyRotationWorker{
		DB: pool, Service: service,
		BatchSize: envInt("EVIDENCE_KEY_ROTATION_BATCH_SIZE", 25, 1, 500),
	}
	changed, err := worker.RunAll(ctx)
	if err != nil {
		log.Fatal("evidence key rotation failed; keep historical keys available")
	}
	log.Printf("evidence key rotation verified; re-encrypted=%d", changed)
}
