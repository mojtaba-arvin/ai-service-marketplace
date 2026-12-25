package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

type preferenceResolverFunc func(context.Context, Intent) (outbox.NotificationPreferences, error)

func (f preferenceResolverFunc) Resolve(ctx context.Context, intent Intent) (outbox.NotificationPreferences, error) {
	return f(ctx, intent)
}

type recordingAdapter struct {
	calls []outbox.Notification
	err   error
}

func (a *recordingAdapter) Send(_ context.Context, notification outbox.Notification) error {
	a.calls = append(a.calls, notification)
	return a.err
}

func requestedEvent(class outbox.NotificationClass) outbox.Event {
	data, _ := json.Marshal(intentData{
		NotificationID: "notice-1", RecipientID: "identity-1",
		MarketID: "DE", Locale: "de", Purpose: "service_updates",
		Class: class, Payload: json.RawMessage(`{"template":"order-update","order_ref":"order-1"}`),
	})
	envelope := outbox.DomainEvent{
		ID: "event-1", Type: EventTypeRequested, Version: 1,
		OccurredAt: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
		TenantID: "tenant-1",
		Aggregate: outbox.EventAggregate{Type: "notification", ID: "notice-1"},
		Data: data,
	}
	payload, _ := json.Marshal(envelope)
	return outbox.Event{
		ID: 17, AggregateType: "notification", AggregateID: "notice-1",
		EventType: EventTypeRequested, Payload: payload,
	}
}

func TestPublisherResolvesPreferenceAndSendsStableNotification(t *testing.T) {
	adapter := &recordingAdapter{}
	resolved := 0
	publisher := Publisher{
		Preferences: preferenceResolverFunc(func(_ context.Context, intent Intent) (outbox.NotificationPreferences, error) {
			resolved++
			if intent.TenantID != "tenant-1" || intent.RecipientID != "identity-1" ||
				intent.MarketID != "DE" || intent.Locale != "de" {
				t.Fatalf("unexpected exact preference scope: %#v", intent)
			}
			return outbox.NotificationPreferences{TransactionalEnabled: boolPointer(true)}, nil
		}),
		Dispatcher: outbox.NotificationDispatcher{Adapter: adapter},
	}
	if err := publisher.Publish(context.Background(), requestedEvent(outbox.NotificationTransactional), "17"); err != nil {
		t.Fatal(err)
	}
	if resolved != 1 || len(adapter.calls) != 1 {
		t.Fatalf("preference resolutions=%d adapter calls=%d", resolved, len(adapter.calls))
	}
	if adapter.calls[0].ID != "notice-1" || adapter.calls[0].Class != outbox.NotificationTransactional {
		t.Fatalf("wrong notification delivered: %#v", adapter.calls[0])
	}
	if adapter.calls[0].TenantID != "tenant-1" || adapter.calls[0].RecipientID != "identity-1" ||
		adapter.calls[0].MarketID != "DE" || adapter.calls[0].Locale != "de" ||
		adapter.calls[0].Purpose != "service_updates" {
		t.Fatalf("adapter did not receive the exact delivery scope: %#v", adapter.calls[0])
	}
}

func TestPublisherSuppressesOptOutAndIgnoresUnrelatedEvents(t *testing.T) {
	adapter := &recordingAdapter{}
	publisher := Publisher{
		Preferences: preferenceResolverFunc(func(context.Context, Intent) (outbox.NotificationPreferences, error) {
			return outbox.NotificationPreferences{MarketingConsent: outbox.MarketingConsentOptedOut}, nil
		}),
		Dispatcher: outbox.NotificationDispatcher{Adapter: adapter},
	}
	if err := publisher.Publish(context.Background(), requestedEvent(outbox.NotificationMarketing), "17"); err != nil {
		t.Fatal(err)
	}
	if len(adapter.calls) != 0 {
		t.Fatalf("opted-out recipient received %d notifications", len(adapter.calls))
	}
	unrelated := requestedEvent(outbox.NotificationMarketing)
	unrelated.EventType = "order.created"
	if err := publisher.Publish(context.Background(), unrelated, "17"); err != nil {
		t.Fatalf("unrelated event must be ignored: %v", err)
	}
}

