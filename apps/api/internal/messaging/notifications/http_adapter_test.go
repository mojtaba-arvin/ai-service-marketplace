package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

func validHTTPNotification() outbox.Notification {
	return outbox.Notification{
		ID: "notice-1",
		TenantID: "tenant-1",
		RecipientID: "identity-1",
		MarketID: "DE",
		Locale: "de",
		Purpose: "service_updates",
		Class: outbox.NotificationTransactional,
		Payload: []byte(`{"template":"order-update","order_ref":"order-1"}`),
	}
}

func TestHTTPNotificationAdapterSendsExactScopeAndStableIdempotencyKey(t *testing.T) {
	var received notificationRequest
	var idempotencyKey, authorization string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s, want POST", r.Method)
		}
		idempotencyKey = r.Header.Get("Idempotency-Key")
		authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode notification request: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	adapter, err := NewHTTPNotificationAdapter(server.URL, "test-token", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	notification := validHTTPNotification()
	if err = adapter.Send(context.Background(), notification); err != nil {
		t.Fatal(err)
	}
	if idempotencyKey != notification.ID {
		t.Fatalf("idempotency key=%q, want %q", idempotencyKey, notification.ID)
	}
	if authorization != "Bearer test-token" {
		t.Fatalf("authorization header=%q", authorization)
	}
	if received.ID != notification.ID || received.TenantID != notification.TenantID ||
		received.RecipientID != notification.RecipientID || received.MarketID != notification.MarketID ||
		received.Locale != notification.Locale || received.Purpose != notification.Purpose ||
		received.Class != notification.Class || string(received.Payload) != string(notification.Payload) {
		t.Fatalf("adapter changed notification scope or payload: %#v", received)
	}
}

func TestHTTPNotificationAdapterRequiresHTTPSAndExplicitCredentials(t *testing.T) {
	for _, test := range []struct {
		endpoint string
		token string
	}{
		{endpoint: "http://example.test/notify", token: "secret"},
		{endpoint: "https://example.test/notify"},
		{endpoint: "https://user:pass@example.test/notify", token: "secret"},
		{endpoint: "https://example.test/notify#fragment", token: "secret"},
	} {
		if _, err := NewHTTPNotificationAdapter(test.endpoint, test.token, nil); !errors.Is(err, ErrInvalidHTTPNotificationAdapter) {
			t.Fatalf("endpoint=%q token-present=%t: got %v", test.endpoint, test.token != "", err)
		}
	}
}

func TestHTTPNotificationAdapterUsesOutboxRetryClassification(t *testing.T) {
	for _, test := range []struct {
		status int
		retryable bool
	}{
		{status: http.StatusServiceUnavailable, retryable: true},
		{status: http.StatusTooManyRequests, retryable: true},
		{status: http.StatusBadRequest, retryable: false},
	} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(test.status)
		}))
		adapter, err := NewHTTPNotificationAdapter(server.URL, "test-token", server.Client())
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		err = adapter.Send(context.Background(), validHTTPNotification())
		server.Close()
		var responseErr *outbox.HTTPPublishError
		if !errors.As(err, &responseErr) || responseErr.StatusCode != test.status {
			t.Fatalf("status=%d: got %v", test.status, err)
		}
		if outbox.RetryableHTTP(err) != test.retryable {
			t.Fatalf("status=%d retryable=%t, want %t", test.status, outbox.RetryableHTTP(err), test.retryable)
		}
	}
}

func TestHTTPNotificationAdapterRejectsInvalidNotificationBeforeNetwork(t *testing.T) {
	adapter, err := NewHTTPNotificationAdapter("https://example.test/notify", "test-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	notification := validHTTPNotification()
	notification.RecipientID = ""
	if err = adapter.Send(context.Background(), notification); !errors.Is(err, outbox.ErrInvalidNotification) {
		t.Fatalf("got %v, want invalid notification", err)
	}
}

func TestHTTPNotificationAdapterDoesNotFollowRedirects(t *testing.T) {
	var targetCalls int
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetCalls++
		w.WriteHeader(http.StatusAccepted)
	}))
	defer target.Close()

	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()

	adapter, err := NewHTTPNotificationAdapter(redirect.URL, "test-token", redirect.Client())
	if err != nil {
		t.Fatal(err)
	}
	err = adapter.Send(context.Background(), validHTTPNotification())
	var responseErr *outbox.HTTPPublishError
	if !errors.As(err, &responseErr) || responseErr.StatusCode != http.StatusFound {
		t.Fatalf("redirect response must be surfaced, got %v", err)
	}
	if targetCalls != 0 {
		t.Fatalf("adapter followed a redirect to another endpoint %d times", targetCalls)
	}
}
