package notifications

import (
	"context"
	"errors"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var ErrTransactionalPreferenceUnavailable = errors.New("transactional notification preference store is not configured")

type TransactionalPreferenceReader interface {
	CurrentTransactionalEnabled(context.Context, string, string, string, string) (enabled bool, configured bool, err error)
}

type TransactionalPreferenceStore interface {
	TransactionalPreferenceReader
	ValidateTransactionalScope(context.Context, string, string) error
	SetTransactionalEnabled(context.Context, string, string, string, string, string, bool) error
}

// ConsentPreferenceResolver reads transactional delivery preference from its
// dedicated preference boundary and marketing consent from the platform-owned
// purpose-specific consent service. It never treats one as permission for the
// other and performs the marketing consent check at dispatch time.
type ConsentPreferenceResolver struct {
	Consent       consent.Service
	Transactional TransactionalPreferenceReader
}

func (r ConsentPreferenceResolver) Resolve(ctx context.Context, intent Intent) (outbox.NotificationPreferences, error) {
	switch intent.Class {
	case outbox.NotificationTransactional:
		if r.Transactional == nil {
			return outbox.NotificationPreferences{}, ErrTransactionalPreferenceUnavailable
		}
		enabled, configured, err := r.Transactional.CurrentTransactionalEnabled(
			ctx, intent.TenantID, intent.RecipientID, intent.MarketID, intent.Locale,
		)
		if err != nil {
			return outbox.NotificationPreferences{}, err
		}
		if !configured {
			return outbox.NotificationPreferences{}, nil
		}
		return outbox.NotificationPreferences{TransactionalEnabled: &enabled}, nil

	case outbox.NotificationMarketing:
		if r.Consent.Policies == nil || r.Consent.Repository == nil {
			return outbox.NotificationPreferences{}, outbox.ErrPublicationDeferred
		}
		scope := consent.Scope{
			TenantID: intent.TenantID, MarketID: intent.MarketID,
			Locale: intent.Locale, Purpose: intent.Purpose,
		}
		_, err := r.Consent.Require(ctx, scope, intent.RecipientID)
		if errors.Is(err, consent.ErrConsentRequired) {
			return outbox.NotificationPreferences{MarketingConsent: outbox.MarketingConsentOptedOut}, nil
		}
		if err != nil {
			if errors.Is(err, consent.ErrPolicyUnavailable) {
				return outbox.NotificationPreferences{}, outbox.ErrPublicationDeferred
			}
			return outbox.NotificationPreferences{}, err
		}
		return outbox.NotificationPreferences{MarketingConsent: outbox.MarketingConsentOptedIn}, nil

	default:
		return outbox.NotificationPreferences{}, outbox.ErrUnknownNotificationClass
	}
}
