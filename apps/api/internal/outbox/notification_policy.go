package outbox

import "errors"

var ErrNotificationPreferenceNotConfigured = errors.New("notification preference is not configured")
var ErrUnknownNotificationClass = errors.New("unknown notification class")

type NotificationClass string

const (
	NotificationTransactional NotificationClass = "transactional"
	NotificationMarketing    NotificationClass = "marketing"
)

type MarketingConsent string

const (
	MarketingConsentNotConfigured MarketingConsent = "not_configured"
	MarketingConsentOptedIn        MarketingConsent = "opted_in"
	MarketingConsentOptedOut       MarketingConsent = "opted_out"
)

// NotificationPreferences keeps transactional delivery preference separate
// from marketing consent. A nil transactional preference and an unspecified
// marketing consent both fail closed; neither is interpreted as permission.
type NotificationPreferences struct {
	TransactionalEnabled *bool           `json:"transactional_enabled,omitempty"`
	MarketingConsent     MarketingConsent `json:"marketing_consent"`
}

// Allows reports whether a notification class may be delivered under the
// explicitly recorded preference. It does not infer legal basis, consent, or
// a default from the message class.
func (p NotificationPreferences) Allows(class NotificationClass) (bool, error) {
	switch class {
	case NotificationTransactional:
		if p.TransactionalEnabled == nil {
			return false, ErrNotificationPreferenceNotConfigured
		}
		return *p.TransactionalEnabled, nil
	case NotificationMarketing:
		switch p.MarketingConsent {
		case MarketingConsentOptedIn:
			return true, nil
		case MarketingConsentOptedOut:
			return false, nil
		case "", MarketingConsentNotConfigured:
			return false, ErrNotificationPreferenceNotConfigured
		default:
			return false, ErrNotificationPreferenceNotConfigured
		}
	default:
		return false, ErrUnknownNotificationClass
	}
}
