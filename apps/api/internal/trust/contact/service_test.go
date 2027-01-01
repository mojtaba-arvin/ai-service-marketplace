package contact

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeResolver struct {
	scope OrderScope
	err   error
}

func (r fakeResolver) ResolveOrderContactScope(context.Context, Principal, string) (OrderScope, error) {
	return r.scope, r.err
}

type fakeProvider struct {
	createErr  error
	revokeErr  error
	createCalls int
	revokeCalls int
	request    ProviderRequest
	response   ProviderSession
}

func (p *fakeProvider) CreateRelay(_ context.Context, request ProviderRequest) (ProviderSession, error) {
	p.createCalls++
	p.request = request
	if p.createErr != nil {
		return ProviderSession{}, p.createErr
	}
	if p.response.ID == "" {
		return ProviderSession{ID: "provider-session-1", MaskedAddress: "+18005550123", ExpiresAt: request.ExpiresAt}, nil
	}
	return p.response, nil
}

func (p *fakeProvider) RevokeRelay(_ context.Context, _ string) error {
	p.revokeCalls++
	return p.revokeErr
}

type fakeStore struct {
	reserveCalls       int
	completeCalls      int
	failCalls          int
	beginRevokeCalls   int
	completeRevokeCalls int
	beginExpireCalls    int
	completeExpireCalls int
	providerFailureCalls int
	abuseCalls         int
	disclosureCalls    int
	replay             bool
	replaySession      *Session
	providerID         string
	failReason         string
	policy             Policy
	reservation        Reservation
	session            Session
	disclosure         DisclosureRecord
	reserveErr         error
	completeErr        error
	disclosureErr      error
}

func (s *fakeStore) Reserve(_ context.Context, reservation Reservation, policy Policy) (Reservation, bool, error) {
	s.reserveCalls++
	s.policy = policy
	reservation.ID = "reservation-1"
	s.reservation = reservation
	if s.reserveErr != nil {
		return Reservation{}, false, s.reserveErr
	}
	if s.replay {
		return Reservation{ID: "reservation-1", Session: s.replaySession}, true, nil
	}
	return reservation, false, nil
}

func (s *fakeStore) Complete(_ context.Context, reservation Reservation, providerSession ProviderSession, policy Policy) (Session, error) {
	s.completeCalls++
	if s.completeErr != nil {
		return Session{}, s.completeErr
	}
	s.session = Session{
		ID: "session-1", TenantID: reservation.TenantID, OrderID: reservation.OrderID,
		MarketID: reservation.MarketID, Locale: reservation.Locale,
		OrderState: reservation.OrderState, StateVersion: reservation.StateVersion,
		InitiatorIdentityID: reservation.InitiatorIdentityID, TargetIdentityID: reservation.TargetIdentityID,
		Channel: reservation.Channel, MaskedAddress: providerSession.MaskedAddress,
		PolicyVersion: policy.Version, RetentionPolicyVersion: policy.RetentionPolicyVersion,
		CustomerConsentPolicyVersion: reservation.CustomerConsentPolicyVersion,
		ProfessionalConsentPolicyVersion: reservation.ProfessionalConsentPolicyVersion,
		CustomerConsentPurpose: reservation.CustomerConsentPurpose,
		ProfessionalConsentPurpose: reservation.ProfessionalConsentPurpose,
		State: SessionActive, CreatedAt: reservation.CreatedAt,
		ExpiresAt: providerSession.ExpiresAt, RetainUntil: reservation.RetainUntil,
	}
	return s.session, nil
}

func (s *fakeStore) Fail(_ context.Context, _ Reservation, reason string) error {
	s.failCalls++
	s.failReason = reason
	return nil
}

func (s *fakeStore) BeginRevoke(_ context.Context, _ Principal, _, _, _ string, _ time.Time) (Session, string, error) {
	s.beginRevokeCalls++
	return s.session, s.providerID, nil
}

func (s *fakeStore) CompleteRevoke(_ context.Context, _ string, _ time.Time) error {
	s.completeRevokeCalls++
	s.session.State = SessionRevoked
	return nil
}

