package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeReferralAttributor struct {
	calls int
	err error
}

func (f *fakeReferralAttributor) CreateReferralToken(context.Context, Actor, time.Time) (string, string, time.Time, error) {
	return "referral-id", "referral-test-token", time.Now().UTC().Add(time.Hour), nil
}
func (f *fakeReferralAttributor) ValidateReferralToken(context.Context, Actor, string) error { return nil }
func (f *fakeReferralAttributor) DisableReferralToken(context.Context, Actor, string) error { return nil }
func (f *fakeReferralAttributor) AttributeFirstOrder(_ context.Context, _ pgx.Tx, _ Actor, _ Order, _ string) error {
	f.calls++
	return f.err
}

func TestCustomerScheduledOrderAggregatePostgres(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	defer pool.Close()
	for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","004_catalog.sql","005_pricing.sql","007_market_config.sql","008_catalog_localization.sql","015_order_schedule.sql","022_identity_memberships.sql","023_order_tenant_scope.sql","026_market_config_audit.sql","027_service_form_versions.sql","028_order_service_form_answers.sql","052_identity_membership_lifecycle.sql","064_identity_address_book.sql","076_provider_lifecycle_traffic_class.sql","081_growth_referral_attribution.sql","096_order_lifecycle_state_machine.sql",} {
		migration,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx, pool, migration); err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	store:=&Store{DB:pool}
	identityID,err:=newID()
	if err!=nil { t.Fatal(err) }
	phone:=fmt.Sprintf("+1994%011d",time.Now().UnixNano()%100_000_000_000)
	if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,identityID,phone); err!=nil { t.Fatal(err) }
	customer:=Actor{SubjectID:identityID,TenantID:"market-om",Role:RoleCustomer}
	category,err:=store.CreateCategory(ctx,nil,fmt.Sprintf("cleaning-%d",time.Now().UnixNano()),"Cleaning")
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES('OM','en','OMR','Asia/Muscat','mvp-1',true) ON CONFLICT(code) DO UPDATE SET enabled=true`);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','en',true) ON CONFLICT(market_code,locale) DO NOTHING`);err!=nil { t.Fatal(err) }
	addressID:="scheduled-address-"+fmt.Sprint(time.Now().UnixNano())
	if _,err=pool.Exec(ctx,`INSERT INTO customer_addresses(id,identity_id,tenant_id,market_code,locale,label,address_line1,locality,country_code,formatted_address,is_default)
	 VALUES($1,$2,$3,'OM','en','Home','1 Example Street','Muscat','OM','1 Example Street, Muscat, OM',true)`,addressID,identityID,customer.TenantID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES('OM',$1,true)`,category.ID);err!=nil { t.Fatal(err) }
	menu,err:=store.CreatePriceMenu(ctx,category.ID,"scheduled-cleaning")
	if err!=nil { t.Fatal(err) }
	firstPriceVersion,err:=store.CreatePriceVersion(ctx,menu.ID,4500,"OMR")
	if err!=nil { t.Fatal(err) }
	scheduled:=time.Now().UTC().Add(2*time.Hour).Truncate(time.Microsecond)
	key:="scheduled-order-"+fmt.Sprint(time.Now().UnixNano())
	referralAttributor := &fakeReferralAttributor{}
	order,created,err:=store.CreateScheduledOrderWithReferral(ctx,customer,key,menu.ID,scheduled,"om","Muscat","Muscat","Al-Khuwair",addressID,nil,"referral-test-token",referralAttributor)
	if err!=nil || !created { t.Fatalf("create scheduled order: %#v created=%v err=%v",order,created,err) }
	if referralAttributor.calls != 1 { t.Fatalf("first-order attribution calls = %d, want 1", referralAttributor.calls) }
	var initialAuditCount int
	var initialFrom *string
	var initialState,initialActor,initialRole,initialReason string
	var initialAt time.Time
	if err=pool.QueryRow(ctx,`
		SELECT count(*),min(from_state),min(to_state),min(actor_identity_id),min(actor_role),min(reason_code),min(created_at)
		FROM order_lifecycle_audit WHERE order_id=$1 AND tenant_id=$2
	`,order.ID,customer.TenantID).Scan(&initialAuditCount,&initialFrom,&initialState,&initialActor,&initialRole,&initialReason,&initialAt);err!=nil {
		t.Fatalf("read initial order lifecycle audit: %v",err)
	}
	if initialAuditCount!=1 || initialFrom!=nil || initialState!=string(OrderLifecycleRequested) ||
		initialActor!=identityID || initialRole!=string(RoleCustomer) || initialReason!="order_created" || initialAt.IsZero() {
		t.Fatalf("initial order must have exactly one tenant/actor-scoped audit: count=%d from=%v to=%s actor=%s role=%s reason=%s at=%s",
			initialAuditCount,initialFrom,initialState,initialActor,initialRole,initialReason,initialAt)
	}
	var simulatedJournalCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM ledger_journals WHERE id=$1`,order.ID).Scan(&simulatedJournalCount);err!=nil { t.Fatal(err) }
	if simulatedJournalCount!=0 { t.Fatalf("booking creation must not create a simulated payment journal, got %d",simulatedJournalCount) }
	if order.CustomerID!=identityID || order.AmountMinor!=4500 || order.Currency!="OMR" ||
		order.ScheduledAt==nil || !order.ScheduledAt.Equal(scheduled) ||
		order.CountryCode==nil || *order.CountryCode!="OM" ||
		order.RegionCode==nil || *order.RegionCode!="Muscat" ||
		order.CityCode==nil || *order.CityCode!="Muscat" ||
		order.AreaCode==nil || *order.AreaCode!="Al-Khuwair" ||
		order.PriceVersionID==nil {
		t.Fatalf("scheduled order snapshot incomplete: %#v",order)
	}
	if _,err=pool.Exec(ctx,`UPDATE customer_addresses SET address_line1='2 Example Street',formatted_address='2 Example Street, Muscat, OM',updated_at=now() WHERE id=$1`,addressID);err!=nil { t.Fatal(err) }
	replay,created,err:=store.CreateScheduledOrderWithReferral(ctx,customer,key,menu.ID,scheduled,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil,"referral-test-token",referralAttributor)
	if err!=nil || created || replay.ID!=order.ID { t.Fatalf("exact replay must return original order: %#v created=%v err=%v",replay,created,err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM order_lifecycle_audit WHERE order_id=$1`,order.ID).Scan(&initialAuditCount);err!=nil || initialAuditCount!=1 {
		t.Fatalf("idempotent order replay must not duplicate lifecycle audit: count=%d err=%v",initialAuditCount,err)
	}
	if referralAttributor.calls != 1 { t.Fatalf("idempotent replay repeated attribution: calls=%d", referralAttributor.calls) }
	if _,_,err=store.CreateScheduledOrderWithReferral(ctx,customer,key,menu.ID,scheduled,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil,"different-referral-token",referralAttributor); !errors.Is(err,ErrOrderIdempotencyConflict) { t.Fatalf("changed referral token under same key must conflict: %v",err) }
	var snapshot []byte
	if err=pool.QueryRow(ctx,`SELECT order_address_snapshot FROM orders WHERE id=$1`,order.ID).Scan(&snapshot);err!=nil { t.Fatal(err) }
	if !strings.Contains(string(snapshot),"1 Example Street") || strings.Contains(string(snapshot),"2 Example Street") {
		t.Fatalf("order address snapshot changed after saved-address update: %s",snapshot)
	}

	// A recurring subscription pins the exact immutable price version that
	// the customer approved. Publishing a newer menu version must not silently
	// reprice a generated occurrence.
	secondPriceVersion,err:=store.CreatePriceVersion(ctx,menu.ID,5200,"OMR")
	if err!=nil { t.Fatal(err) }
	subscriptionKey:="subscription-occurrence-"+fmt.Sprint(time.Now().UnixNano())
	subscriptionSchedule:=scheduled.Add(4*time.Hour)
	subscriptionOrder,subscriptionCreated,err:=store.CreateScheduledOrderFromSubscription(ctx,customer,subscriptionKey,menu.ID,firstPriceVersion.ID,
		subscriptionSchedule,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil)
	if err!=nil || !subscriptionCreated { t.Fatalf("create subscription-bound order: %#v created=%v err=%v",subscriptionOrder,subscriptionCreated,err) }
	if subscriptionOrder.PriceVersionID==nil || *subscriptionOrder.PriceVersionID!=firstPriceVersion.ID ||
		subscriptionOrder.AmountMinor!=4500 || subscriptionOrder.Currency!="OMR" {
		t.Fatalf("subscription occurrence must preserve pinned price snapshot: %#v",subscriptionOrder)
	}
	if secondPriceVersion.ID==firstPriceVersion.ID { t.Fatal("new active price version must have a distinct identity") }
	var subscriptionEvents,subscriptionJournals int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,subscriptionOrder.ID).Scan(&subscriptionEvents);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM ledger_journals WHERE idempotency_key=$1`,subscriptionKey).Scan(&subscriptionJournals);err!=nil { t.Fatal(err) }
	if subscriptionEvents!=1 || subscriptionJournals!=0 { t.Fatalf("subscription occurrence must append one order event and no financial journal: events=%d journals=%d",subscriptionEvents,subscriptionJournals) }
	var eventPayload []byte
	if err=pool.QueryRow(ctx,`SELECT payload FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,subscriptionOrder.ID).Scan(&eventPayload);err!=nil { t.Fatal(err) }
	var envelope struct {
		ID string `json:"id"`
		Type string `json:"type"`
		Version int `json:"version"`
		TenantID string `json:"tenant_id"`
		Aggregate struct { Type string `json:"type"`; ID string `json:"id"` } `json:"aggregate"`
		Metadata map[string]string `json:"metadata"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err=json.Unmarshal(eventPayload,&envelope);err!=nil { t.Fatalf("scheduled-order outbox row must be a canonical event envelope: %v payload=%s",err,eventPayload) }
	var expectedTrafficClass string
	if err=pool.QueryRow(ctx,`SELECT COALESCE(traffic_class,'') FROM markets WHERE code='OM'`).Scan(&expectedTrafficClass);err!=nil { t.Fatal(err) }
	if envelope.ID=="" || envelope.Type!="order.created" || envelope.Version!=1 || envelope.TenantID!=customer.TenantID ||
		envelope.Aggregate.Type!="order" || envelope.Aggregate.ID!=subscriptionOrder.ID ||
		envelope.Metadata["market_code"]!="OM" || envelope.Metadata["traffic_class"]!=expectedTrafficClass {
		t.Fatalf("scheduled-order canonical envelope identity/metadata mismatch: %#v expected traffic=%q",envelope,expectedTrafficClass)
	}
	for _,key:=range []string{"order_id","status","price_version_id","scheduled_at","regional_dimensions_status"} {
		if _,ok:=envelope.Data[key];!ok { t.Fatalf("canonical scheduled-order data is missing %q: %#v",key,envelope.Data) }
	}
	var regionalStatus string
	if err=json.Unmarshal(envelope.Data["regional_dimensions_status"],&regionalStatus);err!=nil || regionalStatus!="catalog_unavailable" {
		t.Fatalf("missing market catalog must be explicit and fail closed: status=%q err=%v",regionalStatus,err)
	}
	for _,key:=range []string{"region_code","city_code","area_code"} {
		if _,ok:=envelope.Data[key];ok { t.Fatalf("unvalidated location text %q must not be emitted as a geography code",key) }
	}
	for _,key:=range []string{"country_code","saved_address_id","address_line1","formatted_address","latitude","longitude","customer_id","customer_phone","form_answers"} {
		if _,ok:=envelope.Data[key];ok { t.Fatalf("private/operational field %q must not leak into canonical event data",key) }
	}
	// A classified market must be copied from persisted market configuration,
	// never guessed from the caller or deployment environment.
	trafficMarket := ""
	for attempt:=0;attempt<256;attempt++ {
		trafficSuffix,trafficErr:=newID()
		if trafficErr!=nil { t.Fatal(trafficErr) }
		candidate:=strings.NewReplacer("0","A","1","B","2","C","3","D","4","E","5","F","6","G","7","H","8","I","9","J","a","K","b","L","c","M","d","N","e","O","f","P").Replace(strings.ToLower(trafficSuffix[:2]))
		tag,insertErr:=pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled,traffic_class)
			VALUES($1,'en','OMR','Asia/Muscat','scheduled-traffic-test-v1',true,'test') ON CONFLICT(code) DO NOTHING`,candidate)
		if insertErr!=nil { t.Fatal(insertErr) }
		if tag.RowsAffected()==1 { trafficMarket=candidate; break }
	}
	if trafficMarket=="" { t.Fatal("could not allocate a unique market code for traffic-class event verification") }
	if _,err=pool.Exec(ctx,`INSERT INTO market_locales(market_code,locale,is_default) VALUES($1,'en',true)`,trafficMarket);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES($1,$2,true)`,trafficMarket,category.ID);err!=nil { t.Fatal(err) }
	trafficOrder,trafficCreated,trafficErr:=store.CreateScheduledOrder(ctx,customer,
		"regional-demand-traffic-class-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,scheduled.Add(6*time.Hour),
		trafficMarket,"Muscat","Muscat","Al-Khuwair")
	if trafficErr!=nil || !trafficCreated { t.Fatalf("create classified-market order: %#v created=%v err=%v",trafficOrder,trafficCreated,trafficErr) }
	var trafficPayload []byte
	if err=pool.QueryRow(ctx,`SELECT payload FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,trafficOrder.ID).Scan(&trafficPayload);err!=nil { t.Fatal(err) }
	var trafficEnvelope struct {
		Metadata map[string]string `json:"metadata"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err=json.Unmarshal(trafficPayload,&trafficEnvelope);err!=nil { t.Fatal(err) }
	if trafficEnvelope.Metadata["market_code"]!=trafficMarket || trafficEnvelope.Metadata["traffic_class"]!="test" {
		t.Fatalf("event traffic classification must match persisted market config: %#v",trafficEnvelope.Metadata)
	}
	var trafficRegionalStatus string
	if err=json.Unmarshal(trafficEnvelope.Data["regional_dimensions_status"],&trafficRegionalStatus);err!=nil || trafficRegionalStatus!="catalog_unavailable" {
		t.Fatalf("classified market without geography catalog must not publish free-text dimensions: status=%q err=%v",trafficRegionalStatus,err)
	}
	for _,key:=range []string{"region_code","city_code","area_code"} {
		if _,ok:=trafficEnvelope.Data[key];ok { t.Fatalf("unvalidated traffic-market location %q leaked into event",key) }
	}

	subscriptionReplay,subscriptionWasCreated,err:=store.CreateScheduledOrderFromSubscription(ctx,customer,subscriptionKey,menu.ID,firstPriceVersion.ID,
		subscriptionSchedule,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil)
	if err!=nil || subscriptionWasCreated || subscriptionReplay.ID!=subscriptionOrder.ID { t.Fatalf("subscription occurrence replay failed: %#v created=%v err=%v",subscriptionReplay,subscriptionWasCreated,err) }
	if _,_,err=store.CreateScheduledOrderFromSubscription(ctx,customer,subscriptionKey,menu.ID,secondPriceVersion.ID,
		subscriptionSchedule,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil); !errors.Is(err,ErrOrderIdempotencyConflict) {
		t.Fatalf("same occurrence key with a different pinned price version must conflict: %v",err)
	}
	if _,_,err=store.CreateScheduledOrderFromSubscription(ctx,customer,"missing-pinned-version",menu.ID,"missing-price-version",
		subscriptionSchedule,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil); !errors.Is(err,ErrPriceUnavailable) {
		t.Fatalf("unknown pinned price version must fail closed: %v",err)
	}
	var missingPinnedOrders int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM orders WHERE tenant_id=$1 AND customer_id=$2 AND idempotency_key=$3`,customer.TenantID,customer.SubjectID,"missing-pinned-version").Scan(&missingPinnedOrders);err!=nil { t.Fatal(err) }
	if missingPinnedOrders!=0 { t.Fatalf("unknown pinned price version must not create an order: %d",missingPinnedOrders) }
	activePriceKey:="active-price-after-subscription-"+fmt.Sprint(time.Now().UnixNano())
	activePriceOrder,activePriceCreated,err:=store.CreateScheduledOrder(ctx,customer,activePriceKey,menu.ID,subscriptionSchedule.Add(time.Hour),"OM","Muscat","Muscat","Al-Khuwair")
	if err!=nil || !activePriceCreated || activePriceOrder.PriceVersionID==nil || *activePriceOrder.PriceVersionID!=secondPriceVersion.ID || activePriceOrder.AmountMinor!=5200 {
		t.Fatalf("existing scheduled-order callers must continue using the active price version: %#v created=%v err=%v",activePriceOrder,activePriceCreated,err)
	}
	// Concurrent exact retries must converge on one durable order and return
	// the same original result to both callers.
	sameKey := "scheduled-order-same-payload-race-" + fmt.Sprint(time.Now().UnixNano())
	type samePayloadResult struct { order Order; created bool; err error }
	sameStart := make(chan struct{})
	sameResults := make(chan samePayloadResult, 2)
	var sameWG sync.WaitGroup
	for i:=0;i<2;i++ {
		sameWG.Add(1)
		go func() {
			defer sameWG.Done()
			<-sameStart
			got,wasCreated,createErr:=store.CreateScheduledOrder(ctx,customer,sameKey,menu.ID,scheduled.Add(90*time.Minute),"OM","Muscat","Muscat","Al-Khuwair")
			sameResults<-samePayloadResult{order:got,created:wasCreated,err:createErr}
		}()
	}
	close(sameStart)
	sameWG.Wait()
	close(sameResults)
	sameCreated,sameReplayed:=0,0
	sameOrderID:=""
	for result:=range sameResults {
		if result.err!=nil { t.Fatalf("concurrent exact idempotent retry failed: %v",result.err) }
		if result.created { sameCreated++ } else { sameReplayed++ }
		if sameOrderID=="" { sameOrderID=result.order.ID } else if sameOrderID!=result.order.ID {
			t.Fatalf("concurrent exact retries returned different orders: %q vs %q",sameOrderID,result.order.ID)
		}
	}
	var sameOrderCount,sameCreateEventCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM orders WHERE tenant_id=$1 AND customer_id=$2 AND idempotency_key=$3`,customer.TenantID,customer.SubjectID,sameKey).Scan(&sameOrderCount);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,sameOrderID).Scan(&sameCreateEventCount);err!=nil { t.Fatal(err) }
	if sameCreated!=1 || sameReplayed!=1 || sameOrderCount!=1 || sameCreateEventCount!=1 {
		t.Fatalf("concurrent exact retries must create once and replay once: created=%d replayed=%d orders=%d events=%d",sameCreated,sameReplayed,sameOrderCount,sameCreateEventCount)
	}
	if _,_,err=store.CreateScheduledOrderWithAddressAndAnswers(ctx,customer,key,menu.ID,scheduled.Add(time.Hour),"OM","Muscat","Muscat","Al-Khuwair",addressID,nil); !errors.Is(err,ErrOrderIdempotencyConflict) {
		t.Fatalf("changed schedule under same key must fail: %v",err)
	}
	if _,_,err=store.CreateScheduledOrderWithAddressAndAnswers(ctx,customer,key,menu.ID,scheduled,"OM","Muscat","Seeb","Al-Khuwair",addressID,nil); !errors.Is(err,ErrOrderIdempotencyConflict) {
		t.Fatalf("changed area under same key must fail: %v",err)
	}


	// Race two different payloads under the same tenant/customer idempotency key.
	// Exactly one request may create the order; the loser must observe a payload
	// conflict rather than creating a second order or outbox event.
	raceKey := "scheduled-order-race-" + fmt.Sprint(time.Now().UnixNano())
	type createResult struct {
		order Order
		created bool
		err error
	}
	startRace := make(chan struct{})
	results := make(chan createResult, 2)
	var raceWG sync.WaitGroup
	for _, area := range []string{"Al-Khuwair", "Ghubrah"} {
		area := area
		raceWG.Add(1)
		go func() {
			defer raceWG.Done()
			<-startRace
			createdOrder, wasCreated, createErr := store.CreateScheduledOrder(ctx, customer, raceKey, menu.ID, scheduled.Add(3*time.Hour), "OM", "Muscat", "Muscat", area)
			results <- createResult{order: createdOrder, created: wasCreated, err: createErr}
		}()
	}
	close(startRace)
	raceWG.Wait()
	close(results)
	createdCount, conflictCount := 0, 0
	var racedOrderID string
	for result := range results {
		if result.err == nil && result.created {
			createdCount++
			racedOrderID = result.order.ID
			continue
		}
		if errors.Is(result.err, ErrOrderIdempotencyConflict) {
			conflictCount++
			continue
		}
		t.Fatalf("unexpected concurrent idempotency result: created=%v order=%+v err=%v", result.created, result.order, result.err)
	}
	if createdCount != 1 || conflictCount != 1 || racedOrderID == "" {
		t.Fatalf("concurrent changed-payload requests must have one winner and one conflict: created=%d conflicts=%d id=%q", createdCount, conflictCount, racedOrderID)
	}
	var racedOrders, racedEvents int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM orders WHERE tenant_id=$1 AND customer_id=$2 AND idempotency_key=$3`, customer.TenantID, customer.SubjectID, raceKey).Scan(&racedOrders); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`, racedOrderID).Scan(&racedEvents); err != nil {
		t.Fatal(err)
	}
	if racedOrders != 1 || racedEvents != 1 {
		t.Fatalf("idempotency race must persist one order and one creation event: orders=%d events=%d", racedOrders, racedEvents)
	}

	professional:=Actor{SubjectID:identityID,TenantID:"market-om",Role:RoleProfessional}
	if _,_,err=store.CreateScheduledOrder(ctx,professional,"not-customer",menu.ID,scheduled,"OM","Muscat","Muscat","Al-Khuwair"); !errors.Is(err,ErrForbidden) {
		t.Fatalf("non-customer cannot create customer order: %v",err)
	}
	if _,_,err=store.CreateScheduledOrder(ctx,customer,"too-soon",menu.ID,time.Now().UTC().Add(5*time.Minute),"OM","Muscat","Muscat","Al-Khuwair"); !errors.Is(err,ErrInvalidOrderRequest) {
		t.Fatalf("schedule inside minimum lead time must fail: %v",err)
	}
	// Select a market code absent from the shared PostgreSQL fixture. Other
	// integration tests may seed US (or another familiar market) as enabled.
	unknownMarket := ""
	for _, candidate := range []string{"ZZ","QZ","ZX","QQ","XQ","XZ","ZQ","QX"} {
		var exists bool
		if err=pool.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM markets WHERE code=$1)`,candidate).Scan(&exists);err!=nil { t.Fatal(err) }
		if !exists { unknownMarket=candidate;break }
	}
	if unknownMarket=="" { t.Fatal("could not find an unconfigured market code for negative test") }
	if _,_,err=store.CreateScheduledOrder(ctx,customer,"wrong-market",menu.ID,scheduled,unknownMarket,"California","San Francisco","Downtown"); !errors.Is(err,ErrMarketUnavailable) {
		t.Fatalf("orders outside the enabled launch market must fail: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE market_category_visibility SET visible=false WHERE market_code='OM' AND category_id=$1`,category.ID);err!=nil { t.Fatal(err) }
	if _,_,err=store.CreateScheduledOrder(ctx,customer,"hidden-category",menu.ID,scheduled,"OM","Muscat","Muscat","Al-Khuwair"); !errors.Is(err,ErrPriceUnavailable) {
		t.Fatalf("hidden market category must reject new orders: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE market_category_visibility SET visible=true WHERE market_code='OM' AND category_id=$1`,category.ID);err!=nil { t.Fatal(err) }
	if err=store.SetCategoryEnabled(ctx,category.ID,false); err!=nil { t.Fatal(err) }
	replay,created,err=store.CreateScheduledOrderWithReferral(ctx,customer,key,menu.ID,scheduled,"OM","Muscat","Muscat","Al-Khuwair",addressID,nil,"referral-test-token",referralAttributor)
	if err!=nil || created || replay.ID!=order.ID { t.Fatalf("idempotent replay must survive catalog disable: %#v %v",replay,err) }
	if _,_,err=store.CreateScheduledOrder(ctx,customer,"new-after-disable",menu.ID,scheduled,"OM","Muscat","Muscat","Al-Khuwair"); !errors.Is(err,ErrPriceUnavailable) {
		t.Fatalf("disabled category must reject new orders: %v",err)
	}
	transitioned,err:=store.TransitionOrder(ctx,order.ID,"accepted")
	if err!=nil || transitioned.ScheduledAt==nil || !transitioned.ScheduledAt.Equal(scheduled) {
		t.Fatalf("state transition must preserve order schedule: %#v %v",transitioned,err)
	}
}

func TestScheduledOrderRegionalEventDimensionsRequireMarketCatalog(t *testing.T) {
	directory:=t.TempDir()
	catalog:=map[string]any{
		"market_code":"OM",
		"catalog_version":"test-v1",
		"default_locale":"en",
		"supported_locales":[]string{"en"},
		"nodes":[]map[string]any{
			{"code":"region-north","level":"region","active":true,"sort_order":1,"labels":map[string]string{"en":"North"}},
			{"code":"city-muscat","parent_code":"region-north","level":"city","active":true,"sort_order":1,"labels":map[string]string{"en":"Muscat"}},
			{"code":"area-khuwair","parent_code":"city-muscat","level":"area","active":true,"sort_order":1,"labels":map[string]string{"en":"Al Khuwair"}},
		},
	}
	data,err:=json.Marshal(catalog)
	if err!=nil { t.Fatal(err) }
	if err=os.WriteFile(filepath.Join(directory,"OM.json"),data,0600);err!=nil { t.Fatal(err) }
	fields,status:=scheduledOrderRegionalEventDimensions(directory,"OM","region-north","city-muscat","area-khuwair")
	if status!="validated" || fields["region_code"]!="region-north" || fields["city_code"]!="city-muscat" || fields["area_code"]!="area-khuwair" {
		t.Fatalf("valid catalog path not emitted: status=%q fields=%#v",status,fields)
	}
	invalid,invalidStatus:=scheduledOrderRegionalEventDimensions(directory,"OM","free text","city-muscat","area-khuwair")
	if invalidStatus!="node_unavailable" || len(invalid)!=0 { t.Fatalf("invalid geography must fail closed: status=%q fields=%#v",invalidStatus,invalid) }
	missing,missingStatus:=scheduledOrderRegionalEventDimensions(filepath.Join(directory,"missing"),"OM","region-north","city-muscat","area-khuwair")
	if missingStatus!="catalog_unavailable" || len(missing)!=0 { t.Fatalf("missing catalog must fail closed: status=%q fields=%#v",missingStatus,missing) }
}
