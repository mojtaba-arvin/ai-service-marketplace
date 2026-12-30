package marketplace

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"strings"
	"time"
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

type AESGCMProfessionalTrackingCipher struct {
	activeKeyRef string
	encryptionKeys map[string][]byte
	fingerprintKey []byte
}

type professionalLocationCipherPayload struct {
	Latitude float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	AccuracyMeters float64 `json:"accuracy_meters"`
	CapturedAt time.Time `json:"captured_at"`
}

func NewAESGCMProfessionalTrackingCipher(activeKeyRef string, encryptionKeys map[string][]byte, fingerprintKey []byte) (*AESGCMProfessionalTrackingCipher, error) {
	if !validTrackingReference(activeKeyRef) || len(fingerprintKey) < 32 || len(encryptionKeys) == 0 {
		return nil, ErrProfessionalTrackingCipherUnavailable
	}
	keys := make(map[string][]byte, len(encryptionKeys))
	for keyRef, key := range encryptionKeys {
		if !validTrackingReference(keyRef) || (len(key) != 16 && len(key) != 24 && len(key) != 32) {
			return nil, ErrProfessionalTrackingCipherUnavailable
		}
		keys[keyRef] = append([]byte(nil), key...)
	}
	if _, ok := keys[activeKeyRef]; !ok {
		return nil, ErrProfessionalTrackingCipherUnavailable
	}
	return &AESGCMProfessionalTrackingCipher{
		activeKeyRef: activeKeyRef,
		encryptionKeys: keys,
		fingerprintKey: append([]byte(nil), fingerprintKey...),
	}, nil
}

func (c *AESGCMProfessionalTrackingCipher) String() string {
	return "[redacted professional tracking cipher]"
}

func (c *AESGCMProfessionalTrackingCipher) GoString() string {
	return "[redacted professional tracking cipher]"
}

func (c *AESGCMProfessionalTrackingCipher) Encrypt(ctx context.Context, scope ProfessionalTrackingScope, point ProfessionalLocationPoint) (ProfessionalTrackingCiphertext, error) {
	if err := ctx.Err(); err != nil {
		return ProfessionalTrackingCiphertext{}, err
	}
	if c == nil || !scope.valid() || !validProfessionalTrackingCipherPoint(point) {
		return ProfessionalTrackingCiphertext{}, ErrProfessionalTrackingCipherUnavailable
	}
	key := c.encryptionKeys[c.activeKeyRef]
	block, err := aes.NewCipher(key)
	if err != nil {
		return ProfessionalTrackingCiphertext{}, ErrProfessionalTrackingCipherUnavailable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ProfessionalTrackingCiphertext{}, ErrProfessionalTrackingCipherUnavailable
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return ProfessionalTrackingCiphertext{}, err
	}
	plaintext, err := json.Marshal(professionalLocationCipherPayload{
		Latitude: point.Latitude,
		Longitude: point.Longitude,
		AccuracyMeters: point.AccuracyMeters,
		CapturedAt: point.CapturedAt.UTC(),
	})
	if err != nil {
		return ProfessionalTrackingCiphertext{}, ErrProfessionalTrackingCipherUnavailable
	}
	aad := professionalTrackingAssociatedData(scope)
	sealed := gcm.Seal(nil, nonce, plaintext, aad)
	fingerprint := professionalTrackingFingerprint(c.fingerprintKey, aad, plaintext)
	return ProfessionalTrackingCiphertext{
		Ciphertext: sealed,
		Nonce: nonce,
		KeyRef: c.activeKeyRef,
		Fingerprint: fingerprint,
	}, nil
}

func (c *AESGCMProfessionalTrackingCipher) Decrypt(ctx context.Context, scope ProfessionalTrackingScope, value ProfessionalTrackingCiphertext) (ProfessionalLocationPoint, error) {
	if err := ctx.Err(); err != nil {
		return ProfessionalLocationPoint{}, err
	}
	if c == nil || !scope.valid() || ValidateProfessionalTrackingCiphertext(value) != nil {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherUnavailable
	}
	key, ok := c.encryptionKeys[value.KeyRef]
	if !ok {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherUnavailable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherUnavailable
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(value.Nonce) != gcm.NonceSize() {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherOutputInvalid
	}
	aad := professionalTrackingAssociatedData(scope)
	plaintext, err := gcm.Open(nil, value.Nonce, value.Ciphertext, aad)
	if err != nil {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherOutputInvalid
	}
	expectedFingerprint := professionalTrackingFingerprint(c.fingerprintKey, aad, plaintext)
	expectedBytes, decodeErr := hex.DecodeString(expectedFingerprint)
	actualBytes, actualDecodeErr := hex.DecodeString(value.Fingerprint)
	if decodeErr != nil || actualDecodeErr != nil || !hmac.Equal(expectedBytes, actualBytes) {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherOutputInvalid
	}
	var payload professionalLocationCipherPayload
	if err = json.Unmarshal(plaintext, &payload); err != nil {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherOutputInvalid
	}
	point := ProfessionalLocationPoint{
		Latitude: payload.Latitude,
		Longitude: payload.Longitude,
		AccuracyMeters: payload.AccuracyMeters,
		CapturedAt: payload.CapturedAt.UTC(),
	}
	if !validProfessionalTrackingCipherPoint(point) {
		return ProfessionalLocationPoint{}, ErrProfessionalTrackingCipherOutputInvalid
	}
	return point, nil
}

func professionalTrackingAssociatedData(scope ProfessionalTrackingScope) []byte {
	return []byte(strings.Join([]string{
		"professional-tracking-location-v1",
		scope.TenantID,
		scope.OrderID,
		scope.AssignmentID,
		scope.ProfessionalIdentityID,
	}, "\x00"))
}

func professionalTrackingFingerprint(key, aad, plaintext []byte) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(aad)
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write(plaintext)
	return hex.EncodeToString(mac.Sum(nil))
}

func validProfessionalTrackingCipherPoint(point ProfessionalLocationPoint) bool {
	return !math.IsNaN(point.Latitude) && !math.IsInf(point.Latitude, 0) &&
		!math.IsNaN(point.Longitude) && !math.IsInf(point.Longitude, 0) &&
		!math.IsNaN(point.AccuracyMeters) && !math.IsInf(point.AccuracyMeters, 0) &&
		point.Latitude >= -90 && point.Latitude <= 90 &&
		point.Longitude >= -180 && point.Longitude <= 180 &&
		point.AccuracyMeters > 0 && !point.CapturedAt.IsZero()
}
