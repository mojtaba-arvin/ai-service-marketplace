package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const EventTypeRequested = "notification.requested"

var (
	ErrInvalidIntent = errors.New("invalid notification intent")
	ErrPreferenceResolverNotConfigured = errors.New("notification preference resolver is not configured")
)

type Intent struct {
	ID          string
	TenantID    string
	RecipientID string
	MarketID    string
	Locale      string
	Purpose     string
	Class       outbox.NotificationClass
	Payload     json.RawMessage
}

type intentData struct {
	NotificationID string          `json:"notification_id"`
	RecipientID    string          `json:"recipient_id"`
	MarketID       string          `json:"market_id"`
	Locale         string          `json:"locale"`
	Purpose        string          `json:"purpose"`
	Class          outbox.NotificationClass `json:"class"`
	Payload        json.RawMessage `json:"payload"`
}

type PreferenceResolver interface {
	Resolve(context.Context, Intent) (outbox.NotificationPreferences, error)
}

type Publisher struct {
	Preferences PreferenceResolver
	Dispatcher  outbox.NotificationDispatcher
}

var _ outbox.Publisher = Publisher{}

func (p Publisher) Publish(ctx context.Context, event outbox.Event, idempotencyKey string) error {
	if event.EventType != EventTypeRequested {
		return nil
	}
	if event.ID <= 0 || idempotencyKey != fmt.Sprint(event.ID) {
		return ErrInvalidIntent
	}
	if p.Preferences == nil {
		return ErrPreferenceResolverNotConfigured
	}
	if p.Dispatcher.Adapter == nil {
		return outbox.ErrNotificationAdapterNotConfigured
	}

	intent, err := decodeIntent(event)
	if err != nil {
		return err
	}
	preferences, err := p.Preferences.Resolve(ctx, intent)
	if err != nil {
		return err
	}
	return p.Dispatcher.Dispatch(ctx, preferences, outbox.Notification{
		ID: intent.ID, Class: intent.Class, Payload: intent.Payload,
	})
}

func decodeIntent(event outbox.Event) (Intent, error) {
	var envelope outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &envelope); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := outbox.ValidateDomainEvent(envelope); err != nil ||
		envelope.Type != EventTypeRequested ||
		event.EventType != envelope.Type ||
		event.AggregateType != envelope.Aggregate.Type ||
		event.AggregateID != envelope.Aggregate.ID ||
		envelope.Aggregate.Type != "notification" {
		return Intent{}, ErrInvalidIntent
	}

	var data intentData
	decoder := json.NewDecoder(bytes.NewReader(envelope.Data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Intent{}, ErrInvalidIntent
	}
	if !validIdentifier(data.NotificationID, 200) ||
		!validIdentifier(data.RecipientID, 120) ||
		!marketPattern.MatchString(data.MarketID) ||
		!localePattern.MatchString(data.Locale) ||
		!purposePattern.MatchString(data.Purpose) ||
		envelope.Aggregate.ID != data.NotificationID ||
		len(data.Payload) == 0 || len(data.Payload) > 64*1024 || !json.Valid(data.Payload) {
		return Intent{}, ErrInvalidIntent
	}
	if data.Class != outbox.NotificationTransactional && data.Class != outbox.NotificationMarketing {
		return Intent{}, ErrInvalidIntent
	}
	return Intent{
		ID: data.NotificationID, TenantID: envelope.TenantID,
		RecipientID: data.RecipientID, MarketID: data.MarketID,
		Locale: data.Locale, Purpose: data.Purpose,
		Class: data.Class, Payload: append(json.RawMessage(nil), data.Payload...),
	}, nil
}

