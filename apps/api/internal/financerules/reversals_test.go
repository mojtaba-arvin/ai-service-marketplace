package financerules

import (
	"context"
	"errors"
	"testing"
	"time"
)

type applicationLookupFixture map[string]ApplicationRecord

func (f applicationLookupFixture) GetApplication(_ context.Context, tenantID, id string) (ApplicationRecord, error) {
	record, ok := f[tenantID+":"+id]
	if !ok {
		return ApplicationRecord{}, ErrInvalidInput
	}
	return record, nil
}

type reversalStoreFixture struct {
	records map[string]ApplicationReversal
	cash    int
	noncash int
}

func (f *reversalStoreFixture) Reverse(_ context.Context, original ApplicationRecord, candidate ApplicationReversal) (ApplicationReversal, bool, error) {
	key := candidate.TenantID + ":" + candidate.IdempotencyKey
	if prior, ok := f.records[key]; ok {
		if prior.Fingerprint != candidate.Fingerprint {
			return ApplicationReversal{}, false, ErrApplicationConflict
		}
		return prior, true, nil
	}
	switch original.EffectKind {
	case EffectCash:
		f.cash++
		candidate.ReversalJournalID = "journal-reversal-1"
	case EffectEntitlement:
		f.noncash++
		candidate.RevokedEntitlementID = original.EntitlementID
	default:
		return ApplicationReversal{}, false, ErrApplicationNotReversible
	}
	candidate.ID = "reversal-1"
	f.records[key] = candidate
	return candidate, false, nil
}

func reversalFixture(effect EffectKind) (ApplicationReversalService, *reversalStoreFixture, ApplicationReversalCommand) {
	original := ApplicationRecord{
		ID: "application-1", TenantID: "tenant", Fingerprint: "original-fingerprint",
		EffectKind: effect, JournalID: "journal-1", EntitlementID: "entitlement-1",
	}
	store := &reversalStoreFixture{records: map[string]ApplicationReversal{}}
	service := ApplicationReversalService{
		Applications: applicationLookupFixture{"tenant:application-1": original},
		Repository: store,
		Grants: applicationGrants{ActionReverseApplication: true},
		Now: func() time.Time { return time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC) },
	}
	command := ApplicationReversalCommand{
		Actor: Actor{TenantID: "tenant", IdentityID: "finance-operator"},
		ApplicationID: original.ID, IdempotencyKey: "reverse-1", Reason: "approved correction",
	}
	return service, store, command
}

func TestCashApplicationReversalCreatesOneCompensatingJournal(t *testing.T) {
	service, store, command := reversalFixture(EffectCash)
	first, replayed, err := service.Reverse(context.Background(), command)
	if err != nil || replayed || first.ReversalJournalID == "" {
		t.Fatalf("cash reversal failed: %+v replay=%v err=%v", first, replayed, err)
	}
	second, replayed, err := service.Reverse(context.Background(), command)
	if err != nil || !replayed || second.ID != first.ID || store.cash != 1 {
		t.Fatalf("cash reversal replay failed: %+v replay=%v effects=%d err=%v", second, replayed, store.cash, err)
	}
}

func TestNonCashApplicationReversalRevokesOriginalEntitlement(t *testing.T) {
	service, store, command := reversalFixture(EffectEntitlement)
	result, replayed, err := service.Reverse(context.Background(), command)
	if err != nil || replayed || result.RevokedEntitlementID != "entitlement-1" ||
		result.ReversalJournalID != "" || store.noncash != 1 {
		t.Fatalf("non-cash reversal failed: %+v replay=%v store=%+v err=%v", result, replayed, store, err)
	}
}

func TestNoopApplicationCannotBeReversed(t *testing.T) {
	service, _, command := reversalFixture(EffectNoop)
	if _, _, err := service.Reverse(context.Background(), command); !errors.Is(err, ErrApplicationNotReversible) {
		t.Fatalf("no-op application was reversed: %v", err)
	}
}

func TestApplicationReversalRequiresExplicitGrant(t *testing.T) {
	service, _, command := reversalFixture(EffectCash)
	service.Grants = applicationGrants{}
	if _, _, err := service.Reverse(context.Background(), command); !errors.Is(err, ErrApplicationDenied) {
		t.Fatalf("unauthorized reversal accepted: %v", err)
	}
}
