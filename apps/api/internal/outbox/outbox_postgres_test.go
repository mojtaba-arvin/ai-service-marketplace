package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newOutboxPostgresPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to PostgreSQL: %v", err)
	}
	schema := fmt.Sprintf("outbox_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("create isolated schema: %v", err)
	}

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		t.Fatalf("parse PostgreSQL config: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		t.Fatalf("connect to isolated schema: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, cleanupErr := admin.Exec(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE"); cleanupErr != nil {
			t.Errorf("drop isolated schema %s: %v", schema, cleanupErr)
		}
		admin.Close()
	})

	for _, name := range []string{"001_walking_skeleton.sql", "019_outbox_delivery.sql"} {
		migration, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatalf("read migration %s: %v", name, readErr)
		}
		if _, migrationErr := pool.Exec(ctx, string(migration)); migrationErr != nil {
			t.Fatalf("apply migration %s: %v", name, migrationErr)
		}
	}
	return pool
}

func appendPostgresTestEvent(t *testing.T, pool *pgxpool.Pool, aggregateID string) Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	event := DomainEvent{
		ID:        fmt.Sprintf("evt-%d", time.Now().UnixNano()),
		Type:      "order.created",
		Version:   1,
		OccurredAt: time.Now().UTC(),
		TenantID:  "tenant-outbox-test",
		Aggregate: EventAggregate{Type: "order", ID: aggregateID},
		Data:      json.RawMessage("{\"status\":\"requested\"}"),
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin event transaction: %v", err)
	}
	id, err := AppendDomainEvent(ctx, tx, event)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append canonical event: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit canonical event: %v", err)
	}
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal canonical event: %v", err)
	}
	return Event{
		ID: id, AggregateType: event.Aggregate.Type, AggregateID: event.Aggregate.ID,
		EventType: event.Type, Payload: payload,
	}
}

func TestOutboxPostgresAppendSharesAggregateTransaction(t *testing.T) {
	pool := newOutboxPostgresPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := pool.Exec(ctx, "CREATE TABLE outbox_test_aggregates (id text PRIMARY KEY, state text NOT NULL)"); err != nil {
		t.Fatalf("create aggregate fixture: %v", err)
	}

	rollbackID := "aggregate-rollback"
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO outbox_test_aggregates(id,state) VALUES($1,'created')", rollbackID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert aggregate: %v", err)
	}
	event := DomainEvent{
		ID: "evt-rollback", Type: "order.created", Version: 1,
		OccurredAt: time.Now().UTC(), TenantID: "tenant-outbox-test",
		Aggregate: EventAggregate{Type: "order", ID: rollbackID},
		Data: json.RawMessage("{\"status\":\"created\"}"),
	}
	if _, err := AppendDomainEvent(ctx, tx, event); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append event in aggregate transaction: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback aggregate transaction: %v", err)
	}

	var aggregateCount, eventCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_test_aggregates WHERE id=$1", rollbackID).Scan(&aggregateCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE aggregate_id=$1", rollbackID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if aggregateCount != 0 || eventCount != 0 {
		t.Fatalf("rollback left partial state: aggregates=%d events=%d", aggregateCount, eventCount)
	}

	commitID := "aggregate-commit"
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO outbox_test_aggregates(id,state) VALUES($1,'created')", commitID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert committed aggregate: %v", err)
	}
	event.ID = "evt-commit"
	event.Aggregate.ID = commitID
	if _, err := AppendDomainEvent(ctx, tx, event); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("append committed event: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit aggregate transaction: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_test_aggregates WHERE id=$1", commitID).Scan(&aggregateCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE aggregate_id=$1", commitID).Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if aggregateCount != 1 || eventCount != 1 {
		t.Fatalf("commit did not persist aggregate and event together: aggregates=%d events=%d", aggregateCount, eventCount)
	}
}

