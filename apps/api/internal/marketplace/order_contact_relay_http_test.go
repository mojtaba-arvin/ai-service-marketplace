package marketplace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

type relayHTTPResolver struct {
	scope contact.OrderScope
}

func (r relayHTTPResolver) ResolveOrderContactScope(context.Context, contact.Principal, string) (contact.OrderScope, error) {
	return r.scope, nil
}

type relayHTTPProvider struct{}

func (relayHTTPProvider) CreateRelay(_ context.Context, request contact.ProviderRequest) (contact.ProviderSession, error) {
	return contact.ProviderSession{
		ID: "provider-session-1", MaskedAddress: "relay@example.test",
		ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
	}, nil
}

func (relayHTTPProvider) RevokeRelay(context.Context, string) error { return nil }

type relayHTTPStore struct{}

func (relayHTTPStore) Reserve(_ context.Context, reservation contact.Reservation, _ contact.Policy) (contact.Reservation, bool, error) {
	reservation.ID = "relay-session-1"
	return reservation, false, nil
}
func (relayHTTPStore) Complete(_ context.Context, reservation contact.Reservation, provider contact.ProviderSession, _ contact.Policy) (contact.Session, error) {
	return contact.Session{
		ID: reservation.ID, TenantID: reservation.TenantID, OrderID: reservation.OrderID,
		MarketID: reservation.MarketID, Locale: reservation.Locale,
		OrderState: reservation.OrderState, StateVersion: reservation.StateVersion,
		InitiatorIdentityID: reservation.InitiatorIdentityID, TargetIdentityID: reservation.TargetIdentityID,
		Channel: reservation.Channel, MaskedAddress: provider.MaskedAddress,
		PolicyVersion: reservation.PolicyVersion, RetentionPolicyVersion: reservation.RetentionPolicyVersion,
		CustomerConsentPolicyVersion: reservation.CustomerConsentPolicyVersion,
		ProfessionalConsentPolicyVersion: reservation.ProfessionalConsentPolicyVersion,
		CustomerConsentPurpose: reservation.CustomerConsentPurpose,
		ProfessionalConsentPurpose: reservation.ProfessionalConsentPurpose,
		State: contact.SessionActive, CreatedAt: reservation.CreatedAt,
		ExpiresAt: provider.ExpiresAt, RetainUntil: reservation.RetainUntil,
	}, nil
}
func (relayHTTPStore) Fail(context.Context, contact.Reservation, string) error { return nil }
func (relayHTTPStore) BeginRevoke(_ context.Context, principal contact.Principal, orderID, sessionID, _ string, now time.Time) (contact.Session, string, error) {
	return contact.Session{ID: sessionID, TenantID: principal.TenantID, OrderID: orderID, State: contact.SessionActive, ExpiresAt: now.Add(time.Minute)}, "provider-session-1", nil
}
func (relayHTTPStore) CompleteRevoke(context.Context, string, time.Time) error { return nil }
func (relayHTTPStore) BeginExpire(_ context.Context, principal contact.Principal, orderID, sessionID string, now time.Time) (contact.Session, string, error) {
	return contact.Session{ID: sessionID, TenantID: principal.TenantID, OrderID: orderID, State: contact.SessionActive, ExpiresAt: now.Add(-time.Minute)}, "provider-session-1", nil
}
func (relayHTTPStore) CompleteExpire(context.Context, string, time.Time) error { return nil }
func (relayHTTPStore) RecordProviderFailure(context.Context, string, string, time.Time) error { return nil }
func (relayHTTPStore) ReportAbuse(_ context.Context, principal contact.Principal, orderID, sessionID, _ string, now time.Time) (contact.Session, string, error) {
	return contact.Session{ID: sessionID, TenantID: principal.TenantID, OrderID: orderID, State: contact.SessionActive, ExpiresAt: now.Add(time.Minute)}, "provider-session-1", nil
}
func (relayHTTPStore) RecordDisclosure(context.Context, contact.DisclosureRecord) error { return nil }

