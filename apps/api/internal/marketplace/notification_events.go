package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

// defaultNotificationLocaleTx returns only the market's explicitly configured
// default locale when that exact locale is enabled. It never infers a locale.
func defaultNotificationLocaleTx(ctx context.Context, tx pgx.Tx, marketID string) (string, bool, error) {
	var locale string
	err := tx.QueryRow(ctx, `
		SELECT m.default_locale
		FROM markets m
		JOIN market_locales l ON l.market_code=m.code AND l.locale=m.default_locale
		WHERE m.code=$1 AND m.enabled=true
	`, marketID).Scan(&locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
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
	if tenantID == "" || recipientID == "" || marketID == "" || locale == "" || purpose == "" ||
		len(payload) == 0 || !json.Valid(payload) {
		return errors.New("notification recipient and exact scope are required")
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
	return appendNotificationDomainEvent(ctx, tx, outbox.DomainEvent{
		ID: eventID,
		Type: "notification.requested",
		Version: 1,
		OccurredAt: time.Now().UTC(),
		TenantID: tenantID,
		Aggregate: outbox.EventAggregate{Type: "notification", ID: notificationID},
		Data: data,
	})
}

// Kept as a small wrapper to make the canonical append operation easy to test.
var appendNotificationDomainEvent = outbox.AppendDomainEvent