func TestPublisherFailsClosedOnMissingPreferenceOrAdapter(t *testing.T) {
	event := requestedEvent(outbox.NotificationMarketing)
	publisher := Publisher{Dispatcher: outbox.NotificationDispatcher{Adapter: &recordingAdapter{}}}
	if err := publisher.Publish(context.Background(), event, "17"); !errors.Is(err, ErrPreferenceResolverNotConfigured) {
		t.Fatalf("missing preference resolver: got %v", err)
	}
	publisher = Publisher{Preferences: preferenceResolverFunc(func(context.Context, Intent) (outbox.NotificationPreferences, error) {
		return outbox.NotificationPreferences{MarketingConsent: outbox.MarketingConsentOptedIn}, nil
	})}
	if err := publisher.Publish(context.Background(), event, "17"); !errors.Is(err, outbox.ErrNotificationAdapterNotConfigured) {
		t.Fatalf("missing adapter: got %v", err)
	}
}

func TestPublisherRejectsInvalidOrMismatchedIntent(t *testing.T) {
	adapter := &recordingAdapter{}
	publisher := Publisher{
		Preferences: preferenceResolverFunc(func(context.Context, Intent) (outbox.NotificationPreferences, error) {
			return outbox.NotificationPreferences{TransactionalEnabled: boolPointer(true)}, nil
		}),
		Dispatcher: outbox.NotificationDispatcher{Adapter: adapter},
	}
	event := requestedEvent(outbox.NotificationTransactional)
	if err := publisher.Publish(context.Background(), event, "wrong-key"); !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("wrong idempotency key: got %v", err)
	}
	event = requestedEvent(outbox.NotificationTransactional)
	event.AggregateID = "another-notification"
	if err := publisher.Publish(context.Background(), event, "17"); !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("aggregate mismatch: got %v", err)
	}
	event = requestedEvent(outbox.NotificationTransactional)
	event.Payload = json.RawMessage(`{"tenant_id":"tenant-1","aggregate":{"type":"notification","id":"notice-1"},"type":"notification.requested"}`)
	if err := publisher.Publish(context.Background(), event, "17"); !errors.Is(err, ErrInvalidIntent) {
		t.Fatalf("malformed envelope: got %v", err)
	}
	if len(adapter.calls) != 0 {
		t.Fatalf("invalid events reached adapter: %d", len(adapter.calls))
	}
}

func boolPointer(value bool) *bool { return &value }

type fakePolicyResolver struct {
	policy consent.Policy
	err    error
}

func (r fakePolicyResolver) ResolveCurrent(_ context.Context, scope consent.Scope) (consent.Policy, error) {
	if r.err != nil {
		return consent.Policy{}, r.err
	}
	if r.policy.Scope != scope {
		return consent.Policy{}, consent.ErrPolicyUnavailable
	}
	return r.policy, nil
}

type fakeConsentRepository struct {
	current consent.Consent
	err     error
}

func (r fakeConsentRepository) Grant(context.Context, consent.Consent, string, string) (consent.Consent, bool, error) {
	return consent.Consent{}, false, errors.New("not implemented")
}
func (r fakeConsentRepository) Revoke(context.Context, consent.Scope, string, string, string, string, time.Time, string, string) (consent.Consent, bool, error) {
	return consent.Consent{}, false, errors.New("not implemented")
}
func (r fakeConsentRepository) Current(context.Context, consent.Scope, string) (consent.Consent, error) {
	return r.current, r.err
}
func (r fakeConsentRepository) Events(context.Context, consent.Scope, string) ([]consent.Event, error) {
	return nil, errors.New("not implemented")
}

type transactionalPreferenceFunc func(context.Context, string, string, string, string) (bool, bool, error)

func (f transactionalPreferenceFunc) CurrentTransactionalEnabled(ctx context.Context, tenant, recipient, market, locale string) (bool, bool, error) {
	return f(ctx, tenant, recipient, market, locale)
}

