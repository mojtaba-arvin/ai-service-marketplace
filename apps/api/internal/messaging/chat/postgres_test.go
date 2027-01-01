package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

type supportGrantBackedResolver struct {
	scope OrderChatScope
}

func (r supportGrantBackedResolver) ResolveOrderChatScope(ctx context.Context, tx pgx.Tx, principal Principal, orderID string) (OrderChatScope, error) {
	scope := r.scope
	if tx == nil || scope.TenantID != principal.TenantID || scope.OrderID != orderID ||
		scope.SupportIdentityID != principal.IdentityID || scope.SupportAccessGrantID == "" {
		return OrderChatScope{}, ErrChatForbidden
	}
	var active bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM order_chat_support_access
			WHERE id=$1 AND tenant_id=$2 AND order_id=$3
			  AND support_identity_id=$4
			  AND revoked_at IS NULL
			  AND expires_at > transaction_timestamp()
			  AND EXISTS (
				  SELECT 1 FROM support_agents
				  WHERE tenant_id=$2 AND identity_id=$4 AND active
			  )
			  AND EXISTS (
				  SELECT 1 FROM support_agent_action_grants
				  WHERE tenant_id=$2 AND identity_id=$4 AND action='support:order_chat:read'
			  )
			  AND EXISTS (
				  SELECT 1 FROM support_agent_action_grants
				  WHERE tenant_id=$2 AND identity_id=$4 AND action='support:order_chat:send'
			  )
		)
	`, scope.SupportAccessGrantID, principal.TenantID, orderID, principal.IdentityID).Scan(&active); err != nil || !active {
		return OrderChatScope{}, ErrChatForbidden
	}
	scope.ActorRole = "support"
	return scope, nil
}

func newChatPostgresPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("create admin PostgreSQL pool: %v", err)
	}
	if err := admin.Ping(ctx); err != nil {
		admin.Close()
		t.Fatalf("ping PostgreSQL: %v", err)
	}
	schema := fmt.Sprintf("order_chat_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatalf("create isolated schema: %v", err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("parse PostgreSQL URL: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("create schema-scoped pool: %v", err)
	}
	if _, err := pool.Exec(ctx, "CREATE TABLE phone_identities (id text PRIMARY KEY)"); err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("create identity fixture: %v", err)
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "100_order_chat_messages.sql"))
	if err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("read order chat migration: %v", err)
	}
	if _, err := pool.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol); err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("apply order chat migration: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE orders (id text NOT NULL, tenant_id text NOT NULL, PRIMARY KEY (tenant_id,id))`,
		`CREATE TABLE identity_memberships (tenant_id text NOT NULL, identity_id text NOT NULL, role text NOT NULL, status text NOT NULL)`,
		`CREATE TABLE support_agents (tenant_id text NOT NULL, identity_id text NOT NULL, active boolean NOT NULL)`,
		`CREATE TABLE support_agent_action_grants (tenant_id text NOT NULL, identity_id text NOT NULL, action text NOT NULL, revoked_at timestamptz)`,
		`CREATE TABLE support_agent_permission_events (action text NOT NULL)`,
		`CREATE TABLE operator_action_grants (tenant_id text NOT NULL, identity_id text NOT NULL, action text NOT NULL, revoked_at timestamptz)`,
		`CREATE TABLE operator_permission_events (action text NOT NULL)`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			admin.Close()
			t.Fatalf("create support authorization fixture: %v", err)
		}
	}
	supportMigration, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "101_order_chat_support_access.sql"))
	if err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("read order chat support access migration: %v", err)
	}
	if _, err := pool.Exec(ctx, string(supportMigration), pgx.QueryExecModeSimpleProtocol); err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("apply order chat support access migration: %v", err)
	}
	rateLimitMigration, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "102_order_chat_rate_limits.sql"))
	if err != nil { t.Fatalf("read order chat rate-limit migration: %v", err) }
	if _, err := pool.Exec(ctx, string(rateLimitMigration), pgx.QueryExecModeSimpleProtocol); err != nil { t.Fatalf("apply order chat rate-limit migration: %v", err) }
	retentionMigration, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", "103_order_chat_retention_cleanup_runs.sql"))
	if err != nil { t.Fatalf("read order chat retention cleanup migration: %v", err) }
	if _, err := pool.Exec(ctx, string(retentionMigration), pgx.QueryExecModeSimpleProtocol); err != nil { t.Fatalf("apply order chat retention cleanup migration: %v", err) }
	if _, err := pool.Exec(ctx, `
		CREATE TABLE outbox_events (
			id bigserial PRIMARY KEY,
			aggregate_type text NOT NULL,
			aggregate_id text NOT NULL,
			event_type text NOT NULL,
			payload jsonb NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now(),
			published_at timestamptz
		)
	`); err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("create outbox fixture: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO phone_identities (id) VALUES ('customer-1'),('professional-1'),('support-1'),('operator-1')"); err != nil {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatalf("insert identity fixtures: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, _ = admin.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	return pool
}

func postgresChatService(t *testing.T, pool *pgxpool.Pool) (*Service, *PostgresStore, Principal) {
	t.Helper()
	store, err := NewPostgresStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true, URL: true})
	if err != nil {
		t.Fatal(err)
	}
	resolver := fakeOrderResolver{scope: OrderChatScope{
		TenantID:               "tenant-1",
		OrderID:                "order-1",
		CustomerIdentityID:     "customer-1",
		ProfessionalIdentityID: "professional-1",
		StateVersion:           "order-state-v7",
		CanRead:                true,
		CanSend:                true,
	}}
	service, err := NewService(store, resolver, filter, RetentionPolicy{
		Version:  "retention-test-v1",
		Duration: 24 * time.Hour,
	}, RateLimitPolicy{
		Send: OperationRateLimit{Limit: 100, Window: time.Minute},
		Read: OperationRateLimit{Limit: 300, Window: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	principal := Principal{TenantID: "tenant-1", IdentityID: "customer-1"}
	return service, store, principal
}

func TestPostgresStorePersistsIdempotentlyAndPaginatesHistory(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, _, principal := postgresChatService(t, pool)
	ctx := context.Background()

	first, replayed, err := service.Send(ctx, principal, "order-1", "client-msg-pg-0001", "hello")
	if err != nil {
		t.Fatalf("first send: %v", err)
	}
	if replayed {
		t.Fatal("first send unexpectedly replayed")
	}
	var emptyReasons int
	if err := pool.QueryRow(ctx, "SELECT cardinality(redaction_reasons) FROM order_chat_messages WHERE id=$1", first.ID).Scan(&emptyReasons); err != nil {
		t.Fatal(err)
	}
	if emptyReasons != 0 {
		t.Fatalf("unredacted message reason count = %d, want empty array", emptyReasons)
	}
	replay, replayed, err := service.Send(ctx, principal, "order-1", "client-msg-pg-0001", "hello")
	if err != nil {
		t.Fatalf("same-payload replay: %v", err)
	}
	if !replayed || replay.ID != first.ID {
		t.Fatalf("replay = (%v,%s), want same message %s", replayed, replay.ID, first.ID)
	}
	if _, _, err := service.Send(ctx, principal, "order-1", "client-msg-pg-0001", "different"); err != ErrChatIdempotencyConflict {
		t.Fatalf("changed-payload replay error = %v, want idempotency conflict", err)
	}
	second, _, err := service.Send(ctx, principal, "order-1", "client-msg-pg-0002", "second message")
	if err != nil {
		t.Fatalf("second message: %v", err)
	}

	page, err := service.List(ctx, principal, "order-1", "", 1)
	if err != nil {
		t.Fatalf("first history page: %v", err)
	}
	if len(page.Messages) != 1 || page.NextCursor == "" {
		t.Fatalf("first history page = %+v, want one message and next cursor", page)
	}
	next, err := service.List(ctx, principal, "order-1", page.NextCursor, 1)
	if err != nil {
		t.Fatalf("second history page: %v", err)
	}
	if len(next.Messages) != 1 || next.NextCursor != "" {
		t.Fatalf("second history page = %+v, want one message and no cursor", next)
	}
	streamPage, err := service.ListAfter(ctx, principal, "order-1", CursorForMessage(first), 10)
	if err != nil {
		t.Fatalf("SSE reconnect page: %v", err)
	}
	if len(streamPage.Messages) != 1 || streamPage.Messages[0].ID != second.ID {
		t.Fatalf("SSE reconnect page = %+v, want the message after first cursor", streamPage)
	}

	var messageCount, auditCount, outboxCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM order_chat_messages").Scan(&messageCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM order_chat_audit_events").Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE event_type='order.chat.message.created'").Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if messageCount != 2 || auditCount != 7 || outboxCount != 2 {
		t.Fatalf("stored message/audit/outbox counts = %d/%d/%d, want 2/7/2", messageCount, auditCount, outboxCount)
	}
	var rawEvent []byte
	if err := pool.QueryRow(ctx, "SELECT payload FROM outbox_events WHERE event_type='order.chat.message.created' ORDER BY id LIMIT 1").Scan(&rawEvent); err != nil {
		t.Fatal(err)
	}
	var event outbox.DomainEvent
	if err := json.Unmarshal(rawEvent, &event); err != nil {
		t.Fatalf("decode outbox event: %v", err)
	}
	if err := outbox.ValidateDomainEvent(event); err != nil {
		t.Fatalf("outbox event violates canonical envelope: %v", err)
	}
	if event.Type != "order.chat.message.created" || event.Version != 1 || event.TenantID != principal.TenantID ||
		event.Aggregate.Type != "order" || event.Aggregate.ID != "order-1" {
		t.Fatalf("unexpected chat outbox envelope: %+v", event)
	}
	if strings.Contains(string(event.Data), "\"body\"") || strings.Contains(string(event.Data), "customer@example.com") {
		t.Fatalf("outbox event leaked message body or raw contact: %s", event.Data)
	}
}

