package marketplace

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func signedOperatorPermissionRecoveryFixture(t *testing.T, mutate func(*OperatorPermissionRecoveryManifest)) ([]byte, string, ed25519.PublicKey, OperatorPermissionRecoveryExpectation, time.Time) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 16, 30, 0, 0, time.UTC)
	manifest := OperatorPermissionRecoveryManifest{
		Version: operatorPermissionRecoveryManifestVersion,
		RecoveryID: "8a8a2e8a-8d14-4d7e-9f4b-5db66aaf0011",
		Nonce: base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")),
		TenantID: "tenant-123",
		TargetOperatorIdentityID: "identity-target",
		Action: string(ActionOperatorPermissionsManage),
		ApproverIdentityID: "identity-independent-approver",
		IssuedAt: now.Add(-time.Minute),
		ExpiresAt: now.Add(5*time.Minute),
		Reason: "independent owner approval after manager lockout",
	}
	if mutate != nil {
		mutate(&manifest)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	signature := ed25519.Sign(privateKey, raw)
	expectation := OperatorPermissionRecoveryExpectation{
		TenantID: manifest.TenantID,
		TargetOperatorIdentityID: manifest.TargetOperatorIdentityID,
		Action: string(ActionOperatorPermissionsManage),
	}
	return raw, base64.RawURLEncoding.EncodeToString(signature), publicKey, expectation, now
}

func TestVerifyOperatorPermissionRecoveryManifestAcceptsValidIndependentApproval(t *testing.T) {
	raw, signature, publicKey, expected, now := signedOperatorPermissionRecoveryFixture(t, nil)
	verified, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now)
	if err != nil {
		t.Fatalf("valid signed recovery manifest rejected: %v", err)
	}
	if verified.Manifest.RecoveryID != "8a8a2e8a-8d14-4d7e-9f4b-5db66aaf0011" ||
		verified.Manifest.Action != string(ActionOperatorPermissionsManage) ||
		verified.ManifestSHA256 == "" || verified.NonceSHA256 == "" || verified.PublicKeyFingerprint == "" {
		t.Fatalf("verified manifest omitted audit digests: %+v", verified)
	}
	if string(verified.CanonicalManifest) != string(raw) {
		t.Fatalf("canonical manifest changed: %s", verified.CanonicalManifest)
	}
}

func TestVerifyOperatorPermissionRecoveryManifestRejectsTamperingAndWrongKey(t *testing.T) {
	raw, signature, publicKey, expected, now := signedOperatorPermissionRecoveryFixture(t, nil)
	tampered := append([]byte(nil), raw...)
	tampered = []byte(strings.Replace(string(tampered), "independent owner approval", "changed approval", 1))
	if _, err := VerifyOperatorPermissionRecoveryManifest(tampered, signature, publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoverySignature) {
		t.Fatalf("tampered manifest must fail signature verification: %v", err)
	}
	wrongPublicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, wrongPublicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoverySignature) {
		t.Fatalf("wrong trusted key must fail signature verification: %v", err)
	}
	if _, err := VerifyOperatorPermissionRecoveryManifest(raw, "not-base64", publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoverySignature) {
		t.Fatalf("malformed detached signature must fail: %v", err)
	}
}

func TestVerifyOperatorPermissionRecoveryManifestRejectsUnknownAndNonCanonicalJSON(t *testing.T) {
	raw, signature, publicKey, expected, now := signedOperatorPermissionRecoveryFixture(t, nil)
	unknown := strings.TrimSuffix(string(raw), "}") + `,"untrusted":true}`
	if _, err := VerifyOperatorPermissionRecoveryManifest([]byte(unknown), signature, publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoveryManifest) {
		t.Fatalf("unknown manifest field must fail closed: %v", err)
	}
	duplicate := strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1)
	if _, err := VerifyOperatorPermissionRecoveryManifest([]byte(duplicate), signature, publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoveryManifest) {
		t.Fatalf("duplicate JSON keys must fail canonical validation: %v", err)
	}
	trailing := append(append([]byte(nil), raw...), []byte(` {}`)...)
	if _, err := VerifyOperatorPermissionRecoveryManifest(trailing, signature, publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoveryManifest) {
		t.Fatalf("multiple JSON values must fail: %v", err)
	}
}

func TestVerifyOperatorPermissionRecoveryManifestRejectsInvalidScopeAndApprover(t *testing.T) {
	cases := []struct {
		name string
		mutate func(*OperatorPermissionRecoveryManifest)
		expect func(error) bool
	}{
		{name: "unsupported version", mutate: func(m *OperatorPermissionRecoveryManifest) { m.Version = 2 }, expect: func(err error) bool { return errors.Is(err, ErrOperatorPermissionRecoveryManifest) }},
		{name: "approver equals target", mutate: func(m *OperatorPermissionRecoveryManifest) { m.ApproverIdentityID = m.TargetOperatorIdentityID }, expect: func(err error) bool { return errors.Is(err, ErrOperatorPermissionRecoveryManifest) }},
		{name: "wrong action", mutate: func(m *OperatorPermissionRecoveryManifest) { m.Action = "operator:*" }, expect: func(err error) bool { return errors.Is(err, ErrOperatorPermissionRecoveryManifest) }},
		{name: "invalid nonce", mutate: func(m *OperatorPermissionRecoveryManifest) { m.Nonce = "short" }, expect: func(err error) bool { return errors.Is(err, ErrOperatorPermissionRecoveryManifest) }},
		{name: "empty reason", mutate: func(m *OperatorPermissionRecoveryManifest) { m.Reason = "   " }, expect: func(err error) bool { return errors.Is(err, ErrOperatorPermissionRecoveryManifest) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, signature, publicKey, expected, now := signedOperatorPermissionRecoveryFixture(t, tc.mutate)
			if _, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now); !tc.expect(err) {
				t.Fatalf("invalid manifest accepted or wrong error: %v", err)
			}
		})
	}
}

