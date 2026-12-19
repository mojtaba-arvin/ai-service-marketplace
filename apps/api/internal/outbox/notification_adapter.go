package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

var (
	ErrNotificationAdapterNotConfigured = errors.New("notification adapter is not configured")
	ErrInvalidNotification = errors.New("invalid notification")
)

// Notification is the provider-neutral unit handed to a notification adapter.
// The exact delivery scope is explicit; adapters must not infer recipient or market.
type Notification struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	RecipientID string `json:"recipient_id"`
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	Purpose string `json:"purpose"`
	Class NotificationClass `json:"class"`
	Payload json.RawMessage `json:"payload"`
}

// NotificationAdapter is intentionally small so delivery transports can be
// replaced and tested without network access or provider SDKs.
type NotificationAdapter interface {
	Send(context.Context, Notification) error
}

type NotificationAdapterFunc func(context.Context, Notification) error

func (f NotificationAdapterFunc) Send(ctx context.Context, notification Notification) error {
	return f(ctx, notification)
}

// NotificationDispatcher enforces the recorded preference before handing a
// message to an adapter. It does not persist delivery state or retry failures;
// those remain responsibilities of the durable outbox worker.
type NotificationDispatcher struct {
	Adapter NotificationAdapter
}

func (d NotificationDispatcher) Dispatch(
	ctx context.Context,
	preferences NotificationPreferences,
	notification Notification,
) error {
	if d.Adapter == nil {
		return ErrNotificationAdapterNotConfigured
	}
	if !validNotificationField(notification.ID) ||
		!validNotificationField(notification.TenantID) ||
		!validNotificationField(notification.RecipientID) ||
		!validNotificationField(notification.MarketID) ||
		!validNotificationField(notification.Locale) ||
		!validNotificationField(notification.Purpose) ||
		len(notification.Payload) == 0 {
		return ErrInvalidNotification
	}
	allowed, err := preferences.Allows(notification.Class)
	if err != nil {
		return err
	}
	if !allowed {
		return nil
	}
	return d.Adapter.Send(ctx, notification)
}

func validNotificationField(value string) bool {
	return value != "" && strings.TrimSpace(value) == value
}
