package outbox

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrNotificationAdapterNotConfigured = errors.New("notification adapter is not configured")
	ErrInvalidNotification              = errors.New("invalid notification")
)

// Notification is the provider-neutral unit handed to a notification adapter.
// Payload is opaque to this package; channel adapters own its interpretation.
type Notification struct {
	ID      string
	Class   NotificationClass
	Payload []byte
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
	if strings.TrimSpace(notification.ID) == "" || len(notification.Payload) == 0 {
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
