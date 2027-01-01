package chat

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type fakeOrderResolver struct {
	scope OrderChatScope
	err   error
}

func (f fakeOrderResolver) ResolveOrderChatScope(_ context.Context, _ pgx.Tx, principal Principal, orderID string) (OrderChatScope, error) {
	if f.err != nil {
		return OrderChatScope{}, f.err
	}
	scope := f.scope
	if scope.OrderID != orderID || scope.TenantID != principal.TenantID {
		return OrderChatScope{}, ErrChatForbidden
	}
	switch principal.IdentityID {
	case scope.CustomerIdentityID:
		scope.ActorRole = "customer"
	case scope.ProfessionalIdentityID:
		scope.ActorRole = "professional"
	case scope.SupportIdentityID:
		if scope.SupportAccessGrantID == "" {
			return OrderChatScope{}, ErrChatForbidden
		}
		scope.ActorRole = "support"
	default:
		return OrderChatScope{}, ErrChatForbidden
	}
	return scope, nil
}

type fakeStore struct {
	mu       sync.Mutex
	messages map[string]Message
	audits   []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{messages: make(map[string]Message)}
}

func messageKey(tenantID, orderID, senderID, clientMessageID string) string {
	return strings.Join([]string{tenantID, orderID, senderID, clientMessageID}, "|")
}

func (f *fakeStore) CreateMessage(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message) (Message, bool, error) {
	scope, err := resolver.ResolveOrderChatScope(ctx, nil, principal, orderID)
	if err != nil || validateOrderChatScope(principal, orderID, scope) != nil || !scope.CanSend {
		return Message{}, false, ErrChatForbidden
	}
	message.TenantID = scope.TenantID
	message.OrderID = scope.OrderID
	message.OrderStateVersion = scope.StateVersion
	message.SenderIdentityID = principal.IdentityID
	message.SenderRole = scope.ActorRole
	message.SupportAccessGrantID = scope.SupportAccessGrantID

	f.mu.Lock()
	defer f.mu.Unlock()
	key := messageKey(message.TenantID, message.OrderID, message.SenderIdentityID, message.ClientMessageID)
	if existing, ok := f.messages[key]; ok {
		if existing.PayloadSHA256 != message.PayloadSHA256 {
			f.audits = append(f.audits, "message_send:conflict")
			return Message{}, false, ErrChatIdempotencyConflict
		}
		f.audits = append(f.audits, "message_send:replayed")
		return existing, true, nil
	}
	f.messages[key] = message
	outcome := "accepted"
	if message.ContactRedacted {
		outcome = "redacted"
	}
	f.audits = append(f.audits, "message_send:"+outcome)
	return message, false, nil
}

