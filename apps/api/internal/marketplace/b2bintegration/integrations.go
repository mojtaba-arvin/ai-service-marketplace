package b2bintegration

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	tokenPrefix          = "b2bi_"
	minimumPepperBytes   = 32
	webhookSignatureV1   = "v1="
	maxWebhookBodyBytes  = 256 * 1024
	maxWebhookEventIDSize = 200
)

type Scope string

const (
	ScopePropertiesRead       Scope = "properties:read"
	ScopeOrdersRead           Scope = "orders:read"
	ScopeOrdersCreate         Scope = "orders:create"
	ScopeFinancialReportsRead Scope = "financial_reports:read"
	ScopeBillingRead          Scope = "billing:read"
	ScopeWebhooksManage       Scope = "webhooks:manage"
	ScopeWebhooksDeliver      Scope = "webhooks:deliver"
)

var (
	ErrInvalidCredential = errors.New("invalid integration credential")
	ErrAccessDenied      = errors.New("integration access denied")
	ErrFeatureGateClosed = errors.New("integration capability is not enabled")
	ErrInvalidWebhook    = errors.New("invalid webhook signature")
)

type Credential struct {
	TenantID       string
	OrganizationID string
	PropertyIDs    []string
	Scopes         []Scope
	ExpiresAt      *time.Time
	RevokedAt      *time.Time
}