func (s *fakeStore) BeginExpire(_ context.Context, _ Principal, _, _ string, _ time.Time) (Session, string, error) {
	s.beginExpireCalls++
	return s.session, s.providerID, nil
}

func (s *fakeStore) CompleteExpire(_ context.Context, _ string, _ time.Time) error {
	s.completeExpireCalls++
	s.session.State = SessionExpired
	return nil
}

func (s *fakeStore) RecordProviderFailure(_ context.Context, _, _ string, _ time.Time) error {
	s.providerFailureCalls++
	return nil
}

func (s *fakeStore) ReportAbuse(_ context.Context, _ Principal, _, _, _ string, _ time.Time) (Session, string, error) {
	s.abuseCalls++
	return s.session, s.providerID, nil
}

func (s *fakeStore) RecordDisclosure(_ context.Context, record DisclosureRecord) error {
	s.disclosureCalls++
	s.disclosure = record
	return s.disclosureErr
}

type fakeDisclosureAuthorizer struct {
	authorization DisclosureAuthorization
	err           error
}

func (a fakeDisclosureAuthorizer) AuthorizeDisclosure(context.Context, Principal, string, string, string) (DisclosureAuthorization, error) {
	return a.authorization, a.err
}

func testPolicy() Policy {
	return Policy{
		Version: "relay-policy-v1", RetentionPolicyVersion: "relay-retention-v1",
		CustomerConsentPolicyVersion: "customer-contact-consent-v1",
		ProfessionalConsentPolicyVersion: "professional-contact-consent-v1",
		CustomerConsentPurpose: "order_contact_relay_customer",
		ProfessionalConsentPurpose: "order_contact_relay_professional",
		SessionTTL: 5 * time.Minute, RetentionDuration: 30 * 24 * time.Hour,
		AllowedOrderStates: []string{"ACCEPTED", "IN_PROGRESS"},
		AllowedChannels: []Channel{ChannelVoice, ChannelSMS, ChannelEmail},
		RateLimitCount: 3, RateLimitWindow: time.Minute,
		MaxActiveSessionsPerOrder: 1, AbuseReasonCodes: []string{"harassment", "safety_concern"},
		RevocationReasonCodes: []string{"participant_request", "order_closed"},
	}
}

func testScope() OrderScope {
	return OrderScope{
		TenantID: "tenant-1", OrderID: "order-1", MarketID: "OM", Locale: "en",
		OrderState: "ACCEPTED", StateVersion: "ACCEPTED:17",
		CustomerIdentityID: "customer-1", ProfessionalIdentityID: "professional-1",
		CustomerContactAddress: "+96890000001", ProfessionalContactAddress: "+96890000002",
		CustomerConsentActive: true, ProfessionalConsentActive: true,
		CustomerConsentPolicyVersion: "customer-contact-consent-v1",
		ProfessionalConsentPolicyVersion: "professional-contact-consent-v1",
	}
}

func testService(t *testing.T) (*Service, *fakeStore, *fakeProvider, *fakeResolver) {
	t.Helper()
	store := &fakeStore{providerID: "provider-session-1"}
	provider := &fakeProvider{}
	resolver := &fakeResolver{scope: testScope()}
	service, err := NewService(store, resolver, provider, nil, testPolicy())
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	service.SetClock(func() time.Time { return fixed })
	return service, store, provider, resolver
}

func TestNewServiceRequiresExplicitPolicyAndProvider(t *testing.T) {
	store := &fakeStore{}
	resolver := &fakeResolver{scope: testScope()}
	if _, err := NewService(store, resolver, &fakeProvider{}, nil, Policy{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("empty policy must fail closed, got %v", err)
	}
	if _, err := NewService(store, resolver, nil, nil, testPolicy()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing provider must fail closed, got %v", err)
	}
	policy := testPolicy()
	policy.RetentionDuration = 0
	if _, err := NewService(store, resolver, &fakeProvider{}, nil, policy); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing retention policy must fail closed, got %v", err)
	}
	policy = testPolicy()
	policy.AllowDirectDisclosure = true
	if _, err := NewService(store, resolver, &fakeProvider{}, fakeDisclosureAuthorizer{}, policy); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("direct disclosure without an explicit policy version must fail closed, got %v", err)
	}
}