var (
	identifierPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const EventTypeRequested = "notification.requested"

var (
	ErrInvalidIntent = errors.New("invalid notification intent")
	ErrPreferenceResolverNotConfigured = errors.New("notification preference resolver is not configured")
)

type Intent struct {
	ID          string
	TenantID    string
	RecipientID string
	MarketID    string
	Locale      string
	Purpose     string
	Class       outbox.NotificationClass
	Payload     json.RawMessage
}

type intentData struct {
	NotificationID string          `json:"notification_id"`
	RecipientID    string          `json:"recipient_id"`
	MarketID       string          `json:"market_id"`
	Locale         string          `json:"locale"`
	Purpose        string          `json:"purpose"`
	Class          outbox.NotificationClass `json:"class"`
	Payload        json.RawMessage `json:"payload"`
}

type PreferenceResolver interface {
	Resolve(context.Context, Intent) (outbox.NotificationPreferences, error)
}

type Publisher struct {
	Preferences PreferenceResolver
	Dispatcher  outbox.NotificationDispatcher
}

var _ outbox.Publisher = Publisher{}

func (p Publisher) Publish(ctx context.Context, event outbox.Event, idempotencyKey string) error {
	if event.EventType != EventTypeRequested {
		return nil
	}
	if event.ID <= 0 || idempotencyKey != fmt.Sprint(event.ID) {
		return ErrInvalidIntent
	}
	if p.Preferences == nil {
		return ErrPreferenceResolverNotConfigured
	}
	if p.Dispatcher.Adapter == nil {
		return outbox.ErrNotificationAdapterNotConfigured
	}

	intent, err := decodeIntent(event)
	if err != nil {
		return err
	}
	preferences, err := p.Preferences.Resolve(ctx, intent)
	if err != nil {
		return err
	}
	return p.Dispatcher.Dispatch(ctx, preferences, outbox.Notification{
		ID: intent.ID, Class: intent.Class, Payload: intent.Payload,
	})
}

func decodeIntent(event outbox.Event) (Intent, error) {
	var envelope outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &envelope); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := outbox.ValidateDomainEvent(envelope); err != nil ||
		envelope.Type != EventTypeRequested ||
		event.EventType != envelope.Type ||
		event.AggregateType != envelope.Aggregate.Type ||
		event.AggregateID != envelope.Aggregate.ID ||
		envelope.Aggregate.Type != "notification" {
		return Intent{}, ErrInvalidIntent
	}

	var data intentData
	decoder := json.NewDecoder(bytes.NewReader(envelope.Data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Intent{}, ErrInvalidIntent
	}
	if !validIdentifier(data.NotificationID, 200) ||
		!validIdentifier(data.RecipientID, 120) ||
		!validIdentifier(data.MarketID, 8) ||
		!validIdentifier(data.Locale, 16) ||
		!validIdentifier(data.Purpose, 64) ||
		envelope.Aggregate.ID != data.NotificationID ||
		len(data.Payload) == 0 || len(data.Payload) > 64*1024 || !json.Valid(data.Payload) {
		return Intent{}, ErrInvalidIntent
	}
	if data.Class != outbox.NotificationTransactional && data.Class != outbox.NotificationMarketing {
		return Intent{}, ErrInvalidIntent
	}
	return Intent{
		ID: data.NotificationID, TenantID: envelope.TenantID,
		RecipientID: data.RecipientID, MarketID: data.MarketID,
		Locale: data.Locale, Purpose: data.Purpose,
		Class: data.Class, Payload: append(json.RawMessage(nil), data.Payload...),
	}, nil
}

)
	marketPattern = regexp.MustCompile(`^[A-Z]{2,8}package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const EventTypeRequested = "notification.requested"

var (
	ErrInvalidIntent = errors.New("invalid notification intent")
	ErrPreferenceResolverNotConfigured = errors.New("notification preference resolver is not configured")
)

type Intent struct {
	ID          string
	TenantID    string
	RecipientID string
	MarketID    string
	Locale      string
	Purpose     string
	Class       outbox.NotificationClass
	Payload     json.RawMessage
}

type intentData struct {
	NotificationID string          `json:"notification_id"`
	RecipientID    string          `json:"recipient_id"`
	MarketID       string          `json:"market_id"`
	Locale         string          `json:"locale"`
	Purpose        string          `json:"purpose"`
	Class          outbox.NotificationClass `json:"class"`
	Payload        json.RawMessage `json:"payload"`
}

type PreferenceResolver interface {
	Resolve(context.Context, Intent) (outbox.NotificationPreferences, error)
}

type Publisher struct {
	Preferences PreferenceResolver
	Dispatcher  outbox.NotificationDispatcher
}

var _ outbox.Publisher = Publisher{}

func (p Publisher) Publish(ctx context.Context, event outbox.Event, idempotencyKey string) error {
	if event.EventType != EventTypeRequested {
		return nil
	}
	if event.ID <= 0 || idempotencyKey != fmt.Sprint(event.ID) {
		return ErrInvalidIntent
	}
	if p.Preferences == nil {
		return ErrPreferenceResolverNotConfigured
	}
	if p.Dispatcher.Adapter == nil {
		return outbox.ErrNotificationAdapterNotConfigured
	}

	intent, err := decodeIntent(event)
	if err != nil {
		return err
	}
	preferences, err := p.Preferences.Resolve(ctx, intent)
	if err != nil {
		return err
	}
	return p.Dispatcher.Dispatch(ctx, preferences, outbox.Notification{
		ID: intent.ID, Class: intent.Class, Payload: intent.Payload,
	})
}

func decodeIntent(event outbox.Event) (Intent, error) {
	var envelope outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &envelope); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := outbox.ValidateDomainEvent(envelope); err != nil ||
		envelope.Type != EventTypeRequested ||
		event.EventType != envelope.Type ||
		event.AggregateType != envelope.Aggregate.Type ||
		event.AggregateID != envelope.Aggregate.ID ||
		envelope.Aggregate.Type != "notification" {
		return Intent{}, ErrInvalidIntent
	}

	var data intentData
	decoder := json.NewDecoder(bytes.NewReader(envelope.Data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Intent{}, ErrInvalidIntent
	}
	if !validIdentifier(data.NotificationID, 200) ||
		!validIdentifier(data.RecipientID, 120) ||
		!validIdentifier(data.MarketID, 8) ||
		!validIdentifier(data.Locale, 16) ||
		!validIdentifier(data.Purpose, 64) ||
		envelope.Aggregate.ID != data.NotificationID ||
		len(data.Payload) == 0 || len(data.Payload) > 64*1024 || !json.Valid(data.Payload) {
		return Intent{}, ErrInvalidIntent
	}
	if data.Class != outbox.NotificationTransactional && data.Class != outbox.NotificationMarketing {
		return Intent{}, ErrInvalidIntent
	}
	return Intent{
		ID: data.NotificationID, TenantID: envelope.TenantID,
		RecipientID: data.RecipientID, MarketID: data.MarketID,
		Locale: data.Locale, Purpose: data.Purpose,
		Class: data.Class, Payload: append(json.RawMessage(nil), data.Payload...),
	}, nil
}

)
	localePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const EventTypeRequested = "notification.requested"

var (
	ErrInvalidIntent = errors.New("invalid notification intent")
	ErrPreferenceResolverNotConfigured = errors.New("notification preference resolver is not configured")
)

type Intent struct {
	ID          string
	TenantID    string
	RecipientID string
	MarketID    string
	Locale      string
	Purpose     string
	Class       outbox.NotificationClass
	Payload     json.RawMessage
}

type intentData struct {
	NotificationID string          `json:"notification_id"`
	RecipientID    string          `json:"recipient_id"`
	MarketID       string          `json:"market_id"`
	Locale         string          `json:"locale"`
	Purpose        string          `json:"purpose"`
	Class          outbox.NotificationClass `json:"class"`
	Payload        json.RawMessage `json:"payload"`
}

type PreferenceResolver interface {
	Resolve(context.Context, Intent) (outbox.NotificationPreferences, error)
}

type Publisher struct {
	Preferences PreferenceResolver
	Dispatcher  outbox.NotificationDispatcher
}

var _ outbox.Publisher = Publisher{}

func (p Publisher) Publish(ctx context.Context, event outbox.Event, idempotencyKey string) error {
	if event.EventType != EventTypeRequested {
		return nil
	}
	if event.ID <= 0 || idempotencyKey != fmt.Sprint(event.ID) {
		return ErrInvalidIntent
	}
	if p.Preferences == nil {
		return ErrPreferenceResolverNotConfigured
	}
	if p.Dispatcher.Adapter == nil {
		return outbox.ErrNotificationAdapterNotConfigured
	}

	intent, err := decodeIntent(event)
	if err != nil {
		return err
	}
	preferences, err := p.Preferences.Resolve(ctx, intent)
	if err != nil {
		return err
	}
	return p.Dispatcher.Dispatch(ctx, preferences, outbox.Notification{
		ID: intent.ID, Class: intent.Class, Payload: intent.Payload,
	})
}

func decodeIntent(event outbox.Event) (Intent, error) {
	var envelope outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &envelope); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := outbox.ValidateDomainEvent(envelope); err != nil ||
		envelope.Type != EventTypeRequested ||
		event.EventType != envelope.Type ||
		event.AggregateType != envelope.Aggregate.Type ||
		event.AggregateID != envelope.Aggregate.ID ||
		envelope.Aggregate.Type != "notification" {
		return Intent{}, ErrInvalidIntent
	}

	var data intentData
	decoder := json.NewDecoder(bytes.NewReader(envelope.Data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Intent{}, ErrInvalidIntent
	}
	if !validIdentifier(data.NotificationID, 200) ||
		!validIdentifier(data.RecipientID, 120) ||
		!validIdentifier(data.MarketID, 8) ||
		!validIdentifier(data.Locale, 16) ||
		!validIdentifier(data.Purpose, 64) ||
		envelope.Aggregate.ID != data.NotificationID ||
		len(data.Payload) == 0 || len(data.Payload) > 64*1024 || !json.Valid(data.Payload) {
		return Intent{}, ErrInvalidIntent
	}
	if data.Class != outbox.NotificationTransactional && data.Class != outbox.NotificationMarketing {
		return Intent{}, ErrInvalidIntent
	}
	return Intent{
		ID: data.NotificationID, TenantID: envelope.TenantID,
		RecipientID: data.RecipientID, MarketID: data.MarketID,
		Locale: data.Locale, Purpose: data.Purpose,
		Class: data.Class, Payload: append(json.RawMessage(nil), data.Payload...),
	}, nil
}

)
	purposePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const EventTypeRequested = "notification.requested"

var (
	ErrInvalidIntent = errors.New("invalid notification intent")
	ErrPreferenceResolverNotConfigured = errors.New("notification preference resolver is not configured")
)

type Intent struct {
	ID          string
	TenantID    string
	RecipientID string
	MarketID    string
	Locale      string
	Purpose     string
	Class       outbox.NotificationClass
	Payload     json.RawMessage
}

type intentData struct {
	NotificationID string          `json:"notification_id"`
	RecipientID    string          `json:"recipient_id"`
	MarketID       string          `json:"market_id"`
	Locale         string          `json:"locale"`
	Purpose        string          `json:"purpose"`
	Class          outbox.NotificationClass `json:"class"`
	Payload        json.RawMessage `json:"payload"`
}

type PreferenceResolver interface {
	Resolve(context.Context, Intent) (outbox.NotificationPreferences, error)
}

type Publisher struct {
	Preferences PreferenceResolver
	Dispatcher  outbox.NotificationDispatcher
}

var _ outbox.Publisher = Publisher{}

func (p Publisher) Publish(ctx context.Context, event outbox.Event, idempotencyKey string) error {
	if event.EventType != EventTypeRequested {
		return nil
	}
	if event.ID <= 0 || idempotencyKey != fmt.Sprint(event.ID) {
		return ErrInvalidIntent
	}
	if p.Preferences == nil {
		return ErrPreferenceResolverNotConfigured
	}
	if p.Dispatcher.Adapter == nil {
		return outbox.ErrNotificationAdapterNotConfigured
	}

	intent, err := decodeIntent(event)
	if err != nil {
		return err
	}
	preferences, err := p.Preferences.Resolve(ctx, intent)
	if err != nil {
		return err
	}
	return p.Dispatcher.Dispatch(ctx, preferences, outbox.Notification{
		ID: intent.ID, Class: intent.Class, Payload: intent.Payload,
	})
}

func decodeIntent(event outbox.Event) (Intent, error) {
	var envelope outbox.DomainEvent
	if err := json.Unmarshal(event.Payload, &envelope); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := outbox.ValidateDomainEvent(envelope); err != nil ||
		envelope.Type != EventTypeRequested ||
		event.EventType != envelope.Type ||
		event.AggregateType != envelope.Aggregate.Type ||
		event.AggregateID != envelope.Aggregate.ID ||
		envelope.Aggregate.Type != "notification" {
		return Intent{}, ErrInvalidIntent
	}

	var data intentData
	decoder := json.NewDecoder(bytes.NewReader(envelope.Data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return Intent{}, ErrInvalidIntent
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Intent{}, ErrInvalidIntent
	}
	if !validIdentifier(data.NotificationID, 200) ||
		!validIdentifier(data.RecipientID, 120) ||
		!validIdentifier(data.MarketID, 8) ||
		!validIdentifier(data.Locale, 16) ||
		!validIdentifier(data.Purpose, 64) ||
		envelope.Aggregate.ID != data.NotificationID ||
		len(data.Payload) == 0 || len(data.Payload) > 64*1024 || !json.Valid(data.Payload) {
		return Intent{}, ErrInvalidIntent
	}
	if data.Class != outbox.NotificationTransactional && data.Class != outbox.NotificationMarketing {
		return Intent{}, ErrInvalidIntent
	}
	return Intent{
		ID: data.NotificationID, TenantID: envelope.TenantID,
		RecipientID: data.RecipientID, MarketID: data.MarketID,
		Locale: data.Locale, Purpose: data.Purpose,
		Class: data.Class, Payload: append(json.RawMessage(nil), data.Payload...),
	}, nil
}

)
)

func validIdentifier(value string, max int) bool {
	return len(value) > 0 && len(value) <= max && identifierPattern.MatchString(value)
}