func (f *fakeStore) ListMessages(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time) (MessagePage, error) {
	scope, err := resolver.ResolveOrderChatScope(ctx, nil, principal, orderID)
	if err != nil || validateOrderChatScope(principal, orderID, scope) != nil {
		return MessagePage{}, ErrChatForbidden
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var cursorTime time.Time
	var cursorID string
	if cursor != "" {
		cursorTime, cursorID, err = decodeCursor(cursor)
		if err != nil {
			return MessagePage{}, err
		}
	}
	messages := make([]Message, 0)
	for _, message := range f.messages {
		if message.TenantID != scope.TenantID || message.OrderID != scope.OrderID || !message.ExpiresAt.After(at) {
			continue
		}
		if cursor != "" && !(message.CreatedAt.Before(cursorTime) ||
			(message.CreatedAt.Equal(cursorTime) && message.ID < cursorID)) {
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
	page := MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.NextCursor = encodeCursor(page.Messages[len(page.Messages)-1])
	}
	f.audits = append(f.audits, "message_history_read:success")
	return page, nil
}

func (f *fakeStore) ListMessagesAfter(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time) (MessagePage, error) {
	scope, err := resolver.ResolveOrderChatScope(ctx, nil, principal, orderID)
	if err != nil || validateOrderChatScope(principal, orderID, scope) != nil {
		return MessagePage{}, ErrChatForbidden
	}
	cursorTime, cursorID, err := decodeCursor(cursor)
	if err != nil {
		return MessagePage{}, ErrChatCursorInvalid
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	messages := make([]Message, 0)
	for _, message := range f.messages {
		if message.TenantID != scope.TenantID || message.OrderID != scope.OrderID || !message.ExpiresAt.After(at) {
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
	page := MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.NextCursor = encodeCursor(page.Messages[len(page.Messages)-1])
	}
	f.audits = append(f.audits, "message_history_read:realtime_poll")
	return page, nil
}

func (f *fakeStore) CreateMessageWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message, _ RateLimitPolicy) (Message, bool, error) {
	return f.CreateMessage(ctx, principal, orderID, resolver, message)
}
func (f *fakeStore) ListMessagesWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, _ RateLimitPolicy) (MessagePage, error) {
	return f.ListMessages(ctx, principal, orderID, resolver, cursor, limit, at)
}
func (f *fakeStore) ListMessagesAfterWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, _ RateLimitPolicy) (MessagePage, error) {
	return f.ListMessagesAfter(ctx, principal, orderID, resolver, cursor, limit, at)
}

func testService(t *testing.T) (*Service, *fakeStore, Principal, *time.Time) {
	t.Helper()
	now := time.Date(2027, time.January, 1, 10, 0, 0, 0, time.UTC)
	current := now
	store := newFakeStore()
	resolver := fakeOrderResolver{scope: OrderChatScope{
		TenantID:               "tenant-1",
		OrderID:                "order-1",
		CustomerIdentityID:     "customer-1",
		ProfessionalIdentityID: "professional-1",
		StateVersion:           "order-state-v4",
		CanRead:                true,
		CanSend:                true,
	}}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true, URL: true})
	if err != nil {
		t.Fatalf("create explicit contact filter: %v", err)
	}
	service, err := NewService(store, resolver, filter, RetentionPolicy{
		Version:  "retention-test-v1",
		Duration: 24 * time.Hour,
	}, RateLimitPolicy{
		Send: OperationRateLimit{Limit: 100, Window: time.Minute},
		Read: OperationRateLimit{Limit: 300, Window: time.Minute},
	})
	if err != nil {
		t.Fatalf("create chat service: %v", err)
	}
	service.now = func() time.Time { return current }
	principal := Principal{TenantID: "tenant-1", IdentityID: "customer-1"}
	return service, store, principal, &current
}

func TestNewServiceRequiresExplicitContactAndRetentionPolicy(t *testing.T) {
	store := newFakeStore()
	resolver := fakeOrderResolver{scope: OrderChatScope{CanRead: true, CanSend: true}}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(store, resolver, nil, RetentionPolicy{Version: "v1", Duration: time.Hour}, RateLimitPolicy{}); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("missing contact filter error = %v, want unavailable", err)
	}
	if _, err := NewService(store, resolver, filter, RetentionPolicy{Version: "v1"}, RateLimitPolicy{}); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("missing retention duration error = %v, want unavailable", err)
	}
	if _, err := NewService(store, resolver, filter, RetentionPolicy{Duration: time.Hour}, RateLimitPolicy{}); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("missing retention version error = %v, want unavailable", err)
	}
	if _, err := NewService(store, resolver, filter, RetentionPolicy{Version: "v1", Duration: time.Hour}, RateLimitPolicy{Send: OperationRateLimit{Limit: 10, Window: time.Minute}, Read: OperationRateLimit{Limit: 20, Window: time.Minute}}); err != nil {
		t.Fatalf("explicit policy should construct service: %v", err)
	}
}

func TestSendRedactsContactsAndUsesStableIdempotency(t *testing.T) {
	service, store, principal, _ := testService(t)
	body := "Please contact me at customer@example.com"
	first, replayed, err := service.Send(context.Background(), principal, "order-1", "client-msg-0001", body)
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if replayed {
		t.Fatal("first send unexpectedly reported as replay")
	}
	if !first.ContactRedacted || !strings.Contains(first.Body, "[contact details removed]") ||
		strings.Contains(first.Body, "customer@example.com") {
		t.Fatalf("contact was not safely redacted: %+v", first)
	}
	if first.OrderStateVersion != "order-state-v4" || first.SenderRole != "customer" ||
		first.RetentionPolicyVersion != "retention-test-v1" || !first.ExpiresAt.After(first.CreatedAt) {
		t.Fatalf("message is missing state/role/retention evidence: %+v", first)
	}

	second, replayed, err := service.Send(context.Background(), principal, "order-1", "client-msg-0001", body)
	if err != nil {
		t.Fatalf("replay message: %v", err)
	}
	if !replayed || second.ID != first.ID {
		t.Fatalf("replay = (%v, %s), want same message %s", replayed, second.ID, first.ID)
	}

	_, _, err = service.Send(context.Background(), principal, "order-1", "client-msg-0001", "different content")
	if !errors.Is(err, ErrChatIdempotencyConflict) {
		t.Fatalf("changed-payload replay error = %v, want idempotency conflict", err)
	}
	if len(store.audits) != 3 {
		t.Fatalf("audit event count = %d, want send, replay and conflict", len(store.audits))
	}
}