func TestStartRequiresBothCurrentParticipantConsents(t *testing.T) {
	service, store, provider, resolver := testService(t)
	resolver.scope.ProfessionalConsentActive = false
	_, _, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0001")
	if !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("expected consent denial, got %v", err)
	}
	if store.reserveCalls != 0 || provider.createCalls != 0 {
		t.Fatalf("consent denial must happen before reservation/provider call: store=%d provider=%d", store.reserveCalls, provider.createCalls)
	}
}

func TestStartRejectsStaleParticipantConsentPolicyVersion(t *testing.T) {
	service, store, provider, resolver := testService(t)
	resolver.scope.CustomerConsentPolicyVersion = "outdated-consent-policy"
	_, _, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0009")
	if !errors.Is(err, ErrConsentRequired) || store.reserveCalls != 0 || provider.createCalls != 0 {
		t.Fatalf("stale consent policy must fail before reservation/provider call: err=%v store=%d provider=%d", err, store.reserveCalls, provider.createCalls)
	}
}

func TestStartRejectsNonParticipantAndStaleOrder(t *testing.T) {
	service, store, provider, resolver := testService(t)
	_, _, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "outsider-1"}, "order-1", ChannelVoice, "relay-idem-0002")
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected nonparticipant denial, got %v", err)
	}
	resolver.scope = testScope()
	resolver.scope.OrderState = "RESOLVED"
	_, _, err = service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0003")
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected stale-order denial, got %v", err)
	}
	if store.reserveCalls != 0 || provider.createCalls != 0 {
		t.Fatalf("unauthorized requests must not reserve or call provider: store=%d provider=%d", store.reserveCalls, provider.createCalls)
	}
}

func TestStartUsesMaskedProviderAndPersistsOnlyPolicyMetadata(t *testing.T) {
	service, store, provider, _ := testService(t)
	session, replayed, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0004")
	if err != nil {
		t.Fatal(err)
	}
	if replayed || provider.createCalls != 1 || store.completeCalls != 1 {
		t.Fatalf("unexpected start result: replayed=%v provider=%d complete=%d", replayed, provider.createCalls, store.completeCalls)
	}
	if provider.request.FromAddress != "+96890000001" || provider.request.ToAddress != "+96890000002" {
		t.Fatalf("provider did not receive the resolved private participant addresses")
	}
	if session.MaskedAddress != "+18005550123" || strings.Contains(session.MaskedAddress, "9689000000") {
		t.Fatalf("client result did not contain only the masked address: %#v", session)
	}
	if session.RetentionPolicyVersion != "relay-retention-v1" ||
		session.CustomerConsentPolicyVersion != "customer-contact-consent-v1" ||
		session.ProfessionalConsentPolicyVersion != "professional-contact-consent-v1" ||
		!session.RetainUntil.After(session.ExpiresAt) {
		t.Fatalf("explicit retention metadata was not applied: %#v", session)
	}
	encoded, err := json.Marshal(session)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"+96890000001", "+96890000002", "provider-session-1"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("client session leaked private contact/provider value %q", secret)
		}
	}
	if store.policy.RetentionPolicyVersion != "relay-retention-v1" || store.policy.RetentionDuration <= 0 ||
		store.reservation.MarketID != "OM" || store.reservation.Locale != "en" ||
		store.reservation.CustomerConsentPurpose != "order_contact_relay_customer" ||
		store.reservation.ProfessionalConsentPurpose != "order_contact_relay_professional" {
		t.Fatalf("store did not receive explicit retention policy: %#v", store.policy)
	}
	reservationJSON, err := json.Marshal(store.reservation)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"+96890000001", "+96890000002"} {
		if strings.Contains(string(reservationJSON), secret) {
			t.Fatalf("reservation metadata leaked private contact %q", secret)
		}
	}
}

