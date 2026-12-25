package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

func newNotificationTestPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("notification_outbox_test_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = map[string]string{}
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}

	for _, name := range []string{"001_walking_skeleton.sql", "019_outbox_delivery.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "..", "migrations", name))
		if readErr != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
			admin.Close()
			t.Fatal(readErr)
		}
		if _, execErr := pool.Exec(ctx, string(raw), pgx.QueryExecModeSimpleProtocol); execErr != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
			admin.Close()
			t.Fatalf("apply %s: %v", name, execErr)
		}
	}

	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	return pool, ctx
}

func appendNotificationEvent(t *testing.T, ctx context.Context, pool *pgxpool.Pool, class outbox.NotificationClass) (int64, outbox.Event) {
	t.Helper()
	notificationID := fmt.Sprintf("notice-%d", time.Now().UnixNano())
	data, err := json.Marshal(intentData{
		NotificationID: notificationID,
		RecipientID: "identity-1",
		MarketID: "DE",
		Locale: "de",
		Purpose: "service_updates",
		Class: class,
		Payload: json.RawMessage(`{"template":"order-update","order_ref":"order-1"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	envelope := outbox.DomainEvent{
		ID: "event-" + notificationID,
		Type: EventTypeRequested,
		Version: 1,
		OccurredAt: time.Now().UTC(),
		TenantID: "tenant-1",
		Aggregate: outbox.EventAggregate{Type: "notification", ID: notificationID},
		Data: data,
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	eventID, err := outbox.AppendDomainEvent(ctx, tx, envelope)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	return eventID, outbox.Event{
		ID: eventID,
		AggregateType: "notification",
		AggregateID: notificationID,
		EventType: EventTypeRequested,
		Payload: payload,
	}
}

func notificationWorker(pool *pgxpool.Pool, publisher outbox.Publisher, workerID string, retryable func(error) bool) outbox.Worker {
	return outbox.Worker{
		Repository: &outbox.Repository{DB: pool},
		Publisher: publisher,
		WorkerID: workerID,
		BatchSize: 10,
		Lease: 30 * time.Second,
		MaxAttempts: 3,
		BaseBackoff: 0,
		MaxBackoff: 0,
		Retryable: retryable,
	}
}

func transactionalPublisher(adapter outbox.NotificationAdapter) Publisher {
	return Publisher{
		Preferences: preferenceResolverFunc(func(context.Context, Intent) (outbox.NotificationPreferences, error) {
			return outbox.NotificationPreferences{TransactionalEnabled: boolPointer(true)}, nil
		}),
		Dispatcher: outbox.NotificationDispatcher{Adapter: adapter},
	}
}

func TestLeasedWorkerDefersUntilPreferenceIsExplicitWithoutConsumingAttempts(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	eventID, _ := appendNotificationEvent(t, ctx, pool, outbox.NotificationTransactional)
	deferredPublisher := Publisher{
		Preferences: preferenceResolverFunc(func(context.Context, Intent) (outbox.NotificationPreferences, error) {
			return outbox.NotificationPreferences{}, nil
		}),
		Dispatcher: outbox.NotificationDispatcher{Adapter: &recordingAdapter{}},
	}
	worker := notificationWorker(pool, deferredPublisher, "notification-worker-deferred", func(error) bool { return true })
	worker.DeferDelay = 10 * time.Minute

	published, err := worker.RunOnce(ctx)
	if err != nil || published != 0 {
		t.Fatalf("unconfigured preference should defer: published=%d err=%v", published, err)
	}
	var attempts int
	var nextAttemptAt time.Time
	var lastError *string
	var lockedBy *string
	var deadLetteredAt, publishedAt *time.Time
	if err = pool.QueryRow(ctx, `SELECT attempts,next_attempt_at,last_error,locked_by,dead_lettered_at,published_at
		FROM outbox_events WHERE id=$1`, eventID).Scan(&attempts, &nextAttemptAt, &lastError, &lockedBy, &deadLetteredAt, &publishedAt); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 || !nextAttemptAt.After(time.Now().UTC()) || lastError == nil || lockedBy != nil || deadLetteredAt != nil || publishedAt != nil {
		t.Fatalf("deferred event state attempts=%d next=%s last_error=%v locked_by=%v dead=%v published=%v",
			attempts, nextAttemptAt, lastError, lockedBy, deadLetteredAt, publishedAt)
	}

	// An explicit preference can make the same durable event eligible later.
	if _, err = pool.Exec(ctx, `UPDATE outbox_events SET next_attempt_at=now() WHERE id=$1`, eventID); err != nil {
		t.Fatal(err)
	}
	adapter := &recordingAdapter{}
	worker.Publisher = transactionalPublisher(adapter)
	published, err = worker.RunOnce(ctx)
	if err != nil || published != 1 || len(adapter.calls) != 1 {
		t.Fatalf("explicitly enabled event should publish once: published=%d calls=%d err=%v", published, len(adapter.calls), err)
	}
}

func TestLeasedWorkerDeliversNotificationAndMarksOutboxPublished(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	eventID, _ := appendNotificationEvent(t, ctx, pool, outbox.NotificationTransactional)
	adapter := &recordingAdapter{}
	worker := notificationWorker(pool, transactionalPublisher(adapter), "notification-worker-a", func(error) bool { return true })

	published, err := worker.RunOnce(ctx)
	if err != nil || published != 1 {
		t.Fatalf("worker delivery: published=%d err=%v", published, err)
	}
	if len(adapter.calls) != 1 || adapter.calls[0].ID == "" {
		t.Fatalf("expected one stable notification delivery, got %#v", adapter.calls)
	}
	var publishedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT published_at FROM outbox_events WHERE id=$1", eventID).Scan(&publishedAt); err != nil {
		t.Fatal(err)
	}
	if publishedAt == nil {
		t.Fatal("successfully delivered notification was not acknowledged in the outbox")
	}
}

type retryingNotificationAdapter struct {
	calls []string
	failures int
}

func (a *retryingNotificationAdapter) Send(_ context.Context, notification outbox.Notification) error {
	a.calls = append(a.calls, notification.ID)
	if a.failures > 0 {
		a.failures--
		return errors.New("temporary notification transport failure")
	}
	return nil
}

func TestLeasedWorkerRetriesTransientFailureWithStableNotificationID(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	eventID, _ := appendNotificationEvent(t, ctx, pool, outbox.NotificationTransactional)
	adapter := &retryingNotificationAdapter{failures: 1}
	worker := notificationWorker(pool, transactionalPublisher(adapter), "notification-worker-retry", func(error) bool { return true })

	first, err := worker.RunOnce(ctx)
	if err != nil || first != 0 {
		t.Fatalf("first attempt should be retryable: published=%d err=%v", first, err)
	}
	var attempts int
	var deadLetteredAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT attempts, dead_lettered_at FROM outbox_events WHERE id=$1", eventID).Scan(&attempts, &deadLetteredAt); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || deadLetteredAt != nil {
		t.Fatalf("transient failure state: attempts=%d dead_lettered_at=%v", attempts, deadLetteredAt)
	}

	second, err := worker.RunOnce(ctx)
	if err != nil || second != 1 {
		t.Fatalf("second attempt should deliver: published=%d err=%v", second, err)
	}
	if len(adapter.calls) != 2 || adapter.calls[0] == "" || adapter.calls[0] != adapter.calls[1] {
		t.Fatalf("retry changed stable notification identity: %v", adapter.calls)
	}
	var publishedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT published_at FROM outbox_events WHERE id=$1", eventID).Scan(&publishedAt); err != nil {
		t.Fatal(err)
	}
	if publishedAt == nil {
		t.Fatal("retried notification was not acknowledged")
	}
}

func TestLeasedWorkerDeadLettersPermanentNotificationFailure(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	eventID, _ := appendNotificationEvent(t, ctx, pool, outbox.NotificationTransactional)
	adapter := &retryingNotificationAdapter{failures: 1}
	worker := notificationWorker(pool, transactionalPublisher(adapter), "notification-worker-dead-letter", func(error) bool { return false })

	published, err := worker.RunOnce(ctx)
	if err != nil || published != 0 {
		t.Fatalf("permanent failure should be recorded, not published: published=%d err=%v", published, err)
	}
	var attempts int
	var deadLetteredAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT attempts, dead_lettered_at FROM outbox_events WHERE id=$1", eventID).Scan(&attempts, &deadLetteredAt); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || deadLetteredAt == nil {
		t.Fatalf("permanent failure was not dead-lettered: attempts=%d dead_lettered_at=%v", attempts, deadLetteredAt)
	}
}

func TestLeasedWorkerAcknowledgesExplicitMarketingOptOutWithoutSending(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	eventID, _ := appendNotificationEvent(t, ctx, pool, outbox.NotificationMarketing)
	adapter := &recordingAdapter{}
	publisher := Publisher{
		Preferences: preferenceResolverFunc(func(context.Context, Intent) (outbox.NotificationPreferences, error) {
			return outbox.NotificationPreferences{MarketingConsent: outbox.MarketingConsentOptedOut}, nil
		}),
		Dispatcher: outbox.NotificationDispatcher{Adapter: adapter},
	}
	worker := notificationWorker(pool, publisher, "notification-worker-opt-out", func(error) bool { return true })
	published, err := worker.RunOnce(ctx)
	if err != nil || published != 1 {
		t.Fatalf("suppressed notification should be acknowledged: published=%d err=%v", published, err)
	}
	if len(adapter.calls) != 0 {
		t.Fatalf("opted-out recipient received %d deliveries", len(adapter.calls))
	}
	var publishedAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT published_at FROM outbox_events WHERE id=$1", eventID).Scan(&publishedAt); err != nil {
		t.Fatal(err)
	}
	if publishedAt == nil {
		t.Fatal("suppressed notification was not acknowledged")
	}
}

type blockingNotificationAdapter struct {
	calls atomic.Int32
	started chan struct{}
	release chan struct{}
	once sync.Once
}

func (a *blockingNotificationAdapter) Send(ctx context.Context, _ outbox.Notification) error {
	a.calls.Add(1)
	a.once.Do(func() { close(a.started) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.release:
		return nil
	}
}

func TestConcurrentLeasedWorkersClaimNotificationOnlyOnce(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	_, _ = appendNotificationEvent(t, ctx, pool, outbox.NotificationTransactional)
	adapter := &blockingNotificationAdapter{started: make(chan struct{}), release: make(chan struct{})}
	publisher := transactionalPublisher(adapter)
	workerA := notificationWorker(pool, publisher, "notification-worker-concurrent-a", func(error) bool { return true })
	workerB := notificationWorker(pool, publisher, "notification-worker-concurrent-b", func(error) bool { return true })

	type result struct {
		published int
		err error
	}
	done := make(chan result, 1)
	go func() {
		published, err := workerA.RunOnce(ctx)
		done <- result{published: published, err: err}
	}()
	select {
	case <-adapter.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	publishedB, errB := workerB.RunOnce(ctx)
	close(adapter.release)
	resultA := <-done
	if resultA.err != nil || resultA.published != 1 {
		t.Fatalf("worker A result: published=%d err=%v", resultA.published, resultA.err)
	}
	if errB != nil || publishedB != 0 {
		t.Fatalf("worker B must not claim the active lease: published=%d err=%v", publishedB, errB)
	}
	if got := adapter.calls.Load(); got != 1 {
		t.Fatalf("expected exactly one adapter call, got %d", got)
	}
}

func TestAggregateAndNotificationOutboxEventRollbackAtomically(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	if _, err := pool.Exec(ctx, "CREATE TABLE notification_aggregate_state (id text PRIMARY KEY, state text NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	notificationID := fmt.Sprintf("notice-rollback-%d", time.Now().UnixNano())
	data, err := json.Marshal(intentData{
		NotificationID: notificationID, RecipientID: "identity-1",
		MarketID: "DE", Locale: "de", Purpose: "service_updates",
		Class: outbox.NotificationTransactional,
		Payload: json.RawMessage(`{"template":"order-update"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	envelope := outbox.DomainEvent{
		ID: "event-" + notificationID, Type: EventTypeRequested, Version: 1,
		OccurredAt: time.Now().UTC(), TenantID: "tenant-1",
		Aggregate: outbox.EventAggregate{Type: "notification", ID: notificationID}, Data: data,
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO notification_aggregate_state(id,state) VALUES($1,$2)", notificationID, "pending"); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err = outbox.AppendDomainEvent(ctx, tx, envelope); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var aggregateCount, eventCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM notification_aggregate_state WHERE id=$1", notificationID).Scan(&aggregateCount); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE aggregate_id=$1", notificationID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if aggregateCount != 0 || eventCount != 0 {
		t.Fatalf("aggregate/outbox rollback was not atomic: aggregate=%d outbox=%d", aggregateCount, eventCount)
	}
}

type idempotentNotificationAdapter struct {
	mu sync.Mutex
	seen map[string]string
	sends int
	failAfterFirst bool
}

func (a *idempotentNotificationAdapter) Send(_ context.Context, notification outbox.Notification) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen == nil {
		a.seen = make(map[string]string)
	}
	payload := string(notification.Payload)
	if previous, ok := a.seen[notification.ID]; ok {
		if previous != payload {
			return errors.New("notification ID was reused with a different payload")
		}
		return nil
	}
	a.seen[notification.ID] = payload
	a.sends++
	if a.failAfterFirst {
		a.failAfterFirst = false
		return errors.New("delivery accepted but acknowledgement was lost")
	}
	return nil
}

func TestNotificationReplayUsesStableIDAndSuppressesDuplicateSideEffect(t *testing.T) {
	pool, ctx := newNotificationTestPool(t)
	eventID, event := appendNotificationEvent(t, ctx, pool, outbox.NotificationTransactional)
	adapter := &idempotentNotificationAdapter{failAfterFirst: true}
	publisher := transactionalPublisher(adapter)
	worker := notificationWorker(pool, publisher, "notification-worker-replay", func(error) bool { return true })

	first, err := worker.RunOnce(ctx)
	if err != nil || first != 0 {
		t.Fatalf("first delivery should be retried after lost acknowledgement: published=%d err=%v", first, err)
	}
	second, err := worker.RunOnce(ctx)
	if err != nil || second != 1 {
		t.Fatalf("replayed delivery should be acknowledged: published=%d err=%v", second, err)
	}
	if adapter.sends != 1 {
		t.Fatalf("replay repeated the external side effect: sends=%d", adapter.sends)
	}

	var envelope outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &envelope); err != nil {
		t.Fatal(err)
	}
	var data intentData
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatal(err)
	}
	data.Payload = json.RawMessage(`{"template":"different-content"}`)
	var marshalErr error
	envelope.Data, marshalErr = json.Marshal(data)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	event.Payload, marshalErr = json.Marshal(envelope)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	if err = publisher.Publish(ctx, event, fmt.Sprint(eventID)); err == nil {
		t.Fatal("same notification ID with changed payload must be rejected")
	}
	if adapter.sends != 1 {
		t.Fatalf("conflicting replay reached external side effect: sends=%d", adapter.sends)
	}
}
