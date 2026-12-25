package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace/b2bintegration"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var eventTypePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9_]*)+$`)

func required(name string) string {
	value := os.Getenv(name)
	if value == "" { log.Fatalf("%s is required", name) }
	return value
}

func optionalBool(name string) bool {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" { return false }
	parsed, err := strconv.ParseBool(value)
	if err != nil { log.Fatalf("%s must be true or false", name) }
	return parsed
}

func notificationConsentRegistry() (*consent.Registry, error) {
	raw := strings.TrimSpace(os.Getenv("CONSENT_POLICIES_JSON"))
	var policies []consent.Policy
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &policies); err != nil {
			return nil, fmt.Errorf("decode CONSENT_POLICIES_JSON: %w", err)
		}
	}
	return consent.NewRegistry(policies, time.Now().UTC())
}

func allowedEventTypes(raw string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, value := range strings.Split(raw, ",") {
		eventType := strings.TrimSpace(value)
		if eventType == "" { continue }
		if !eventTypePattern.MatchString(eventType) || len(eventType) > 160 {
			log.Fatalf("invalid B2B webhook event type in allowlist")
		}
		out[eventType] = struct{}{}
	}
	return out
}

type publisherChain []outbox.Publisher

func (chain publisherChain) Publish(ctx context.Context, event outbox.Event, key string) error {
	if event.EventType == notifications.EventTypeRequested {
		for _, publisher := range chain {
			switch publisher.(type) {
			case notifications.Publisher, *notifications.Publisher:
				return publisher.Publish(ctx, event, key)
			}
		}
		// Notification intents must never fall through to the generic HTTP or
		// B2B publishers. If the dedicated adapter is disabled, fail closed.
		return outbox.ErrPublicationDeferred
	}
	for _, publisher := range chain {
		if err := publisher.Publish(ctx, event, key); err != nil { return err }
	}
	return nil
}

type workerMetrics struct {
	db *pgxpool.Pool
	deliveries b2bintegration.PostgresDeliveryRepository
	enabled bool
	lastSuccess atomic.Int64
	stopped atomic.Bool
}

func (m *workerMetrics) serve(ctx context.Context, address string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		probe, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := m.db.Ping(probe); err != nil { http.Error(w, "unhealthy", http.StatusServiceUnavailable); return }
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		probe, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := m.db.Ping(probe); err != nil { http.Error(w, "not ready", http.StatusServiceUnavailable); return }
		if m.enabled && (m.lastSuccess.Load() == 0 || time.Now().UTC().Unix()-m.lastSuccess.Load() > 30) {
			http.Error(w, "B2B delivery worker is not making progress", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready\n"))
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
		probe, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		counts, err := m.deliveries.CountStates(probe)
		if err != nil { http.Error(w, "metrics unavailable", http.StatusServiceUnavailable); return }
		enabled := 0
		if m.enabled { enabled = 1 }
		stopped := 0
		if m.stopped.Load() { stopped = 1 }
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = fmt.Fprintf(w,
			"b2b_webhook_delivery_enabled %d\n"+
				"b2b_webhook_delivery_due %d\n"+
				"b2b_webhook_delivery_leased %d\n"+
				"b2b_webhook_delivery_delivered %d\n"+
				"b2b_webhook_delivery_retry %d\n"+
				"b2b_webhook_delivery_dead_letter %d\n"+
				"b2b_webhook_delivery_stopped %d\n"+
				"b2b_webhook_delivery_worker_stopped %d\n"+
				"b2b_webhook_delivery_last_success_timestamp_seconds %d\n",
			enabled, counts.Due, counts.Leased, counts.Delivered, counts.Retry,
			counts.DeadLetter, counts.Stopped, stopped, m.lastSuccess.Load())
	})
	server := &http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 2*time.Second, IdleTimeout: 30*time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("worker health/metrics server stopped: %v", err)
		}
	}()
	go func() {
		<-ctx.Done()
		m.stopped.Store(true)
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
}

