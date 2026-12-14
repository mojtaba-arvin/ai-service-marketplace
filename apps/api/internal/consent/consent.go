// Package consent provides the platform-owned, purpose-specific consent
// contract. It deliberately contains no legal policy defaults or marketing
// preference semantics. Persistence and HTTP wiring are supplied by the
// application boundary after coordinator allocation.
package consent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrInvalidPolicy = errors.New("invalid consent policy")
	ErrPolicyUnavailable = errors.New("consent policy is not explicitly published and current")
	ErrPolicyVersionMismatch = errors.New("consent policy version is not current")
	ErrInvalidRequest = errors.New("invalid consent request")
	ErrUnauthorized = errors.New("consent action is not authorized")
	ErrConsentRequired = errors.New("current purpose-specific consent is required")
	ErrConflict = errors.New("consent idempotency or lifecycle conflict")
	ErrNotFound = errors.New("consent record not found")
)

const GrantSourceCustomerExplicit = "customer_explicit"

type PolicyStatus string

const (
	PolicyPublished PolicyStatus = "published"
	PolicyRetired PolicyStatus = "retired"
)

var (
	identifierPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,119}$`)
	marketPattern = regexp.MustCompile(`^[A-Z]{2,8}$`)
	localePattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$`)
	purposePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// Scope is derived by the trusted application boundary. TenantID must never
// come from a request body or query parameter.
type Scope struct {
	TenantID string
	MarketID string
	Locale string
	Purpose string
}

func (s Scope) valid() bool {
	return validIdentifier(s.TenantID) && marketPattern.MatchString(s.MarketID) &&
		localePattern.MatchString(s.Locale) && purposePattern.MatchString(s.Purpose)
}

func (s Scope) key() string {
	return strings.Join([]string{s.TenantID, s.MarketID, s.Locale, s.Purpose}, "\x00")
}

// Policy is adopter-supplied configuration. DocumentSHA256 fingerprints the
// exact policy text shown to the customer; this package never invents or stores
// legal wording, legal basis, jurisdictional rules, or retention periods.
type Policy struct {
	Scope
	Version string
	DocumentSHA256 string
	Status PolicyStatus
	Current bool
	PublishedAt time.Time
}

func (p Policy) valid(now time.Time) bool {
	if !p.Scope.valid() || !versionPattern.MatchString(p.Version) ||
		!digestPattern.MatchString(p.DocumentSHA256) || p.PublishedAt.IsZero() ||
		p.PublishedAt.After(now) {
		return false
	}
	if p.Status != PolicyPublished && p.Status != PolicyRetired {
		return false
	}
	if p.Current && p.Status != PolicyPublished {
		return false
	}
	return true
}

// PolicyResolver returns only an exact current policy for the supplied scope.
// A missing or ambiguous policy must fail closed; no locale/market fallback is
// permitted.
type PolicyResolver interface {
	ResolveCurrent(context.Context, Scope) (Policy, error)
}

// Registry is an immutable configuration snapshot. An adopter must explicitly
// provide each published policy and mark exactly one current version per
// configured scope. An empty registry is valid but denies all consent grants.
type Registry struct {
	current map[string]Policy
}

func NewRegistry(policies []Policy, now time.Time) (*Registry, error) {
	if now.IsZero() {
		return nil, ErrInvalidPolicy
	}
	current := make(map[string]Policy)
	versions := make(map[string]struct{}, len(policies))
	for _, policy := range policies {
		if !policy.valid(now) {
			return nil, ErrInvalidPolicy
		}
		versionKey := policy.Scope.key() + "\x00" + policy.Version
		if _, exists := versions[versionKey]; exists {
			return nil, ErrInvalidPolicy
		}
		versions[versionKey] = struct{}{}
		if !policy.Current {
			continue
		}
		key := policy.Scope.key()
		if _, exists := current[key]; exists {
			return nil, ErrInvalidPolicy
		}
		current[key] = policy
	}
	return &Registry{current: current}, nil
}

