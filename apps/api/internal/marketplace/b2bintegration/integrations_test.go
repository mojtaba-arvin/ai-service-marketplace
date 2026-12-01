package b2bintegration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func testCredential() Credential {
	return Credential{
		TenantID: "tenant-a", OrganizationID: "org-a",
		PropertyIDs: []string{"property-a"},
		Scopes: []Scope{ScopePropertiesRead, ScopeOrdersRead, ScopeOrdersCreate, ScopeFinancialReportsRead, ScopeBillingRead, ScopeWebhooksManage, ScopeWebhooksDeliver},
	}
}

func testRequest() AuthorizationContext {
	return AuthorizationContext{
		TenantID: "tenant-a", OrganizationID: "org-a", PropertyID: "property-a",
		ActiveMembership: true, PropertyVisible: true, OrderCreateCapability: true,
	}
}

type fakeAuthorizationResolver struct {
	result AuthorizationContext
	err error
}
func (f *fakeAuthorizationResolver) ResolveCurrent(context.Context, string, string, string, string) (AuthorizationContext, error) {
	return f.result, f.err
}

type fakeGateResolver struct {
	enabled bool
	err error
}
func (f fakeGateResolver) Enabled(context.Context, Scope) (bool, error) { return f.enabled, f.err }

func TestIssueAndVerifyToken(t *testing.T) {
	pepper := []byte(strings.Repeat("p", minimumPepperBytes))
	token, digest, err := IssueToken(pepper)
	if err != nil { t.Fatal(err) }
	if !strings.HasPrefix(token, tokenPrefix) { t.Fatalf("token prefix = %q", token) }
	if !VerifyToken(token, pepper, digest) { t.Fatal("issued token did not verify") }
	if VerifyToken(token, []byte(strings.Repeat("x", minimumPepperBytes)), digest) { t.Fatal("token verified with a different pepper") }
	if VerifyToken(token+"x", pepper, digest) { t.Fatal("tampered token verified") }
	if VerifyToken(token, pepper, "not-a-digest") { t.Fatal("malformed digest verified") }
}

func TestIssueTokenRejectsShortPepper(t *testing.T) {
	if _, _, err := IssueToken([]byte("short")); !errors.Is(err, ErrInvalidCredential) { t.Fatalf("IssueToken error = %v", err) }
}

func TestAuthorizePropertyReadRequiresTrustedCurrentMembershipAndVisibility(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	credential := testCredential()
	resolver := &fakeAuthorizationResolver{result: testRequest()}
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, now); err != nil {
		t.Fatalf("valid property read denied: %v", err)
	}
	resolver.result.ActiveMembership = false
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("inactive membership error = %v", err)
	}
	resolver.result.ActiveMembership = true
	resolver.result.PropertyVisible = false
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("invisible property error = %v", err)
	}
	resolver.result.PropertyVisible = true
	resolver.result.TenantID = "tenant-b"
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("cross-tenant error = %v", err)
	}
}

func TestAuthorizeRejectsRevokedExpiredAndUnknownScopes(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	credential := testCredential()
	resolver := &fakeAuthorizationResolver{result: testRequest()}
	revoked := now.Add(-time.Minute)
	credential.RevokedAt = &revoked
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, now); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("revoked credential error = %v", err)
	}
	credential.RevokedAt = nil
	expired := now
	credential.ExpiresAt = &expired
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, now); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("expired credential error = %v", err)
	}
	credential.ExpiresAt = nil
	credential.Scopes = append(credential.Scopes, Scope("admin:*"))
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", Scope("admin:*"), resolver, nil, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("unknown scope error = %v", err)
	}
}

func TestOrderAndFinancialScopesStayClosedUntilServerGatesPass(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	credential := testCredential()
	resolver := &fakeAuthorizationResolver{result: testRequest()}
	closed, ready := fakeGateResolver{}, fakeGateResolver{enabled: true}
	for _, scope := range []Scope{ScopeOrdersRead, ScopeOrdersCreate, ScopeFinancialReportsRead, ScopeBillingRead, ScopeWebhooksDeliver} {
		if err := Authorize(context.Background(), credential, "identity-a", "property-a", scope, resolver, closed, now); !errors.Is(err, ErrFeatureGateClosed) {
			t.Fatalf("%s error = %v, want gate closed", scope, err)
		}
		if err := Authorize(context.Background(), credential, "identity-a", "property-a", scope, resolver, ready, now); err != nil {
			t.Fatalf("%s denied after gate: %v", scope, err)
		}
	}
	resolver.result.OrderCreateCapability = false
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopeOrdersCreate, resolver, ready, now); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("visibility without command capability error = %v", err)
	}
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopeWebhooksDeliver, resolver, fakeGateResolver{err: errors.New("private gate detail")}, now); !errors.Is(err, ErrFeatureGateClosed) {
		t.Fatalf("gate resolver failure did not fail closed: %v", err)
	}
}

func TestAuthorizeDoesNotTrustCallerSuppliedMembership(t *testing.T) {
	credential := testCredential()
	resolver := &fakeAuthorizationResolver{err: errors.New("private membership lookup failure")}
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, resolver, nil, time.Now()); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("resolver failure must deny access: %v", err)
	}
	if err := Authorize(context.Background(), credential, "identity-a", "property-a", ScopePropertiesRead, nil, nil, time.Now()); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("missing trusted resolver must deny access: %v", err)
	}
}

func TestWebhookSignatureBindsTimestampEventAndExactBody(t *testing.T) {
	secret := []byte(strings.Repeat("s", minimumPepperBytes))
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	body := []byte(`{"event":"property.updated","version":1}`)
	signature, err := SignWebhook(secret, now, "evt-123", body)
	if err != nil { t.Fatal(err) }
	if err = VerifyWebhook(secret, now, "evt-123", body, signature, now, 5*time.Minute); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err = VerifyWebhook(secret, now, "evt-123", []byte(`{"event":"property.deleted"}`), signature, now, 5*time.Minute); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("tampered body error = %v", err)
	}
	if err = VerifyWebhook(secret, now, "evt-other", body, signature, now, 5*time.Minute); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("changed event ID error = %v", err)
	}
	if err = VerifyWebhook(secret, now.Add(-6*time.Minute), "evt-123", body, signature, now, 5*time.Minute); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("stale signature error = %v", err)
	}
}

func TestWebhookSignatureRejectsWeakSecretAndMalformedEventID(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if _, err := SignWebhook([]byte("weak"), now, "evt-123", []byte("{}")); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("weak secret error = %v", err)
	}
	secret := []byte(strings.Repeat("s", minimumPepperBytes))
	if _, err := SignWebhook(secret, now, "bad\nevent", []byte("{}")); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("malformed event ID error = %v", err)
	}
}
