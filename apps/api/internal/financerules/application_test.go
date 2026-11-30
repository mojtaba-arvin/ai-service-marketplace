package financerules

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

type applicationRuleRepository struct{ record Record }

func (r applicationRuleRepository) CreateDraft(context.Context, Record) (Record, error) {
	return Record{}, ErrApplicationUnavailable
}
func (r applicationRuleRepository) Get(_ context.Context, tenantID, ruleID string, version int) (Record, error) {
	if r.record.TenantID != tenantID || r.record.Rule.ID != ruleID || r.record.Rule.Version != version {
		return Record{}, ErrInvalidRule
	}
	return r.record, nil
}
func (r applicationRuleRepository) Transition(context.Context, Transition) (Record, error) {
	return Record{}, ErrApplicationUnavailable
}
func (r applicationRuleRepository) ListDue(context.Context, time.Time, int) ([]Record, error) {
	return nil, nil
}
func (r applicationRuleRepository) ListVersions(context.Context, string, string) ([]Record, error) {
	return nil, nil
}

type applicationSources map[string]SourceAttribution

func (s applicationSources) Resolve(_ context.Context, tenantID, sourceID string) (SourceAttribution, error) {
	source, ok := s[tenantID+":"+sourceID]
	if !ok {
		return SourceAttribution{}, ErrInvalidInput
	}
	return source, nil
}

type applicationGrants map[Action]bool

func (g applicationGrants) HasGrant(_ context.Context, _, _ string, action Action) (bool, error) {
	return g[action], nil
}

type applicationMarket struct {
	enabled bool
	err     error
}

func (m applicationMarket) Enabled(context.Context, string, string) (bool, error) {
	return m.enabled, m.err
}

type applicationStore struct {
	mu          sync.Mutex
	records     map[string]ApplicationRecord
	effects     int
	journalID   string
	entitlementID string
}

func newApplicationStore() *applicationStore {
	return &applicationStore{records: make(map[string]ApplicationRecord), journalID: "journal-1", entitlementID: "entitlement-1"}
}

func (s *applicationStore) Apply(_ context.Context, candidate ApplicationRecord, effect ApplicationEffect) (ApplicationRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := candidate.TenantID + ":" + candidate.IdempotencyKey
	if existing, ok := s.records[key]; ok {
		if existing.Fingerprint != candidate.Fingerprint {
			return ApplicationRecord{}, false, ErrApplicationConflict
		}
		return existing, true, nil
	}
	switch effect.Kind {
	case EffectCash:
		if effect.Cash == nil || effect.Cash.AmountMinor <= 0 || effect.Cash.IdempotencyKey == "" {
			return ApplicationRecord{}, false, ErrApplicationUnavailable
		}
		candidate.JournalID = s.journalID
		s.effects++
	case EffectEntitlement:
		if effect.Entitlement == nil || effect.Entitlement.ValueMinor <= 0 ||
			effect.Entitlement.State != EntitlementIssued || effect.Entitlement.IdempotencyKey == "" {
			return ApplicationRecord{}, false, ErrApplicationUnavailable
		}
		candidate.EntitlementID = s.entitlementID
		s.effects++
	case EffectNoop:
		if effect.Cash != nil || effect.Entitlement != nil {
			return ApplicationRecord{}, false, ErrApplicationConflict
		}
	default:
		return ApplicationRecord{}, false, ErrApplicationConflict
	}
	candidate.ID = fmt.Sprintf("application-%d", len(s.records)+1)
	s.records[key] = candidate
	return candidate, false, nil
}

func applicationFixture(valueClass ValueClass, amount int64) (ApplicationService, *applicationStore, ApplicationCommand) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	approvedAt := now.Add(-2 * time.Hour)
	rule := Rule{
		ID: "commission-om", Version: 1, MarketID: "OM", Currency: "OMR",
		Kind: Commission, ValueClass: valueClass, Status: StatusActive,
		Basis: FixedMinor, Rate: amount, Rounding: HalfUp,
		EffectiveFrom: now.Add(-time.Hour), Priority: 10,
		Provenance: "adopter-approved-rule", ApprovalID: "approval-1", ApprovedAt: &approvedAt,
	}
	input := Input{MarketID: "OM", Currency: "OMR", At: now, BasisMinor: 10000, SourceID: "order-1"}
	sources := applicationSources{
		"tenant:order-1": {
			TenantID: "tenant", AttributionID: "order-payment-journal-1",
			Verified: true, Input: input,
		},
	}
	store := newApplicationStore()
	service := ApplicationService{
		Rules: applicationRuleRepository{record: Record{TenantID: "tenant", Rule: rule}},
		Applications: store, Sources: sources,
		Grants: applicationGrants{ActionApply: true},
		Markets: applicationMarket{enabled: true},
		Now: func() time.Time { return now },
	}
	command := ApplicationCommand{
		Actor: Actor{TenantID: "tenant", IdentityID: "operator-1"},
		RuleID: rule.ID, RuleVersion: rule.Version,
		SourceID: input.SourceID, IdempotencyKey: "finance-apply-1", Reason: "approved order adjustment",
	}
	return service, store, command
}