func (r *Registry) ResolveCurrent(ctx context.Context, scope Scope) (Policy, error) {
	if err := ctx.Err(); err != nil {
		return Policy{}, err
	}
	if r == nil || !scope.valid() {
		return Policy{}, ErrPolicyUnavailable
	}
	policy, exists := r.current[scope.key()]
	if !exists {
		return Policy{}, ErrPolicyUnavailable
	}
	return policy, nil
}

type Actor struct {
	TenantID string
	IdentityID string
}

func (a Actor) valid() bool {
	return validIdentifier(a.TenantID) && validIdentifier(a.IdentityID)
}

// Consent is the current projection of an append-only grant/revocation event
// history. A PostgreSQL repository must append revocation events rather than
// mutate or delete the original grant/audit record.
type Consent struct {
	ID string
	TenantID string
	SubjectID string
	MarketID string
	Locale string
	Purpose string
	PolicyVersion string
	DocumentSHA256 string
	GrantActorID string
	GrantSource string
	GrantedAt time.Time
	RevokedAt *time.Time
	RevokedBy string
	RevocationReason string
}

type EventAction string

const (
	EventGranted EventAction = "granted"
	EventRevoked EventAction = "revoked"
)

// Event is an immutable audit fact. Repositories append one event per grant or
// revocation and derive the current Consent projection from the event stream.
type Event struct {
	ID string
	ConsentID string
	TenantID string
	SubjectID string
	Purpose string
	PolicyVersion string
	Action EventAction
	ActorID string
	Source string
	Reason string
	At time.Time
}

func (c Consent) ActiveFor(scope Scope, subjectID string, policy Policy, now time.Time) bool {
	return c.ID != "" && c.TenantID == scope.TenantID && c.SubjectID == subjectID &&
		c.MarketID == scope.MarketID && c.Locale == scope.Locale && c.Purpose == scope.Purpose &&
		c.PolicyVersion == policy.Version && c.DocumentSHA256 == policy.DocumentSHA256 &&
		c.GrantActorID == subjectID && c.GrantSource == GrantSourceCustomerExplicit &&
		!c.GrantedAt.IsZero() && !c.GrantedAt.After(now) && c.RevokedAt == nil &&
		c.RevokedBy == "" && c.RevocationReason == ""
}

// Repository methods must be transactional and tenant-scoped. Grant/Revoke
// must persist immutable events and an idempotency outcome atomically.
// Current must read the latest committed grant/revocation state on every call.
type Repository interface {
	Grant(context.Context, Consent, string, string) (Consent, bool, error)
	Revoke(context.Context, Scope, string, string, string, time.Time, string, string) (Consent, bool, error)
	Current(context.Context, Scope, string) (Consent, error)
	Events(context.Context, Scope, string) ([]Event, error)
}

type GrantCommand struct {
	MarketID string
	Locale string
	Purpose string
	PolicyVersion string
	IdempotencyKey string
}

type RevokeCommand struct {
	MarketID string
	Locale string
	Purpose string
	ConsentID string
	Reason string
	IdempotencyKey string
}

