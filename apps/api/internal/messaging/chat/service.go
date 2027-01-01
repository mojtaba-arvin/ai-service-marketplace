package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	maxMessageBodyBytes = 16 * 1024
	maxMessageBodyRunes = 4000
	minClientMessageID  = 8
	maxClientMessageID  = 128
	defaultHistoryLimit = 50
	maxHistoryLimit     = 100
)

var (
	ErrChatUnavailable         = errors.New("order chat is unavailable")
	ErrChatForbidden           = errors.New("order chat access is forbidden")
	ErrChatInvalid             = errors.New("invalid order chat input")
	ErrChatIdempotencyConflict = errors.New("order chat idempotency key was reused with a different payload")
	ErrChatCursorInvalid       = errors.New("invalid order chat history cursor")
	ErrChatRateLimited         = errors.New("order chat rate limit exceeded")
)

// Principal contains only authenticated identity and server-selected tenant
// context. Sender role is derived by the scope resolver from persisted order
// participants or explicit Support grants; it is never accepted from a request.
type Principal struct {
	TenantID   string
	IdentityID string
}

// OrderChatScope is the Marketplace authorization snapshot consumed by
// Messaging. The resolver runs inside the same transaction as the message
// operation, locks current order/membership/grant rows, and derives ActorRole.
type OrderChatScope struct {
	TenantID               string
	OrderID                string
	CustomerIdentityID     string
	ProfessionalIdentityID string
	SupportIdentityID      string
	ActorRole              string
	StateVersion           string
	CanRead                bool
	CanSend                bool
	SupportAccessGrantID   string
}

type OrderScopeResolver interface {
	ResolveOrderChatScope(ctx context.Context, tx pgx.Tx, principal Principal, orderID string) (OrderChatScope, error)
}

// RetentionPolicy is supplied by an explicitly approved adopter policy. No
// default duration or implicit retention behavior is provided.
type RetentionPolicy struct {
	Version  string
	Duration time.Duration
}

type OperationRateLimit struct { Limit int; Window time.Duration }
type RateLimitPolicy struct { Send OperationRateLimit; Read OperationRateLimit }
func (p RateLimitPolicy) valid() bool {
	valid := func(v OperationRateLimit) bool { return v.Limit >= 1 && v.Limit <= 100000 && v.Window >= time.Second && v.Window <= 24*time.Hour }
	return valid(p.Send) && valid(p.Read)
}
type RateLimitError struct { RetryAfter time.Duration }
func (e *RateLimitError) Error() string { return ErrChatRateLimited.Error() }
func (e *RateLimitError) Unwrap() error { return ErrChatRateLimited }
func (e *RateLimitError) RetryAfterSeconds() int {
	if e == nil || e.RetryAfter <= 0 { return 1 }
	seconds := int(e.RetryAfter / time.Second)
	if e.RetryAfter%time.Second != 0 { seconds++ }
	if seconds < 1 { return 1 }
	return seconds
}
type rateLimitedStore interface {
	CreateMessageWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message, rateLimits RateLimitPolicy) (Message, bool, error)
	ListMessagesWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, rateLimits RateLimitPolicy) (MessagePage, error)
	ListMessagesAfterWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, rateLimits RateLimitPolicy) (MessagePage, error)
}
type Message struct {
	ID                     string
	TenantID               string
	OrderID                string
	OrderStateVersion      string
	SenderIdentityID       string
	SenderRole             string
	ClientMessageID        string
	PayloadSHA256          string
	Body                   string
	ContactRedacted        bool
	RedactionReasons       []string
	RetentionPolicyVersion string
	CreatedAt              time.Time
	ExpiresAt              time.Time
	SupportAccessGrantID   string `json:"-"`
}

type MessagePage struct {
	Messages   []Message
	NextCursor string
}

// Store resolves current Orders scope and persists the message/history plus
// metadata-only audit in the same PostgreSQL transaction.
type Store interface {
	CreateMessage(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message) (Message, bool, error)
	ListMessages(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time) (MessagePage, error)
	ListMessagesAfter(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time) (MessagePage, error)
}

type Service struct {
	store     Store
	orders    OrderScopeResolver
	filter    *ContactFilter
	retention RetentionPolicy
	rateLimits RateLimitPolicy
	now       func() time.Time
}

