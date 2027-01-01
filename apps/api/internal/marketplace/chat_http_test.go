package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
)

type chatHTTPResolver struct {
	tenantID, orderID, customerID, professionalID, supportID, supportGrantID string
	canRead, canSend                                                         bool
}

func (r chatHTTPResolver) ResolveOrderChatScope(_ context.Context, _ pgx.Tx, principal chat.Principal, orderID string) (chat.OrderChatScope, error) {
	if principal.TenantID != r.tenantID || orderID != r.orderID {
		return chat.OrderChatScope{}, chat.ErrChatForbidden
	}
	scope := chat.OrderChatScope{
		TenantID: r.tenantID, OrderID: r.orderID,
		CustomerIdentityID: r.customerID, ProfessionalIdentityID: r.professionalID,
		SupportIdentityID: r.supportID, SupportAccessGrantID: r.supportGrantID,
		StateVersion: "accepted:12", CanRead: r.canRead, CanSend: r.canSend,
	}
	switch principal.IdentityID {
	case r.customerID:
		scope.ActorRole = string(RoleCustomer)
	case r.professionalID:
		scope.ActorRole = string(RoleProfessional)
	case r.supportID:
		scope.ActorRole = string(RoleSupport)
	default:
		return chat.OrderChatScope{}, chat.ErrChatForbidden
	}
	return scope, nil
}


func validHTTPTestChatScope(principal chat.Principal, orderID string, scope chat.OrderChatScope) bool {
	if !scope.CanRead || scope.TenantID != principal.TenantID || scope.OrderID != orderID ||
		scope.StateVersion == "" || scope.CustomerIdentityID == "" || scope.ProfessionalIdentityID == "" {
		return false
	}
	switch scope.ActorRole {
	case string(RoleCustomer):
		return scope.CustomerIdentityID == principal.IdentityID && scope.SupportIdentityID == "" && scope.SupportAccessGrantID == ""
	case string(RoleProfessional):
		return scope.ProfessionalIdentityID == principal.IdentityID && scope.SupportIdentityID == "" && scope.SupportAccessGrantID == ""
	case string(RoleSupport):
		return scope.SupportIdentityID == principal.IdentityID && scope.SupportAccessGrantID != ""
	default:
		return false
	}
}

type chatHTTPStore struct {
	mu       sync.Mutex
	messages []chat.Message
}

func (s *chatHTTPStore) CreateMessage(ctx context.Context, principal chat.Principal, orderID string, resolver chat.OrderScopeResolver, message chat.Message) (chat.Message, bool, error) {
	scope, err := resolver.ResolveOrderChatScope(ctx, nil, principal, orderID)
	if err != nil || !validHTTPTestChatScope(principal, orderID, scope) || !scope.CanSend {
		return chat.Message{}, false, chat.ErrChatForbidden
	}
	message.TenantID, message.OrderID = scope.TenantID, scope.OrderID
	message.OrderStateVersion, message.SenderRole = scope.StateVersion, scope.ActorRole
	message.SupportAccessGrantID = scope.SupportAccessGrantID
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.messages {
		if existing.TenantID == message.TenantID && existing.OrderID == message.OrderID &&
			existing.SenderIdentityID == message.SenderIdentityID && existing.ClientMessageID == message.ClientMessageID {
			if existing.PayloadSHA256 != message.PayloadSHA256 {
				return chat.Message{}, false, chat.ErrChatIdempotencyConflict
			}
			return existing, true, nil
		}
	}
	s.messages = append(s.messages, message)
	return message, false, nil
}

func (s *chatHTTPStore) ListMessages(ctx context.Context, principal chat.Principal, orderID string, resolver chat.OrderScopeResolver, cursor string, limit int, at time.Time) (chat.MessagePage, error) {
	scope, err := resolver.ResolveOrderChatScope(ctx, nil, principal, orderID)
	if err != nil || !validHTTPTestChatScope(principal, orderID, scope) {
		return chat.MessagePage{}, chat.ErrChatForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	messages := make([]chat.Message, 0)
	var cursorTime time.Time
	var cursorID string
	if cursor != "" {
		cursorTime, cursorID, err = parseTestChatCursor(cursor)
		if err != nil {
			return chat.MessagePage{}, chat.ErrChatCursorInvalid
		}
	}
	for _, message := range s.messages {
		if message.TenantID != principal.TenantID || message.OrderID != orderID || !message.ExpiresAt.After(at) {
			continue
		}
		if cursor != "" && !(message.CreatedAt.Before(cursorTime) || (message.CreatedAt.Equal(cursorTime) && message.ID < cursorID)) {
			continue
		}
		messages = append(messages, message)
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].ID > messages[j].ID
		}
		return messages[i].CreatedAt.After(messages[j].CreatedAt)
	})
	page := chat.MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.NextCursor = chat.CursorForMessage(page.Messages[len(page.Messages)-1])
	}
	return page, nil
}

