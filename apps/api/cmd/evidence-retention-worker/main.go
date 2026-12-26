package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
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
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	evidence, err := marketplace.NewEvidenceServiceFromEnv()
	if err != nil {
		log.Fatal("configure private evidence storage (category=configuration_failure)")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatal("configure database connection")
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		log.Fatal("evidence retention database unavailable")
	}

	pollInterval := time.Duration(envInt("EVIDENCE_RETENTION_POLL_SECONDS", 30, 1, 3600)) * time.Second
	inventoryInterval := time.Duration(envInt("EVIDENCE_ORPHAN_INVENTORY_INTERVAL_SECONDS", 3600, 60, 86400)) * time.Second
	worker := &marketplace.EvidenceDeletionWorker{
		DB: pool, Storage: evidence.Storage,
		BatchSize: envInt("EVIDENCE_RETENTION_BATCH_SIZE", 25, 1, 500),
		Lease: time.Duration(envInt("EVIDENCE_RETENTION_LEASE_SECONDS", 60, 1, 900)) * time.Second,
		WorkerID: "evidence-retention-" + time.Now().UTC().Format("20060102150405.000000000"),
	}
	pollTicker := time.NewTicker(pollInterval)
	defer pollTicker.Stop()
	inventoryTicker := time.NewTicker(inventoryInterval)
	defer inventoryTicker.Stop()

	if _, err = worker.ReconcileOrphans(ctx, 10000); err != nil && ctx.Err() == nil {
		log.Printf("evidence orphan inventory failed (category=inventory_failure)")
	}
	for {
		if _, err = worker.RunOnce(ctx); err != nil && ctx.Err() == nil {
			log.Printf("evidence retention cycle failed (category=worker_failure)")
		}
		if _, err = worker.RunTrustOnce(ctx); err != nil && ctx.Err() == nil {
			log.Printf("trust credential evidence retention cycle failed (category=worker_failure)")
		}
		if _, err = worker.ReconcileMissing(ctx, worker.BatchSize); err != nil && ctx.Err() == nil {
			log.Printf("evidence reconciliation failed (category=reconciliation_failure)")
		}
		select {
		case <-ctx.Done():
			return
		case <-pollTicker.C:
		case <-inventoryTicker.C:
			if orphanCount, inventoryErr := worker.ReconcileOrphans(ctx, 10000); inventoryErr != nil && ctx.Err() == nil {
				log.Printf("evidence orphan inventory failed (category=inventory_failure)")
			} else if orphanCount > 0 {
				log.Printf("evidence orphan inventory detected=%d; unknown objects retained for review", orphanCount)
			}
		}
	}
}