func runB2BDelivery(ctx context.Context, worker b2bintegration.DeliveryWorker, metrics *workerMetrics) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		result, err := worker.RunOnce(ctx)
		if err != nil {
			log.Printf("B2B webhook delivery batch failed: %v", err)
		} else {
			metrics.lastSuccess.Store(time.Now().UTC().Unix())
			if result.Claimed > 0 {
				log.Printf("B2B webhook batch claimed=%d delivered=%d retried=%d dead_lettered=%d stopped=%d",
					result.Claimed, result.Delivered, result.Retried, result.DeadLettered, result.Stopped)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func main() {
	dsn := required("DATABASE_URL")
	workerID := required("OUTBOX_WORKER_ID")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil { log.Fatal(err) }
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil { log.Fatalf("database unavailable: %v", err) }

	httpPublisher, err := outbox.NewHTTPPublisher(required("OUTBOX_PUBLISH_URL"), required("OUTBOX_PUBLISH_TOKEN"), &http.Client{Timeout: 10*time.Second})
	if err != nil { log.Fatalf("configure outbox publisher: %v", err) }
	deliveryRepository := b2bintegration.PostgresDeliveryRepository{DB: pool}
	b2bEnabled := optionalBool("B2B_WEBHOOK_DELIVERY_ENABLED")
	publishers := publisherChain{httpPublisher}
	notificationsEnabled := optionalBool("NOTIFICATION_DELIVERY_ENABLED")
	if notificationsEnabled {
		adapter, adapterErr := notifications.NewHTTPNotificationAdapter(
			required("NOTIFICATION_DELIVERY_URL"),
			required("NOTIFICATION_DELIVERY_TOKEN"),
			&http.Client{Timeout: 10 * time.Second},
		)
		if adapterErr != nil {
			log.Fatalf("configure notification delivery adapter: %v", adapterErr)
		}
		policies, policyErr := notificationConsentRegistry()
		if policyErr != nil {
			log.Fatalf("configure notification consent policies: %v", policyErr)
		}
		preferences := notifications.NewPostgresTransactionalPreferenceStore(pool)
		resolver := notifications.ConsentPreferenceResolver{
			Consent: consent.Service{Policies: policies, Repository: consent.NewPostgresRepository(pool)},
			Transactional: preferences,
		}
		publishers = append(publishers, notifications.Publisher{
			Preferences: resolver,
			Dispatcher: outbox.NotificationDispatcher{Adapter: adapter},
		})
		log.Printf("notification delivery enabled; transactional preferences are database-backed and marketing requires current exact-scope consent")
	}

	var deliveryWorker *b2bintegration.DeliveryWorker
	var allowed map[string]struct{}
	var secretDirectory string
	if b2bEnabled {
		allowed = allowedEventTypes(os.Getenv("B2B_WEBHOOK_ALLOWED_EVENT_TYPES"))
		b2bPublisher := b2bintegration.OutboxPublisher{
			Repository: deliveryRepository,
			Enabled: true,
			CompatibilityEvidenceRef: os.Getenv("B2B_WEBHOOK_COMPATIBILITY_EVIDENCE_REF"),
			SecretLifecycleEvidenceRef: os.Getenv("B2B_WEBHOOK_SECRET_LIFECYCLE_EVIDENCE_REF"),
			AllowedEventTypes: allowed,
		}
		if !b2bPublisher.ActivationReady() { log.Fatal("B2B delivery is enabled but #626/#747 evidence references or the event allowlist are missing/invalid") }
		secretDirectory = strings.TrimSpace(required("B2B_WEBHOOK_SECRET_DIR"))
		info, statErr := os.Lstat(secretDirectory)
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			log.Fatal("B2B_WEBHOOK_SECRET_DIR must be a non-symlink mounted directory")
		}
		publishers = append(publishers, b2bPublisher)
	}
	if b2bEnabled {
		worker := b2bintegration.DeliveryWorker{
			Repository: deliveryRepository,
			Secrets: b2bintegration.MountedFileSecretResolver{Directory: secretDirectory},
			Endpoints: b2bintegration.PublicHTTPSPolicy{},
			Payloads: b2bintegration.CanonicalPayloadValidator{AllowedEventTypes: allowed},
			Client: b2bintegration.NewSafeWebhookHTTPClient(),
			Config: b2bintegration.DeliveryWorkerConfig{
				BatchSize: 25, MaxAttempts: 8, Lease: 60*time.Second, Timeout: 10*time.Second,
				BaseBackoff: time.Second, MaxBackoff: 2*time.Minute,
			},
		}
		deliveryWorker = &worker
	}

	metrics := &workerMetrics{db: pool, deliveries: deliveryRepository, enabled: b2bEnabled}
	metricsAddress := strings.TrimSpace(os.Getenv("B2B_WEBHOOK_METRICS_ADDR"))
	if metricsAddress == "" { metricsAddress = "127.0.0.1:9091" }
	metrics.serve(ctx, metricsAddress)
	if deliveryWorker != nil { go runB2BDelivery(ctx, *deliveryWorker, metrics) }

	worker := outbox.Worker{
		Repository: &outbox.Repository{DB: pool},
		Publisher: publishers,
		WorkerID: workerID,
		BatchSize: 25,
		Lease: 60*time.Second,
		MaxAttempts: 8,
		BaseBackoff: time.Second,
		MaxBackoff: 2*time.Minute,
		Retryable: outbox.RetryableHTTP,
		DeferDelay: 5 * time.Minute,
	}
	log.Printf("outbox worker %q started; B2B webhook delivery enabled=%t notification delivery enabled=%t", workerID, b2bEnabled, notificationsEnabled)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		published, runErr := worker.RunOnce(ctx)
		if runErr != nil { log.Printf("outbox batch failed: %v", runErr) }
		if published > 0 { continue }
		select {
		case <-ctx.Done():
			log.Printf("outbox worker %q stopping", workerID)
			return
		case <-ticker.C:
		}
	}
}
