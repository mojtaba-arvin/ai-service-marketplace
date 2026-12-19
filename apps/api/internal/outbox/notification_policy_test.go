package outbox

import (
	"errors"
	"testing"
)

func boolPointer(value bool) *bool { return &value }

func TestNotificationPreferencesKeepTransactionalAndMarketingSeparate(t *testing.T) {
	tests := []struct {
		name      string
		prefs     NotificationPreferences
		class     NotificationClass
		want      bool
		wantError error
	}{
		{
			name:  "transactional enabled does not imply marketing consent",
			prefs: NotificationPreferences{TransactionalEnabled: boolPointer(true)},
			class: NotificationMarketing,
			wantError: ErrNotificationPreferenceNotConfigured,
		},
		{
			name:  "marketing opt-in does not enable transactional delivery",
			prefs: NotificationPreferences{MarketingConsent: MarketingConsentOptedIn},
			class: NotificationTransactional,
			wantError: ErrNotificationPreferenceNotConfigured,
		},
		{
			name:  "explicit transactional preference allows delivery",
			prefs: NotificationPreferences{TransactionalEnabled: boolPointer(true)},
			class: NotificationTransactional,
			want:  true,
		},
		{
			name:  "explicit transactional opt-out denies delivery",
			prefs: NotificationPreferences{TransactionalEnabled: boolPointer(false)},
			class: NotificationTransactional,
			want:  false,
		},
		{
			name:  "marketing requires explicit opt-in",
			prefs: NotificationPreferences{MarketingConsent: MarketingConsentOptedIn},
			class: NotificationMarketing,
			want:  true,
		},
		{
			name:  "marketing opt-out denies delivery",
			prefs: NotificationPreferences{MarketingConsent: MarketingConsentOptedOut},
			class: NotificationMarketing,
			want:  false,
		},
		{
			name:  "unset marketing consent fails closed",
			prefs: NotificationPreferences{},
			class: NotificationMarketing,
			wantError: ErrNotificationPreferenceNotConfigured,
		},
		{
			name:  "unknown class is rejected",
			prefs: NotificationPreferences{TransactionalEnabled: boolPointer(true)},
			class: NotificationClass("unknown"),
			wantError: ErrUnknownNotificationClass,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.prefs.Allows(test.class)
			if !errors.Is(err, test.wantError) {
				t.Fatalf("Allows() error = %v, want %v", err, test.wantError)
			}
			if got != test.want {
				t.Fatalf("Allows() = %v, want %v", got, test.want)
			}
		})
	}
}