func (s *chatHTTPStore) ListMessagesAfter(ctx context.Context, principal chat.Principal, orderID string, resolver chat.OrderScopeResolver, cursor string, limit int, at time.Time) (chat.MessagePage, error) {
	scope, err := resolver.ResolveOrderChatScope(ctx, nil, principal, orderID)
	if err != nil || !validHTTPTestChatScope(principal, orderID, scope) {
		return chat.MessagePage{}, chat.ErrChatForbidden
	}
	cursorTime, cursorID, err := parseTestChatCursor(cursor)
	if err != nil {
		return chat.MessagePage{}, chat.ErrChatCursorInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	messages := make([]chat.Message, 0)
	for _, message := range s.messages {
		if message.TenantID != principal.TenantID || message.OrderID != orderID || !message.ExpiresAt.After(at) {
			continue
		}
		if message.CreatedAt.After(cursorTime) || (message.CreatedAt.Equal(cursorTime) && message.ID > cursorID) {
			messages = append(messages, message)
		}
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].ID < messages[j].ID
		}
		return messages[i].CreatedAt.Before(messages[j].CreatedAt)
	})
	page := chat.MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.NextCursor = chat.CursorForMessage(page.Messages[len(page.Messages)-1])
	}
	return page, nil
}

func (s *chatHTTPStore) CreateMessageWithRateLimit(ctx context.Context, principal chat.Principal, orderID string, resolver chat.OrderScopeResolver, message chat.Message, _ chat.RateLimitPolicy) (chat.Message, bool, error) {
	return s.CreateMessage(ctx, principal, orderID, resolver, message)
}
func (s *chatHTTPStore) ListMessagesWithRateLimit(ctx context.Context, principal chat.Principal, orderID string, resolver chat.OrderScopeResolver, cursor string, limit int, at time.Time, _ chat.RateLimitPolicy) (chat.MessagePage, error) {
	return s.ListMessages(ctx, principal, orderID, resolver, cursor, limit, at)
}
func (s *chatHTTPStore) ListMessagesAfterWithRateLimit(ctx context.Context, principal chat.Principal, orderID string, resolver chat.OrderScopeResolver, cursor string, limit int, at time.Time, _ chat.RateLimitPolicy) (chat.MessagePage, error) {
	return s.ListMessagesAfter(ctx, principal, orderID, resolver, cursor, limit, at)
}

func parseTestChatCursor(cursor string) (time.Time, string, error) {
	// Use the service's exported cursor validation path through a syntactically
	// valid zero-duration page when decoding is not exported to this package.
	decoded, err := chat.DecodeCursor(cursor)
	if err != nil {
		return time.Time{}, "", err
	}
	return decoded.CreatedAt, decoded.ID, nil
}