func NewService(store Store, orders OrderScopeResolver, filter *ContactFilter, retention RetentionPolicy, rateLimits RateLimitPolicy) (*Service, error) {
	if store == nil || orders == nil || filter == nil || retention.Duration <= 0 || !rateLimits.valid() ||
		strings.TrimSpace(retention.Version) == "" || retention.Version != strings.TrimSpace(retention.Version) || len(retention.Version) > 120 {
		return nil, ErrChatUnavailable
	}
	return &Service{
		store:     store,
		orders:    orders,
		filter:    filter,
		retention: retention,
		rateLimits: rateLimits,
		now:       time.Now,
	}, nil
}

// Send persists a redacted message for an authenticated order participant or a
// Support agent with active global and order-scoped grants. Role and state are
// resolved inside the message transaction, never supplied by the caller.
func (s *Service) Send(ctx context.Context, principal Principal, orderID, clientMessageID, body string) (Message, bool, error) {
	if s == nil || s.store == nil || s.orders == nil || s.filter == nil || s.retention.Duration <= 0 {
		return Message{}, false, ErrChatUnavailable
	}
	if !validPrincipal(principal) || !validOrderID(orderID) ||
		!validClientMessageID(clientMessageID) || !validMessageBody(body) {
		return Message{}, false, ErrChatInvalid
	}
	filtered, err := s.filter.Filter(body)
	if err != nil || !validMessageBody(filtered.Text) {
		return Message{}, false, ErrChatUnavailable
	}
	now := s.now().UTC()
	sum := sha256.Sum256([]byte(body))
	id := newMessageID()
	if id == "" {
		return Message{}, false, ErrChatUnavailable
	}
	message := Message{
		ID:                     id,
		TenantID:               principal.TenantID,
		OrderID:                orderID,
		SenderIdentityID:       principal.IdentityID,
		ClientMessageID:        clientMessageID,
		PayloadSHA256:          hex.EncodeToString(sum[:]),
		Body:                   filtered.Text,
		ContactRedacted:        filtered.Flagged,
		RedactionReasons:       append([]string{}, filtered.Reasons...),
		RetentionPolicyVersion: s.retention.Version,
		CreatedAt:              now,
		ExpiresAt:              now.Add(s.retention.Duration),
	}
	if message.ExpiresAt.IsZero() || !message.ExpiresAt.After(now) {
		return Message{}, false, ErrChatUnavailable
	}
	if limited, ok := s.store.(rateLimitedStore); ok { return limited.CreateMessageWithRateLimit(ctx, principal, orderID, s.orders, message, s.rateLimits) }
	return s.store.CreateMessage(ctx, principal, orderID, s.orders, message)
}

// List returns a bounded, stable-cursor page. The Store resolves and locks
// current order/participant state in the same transaction as the history read
// and its audit event.
func (s *Service) List(ctx context.Context, principal Principal, orderID, cursor string, limit int) (MessagePage, error) {
	if s == nil || s.store == nil || s.orders == nil || s.retention.Duration <= 0 {
		return MessagePage{}, ErrChatUnavailable
	}
	if !validPrincipal(principal) || !validOrderID(orderID) {
		return MessagePage{}, ErrChatInvalid
	}
	if limit == 0 {
		limit = defaultHistoryLimit
	}
	if limit < 1 || limit > maxHistoryLimit {
		return MessagePage{}, ErrChatInvalid
	}
	if cursor != "" {
		if _, _, err := decodeCursor(cursor); err != nil {
			return MessagePage{}, ErrChatCursorInvalid
		}
	}
	if limited, ok := s.store.(rateLimitedStore); ok { return limited.ListMessagesWithRateLimit(ctx, principal, orderID, s.orders, cursor, limit, s.now().UTC(), s.rateLimits) }
	return s.store.ListMessages(ctx, principal, orderID, s.orders, cursor, limit, s.now().UTC())
}