func TestSendFailsClosedForNonParticipantsCrossTenantAndInactiveOrders(t *testing.T) {
	service, _, principal, _ := testService(t)

	wrongTenant := principal
	wrongTenant.TenantID = "tenant-2"
	if _, _, err := service.Send(context.Background(), wrongTenant, "order-1", "client-msg-0002", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("cross-tenant send error = %v, want forbidden", err)
	}

	nonParticipant := principal
	nonParticipant.IdentityID = "customer-2"
	if _, _, err := service.Send(context.Background(), nonParticipant, "order-1", "client-msg-0003", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("non-participant send error = %v, want forbidden", err)
	}

	service.orders = fakeOrderResolver{scope: OrderChatScope{
		TenantID: principal.TenantID, OrderID: "order-1", CustomerIdentityID: principal.IdentityID,
		ProfessionalIdentityID: "professional-1", StateVersion: "order-state-v5",
		CanRead: false, CanSend: false,
	}}
	if _, _, err := service.Send(context.Background(), principal, "order-1", "client-msg-0004", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("inactive order send error = %v, want forbidden", err)
	}

	service.orders = fakeOrderResolver{scope: OrderChatScope{
		TenantID: principal.TenantID, OrderID: "order-1", CustomerIdentityID: principal.IdentityID,
		ProfessionalIdentityID: "professional-1", StateVersion: "order-state-v6",
		CanRead: true, CanSend: false,
	}}
	if _, _, err := service.Send(context.Background(), principal, "order-1", "client-msg-0005", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("read-only resolved order send error = %v, want forbidden", err)
	}
}

func TestListUsesBoundedStableCursorAndReauthorizes(t *testing.T) {
	service, _, principal, now := testService(t)
	for index, id := range []string{"client-msg-1001", "client-msg-1002", "client-msg-1003"} {
		*now = time.Date(2027, time.January, 1, 10, index, 0, 0, time.UTC)
		if _, _, err := service.Send(context.Background(), principal, "order-1", id, "message "+id); err != nil {
			t.Fatalf("send %s: %v", id, err)
		}
	}
	page, err := service.List(context.Background(), principal, "order-1", "", 2)
	if err != nil {
		t.Fatalf("first history page: %v", err)
	}
	if len(page.Messages) != 2 || page.NextCursor == "" {
		t.Fatalf("first page = %+v, want two messages and cursor", page)
	}
	second, err := service.List(context.Background(), principal, "order-1", page.NextCursor, 2)
	if err != nil {
		t.Fatalf("second history page: %v", err)
	}
	if len(second.Messages) != 1 || second.NextCursor != "" {
		t.Fatalf("second page = %+v, want one message and no cursor", second)
	}
	if _, err := service.List(context.Background(), principal, "order-1", "", maxHistoryLimit+1); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("oversized page limit error = %v, want invalid", err)
	}
	nonParticipant := principal
	nonParticipant.IdentityID = "customer-elsewhere"
	if _, err := service.List(context.Background(), nonParticipant, "order-1", "", 10); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("non-participant history error = %v, want forbidden", err)
	}
}

func TestListAfterUsesStableChronologicalReconnectCursor(t *testing.T) {
	service, _, principal, now := testService(t)
	*now = time.Date(2027, time.January, 1, 10, 0, 0, 0, time.UTC)
	first, _, err := service.Send(context.Background(), principal, "order-1", "client-msg-stream-1", "first")
	if err != nil {
		t.Fatal(err)
	}
	*now = time.Date(2027, time.January, 1, 10, 1, 0, 0, time.UTC)
	second, _, err := service.Send(context.Background(), principal, "order-1", "client-msg-stream-2", "second")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.ListAfter(context.Background(), principal, "order-1", CursorForMessage(first), 10)
	if err != nil {
		t.Fatalf("list after first message: %v", err)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != second.ID {
		t.Fatalf("reconnect page = %+v, want only second message", page)
	}
	if _, err := service.ListAfter(context.Background(), principal, "order-1", "invalid", 10); !errors.Is(err, ErrChatCursorInvalid) {
		t.Fatalf("invalid reconnect cursor error = %v, want invalid cursor", err)
	}
	if _, err := service.ListAfter(context.Background(), principal, "order-1", "", 10); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("empty reconnect cursor error = %v, want invalid input", err)
	}
}

