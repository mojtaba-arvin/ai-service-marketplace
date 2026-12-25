package growthworker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/growth"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace"
)

type fakeRepository struct {
	mu sync.Mutex
	due []growth.DueSchedule
	claimed bool
	occurrence growth.Occurrence
	failure growth.OccurrenceStatus
	failureCode string
	completed int
	paused bool
	released int
}

func (r *fakeRepository) ListDue(context.Context, time.Time, int) ([]growth.DueSchedule, error) {
	return r.due, nil
}
func (r *fakeRepository) ClaimDue(_ context.Context, _ growth.DueSchedule, _ string, _, _ time.Time) (growth.Occurrence, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claimed { return r.occurrence, false, nil }
	r.claimed = true
	return r.occurrence, true, nil
}
func (r *fakeRepository) MarkFailure(_ context.Context, _, _, _ string, status growth.OccurrenceStatus, errorCode string, _ *time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failure = status
	r.failureCode = errorCode
	return nil
}
func (r *fakeRepository) RequeueConsentBlocked(context.Context, string, string) error { return nil }
func (r *fakeRepository) ReleasePausedLease(context.Context, string, string, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.paused {
		r.released++
	}
	return nil
}
func (r *fakeRepository) CompleteOccurrence(context.Context, string, string, string, string, time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.completed++
	return nil
}

type fakeConsent struct {
	allowed atomic.Bool
	calls atomic.Int32
}
func (c *fakeConsent) Require(context.Context, consent.Scope, string) (consent.Consent, error) {
	c.calls.Add(1)
	if !c.allowed.Load() { return consent.Consent{}, consent.ErrConsentRequired }
	return consent.Consent{ID:"consent"}, nil
}

type fakeFulfillment struct {
	resolve func(context.Context, growth.DueSchedule) (FulfillmentContext, error)
}
func (f fakeFulfillment) Resolve(ctx context.Context, due growth.DueSchedule) (FulfillmentContext, error) {
	return f.resolve(ctx, due)
}

type fakeOrders struct {
	find func(context.Context, marketplace.Actor, string, string, string, time.Time, string, string) (marketplace.Order, bool, error)
	create func(context.Context, marketplace.Actor, string, string, string, string, time.Time, marketplace.RecurringFulfillmentContext) (marketplace.Order, bool, error)
}
func (o fakeOrders) FindExistingScheduledOrderForOccurrence(ctx context.Context, actor marketplace.Actor, subscriptionID, occurrenceID, key string,
	at time.Time, contextOrderID, catalogVersion string) (marketplace.Order, bool, error) {
	if o.find == nil { return marketplace.Order{}, false, nil }
	return o.find(ctx, actor, subscriptionID, occurrenceID, key, at, contextOrderID, catalogVersion)
}
func (o fakeOrders) CreateScheduledOrderForSubscriptionOccurrenceWithContext(ctx context.Context, actor marketplace.Actor, subscriptionID, occurrenceID, workerID, key string,
	at time.Time, fulfillment marketplace.RecurringFulfillmentContext) (marketplace.Order, bool, error) {
	return o.create(ctx, actor, subscriptionID, occurrenceID, workerID, key, at, fulfillment)
}

func testWorker() (*Worker, *fakeRepository, *fakeConsent) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	due := growth.DueSchedule{
		TenantID:"tenant-1", SubscriptionID:"subscription-1", CustomerIdentityID:"customer-1", PolicyID:"policy-1",
		Cursor:growth.ScheduleCursor{Policy:growth.RecurrencePolicy{
			Consent:growth.ConsentScope{MarketID:"DE",Locale:"de",Purpose:growth.ConsentPurposeRecurringServiceFulfillment},
			FulfillmentContextOrderID:"context-order-1", GeographyCatalogVersion:"catalog-v1",
		}},
		NextScheduledAt:now.Add(-time.Hour),
	}
	repo := &fakeRepository{
		due:[]growth.DueSchedule{due},
		occurrence:growth.Occurrence{ID:"occurrence-1",TenantID:"tenant-1",SubscriptionID:"subscription-1",
			IdempotencyKey:"occurrence-key-1",ScheduledAt:now.Add(-time.Hour),Status:growth.OccurrenceProcessing,AttemptCount:1},
	}
	consents := &fakeConsent{}
	consents.allowed.Store(true)
	worker := &Worker{
		Repository:repo, Consent:consents,
		Fulfillment:fakeFulfillment{resolve:func(context.Context,growth.DueSchedule)(FulfillmentContext,error){
			return FulfillmentContext{
				ContextOrderID:"context-order-1", GeographyCatalogVersion:"catalog-v1",
				CountryCode:"DE", RegionCode:"BE", CityCode:"Berlin", AreaCode:"Mitte",
				SavedAddressID:"address-1", AddressSnapshotJSON:[]byte(`{"id":"address-1"}`),
				AddressSnapshotAt:time.Date(2026,12,15,12,0,0,0,time.UTC),
			},nil
		}},
		Orders:fakeOrders{create:func(context.Context,marketplace.Actor,string,string,string,string,time.Time,marketplace.RecurringFulfillmentContext)(marketplace.Order,bool,error){
			return marketplace.Order{ID:"order-1"},true,nil
		}},
		Config:Config{Enabled:true,WorkerID:"worker-1",BatchSize:10,Lease:time.Minute,
			Retry:GrowthOrderCreateRetryPolicyV1(),Now:func()time.Time{return now}},
	}
	return worker,repo,consents
}

