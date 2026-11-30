package financerules

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type entitlementStore struct {
	mu      sync.Mutex
	records map[string]EntitlementRecord
	events  []EntitlementTransition
}

func (s *entitlementStore) GetEntitlement(_ context.Context, tenantID, id string) (EntitlementRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[tenantID+":"+id]
	if !ok {
		return EntitlementRecord{}, ErrInvalidInput
	}
	return record, nil
}

func (s *entitlementStore) TransitionEntitlement(_ context.Context, command EntitlementTransition) (EntitlementRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := command.TenantID + ":" + command.EntitlementID
	record, ok := s.records[key]
	if !ok || record.State != command.Expected {
		return EntitlementRecord{}, ErrLifecycleConflict
	}
	record.State = command.Next
	switch command.Next {
	case EntitlementStateRedeemed:
		record.RedeemedAt = command.At
	case EntitlementStateExpired:
		record.ExpiredAt = command.At
	case EntitlementStateRevoked:
		record.RevokedAt = command.At
	default:
		return EntitlementRecord{}, ErrLifecycleConflict
	}
	s.records[key] = record
	s.events = append(s.events, command)
	return record, nil
}

func entitlementFixture(expiresAt *time.Time) (EntitlementService, *entitlementStore, Actor) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	record := EntitlementRecord{
		ID: "credit-1", TenantID: "tenant", Kind: Credit,
		ValueClass: NonCashEntitlement, ValueMinor: 500, Currency: "OMR",
		RuleID: "credit-rule", RuleVersion: 2,
		SourceOrderID: "order-1", SourceAttributionID: "attribution-1",
		State: EntitlementStateIssued, ExpiresAt: expiresAt, IssuedAt: now.Add(-time.Hour),
	}
	store := &entitlementStore{records: map[string]EntitlementRecord{"tenant:credit-1": record}}
	grants := applicationGrants{
		ActionRedeemEntitlement: true,
		ActionExpireEntitlement: true,
		ActionRevokeEntitlement: true,
	}
	service := EntitlementService{Repository: store, Grants: grants, Now: func() time.Time { return now }}
	return service, store, Actor{TenantID: "tenant", IdentityID: "operator"}
}

func TestEntitlementRedeemIsAppendOnlyAndSingleTransition(t *testing.T) {
	service, store, actor := entitlementFixture(nil)
	record, err := service.Redeem(context.Background(), actor, "credit-1", "customer redeemed credit")
	if err != nil || record.State != EntitlementStateRedeemed || record.RedeemedAt.IsZero() {
		t.Fatalf("redeem failed: %+v %v", record, err)
	}
	if len(store.events) != 1 || store.events[0].ActorID != actor.IdentityID {
		t.Fatalf("missing immutable redemption event: %+v", store.events)
	}
	if _, err := service.Revoke(context.Background(), actor, "credit-1", "too late"); !errors.Is(err, ErrLifecycleConflict) {
		t.Fatalf("redeemed entitlement was revoked: %v", err)
	}
}

func TestEntitlementExpiryRequiresExplicitDueTimestamp(t *testing.T) {
	service, _, actor := entitlementFixture(nil)
	if _, err := service.Expire(context.Background(), actor, "credit-1", "expire"); !errors.Is(err, ErrLifecycleConflict) {
		t.Fatalf("entitlement without explicit expiry was expired: %v", err)
	}
	future := service.now().Add(time.Hour)
	service, _, actor = entitlementFixture(&future)
	if _, err := service.Expire(context.Background(), actor, "credit-1", "expire"); !errors.Is(err, ErrLifecycleConflict) {
		t.Fatalf("future entitlement expired early: %v", err)
	}
	past := service.now().Add(-time.Hour)
	service, store, actor := entitlementFixture(&past)
	record, err := service.Expire(context.Background(), actor, "credit-1", "explicit expiry reached")
	if err != nil || record.State != EntitlementStateExpired || record.ExpiredAt.IsZero() || len(store.events) != 1 {
		t.Fatalf("due entitlement expiry failed: %+v %v", record, err)
	}
}

func TestEntitlementRevokeIsExplicitAndCannotRedeemAfterward(t *testing.T) {
	service, store, actor := entitlementFixture(nil)
	record, err := service.Revoke(context.Background(), actor, "credit-1", "operator revoked entitlement")
	if err != nil || record.State != EntitlementStateRevoked || record.RevokedAt.IsZero() {
		t.Fatalf("revoke failed: %+v %v", record, err)
	}
	if _, err := service.Redeem(context.Background(), actor, "credit-1", "redeem"); !errors.Is(err, ErrLifecycleConflict) {
		t.Fatalf("revoked entitlement was redeemed: %v", err)
	}
	if len(store.events) != 1 {
		t.Fatalf("unexpected second entitlement transition: %+v", store.events)
	}
}

func TestEntitlementRejectsCashAndCrossTenantRecords(t *testing.T) {
	service, store, actor := entitlementFixture(nil)
	record := store.records["tenant:credit-1"]
	record.ValueClass = Cash
	store.records["tenant:credit-1"] = record
	if _, err := service.Redeem(context.Background(), actor, "credit-1", "redeem"); !errors.Is(err, ErrLifecycleConflict) {
		t.Fatalf("cash record entered entitlement lifecycle: %v", err)
	}
	record.ValueClass = NonCashEntitlement
	record.TenantID = "another-tenant"
	store.records["tenant:credit-1"] = record
	if _, err := service.Redeem(context.Background(), actor, "credit-1", "redeem"); !errors.Is(err, ErrLifecycleConflict) {
		t.Fatalf("cross-tenant entitlement accessed: %v", err)
	}
}
