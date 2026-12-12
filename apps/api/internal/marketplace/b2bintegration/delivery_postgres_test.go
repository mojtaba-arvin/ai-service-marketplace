package b2bintegration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newDeliveryPostgresFixture(t *testing.T) (*pgxpool.Pool, context.Context, string, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schemaID, err := newDeliveryID()
	if err != nil {
		t.Fatal(err)
	}
	schema := "b2b_delivery_test_" + schemaID
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ddl := `
		CREATE TABLE phone_identities(id text PRIMARY KEY);
		CREATE TABLE operator_action_grants(
			id text PRIMARY KEY, identity_id text NOT NULL, tenant_id text NOT NULL,
			action text NOT NULL, revoked_at timestamptz
		);
		CREATE TABLE operator_permission_events(id text PRIMARY KEY, action text NOT NULL);
		CREATE TABLE identity_memberships(
			id text PRIMARY KEY, identity_id text NOT NULL, tenant_id text NOT NULL,
			role text NOT NULL, status text NOT NULL
		);
	`
	if _, err = pool.Exec(ctx, ddl, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("create fixture schema: %v", err)
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "059_b2b_webhook_delivery.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("apply migration 059: %v", err)
	}
	tenantID := "tenant-" + schemaID
	actorID := "operator-" + schemaID
	if _, err = pool.Exec(ctx, "INSERT INTO phone_identities(id) VALUES($1)", actorID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES($1,$2,$3,'operator','active')", "membership-"+schemaID, actorID, tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO operator_action_grants(id,identity_id,tenant_id,action) VALUES($1,$2,$3,'b2b:webhooks:manage')", "grant-"+schemaID, actorID, tenantID); err != nil {
		t.Fatal(err)
	}
	return pool, ctx, tenantID, actorID
}

