package growth

import (
	"errors"
	"testing"
	"time"
)

func TestNewReferralTokenUsesCanonicalOpaque256BitValue(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	value, err := NewReferralToken(now.Add(24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(value.Token) != 43 {
		t.Fatalf("token length = %d, want 43", len(value.Token))
	}
	hash, err := HashReferralToken(value.Token)
	if err != nil {
		t.Fatal(err)
	}
	if hash != value.Hash {
		t.Fatal("stored token digest does not match the canonical raw token")
	}
	if value.ExpiresAt.Location() != time.UTC || value.ExpiresAt.Nanosecond() != 0 {
		t.Fatalf("expiry was not normalized to UTC microseconds: %s", value.ExpiresAt)
	}
}

func TestHashReferralTokenRejectsMalformedAndNonCanonicalValues(t *testing.T) {
	cases := []string{"", "not-a-token", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA+"}
	for _, value := range cases {
		if _, err := HashReferralToken(value); !errors.Is(err, ErrInvalidReferralToken) {
			t.Errorf("HashReferralToken(%q) error = %v, want ErrInvalidReferralToken", value, err)
		}
	}
}

func TestNewReferralTokenRequiresExplicitFutureExpiry(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	for _, expiry := range []time.Time{{}, now, now.Add(-time.Second)} {
		if _, err := NewReferralToken(expiry, now); !errors.Is(err, ErrInvalidReferralExpiry) {
			t.Errorf("NewReferralToken(%s) error = %v, want ErrInvalidReferralExpiry", expiry, err)
		}
	}
}

func TestValidateReferralActorsRejectsSelfReferralAndMissingIdentity(t *testing.T) {
	if err := ValidateReferralActors("inviter", "inviter"); !errors.Is(err, ErrReferralSelfReferral) {
		t.Fatalf("self-referral error = %v", err)
	}
	if err := ValidateReferralActors("inviter", ""); !errors.Is(err, ErrInvalidReferralToken) {
		t.Fatalf("missing invitee error = %v", err)
	}
	if err := ValidateReferralActors("inviter", "invitee"); err != nil {
		t.Fatalf("valid actors rejected: %v", err)
	}
}
