package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"io"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growthworker"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

type consentPolicyDocument struct {
	Policies []consent.Policy `json:"policies"`
}

func workerEnabled() (bool, error) {
	raw := strings.TrimSpace(os.Getenv("GROWTH_RECURRENCE_WORKER_ENABLED"))
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, errors.New("GROWTH_RECURRENCE_WORKER_ENABLED must be true or false")
	}
	return value, nil
}

func requiredString(name string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", fmt.Errorf("%s is required when the growth recurrence worker is enabled", name)
	}
	return value, nil
}

func requiredPositiveInt(name string) (int, error) {
	raw, err := requiredString(name)
	if err != nil {
		return 0, err
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return value, nil
}

func loadConsentRegistry(path string, now time.Time) (*consent.Registry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read approved consent policy registry: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	var document consentPolicyDocument
	if err = decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode approved consent policy registry: %w", err)
	}
	if err = decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("consent policy registry contains trailing JSON")
		}
		return nil, fmt.Errorf("decode trailing consent policy registry data: %w", err)
	}
	if len(document.Policies) == 0 {
		return nil, errors.New("consent policy registry contains no approved policies")
	}
	hasCurrentPolicy := false
	for _, policy := range document.Policies {
		hasCurrentPolicy = hasCurrentPolicy || (policy.Current && policy.Purpose == growth.ConsentPurposeRecurringServiceFulfillment)
	}
	if !hasCurrentPolicy {
		return nil, errors.New("consent policy registry contains no current recurring_service_fulfillment policy")
	}
	registry, err := consent.NewRegistry(document.Policies, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("validate approved consent policy registry: %w", err)
	}
	catalogDirectory := marketplace.GeographyCatalogDirectory()
	for _, policy := range document.Policies {
		if !policy.Current || policy.Purpose != growth.ConsentPurposeRecurringServiceFulfillment {
			continue
		}
		catalog, catalogErr := marketplace.LoadGeographyCatalog(catalogDirectory, policy.MarketID)
		if catalogErr != nil {
			return nil, fmt.Errorf("load geography catalog for recurrence market %s: %w", policy.MarketID, catalogErr)
		}
		localeSupported := false
		for _, locale := range catalog.SupportedLocales {
			if locale == policy.Locale {
				localeSupported = true
				break
			}
		}
		if !localeSupported {
			return nil, fmt.Errorf("geography catalog for recurrence market %s does not support approved locale %s", policy.MarketID, policy.Locale)
		}
	}
	return registry, nil
}

func run(ctx context.Context) error {
	databaseURL, err := requiredString("DATABASE_URL")
	if err != nil {
		return err
	}
	workerID, err := requiredString("GROWTH_RECURRENCE_WORKER_ID")
	if err != nil {
		return err
	}
	policyPath, err := requiredString("GROWTH_CONSENT_POLICY_FILE")
	if err != nil {
		return err
	}
	batchSize, err := requiredPositiveInt("GROWTH_RECURRENCE_WORKER_BATCH_SIZE")
	if err != nil || batchSize > 1000 {
		return errors.New("GROWTH_RECURRENCE_WORKER_BATCH_SIZE must be between 1 and 1000")
	}
	leaseSeconds, err := requiredPositiveInt("GROWTH_RECURRENCE_WORKER_LEASE_SECONDS")
	if err != nil || leaseSeconds > 3600 {
		return errors.New("GROWTH_RECURRENCE_WORKER_LEASE_SECONDS must be between 1 and 3600")
	}
	pollSeconds, err := requiredPositiveInt("GROWTH_RECURRENCE_WORKER_POLL_INTERVAL_SECONDS")
	if err != nil || pollSeconds > 3600 {
		return errors.New("GROWTH_RECURRENCE_WORKER_POLL_INTERVAL_SECONDS must be between 1 and 3600")
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect PostgreSQL pool: %w", err)
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping PostgreSQL: %w", err)
	}

	registry, err := loadConsentRegistry(policyPath, time.Now().UTC())
	if err != nil {
		return err
	}
	repository, err := growth.NewPostgresRepository(pool)
	if err != nil {
		return err
	}
	store := &marketplace.Store{DB: pool}
	worker := &growthworker.Worker{
		Repository: repository,
		Consent: &consent.Service{
			Policies: registry,
			Repository: consent.NewPostgresRepository(pool),
		},
		Fulfillment: growthworker.MarketplaceFulfillmentResolver{Store: store},
		Orders: store,
		Config: growthworker.Config{
			Enabled: true,
			WorkerID: workerID,
			BatchSize: batchSize,
			Lease: time.Duration(leaseSeconds) * time.Second,
			Retry: growthworker.GrowthOrderCreateRetryPolicyV1(),
			Now: time.Now,
		},
	}
	log.Printf("growth recurrence worker enabled: worker_id=%s batch_size=%d lease_seconds=%d poll_seconds=%d",
		workerID, batchSize, leaseSeconds, pollSeconds)
	if err = worker.Run(ctx, time.Duration(pollSeconds)*time.Second); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func main() {
	enabled, err := workerEnabled()
	if err != nil {
		log.Fatal(err)
	}
	if !enabled {
		log.Print("growth recurrence worker is disabled; no schedules will be claimed")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
