package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
)

const (
	maxCleanupBatchLimit = 500
	maxCleanupPolicyVersions = 20
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "order-chat-retention-cleanup:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, output io.Writer) error {
	flags := flag.NewFlagSet("order-chat-retention-cleanup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dryRun := flags.Bool("dry-run", false, "report eligible rows without deleting")
	once := flags.Bool("once", false, "execute one bounded cleanup batch")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *dryRun == *once {
		return errors.New("select exactly one of --dry-run or --once")
	}
	if strings.TrimSpace(getenv("ORDER_CHAT_RETENTION_CLEANUP_ENABLED")) != "true" {
		return errors.New("cleanup is disabled; set ORDER_CHAT_RETENTION_CLEANUP_ENABLED=true explicitly")
	}
	dsn := strings.TrimSpace(getenv("DATABASE_URL"))
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	versions, err := parsePolicyVersions(getenv("ORDER_CHAT_RETENTION_POLICY_VERSIONS"))
	if err != nil {
		return err
	}
	limit, err := parseBatchLimit(getenv("ORDER_CHAT_RETENTION_CLEANUP_BATCH_LIMIT"))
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
	store, err := chat.NewPostgresStore(pool)
	if err != nil {
		return err
	}
	summary, err := store.CleanupExpiredMessages(ctx, versions, limit, *dryRun)
	if err != nil {
		return fmt.Errorf("run bounded order-chat retention cleanup: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(summary); err != nil {
		return err
	}
	return nil
}

func parsePolicyVersions(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("ORDER_CHAT_RETENTION_POLICY_VERSIONS is required")
	}
	parts := strings.Split(raw, ",")
	if len(parts) < 1 || len(parts) > maxCleanupPolicyVersions {
		return nil, fmt.Errorf("ORDER_CHAT_RETENTION_POLICY_VERSIONS must contain between 1 and %d versions", maxCleanupPolicyVersions)
	}
	seen := make(map[string]struct{}, len(parts))
	versions := make([]string, 0, len(parts))
	for _, part := range parts {
		version := strings.TrimSpace(part)
		if version == "" || len(version) > 120 {
			return nil, errors.New("ORDER_CHAT_RETENTION_POLICY_VERSIONS contains an invalid version")
		}
		if _, exists := seen[version]; exists {
			return nil, errors.New("ORDER_CHAT_RETENTION_POLICY_VERSIONS contains a duplicate version")
		}
		seen[version] = struct{}{}
		versions = append(versions, version)
	}
	sort.Strings(versions)
	return versions, nil
}

func parseBatchLimit(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, errors.New("ORDER_CHAT_RETENTION_CLEANUP_BATCH_LIMIT is required")
	}
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 || value > maxCleanupBatchLimit {
		return 0, fmt.Errorf("ORDER_CHAT_RETENTION_CLEANUP_BATCH_LIMIT must be an integer between 1 and %d", maxCleanupBatchLimit)
	}
	return value, nil
}