// IssueToken returns a one-time plaintext token and its peppered digest.
// Persist only the digest; never persist or log the returned plaintext token.
func IssueToken(pepper []byte) (string, string, error) {
	if len(pepper) < minimumPepperBytes {
		return "", "", ErrInvalidCredential
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", "", fmt.Errorf("generate integration token: %w", err)
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(random)
	digest := tokenDigest(token, pepper)
	return token, hex.EncodeToString(digest), nil
}

// VerifyToken validates the token's structure and compares its peppered digest
// in constant time. The pepper must come from an external secret manager.
func VerifyToken(token string, pepper []byte, storedDigest string) bool {
	if len(pepper) < minimumPepperBytes || !strings.HasPrefix(token, tokenPrefix) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
	if err != nil || len(raw) != 32 {
		return false
	}
	expected, err := hex.DecodeString(storedDigest)
	if err != nil || len(expected) != sha256.Size {
		return false
	}
	return hmac.Equal(tokenDigest(token, pepper), expected)
}

func tokenDigest(token string, pepper []byte) []byte {
	mac := hmac.New(sha256.New, pepper)
	_, _ = mac.Write([]byte(token))
	return mac.Sum(nil)
}

// AuthorizationResolver reads current membership, delegation, property
// visibility and command capability from trusted server-side state. Callers
// pass only selectors; client-supplied authorization booleans are never inputs.
type AuthorizationResolver interface {
	ResolveCurrent(context.Context, string, string, string, string) (AuthorizationContext, error)
}

// FeatureGateResolver reads server-controlled compatibility and invariant gates.
type FeatureGateResolver interface {
	Enabled(context.Context, Scope) (bool, error)
}

// ClosedFeatureGateResolver keeps all feature-gated B2B scopes disabled until
// their server-side entitlement adapters are explicitly wired.
type ClosedFeatureGateResolver struct{}

func (ClosedFeatureGateResolver) Enabled(context.Context,Scope)(bool,error){return false,nil}

// AuthorizationContext must be populated from current database state inside
// the request's authorization transaction. Client-supplied IDs are selectors,
// never proof of membership, property visibility, or command authority.
type AuthorizationContext struct {
	TenantID              string
	OrganizationID        string
	PropertyID            string
	ActiveMembership      bool
	PropertyVisible       bool
	OrderCreateCapability bool
}

// Authorize checks the stored credential and freshly resolved membership,
// property visibility, and command capability on every request.
func Authorize(ctx context.Context, credential Credential, identityID, propertyID string, scope Scope, resolver AuthorizationResolver, gates FeatureGateResolver, now time.Time) error {
	if strings.TrimSpace(credential.TenantID) == "" ||
		strings.TrimSpace(credential.OrganizationID) == "" ||
		credential.RevokedAt != nil ||
		(credential.ExpiresAt != nil && !now.Before(*credential.ExpiresAt)) {
		return ErrInvalidCredential
	}
	if !knownScope(scope) || !containsScope(credential.Scopes, scope) ||
		strings.TrimSpace(propertyID) == "" || !containsProperty(credential.PropertyIDs, propertyID) {
		return ErrAccessDenied
	}
	if resolver == nil || strings.TrimSpace(identityID) == "" { return ErrAccessDenied }
	request, err := resolver.ResolveCurrent(ctx, identityID, credential.TenantID, credential.OrganizationID, propertyID)
	if err != nil { return ErrAccessDenied }
	if request.TenantID != credential.TenantID || request.OrganizationID != credential.OrganizationID ||
		request.PropertyID != propertyID || !request.ActiveMembership || !request.PropertyVisible {
		return ErrAccessDenied
	}
	if scope == ScopeOrdersCreate && !request.OrderCreateCapability {
		// Property visibility delegation is not order-command authority.
		return ErrAccessDenied
	}
	if requiresB2BAttributionGate(scope) {
		if gates == nil { return ErrFeatureGateClosed }
		ready, err := gates.Enabled(ctx, scope)
		if err != nil || !ready { return ErrFeatureGateClosed }
	}
	return nil
}

func knownScope(scope Scope) bool {
	switch scope {
	case ScopePropertiesRead, ScopeOrdersRead, ScopeOrdersCreate,
		ScopeFinancialReportsRead, ScopeBillingRead,
		ScopeWebhooksManage, ScopeWebhooksDeliver:
		return true
	default:
		return false
	}
}

func containsScope(scopes []Scope, requested Scope) bool {
	for _, scope := range scopes {
		if scope == requested {
			return true
		}
	}
	return false
}

func containsProperty(properties []string, requested string) bool {
	for _, property := range properties {
		if property == requested {
			return true
		}
	}
	return false
}

func requiresB2BAttributionGate(scope Scope) bool {
	switch scope {
	case ScopeOrdersRead, ScopeOrdersCreate, ScopeFinancialReportsRead, ScopeBillingRead, ScopeWebhooksDeliver:
		return true
	default:
		return false
	}
}

// SignWebhook creates a versioned HMAC-SHA256 signature over the timestamp,
// stable event ID, and exact payload bytes. The secret must be externally
// managed and at least 32 bytes. Delivery/replay persistence remains separate.
func SignWebhook(secret []byte, timestamp time.Time, eventID string, body []byte) (string, error) {
	if len(secret) < minimumPepperBytes || timestamp.IsZero() ||
		!validEventID(eventID) || len(body) > maxWebhookBodyBytes {
		return "", ErrInvalidWebhook
	}
	mac := webhookMAC(secret, timestamp.Unix(), eventID, body)
	return webhookSignatureV1 + hex.EncodeToString(mac), nil
}

// VerifyWebhook rejects malformed, tampered, stale, and excessively future
// signatures. A successful verification must still be followed by a durable
// event-ID replay claim before applying the receiver's side effect.
func VerifyWebhook(secret []byte, timestamp time.Time, eventID string, body []byte, signature string, now time.Time, maxSkew time.Duration) error {
	if len(secret) < minimumPepperBytes || timestamp.IsZero() ||
		!validEventID(eventID) || len(body) > maxWebhookBodyBytes ||
		maxSkew <= 0 || timestamp.Before(now.Add(-maxSkew)) ||
		timestamp.After(now.Add(maxSkew)) ||
		!strings.HasPrefix(signature, webhookSignatureV1) {
		return ErrInvalidWebhook
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(signature, webhookSignatureV1))
	if err != nil || len(provided) != sha256.Size {
		return ErrInvalidWebhook
	}
	expected := webhookMAC(secret, timestamp.Unix(), eventID, body)
	if !hmac.Equal(provided, expected) {
		return ErrInvalidWebhook
	}
	return nil
}

func webhookMAC(secret []byte, unixSeconds int64, eventID string, body []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(strconv.FormatInt(unixSeconds, 10)))
	_, _ = mac.Write([]byte("\n"))
	_, _ = mac.Write([]byte(eventID))
	_, _ = mac.Write([]byte("\n"))
	_, _ = mac.Write(body)
	return mac.Sum(nil)
}

func validEventID(eventID string) bool {
	return strings.TrimSpace(eventID) != "" &&
		len(eventID) <= maxWebhookEventIDSize &&
		!strings.ContainsAny(eventID, "\r\n")
}
