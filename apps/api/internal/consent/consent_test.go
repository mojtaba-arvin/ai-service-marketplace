package consent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryOutcome struct {
	hash string
	consent Consent
}

type memoryRepository struct {
	mu sync.Mutex
	next int
	records map[string]Consent
	current map[string]string
	idempotency map[string]memoryOutcome
	events []Event
	nextEvent int
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{
		records: make(map[string]Consent),
		current: make(map[string]string),
		idempotency: make(map[string]memoryOutcome),
	}
}

func memoryScopeKey(scope Scope, subject string) string {
	return scope.key() + "\x00" + subject
}

func (r *memoryRepository) Grant(_ context.Context, consent Consent, key, hash string) (Consent, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idempotencyKey := consent.TenantID + "\x00" + consent.GrantActorID + "\x00" + key
	if prior, exists := r.idempotency[idempotencyKey]; exists {
		if prior.hash != hash {
			return Consent{}, false, ErrConflict
		}
		return prior.consent, true, nil
	}
	r.next++
	consent.ID = fmt.Sprintf("consent-%d", r.next)
	r.records[consent.ID] = consent
	scope := Scope{TenantID: consent.TenantID, MarketID: consent.MarketID, Locale: consent.Locale, Purpose: consent.Purpose}
	r.current[memoryScopeKey(scope, consent.SubjectID)] = consent.ID
	r.idempotency[idempotencyKey] = memoryOutcome{hash: hash, consent: consent}
	r.nextEvent++
	r.events = append(r.events, Event{ID: fmt.Sprintf("event-%d", r.nextEvent), ConsentID: consent.ID,
		TenantID: consent.TenantID, SubjectID: consent.SubjectID, Purpose: consent.Purpose,
		MarketID: consent.MarketID, Locale: consent.Locale, PolicyVersion: consent.PolicyVersion,
		PolicyPublishedAt: consent.PolicyPublishedAt, DocumentSHA256: consent.DocumentSHA256,
		Action: EventGranted, ActorID: consent.GrantActorID, Source: consent.GrantSource, At: consent.GrantedAt})
	return consent, false, nil
}

func (r *memoryRepository) Revoke(_ context.Context, scope Scope, subjectID, consentID, actorID, reason string, at time.Time, key, hash string) (Consent, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idempotencyKey := scope.TenantID + "\x00" + actorID + "\x00" + key
	if prior, exists := r.idempotency[idempotencyKey]; exists {
		if prior.hash != hash {
			return Consent{}, false, ErrConflict
		}
		return prior.consent, true, nil
	}
	consent, exists := r.records[consentID]
	if !exists || consent.TenantID != scope.TenantID || consent.SubjectID != subjectID ||
		consent.MarketID != scope.MarketID || consent.Locale != scope.Locale || consent.Purpose != scope.Purpose {
		return Consent{}, false, ErrNotFound
	}
	if consent.RevokedAt != nil {
		return Consent{}, false, ErrConflict
	}
	revokedAt := at
	consent.RevokedAt = &revokedAt
	consent.RevokedBy = actorID
	consent.RevocationReason = reason
	r.records[consentID] = consent
	r.current[memoryScopeKey(scope, subjectID)] = consentID
	r.idempotency[idempotencyKey] = memoryOutcome{hash: hash, consent: consent}
	r.nextEvent++
	r.events = append(r.events, Event{ID: fmt.Sprintf("event-%d", r.nextEvent), ConsentID: consent.ID,
		TenantID: consent.TenantID, SubjectID: consent.SubjectID, Purpose: consent.Purpose,
		MarketID: consent.MarketID, Locale: consent.Locale, PolicyVersion: consent.PolicyVersion,
		PolicyPublishedAt: consent.PolicyPublishedAt, DocumentSHA256: consent.DocumentSHA256,
		Action: EventRevoked, ActorID: actorID, Reason: reason, At: at})
	return consent, false, nil
}

func (r *memoryRepository) Events(_ context.Context, scope Scope, subjectID string) ([]Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Event, 0)
	for _, event := range r.events {
		if event.TenantID == scope.TenantID && event.SubjectID == subjectID && event.MarketID == scope.MarketID && event.Locale == scope.Locale && event.Purpose == scope.Purpose {
			out = append(out, event)
		}
	}
	return out, nil
}

