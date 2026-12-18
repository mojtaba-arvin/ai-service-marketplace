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
	defaultCleanupBatchLimit = 50
	maxCleanupBatchLimit = 500
	defaultCleanupLeaseSeconds = 300
	maxCleanupLeaseSeconds = 3600
)

type cleanupSummary struct {
	Inspected int `json:"inspected"`
	Claimed int `json:"claimed"`
	Skipped int `json:"skipped"`
	Deleted int `json:"deleted"`
	Failed int `json:"failed"`
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	err := run(ctx, os.Getenv, os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "identity-retention-cleanup:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, output io.Writer) error {
	if strings.TrimSpace(getenv("IDENTITY_RETENTION_CLEANUP_EXECUTE")) != "true" {
		return errors.New("destructive cleanup requires IDENTITY_RETENTION_CLEANUP_EXECUTE=true")
	}
	dsn := strings.TrimSpace(getenv("DATABASE_URL"))
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	policyPath := strings.TrimSpace(getenv("IDENTITY_RETENTION_POLICY_FILE"))
	if policyPath == "" {
		return marketplace.ErrIdentityRetentionPolicyUnconfigured
	}
	policyBytes, err := os.ReadFile(policyPath)
	if err != nil {
		return fmt.Errorf("read adopter retention policy: %w", err)
	}
	policy, err := marketplace.ParseIdentityRetentionPolicy(policyBytes)
	if err != nil {
		return err
	}
	limit, err := parseCleanupInteger(getenv("IDENTITY_RETENTION_CLEANUP_BATCH_LIMIT"), defaultCleanupBatchLimit, maxCleanupBatchLimit, "IDENTITY_RETENTION_CLEANUP_BATCH_LIMIT")
	if err != nil {
		return err
	}
	leaseSeconds, err := parseCleanupInteger(getenv("IDENTITY_RETENTION_CLEANUP_LEASE_SECONDS"), defaultCleanupLeaseSeconds, maxCleanupLeaseSeconds, "IDENTITY_RETENTION_CLEANUP_LEASE_SECONDS")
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
	batch, err := store.ClaimIdentityRetentionCleanupBatch(ctx, policy, limit, time.Duration(leaseSeconds)*time.Second)
	if err != nil {
		return fmt.Errorf("claim identity retention batch: %w", err)
	}
	summary := cleanupSummary{
		Inspected: batch.Inspected,
		Claimed: batch.Claimed,
		Skipped: batch.Skipped,
	}
	for _, claim := range batch.Claims {
		outcome, executeErr := store.ExecuteIdentityRetentionCleanupClaim(ctx, claim.ClaimToken, policy)
		if executeErr != nil {
			summary.Failed++
			if failErr := store.FailIdentityRetentionCleanupClaim(ctx, claim.ClaimToken); failErr != nil {
				return errors.New("cleanup execution failed and retry evidence could not be persisted")
			}
			continue
		}
		switch outcome {
		case "deleted":
			summary.Deleted++
		case "skipped":
			summary.Skipped++
		default:
			summary.Failed++
			if err := store.FailIdentityRetentionCleanupClaim(ctx, claim.ClaimToken); err != nil {
				return errors.New("cleanup returned an unknown outcome and retry evidence could not be persisted")
			}
		}
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(summary); err != nil {
		return err
	}
	if summary.Failed > 0 {
		return fmt.Errorf("identity retention cleanup completed with %d failed claim(s); retry evidence was recorded", summary.Failed)
	}
	return nil
}

func parseCleanupInteger(raw string, fallback, maximum int, name string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 || value > maximum {
		return 0, fmt.Errorf("%s must be an integer between 1 and %d", name, maximum)
	}
	if name == "IDENTITY_RETENTION_CLEANUP_LEASE_SECONDS" && value < 30 {
		return 0, fmt.Errorf("%s must be between 30 and %d", name, maximum)
	}
	return value, nil
}
