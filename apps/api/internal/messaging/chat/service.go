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
)

// Actor is built from the authenticated session. It deliberately has no
// constructor from request JSON and contains no client-selected tenant scope.
type Actor struct {
	TenantID   string
	IdentityID string
	Role       string
}

// OrderChatScope is the Orders-owned public application snapshot consumed by
// Messaging. Orders decides whether chat is allowed for the current lifecycle
// state and returns current participants; Messaging never queries Orders tables.
type OrderChatScope struct {
	TenantID               string
	OrderID                string
	CustomerIdentityID     string
	ProfessionalIdentityID string
	StateVersion           string
	ChatAllowed            bool
}

type OrderScopeResolver interface {
	ResolveOrderChatScope(ctx context.Context, actor Actor, orderID string) (OrderChatScope, error)
}

// RetentionPolicy is supplied by an explicitly approved adopter policy. No
// default duration or implicit retention behavior is provided.
type RetentionPolicy struct {
	Version  string
	Duration time.Duration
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
}

type MessagePage struct {
	Messages   []Message
	NextCursor string
}

// Store owns message persistence and appends metadata-only access audit events in the
// same transaction as each send or history read.
type Store interface {
	CreateMessage(ctx context.Context, actor Actor, scope OrderChatScope, message Message) (Message, bool, error)
	ListMessages(ctx context.Context, actor Actor, scope OrderChatScope, cursor string, limit int, at time.Time) (MessagePage, error)
}

type Service struct {
	store     Store
	orders    OrderScopeResolver
	filter    *ContactFilter
	retention RetentionPolicy
	now       func() time.Time
}

func NewService(store Store, orders OrderScopeResolver, filter *ContactFilter, retention RetentionPolicy) (*Service, error) {
	if store == nil || orders == nil || filter == nil || retention.Duration <= 0 ||
		strings.TrimSpace(retention.Version) == "" || retention.Version != strings.TrimSpace(retention.Version) || len(retention.Version) > 120 {
		return nil, ErrChatUnavailable
	}
	return &Service{
		store:     store,
		orders:    orders,
		filter:    filter,
		retention: retention,
		now:       time.Now,
	}, nil
}

// Send persists a redacted message for a currently authorized order
// participant. The client supplies only the opaque order ID, message ID and
// content; tenant and participant identities always come from the session and
// Orders-owned scope resolver.
func (s *Service) Send(ctx context.Context, actor Actor, orderID, clientMessageID, body string) (Message, bool, error) {
	if s == nil || s.store == nil || s.orders == nil || s.filter == nil || s.retention.Duration <= 0 {
		return Message{}, false, ErrChatUnavailable
	}
	if !validClientMessageID(clientMessageID) || !validMessageBody(body) {
		return Message{}, false, ErrChatInvalid
	}
	scope, err := s.authorize(ctx, actor, orderID)
	if err != nil {
		return Message{}, false, err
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
		TenantID:               scope.TenantID,
		OrderID:                scope.OrderID,
		OrderStateVersion:      scope.StateVersion,
		SenderIdentityID:       actor.IdentityID,
		SenderRole:             actor.Role,
		ClientMessageID:        clientMessageID,
		PayloadSHA256:          hex.EncodeToString(sum[:]),
		Body:                   filtered.Text,
		ContactRedacted:        filtered.Flagged,
		RedactionReasons:       append([]string(nil), filtered.Reasons...),
		RetentionPolicyVersion: s.retention.Version,
		CreatedAt:              now,
		ExpiresAt:              now.Add(s.retention.Duration),
	}
	if message.ExpiresAt.IsZero() || !message.ExpiresAt.After(now) {
		return Message{}, false, ErrChatUnavailable
	}
	return s.store.CreateMessage(ctx, actor, scope, message)
}

// List returns a bounded, stable-cursor page. Authorization is re-evaluated
// against the current Orders-owned scope on every history request.
func (s *Service) List(ctx context.Context, actor Actor, orderID, cursor string, limit int) (MessagePage, error) {
	if s == nil || s.store == nil || s.orders == nil || s.retention.Duration <= 0 {
		return MessagePage{}, ErrChatUnavailable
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
	scope, err := s.authorize(ctx, actor, orderID)
	if err != nil {
		return MessagePage{}, err
	}
	return s.store.ListMessages(ctx, actor, scope, cursor, limit, s.now().UTC())
}

func (s *Service) authorize(ctx context.Context, actor Actor, orderID string) (OrderChatScope, error) {
	if strings.TrimSpace(actor.TenantID) == "" || actor.TenantID != strings.TrimSpace(actor.TenantID) || len(actor.TenantID) > 120 ||
		strings.TrimSpace(actor.IdentityID) == "" || actor.IdentityID != strings.TrimSpace(actor.IdentityID) || len(actor.IdentityID) > 120 ||
		strings.TrimSpace(orderID) == "" || orderID != strings.TrimSpace(orderID) || len(orderID) > 120 ||
		(actor.Role != "customer" && actor.Role != "professional") {
		return OrderChatScope{}, ErrChatForbidden
	}
	scope, err := s.orders.ResolveOrderChatScope(ctx, actor, orderID)
	if err != nil {
		return OrderChatScope{}, ErrChatForbidden
	}
	if !scope.ChatAllowed || scope.StateVersion == "" || scope.TenantID != actor.TenantID ||
		scope.OrderID != orderID || scope.CustomerIdentityID == "" || scope.ProfessionalIdentityID == "" {
		return OrderChatScope{}, ErrChatForbidden
	}
	if !actorIsParticipant(actor, scope) {
		return OrderChatScope{}, ErrChatForbidden
	}
	return scope, nil
}

func actorIsParticipant(actor Actor, scope OrderChatScope) bool {
	if scope.CustomerIdentityID == "" || scope.ProfessionalIdentityID == "" {
		return false
	}
	switch actor.Role {
	case "customer":
		return scope.CustomerIdentityID == actor.IdentityID
	case "professional":
		return scope.ProfessionalIdentityID == actor.IdentityID
	default:
		return false
	}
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
		// crypto/rand failure must fail closed; an empty ID is rejected by the
		// service rather than falling back to a predictable value.
		return ""
	}
	return hex.EncodeToString(id[:])
}

func encodeCursor(message Message) string {
	value := message.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + message.ID
	return base64.RawURLEncoding.EncodeToString([]byte(value))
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