func TestRunOnceRequiresConsentImmediatelyBeforeOrderAndCompletes(t *testing.T) {
	worker, repo, consents := testWorker()
	created, err := worker.RunOnce(context.Background())
	if err != nil || created != 1 { t.Fatalf("RunOnce = %d, %v",created,err) }
	if got:=consents.calls.Load(); got!=2 { t.Fatalf("consent checks = %d, want initial and immediately-before-order checks",got) }
	if repo.completed!=1 { t.Fatalf("completed = %d, want 1",repo.completed) }
}

func TestConcurrentWorkersClaimOccurrenceOnlyOnce(t *testing.T) {
	worker, repo, _ := testWorker()
	entered := make(chan struct{})
	release := make(chan struct{})
	var orderCalls atomic.Int32
	worker.Orders = fakeOrders{create:func(context.Context,marketplace.Actor,string,string,string,string,time.Time,marketplace.RecurringFulfillmentContext)(marketplace.Order,bool,error){
		orderCalls.Add(1)
		close(entered)
		<-release
		return marketplace.Order{ID:"order-1"},true,nil
	}}
	first := make(chan error,1)
	go func(){ _,err:=worker.RunOnce(context.Background()); first<-err }()
	<-entered
	secondCreated, secondErr := worker.RunOnce(context.Background())
	if secondErr!=nil || secondCreated!=0 { t.Fatalf("second worker result = %d, %v",secondCreated,secondErr) }
	close(release)
	if err:=<-first; err!=nil { t.Fatal(err) }
	if got:=orderCalls.Load(); got!=1 { t.Fatalf("order calls = %d, want exactly one",got) }
	if repo.completed!=1 { t.Fatalf("completed = %d, want 1",repo.completed) }
}

func TestConsentRevokedDuringFulfillmentResolutionBlocksOrder(t *testing.T) {
	worker, repo, consents := testWorker()
	worker.Fulfillment = fakeFulfillment{resolve:func(context.Context,growth.DueSchedule)(FulfillmentContext,error){
		consents.allowed.Store(false)
		return FulfillmentContext{
				ContextOrderID:"context-order-1", GeographyCatalogVersion:"catalog-v1",
				CountryCode:"DE", RegionCode:"BE", CityCode:"Berlin", AreaCode:"Mitte",
				SavedAddressID:"address-1", AddressSnapshotJSON:[]byte(`{"id":"address-1"}`),
				AddressSnapshotAt:time.Date(2026,12,15,12,0,0,0,time.UTC),
			},nil
	}}
	var orderCalls atomic.Int32
	worker.Orders = fakeOrders{create:func(context.Context,marketplace.Actor,string,string,string,string,time.Time,marketplace.RecurringFulfillmentContext)(marketplace.Order,bool,error){
		orderCalls.Add(1); return marketplace.Order{ID:"unexpected"},true,nil
	}}
	created,err:=worker.RunOnce(context.Background())
	if err!=nil || created!=0 { t.Fatalf("RunOnce = %d, %v",created,err) }
	if orderCalls.Load()!=0 { t.Fatal("order was created after consent was revoked") }
	if repo.failure!=growth.OccurrenceConsentBlocked { t.Fatalf("failure status = %q, want consent_blocked",repo.failure) }
	if consents.calls.Load()!=2 { t.Fatalf("consent checks = %d, want 2",consents.calls.Load()) }
}

func TestMissingFulfillmentContextFailsClosed(t *testing.T) {
	worker, repo, _ := testWorker()
	worker.Fulfillment=nil
	var orderCalls atomic.Int32
	worker.Orders=fakeOrders{create:func(context.Context,marketplace.Actor,string,string,string,string,time.Time,marketplace.RecurringFulfillmentContext)(marketplace.Order,bool,error){
		orderCalls.Add(1); return marketplace.Order{ID:"unexpected"},true,nil
	}}
	created,err:=worker.RunOnce(context.Background())
	if err!=nil || created!=0 { t.Fatalf("RunOnce = %d, %v",created,err) }
	if orderCalls.Load()!=0 { t.Fatal("order was created without a fulfillment resolver") }
	if repo.failure!=growth.OccurrenceTerminalFailed { t.Fatalf("failure status = %q, want terminal_failed",repo.failure) }
}

