package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

const (
	defaultProfessionalTrackingCleanupBatchLimit = 100
	maxProfessionalTrackingCleanupBatchLimit = 500
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	err := run(ctx, os.Getenv, os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "professional-tracking-retention-worker:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, output io.Writer) error {
	if strings.TrimSpace(getenv("PROFESSIONAL_TRACKING_CLEANUP_EXECUTE")) != "true" {
		return errors.New("destructive cleanup requires PROFESSIONAL_TRACKING_CLEANUP_EXECUTE=true")
	}
	dsn := strings.TrimSpace(getenv("DATABASE_URL"))
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	limit, err := parseProfessionalTrackingCleanupLimit(getenv("PROFESSIONAL_TRACKING_CLEANUP_BATCH_LIMIT"))
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("configure database connection: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	store := &marketplace.Store{DB: pool}
	summary, err := store.CleanupExpiredProfessionalTracking(ctx, limit)
	if err != nil {
		return fmt.Errorf("delete expired professional tracking data: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(summary); err != nil {
		return err
	}
	return nil
}

func parseProfessionalTrackingCleanupLimit(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return defaultProfessionalTrackingCleanupBatchLimit, nil
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 || value > maxProfessionalTrackingCleanupBatchLimit {
		return 0, fmt.Errorf("PROFESSIONAL_TRACKING_CLEANUP_BATCH_LIMIT must be an integer between 1 and %d", maxProfessionalTrackingCleanupBatchLimit)
	}
	return value, nil
}