func TestConsentPreferenceResolverUsesCurrentExactScope(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	scope := consent.Scope{TenantID: "tenant-1", MarketID: "DE", Locale: "de", Purpose: "service_updates"}
	policy := consent.Policy{
		Scope: scope, Version: "v1", DocumentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Status: consent.PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour),
	}
	current := consent.Consent{
		ID: "consent-1", TenantID: scope.TenantID, SubjectID: "identity-1",
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: policy.Version, PolicyPublishedAt: policy.PublishedAt,
		DocumentSHA256: policy.DocumentSHA256, GrantActorID: "identity-1",
		GrantSource: consent.GrantSourceCustomerExplicit, GrantedAt: now.Add(-time.Minute),
	}
	resolver := ConsentPreferenceResolver{
		Consent: consent.Service{
			Policies: fakePolicyResolver{policy: policy},
			Repository: fakeConsentRepository{current: current},
			Now: func() time.Time { return now },
		},
	}
	prefs, err := resolver.Resolve(context.Background(), Intent{
		TenantID: scope.TenantID, RecipientID: "identity-1", MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, Class: outbox.NotificationMarketing,
	})
	if err != nil || prefs.MarketingConsent != outbox.MarketingConsentOptedIn {
		t.Fatalf("current exact-scope consent: prefs=%#v err=%v", prefs, err)
	}

	resolver.Consent.Repository = fakeConsentRepository{err: consent.ErrNotFound}
	prefs, err = resolver.Resolve(context.Background(), Intent{
		TenantID: scope.TenantID, RecipientID: "identity-1", MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, Class: outbox.NotificationMarketing,
	})
	if err != nil || prefs.MarketingConsent != outbox.MarketingConsentOptedOut {
		t.Fatalf("missing consent must suppress marketing: prefs=%#v err=%v", prefs, err)
	}

	stale := current
	stale.PolicyVersion = "v0"
	resolver.Consent.Repository = fakeConsentRepository{current: stale}
	prefs, err = resolver.Resolve(context.Background(), Intent{
		TenantID: scope.TenantID, RecipientID: "identity-1", MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, Class: outbox.NotificationMarketing,
	})
	if err != nil || prefs.MarketingConsent != outbox.MarketingConsentOptedOut {
		t.Fatalf("stale policy consent must suppress marketing: prefs=%#v err=%v", prefs, err)
	}

	resolver.Consent.Policies = fakePolicyResolver{err: consent.ErrPolicyUnavailable}
	if _, err = resolver.Resolve(context.Background(), Intent{
		TenantID: scope.TenantID, RecipientID: "identity-1", MarketID: scope.MarketID,
		Locale: scope.Locale, Purpose: scope.Purpose, Class: outbox.NotificationMarketing,
	}); !errors.Is(err, outbox.ErrPublicationDeferred) {
		t.Fatalf("unavailable policy must defer without delivery: %v", err)
	}
}

func TestConsentPreferenceResolverKeepsTransactionalPreferenceSeparate(t *testing.T) {
	resolver := ConsentPreferenceResolver{
		Transactional: transactionalPreferenceFunc(func(_ context.Context, tenant, recipient, market, locale string) (bool, bool, error) {
			if tenant != "tenant-1" || recipient != "identity-1" || market != "DE" || locale != "de" {
				t.Fatalf("unexpected preference scope: %s %s %s %s", tenant, recipient, market, locale)
			}
			return true, true, nil
		}),
	}
	prefs, err := resolver.Resolve(context.Background(), Intent{
		TenantID: "tenant-1", RecipientID: "identity-1", MarketID: "DE", Locale: "de",
		Class: outbox.NotificationTransactional,
	})
	if err != nil || prefs.TransactionalEnabled == nil || !*prefs.TransactionalEnabled {
		t.Fatalf("explicit transactional preference: prefs=%#v err=%v", prefs, err)
	}
	resolver.Transactional = transactionalPreferenceFunc(func(context.Context, string, string, string, string) (bool, bool, error) {
		return false, true, nil
	})
	prefs, err = resolver.Resolve(context.Background(), Intent{
		TenantID: "tenant-1", RecipientID: "identity-1", MarketID: "DE", Locale: "de",
		Class: outbox.NotificationTransactional,
	})
	if err != nil || prefs.TransactionalEnabled == nil || *prefs.TransactionalEnabled {
		t.Fatalf("explicit transactional opt-out must remain false: prefs=%#v err=%v", prefs, err)
	}
	resolver.Transactional = transactionalPreferenceFunc(func(context.Context, string, string, string, string) (bool, bool, error) {
		return false, false, nil
	})
	prefs, err = resolver.Resolve(context.Background(), Intent{
		TenantID: "tenant-1", RecipientID: "identity-1", MarketID: "DE", Locale: "de",
		Class: outbox.NotificationTransactional,
	})
	if err != nil || prefs.TransactionalEnabled != nil {
		t.Fatalf("unconfigured transactional preference must remain unset: prefs=%#v err=%v", prefs, err)
	}
}