func TestStartIdempotentReplayDoesNotCreateAnotherProviderSession(t *testing.T) {
	service, store, provider, _ := testService(t)
	existing := Session{
		ID: "session-existing", TenantID: "tenant-1", OrderID: "order-1",
		InitiatorIdentityID: "customer-1", TargetIdentityID: "professional-1",
		Channel: ChannelVoice, MaskedAddress: "+18005550123",
		PolicyVersion: "relay-policy-v1", RetentionPolicyVersion: "relay-retention-v1",
		State: SessionActive,
	}
	store.replay = true
	store.replaySession = &existing
	session, replayed, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0005")
	if err != nil || !replayed || session.ID != existing.ID || provider.createCalls != 0 {
		t.Fatalf("idempotent replay failed: session=%#v replayed=%v err=%v provider=%d", session, replayed, err, provider.createCalls)
	}
}

func TestStartPropagatesRateLimitWithoutProviderFallback(t *testing.T) {
	service, store, provider, _ := testService(t)
	store.reserveErr = ErrRateLimited
	_, _, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0008")
	if !errors.Is(err, ErrRateLimited) || provider.createCalls != 0 || store.completeCalls != 0 {
		t.Fatalf("rate limit must fail closed before provider call: err=%v provider=%d complete=%d", err, provider.createCalls, store.completeCalls)
	}
}

func TestStartProviderFailureNeverFallsBackToDirectDisclosure(t *testing.T) {
	service, store, provider, _ := testService(t)
	provider.createErr = errors.New("provider timeout")
	_, _, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0006")
	if !errors.Is(err, ErrProviderUnavailable) || store.failCalls != 1 || store.failReason != "provider_unavailable" {
		t.Fatalf("provider failure must be explicit and recorded: err=%v store=%#v", err, store)
	}
}

