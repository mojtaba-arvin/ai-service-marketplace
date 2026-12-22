package outbox

import (
	"context"
	"errors"
	"testing"
)

func TestNotificationDispatcherChecksPreferenceBeforeAdapter(t *testing.T) {
	calls := 0
	dispatcher := NotificationDispatcher{Adapter: NotificationAdapterFunc(
		func(_ context.Context, _ Notification) error {
			calls++
			return nil
		},
	)}
	notification := Notification{ID: "notice-1", TenantID: "tenant-1", RecipientID: "identity-1", MarketID: "DE", Locale: "de", Purpose: "campaigns", Class: NotificationMarketing, Payload: []byte(`{"campaign":"spring"}`)}

	err := dispatcher.Dispatch(context.Background(), NotificationPreferences{
		MarketingConsent: MarketingConsentOptedOut,
	}, notification)
	if err != nil {
		t.Fatalf("opt-out should suppress delivery without error: %v", err)
	}
	if calls != 0 {
		t.Fatalf("adapter called %d times for opted-out recipient", calls)
	}

	err = dispatcher.Dispatch(context.Background(), NotificationPreferences{
		MarketingConsent: MarketingConsentOptedIn,
	}, notification)
	if err != nil {
		t.Fatalf("opt-in should allow adapter delivery: %v", err)
	}
	if calls != 1 {
		t.Fatalf("adapter called %d times, want 1", calls)
	}
}

func TestNotificationDispatcherFailsClosedForUnconfiguredPreference(t *testing.T) {
	calls := 0
	dispatcher := NotificationDispatcher{Adapter: NotificationAdapterFunc(
		func(context.Context, Notification) error {
			calls++
			return nil
		},
	)}
	err := dispatcher.Dispatch(context.Background(), NotificationPreferences{},
		Notification{ID: "notice-2", TenantID: "tenant-1", RecipientID: "identity-1", MarketID: "DE", Locale: "de", Purpose: "campaigns", Class: NotificationMarketing, Payload: []byte("{}")})
	if !errors.Is(err, ErrNotificationPreferenceNotConfigured) {
		t.Fatalf("got %v, want preference-not-configured error", err)
	}
	if calls != 0 {
		t.Fatalf("adapter called %d times, want 0", calls)
	}
}

func TestNotificationDispatcherRejectsInvalidInputAndMissingAdapter(t *testing.T) {
	valid := Notification{ID: "notice-3", TenantID: "tenant-1", RecipientID: "identity-1", MarketID: "DE", Locale: "de", Purpose: "service_updates", Class: NotificationTransactional, Payload: []byte("{}")}
	if err := (NotificationDispatcher{}).Dispatch(context.Background(),
		NotificationPreferences{TransactionalEnabled: boolPointer(true)}, valid); !errors.Is(err, ErrNotificationAdapterNotConfigured) {
		t.Fatalf("got %v, want adapter-not-configured error", err)
	}
	dispatcher := NotificationDispatcher{Adapter: NotificationAdapterFunc(func(context.Context, Notification) error {
		t.Fatal("adapter must not be called for invalid notification")
		return nil
	})}
	if err := dispatcher.Dispatch(context.Background(),
		NotificationPreferences{TransactionalEnabled: boolPointer(true)},
		Notification{Class: NotificationTransactional, Payload: []byte("{}")}); !errors.Is(err, ErrInvalidNotification) {
		t.Fatalf("got %v, want invalid-notification error", err)
	}
}