func (r *memoryRepository) Current(_ context.Context, scope Scope, subjectID string) (Consent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, exists := r.current[memoryScopeKey(scope, subjectID)]
	if !exists {
		return Consent{}, ErrNotFound
	}
	consent, exists := r.records[id]
	if !exists {
		return Consent{}, ErrNotFound
	}
	return consent, nil
}

func testService(t *testing.T, version string) (Service, Scope, Actor, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: "recurring_service_scheduling"}
	policy := Policy{
		Scope: scope,
		Version: version,
		DocumentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Status: PolicyPublished,
		Current: true,
		PublishedAt: now.Add(-time.Hour),
	}
	registry, err := NewRegistry([]Policy{policy}, now)
	if err != nil {
		t.Fatal(err)
	}
	return Service{Policies: registry, Repository: newMemoryRepository(), Now: func() time.Time { return now }},
		scope, Actor{TenantID: scope.TenantID, IdentityID: "customer-1"}, now
}

func TestRegistryRequiresExplicitUniqueCurrentPolicy(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	scope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: "recurring_service_scheduling"}
	policy := Policy{Scope: scope, Version: "v1", DocumentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Minute)}
	if _, err := NewRegistry(nil, now); err != nil {
		t.Fatalf("empty registry should remain valid and fail closed at lookup: %v", err)
	}
	if _, err := NewRegistry([]Policy{policy, policy}, now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("duplicate policy version accepted: %v", err)
	}
	second := policy
	second.Version = "v2"
	if _, err := NewRegistry([]Policy{policy, second}, now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("ambiguous current policy accepted: %v", err)
	}
	retired := policy
	retired.Status = PolicyRetired
	if _, err := NewRegistry([]Policy{retired}, now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("retired current policy accepted: %v", err)
	}
}

func TestGrantAndRequireUseExactPurposeAndPolicyVersion(t *testing.T) {
	service, scope, actor, now := testService(t, "v1")
	grant, replayed, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "v1", IdempotencyKey: "grant-key-0001",
	})
	if err != nil || replayed {
		t.Fatalf("Grant() = %#v replayed=%v err=%v", grant, replayed, err)
	}
	if grant.SubjectID != actor.IdentityID || grant.TenantID != actor.TenantID ||
		grant.GrantActorID != actor.IdentityID || grant.GrantSource != GrantSourceCustomerExplicit ||
		grant.PolicyVersion != "v1" || grant.DocumentSHA256 == "" || !grant.PolicyPublishedAt.Equal(now.Add(-time.Hour)) || !grant.GrantedAt.Equal(now) {
		t.Fatalf("grant lost actor, scope, policy or timestamp provenance: %#v", grant)
	}
	if _, err := service.Require(context.Background(), scope, actor.IdentityID); err != nil {
		t.Fatalf("current consent should be required successfully: %v", err)
	}
	wrongPurpose := scope
	wrongPurpose.Purpose = "marketing"
	if _, err := service.Require(context.Background(), wrongPurpose, actor.IdentityID); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("purpose substitution was not denied: %v", err)
	}
	wrongTenant := scope
	wrongTenant.TenantID = "tenant-2"
	if _, err := service.Require(context.Background(), wrongTenant, actor.IdentityID); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("cross-tenant lookup was not denied: %v", err)
	}
}

func TestGrantRequiresExactCurrentPolicyAndReplaysIdempotently(t *testing.T) {
	service, scope, actor, now := testService(t, "v2")
	marketingScope := scope
	marketingScope.Purpose = "marketing"
	marketingPolicy := Policy{Scope: marketingScope, Version: "marketing-v1",
		DocumentSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour)}
	recurringPolicy := Policy{Scope: scope, Version: "v2",
		DocumentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour)}
	registry, err := NewRegistry([]Policy{recurringPolicy, marketingPolicy}, now)
	if err != nil {
		t.Fatal(err)
	}
	service.Policies = registry
	command := GrantCommand{MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "v1", IdempotencyKey: "grant-key-0002"}
	if _, _, err := service.Grant(context.Background(), actor, command); !errors.Is(err, ErrPolicyVersionMismatch) {
		t.Fatalf("stale policy version accepted: %v", err)
	}
	command.PolicyVersion = "v2"
	first, replayed, err := service.Grant(context.Background(), actor, command)
	if err != nil || replayed {
		t.Fatalf("first Grant() = %#v replayed=%v err=%v", first, replayed, err)
	}
	second, replayed, err := service.Grant(context.Background(), actor, command)
	if err != nil || !replayed || second.ID != first.ID {
		t.Fatalf("idempotent replay = %#v replayed=%v err=%v", second, replayed, err)
	}
	command.Purpose = "marketing"
	command.PolicyVersion = "marketing-v1"
	if _, _, err := service.Grant(context.Background(), actor, command); !errors.Is(err, ErrConflict) {
		t.Fatalf("same idempotency key was reused for a different purpose: %v", err)
	}
}