func TestStartRejectsProviderReturningUnderlyingContact(t *testing.T) {
	service, store, provider, _ := testService(t)
	provider.response = ProviderSession{ID: "provider-session-bad", MaskedAddress: "+968 9000 0002", ExpiresAt: time.Date(2027, 1, 1, 12, 5, 0, 0, time.UTC)}
	_, _, err := service.Start(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", ChannelVoice, "relay-idem-0007")
	if !errors.Is(err, ErrProviderUnavailable) || provider.revokeCalls != 1 || store.failReason != "provider_contract_invalid" {
		t.Fatalf("provider contract violation must be revoked and failed: err=%v revoke=%d reason=%s", err, provider.revokeCalls, store.failReason)
	}
}

func TestRevokeProviderFailureRemainsAuditableAndRetryable(t *testing.T) {
	service, store, provider, resolver := testService(t)
	resolver.err = errors.New("membership no longer active")
	provider.revokeErr = errors.New("provider unavailable")
	err := service.Revoke(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", "session-1", "participant_request")
	if !errors.Is(err, ErrProviderUnavailable) || store.beginRevokeCalls != 1 || store.providerFailureCalls != 1 || store.completeRevokeCalls != 0 {
		t.Fatalf("provider outage must not report successful revocation: err=%v store=%#v", err, store)
	}
}

func TestExpireRevokesProviderAndMarksSessionExpired(t *testing.T) {
	service, store, provider, resolver := testService(t)
	resolver.err = errors.New("order is now closed")
	store.session = Session{ID: "session-1", State: SessionActive, ExpiresAt: time.Date(2027, 1, 1, 11, 59, 0, 0, time.UTC)}
	if err := service.Expire(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", "session-1"); err != nil {
		t.Fatal(err)
	}
	if store.beginExpireCalls != 1 || store.completeExpireCalls != 1 || provider.revokeCalls != 1 || store.session.State != SessionExpired {
		t.Fatalf("expiry must revoke provider and persist terminal state: store=%#v provider=%#v", store, provider)
	}
}

func TestExpireProviderOutageDoesNotReportCompletion(t *testing.T) {
	service, store, provider, _ := testService(t)
	store.session = Session{ID: "session-1", State: SessionActive, ExpiresAt: time.Date(2027, 1, 1, 11, 59, 0, 0, time.UTC)}
	provider.revokeErr = errors.New("provider outage")
	err := service.Expire(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", "session-1")
	if !errors.Is(err, ErrProviderUnavailable) || store.completeExpireCalls != 0 || store.providerFailureCalls != 1 {
		t.Fatalf("provider outage must remain pending and auditable: err=%v store=%#v", err, store)
	}
}

func TestRevokeRejectsUnconfiguredReasonCode(t *testing.T) {
	service, store, provider, _ := testService(t)
	err := service.Revoke(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", "session-1", "free_text_reason")
	if !errors.Is(err, ErrForbidden) || store.beginRevokeCalls != 0 || provider.revokeCalls != 0 {
		t.Fatalf("unconfigured revocation reason must be rejected before provider call: err=%v store=%d provider=%d", err, store.beginRevokeCalls, provider.revokeCalls)
	}
}

func TestReportAbuseRejectsUnconfiguredReasonCode(t *testing.T) {
	service, store, provider, _ := testService(t)
	err := service.ReportAbuse(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", "session-1", "free_text_reason")
	if !errors.Is(err, ErrForbidden) || store.abuseCalls != 0 || provider.revokeCalls != 0 {
		t.Fatalf("unconfigured abuse reason must be rejected before provider call: err=%v store=%d provider=%d", err, store.abuseCalls, provider.revokeCalls)
	}
}

func TestReportAbuseRecordsReasonAndRevokesRelay(t *testing.T) {
	service, store, provider, resolver := testService(t)
	resolver.err = errors.New("participant membership revoked")
	if err := service.ReportAbuse(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "customer-1"}, "order-1", "session-1", "harassment"); err != nil {
		t.Fatal(err)
	}
	if store.abuseCalls != 1 || provider.revokeCalls != 1 || store.completeRevokeCalls != 1 {
		t.Fatalf("abuse report must be recorded and relay revoked: store=%#v provider=%#v", store, provider)
	}
}

func TestDisclosureRequiresPolicyAndSeparateHumanAuthorization(t *testing.T) {
	service, store, _, _ := testService(t)
	if _, err := service.Disclose(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "operator-1"}, "order-1", "customer-1", "safety_review"); !errors.Is(err, ErrDisclosureUnavailable) {
		t.Fatalf("disclosure must remain disabled without policy: %v", err)
	}
	policy := testPolicy()
	policy.AllowDirectDisclosure = true
	policy.DisclosurePolicyVersion = "contact-disclosure-v1"
	policy.DisclosureReasonCodes = []string{"safety_review"}
	store = &fakeStore{}
	authorization := fakeDisclosureAuthorizer{authorization: DisclosureAuthorization{
		TenantID: "tenant-1", OrderID: "order-1", ActorIdentityID: "operator-1",
		TargetIdentityID: "customer-1", ContactAddress: "+96890000001",
		ReasonCode: "safety_review", GrantID: "grant-1", DisclosurePolicyVersion: "contact-disclosure-v1",
	}}
	service, err := NewService(store, &fakeResolver{scope: testScope()}, &fakeProvider{}, authorization, policy)
	if err != nil {
		t.Fatal(err)
	}
	disclosure, err := service.Disclose(context.Background(), Principal{TenantID: "tenant-1", IdentityID: "operator-1"}, "order-1", "customer-1", "safety_review")
	if err != nil || disclosure.ContactAddress != "+96890000001" || disclosure.DisclosurePolicyVersion != "contact-disclosure-v1" || store.disclosureCalls != 1 {
		t.Fatalf("authorized disclosure failed: disclosure=%#v err=%v store=%#v", disclosure, err, store)
	}
	encoded, err := json.Marshal(store.disclosure)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "+96890000001") {
		t.Fatal("disclosure audit must not persist the raw contact address")
	}
}

func TestPolicyRejectsImplicitOrDuplicateConfiguration(t *testing.T) {
	policy := testPolicy()
	policy.AllowedChannels = nil
	if policy.valid() {
		t.Fatal("empty channels must not silently enable a default")
	}
	policy = testPolicy()
	policy.AllowedOrderStates = []string{"ACCEPTED", "ACCEPTED"}
	if policy.valid() {
		t.Fatal("duplicate lifecycle states must be rejected")
	}
	policy = testPolicy()
	policy.RetentionDuration = time.Minute
	if policy.valid() {
		t.Fatal("retention must cover the relay session lifetime")
	}
	policy = testPolicy()
	policy.AbuseReasonCodes = nil
	if policy.valid() {
		t.Fatal("missing abuse reason policy must be rejected")
	}
}