func TestApplyCashRuleIsIdempotentAndReturnsJournal(t *testing.T) {
	service, store, command := applicationFixture(Cash, 125)
	first, replayed, err := service.Apply(context.Background(), command)
	if err != nil || replayed || first.EffectKind != EffectCash || first.JournalID == "" {
		t.Fatalf("first cash application: record=%+v replay=%v err=%v", first, replayed, err)
	}
	second, replayed, err := service.Apply(context.Background(), command)
	if err != nil || !replayed || second.ID != first.ID || second.JournalID != first.JournalID {
		t.Fatalf("cash replay: record=%+v replay=%v err=%v", second, replayed, err)
	}
	if store.effects != 1 {
		t.Fatalf("cash journal effect repeated %d times", store.effects)
	}
}

func TestApplyChangedPayloadConflictsWithoutSecondEffect(t *testing.T) {
	service, store, command := applicationFixture(Cash, 125)
	if _, _, err := service.Apply(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	command.Reason = "different authorization reason"
	if _, _, err := service.Apply(context.Background(), command); !errors.Is(err, ErrApplicationConflict) {
		t.Fatalf("changed same-key payload did not conflict: %v", err)
	}
	if store.effects != 1 {
		t.Fatalf("changed payload created another effect: %d", store.effects)
	}
}

func TestApplyNonCashRuleIssuesEntitlementNotJournal(t *testing.T) {
	service, store, command := applicationFixture(NonCashEntitlement, 500)
	record, replayed, err := service.Apply(context.Background(), command)
	if err != nil || replayed || record.EffectKind != EffectEntitlement || record.EntitlementID == "" || record.JournalID != "" {
		t.Fatalf("non-cash application: record=%+v replay=%v err=%v", record, replayed, err)
	}
	if store.effects != 1 {
		t.Fatalf("expected one entitlement effect, got %d", store.effects)
	}
}

func TestZeroValueApplicationRecordsNoFinancialEffect(t *testing.T) {
	service, store, command := applicationFixture(Cash, 0)
	record, replayed, err := service.Apply(context.Background(), command)
	if err != nil || replayed || record.EffectKind != EffectNoop || record.JournalID != "" || record.EntitlementID != "" {
		t.Fatalf("zero-value application: record=%+v replay=%v err=%v", record, replayed, err)
	}
	if store.effects != 0 {
		t.Fatalf("zero-value result created an effect: %d", store.effects)
	}
}

func TestApplyRequiresTrustedSourceAndTenantMatch(t *testing.T) {
	service, _, command := applicationFixture(Cash, 100)
	sources := service.Sources.(applicationSources)
	source := sources["tenant:order-1"]
	source.Verified = false
	sources["tenant:order-1"] = source
	service.Sources = sources
	if _, _, err := service.Apply(context.Background(), command); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unverified source accepted: %v", err)
	}
	source.Verified = true
	source.TenantID = "another-tenant"
	sources["tenant:order-1"] = source
	service.Sources = sources
	if _, _, err := service.Apply(context.Background(), command); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("cross-tenant source accepted: %v", err)
	}
}

func TestApplyFailsClosedForAuthorizationAndMarketGate(t *testing.T) {
	service, _, command := applicationFixture(Cash, 100)
	service.Grants = applicationGrants{}
	if _, _, err := service.Apply(context.Background(), command); !errors.Is(err, ErrApplicationDenied) {
		t.Fatalf("missing apply grant accepted: %v", err)
	}
	service.Grants = applicationGrants{ActionApply: true}
	service.Markets = applicationMarket{enabled: false}
	if _, _, err := service.Apply(context.Background(), command); !errors.Is(err, ErrApplicationUnavailable) {
		t.Fatalf("disabled market accepted: %v", err)
	}
	service.Markets = applicationMarket{err: errors.New("market resolver unavailable")}
	if _, _, err := service.Apply(context.Background(), command); !errors.Is(err, ErrApplicationUnavailable) {
		t.Fatalf("market lookup failure did not fail closed: %v", err)
	}
}

func TestConcurrentSameKeyApplicationsCreateOneEffect(t *testing.T) {
	service, store, command := applicationFixture(Cash, 125)
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	ids := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			record, _, err := service.Apply(context.Background(), command)
			if err != nil {
				errs <- err
				return
			}
			ids <- record.ID
		}()
	}
	wg.Wait()
	close(errs)
	close(ids)
	for err := range errs {
		t.Errorf("concurrent apply failed: %v", err)
	}
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("same idempotency key produced different application IDs: %s vs %s", first, id)
		}
	}
	if store.effects != 1 {
		t.Fatalf("concurrent requests created %d effects, want exactly one", store.effects)
	}
}
