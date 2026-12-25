// Command provider-service-area-baseline emits an explicit, bounded
// current-state service-area baseline for one tenant and one enabled market.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

var errMissingScope = errors.New("DATABASE_URL, --tenant-id and --market-code are required")

func validateArgs(databaseURL, tenantID, marketCode string) error {
	if strings.TrimSpace(databaseURL) == "" ||
		strings.TrimSpace(tenantID) == "" ||
		strings.TrimSpace(marketCode) == "" {
		return errMissingScope
	}
	return nil
}

func run(ctx context.Context, databaseURL, tenantID, marketCode string) (marketplace.ProviderServiceAreaBaselineResult, error) {
	if err := validateArgs(databaseURL, tenantID, marketCode); err != nil {
		return marketplace.ProviderServiceAreaBaselineResult{}, err
	}
	pool, err := pgxpool.New(ctx, strings.TrimSpace(databaseURL))
	if err != nil {
		return marketplace.ProviderServiceAreaBaselineResult{}, fmt.Errorf("configure database pool: %w", err)
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return marketplace.ProviderServiceAreaBaselineResult{}, fmt.Errorf("connect to database: %w", err)
	}
	store := &marketplace.Store{DB: pool}
	result, err := store.EmitProviderServiceAreaBaseline(ctx, strings.TrimSpace(tenantID), strings.TrimSpace(marketCode))
	if err != nil {
		return marketplace.ProviderServiceAreaBaselineResult{}, fmt.Errorf("emit provider service-area baseline: %w", err)
	}
	return result, nil
}

func main() {
	tenantID := flag.String("tenant-id", "", "explicit tenant ID; no default is inferred")
	marketCode := flag.String("market-code", "", "explicit enabled ISO alpha-2 market code; no default is inferred")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	result, err := run(ctx, os.Getenv("DATABASE_URL"), *tenantID, *marketCode)
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal(err)
	}
}
