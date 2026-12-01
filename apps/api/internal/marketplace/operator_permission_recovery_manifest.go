package marketplace

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
)

const (
	operatorPermissionRecoveryManifestVersion = 1
	operatorPermissionRecoveryMaxValidity = 15 * time.Minute
	operatorPermissionRecoveryFutureSkew = 2 * time.Minute
	operatorPermissionRecoveryNonceBytes = 32
	operatorPermissionRecoveryMaxReasonRunes = 500
)

var (
	ErrOperatorPermissionRecoveryManifest = errors.New("invalid operator permission recovery manifest")
	ErrOperatorPermissionRecoverySignature = errors.New("invalid operator permission recovery signature")
	ErrOperatorPermissionRecoveryExpired = errors.New("operator permission recovery approval is expired or not yet valid")
)

type OperatorPermissionRecoveryManifest struct {
	Version                    int       `json:"version"`
	RecoveryID                 string    `json:"recovery_id"`
	Nonce                      string    `json:"nonce"`
	TenantID                   string    `json:"tenant_id"`
	TargetOperatorIdentityID   string    `json:"target_operator_identity_id"`
	Action                     string    `json:"action"`
	ApproverIdentityID         string    `json:"approver_identity_id"`
	IssuedAt                   time.Time `json:"issued_at"`
	ExpiresAt                  time.Time `json:"expires_at"`
	Reason                     string    `json:"reason"`
}

type OperatorPermissionRecoveryExpectation struct {
	TenantID                 string
	TargetOperatorIdentityID string
	Action                   string
}

type VerifiedOperatorPermissionRecovery struct {
	Manifest              OperatorPermissionRecoveryManifest
	CanonicalManifest     []byte
	ManifestSHA256        string
	NonceSHA256           string
	PublicKeyFingerprint  string
}

func VerifyOperatorPermissionRecoveryManifest(
	rawManifest []byte,
	signatureEncoded string,
	publicKey ed25519.PublicKey,
	expected OperatorPermissionRecoveryExpectation,
	now time.Time,
) (VerifiedOperatorPermissionRecovery, error) {
	var zero VerifiedOperatorPermissionRecovery
	if len(publicKey) != ed25519.PublicKeySize || len(rawManifest) == 0 || len(rawManifest) > 16*1024 {
		return zero, ErrOperatorPermissionRecoveryManifest
	}

	decoder := json.NewDecoder(bytes.NewReader(rawManifest))
	decoder.DisallowUnknownFields()
	var manifest OperatorPermissionRecoveryManifest
	if err := decoder.Decode(&manifest); err != nil {
		return zero, fmt.Errorf("%w: decode: %v", ErrOperatorPermissionRecoveryManifest, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return zero, fmt.Errorf("%w: manifest must contain exactly one JSON object", ErrOperatorPermissionRecoveryManifest)
	}

	manifest.IssuedAt = manifest.IssuedAt.UTC()
	manifest.ExpiresAt = manifest.ExpiresAt.UTC()
	canonical, err := json.Marshal(manifest)
	if err != nil {
		return zero, fmt.Errorf("%w: canonicalize: %v", ErrOperatorPermissionRecoveryManifest, err)
	}
	if !bytes.Equal(bytes.TrimSpace(rawManifest), canonical) {
		return zero, fmt.Errorf("%w: manifest must use canonical JSON encoding", ErrOperatorPermissionRecoveryManifest)
	}

	signature, err := base64.RawURLEncoding.DecodeString(signatureEncoded)
	if err != nil || len(signature) != ed25519.SignatureSize || !ed25519.Verify(publicKey, canonical, signature) {
		return zero, ErrOperatorPermissionRecoverySignature
	}

	if err := validateOperatorPermissionRecoveryManifest(manifest, expected, now); err != nil {
		return zero, err
	}

	manifestDigest := sha256.Sum256(canonical)
	nonceBytes, _ := base64.RawURLEncoding.DecodeString(manifest.Nonce)
	nonceDigest := sha256.Sum256(nonceBytes)
	keyDigest := sha256.Sum256(publicKey)
	return VerifiedOperatorPermissionRecovery{
		Manifest:             manifest,
		CanonicalManifest:    append([]byte(nil), canonical...),
		ManifestSHA256:       hex.EncodeToString(manifestDigest[:]),
		NonceSHA256:          hex.EncodeToString(nonceDigest[:]),
		PublicKeyFingerprint: hex.EncodeToString(keyDigest[:]),
	}, nil
}

func validateOperatorPermissionRecoveryManifest(
	manifest OperatorPermissionRecoveryManifest,
	expected OperatorPermissionRecoveryExpectation,
	now time.Time,
) error {
	invalid := func(reason string) error {
		return fmt.Errorf("%w: %s", ErrOperatorPermissionRecoveryManifest, reason)
	}
	if manifest.Version != operatorPermissionRecoveryManifestVersion {
		return invalid("unsupported version")
	}
	if !isRecoveryOpaqueID(manifest.RecoveryID) ||
		!isRecoveryOpaqueID(manifest.TenantID) ||
		!isRecoveryOpaqueID(manifest.TargetOperatorIdentityID) ||
		!isRecoveryOpaqueID(manifest.ApproverIdentityID) {
		return invalid("recovery, tenant, target and approver identifiers are required")
	}
	if manifest.TargetOperatorIdentityID == manifest.ApproverIdentityID {
		return invalid("approver must be independent from the target operator")
	}
	if manifest.Action != string(ActionOperatorPermissionsManage) {
		return invalid("only operator:permissions:manage may be recovered")
	}
	if expected.TenantID == "" || expected.TargetOperatorIdentityID == "" || expected.Action == "" ||
		manifest.TenantID != expected.TenantID ||
		manifest.TargetOperatorIdentityID != expected.TargetOperatorIdentityID ||
		manifest.Action != expected.Action {
		return invalid("manifest does not match the explicitly requested tenant, target and action")
	}
	nonce, err := base64.RawURLEncoding.DecodeString(manifest.Nonce)
	if err != nil || len(nonce) != operatorPermissionRecoveryNonceBytes {
		return invalid("nonce must be 32 bytes encoded with unpadded base64url")
	}
	reason := strings.TrimSpace(manifest.Reason)
	if reason == "" || reason != manifest.Reason || len([]rune(reason)) > operatorPermissionRecoveryMaxReasonRunes ||
		strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return invalid("reason must be non-empty, bounded and contain no control characters")
	}

	now = now.UTC()
	issuedAt := manifest.IssuedAt.UTC()
	expiresAt := manifest.ExpiresAt.UTC()
	if issuedAt.IsZero() || expiresAt.IsZero() || issuedAt.After(now.Add(operatorPermissionRecoveryFutureSkew)) ||
		!expiresAt.After(now) || !expiresAt.After(issuedAt) {
		return ErrOperatorPermissionRecoveryExpired
	}
	if expiresAt.Sub(issuedAt) > operatorPermissionRecoveryMaxValidity {
		return invalid("approval validity exceeds the 15 minute maximum")
	}
	return nil
}

func isRecoveryOpaqueID(value string) bool {
	if value == "" || value != strings.TrimSpace(value) || len(value) > 200 {
		return false
	}
	return strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) < 0
}
