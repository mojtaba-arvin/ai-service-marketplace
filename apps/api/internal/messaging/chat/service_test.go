package chat

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeOrderResolver struct {
	scope OrderChatScope
	err   error
}

func (f fakeOrderResolver) ResolveOrderChatScope(_ context.Context, _ Actor, orderID string) (OrderChatScope, error) {
	if f.err != nil {
		return OrderChatScope{}, f.err
	}
	scope := f.scope
	if scope.OrderID != orderID {
		return OrderChatScope{}, errors.New("order not found")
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

func (f *fakeStore) CreateMessage(_ context.Context, actor Actor, scope OrderChatScope, message Message) (Message, bool, error) {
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
	if actor.TenantID != message.TenantID || actor.IdentityID != message.SenderIdentityID ||
		!scope.ChatAllowed || scope.TenantID != actor.TenantID || scope.OrderID != message.OrderID ||
		scope.StateVersion != message.OrderStateVersion || !actorIsParticipant(actor, scope) {
		return Message{}, false, ErrChatForbidden
	}
	f.messages[key] = message
	outcome := "accepted"
	if message.ContactRedacted {
		outcome = "redacted"
	}
	f.audits = append(f.audits, "message_send:"+outcome)
	return message, false, nil
}

func (f *fakeStore) ListMessages(_ context.Context, actor Actor, scope OrderChatScope, cursor string, limit int, at time.Time) (MessagePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if actor.TenantID != scope.TenantID {
		return MessagePage{}, ErrChatForbidden
	}
	var cursorTime time.Time
	var cursorID string
	var err error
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

func testService(t *testing.T) (*Service, *fakeStore, Actor, *time.Time) {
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
		ChatAllowed:            true,
	}}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true, URL: true})
	if err != nil {
		t.Fatalf("create explicit contact filter: %v", err)
	}
	service, err := NewService(store, resolver, filter, RetentionPolicy{
		Version:  "retention-test-v1",
		Duration: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("create chat service: %v", err)
	}
	service.now = func() time.Time { return current }
	actor := Actor{TenantID: "tenant-1", IdentityID: "customer-1", Role: "customer"}
	return service, store, actor, &current
}

func TestNewServiceRequiresExplicitContactAndRetentionPolicy(t *testing.T) {
	store := newFakeStore()
	resolver := fakeOrderResolver{scope: OrderChatScope{ChatAllowed: true}}
	filter, err := NewContactFilter(ContactFilterPolicy{Email: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(store, resolver, nil, RetentionPolicy{Version: "v1", Duration: time.Hour}); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("missing contact filter error = %v, want unavailable", err)
	}
	if _, err := NewService(store, resolver, filter, RetentionPolicy{Version: "v1"}); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("missing retention duration error = %v, want unavailable", err)
	}
	if _, err := NewService(store, resolver, filter, RetentionPolicy{Duration: time.Hour}); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("missing retention version error = %v, want unavailable", err)
	}
	if _, err := NewService(store, resolver, filter, RetentionPolicy{Version: "v1", Duration: time.Hour}); err != nil {
		t.Fatalf("explicit policy should construct service: %v", err)
	}
}

func TestSendRedactsContactsAndUsesStableIdempotency(t *testing.T) {
	service, store, actor, _ := testService(t)
	body := "Please contact me at customer@example.com"
	first, replayed, err := service.Send(context.Background(), actor, "order-1", "client-msg-0001", body)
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
	if first.OrderStateVersion != "order-state-v4" || first.RetentionPolicyVersion != "retention-test-v1" ||
		!first.ExpiresAt.After(first.CreatedAt) {
		t.Fatalf("message is missing state/retention evidence: %+v", first)
	}

	second, replayed, err := service.Send(context.Background(), actor, "order-1", "client-msg-0001", body)
	if err != nil {
		t.Fatalf("replay message: %v", err)
	}
	if !replayed || second.ID != first.ID {
		t.Fatalf("replay = (%v, %s), want same message %s", replayed, second.ID, first.ID)
	}

	_, _, err = service.Send(context.Background(), actor, "order-1", "client-msg-0001", "different content")
	if !errors.Is(err, ErrChatIdempotencyConflict) {
		t.Fatalf("changed-payload replay error = %v, want idempotency conflict", err)
	}
	if len(store.audits) != 3 {
		t.Fatalf("audit event count = %d, want send, replay and conflict", len(store.audits))
	}
}