func relayHTTPService(t *testing.T) *contact.Service {
	t.Helper()
	policy := contact.Policy{
		Version: "relay-policy-v1", RetentionPolicyVersion: "relay-retention-v1",
		CustomerConsentPolicyVersion: "customer-contact-v1",
		ProfessionalConsentPolicyVersion: "professional-contact-v1",
		CustomerConsentPurpose: "order_contact_relay_customer",
		ProfessionalConsentPurpose: "order_contact_relay_professional",
		SessionTTL: 15 * time.Minute, RetentionDuration: 24 * time.Hour,
		RateLimitCount: 10, RateLimitWindow: time.Hour, MaxActiveSessionsPerOrder: 1,
		AllowedOrderStates: []string{"ACCEPTED"},
		AllowedChannels: []contact.Channel{contact.ChannelVoice, contact.ChannelSMS, contact.ChannelEmail},
		AbuseReasonCodes: []string{"harassment"},
		RevocationReasonCodes: []string{"participant_request"},
	}
	resolver := relayHTTPResolver{scope: contact.OrderScope{
		TenantID: "tenant-1", OrderID: "order-1", MarketID: "OM", Locale: "en-OM",
		CustomerIdentityID: "customer-1", ProfessionalIdentityID: "professional-1",
		CustomerContactAddress: "+96890000001", ProfessionalContactAddress: "+96890000002",
		CustomerConsentActive: true, ProfessionalConsentActive: true,
		CustomerConsentPolicyVersion: policy.CustomerConsentPolicyVersion,
		ProfessionalConsentPolicyVersion: policy.ProfessionalConsentPolicyVersion,
		OrderState: "ACCEPTED", StateVersion: "ACCEPTED:17",
	}}
	service, err := contact.NewService(relayHTTPStore{}, resolver, relayHTTPProvider{}, nil, policy)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestOrderContactRelayHTTPReturnsOnlyMaskedAddress(t *testing.T) {
	handler := &Handler{
		TestMode: true, TestModeIdentityID: "customer-1", TestModeRole: RoleCustomer, DefaultTenantID: "tenant-1",
		ContactRelay: relayHTTPService(t),
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/contact-relay/sessions",
		strings.NewReader(`{"channel":"email","idempotency_key":"relay-http-idem-1"}`))
	request.Header.Set("Authorization", "Bearer test-session")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("contact relay start status=%d body=%s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "+96890000001") || strings.Contains(response.Body.String(), "+96890000002") {
		t.Fatalf("raw participant contact leaked in response: %s", response.Body.String())
	}
	var body struct {
		Session struct {
			ID            string `json:"id"`
			MaskedAddress string `json:"masked_address"`
		} `json:"session"`
		Replayed bool `json:"replayed"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Session.ID != "relay-session-1" || body.Session.MaskedAddress != "relay@example.test" || body.Replayed {
		t.Fatalf("unexpected masked relay response: %#v", body)
	}
}

func TestOrderContactRelayHTTPFailsClosedWithoutProvider(t *testing.T) {
	handler := &Handler{TestMode: true, TestModeIdentityID: "customer-1", DefaultTenantID: "tenant-1"}
	request := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/contact-relay/sessions",
		strings.NewReader(`{"channel":"email","idempotency_key":"relay-http-idem-2"}`))
	request.Header.Set("Authorization", "Bearer test-session")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured relay provider must fail closed, status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestOrderContactRelayHTTPRequiresAuthentication(t *testing.T) {
	handler := &Handler{DefaultTenantID: "tenant-1", ContactRelay: relayHTTPService(t)}
	request := httptest.NewRequest(http.MethodPost, "/v1/orders/order-1/contact-relay/sessions",
		strings.NewReader(`{"channel":"email","idempotency_key":"relay-http-idem-3"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("contact relay must require authentication, status=%d body=%s", response.Code, response.Body.String())
	}
}