func TestInvalidInputAndCursorFailClosed(t *testing.T) {
	service, _, principal, _ := testService(t)
	if _, _, err := service.Send(context.Background(), principal, "order-1", "short", "hello"); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("invalid client message ID error = %v, want invalid", err)
	}
	if _, _, err := service.Send(context.Background(), principal, "order-1", "client-msg-2001", strings.Repeat("x", maxMessageBodyBytes+1)); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("oversized body error = %v, want invalid", err)
	}
	if _, err := service.List(context.Background(), principal, "order-1", "not-a-cursor", 10); !errors.Is(err, ErrChatCursorInvalid) {
		t.Fatalf("invalid cursor error = %v, want invalid cursor", err)
	}
}

func TestSupportAgentChatRequiresIdentityBoundExplicitGrant(t *testing.T) {
	service, _, _, _ := testService(t)
	supportPrincipal := Principal{TenantID: "tenant-1", IdentityID: "support-1"}
	service.orders = fakeOrderResolver{scope: OrderChatScope{
		TenantID:               "tenant-1",
		OrderID:                "order-1",
		CustomerIdentityID:     "customer-1",
		ProfessionalIdentityID: "professional-1",
		SupportIdentityID:      "support-1",
		SupportAccessGrantID:   "0123456789abcdef0123456789abcdef",
		StateVersion:           "order-state-v4",
		CanRead:                true,
		CanSend:                true,
	}}
	message, replayed, err := service.Send(context.Background(), supportPrincipal, "order-1", "support-msg-0001", "support update")
	if err != nil || replayed {
		t.Fatalf("support send = (%+v,%v,%v)", message, replayed, err)
	}
	if message.SenderRole != "support" || message.SupportAccessGrantID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("support message lost actor/grant provenance: %+v", message)
	}
	page, err := service.List(context.Background(), supportPrincipal, "order-1", "", 10)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].SenderRole != "support" {
		t.Fatalf("support history = (%+v,%v)", page, err)
	}

	service.orders = fakeOrderResolver{scope: OrderChatScope{
		TenantID: "tenant-1", OrderID: "order-1",
		CustomerIdentityID: "customer-1", ProfessionalIdentityID: "professional-1",
		SupportIdentityID: "support-1", StateVersion: "order-state-v4",
		CanRead: true, CanSend: true,
	}}
	if _, _, err := service.Send(context.Background(), supportPrincipal, "order-1", "support-msg-0002", "without grant"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("support send without order-scoped grant = %v, want forbidden", err)
	}
	if _, _, err := service.Send(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "other-support"}, "order-1", "support-msg-0003", "other identity"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("different support identity = %v, want forbidden", err)
	}
}

func TestSupportAgentSSERechecksOrderGrantOnEveryPoll(t *testing.T) {
	resolver := &fakeOrderResolver{scope: OrderChatScope{
		TenantID: "tenant-1", OrderID: "order-1",
		CustomerIdentityID: "customer-1", ProfessionalIdentityID: "professional-1",
		SupportIdentityID: "support-1", SupportAccessGrantID: "0123456789abcdef0123456789abcdef",
		StateVersion: "accepted:12", CanRead: true, CanSend: false,
	}}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true, URL: true})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(newFakeStore(), resolver, filter, RetentionPolicy{Version: "retention-test-v1", Duration: time.Hour}, RateLimitPolicy{Send: OperationRateLimit{Limit: 100, Window: time.Minute}, Read: OperationRateLimit{Limit: 300, Window: time.Minute}})
	if err != nil {
		t.Fatal(err)
	}
	principal := Principal{TenantID: "tenant-1", IdentityID: "support-1"}
	cursor := CursorAt(time.Now().UTC())
	if _, err := service.ListAfter(context.Background(), principal, "order-1", cursor, 10); err != nil {
		t.Fatalf("active support grant stream poll: %v", err)
	}
	resolver.scope.SupportAccessGrantID = ""
	if _, err := service.ListAfter(context.Background(), principal, "order-1", cursor, 10); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("stream poll after grant revocation = %v, want forbidden", err)
	}
}
