package contact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

var (
	ErrUnavailable          = errors.New("contact relay is unavailable")
	ErrForbidden            = errors.New("contact relay access is forbidden")
	ErrInvalid              = errors.New("invalid contact relay request")
	ErrConsentRequired      = errors.New("current participant consent is required")
	ErrProviderUnavailable  = errors.New("contact relay provider is unavailable")
	ErrConflict              = errors.New("contact relay idempotency conflict")
	ErrRateLimited           = errors.New("contact relay rate limit exceeded")
	ErrActiveSessionLimit    = errors.New("contact relay active session limit reached")
	ErrDisclosureUnavailable = errors.New("direct contact disclosure is unavailable")
)

type Role string

const (
	RoleCustomer     Role = "customer"
	RoleProfessional Role = "professional"
)

type Channel string

const (
	ChannelVoice Channel = "voice"
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

type Principal struct {
	TenantID   string
	IdentityID string
}

// OrderScope is returned only by a trusted application resolver. Contact
// addresses are transient provider inputs and must never be serialized,
// persisted, audited, or returned to a client.
type OrderScope struct {
	TenantID                  string
	OrderID                   string
	MarketID                  string
	Locale                    string
	OrderState                string
	StateVersion              string
	CustomerIdentityID        string
	ProfessionalIdentityID    string
	CustomerContactAddress    string
	ProfessionalContactAddress string
	CustomerConsentActive             bool
	ProfessionalConsentActive         bool
	CustomerConsentPolicyVersion     string
	ProfessionalConsentPolicyVersion string
}

type Resolver interface {
	ResolveOrderContactScope(context.Context, Principal, string) (OrderScope, error)
}

type Policy struct {
	Version                 string
	RetentionPolicyVersion          string
	CustomerConsentPolicyVersion     string
	ProfessionalConsentPolicyVersion string
	CustomerConsentPurpose           string
	ProfessionalConsentPurpose       string
	DisclosurePolicyVersion          string
	DisclosureReasonCodes            []string
	RevocationReasonCodes            []string
	SessionTTL              time.Duration
	RetentionDuration       time.Duration
	AllowedOrderStates      []string
	AllowedChannels         []Channel
	RateLimitCount          int
	RateLimitWindow         time.Duration
	MaxActiveSessionsPerOrder int
	AbuseReasonCodes        []string
	AllowDirectDisclosure   bool
}

func (p Policy) valid() bool {
	if !validIdentifier(p.Version) || !validIdentifier(p.RetentionPolicyVersion) ||
		!validIdentifier(p.CustomerConsentPolicyVersion) || !validIdentifier(p.ProfessionalConsentPolicyVersion) ||
		!validIdentifier(p.CustomerConsentPurpose) || !validIdentifier(p.ProfessionalConsentPurpose) ||
		(p.AllowDirectDisclosure && (!validIdentifier(p.DisclosurePolicyVersion) || len(p.DisclosureReasonCodes) == 0)) ||
		p.SessionTTL <= 0 || p.RetentionDuration < p.SessionTTL ||
		p.RateLimitCount < 1 || p.RateLimitWindow <= 0 ||
		p.MaxActiveSessionsPerOrder < 1 ||
		len(p.AllowedOrderStates) == 0 ||
		len(p.AllowedChannels) == 0 ||
		len(p.AbuseReasonCodes) == 0 ||
		len(p.RevocationReasonCodes) == 0 {
		return false
	}
	states := make(map[string]struct{}, len(p.AllowedOrderStates))
	for _, state := range p.AllowedOrderStates {
		if !validIdentifier(state) {
			return false
		}
		if _, exists := states[state]; exists {
			return false
		}
		states[state] = struct{}{}
	}
	channels := make(map[Channel]struct{}, len(p.AllowedChannels))
	for _, channel := range p.AllowedChannels {
		if channel != ChannelVoice && channel != ChannelSMS && channel != ChannelEmail {
			return false
		}
		if _, exists := channels[channel]; exists {
			return false
		}
		channels[channel] = struct{}{}
	}
	disclosureReasons := make(map[string]struct{}, len(p.DisclosureReasonCodes))
	for _, reason := range p.DisclosureReasonCodes {
		if !validIdentifier(reason) {
			return false
		}
		if _, exists := disclosureReasons[reason]; exists {
			return false
		}
		disclosureReasons[reason] = struct{}{}
	}
	revocationReasons := make(map[string]struct{}, len(p.RevocationReasonCodes))
	for _, reason := range p.RevocationReasonCodes {
		if !validIdentifier(reason) {
			return false
		}
		if _, exists := revocationReasons[reason]; exists {
			return false
		}
		revocationReasons[reason] = struct{}{}
	}
	reasons := make(map[string]struct{}, len(p.AbuseReasonCodes))
	for _, reason := range p.AbuseReasonCodes {
		if !validIdentifier(reason) {
			return false
		}
		if _, exists := reasons[reason]; exists {
			return false
		}
		reasons[reason] = struct{}{}
	}
	return true
}

func (p Policy) allowsState(state string) bool {
	for _, allowed := range p.AllowedOrderStates {
		if state == allowed {
			return true
		}
	}
	return false
}

func (p Policy) allowsChannel(channel Channel) bool {
	for _, allowed := range p.AllowedChannels {
		if channel == allowed {
			return true
		}
	}
	return false
}

func (p Policy) allowsDisclosureReason(reason string) bool {
	for _, allowed := range p.DisclosureReasonCodes {
		if reason == allowed {
			return true
		}
	}
	return false
}

func (p Policy) allowsRevocationReason(reason string) bool {
	for _, allowed := range p.RevocationReasonCodes {
		if reason == allowed {
			return true
		}
	}
	return false
}

func (p Policy) allowsAbuseReason(reason string) bool {
	for _, allowed := range p.AbuseReasonCodes {
		if reason == allowed {
			return true
		}
	}
	return false
}

// ProviderRequest contains private contact addresses and must only be passed to
// the provider adapter. Implementations must not log or persist either address.
type ProviderRequest struct {
	TenantID        string
	OrderID         string
	InitiatorID     string
	TargetID        string
	Channel         Channel
	FromAddress     string
	ToAddress       string
	IdempotencyKey  string
	PolicyVersion   string
	ExpiresAt       time.Time
}

type ProviderSession struct {
	ID           string
	MaskedAddress string
	ExpiresAt    time.Time
}

type Provider interface {
	CreateRelay(context.Context, ProviderRequest) (ProviderSession, error)
	RevokeRelay(context.Context, string) error
}

type SessionState string

const (
	SessionPending           SessionState = "pending"
	SessionActive            SessionState = "active"
	SessionRevocationPending SessionState = "revocation_pending"
	SessionRevoked           SessionState = "revoked"
	SessionExpired           SessionState = "expired"
	SessionFailed            SessionState = "failed"
)

// Session deliberately excludes both underlying participant contact addresses
// and provider credentials/session capabilities.
type Session struct {
	ID                     string
	TenantID               string
	OrderID                string
	MarketID               string
	Locale                 string
	OrderState             string
	StateVersion           string
	InitiatorIdentityID    string
	TargetIdentityID       string
	Channel                Channel
	MaskedAddress          string
	PolicyVersion                   string
	RetentionPolicyVersion          string
	CustomerConsentPolicyVersion     string
	ProfessionalConsentPolicyVersion string
	CustomerConsentPurpose           string
	ProfessionalConsentPurpose       string
	State                  SessionState
	CreatedAt              time.Time
	ExpiresAt              time.Time
	RetainUntil            time.Time
	RevokedAt              *time.Time
}

type Reservation struct {
	ID                          string
	TenantID                    string
	OrderID                     string
	MarketID                    string
	Locale                      string
	OrderState                  string
	StateVersion                string
	CustomerConsentPurpose      string
	ProfessionalConsentPurpose  string
	InitiatorIdentityID    string
	TargetIdentityID       string
	Channel                Channel
	PolicyVersion                   string
	RetentionPolicyVersion          string
	CustomerConsentPolicyVersion     string
	ProfessionalConsentPolicyVersion string
	IdempotencyKey         string
	RequestHash            string
	CreatedAt              time.Time
	ExpiresAt              time.Time
	RetainUntil            time.Time
	Session                *Session
}

type Store interface {
	// Reserve must atomically enforce idempotency, per-principal rate limits,
	// MaxActiveSessionsPerOrder, and retention metadata. It must persist metadata only.
	Reserve(context.Context, Reservation, Policy) (Reservation, bool, error)
	// Complete must revalidate order state, participants and both current consent
// grants in the same transaction that activates the session. It persists only
// the provider session reference, masked address and policy metadata.
	Complete(context.Context, Reservation, ProviderSession, Policy) (Session, error)
	Fail(context.Context, Reservation, string) error
	// BeginRevoke must authorize the original session participant even after consent or order access changes.
	BeginRevoke(context.Context, Principal, string, string, string, time.Time) (Session, string, error)
	CompleteRevoke(context.Context, string, time.Time) error
	// BeginExpire must only expire a due session and authorize its original participant.
	BeginExpire(context.Context, Principal, string, string, time.Time) (Session, string, error)
	CompleteExpire(context.Context, string, time.Time) error
	// RecordProviderFailure appends a reason code and operation only, never provider credentials or contacts.
	RecordProviderFailure(context.Context, string, string, time.Time) error
	// ReportAbuse must authorize the original session participant and append the report before provider revocation.
	ReportAbuse(context.Context, Principal, string, string, string, time.Time) (Session, string, error)
	// RecordDisclosure must append metadata only; it must never persist the raw contact address.
	RecordDisclosure(context.Context, DisclosureRecord) error
}

type DisclosureAuthorization struct {
	TenantID        string
	OrderID         string
	ActorIdentityID string
	TargetIdentityID string
	ContactAddress  string
	ReasonCode      string
	GrantID                 string
	DisclosurePolicyVersion string
}

// DisclosureAuthorizer must verify a separate human action, the exact disclosure
// policy version, target participant, and reason before returning a contact address.
type DisclosureAuthorizer interface {
	AuthorizeDisclosure(context.Context, Principal, string, string, string) (DisclosureAuthorization, error)
}

type DisclosureRecord struct {
	TenantID         string
	OrderID          string
	ActorIdentityID  string
	TargetIdentityID string
	ReasonCode       string
	GrantID          string
	PolicyVersion           string
	DisclosurePolicyVersion string
	RetentionPolicyVersion  string
	At                      time.Time
	RetainUntil             time.Time
}

type Disclosure struct {
	ContactAddress string
	PolicyVersion           string
	DisclosurePolicyVersion string
	DisclosedAt             time.Time
}

type Service struct {
	store      Store
	resolver   Resolver
	provider   Provider
	authorizer DisclosureAuthorizer
	policy     Policy
	now        func() time.Time
}

func NewService(store Store, resolver Resolver, provider Provider, authorizer DisclosureAuthorizer, policy Policy) (*Service, error) {
	if store == nil || resolver == nil || provider == nil || !policy.valid() ||
		(policy.AllowDirectDisclosure && authorizer == nil) {
		return nil, ErrUnavailable
	}
	return &Service{store: store, resolver: resolver, provider: provider, authorizer: authorizer, policy: policy, now: time.Now}, nil
}

func (s *Service) SetClock(now func() time.Time) {
	if s != nil && now != nil {
		s.now = now
	}
}

func (s *Service) Start(ctx context.Context, principal Principal, orderID string, channel Channel, idempotencyKey string) (Session, bool, error) {
	if s == nil || s.store == nil || s.resolver == nil || s.provider == nil || !s.policy.valid() {
		return Session{}, false, ErrUnavailable
	}
	if !validPrincipal(principal) || !validIdentifier(orderID) ||
		!s.policy.allowsChannel(channel) || !validIdempotencyKey(idempotencyKey) {
		return Session{}, false, ErrInvalid
	}
	scope, err := s.resolver.ResolveOrderContactScope(ctx, principal, orderID)
	if errors.Is(err, ErrUnavailable) || errors.Is(err, ErrConsentRequired) {
		return Session{}, false, err
	}
	if err != nil || !authorizedParticipant(scope, principal, orderID) {
		return Session{}, false, ErrForbidden
	}
	if !validIdentifier(scope.MarketID) || !validIdentifier(scope.Locale) ||
		!s.policy.allowsState(scope.OrderState) || scope.StateVersion == "" {
		return Session{}, false, ErrForbidden
	}
	if !scope.CustomerConsentActive || !scope.ProfessionalConsentActive ||
		scope.CustomerConsentPolicyVersion != s.policy.CustomerConsentPolicyVersion ||
		scope.ProfessionalConsentPolicyVersion != s.policy.ProfessionalConsentPolicyVersion {
		return Session{}, false, ErrConsentRequired
	}

	fromAddress, toAddress, targetID := participantAddresses(scope, principal.IdentityID)
	if !validContactAddress(fromAddress) || !validContactAddress(toAddress) || sameContactAddress(fromAddress, toAddress) {
		return Session{}, false, fmt.Errorf("%w: resolved participant contact addresses failed validation", ErrUnavailable)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	expiresAt := now.Add(s.policy.SessionTTL)
	retainUntil := now.Add(s.policy.RetentionDuration)
	if !expiresAt.After(now) || !retainUntil.After(now) {
		return Session{}, false, fmt.Errorf("%w: relay expiry or retention window is invalid", ErrUnavailable)
	}
	hash := requestHash(scope, principal.IdentityID, targetID, channel, s.policy)
	reservation := Reservation{
		TenantID: principal.TenantID, OrderID: orderID,
		MarketID: scope.MarketID, Locale: scope.Locale,
		OrderState: scope.OrderState, StateVersion: scope.StateVersion,
		CustomerConsentPurpose: s.policy.CustomerConsentPurpose,
		ProfessionalConsentPurpose: s.policy.ProfessionalConsentPurpose,
		InitiatorIdentityID: principal.IdentityID, TargetIdentityID: targetID,
		Channel: channel, PolicyVersion: s.policy.Version,
		RetentionPolicyVersion: s.policy.RetentionPolicyVersion,
		CustomerConsentPolicyVersion: scope.CustomerConsentPolicyVersion,
		ProfessionalConsentPolicyVersion: scope.ProfessionalConsentPolicyVersion,
		IdempotencyKey: idempotencyKey, RequestHash: hash,
		CreatedAt: now, ExpiresAt: expiresAt, RetainUntil: retainUntil,
	}
	saved, replayed, err := s.store.Reserve(ctx, reservation, s.policy)
	if err != nil {
		return Session{}, false, err
	}
	if replayed {
		if saved.Session == nil || saved.Session.State != SessionActive {
			return Session{}, true, ErrConflict
		}
		return *saved.Session, true, nil
	}
	providerSession, err := s.provider.CreateRelay(ctx, ProviderRequest{
		TenantID: principal.TenantID, OrderID: orderID,
		InitiatorID: principal.IdentityID, TargetID: targetID,
		Channel: channel, FromAddress: fromAddress, ToAddress: toAddress,
		IdempotencyKey: idempotencyKey, PolicyVersion: s.policy.Version, ExpiresAt: expiresAt,
	})
	if err != nil {
		_ = s.store.Fail(ctx, saved, "provider_unavailable")
		return Session{}, false, ErrProviderUnavailable
	}
	if !validProviderSession(providerSession, fromAddress, toAddress, now, expiresAt) {
		if strings.TrimSpace(providerSession.ID) != "" {
			_ = s.provider.RevokeRelay(ctx, providerSession.ID)
		}
		_ = s.store.Fail(ctx, saved, "provider_contract_invalid")
		return Session{}, false, ErrProviderUnavailable
	}
	session, err := s.store.Complete(ctx, saved, providerSession, s.policy)
	if err != nil {
		_ = s.provider.RevokeRelay(ctx, providerSession.ID)
		_ = s.store.Fail(ctx, saved, "persistence_failed")
		return Session{}, false, fmt.Errorf("%w: persist relay session: %v", ErrUnavailable, err)
	}
	if !validSession(session, saved, providerSession, s.policy) {
		_ = s.provider.RevokeRelay(ctx, providerSession.ID)
		_ = s.store.Fail(ctx, saved, "persistence_contract_invalid")
		return Session{}, false, fmt.Errorf("%w: persisted relay session failed contract validation", ErrUnavailable)
	}
	return session, false, nil
}

func (s *Service) Revoke(ctx context.Context, principal Principal, orderID, sessionID, reasonCode string) error {
	if s == nil || s.store == nil || s.resolver == nil || s.provider == nil {
		return ErrUnavailable
	}
	if !validPrincipal(principal) || !validIdentifier(orderID) || !validIdentifier(sessionID) || !validIdentifier(reasonCode) {
		return ErrInvalid
	}
	if !s.policy.allowsRevocationReason(reasonCode) {
		return ErrForbidden
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	session, providerID, err := s.store.BeginRevoke(ctx, principal, orderID, sessionID, reasonCode, now)
	if err != nil {
		return err
	}
	if providerID == "" {
		if session.State == SessionRevoked || session.State == SessionExpired {
			return nil
		}
		return ErrUnavailable
	}
	if err := s.provider.RevokeRelay(ctx, providerID); err != nil {
		_ = s.store.RecordProviderFailure(ctx, sessionID, "revoke", now)
		return ErrProviderUnavailable
	}
	if err := s.store.CompleteRevoke(ctx, sessionID, now); err != nil {
		return ErrUnavailable
	}
	_ = session
	return nil
}

// Expire terminates a provider relay after its explicit session TTL. The
// store must reject early expiry and append an auditable state transition.
func (s *Service) Expire(ctx context.Context, principal Principal, orderID, sessionID string) error {
	if s == nil || s.store == nil || s.resolver == nil || s.provider == nil {
		return ErrUnavailable
	}
	if !validPrincipal(principal) || !validIdentifier(orderID) || !validIdentifier(sessionID) {
		return ErrInvalid
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	session, providerID, err := s.store.BeginExpire(ctx, principal, orderID, sessionID, now)
	if err != nil {
		return err
	}
	if session.ExpiresAt.After(now) {
		return ErrConflict
	}
	if providerID == "" {
		if session.State == SessionExpired || session.State == SessionRevoked {
			return nil
		}
		return ErrUnavailable
	}
	if err := s.provider.RevokeRelay(ctx, providerID); err != nil {
		_ = s.store.RecordProviderFailure(ctx, sessionID, "expire", now)
		return ErrProviderUnavailable
	}
	if err := s.store.CompleteExpire(ctx, sessionID, now); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) ReportAbuse(ctx context.Context, principal Principal, orderID, sessionID, reasonCode string) error {
	if s == nil || s.store == nil || s.resolver == nil || s.provider == nil {
		return ErrUnavailable
	}
	if !validPrincipal(principal) || !validIdentifier(orderID) || !validIdentifier(sessionID) || !validIdentifier(reasonCode) {
		return ErrInvalid
	}
	if !s.policy.allowsAbuseReason(reasonCode) {
		return ErrForbidden
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	reportedSession, providerID, err := s.store.ReportAbuse(ctx, principal, orderID, sessionID, reasonCode, now)
	if err != nil {
		return err
	}
	if providerID == "" {
		if reportedSession.State == SessionRevoked || reportedSession.State == SessionExpired {
			return nil
		}
		return ErrUnavailable
	}
	if err := s.provider.RevokeRelay(ctx, providerID); err != nil {
		_ = s.store.RecordProviderFailure(ctx, sessionID, "abuse_revoke", now)
		return ErrProviderUnavailable
	}
	if err := s.store.CompleteRevoke(ctx, sessionID, now); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) Disclose(ctx context.Context, principal Principal, orderID, targetIdentityID, reasonCode string) (Disclosure, error) {
	if s == nil || !s.policy.AllowDirectDisclosure || s.authorizer == nil || s.store == nil {
		return Disclosure{}, ErrDisclosureUnavailable
	}
	if !validPrincipal(principal) || !validIdentifier(orderID) ||
		!validIdentifier(targetIdentityID) || !validIdentifier(reasonCode) {
		return Disclosure{}, ErrInvalid
	}
	if !s.policy.allowsDisclosureReason(reasonCode) {
		return Disclosure{}, ErrForbidden
	}
	authorization, err := s.authorizer.AuthorizeDisclosure(ctx, principal, orderID, targetIdentityID, reasonCode)
	if err != nil || authorization.TenantID != principal.TenantID ||
		authorization.OrderID != orderID || authorization.ActorIdentityID != principal.IdentityID ||
		authorization.TargetIdentityID != targetIdentityID || !validContactAddress(authorization.ContactAddress) ||
		!validIdentifier(authorization.ReasonCode) || authorization.ReasonCode != reasonCode ||
		!validIdentifier(authorization.GrantID) || authorization.DisclosurePolicyVersion != s.policy.DisclosurePolicyVersion {
		return Disclosure{}, ErrForbidden
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	record := DisclosureRecord{
		TenantID: authorization.TenantID, OrderID: authorization.OrderID,
		ActorIdentityID: authorization.ActorIdentityID, TargetIdentityID: authorization.TargetIdentityID,
		ReasonCode: authorization.ReasonCode, GrantID: authorization.GrantID,
		PolicyVersion: s.policy.Version, DisclosurePolicyVersion: s.policy.DisclosurePolicyVersion,
		RetentionPolicyVersion: s.policy.RetentionPolicyVersion, At: now,
		RetainUntil: now.Add(s.policy.RetentionDuration),
	}
	if err := s.store.RecordDisclosure(ctx, record); err != nil {
		return Disclosure{}, ErrUnavailable
	}
	return Disclosure{ContactAddress: authorization.ContactAddress, PolicyVersion: s.policy.Version, DisclosurePolicyVersion: s.policy.DisclosurePolicyVersion, DisclosedAt: now}, nil
}

func authorizedParticipant(scope OrderScope, principal Principal, orderID string) bool {
	return scope.TenantID == principal.TenantID && scope.OrderID == orderID &&
		scope.StateVersion != "" && scope.CustomerIdentityID != "" && scope.ProfessionalIdentityID != "" &&
		scope.CustomerIdentityID != scope.ProfessionalIdentityID &&
		(principal.IdentityID == scope.CustomerIdentityID || principal.IdentityID == scope.ProfessionalIdentityID)
}

func participantAddresses(scope OrderScope, initiatorID string) (fromAddress, toAddress, targetID string) {
	if initiatorID == scope.CustomerIdentityID {
		return scope.CustomerContactAddress, scope.ProfessionalContactAddress, scope.ProfessionalIdentityID
	}
	return scope.ProfessionalContactAddress, scope.CustomerContactAddress, scope.CustomerIdentityID
}

func validProviderSession(session ProviderSession, fromAddress, toAddress string, now, requestedExpiry time.Time) bool {
	return validIdentifier(session.ID) && validContactAddress(session.MaskedAddress) &&
		!sameContactAddress(session.MaskedAddress, fromAddress) && !sameContactAddress(session.MaskedAddress, toAddress) &&
		session.ExpiresAt.After(now) && !session.ExpiresAt.After(requestedExpiry)
}

func validSession(session Session, reservation Reservation, providerSession ProviderSession, policy Policy) bool {
	return validIdentifier(session.ID) && session.TenantID == reservation.TenantID &&
		session.OrderID == reservation.OrderID && session.MarketID == reservation.MarketID &&
		session.Locale == reservation.Locale && session.OrderState == reservation.OrderState &&
		session.StateVersion == reservation.StateVersion && session.InitiatorIdentityID == reservation.InitiatorIdentityID &&
		session.TargetIdentityID == reservation.TargetIdentityID && session.Channel == reservation.Channel &&
		session.MaskedAddress == providerSession.MaskedAddress && session.PolicyVersion == policy.Version &&
		session.RetentionPolicyVersion == policy.RetentionPolicyVersion &&
		session.CustomerConsentPolicyVersion == reservation.CustomerConsentPolicyVersion &&
		session.ProfessionalConsentPolicyVersion == reservation.ProfessionalConsentPolicyVersion &&
		session.CustomerConsentPurpose == reservation.CustomerConsentPurpose &&
		session.ProfessionalConsentPurpose == reservation.ProfessionalConsentPurpose && session.State == SessionActive &&
		session.ExpiresAt.Equal(providerSession.ExpiresAt) && session.RetainUntil.Equal(reservation.RetainUntil) && !session.RetainUntil.Before(session.ExpiresAt) &&
		session.CreatedAt.Equal(reservation.CreatedAt)
}

func validPrincipal(principal Principal) bool {
	return validIdentifier(principal.TenantID) && validIdentifier(principal.IdentityID)
}

func validContactAddress(value string) bool {
	if strings.TrimSpace(value) != value || len(value) < 3 || len(value) > 320 {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validIdentifier(value string) bool {
	if value == "" || len(value) > 120 || strings.TrimSpace(value) != value {
		return false
	}
	for index, character := range []byte(value) {
		alphanumeric := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9'
		if index == 0 && !alphanumeric {
			return false
		}
		if !alphanumeric && character != '.' && character != '_' && character != ':' && character != '-' {
			return false
		}
	}
	return true
}

func sameContactAddress(left, right string) bool {
	normalize := func(value string) string {
		value = strings.ToLower(strings.TrimSpace(value))
		if strings.Contains(value, "@") {
			return value
		}
		var digits strings.Builder
		for _, character := range value {
			if character >= '0' && character <= '9' {
				digits.WriteRune(character)
			}
		}
		if digits.Len() > 0 {
			return digits.String()
		}
		return value
	}
	return normalize(left) == normalize(right)
}

func validIdempotencyKey(value string) bool {
	if len(value) < 8 || len(value) > 200 || strings.TrimSpace(value) != value {
		return false
	}
	for _, character := range []byte(value) {
		if character < 0x21 || character > 0x7e {
			return false
		}
	}
	return true
}

func requestHash(scope OrderScope, initiatorID string, targetID string, channel Channel, policy Policy) string {
	value := strings.Join([]string{
		scope.TenantID, scope.OrderID, scope.MarketID, scope.Locale, scope.OrderState, scope.StateVersion,
		initiatorID, targetID, string(channel), policy.Version, policy.RetentionPolicyVersion,
		policy.CustomerConsentPurpose, policy.CustomerConsentPolicyVersion,
		policy.ProfessionalConsentPurpose, policy.ProfessionalConsentPolicyVersion,
	}, "\x00")
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