func TestPostgresDeliveryRepositoryLeaseReplayAndTenantIsolation(t *testing.T) {
	pool, ctx, tenantID, actorID := newDeliveryPostgresFixture(t)
	repo := PostgresDeliveryRepository{DB: pool}
	subscriptionID := "subscription-1"
	if _, err := pool.Exec(ctx, `
		INSERT INTO b2b_webhook_subscriptions(id,tenant_id,endpoint)
		VALUES($1,$2,'https://receiver.example.test/webhook')
	`, subscriptionID, tenantID); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"event_id":"evt-1","type":"order.scheduled","data":{"order_id":"order-1"}}`)
	deliveryID := "delivery-1"
	if _, err := pool.Exec(ctx, `
		INSERT INTO b2b_webhook_deliveries
			(id,tenant_id,subscription_id,event_id,event_type,schema_version,payload,state)
		VALUES($1,$2,$3,'evt-1','order.scheduled','v1',$4,'pending')
	`, deliveryID, tenantID, subscriptionID, payload); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	claimed, err := repo.ClaimDue(ctx, now, now.Add(5*time.Minute), 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim due delivery: rows=%d err=%v", len(claimed), err)
	}
	if claimed[0].LeaseToken == "" || claimed[0].State != "leased" || claimed[0].TotalAttempts != 0 {
		t.Fatalf("claim did not persist a fresh lease: %+v", claimed[0])
	}
	if _, err = repo.ClaimDue(ctx, now, now.Add(5*time.Minute), 10); err != nil {
		t.Fatal(err)
	} else if rows, claimErr := repo.ClaimDue(ctx, now, now.Add(5*time.Minute), 10); claimErr != nil || len(rows) != 0 {
		t.Fatalf("leased delivery was claimed twice: rows=%d err=%v", len(rows), claimErr)
	}
	wrongLease := claimed[0]
	wrongLease.LeaseToken = "not-the-current-lease"
	attempt := Attempt{Number: 1, StartedAt: now, FinishedAt: now.Add(time.Second), HTTPStatus: 202, Category: "delivered", SecretVersion: "v1"}
	if err = repo.MarkDelivered(ctx, wrongLease, attempt); err == nil {
		t.Fatal("transition with a stale lease token unexpectedly succeeded")
	}
	if err = repo.MarkDelivered(ctx, claimed[0], attempt); err != nil {
		t.Fatalf("mark delivery successful: %v", err)
	}
	var state string
	var attemptCount int
	if err = pool.QueryRow(ctx, "SELECT state FROM b2b_webhook_deliveries WHERE id=$1", deliveryID).Scan(&state); err != nil || state != "delivered" {
		t.Fatalf("delivery state not committed: state=%s err=%v", state, err)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM b2b_webhook_delivery_attempts WHERE delivery_id=$1", deliveryID).Scan(&attemptCount); err != nil || attemptCount != 1 {
		t.Fatalf("attempt evidence not committed atomically: count=%d err=%v", attemptCount, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE b2b_webhook_delivery_attempts SET category='tampered' WHERE delivery_id=$1", deliveryID); err == nil {
		t.Fatal("attempt evidence update unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE b2b_webhook_delivery_attempts"); err == nil {
		t.Fatal("attempt evidence truncate unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, "UPDATE b2b_webhook_deliveries SET payload='tampered' WHERE id=$1", deliveryID); err == nil {
		t.Fatal("delivery payload mutation unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, "UPDATE b2b_webhook_deliveries SET state='pending' WHERE id=$1", deliveryID); err == nil {
		t.Fatal("terminal delivery state transition unexpectedly succeeded")
	}
	if _, err = pool.Exec(ctx, "UPDATE b2b_webhook_deliveries SET total_attempts=0 WHERE id=$1", deliveryID); err == nil {
		t.Fatal("lifetime attempt counter rollback unexpectedly succeeded")
	}
	attemptID, err := newDeliveryID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO b2b_webhook_delivery_attempts
			(id,tenant_id,delivery_id,attempt_number,started_at,finished_at,category)
		VALUES($1,$2,$3,2,$4,$4,'forged')
	`, attemptID, tenantID, deliveryID, now); err == nil {
		t.Fatal("attempt evidence without an active lease unexpectedly succeeded")
	}
	if _, err = repo.GetSubscription(ctx, "another-tenant", subscriptionID); err == nil {
		t.Fatal("cross-tenant subscription lookup unexpectedly succeeded")
	}

	replayID := "delivery-replay"
	if _, err = pool.Exec(ctx, `
		INSERT INTO b2b_webhook_deliveries
			(id,tenant_id,subscription_id,event_id,event_type,schema_version,payload,state,attempts_since_replay,total_attempts)
		VALUES($1,$2,$3,'evt-replay','order.scheduled','v1',$4,'dead_letter',3,8)
	`, replayID, tenantID, subscriptionID, payload); err != nil {
		t.Fatal(err)
	}
	if err = repo.Replay(ctx, tenantID, actorID, replayID, "receiver remediated", now); err != nil {
		t.Fatalf("authorized dead-letter replay: %v", err)
	}
	var attemptsSinceReplay, totalAttempts int
	if err = pool.QueryRow(ctx, "SELECT state,attempts_since_replay,total_attempts FROM b2b_webhook_deliveries WHERE id=$1", replayID).Scan(&state, &attemptsSinceReplay, &totalAttempts); err != nil {
		t.Fatal(err)
	}
	if state != "pending" || attemptsSinceReplay != 0 || totalAttempts != 8 {
		t.Fatalf("replay reset lifetime history or failed to reset retry budget: state=%s retry=%d lifetime=%d", state, attemptsSinceReplay, totalAttempts)
	}
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM b2b_webhook_delivery_replay_events WHERE delivery_id=$1", replayID).Scan(&attemptCount); err != nil || attemptCount != 1 {
		t.Fatalf("replay audit missing: count=%d err=%v", attemptCount, err)
	}

	claims := PostgresEventClaimStore{DB: pool}
	expires := now.Add(24 * time.Hour)
	first, err := claims.Claim(ctx, tenantID, "evt-receiver-1", expires)
	if err != nil || !first {
		t.Fatalf("first receiver claim should be acquired: claimed=%v err=%v", first, err)
	}
	second, err := claims.Claim(ctx, tenantID, "evt-receiver-1", expires)
	if err != nil || second {
		t.Fatalf("duplicate receiver claim should be rejected: claimed=%v err=%v", second, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE b2b_webhook_receiver_event_claims SET expires_at=$1 WHERE tenant_id=$2 AND event_id=$3", now.Add(-time.Second), tenantID, "evt-receiver-1"); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := claims.Claim(ctx, tenantID, "evt-receiver-1", expires.Add(time.Hour))
	if err != nil || !reclaimed {
		t.Fatalf("expired receiver claim should be reclaimable: claimed=%v err=%v", reclaimed, err)
	}
}