func TestRevocationImmediatelyDeniesAndCanBeReplayed(t *testing.T) {
	service, scope, actor, _ := testService(t, "v1")
	grant, _, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "v1", IdempotencyKey: "grant-key-0003",
	})
	if err != nil {
		t.Fatal(err)
	}
	revoke := RevokeCommand{MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		ConsentID: grant.ID, Reason: "customer withdrew consent", IdempotencyKey: "revoke-key-0001"}
	revoked, replayed, err := service.Revoke(context.Background(), actor, revoke)
	if err != nil || replayed || revoked.RevokedAt == nil || revoked.RevokedBy != actor.IdentityID ||
		revoked.RevocationReason != revoke.Reason {
		t.Fatalf("Revoke() = %#v replayed=%v err=%v", revoked, replayed, err)
	}
	events, err := service.Repository.(interface {
	Events(context.Context, Scope, string) ([]Event, error)
}).Events(context.Background(), scope, actor.IdentityID)
	if err != nil || len(events) != 2 || events[0].Action != EventGranted ||
		events[1].Action != EventRevoked || events[1].ActorID != actor.IdentityID ||
		events[1].Reason != revoke.Reason {
		t.Fatalf("append-only consent audit history = %#v, err=%v", events, err)
	}
	otherActor := Actor{TenantID: actor.TenantID, IdentityID: "customer-2"}
	if _, _, err := service.Revoke(context.Background(), otherActor, revoke); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another identity revoked this consent: %v", err)
	}
	if _, err := service.Require(context.Background(), scope, actor.IdentityID); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("revoked consent remained active: %v", err)
	}
	again, replayed, err := service.Revoke(context.Background(), actor, revoke)
	if err != nil || !replayed || again.ID != grant.ID {
		t.Fatalf("revocation replay = %#v replayed=%v err=%v", again, replayed, err)
	}
	revoke.Reason = "changed reason"
	if _, _, err := service.Revoke(context.Background(), actor, revoke); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed revocation payload was accepted: %v", err)
	}
}

func TestNewPolicyVersionInvalidatesPreviousConsent(t *testing.T) {
	service, scope, actor, now := testService(t, "v1")
	if _, _, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "v1", IdempotencyKey: "grant-key-0004",
	}); err != nil {
		t.Fatal(err)
	}
	nextPolicy := Policy{Scope: scope, Version: "v2",
		DocumentSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Status: PolicyPublished, Current: true, PublishedAt: now}
	registry, err := NewRegistry([]Policy{nextPolicy}, now)
	if err != nil {
		t.Fatal(err)
	}
	service.Policies = registry
	if _, err := service.Require(context.Background(), scope, actor.IdentityID); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("old policy grant survived policy rotation: %v", err)
	}
}

func TestMissingPolicyAndMalformedRequestFailClosed(t *testing.T) {
	service, scope, actor, now := testService(t, "v1")
	registry, err := NewRegistry(nil, now)
	if err != nil {
		t.Fatal(err)
	}
	service.Policies = registry
	if _, _, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: "v1", IdempotencyKey: "grant-key-0005",
	}); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("missing policy did not fail closed: %v", err)
	}
	if _, err := service.Require(context.Background(), scope, actor.IdentityID); !errors.Is(err, ErrPolicyUnavailable) {
		t.Fatalf("missing policy verifier did not fail closed: %v", err)
	}
	invalid := Actor{TenantID: "tenant-1", IdentityID: " "}
	if _, _, err := service.Grant(context.Background(), invalid, GrantCommand{}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid actor/request accepted: %v", err)
	}
}

