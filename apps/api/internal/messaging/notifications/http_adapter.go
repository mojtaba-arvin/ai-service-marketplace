package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var ErrInvalidHTTPNotificationAdapter = errors.New("invalid HTTP notification adapter configuration")

type HTTPNotificationAdapter struct {
	endpoint *url.URL
	token string
	client *http.Client
}

type notificationRequest struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	RecipientID string `json:"recipient_id"`
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	Purpose string `json:"purpose"`
	Class outbox.NotificationClass `json:"class"`
	Payload json.RawMessage `json:"payload"`
}

func NewHTTPNotificationAdapter(endpoint, token string, client *http.Client) (*HTTPNotificationAdapter, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.User != nil || parsed.Fragment != "" || strings.TrimSpace(token) == "" || strings.TrimSpace(token) != token {
		return nil, ErrInvalidHTTPNotificationAdapter
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	safe := *client
	if safe.Timeout <= 0 {
		safe.Timeout = 10 * time.Second
	}
	safe.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &HTTPNotificationAdapter{endpoint: parsed, token: token, client: &safe}, nil
}

func (a *HTTPNotificationAdapter) Send(ctx context.Context, notification outbox.Notification) error {
	if a == nil || a.endpoint == nil || a.client == nil || a.token == "" ||
		!validIdentifier(notification.ID, 200) ||
		!validIdentifier(notification.TenantID, 120) ||
		!validIdentifier(notification.RecipientID, 120) ||
		!marketPattern.MatchString(notification.MarketID) ||
		!localePattern.MatchString(notification.Locale) ||
		!purposePattern.MatchString(notification.Purpose) ||
		(notification.Class != outbox.NotificationTransactional && notification.Class != outbox.NotificationMarketing) ||
		len(notification.Payload) == 0 || len(notification.Payload) > 64*1024 || !json.Valid(notification.Payload) {
		return outbox.ErrInvalidNotification
	}
	body, err := json.Marshal(notificationRequest{
		ID: notification.ID,
		TenantID: notification.TenantID,
		RecipientID: notification.RecipientID,
		MarketID: notification.MarketID,
		Locale: notification.Locale,
		Purpose: notification.Purpose,
		Class: notification.Class,
		Payload: json.RawMessage(notification.Payload),
	})
	if err != nil {
		return outbox.ErrInvalidNotification
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create notification request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("Idempotency-Key", notification.ID)

	response, err := a.client.Do(request)
	if err != nil {
		return fmt.Errorf("deliver notification %s: %w", notification.ID, err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &outbox.HTTPPublishError{StatusCode: response.StatusCode}
	}
	return nil
}