func TestSendFailsClosedForNonParticipantsCrossTenantAndInactiveOrders(t *testing.T) {
	service, _, actor, _ := testService(t)

	wrongTenant := actor
	wrongTenant.TenantID = "tenant-2"
	if _, _, err := service.Send(context.Background(), wrongTenant, "order-1", "client-msg-0002", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("cross-tenant send error = %v, want forbidden", err)
	}

	nonParticipant := actor
	nonParticipant.IdentityID = "customer-2"
	if _, _, err := service.Send(context.Background(), nonParticipant, "order-1", "client-msg-0003", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("non-participant send error = %v, want forbidden", err)
	}

	supportActor := actor
	supportActor.Role = "support"
	if _, _, err := service.Send(context.Background(), supportActor, "order-1", "client-msg-0004", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("support actor without dedicated grant error = %v, want forbidden", err)
	}

	service.orders = fakeOrderResolver{scope: OrderChatScope{
		TenantID: actor.TenantID, OrderID: "order-1", CustomerIdentityID: actor.IdentityID,
		ProfessionalIdentityID: "professional-1", StateVersion: "order-state-v5", ChatAllowed: false,
	}}
	if _, _, err := service.Send(context.Background(), actor, "order-1", "client-msg-0005", "hello"); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("inactive order send error = %v, want forbidden", err)
	}
}

func TestListUsesBoundedStableCursorAndReauthorizes(t *testing.T) {
	service, _, actor, now := testService(t)
	for index, id := range []string{"client-msg-1001", "client-msg-1002", "client-msg-1003"} {
		*now = time.Date(2027, time.January, 1, 10, index, 0, 0, time.UTC)
		if _, _, err := service.Send(context.Background(), actor, "order-1", id, "message "+id); err != nil {
			t.Fatalf("send %s: %v", id, err)
		}
	}
	page, err := service.List(context.Background(), actor, "order-1", "", 2)
	if err != nil {
		t.Fatalf("first history page: %v", err)
	}
	if len(page.Messages) != 2 || page.NextCursor == "" {
		t.Fatalf("first page = %+v, want two messages and cursor", page)
	}
	second, err := service.List(context.Background(), actor, "order-1", page.NextCursor, 2)
	if err != nil {
		t.Fatalf("second history page: %v", err)
	}
	if len(second.Messages) != 1 || second.NextCursor != "" {
		t.Fatalf("second page = %+v, want one message and no cursor", second)
	}
	if _, err := service.List(context.Background(), actor, "order-1", "", maxHistoryLimit+1); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("oversized page limit error = %v, want invalid", err)
	}
	nonParticipant := actor
	nonParticipant.IdentityID = "customer-elsewhere"
	if _, err := service.List(context.Background(), nonParticipant, "order-1", "", 10); !errors.Is(err, ErrChatForbidden) {
		t.Fatalf("non-participant history error = %v, want forbidden", err)
	}
}

func TestInvalidInputAndCursorFailClosed(t *testing.T) {
	service, _, actor, _ := testService(t)
	if _, _, err := service.Send(context.Background(), actor, "order-1", "short", "hello"); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("invalid client message ID error = %v, want invalid", err)
	}
	if _, _, err := service.Send(context.Background(), actor, "order-1", "client-msg-2001", strings.Repeat("x", maxMessageBodyBytes+1)); !errors.Is(err, ErrChatInvalid) {
		t.Fatalf("oversized body error = %v, want invalid", err)
	}
	if _, err := service.List(context.Background(), actor, "order-1", "not-a-cursor", 10); !errors.Is(err, ErrChatCursorInvalid) {
		t.Fatalf("invalid cursor error = %v, want invalid cursor", err)
	}
}