func TestPostgresStoreSerializesConcurrentIdempotentSends(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, _, principal := postgresChatService(t, pool)
	ctx := context.Background()

	const attempts = 8
	type result struct {
		message  Message
		replayed bool
		err      error
	}
	results := make(chan result, attempts)
	var wait sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			message, replayed, err := service.Send(ctx, principal, "order-1", "client-msg-race-0001", "same payload")
			results <- result{message: message, replayed: replayed, err: err}
		}()
	}
	wait.Wait()
	close(results)

	var messageID string
	replayCount := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent send failed: %v", result.err)
		}
		if messageID == "" {
			messageID = result.message.ID
		}
		if result.message.ID != messageID {
			t.Fatalf("concurrent sends returned different message IDs: %s and %s", messageID, result.message.ID)
		}
		if result.replayed {
			replayCount++
		}
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM order_chat_messages").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 || replayCount != attempts-1 {
		t.Fatalf("stored messages/replays = %d/%d, want 1/%d", count, replayCount, attempts-1)
	}
}

func TestPostgresStoreProtectsMessagesAndAppendOnlyAudit(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, _, principal := postgresChatService(t, pool)
	ctx := context.Background()
	message, _, err := service.Send(ctx, principal, "order-1", "client-msg-audit-0001", "hello")
	if err != nil {
		t.Fatalf("send message: %v", err)
	}

	if _, err := pool.Exec(ctx, "UPDATE order_chat_messages SET body='changed' WHERE id=$1", message.ID); err == nil {
		t.Fatal("message update unexpectedly succeeded")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM order_chat_messages WHERE id=$1", message.ID); err == nil {
		t.Fatal("message deletion unexpectedly succeeded without retention cleanup context")
	}
	if _, err := pool.Exec(ctx, "TRUNCATE order_chat_messages"); err == nil {
		t.Fatal("message truncate unexpectedly succeeded")
	}
	if _, err := pool.Exec(ctx, "UPDATE order_chat_audit_events SET outcome='changed' WHERE order_id='order-1'"); err == nil {
		t.Fatal("audit update unexpectedly succeeded")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM order_chat_audit_events WHERE order_id='order-1'"); err == nil {
		t.Fatal("audit deletion unexpectedly succeeded")
	}
	if _, err := pool.Exec(ctx, "TRUNCATE order_chat_audit_events"); err == nil {
		t.Fatal("audit truncate unexpectedly succeeded")
	}
}

