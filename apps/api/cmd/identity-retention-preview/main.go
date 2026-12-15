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
	defaultPreviewLimit = 500
	maxPreviewLimit     = 10000
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	err := run(ctx, os.Getenv, os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "identity-retention-preview:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, output io.Writer) error {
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

	limit, err := parsePreviewLimit(getenv("IDENTITY_RETENTION_PREVIEW_LIMIT"))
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

	preview, err := (&marketplace.Store{DB: pool}).PreviewIdentityRetention(ctx, policy, limit)
	if err != nil {
		return fmt.Errorf("preview identity retention: %w", err)
	}

	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(preview)
}

func parsePreviewLimit(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return defaultPreviewLimit, nil
	}
	limit, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || limit < 1 || limit > maxPreviewLimit {
		return 0, fmt.Errorf("IDENTITY_RETENTION_PREVIEW_LIMIT must be an integer between 1 and %d", maxPreviewLimit)
	}
	return limit, nil
}