func TestPauseWinningOrderTransactionRaceDoesNotCreateOrder(t *testing.T) {
	worker, repo, _ := testWorker()
	repo.paused = true
	var completedOrders atomic.Int32
	worker.Orders=fakeOrders{create:func(context.Context,marketplace.Actor,string,string,string,string,time.Time,marketplace.RecurringFulfillmentContext)(marketplace.Order,bool,error){
		return marketplace.Order{},false,marketplace.ErrServiceSubscriptionStateConflict
	}}
	created,err:=worker.RunOnce(context.Background())
	if err!=nil || created!=0 { t.Fatalf("RunOnce = %d, %v",created,err) }
	if completedOrders.Load()!=0 || repo.completed!=0 { t.Fatal("occurrence completed after pause/cancel won the subscription lock") }
	if repo.failure!="" { t.Fatalf("worker must not classify a pause race as a retry failure, got %q",repo.failure) }
	if repo.released != 1 { t.Fatalf("released paused leases = %d, want 1", repo.released) }
}

func TestInvalidFulfillmentFieldsFailClosed(t *testing.T) {
	worker,repo,_:=testWorker()
	worker.Fulfillment=fakeFulfillment{resolve:func(context.Context,growth.DueSchedule)(FulfillmentContext,error){
		return FulfillmentContext{CountryCode:"DE",RegionCode:"BE",CityCode:"Berlin",AreaCode:"Mitte",SavedAddressID:"address-1"},nil
	}}
	created,err:=worker.RunOnce(context.Background())
	if err!=nil || created!=0 { t.Fatalf("RunOnce = %d, %v",created,err) }
	if repo.failure!=growth.OccurrenceTerminalFailed { t.Fatalf("failure status = %q, want terminal_failed",repo.failure) }
}

func TestDisabledWorkerCannotProcess(t *testing.T) {
	worker,_,_:=testWorker()
	worker.Config.Enabled=false
	created,err:=worker.RunOnce(context.Background())
	if created!=0 || !errors.Is(err,ErrWorkerDisabled) { t.Fatalf("disabled RunOnce = %d, %v",created,err) }
}


func TestGrowthOrderCreateRetryPolicyV1Schedule(t *testing.T) {
	policy := GrowthOrderCreateRetryPolicyV1()
	if err := policy.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for attempt, delay := range want {
		next, retry := policy.Next(attempt+1, now)
		if !retry || next == nil || !next.Equal(now.Add(delay)) {
			t.Fatalf("attempt %d retry = (%v, %v), want %v", attempt+1, next, retry, delay)
		}
	}
	if next, retry := policy.Next(5, now); retry || next != nil {
		t.Fatalf("fifth attempt retry = (%v, %v), want no retry", next, retry)
	}
}

func TestRetryPolicyRejectsUnversionedOrChangedSchedule(t *testing.T) {
	policy := GrowthOrderCreateRetryPolicyV1()
	policy.Reference = ""
	if err := policy.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("unversioned policy Validate() = %v, want ErrInvalidConfig", err)
	}
	policy = GrowthOrderCreateRetryPolicyV1()
	policy.MaxAttempts = 6
	if err := policy.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("changed schedule Validate() = %v, want ErrInvalidConfig", err)
	}
}


func TestCancelledSubscriptionTerminalizesWithoutPauseRelease(t *testing.T) {
	worker, repo, _ := testWorker()
	repo.paused = false
	worker.Orders = fakeOrders{create:func(context.Context,marketplace.Actor,string,string,string,string,time.Time,marketplace.RecurringFulfillmentContext)(marketplace.Order,bool,error){
		return marketplace.Order{},false,marketplace.ErrServiceSubscriptionCancelled
	}}
	created, err := worker.RunOnce(context.Background())
	if err != nil || created != 0 {
		t.Fatalf("RunOnce = %d, %v", created, err)
	}
	if repo.released != 0 {
		t.Fatalf("released leases for cancelled subscription = %d, want 0", repo.released)
	}
	if repo.failure != growth.OccurrenceTerminalFailed || repo.failureCode != "subscription_cancelled" {
		t.Fatalf("cancelled occurrence failure = (%q, %q), want terminal_failed/subscription_cancelled", repo.failure, repo.failureCode)
	}
}


func TestExistingOrderReplayDoesNotRequireCurrentConsentOrFulfillment(t *testing.T) {
	worker, repo, consents := testWorker()
	worker.Fulfillment = nil
	consents.allowed.Store(false)
	worker.Orders = fakeOrders{
		find: func(context.Context, marketplace.Actor, string, string, string, time.Time, string, string) (marketplace.Order, bool, error) {
			return marketplace.Order{ID:"already-created-order"}, true, nil
		},
		create: func(context.Context, marketplace.Actor, string, string, string, string, time.Time, marketplace.RecurringFulfillmentContext) (marketplace.Order, bool, error) {
			t.Fatal("order creation must not run for an existing occurrence order")
			return marketplace.Order{}, false, nil
		},
	}
	created, err := worker.RunOnce(context.Background())
	if err != nil || created != 1 {
		t.Fatalf("RunOnce = %d, %v", created, err)
	}
	if consents.calls.Load() != 0 {
		t.Fatalf("consent checks for idempotent replay = %d, want 0", consents.calls.Load())
	}
	if repo.completed != 1 {
		t.Fatalf("completed = %d, want 1", repo.completed)
	}
}
