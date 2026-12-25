package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/notifications"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var notificationPurposePattern = regexp.MustCompile("^[a-z][a-z0-9._-]{0,63}$")

// defaultNotificationLocaleTx returns only the market's explicitly configured
// default locale when that exact locale is configured. It never infers a locale.
func defaultNotificationLocaleTx(ctx context.Context, tx pgx.Tx, marketID string) (string, bool, error) {
	marketID = strings.ToUpper(strings.TrimSpace(marketID))
	var locale string
	err := tx.QueryRow(ctx, `
		SELECT m.default_locale
		FROM markets m
		JOIN market_locales l ON l.market_code=m.code AND l.locale=m.default_locale
		WHERE m.code=$1 AND m.enabled=true AND l.is_default=true
	`, marketID).Scan(&locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	locale = normalizeMarketLocale(locale)
	if !marketLocalePattern.MatchString(locale) {
		return "", false, nil
	}
	return locale, true, nil
}

// appendTransactionalNotification appends a canonical notification intent in
// the same transaction as the domain event/aggregate mutation. The recipient,
// market and locale must be resolved by the producer from authoritative rows.
func appendTransactionalNotification(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, recipientID, marketID, locale, purpose string,
	payload json.RawMessage,
) error {
	tenantID = strings.TrimSpace(tenantID)
	recipientID = strings.TrimSpace(recipientID)
	marketID = strings.ToUpper(strings.TrimSpace(marketID))
	locale = normalizeMarketLocale(locale)
	if tenantID == "" || len(tenantID) > 120 || recipientID == "" || len(recipientID) > 120 ||
		!marketCodePattern.MatchString(marketID) || !marketLocalePattern.MatchString(locale) ||
		!notificationPurposePattern.MatchString(purpose) || len(payload) == 0 || len(payload) > 64*1024 || !json.Valid(payload) {
		return outbox.ErrInvalidPolicy
	}
	notificationID, err := newID()
	if err != nil {
		return err
	}
	eventID, err := newID()
	if err != nil {
		return err
	}
	data, err := json.Marshal(struct {
		NotificationID string          `json:"notification_id"`
		RecipientID string             `json:"recipient_id"`
		MarketID string                `json:"market_id"`
		Locale string                  `json:"locale"`
		Purpose string                 `json:"purpose"`
		Class outbox.NotificationClass `json:"class"`
		Payload json.RawMessage        `json:"payload"`
	}{
		NotificationID: notificationID,
		RecipientID: recipientID,
		MarketID: marketID,
		Locale: locale,
		Purpose: purpose,
		Class: outbox.NotificationTransactional,
		Payload: payload,
	})
	if err != nil {
		return err
	}
	return appendDomainNotificationEvent(ctx, tx, eventID, notificationID, tenantID, data)
}

func appendDomainNotificationEvent(
	ctx context.Context, tx pgx.Tx, eventID, notificationID, tenantID string, data json.RawMessage,
) error {
	_, err := outbox.AppendDomainEvent(ctx, tx, outbox.DomainEvent{
		ID: eventID,
		Type: notifications.EventTypeRequested,
		Version: 1,
		OccurredAt: time.Now().UTC(),
		TenantID: tenantID,
		Aggregate: outbox.EventAggregate{Type: "notification", ID: notificationID},
		Data: data,
	})
	return err
}