func TestVerifyOperatorPermissionRecoveryManifestRejectsExpiredFutureAndLongApproval(t *testing.T) {
	cases := []struct {
		name string
		mutate func(*OperatorPermissionRecoveryManifest, time.Time)
		expected error
	}{
		{name: "expired", mutate: func(m *OperatorPermissionRecoveryManifest, now time.Time) { m.IssuedAt = now.Add(-20*time.Minute); m.ExpiresAt = now.Add(-time.Second) }, expected: ErrOperatorPermissionRecoveryExpired},
		{name: "future issued", mutate: func(m *OperatorPermissionRecoveryManifest, now time.Time) { m.IssuedAt = now.Add(3*time.Minute); m.ExpiresAt = now.Add(8*time.Minute) }, expected: ErrOperatorPermissionRecoveryExpired},
		{name: "validity exceeds maximum", mutate: func(m *OperatorPermissionRecoveryManifest, now time.Time) { m.IssuedAt = now.Add(-time.Minute); m.ExpiresAt = now.Add(20*time.Minute) }, expected: ErrOperatorPermissionRecoveryManifest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 1, 16, 30, 0, 0, time.UTC)
			raw, signature, publicKey, expected, _ := signedOperatorPermissionRecoveryFixture(t, func(m *OperatorPermissionRecoveryManifest) { tc.mutate(m, now) })
			_, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now)
			if !errors.Is(err, tc.expected) {
				t.Fatalf("expected %v, got %v", tc.expected, err)
			}
		})
	}
}

func TestVerifyOperatorPermissionRecoveryManifestBindsExplicitCommandArguments(t *testing.T) {
	raw, signature, publicKey, expected, now := signedOperatorPermissionRecoveryFixture(t, nil)
	expected.TenantID = "another-tenant"
	if _, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoveryManifest) {
		t.Fatalf("wrong tenant argument must fail: %v", err)
	}
	raw, signature, publicKey, expected, now = signedOperatorPermissionRecoveryFixture(t, nil)
	expected.TargetOperatorIdentityID = "another-operator"
	if _, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now); !errors.Is(err, ErrOperatorPermissionRecoveryManifest) {
		t.Fatalf("wrong target argument must fail: %v", err)
	}
}


func TestVerifyOperatorPermissionRecoveryManifestAcceptsExactTimeBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 1, 16, 30, 0, 0, time.UTC)
	cases := []struct {
		name string
		mutate func(*OperatorPermissionRecoveryManifest)
	}{
		{
			name: "maximum future clock skew",
			mutate: func(m *OperatorPermissionRecoveryManifest) {
				m.IssuedAt = now.Add(operatorPermissionRecoveryFutureSkew)
				m.ExpiresAt = now.Add(10 * time.Minute)
			},
		},
		{
			name: "maximum approval validity",
			mutate: func(m *OperatorPermissionRecoveryManifest) {
				m.IssuedAt = now.Add(-10 * time.Minute)
				m.ExpiresAt = now.Add(5 * time.Minute)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, signature, publicKey, expected, _ := signedOperatorPermissionRecoveryFixture(t, tc.mutate)
			if _, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now); err != nil {
				t.Fatalf("exact valid boundary rejected: %v", err)
			}
		})
	}
}

func TestVerifyOperatorPermissionRecoveryManifestRejectsTimeAndReasonBoundaryViolations(t *testing.T) {
	now := time.Date(2026, 12, 1, 16, 30, 0, 0, time.UTC)
	cases := []struct {
		name string
		mutate func(*OperatorPermissionRecoveryManifest)
		expected error
	}{
		{
			name: "issued just beyond future skew",
			mutate: func(m *OperatorPermissionRecoveryManifest) {
				m.IssuedAt = now.Add(operatorPermissionRecoveryFutureSkew + time.Nanosecond)
				m.ExpiresAt = now.Add(5 * time.Minute)
			},
			expected: ErrOperatorPermissionRecoveryExpired,
		},
		{
			name: "expires exactly now",
			mutate: func(m *OperatorPermissionRecoveryManifest) {
				m.IssuedAt = now.Add(-time.Minute)
				m.ExpiresAt = now
			},
			expected: ErrOperatorPermissionRecoveryExpired,
		},
		{
			name: "reason exceeds rune limit",
			mutate: func(m *OperatorPermissionRecoveryManifest) {
				m.Reason = strings.Repeat("界", operatorPermissionRecoveryMaxReasonRunes+1)
			},
			expected: ErrOperatorPermissionRecoveryManifest,
		},
		{
			name: "reason contains control character",
			mutate: func(m *OperatorPermissionRecoveryManifest) {
				m.Reason = "approved\nby owner"
			},
			expected: ErrOperatorPermissionRecoveryManifest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, signature, publicKey, expected, _ := signedOperatorPermissionRecoveryFixture(t, tc.mutate)
			_, err := VerifyOperatorPermissionRecoveryManifest(raw, signature, publicKey, expected, now)
			if !errors.Is(err, tc.expected) {
				t.Fatalf("expected %v, got %v", tc.expected, err)
			}
		})
	}
}