func TestOutboxPostgresClaimsAreExclusiveAndLeaseOwnersAreFenced(t *testing.T) {
	pool := newOutboxPostgresPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	event := appendPostgresTestEvent(t, pool, "aggregate-lease")
	repository := &Repository{DB: pool}

	first, err := repository.Claim(ctx, "worker-a", 1, time.Minute)
	if err != nil || len(first) != 1 || first[0].ID != event.ID {
		t.Fatalf("first worker claim: events=%v err=%v", first, err)
	}
	second, err := repository.Claim(ctx, "worker-b", 1, time.Minute)
	if err != nil || len(second) != 0 {
		t.Fatalf("competing worker claimed a live lease: events=%v err=%v", second, err)
	}
	if err := repository.MarkPublished(ctx, "worker-b", event.ID); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("non-owner acknowledgement should be fenced, got %v", err)
	}

	if _, err := pool.Exec(ctx, "UPDATE outbox_events SET locked_until=clock_timestamp()-interval '1 second' WHERE id=$1", event.ID); err != nil {
		t.Fatalf("expire lease fixture: %v", err)
	}
	reclaimed, err := repository.Claim(ctx, "worker-b", 1, time.Minute)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].ID != event.ID {
		t.Fatalf("expired lease was not reclaimed: events=%v err=%v", reclaimed, err)
	}
	if err := repository.MarkPublished(ctx, "worker-a", event.ID); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale owner acknowledgement should be fenced after reclaim, got %v", err)
	}
	if err := repository.MarkPublished(ctx, "worker-b", event.ID); err != nil {
		t.Fatalf("current owner acknowledgement: %v", err)
	}
	remaining, err := repository.Claim(ctx, "worker-c", 1, time.Minute)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("published event was claimable again: events=%v err=%v", remaining, err)
	}
}

func TestOutboxPostgresRetriesAreBoundedAndDeadLettered(t *testing.T) {
	pool := newOutboxPostgresPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	event := appendPostgresTestEvent(t, pool, "aggregate-retry")
	repository := &Repository{DB: pool}

	first, err := repository.Claim(ctx, "worker-a", 1, time.Minute)
	if err != nil || len(first) != 1 || first[0].ID != event.ID {
		t.Fatalf("first retry claim: events=%v err=%v", first, err)
	}
	if err := repository.MarkFailed(ctx, "worker-a", event.ID, 2, time.Now().Add(-time.Second), errors.New("temporary failure"), true); err != nil {
		t.Fatalf("record first retryable failure: %v", err)
	}
	second, err := repository.Claim(ctx, "worker-b", 1, time.Minute)
	if err != nil || len(second) != 1 || second[0].ID != event.ID {
		t.Fatalf("retry was not claimable after its scheduled time: events=%v err=%v", second, err)
	}
	if err := repository.MarkFailed(ctx, "worker-b", event.ID, 2, time.Now().Add(time.Hour), errors.New("attempt limit reached"), true); err != nil {
		t.Fatalf("record terminal retryable failure: %v", err)
	}

	var attempts int
	var deadLetteredAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT attempts,dead_lettered_at FROM outbox_events WHERE id=$1", event.ID).Scan(&attempts, &deadLetteredAt); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || deadLetteredAt == nil {
		t.Fatalf("retry limit did not dead-letter event: attempts=%d dead_lettered_at=%v", attempts, deadLetteredAt)
	}
	third, err := repository.Claim(ctx, "worker-c", 1, time.Minute)
	if err != nil || len(third) != 0 {
		t.Fatalf("dead-lettered event was claimable: events=%v err=%v", third, err)
	}
}

