package marketplace

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

var (
	ErrProfessionalTrackingCipherUnavailable = errors.New("professional tracking encryption is unavailable")
	ErrProfessionalTrackingCipherOutputInvalid = errors.New("professional tracking encryption output is invalid")
)

var (
	professionalTrackingReferencePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$`)
	professionalTrackingFingerprintPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ProfessionalTrackingScope is authenticated server-side and is supplied as
// encryption associated data. It binds ciphertext to one tenant, order,
// assignment, and professional so it cannot be replayed across assignments.
type ProfessionalTrackingScope struct {
	TenantID string
	OrderID string
	AssignmentID string
	ProfessionalIdentityID string
}

func (scope ProfessionalTrackingScope) valid() bool {
	return validTrackingReference(scope.TenantID) &&
		validTrackingReference(scope.OrderID) &&
		validTrackingReference(scope.AssignmentID) &&
		validTrackingReference(scope.ProfessionalIdentityID)
}

// ProfessionalTrackingCiphertext contains only encrypted location material
// and opaque key/fingerprint references. Fingerprint must be a keyed HMAC,
// never a plain hash of low-entropy coordinates.
type ProfessionalTrackingCiphertext struct {
	Ciphertext []byte
	Nonce []byte
	KeyRef string
	Fingerprint string
}

func (value ProfessionalTrackingCiphertext) String() string {
	return "[redacted encrypted professional location]"
}

func (value ProfessionalTrackingCiphertext) GoString() string {
	return "[redacted encrypted professional location]"
}

// ProfessionalTrackingCipher is an adopter-provided envelope-encryption
// boundary. Implementations must authenticate scope as associated data,
// use a separately keyed HMAC for Fingerprint, and fail closed when key
// material or the configured key version is unavailable.
type ProfessionalTrackingCipher interface {
	Encrypt(context.Context, ProfessionalTrackingScope, ProfessionalLocationPoint) (ProfessionalTrackingCiphertext, error)
	Decrypt(context.Context, ProfessionalTrackingScope, ProfessionalTrackingCiphertext) (ProfessionalLocationPoint, error)
}

func ValidateProfessionalTrackingCiphertext(value ProfessionalTrackingCiphertext) error {
	if len(value.Ciphertext) == 0 || len(value.Ciphertext) > 4096 ||
		len(value.Nonce) == 0 || len(value.Nonce) > 64 ||
		!professionalTrackingReferencePattern.MatchString(value.KeyRef) ||
		!professionalTrackingFingerprintPattern.MatchString(value.Fingerprint) {
		return ErrProfessionalTrackingCipherOutputInvalid
	}
	return nil
}

func validTrackingReference(value string) bool {
	return strings.TrimSpace(value) == value && professionalTrackingReferencePattern.MatchString(value)
}

func (scope ProfessionalTrackingScope) String() string {
	return "[redacted professional tracking scope]"
}

func (scope ProfessionalTrackingScope) GoString() string {
	return "[redacted professional tracking scope]"
}

func (value ProfessionalTrackingCiphertext) MarshalJSON() ([]byte, error) {
	return []byte(`{"encrypted_location":"[redacted]"}`), nil
}