type Service struct {
	Policies PolicyResolver
	Repository Repository
	Now func() time.Time
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Grant records only the authenticated customer's explicit consent. Subject
// and tenant are derived from Actor; callers cannot grant on behalf of another
// identity through this public customer boundary.
func (s Service) Grant(ctx context.Context, actor Actor, command GrantCommand) (Consent, bool, error) {
	if !actor.valid() || s.Policies == nil || s.Repository == nil ||
		!marketPattern.MatchString(command.MarketID) ||
		!localePattern.MatchString(command.Locale) ||
		!purposePattern.MatchString(command.Purpose) ||
		!versionPattern.MatchString(command.PolicyVersion) ||
		!validIdempotencyKey(command.IdempotencyKey) {
		return Consent{}, false, ErrInvalidRequest
	}
	scope := Scope{TenantID: actor.TenantID, MarketID: command.MarketID, Locale: command.Locale, Purpose: command.Purpose}
	now := s.now()
	policy, err := s.Policies.ResolveCurrent(ctx, scope)
	if err != nil {
		return Consent{}, false, err
	}
	if !policy.Current || policy.Status != PolicyPublished || policy.Version != command.PolicyVersion ||
		!policy.valid(now) || policy.Scope != scope {
		return Consent{}, false, ErrPolicyVersionMismatch
	}
	consent := Consent{
		TenantID: actor.TenantID,
		SubjectID: actor.IdentityID,
		MarketID: command.MarketID,
		Locale: command.Locale,
		Purpose: command.Purpose,
		PolicyVersion: policy.Version,
		DocumentSHA256: policy.DocumentSHA256,
		GrantActorID: actor.IdentityID,
		GrantSource: GrantSourceCustomerExplicit,
		GrantedAt: now,
	}
	hash, err := requestHash(struct {
		Scope Scope
		SubjectID string
		PolicyVersion string
		DocumentSHA256 string
		GrantActorID string
		GrantSource string
	}{scope, actor.IdentityID, policy.Version, policy.DocumentSHA256, actor.IdentityID, GrantSourceCustomerExplicit})
	if err != nil {
		return Consent{}, false, err
	}
	return s.Repository.Grant(ctx, consent, command.IdempotencyKey, hash)
}

// Revoke is always available to the consent subject, including after a policy
// has been retired. Revocation does not depend on resolving the current policy.
func (s Service) Revoke(ctx context.Context, actor Actor, command RevokeCommand) (Consent, bool, error) {
	reason := strings.TrimSpace(command.Reason)
	if !actor.valid() || s.Repository == nil ||
		!marketPattern.MatchString(command.MarketID) ||
		!localePattern.MatchString(command.Locale) ||
		!purposePattern.MatchString(command.Purpose) ||
		!validIdentifier(command.ConsentID) ||
		!validIdempotencyKey(command.IdempotencyKey) ||
		reason == "" || len(reason) > 500 {
		return Consent{}, false, ErrInvalidRequest
	}
	scope := Scope{TenantID: actor.TenantID, MarketID: command.MarketID, Locale: command.Locale, Purpose: command.Purpose}
	now := s.now()
	hash, err := requestHash(struct {
		Scope Scope
		SubjectID string
		ConsentID string
		ActorID string
		Reason string
	}{scope, actor.IdentityID, command.ConsentID, actor.IdentityID, reason})
	if err != nil {
		return Consent{}, false, err
	}
	return s.Repository.Revoke(ctx, scope, actor.IdentityID, command.ConsentID, actor.IdentityID, reason, now,
		command.IdempotencyKey, hash)
}

// Require re-reads current consent for every consequential use. Downstream
// modules must call it immediately before each schedule generation or other
// purpose-limited operation; consent is never cached as durable authority.
func (s Service) Require(ctx context.Context, scope Scope, subjectID string) (Consent, error) {
	if !scope.valid() || !validIdentifier(subjectID) || s.Policies == nil || s.Repository == nil {
		return Consent{}, ErrInvalidRequest
	}
	now := s.now()
	policy, err := s.Policies.ResolveCurrent(ctx, scope)
	if err != nil {
		return Consent{}, err
	}
	if !policy.valid(now) || !policy.Current || policy.Status != PolicyPublished || policy.Scope != scope {
		return Consent{}, ErrPolicyUnavailable
	}
	consent, err := s.Repository.Current(ctx, scope, subjectID)
	if errors.Is(err, ErrNotFound) {
		return Consent{}, ErrConsentRequired
	}
	if err != nil {
		return Consent{}, err
	}
	if !consent.ActiveFor(scope, subjectID, policy, now) {
		return Consent{}, ErrConsentRequired
	}
	return consent, nil
}

func requestHash(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) == value && identifierPattern.MatchString(value)
}

func validIdempotencyKey(value string) bool {
	return strings.TrimSpace(value) == value && len(value) >= 8 && len(value) <= 200
}