func TestMarketingGrantCannotAuthorizeRecurringScheduling(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	marketingScope := Scope{TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM", Purpose: "marketing"}
	policy := Policy{Scope: marketingScope, Version: "marketing-v1",
		DocumentSHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour)}
	recurringScope := marketingScope
	recurringScope.Purpose = "recurring_service_scheduling"
	recurringPolicy := Policy{Scope: recurringScope, Version: "schedule-v1",
		DocumentSHA256: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour)}
	registry, err := NewRegistry([]Policy{policy, recurringPolicy}, now)
	if err != nil {
		t.Fatal(err)
	}
	repository := newMemoryRepository()
	service := Service{Policies: registry, Repository: repository, Now: func() time.Time { return now }}
	actor := Actor{TenantID: "tenant-1", IdentityID: "customer-1"}
	if _, _, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: "OM", Locale: "en-OM", Purpose: "marketing",
		PolicyVersion: "marketing-v1", IdempotencyKey: "grant-key-0006",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Require(context.Background(), recurringScope, actor.IdentityID); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("marketing grant substituted for recurring-service consent: %v", err)
	}
}

func TestProfessionalOrderContactRelayConsentUsesProfessionalExplicitSource(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	scope := Scope{
		TenantID: "tenant-1", MarketID: "OM", Locale: "en-OM",
		Purpose: PurposeOrderContactRelayProfessional,
	}
	policy := Policy{
		Scope: scope, Version: "relay-professional-v1",
		DocumentSHA256: strings.Repeat("c", 64),
		Status: PolicyPublished, Current: true, PublishedAt: now.Add(-time.Hour),
	}
	registry, err := NewRegistry([]Policy{policy}, now)
	if err != nil {
		t.Fatal(err)
	}
	repository := newMemoryRepository()
	service := Service{Policies: registry, Repository: repository, Now: func() time.Time { return now }}
	actor := Actor{TenantID: scope.TenantID, IdentityID: "professional-1"}
	grant, replayed, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: scope.MarketID, Locale: scope.Locale, Purpose: scope.Purpose,
		PolicyVersion: policy.Version, IdempotencyKey: "professional-relay-grant-1",
	})
	if err != nil || replayed {
		t.Fatalf("professional relay grant = %#v replayed=%v err=%v", grant, replayed, err)
	}
	if grant.GrantActorID != actor.IdentityID || grant.GrantSource != GrantSourceProfessionalExplicit ||
		!grant.ActiveFor(scope, actor.IdentityID, policy, now) {
		t.Fatalf("professional relay grant provenance is invalid: %#v", grant)
	}
}

func TestProfessionalLocationConsentUsesProfessionalExplicitSource(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	scope := Scope{
		TenantID: "tenant-1",
		MarketID: "OM",
		Locale: "en-OM",
		Purpose: PurposeProfessionalLocationTracking,
	}
	policy := Policy{
		Scope: scope,
		Version: "location-v1",
		DocumentSHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Status: PolicyPublished,
		Current: true,
		PublishedAt: now.Add(-time.Hour),
	}
	registry, err := NewRegistry([]Policy{policy}, now)
	if err != nil {
		t.Fatal(err)
	}
	repository := newMemoryRepository()
	service := Service{
		Policies: registry,
		Repository: repository,
		Now: func() time.Time { return now },
	}
	actor := Actor{TenantID: scope.TenantID, IdentityID: "professional-1"}
	grant, replayed, err := service.Grant(context.Background(), actor, GrantCommand{
		MarketID: scope.MarketID,
		Locale: scope.Locale,
		Purpose: scope.Purpose,
		PolicyVersion: policy.Version,
		IdempotencyKey: "professional-location-grant-1",
	})
	if err != nil || replayed {
		t.Fatalf("professional location grant = %#v replayed=%v err=%v", grant, replayed, err)
	}
	if grant.GrantActorID != actor.IdentityID || grant.GrantSource != GrantSourceProfessionalExplicit ||
		!grant.ActiveFor(scope, actor.IdentityID, policy, now) {
		t.Fatalf("professional grant provenance is invalid: %#v", grant)
	}
	events, err := repository.Events(context.Background(), scope, actor.IdentityID)
	if err != nil || len(events) != 1 || events[0].Source != GrantSourceProfessionalExplicit {
		t.Fatalf("professional consent audit event is invalid: events=%#v err=%v", events, err)
	}
}
