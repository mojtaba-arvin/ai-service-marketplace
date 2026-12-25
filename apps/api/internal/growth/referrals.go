package growth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

)

const ReferralRuleVersion = "referral-first-order-v1"

var (
	ErrInvalidReferralToken = errors.New("invalid referral token")
	ErrInvalidReferralExpiry = errors.New("referral token expiry must be explicitly set in the future")
	ErrReferralSelfReferral = errors.New("self-referral is not eligible")
	ErrReferralForbidden = errors.New("customer membership is required")
	ErrReferralServiceUnavailable = errors.New("referral service is unavailable")
	ErrReferralTokenNotFound = errors.New("referral token not found")
	ErrReferralAttributionConflict = errors.New("referral attribution already exists with different provenance")
)

// ReferralTokenValue contains the one-time token returned to its inviter.
// Only its SHA-256 digest is persisted.
type ReferralTokenValue struct {
	Token     string
	Hash      [32]byte
	ExpiresAt time.Time
}

// NewReferralToken creates an opaque 256-bit token. The raw value is returned
// once; callers must never log or persist it.
func NewReferralToken(expiresAt, now time.Time) (ReferralTokenValue, error) {
	expiresAt = expiresAt.UTC().Truncate(time.Microsecond)
	now = now.UTC().Truncate(time.Microsecond)
	if expiresAt.IsZero() || !expiresAt.After(now) {
		return ReferralTokenValue{}, ErrInvalidReferralExpiry
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ReferralTokenValue{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	return ReferralTokenValue{Token: token, Hash: sha256.Sum256(raw[:]), ExpiresAt: expiresAt}, nil
}

// HashReferralToken validates the canonical URL-safe token representation
// before hashing it. This prevents alternate encodings from becoming aliases.
func HashReferralToken(token string) ([32]byte, error) {
	var zero [32]byte
	token = strings.TrimSpace(token)
	if len(token) != 43 {
		return zero, ErrInvalidReferralToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return zero, ErrInvalidReferralToken
	}
	return sha256.Sum256(raw), nil
}

func ValidateReferralActors(inviterIdentityID, inviteeIdentityID string) error {
	inviterIdentityID = strings.TrimSpace(inviterIdentityID)
	inviteeIdentityID = strings.TrimSpace(inviteeIdentityID)
	if inviterIdentityID == "" || inviteeIdentityID == "" {
		return ErrInvalidReferralToken
	}
	if inviterIdentityID == inviteeIdentityID {
		return ErrReferralSelfReferral
	}
	return nil
}