// ListAfter returns messages newer than cursor in chronological order. It is
// used by SSE polling; every poll re-resolves current Orders authorization.
func (s *Service) ListAfter(ctx context.Context, principal Principal, orderID, cursor string, limit int) (MessagePage, error) {
	if s == nil || s.store == nil || s.orders == nil || s.retention.Duration <= 0 {
		return MessagePage{}, ErrChatUnavailable
	}
	if !validPrincipal(principal) || !validOrderID(orderID) || cursor == "" {
		return MessagePage{}, ErrChatInvalid
	}
	if limit == 0 {
		limit = defaultHistoryLimit
	}
	if limit < 1 || limit > maxHistoryLimit {
		return MessagePage{}, ErrChatInvalid
	}
	if _, _, err := decodeCursor(cursor); err != nil {
		return MessagePage{}, ErrChatCursorInvalid
	}
	if limited, ok := s.store.(rateLimitedStore); ok { return limited.ListMessagesAfterWithRateLimit(ctx, principal, orderID, s.orders, cursor, limit, s.now().UTC(), s.rateLimits) }
	return s.store.ListMessagesAfter(ctx, principal, orderID, s.orders, cursor, limit, s.now().UTC())
}

func validPrincipal(principal Principal) bool {
	return principal.TenantID != "" && principal.TenantID == strings.TrimSpace(principal.TenantID) && len(principal.TenantID) <= 120 &&
		principal.IdentityID != "" && principal.IdentityID == strings.TrimSpace(principal.IdentityID) && len(principal.IdentityID) <= 120
}

func validOrderID(orderID string) bool {
	return orderID != "" && orderID == strings.TrimSpace(orderID) && len(orderID) <= 120
}

func validClientMessageID(value string) bool {
	if len(value) < minClientMessageID || len(value) > maxClientMessageID {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '.' && r != '_' && r != ':' && r != '-' {
			return false
		}
	}
	return true
}

func validMessageBody(value string) bool {
	if !utf8.ValidString(value) || len(value) == 0 || len(value) > maxMessageBodyBytes ||
		utf8.RuneCountInString(value) > maxMessageBodyRunes || strings.TrimSpace(value) == "" {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}

func newMessageID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(id[:])
}

func encodeCursor(message Message) string {
	value := message.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + message.ID
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

// CursorForMessage returns the opaque reconnect cursor for one message.
func CursorForMessage(message Message) string {
	return encodeCursor(message)
}

// CursorAt starts an SSE stream at the supplied instant without replaying
// history. A zero ID makes messages created at the same instant eligible.
func CursorAt(at time.Time) string {
	return encodeCursor(Message{
		CreatedAt: at.UTC(),
		ID:        "00000000000000000000000000000000",
	})
}

type MessageCursor struct {
	CreatedAt time.Time
	ID        string
}

// DecodeCursor validates and decodes an opaque history/stream cursor.
func DecodeCursor(cursor string) (MessageCursor, error) {
	createdAt, id, err := decodeCursor(cursor)
	if err != nil {
		return MessageCursor{}, err
	}
	return MessageCursor{CreatedAt: createdAt, ID: id}, nil
}

func decodeCursor(cursor string) (time.Time, string, error) {
	if len(cursor) < 16 || len(cursor) > 256 {
		return time.Time{}, "", ErrChatCursorInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", ErrChatCursorInvalid
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || len(parts[1]) != 32 {
		return time.Time{}, "", ErrChatCursorInvalid
	}
	for _, r := range parts[1] {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
			return time.Time{}, "", ErrChatCursorInvalid
		}
	}
	createdAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil || createdAt.IsZero() {
		return time.Time{}, "", ErrChatCursorInvalid
	}
	return createdAt.UTC(), parts[1], nil
}

func validateOrderChatScope(principal Principal, orderID string, scope OrderChatScope) error {
	if !scope.CanRead || scope.TenantID != principal.TenantID || scope.OrderID != orderID ||
		scope.StateVersion == "" || scope.CustomerIdentityID == "" || scope.ProfessionalIdentityID == "" {
		return ErrChatForbidden
	}
	switch scope.ActorRole {
	case "customer":
		if scope.CustomerIdentityID != principal.IdentityID || scope.SupportIdentityID != "" || scope.SupportAccessGrantID != "" {
			return ErrChatForbidden
		}
	case "professional":
		if scope.ProfessionalIdentityID != principal.IdentityID || scope.SupportIdentityID != "" || scope.SupportAccessGrantID != "" {
			return ErrChatForbidden
		}
	case "support":
		if scope.SupportIdentityID != principal.IdentityID || scope.SupportAccessGrantID == "" {
			return ErrChatForbidden
		}
	default:
		return ErrChatForbidden
	}
	return nil
}