func TestPostgresStoreSupportActorRequiresGlobalAndOrderScopedGrants(t *testing.T) {
	pool := newChatPostgresPool(t)
	ctx := context.Background()
	grantID := "0123456789abcdef0123456789abcdef"
	expiresAt := time.Now().UTC().Add(time.Hour)

	if _, err := pool.Exec(ctx, "INSERT INTO orders(id,tenant_id) VALUES('order-1','tenant-1')"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO identity_memberships(tenant_id,identity_id,role,status) VALUES
		 ('tenant-1','support-1','support','active'),
		 ('tenant-1','operator-1','operator','active')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO support_agents(tenant_id,identity_id,active) VALUES('tenant-1','support-1',true)"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO support_agent_action_grants(tenant_id,identity_id,action) VALUES
		 ('tenant-1','support-1','support:order_chat:read'),
		 ('tenant-1','support-1','support:order_chat:send')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO operator_action_grants(tenant_id,identity_id,action) VALUES('tenant-1','operator-1','order_chat:support:grant')"); err != nil {
		t.Fatal(err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"app.order_chat_support_access_write":       "enabled",
		"app.order_chat_support_access_tenant_id":   "tenant-1",
		"app.order_chat_support_access_actor_id":    "operator-1",
	} {
		if _, err := tx.Exec(ctx, "SELECT set_config($1,$2,true)", key, value); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	idempotencyHash := strings.Repeat("a", 64)
	fingerprint := strings.Repeat("b", 64)
	if _, err := tx.Exec(ctx, `
		INSERT INTO order_chat_support_access(
			id,tenant_id,order_id,support_identity_id,granted_by_identity_id,
			access_level,reason_code,expires_at,idempotency_key_hash,request_fingerprint
		) VALUES($1,'tenant-1','order-1','support-1','operator-1','read_send',
		         'support_case_investigation',$2,$3,$4)
	`, grantID, expiresAt, idempotencyHash, fingerprint); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert explicit support grant: %v", err)
	}
	for key, value := range map[string]string{
		"app.order_chat_support_access_audit_write": "enabled",
	} {
		if _, err := tx.Exec(ctx, "SELECT set_config($1,$2,true)", key, value); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO order_chat_support_access_events(
			grant_id,tenant_id,order_id,support_identity_id,actor_identity_id,
			action,reason_code,access_level,expires_at,idempotency_key_hash,request_fingerprint
		) VALUES($1,'tenant-1','order-1','support-1','operator-1','grant',
		         'support_case_investigation','read_send',$2,$3,$4)
	`, grantID, expiresAt, idempotencyHash, fingerprint); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert support grant audit: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	store, err := NewPostgresStore(pool)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true, URL: true})
	if err != nil {
		t.Fatal(err)
	}
	resolver := supportGrantBackedResolver{scope: OrderChatScope{
		TenantID: "tenant-1", OrderID: "order-1",
		CustomerIdentityID: "customer-1", ProfessionalIdentityID: "professional-1",
		SupportIdentityID: "support-1", SupportAccessGrantID: grantID,
		StateVersion: "accepted:1", CanRead: true, CanSend: true,
	}}
	service, err := NewService(store, resolver, filter, RetentionPolicy{Version: "retention-test-v1", Duration: time.Hour}, RateLimitPolicy{Send: OperationRateLimit{Limit: 100, Window: time.Minute}, Read: OperationRateLimit{Limit: 1, Window: time.Hour}})
	if err != nil {
		t.Fatal(err)
	}
	principal := Principal{TenantID: "tenant-1", IdentityID: "support-1"}
	message, replayed, err := service.Send(ctx, principal, "order-1", "support-message-0001", "support response")
	if err != nil || replayed {
		t.Fatalf("support send = (%+v,%v,%v)", message, replayed, err)
	}
	if message.SenderRole != "support" || message.SupportAccessGrantID != grantID {
		t.Fatalf("support message provenance = %+v", message)
	}
	page, err := service.List(ctx, principal, "order-1", "", 10)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].SenderRole != "support" {
		t.Fatalf("support history = (%+v,%v)", page, err)
	}
	_, err = service.List(ctx, principal, "order-1", "", 10)
	var supportRateLimit *RateLimitError
	if !errors.As(err, &supportRateLimit) || supportRateLimit.RetryAfterSeconds() < 1 || supportRateLimit.RetryAfterSeconds() > 3600 {
		t.Fatalf("second Support history read error = %v, want bounded Support identity rate limit", err)
	}
	participantResolver := fakeOrderResolver{scope: OrderChatScope{
		TenantID: "tenant-1", OrderID: "order-1",
		CustomerIdentityID: "customer-1", ProfessionalIdentityID: "professional-1",
		StateVersion: "accepted:1", CanRead: true, CanSend: true,
	}}
	participantService, err := NewService(store, participantResolver, filter, RetentionPolicy{Version: "retention-test-v1", Duration: time.Hour}, RateLimitPolicy{
		Send: OperationRateLimit{Limit: 100, Window: time.Minute},
		Read: OperationRateLimit{Limit: 1, Window: time.Hour},
	})
	if err != nil { t.Fatal(err) }
	for _, identityID := range []string{"customer-1", "professional-1"} {
		participantPage, participantErr := participantService.List(ctx, Principal{TenantID: "tenant-1", IdentityID: identityID}, "order-1", "", 10)
		if participantErr != nil || len(participantPage.Messages) != 1 {
			t.Fatalf("%s history read was coupled to Support quota: page=%+v err=%v", identityID, participantPage, participantErr)
		}
	}
	var actorRole, persistedGrantID string
	if err := pool.QueryRow(ctx, `
		SELECT actor_role,support_access_grant_id
		FROM order_chat_audit_events
		WHERE actor_identity_id='support-1' AND action='message_send'
		ORDER BY event_id DESC LIMIT 1
	`).Scan(&actorRole, &persistedGrantID); err != nil {
		t.Fatal(err)
	}
	if actorRole != "support" || persistedGrantID != grantID {
		t.Fatalf("support audit provenance=(%s,%s)", actorRole, persistedGrantID)
	}
	var rawEvent []byte
	if err := pool.QueryRow(ctx, "SELECT payload FROM outbox_events WHERE event_type='order.chat.message.created' ORDER BY id DESC LIMIT 1").Scan(&rawEvent); err != nil {
		t.Fatal(err)
	}
	var event outbox.DomainEvent
	if err := json.Unmarshal(rawEvent, &event); err != nil {
		t.Fatal(err)
	}
	var eventData map[string]any
	if err := json.Unmarshal(event.Data, &eventData); err != nil {
		t.Fatal(err)
	}
	if eventData["sender_role"] != "support" || strings.Contains(string(event.Data), "support response") || strings.Contains(string(event.Data), "\"body\"") {
		t.Fatalf("support outbox event is not metadata-only or lacks actor role: %s", event.Data)
	}

	revokeTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"app.order_chat_support_access_revoke":       "enabled",
		"app.order_chat_support_access_tenant_id":    "tenant-1",
		"app.order_chat_support_access_actor_id":     "operator-1",
	} {
		if _, err := revokeTx.Exec(ctx, "SELECT set_config($1,$2,true)", key, value); err != nil {
			_ = revokeTx.Rollback(ctx)
			t.Fatal(err)
		}
	}
	revokeHash := strings.Repeat("c", 64)
	revokeFingerprint := strings.Repeat("d", 64)
	if _, err := revokeTx.Exec(ctx, `
		UPDATE order_chat_support_access
		SET revoked_at=transaction_timestamp(),revoked_by_identity_id='operator-1',
		    revoke_reason_code='support_case_closed',revoke_idempotency_key_hash=$2,
		    revoke_request_fingerprint=$3
		WHERE id=$1
	`, grantID, revokeHash, revokeFingerprint); err != nil {
		_ = revokeTx.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := revokeTx.Exec(ctx, "SELECT set_config('app.order_chat_support_access_audit_write','enabled',true)"); err != nil {
		_ = revokeTx.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := revokeTx.Exec(ctx, `
		INSERT INTO order_chat_support_access_events(
			grant_id,tenant_id,order_id,support_identity_id,actor_identity_id,
			action,reason_code,access_level,expires_at,idempotency_key_hash,request_fingerprint
		) VALUES($1,'tenant-1','order-1','support-1','operator-1','revoke',
		         'support_case_closed','read_send',$2,$3,$4)
	`, grantID, expiresAt, revokeHash, revokeFingerprint); err != nil {
		_ = revokeTx.Rollback(ctx)
		t.Fatal(err)
	}
	if err := revokeTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := service.List(ctx, principal, "order-1", "", 10); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("support history after grant revocation error=%v, want ErrChatForbidden before rate limiting", err)
	}
	if _, _, err := service.Send(ctx, principal, "order-1", "support-message-0002", "after revoke"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("support send after grant revocation error=%v, want ErrChatForbidden", err)
	}
	rows, err := pool.Query(ctx, "SELECT identity_id,request_count FROM order_chat_rate_limits WHERE tenant_id='tenant-1' AND order_id='order-1' AND operation='read'")
	if err != nil { t.Fatal(err) }
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var identityID string
		var requestCount int
		if err := rows.Scan(&identityID, &requestCount); err != nil { t.Fatal(err) }
		counts[identityID] = requestCount
	}
	if err := rows.Err(); err != nil { t.Fatal(err) }
	if len(counts) != 3 || counts["support-1"] != 1 || counts["customer-1"] != 1 || counts["professional-1"] != 1 {
		t.Fatalf("per-identity read counters = %v, want Support, Customer and Professional each at one", counts)
	}
}


func TestPostgresChatRateLimitIsAtomicAndDoesNotChargeIdempotentReplays(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, store, principal := postgresChatService(t, pool)
	service.rateLimits = RateLimitPolicy{Send: OperationRateLimit{Limit: 3, Window: time.Minute}, Read: OperationRateLimit{Limit: 1, Window: time.Minute}}
	ctx := context.Background()
	if _, _, err := service.Send(ctx, Principal{TenantID: principal.TenantID, IdentityID: "unknown-actor"}, "order-1", "denied-send-0001", "denied"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("unauthorized send error = %v, want forbidden", err)
	}
	first, replayed, err := service.Send(ctx, principal, "order-1", "limited-send-0001", "first")
	if err != nil || replayed { t.Fatalf("first send = (%+v,%v,%v)", first, replayed, err) }
	if _, replayed, err = service.Send(ctx, principal, "order-1", "limited-send-0001", "first"); err != nil || !replayed {
		t.Fatalf("idempotent replay = (%v,%v)", replayed, err)
	}
	var successes, limited int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			id := fmt.Sprintf("parallel-send-%04d", index)
			_, _, sendErr := service.Send(ctx, principal, "order-1", id, "parallel")
			mu.Lock()
			defer mu.Unlock()
			if sendErr == nil { successes++; return }
			var rateErr *RateLimitError
			if errors.As(sendErr, &rateErr) { limited++; return }
			t.Errorf("concurrent send error = %v", sendErr)
		}(i)
	}
	wg.Wait()
	if successes != 2 || limited != 8 { t.Fatalf("concurrent send outcomes = success:%d limited:%d, want 2 and 8", successes, limited) }
	if _, err := service.List(ctx, principal, "order-1", "", 10); err != nil { t.Fatalf("first history read: %v", err) }
	_, err = service.List(ctx, principal, "order-1", "", 10)
	var rateErr *RateLimitError
	if !errors.As(err, &rateErr) || rateErr.RetryAfterSeconds() < 1 || rateErr.RetryAfterSeconds() > 60 { t.Fatalf("second history read error = %v, want bounded rate-limit retry", err) }
	if _, err := service.ListAfter(ctx, principal, "order-1", CursorForMessage(first), 10); !errors.As(err, &rateErr) {
		t.Fatalf("SSE/history poll should share the read quota, got %v", err)
	}

	// A professional identity, a different order, and a different tenant each
	// receive independent counters even when they share the same database.
	professional := Principal{TenantID: "tenant-1", IdentityID: "professional-1"}
	if _, _, err := service.Send(ctx, professional, "order-1", "professional-send-0001", "professional"); err != nil {
		t.Fatalf("professional quota was coupled to customer quota: %v", err)
	}
	orderResolver := fakeOrderResolver{scope: OrderChatScope{
		TenantID: "tenant-1", OrderID: "order-2", CustomerIdentityID: "customer-1",
		ProfessionalIdentityID: "professional-1", StateVersion: "order-state-v2", CanRead: true, CanSend: true,
	}}
	orderService, err := NewService(store, orderResolver, service.filter, service.retention, service.rateLimits)
	if err != nil { t.Fatal(err) }
	if _, _, err := orderService.Send(ctx, principal, "order-2", "other-order-send-0001", "other order"); err != nil {
		t.Fatalf("order quota was coupled to order-1: %v", err)
	}
	tenantResolver := fakeOrderResolver{scope: OrderChatScope{
		TenantID: "tenant-2", OrderID: "order-1", CustomerIdentityID: "customer-1",
		ProfessionalIdentityID: "professional-1", StateVersion: "tenant-state-v1", CanRead: true, CanSend: true,
	}}
	tenantService, err := NewService(store, tenantResolver, service.filter, service.retention, service.rateLimits)
	if err != nil { t.Fatal(err) }
	tenantPrincipal := Principal{TenantID: "tenant-2", IdentityID: "customer-1"}
	if _, _, err := tenantService.Send(ctx, tenantPrincipal, "order-1", "other-tenant-send-0001", "other tenant"); err != nil {
		t.Fatalf("tenant quota was coupled to tenant-1: %v", err)
	}
}


func TestPostgresChatRateLimitRollsBackWhenMessageTransactionFails(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, _, principal := postgresChatService(t, pool)
	service.rateLimits = RateLimitPolicy{Send: OperationRateLimit{Limit: 1, Window: time.Minute}, Read: OperationRateLimit{Limit: 10, Window: time.Minute}}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION fail_order_chat_outbox_for_test() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected order chat outbox failure'; END; $$
		;
		CREATE TRIGGER fail_order_chat_outbox_for_test
		BEFORE INSERT ON outbox_events
		FOR EACH ROW EXECUTE FUNCTION fail_order_chat_outbox_for_test()
	`, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("install outbox failure trigger: %v", err)
	}
	if _, _, err := service.Send(ctx, principal, "order-1", "rollback-send-0001", "first attempt"); err == nil || !strings.Contains(err.Error(), "injected order chat outbox failure") {
		t.Fatalf("send error = %v, want injected outbox failure", err)
	}
	if _, err := pool.Exec(ctx, `
		DROP TRIGGER fail_order_chat_outbox_for_test ON outbox_events;
		DROP FUNCTION fail_order_chat_outbox_for_test()
	`, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("remove outbox failure trigger: %v", err)
	}
	if _, replayed, err := service.Send(ctx, principal, "order-1", "rollback-send-0002", "retry after rollback"); err != nil || replayed {
		t.Fatalf("send after transaction rollback = (replayed:%v, err:%v), want a fresh successful send", replayed, err)
	}
}


func TestPostgresChatRateLimitReclaimsExpiredRowsInBoundedCleanup(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, _, principal := postgresChatService(t, pool)
	service.rateLimits = RateLimitPolicy{Send: OperationRateLimit{Limit: 1, Window: time.Minute}, Read: OperationRateLimit{Limit: 10, Window: time.Minute}}
	ctx := context.Background()
	if _, _, err := service.Send(ctx, principal, "order-1", "expiry-send-0001", "first"); err != nil {
		t.Fatalf("first send: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE order_chat_rate_limits
		SET window_started_at=window_started_at-interval '2 minutes',
		    expires_at=clock_timestamp()-interval '1 second'
		WHERE tenant_id=$1 AND order_id=$2 AND identity_id=$3 AND operation='send'
	`, principal.TenantID, "order-1", principal.IdentityID); err != nil {
		t.Fatalf("expire prior counter row: %v", err)
	}
	if _, _, err := service.Send(ctx, principal, "order-1", "expiry-send-0002", "second"); err != nil {
		t.Fatalf("send after expired counter: %v", err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM order_chat_rate_limits
		WHERE tenant_id=$1 AND order_id=$2 AND identity_id=$3 AND operation='send'
	`, principal.TenantID, "order-1", principal.IdentityID).Scan(&rows); err != nil {
		t.Fatalf("count remaining counter rows: %v", err)
	}
	if rows != 1 { t.Fatalf("remaining counter rows = %d, want one current window after bounded reclamation", rows) }
}


func TestPostgresChatRetentionCleanupDryRunPolicyBatchAndEvidence(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, store, principal := postgresChatService(t, pool)
	service.retention.Duration = 100 * time.Millisecond
	var expiredIDs []string
	for i := 1; i <= 3; i++ {
		message, replayed, err := service.Send(context.Background(), principal, "order-1", fmt.Sprintf("cleanup-expired-%04d", i), "expired message body")
		if err != nil || replayed { t.Fatalf("create expired message %d: replayed=%v err=%v", i, replayed, err) }
		expiredIDs = append(expiredIDs, message.ID)
	}
	service.retention.Duration = 24 * time.Hour
	unexpired, replayed, err := service.Send(context.Background(), principal, "order-1", "cleanup-unexpired-0001", "unexpired message body")
	if err != nil || replayed { t.Fatalf("create unexpired message: replayed=%v err=%v", replayed, err) }
	time.Sleep(150 * time.Millisecond)

	var auditBefore, outboxBefore int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_audit_events").Scan(&auditBefore); err != nil { t.Fatal(err) }
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM outbox_events").Scan(&outboxBefore); err != nil { t.Fatal(err) }
	if auditBefore != 4 || outboxBefore != 4 { t.Fatalf("evidence before cleanup audit=%d outbox=%d, want 4 each", auditBefore, outboxBefore) }

	// The existing database guard rejects direct deletion without the
	// transaction-local cleanup context.
	if _, err := pool.Exec(context.Background(), "DELETE FROM order_chat_messages WHERE id=$1", expiredIDs[0]); err == nil {
		t.Fatal("ordinary application path deleted an order chat message")
	}
	wrongPolicy, err := store.CleanupExpiredMessages(context.Background(), []string{"unapproved-policy-v9"}, 2, false)
	if err != nil { t.Fatalf("wrong-policy cleanup: %v", err) }
	if wrongPolicy.Deleted != 0 || wrongPolicy.Eligible != 0 || wrongPolicy.HasMore {
		t.Fatalf("wrong policy cleanup summary = %+v, want zero candidates", wrongPolicy)
	}

	dryRun, err := store.CleanupExpiredMessages(context.Background(), []string{"retention-test-v1"}, 2, true)
	if err != nil { t.Fatalf("dry-run cleanup: %v", err) }
	if dryRun.Eligible != 2 || dryRun.Deleted != 0 || !dryRun.HasMore || !dryRun.DryRun || len(dryRun.PolicyVersions) != 1 || dryRun.PolicyVersions[0] != "retention-test-v1" {
		t.Fatalf("dry-run summary = %+v, want two eligible, zero deleted, more=true and policy evidence", dryRun)
	}
	var messageCount int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_messages").Scan(&messageCount); err != nil { t.Fatal(err) }
	if messageCount != 4 { t.Fatalf("dry-run changed messages: count=%d, want 4", messageCount) }

	first, err := store.CleanupExpiredMessages(context.Background(), []string{"retention-test-v1"}, 2, false)
	if err != nil { t.Fatalf("first cleanup batch: %v", err) }
	if first.Eligible != 2 || first.Deleted != 2 || !first.HasMore || first.DryRun {
		t.Fatalf("first cleanup summary = %+v, want deleted=2 has_more=true", first)
	}
	second, err := store.CleanupExpiredMessages(context.Background(), []string{"retention-test-v1"}, 2, false)
	if err != nil { t.Fatalf("second cleanup batch: %v", err) }
	if second.Eligible != 1 || second.Deleted != 1 || second.HasMore {
		t.Fatalf("second cleanup summary = %+v, want deleted=1 has_more=false", second)
	}
	retry, err := store.CleanupExpiredMessages(context.Background(), []string{"retention-test-v1"}, 2, false)
	if err != nil { t.Fatalf("idempotent empty retry: %v", err) }
	if retry.Eligible != 0 || retry.Deleted != 0 || retry.HasMore {
		t.Fatalf("empty retry summary = %+v, want zero counts", retry)
	}

	for _, id := range expiredIDs {
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_messages WHERE id=$1", id).Scan(&messageCount); err != nil { t.Fatal(err) }
		if messageCount != 0 { t.Fatalf("expired message %s remains after cleanup", id) }
	}
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_messages WHERE id=$1", unexpired.ID).Scan(&messageCount); err != nil { t.Fatal(err) }
	if messageCount != 1 { t.Fatalf("unexpired message was removed: count=%d", messageCount) }

	var auditAfter, outboxAfter, runCount int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_audit_events").Scan(&auditAfter); err != nil { t.Fatal(err) }
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM outbox_events").Scan(&outboxAfter); err != nil { t.Fatal(err) }
	if auditAfter != auditBefore || outboxAfter != outboxBefore {
		t.Fatalf("cleanup altered append-only evidence: audit %d->%d, outbox %d->%d", auditBefore, auditAfter, outboxBefore, outboxAfter)
	}
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_retention_cleanup_runs").Scan(&runCount); err != nil { t.Fatal(err) }
	if runCount != 5 { t.Fatalf("cleanup run evidence count=%d, want 5", runCount) }
	var runID string
	if err := pool.QueryRow(context.Background(), "SELECT run_id FROM order_chat_retention_cleanup_runs ORDER BY created_at DESC LIMIT 1").Scan(&runID); err != nil { t.Fatal(err) }
	if _, err := pool.Exec(context.Background(), "UPDATE order_chat_retention_cleanup_runs SET has_more=true WHERE run_id=$1", runID); err == nil {
		t.Fatal("cleanup run evidence allowed UPDATE")
	}
	if _, err := pool.Exec(context.Background(), "DELETE FROM order_chat_retention_cleanup_runs WHERE run_id=$1", runID); err == nil {
		t.Fatal("cleanup run evidence allowed DELETE")
	}
	if _, err := pool.Exec(context.Background(), "TRUNCATE order_chat_retention_cleanup_runs"); err == nil {
		t.Fatal("cleanup run evidence allowed TRUNCATE")
	}
}

func TestPostgresChatRetentionCleanupConcurrentWorkersUseDisjointRows(t *testing.T) {
	pool := newChatPostgresPool(t)
	service, store, principal := postgresChatService(t, pool)
	service.retention.Duration = 100 * time.Millisecond
	for i := 1; i <= 4; i++ {
		if _, replayed, err := service.Send(context.Background(), principal, "order-1", fmt.Sprintf("cleanup-concurrent-%04d", i), "expired concurrent message"); err != nil || replayed {
			t.Fatalf("create concurrent expired message %d: replayed=%v err=%v", i, replayed, err)
		}
	}
	time.Sleep(150 * time.Millisecond)

	var mu sync.Mutex
	var deleted int
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			summary, err := store.CleanupExpiredMessages(context.Background(), []string{"retention-test-v1"}, 2, false)
			if err != nil { t.Errorf("concurrent cleanup: %v", err); return }
			mu.Lock()
			deleted += summary.Deleted
			mu.Unlock()
		}()
	}
	wg.Wait()
	if deleted != 4 { t.Fatalf("concurrent workers deleted=%d, want 4 disjoint messages", deleted) }
	var remaining int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM order_chat_messages").Scan(&remaining); err != nil { t.Fatal(err) }
	if remaining != 0 { t.Fatalf("messages remain after concurrent cleanup: %d", remaining) }
}

func TestPostgresChatRetentionCleanupRejectsInvalidPolicyAndBatch(t *testing.T) {
	pool := newChatPostgresPool(t)
	_, store, _ := postgresChatService(t, pool)
	for _, versions := range [][]string{nil, []string{}, []string{"", "v1"}, []string{"v1", "v1"}} {
		if _, err := store.CleanupExpiredMessages(context.Background(), versions, 1, true); !errors.Is(err, ErrInvalidOrderChatRetentionCleanup) {
			t.Fatalf("invalid policy versions %v error=%v, want ErrInvalidOrderChatRetentionCleanup", versions, err)
		}
	}
	for _, limit := range []int{0, 501} {
		if _, err := store.CleanupExpiredMessages(context.Background(), []string{"retention-test-v1"}, limit, true); !errors.Is(err, ErrInvalidOrderChatRetentionCleanup) {
			t.Fatalf("invalid batch limit %d error=%v, want ErrInvalidOrderChatRetentionCleanup", limit, err)
		}
	}
}