func newChatHTTPTestHandler(t *testing.T, identityID string, resolver chat.OrderScopeResolver) (*Handler, *chatHTTPStore) {
	t.Helper()
	store := &chatHTTPStore{}
	filter, err := chat.NewContactFilter(chat.ContactFilterPolicy{Email: true, URL: true})
	if err != nil {
		t.Fatal(err)
	}
	service, err := chat.NewService(store, resolver, filter, chat.RetentionPolicy{Version: "test-retention-v1", Duration: 24 * time.Hour}, chat.RateLimitPolicy{
		Send: chat.OperationRateLimit{Limit: 100, Window: time.Minute},
		Read: chat.OperationRateLimit{Limit: 300, Window: time.Minute},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{
		Chat: service, TestMode: true, TestModeIdentityID: identityID,
		DefaultTenantID: "tenant-1",
	}, store
}

func TestOrderChatHTTPPostHistoryAndRejectsClientSelectedActor(t *testing.T) {
	resolver := chatHTTPResolver{
		tenantID: "tenant-1", orderID: "order-1", customerID: "customer-1",
		professionalID: "professional-1", canRead: true, canSend: true,
	}
	handler, _ := newChatHTTPTestHandler(t, "customer-1", resolver)

	request := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/chat/messages",
		strings.NewReader(`{"client_message_id":"client-message-123","body":"hello customer@example.com"}`))
	request.Header.Set("Authorization", "Bearer test-session")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("send status = %d, body=%s", response.Code, response.Body.String())
	}
	var sent struct {
		Message struct {
			ID         string `json:"id"`
			SenderRole string `json:"sender_role"`
			Body       string `json:"body"`
		} `json:"message"`
		Replayed bool `json:"replayed"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Message.SenderRole != "customer" || !strings.Contains(sent.Message.Body, "[contact details removed]") ||
		strings.Contains(sent.Message.Body, "customer@example.com") || sent.Replayed {
		t.Fatalf("unexpected send response: %+v", sent)
	}

	history := httptest.NewRequest(http.MethodGet, "/v1/orders/order-1/chat/messages", nil)
	history.Header.Set("Authorization", "Bearer test-session")
	historyResponse := httptest.NewRecorder()
	handler.ServeHTTP(historyResponse, history)
	if sent.Message.ID == "" || historyResponse.Code != http.StatusOK || !strings.Contains(historyResponse.Body.String(), sent.Message.ID) {
		t.Fatalf("history status/body = %d/%s", historyResponse.Code, historyResponse.Body.String())
	}

	spoof := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/chat/messages",
		strings.NewReader(`{"client_message_id":"client-message-124","body":"hello","sender_role":"professional"}`))
	spoof.Header.Set("Authorization", "Bearer test-session")
	spoofResponse := httptest.NewRecorder()
	handler.ServeHTTP(spoofResponse, spoof)
	if spoofResponse.Code != http.StatusBadRequest {
		t.Fatalf("client-selected sender role status = %d, want 400", spoofResponse.Code)
	}
}

func TestOrderChatHTTPEnforcesReadOnlyAndNonparticipantScopes(t *testing.T) {
	resolver := chatHTTPResolver{
		tenantID: "tenant-1", orderID: "order-1", customerID: "customer-1",
		professionalID: "professional-1", canRead: true, canSend: false,
	}
	handler, _ := newChatHTTPTestHandler(t, "customer-1", resolver)
	send := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/chat/messages",
		strings.NewReader(`{"client_message_id":"client-message-125","body":"hello"}`))
	send.Header.Set("Authorization", "Bearer test-session")
	sendResponse := httptest.NewRecorder()
	handler.ServeHTTP(sendResponse, send)
	if sendResponse.Code != http.StatusNotFound {
		t.Fatalf("resolved order send status = %d, want 404", sendResponse.Code)
	}

	nonParticipant, _ := newChatHTTPTestHandler(t, "outsider-1", chatHTTPResolver{
		tenantID: "tenant-1", orderID: "order-1", customerID: "customer-1",
		professionalID: "professional-1", canRead: true, canSend: true,
	})
	history := httptest.NewRequest(http.MethodGet, "/v1/orders/order-1/chat/messages", nil)
	history.Header.Set("Authorization", "Bearer test-session")
	historyResponse := httptest.NewRecorder()
	nonParticipant.ServeHTTP(historyResponse, history)
	if historyResponse.Code != http.StatusNotFound {
		t.Fatalf("nonparticipant history status = %d, want 404", historyResponse.Code)
	}
}

func TestOrderChatSSEReconnectUsesLastEventID(t *testing.T) {
	resolver := chatHTTPResolver{
		tenantID: "tenant-1", orderID: "order-1", customerID: "customer-1",
		professionalID: "professional-1", canRead: true, canSend: true,
	}
	handler, store := newChatHTTPTestHandler(t, "customer-1", resolver)
	now := time.Now().UTC()
	first := chat.Message{
		ID: "00000000000000000000000000000001", TenantID: "tenant-1", OrderID: "order-1",
		SenderIdentityID: "professional-1", SenderRole: "professional", Body: "first",
		CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour),
	}
	second := chat.Message{
		ID: "00000000000000000000000000000002", TenantID: "tenant-1", OrderID: "order-1",
		SenderIdentityID: "customer-1", SenderRole: "customer", Body: "second",
		CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	store.messages = []chat.Message{first, second}

	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodGet, "/v1/orders/order-1/chat/stream", nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer test-session")
	request.Header.Set("Last-Event-ID", chat.CursorForMessage(first))
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(response, request)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	body := response.Body.String()
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("SSE status/content-type = %d/%q body=%s", response.Code, response.Header().Get("Content-Type"), body)
	}
	if !strings.Contains(body, "event: order-chat-message") || !strings.Contains(body, "second") ||
		strings.Contains(body, "first") || !strings.Contains(body, "id: "+chat.CursorForMessage(second)) {
		t.Fatalf("SSE reconnect did not resume after Last-Event-ID: %s", body)
	}
}

func TestOrderChatScopeResolverPostgresDerivesParticipantAndLifecycleAccess(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("order_chat_scope_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
	})
	for _, statement := range []string{
		`CREATE TABLE orders (id text NOT NULL, tenant_id text NOT NULL, customer_id text NOT NULL, assigned_provider_id text NOT NULL, internal_state text NOT NULL, PRIMARY KEY (tenant_id,id))`,
		`CREATE TABLE provider_profiles (id text NOT NULL, tenant_id text NOT NULL, identity_id text NOT NULL, PRIMARY KEY (tenant_id,id))`,
		`CREATE TABLE order_lifecycle_audit (id bigserial PRIMARY KEY, tenant_id text NOT NULL, order_id text NOT NULL)`,
		`CREATE TABLE identity_memberships (id text PRIMARY KEY, identity_id text NOT NULL, tenant_id text NOT NULL, role text NOT NULL, status text NOT NULL)`,
		`CREATE TABLE support_agents (tenant_id text NOT NULL, identity_id text NOT NULL, active boolean NOT NULL, PRIMARY KEY (tenant_id,identity_id))`,
		`CREATE TABLE support_agent_action_grants (tenant_id text NOT NULL, identity_id text NOT NULL, action text NOT NULL, revoked_at timestamptz)`,
		`CREATE TABLE order_chat_support_access (id text PRIMARY KEY, tenant_id text NOT NULL, order_id text NOT NULL, support_identity_id text NOT NULL, access_level text NOT NULL, expires_at timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz)`,
	} {
		if _, err := pool.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(ctx, "INSERT INTO provider_profiles(id,tenant_id,identity_id) VALUES('provider-1','tenant-1','professional-1')"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO orders(id,tenant_id,customer_id,assigned_provider_id,internal_state)
		VALUES('order-1','tenant-1','customer-1','provider-1',$1)
	`, string(OrderLifecycleAccepted)); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO order_lifecycle_audit(tenant_id,order_id) VALUES('tenant-1','order-1')"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES
		 ('customer-membership','customer-1','tenant-1','customer','active'),
		 ('professional-membership','professional-1','tenant-1','professional','active')
	`); err != nil {
		t.Fatal(err)
	}
	resolver := OrderChatScopeResolver{}
	resolve := func(principal chat.Principal) (chat.OrderChatScope, error) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return chat.OrderChatScope{}, err
		}
		defer tx.Rollback(ctx)
		scope, err := resolver.ResolveOrderChatScope(ctx, tx, principal, "order-1")
		if err != nil {
			return chat.OrderChatScope{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return chat.OrderChatScope{}, err
		}
		return scope, nil
	}
	customerScope, err := resolve(chat.Principal{TenantID: "tenant-1", IdentityID: "customer-1"})
	if err != nil || customerScope.ActorRole != string(RoleCustomer) || !customerScope.CanRead || !customerScope.CanSend {
		t.Fatalf("customer scope = %+v, err=%v", customerScope, err)
	}
	professionalScope, err := resolve(chat.Principal{TenantID: "tenant-1", IdentityID: "professional-1"})
	if err != nil || professionalScope.ActorRole != string(RoleProfessional) || !professionalScope.CanRead || !professionalScope.CanSend {
		t.Fatalf("professional scope = %+v, err=%v", professionalScope, err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO identity_memberships(id,tenant_id,identity_id,role,status) VALUES('membership-support-1','tenant-1','support-1','support','active')"); err != nil {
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
	grantID := "0123456789abcdef0123456789abcdef"
	if _, err := pool.Exec(ctx, `
		INSERT INTO order_chat_support_access(id,tenant_id,order_id,support_identity_id,access_level,expires_at)
		VALUES($1,'tenant-1','order-1','support-1','read_send',now()+interval '1 hour')
	`, grantID); err != nil {
		t.Fatal(err)
	}
	supportPrincipal := chat.Principal{TenantID: "tenant-1", IdentityID: "support-1"}
	supportScope, err := resolve(supportPrincipal)
	if err != nil || supportScope.ActorRole != string(RoleSupport) ||
		supportScope.SupportIdentityID != "support-1" || supportScope.SupportAccessGrantID != grantID ||
		!supportScope.CanRead || !supportScope.CanSend {
		t.Fatalf("support read_send scope = %+v, err=%v", supportScope, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE order_chat_support_access SET access_level='read' WHERE id=$1", grantID); err != nil {
		t.Fatal(err)
	}
	supportScope, err = resolve(supportPrincipal)
	if err != nil || !supportScope.CanRead || supportScope.CanSend {
		t.Fatalf("support read-only scope = %+v, err=%v", supportScope, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE order_chat_support_access SET access_level='read_send' WHERE id=$1", grantID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agent_action_grants SET revoked_at=now() WHERE tenant_id='tenant-1' AND identity_id='support-1' AND action='support:order_chat:send'"); err != nil {
		t.Fatal(err)
	}
	supportScope, err = resolve(supportPrincipal)
	if err != nil || !supportScope.CanRead || supportScope.CanSend {
		t.Fatalf("support without global send action = %+v, err=%v", supportScope, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agent_action_grants SET revoked_at=NULL WHERE tenant_id='tenant-1' AND identity_id='support-1' AND action='support:order_chat:send'"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agent_action_grants SET revoked_at=now() WHERE tenant_id='tenant-1' AND identity_id='support-1' AND action='support:order_chat:read'"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(supportPrincipal); !errors.Is(err, ErrForbidden) {
		t.Fatalf("support without global read action error=%v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agent_action_grants SET revoked_at=NULL WHERE tenant_id='tenant-1' AND identity_id='support-1' AND action='support:order_chat:read'"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE order_chat_support_access SET expires_at=now()-interval '1 second' WHERE id=$1", grantID); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(supportPrincipal); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expired support grant error=%v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE order_chat_support_access SET expires_at=now()+interval '1 hour', revoked_at=now() WHERE id=$1", grantID); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(supportPrincipal); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked support grant error=%v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE order_chat_support_access SET revoked_at=NULL WHERE id=$1", grantID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agents SET active=false WHERE tenant_id='tenant-1' AND identity_id='support-1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(supportPrincipal); !errors.Is(err, ErrForbidden) {
		t.Fatalf("inactive support agent error=%v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE support_agents SET active=true WHERE tenant_id='tenant-1' AND identity_id='support-1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(chat.Principal{TenantID: "other-tenant", IdentityID: "support-1"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-tenant support scope error=%v, want forbidden", err)
	}
	if _, err := resolve(chat.Principal{TenantID: "tenant-1", IdentityID: "outsider"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("nonparticipant scope error = %v, want forbidden", err)
	}

	if _, err := pool.Exec(ctx, "UPDATE orders SET internal_state=$1 WHERE id='order-1'", string(OrderLifecycleResolved)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO order_lifecycle_audit(tenant_id,order_id) VALUES('tenant-1','order-1')"); err != nil {
		t.Fatal(err)
	}
	resolvedScope, err := resolve(chat.Principal{TenantID: "tenant-1", IdentityID: "customer-1"})
	if err != nil || !resolvedScope.CanRead || resolvedScope.CanSend {
		t.Fatalf("resolved order scope = %+v, err=%v; want read-only", resolvedScope, err)
	}
	resolvedSupportScope, err := resolve(supportPrincipal)
	if err != nil || !resolvedSupportScope.CanRead || resolvedSupportScope.CanSend {
		t.Fatalf("resolved support order scope = %+v, err=%v; want read-only", resolvedSupportScope, err)
	}

	if _, err := pool.Exec(ctx, "UPDATE orders SET internal_state=$1 WHERE id='order-1'", string(OrderLifecycleCancelledCustomer)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO order_lifecycle_audit(tenant_id,order_id) VALUES('tenant-1','order-1')"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(chat.Principal{TenantID: "tenant-1", IdentityID: "customer-1"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cancelled order scope error = %v, want forbidden", err)
	}
	if _, err := resolve(supportPrincipal); !errors.Is(err, ErrForbidden) {
		t.Fatalf("support bypassed cancelled order lifecycle: %v", err)
	}

	if _, err := pool.Exec(ctx, "UPDATE orders SET internal_state=$1 WHERE id='order-1'", string(OrderLifecycleAccepted)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE identity_memberships SET status='revoked' WHERE id='professional-membership'"); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(chat.Principal{TenantID: "tenant-1", IdentityID: "customer-1"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("inactive participant membership error = %v, want forbidden", err)
	}
	if _, err := resolve(supportPrincipal); !errors.Is(err, ErrForbidden) {
		t.Fatalf("support bypassed inactive order participant membership: %v", err)
	}
}

func TestOrderChatHTTPSupportRequiresExplicitGrantAndRespectsReadOnlyScope(t *testing.T) {
	supportID := "support-1"
	grantID := "0123456789abcdef0123456789abcdef"
	resolver := chatHTTPResolver{
		tenantID: "tenant-1", orderID: "order-1",
		customerID: "customer-1", professionalID: "professional-1",
		supportID: supportID, supportGrantID: grantID,
		canRead: true, canSend: false,
	}
	handler, store := newChatHTTPTestHandler(t, supportID, resolver)

	historyRequest := httptest.NewRequest(http.MethodGet, "/v1/orders/order-1/chat/messages", nil)
	historyRequest.Header.Set("Authorization", "Bearer test-session")
	history := httptest.NewRecorder()
	handler.ServeHTTP(history, historyRequest)
	if history.Code != http.StatusOK {
		t.Fatalf("support read-only history status=%d body=%s", history.Code, history.Body.String())
	}

	sendBody := `{"client_message_id":"support-msg-0001","body":"support response"}`
	sendRequest := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/chat/messages", strings.NewReader(sendBody))
	sendRequest.Header.Set("Authorization", "Bearer test-session")
	send := httptest.NewRecorder()
	handler.ServeHTTP(send, sendRequest)
	if send.Code != http.StatusNotFound {
		t.Fatalf("read-only support send status=%d body=%s; want denied", send.Code, send.Body.String())
	}
	if len(store.messages) != 0 {
		t.Fatalf("read-only support send persisted messages: %+v", store.messages)
	}

	resolver.canSend = true
	handler, store = newChatHTTPTestHandler(t, supportID, resolver)
	sendRequest = httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/chat/messages", strings.NewReader(sendBody))
	sendRequest.Header.Set("Authorization", "Bearer test-session")
	send = httptest.NewRecorder()
	handler.ServeHTTP(send, sendRequest)
	if send.Code != http.StatusCreated {
		t.Fatalf("read_send support status=%d body=%s", send.Code, send.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(send.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	message, ok := response["message"].(map[string]any)
	if !ok || message["sender_role"] != "support" {
		t.Fatalf("support actor role missing from response: %#v", response)
	}
	if len(store.messages) != 1 || store.messages[0].SupportAccessGrantID != grantID {
		t.Fatalf("support grant provenance not persisted in test store: %+v", store.messages)
	}

	resolver.supportGrantID = ""
	handler, _ = newChatHTTPTestHandler(t, supportID, resolver)
	deniedRequest := httptest.NewRequest(http.MethodGet, "/v1/orders/order-1/chat/messages", nil)
	deniedRequest.Header.Set("Authorization", "Bearer test-session")
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, deniedRequest)
	if denied.Code != http.StatusNotFound {
		t.Fatalf("support without order grant status=%d body=%s; want denied", denied.Code, denied.Body.String())
	}
}


func TestOrderChatHTTPRateLimitErrorUsesStable429AndRetryAfter(t *testing.T) {
	response := httptest.NewRecorder()
	writeOrderChatError(response, &chat.RateLimitError{RetryAfter: 1500 * time.Millisecond})
	if response.Code != http.StatusTooManyRequests { t.Fatalf("rate-limit status = %d, want 429", response.Code) }
	if response.Header().Get("Retry-After") != "2" { t.Fatalf("Retry-After = %q, want 2", response.Header().Get("Retry-After")) }
}
