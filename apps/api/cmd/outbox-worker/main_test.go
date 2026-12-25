package main

import (
	"context"
	"errors"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

type recordingPublisher struct { calls int }

func (p *recordingPublisher) Publish(context.Context, outbox.Event, string) error {
	p.calls++
	return nil
}

func TestNotificationEventsNeverFallThroughToGenericPublishers(t *testing.T) {
	generic := &recordingPublisher{}
	event := outbox.Event{ID: 1, EventType: notifications.EventTypeRequested}

	err := (publisherChain{generic}).Publish(context.Background(), event, "1")
	if !errors.Is(err, outbox.ErrNotificationAdapterNotConfigured) {
		t.Fatalf("disabled notification delivery error = %v", err)
	}
	if generic.calls != 0 {
		t.Fatalf("notification intent leaked to generic publisher %d times", generic.calls)
	}

	err = (publisherChain{generic, notifications.Publisher{}}).Publish(context.Background(), event, "1")
	if !errors.Is(err, notifications.ErrPreferenceResolverNotConfigured) {
		t.Fatalf("dedicated publisher error = %v", err)
	}
	if generic.calls != 0 {
		t.Fatalf("notification intent leaked to generic publisher %d times", generic.calls)
	}
}

func TestNonNotificationEventsStillUseGenericPublishers(t *testing.T) {
	generic := &recordingPublisher{}
	if err := (publisherChain{generic}).Publish(context.Background(), outbox.Event{ID: 2, EventType: "order.updated"}, "2"); err != nil {
		t.Fatal(err)
	}
	if generic.calls != 1 {
		t.Fatalf("generic publisher calls = %d, want 1", generic.calls)
	}
}