func TestOutboxPostgresConsumerRollsBackAndDeduplicatesEffects(t *testing.T) {
	pool := newOutboxPostgresPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	event := appendPostgresTestEvent(t, pool, "aggregate-consumer")
	if _, err := pool.Exec(ctx, "CREATE TABLE outbox_test_effects (event_id bigint PRIMARY KEY, value text NOT NULL)"); err != nil {
		t.Fatalf("create consumer effect fixture: %v", err)
	}

	handlerCalls := 0
	consumer := Consumer{
		DB: pool, Name: "outbox-postgres-test",
		Handler: func(_ context.Context, tx pgx.Tx, current Event) error {
			handlerCalls++
			if _, err := tx.Exec(ctx, "INSERT INTO outbox_test_effects(event_id,value) VALUES($1,'applied')", current.ID); err != nil {
				return err
			}
			if handlerCalls == 1 {
				return errors.New("simulated handler failure")
			}
			return nil
		},
	}

	if processed, err := consumer.Process(ctx, event); err == nil || processed {
		t.Fatalf("handler failure should roll back processing, processed=%v err=%v", processed, err)
	}
	var markers, effects int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processed_events WHERE consumer_name=$1 AND event_id=$2", consumer.Name, event.ID).Scan(&markers); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_test_effects WHERE event_id=$1", event.ID).Scan(&effects); err != nil {
		t.Fatal(err)
	}
	if markers != 0 || effects != 0 {
		t.Fatalf("failed handler left partial effects: markers=%d effects=%d", markers, effects)
	}

	processed, err := consumer.Process(ctx, event)
	if err != nil || !processed {
		t.Fatalf("retry after rollback did not process event: processed=%v err=%v", processed, err)
	}
	processed, err = consumer.Process(ctx, event)
	if err != nil || processed {
		t.Fatalf("duplicate delivery should be a no-op: processed=%v err=%v", processed, err)
	}
	if handlerCalls != 2 {
		t.Fatalf("duplicate delivery invoked handler again: calls=%d", handlerCalls)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processed_events WHERE consumer_name=$1 AND event_id=$2", consumer.Name, event.ID).Scan(&markers); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_test_effects WHERE event_id=$1", event.ID).Scan(&effects); err != nil {
		t.Fatal(err)
	}
	if markers != 1 || effects != 1 {
		t.Fatalf("successful retry did not commit marker and effect once: markers=%d effects=%d", markers, effects)
	}
}

func TestOutboxPostgresWorkerRetriesWithStableEventID(t *testing.T) {
	pool := newOutboxPostgresPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	event := appendPostgresTestEvent(t, pool, "aggregate-worker")

	var idempotencyKeys []string
	publisher := PublishFunc(func(_ context.Context, current Event, key string) error {
		if current.ID != event.ID {
			t.Errorf("publisher received event %d, want %d", current.ID, event.ID)
		}
		idempotencyKeys = append(idempotencyKeys, key)
		if len(idempotencyKeys) == 1 {
			return errors.New("temporary sink failure")
		}
		return nil
	})
	worker := Worker{
		Repository: &Repository{DB: pool}, Publisher: publisher, WorkerID: "outbox-test-worker",
		BatchSize: 1, Lease: time.Minute, MaxAttempts: 2,
		BaseBackoff: time.Second, MaxBackoff: 5 * time.Second,
		Retryable: func(error) bool { return true },
	}

	published, err := worker.RunOnce(ctx)
	if err != nil || published != 0 {
		t.Fatalf("first worker attempt: published=%d err=%v", published, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE outbox_events SET next_attempt_at=clock_timestamp()-interval '1 second' WHERE id=$1", event.ID); err != nil {
		t.Fatalf("make retry due: %v", err)
	}
	published, err = worker.RunOnce(ctx)
	if err != nil || published != 1 {
		t.Fatalf("successful retry: published=%d err=%v", published, err)
	}
	if len(idempotencyKeys) != 2 || idempotencyKeys[0] != fmt.Sprint(event.ID) || idempotencyKeys[1] != idempotencyKeys[0] {
		t.Fatalf("publication did not preserve stable event ID: keys=%v event_id=%d", idempotencyKeys, event.ID)
	}
	var publishedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT published_at FROM outbox_events WHERE id=$1", event.ID).Scan(&publishedAt); err != nil {
		t.Fatal(err)
	}
	if publishedAt == nil {
		t.Fatal("successful retry did not acknowledge the event")
	}
}
