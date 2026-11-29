package b2bintegration

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func testCredential() Credential {
	return Credential{
		TenantID:       "tenant-a",
		OrganizationID: "org-a",
		PropertyIDs:    []string{"property-a"},
		Scopes:         []Scope{ScopePropertiesRead, ScopeOrdersRead, ScopeOrdersCreate, ScopeFinancialReportsRead, ScopeBillingRead, ScopeWebhooksDeliver},
	}
}

func testRequest() AuthorizationContext {
	return AuthorizationContext{
		TenantID:              "tenant-a",
		OrganizationID:        "org-a",
		PropertyID:            "property-a",
		ActiveMembership:      true,
		PropertyVisible:       true,
		OrderCreateCapability: true,
	}
}

func readyGates() FeatureGates {
	return FeatureGates{
		TenantBoundaryVerified:      true,
		FinanceInvariantsVerified:   true,
		CanonicalEventCompatibility: true,
		PropertyAttributionVerified: true,
	}
}

func TestIssueAndVerifyToken(t *testing.T) {
	pepper := []byte(strings.Repeat("p", minimumPepperBytes))
	token, digest, err := IssueToken(pepper)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, tokenPrefix) {
		t.Fatalf("token prefix = %q", token)
	}
	if !VerifyToken(token, pepper, digest) {
		t.Fatal("issued token did not verify")
	}
	if VerifyToken(token, []byte(strings.Repeat("x", minimumPepperBytes)), digest) {
		t.Fatal("token verified with a different pepper")
	}
	if VerifyToken(token+"x", pepper, digest) {
		t.Fatal("tampered token verified")
	}
	if VerifyToken(token, pepper, "not-a-digest") {
		t.Fatal("malformed digest verified")
	}
}

func TestIssueTokenRejectsShortPepper(t *testing.T) {
	if _, _, err := IssueToken([]byte("short")); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("IssueToken error = %v, want ErrInvalidCredential", err)
	}
}

func TestAuthorizePropertyReadRequiresCurrentMembershipAndVisibility(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	credential := testCredential()
	request := testRequest()

	if err := Authorize(credential, request, ScopePropertiesRead, FeatureGates{}, now); err != nil {
		t.Fatalf("valid property read denied: %v", err)
	}

	request.ActiveMembership = false
	if err := Authorize(credential, request, ScopePropertiesRead, FeatureGates{}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("inactive membership error = %v, want ErrAccessDenied", err)
	}
	request.ActiveMembership = true
	request.PropertyVisible = false
	if err := Authorize(credential, request, ScopePropertiesRead, FeatureGates{}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("invisible property error = %v, want ErrAccessDenied", err)
	}
	request.PropertyVisible = true
	request.TenantID = "tenant-b"
	if err := Authorize(credential, request, ScopePropertiesRead, FeatureGates{}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("cross-tenant error = %v, want ErrAccessDenied", err)
	}
}

func TestAuthorizeRejectsRevokedExpiredAndUnknownScopes(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	credential := testCredential()
	request := testRequest()

	revoked := now.Add(-time.Minute)
	credential.RevokedAt = &revoked
	if err := Authorize(credential, request, ScopePropertiesRead, FeatureGates{}, now); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("revoked credential error = %v, want ErrInvalidCredential", err)
	}

	credential.RevokedAt = nil
	expired := now
	credential.ExpiresAt = &expired
	if err := Authorize(credential, request, ScopePropertiesRead, FeatureGates{}, now); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("expired credential error = %v, want ErrInvalidCredential", err)
	}

	credential.ExpiresAt = nil
	credential.Scopes = append(credential.Scopes, Scope("admin:*"))
	if err := Authorize(credential, request, Scope("admin:*"), FeatureGates{}, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("unknown scope error = %v, want ErrAccessDenied", err)
	}
}

func TestOrderAndFinancialScopesStayClosedUntilAllGatesPass(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	credential := testCredential()
	request := testRequest()

	for _, scope := range []Scope{ScopeOrdersRead, ScopeOrdersCreate, ScopeFinancialReportsRead, ScopeBillingRead} {
		if err := Authorize(credential, request, scope, FeatureGates{}, now); !errors.Is(err, ErrFeatureGateClosed) {
			t.Fatalf("%s error = %v, want ErrFeatureGateClosed", scope, err)
		}
		if err := Authorize(credential, request, scope, readyGates(), now); err != nil {
			t.Fatalf("%s denied after all gates: %v", scope, err)
		}
	}

	gates := readyGates()
	gates.FinanceInvariantsVerified = false
	if err := Authorize(credential, request, ScopeOrdersCreate, gates, now); !errors.Is(err, ErrFeatureGateClosed) {
		t.Fatalf("order attribution without finance gate error = %v", err)
	}
	if err := Authorize(credential, request, ScopeWebhooksDeliver, FeatureGates{}, now); !errors.Is(err, ErrFeatureGateClosed) {
		t.Fatalf("webhook delivery without canonical event gate error = %v", err)
	}
	if err := Authorize(credential, request, ScopeWebhooksDeliver, readyGates(), now); err != nil {
		t.Fatalf("webhook delivery denied after canonical event gate: %v", err)
	}

	request.OrderCreateCapability = false
	if err := Authorize(credential, request, ScopeOrdersCreate, readyGates(), now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("visibility without command capability error = %v", err)
	}
}

func TestWebhookSignatureBindsTimestampEventAndExactBody(t *testing.T) {
	secret := []byte(strings.Repeat("s", minimumPepperBytes))
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	body := []byte(`{"event":"property.updated","version":1}`)
	signature, err := SignWebhook(secret, now, "evt-123", body)
	if err != nil {
		t.Fatal(err)
	}
	if err = VerifyWebhook(secret, now, "evt-123", body, signature, now, 5*time.Minute); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err = VerifyWebhook(secret, now, "evt-123", []byte(`{"event":"property.deleted"}`), signature, now, 5*time.Minute); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("tampered body error = %v, want ErrInvalidWebhook", err)
	}
	if err = VerifyWebhook(secret, now, "evt-other", body, signature, now, 5*time.Minute); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("changed event ID error = %v, want ErrInvalidWebhook", err)
	}
	if err = VerifyWebhook(secret, now.Add(-6*time.Minute), "evt-123", body, signature, now, 5*time.Minute); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("stale signature error = %v, want ErrInvalidWebhook", err)
	}
}

func TestWebhookSignatureRejectsWeakSecretAndMalformedEventID(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if _, err := SignWebhook([]byte("weak"), now, "evt-123", []byte("{}")); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("weak secret error = %v, want ErrInvalidWebhook", err)
	}
	secret := []byte(strings.Repeat("s", minimumPepperBytes))
	if _, err := SignWebhook(secret, now, "bad\nevent", []byte("{}")); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("malformed event ID error = %v, want ErrInvalidWebhook", err)
	}
}
