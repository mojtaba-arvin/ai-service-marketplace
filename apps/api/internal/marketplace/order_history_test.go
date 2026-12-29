package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

func TestAuthorizedPaginatedOrderHistoryPostgres(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	defer pool.Close()
	for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","004_catalog.sql","005_pricing.sql","007_market_config.sql","008_catalog_localization.sql","015_order_schedule.sql","022_identity_memberships.sql","023_order_tenant_scope.sql","026_market_config_audit.sql","027_service_form_versions.sql","028_order_service_form_answers.sql","029_order_completion_approval.sql","031_operator_action_grants.sql","032_operator_permission_event_integrity.sql","041_operator_audit_read_grant.sql","052_identity_membership_lifecycle.sql","062_immutable_order_audit_outbox.sql","064_identity_address_book.sql","096_order_lifecycle_state_machine.sql",} {
		migration,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx, pool, migration); err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	store:=&Store{DB:pool}
	ids:=make([]string,2)
	for i:=range ids {
		ids[i],err=newID()
		if err!=nil { t.Fatal(err) }
		phone:=fmt.Sprintf("+1992%011d",(time.Now().UnixNano()+int64(i))%100_000_000_000)
		if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,ids[i],phone); err!=nil { t.Fatal(err) }
	}
	customer:=Actor{SubjectID:ids[0],TenantID:"market-history",Role:RoleCustomer}
	other:=Actor{SubjectID:ids[1],TenantID:"market-history",Role:RoleCustomer}
	if _,err=pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES('OM','en','OMR','Asia/Muscat','history-v1',true) ON CONFLICT(code) DO UPDATE SET enabled=true`);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_locales(market_code,locale,is_default) VALUES('OM','en',true) ON CONFLICT(market_code,locale) DO NOTHING`);err!=nil { t.Fatal(err) }
	category,err:=store.CreateCategory(ctx,nil,fmt.Sprintf("history-%d",time.Now().UnixNano()),"History")
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES('OM',$1,true)`,category.ID);err!=nil { t.Fatal(err) }
	menu,err:=store.CreatePriceMenu(ctx,category.ID,"history-service")
	if err!=nil { t.Fatal(err) }
	if _,err=store.CreatePriceVersion(ctx,menu.ID,2100,"OMR"); err!=nil { t.Fatal(err) }
	create:=func(actor Actor,key string) Order {
		order,created,createErr:=store.CreateScheduledOrder(ctx,actor,key,menu.ID,time.Now().UTC().Add(2*time.Hour),
			"OM","Muscat","Muscat","Al-Khuwair")
		if createErr!=nil || !created { t.Fatalf("create order: %#v created=%v err=%v",order,created,createErr) }
		return order
	}
	first:=create(customer,"history-first-"+fmt.Sprint(time.Now().UnixNano()))
	second:=create(customer,"history-second-"+fmt.Sprint(time.Now().UnixNano()))
	third:=create(customer,"history-third-"+fmt.Sprint(time.Now().UnixNano()))
	if _,err=store.TransitionOrderAsActor(ctx,customer,third.ID,"cancelled"); !errors.Is(err,ErrInvalidTransition) {
		t.Fatalf("customer must use the versioned cancellation workflow, not generic state transition: %v",err)
	}
	var thirdStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1`,third.ID).Scan(&thirdStatus); err!=nil || thirdStatus!="requested" {
		t.Fatalf("rejected direct cancellation must not mutate order state: status=%s err=%v",thirdStatus,err)
	}
	otherOrder:=create(other,"history-other-"+fmt.Sprint(time.Now().UnixNano()))
	// The same identity may have memberships in multiple tenants. Its order
	// history and timeline must remain scoped to the active tenant context.
	secondTenant := Actor{SubjectID:customer.SubjectID,TenantID:"market-history-secondary",Role:RoleCustomer}
	secondTenantOrder := create(secondTenant,"history-secondary-"+fmt.Sprint(time.Now().UnixNano()))
	if _,err=store.TransitionOrder(ctx,first.ID,"accepted"); err!=nil { t.Fatal(err) }

	page1,err:=store.ListOrderHistory(ctx,customer,2,nil)
	if err!=nil { t.Fatal(err) }
	if len(page1.Items)!=2 || !page1.HasMore || page1.NextCursor==nil {
		t.Fatalf("first page should be paginated: %#v",page1)
	}
	page2,err:=store.ListOrderHistory(ctx,customer,2,page1.NextCursor)
	if err!=nil { t.Fatal(err) }
	if len(page2.Items)!=1 || page2.HasMore { t.Fatalf("second page should contain remaining customer order: %#v",page2) }
	seen:=map[string]bool{}
	for _,item:=range append(page1.Items,page2.Items...) { seen[item.Order.ID]=true }
	if !seen[first.ID] || !seen[second.ID] || !seen[third.ID] || seen[otherOrder.ID] || seen[secondTenantOrder.ID] {
		t.Fatalf("history leaked or omitted orders: %#v",seen)
	}
	// The event's aggregate identity and payload are immutable at the database
	// boundary. Delivery metadata remains mutable for the outbox worker.
	var originalCreatedPayload []byte
	if err=pool.QueryRow(ctx,`SELECT payload FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,first.ID).Scan(&originalCreatedPayload);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`UPDATE outbox_events SET payload='{}'::jsonb WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,first.ID);err==nil {
		t.Fatal("order creation event payload must be immutable")
	}
	if _,err=pool.Exec(ctx,`DELETE FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,first.ID);err==nil {
		t.Fatal("order creation event must not be deleted")
	}
	if _,err=pool.Exec(ctx,`TRUNCATE outbox_events`);err==nil {
		t.Fatal("order audit/outbox history must not be truncated")
	}
	var afterRejectedMutation []byte
	if err=pool.QueryRow(ctx,`SELECT payload FROM outbox_events WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,first.ID).Scan(&afterRejectedMutation);err!=nil { t.Fatal(err) }
	if string(originalCreatedPayload)!=string(afterRejectedMutation) {
		t.Fatalf("rejected audit mutation changed the original payload: before=%s after=%s",originalCreatedPayload,afterRejectedMutation)
	}
	if _,err=pool.Exec(ctx,`UPDATE outbox_events SET published_at=now() WHERE aggregate_type='order' AND aggregate_id=$1 AND event_type='order.created'`,first.ID);err!=nil {
		t.Fatalf("outbox delivery metadata must remain mutable: %v",err)
	}
	timeline,err:=store.GetOrderTimeline(ctx,customer,first.ID)
	if err!=nil { t.Fatal(err) }
	types:=map[string]bool{}
	for _,event:=range timeline.Events { types[event.Type]=true }
	if !types["order.created"] || !types["order.state_changed"] {
		t.Fatalf("timeline missing order lifecycle events: %#v",timeline.Events)
	}
	var createdEvent,stateEvent *OrderHistoryEvent
	for i:=range timeline.Events {
		switch timeline.Events[i].Type {
		case "order.created":
			createdEvent=&timeline.Events[i]
		case "order.state_changed":
			stateEvent=&timeline.Events[i]
		}
	}
	if createdEvent==nil || len(createdEvent.DomainEvent)==0 {
		t.Fatalf("canonical scheduled order must expose its envelope separately in the timeline: %#v",timeline.Events)
	}
	var createdDomain outbox.DomainEvent
	if err=json.Unmarshal(createdEvent.DomainEvent,&createdDomain);err!=nil { t.Fatalf("decode timeline domain event: %v",err) }
	if createdDomain.TenantID!=customer.TenantID || createdDomain.Aggregate.ID!=first.ID ||
		createdDomain.Type!="order.created" || string(createdEvent.Payload)!=string(createdDomain.Data) {
		t.Fatalf("timeline must preserve canonical business data and expose the matching tenant-scoped envelope: event=%#v domain=%#v",createdEvent,createdDomain)
	}
	if stateEvent==nil || len(stateEvent.DomainEvent)!=0 {
		t.Fatalf("legacy state-change payload must remain unmodified in the timeline: %#v",timeline.Events)
	}
	var legacyEventData map[string]any
	if err=json.Unmarshal(stateEvent.Payload,&legacyEventData);err!=nil { t.Fatal(err) }
	if legacyEventData["from"]!="requested" || legacyEventData["to"]!="accepted" {
		t.Fatalf("mixed-version timeline changed legacy event data: %#v",legacyEventData)
	}
	if _,err=store.GetOrderTimeline(ctx,other,first.ID); !errors.Is(err,ErrOrderNotFound) {
		t.Fatalf("another customer cannot read order timeline: %v",err)
	}
	if _,err=store.GetOrderTimeline(ctx,customer,secondTenantOrder.ID); !errors.Is(err,ErrOrderNotFound) {
		t.Fatalf("same identity in another tenant cannot read timeline: %v",err)
	}
	if _,err=store.TransitionOrderAsActor(ctx,customer,secondTenantOrder.ID,"cancelled"); !errors.Is(err,ErrForbidden) {
		t.Fatalf("same identity in another tenant cannot transition order: %v",err)
	}
	otherPage,err:=store.ListOrderHistory(ctx,other,20,nil)
	if err!=nil || len(otherPage.Items)!=1 || otherPage.Items[0].Order.ID!=otherOrder.ID {
		t.Fatalf("other customer must see only own order: %#v %v",otherPage,err)
	}
	if _,err=store.ListOrderHistory(ctx,Actor{SubjectID:customer.SubjectID,TenantID:customer.TenantID,Role:RoleSupport},20,nil); !errors.Is(err,ErrForbidden) {
		t.Fatalf("support role cannot enumerate customer history: %v",err)
	}
	if _,err=store.ListOrderHistory(ctx,customer,20,&OrderHistoryCursor{}); !errors.Is(err,ErrInvalidHistoryCursor) {
		t.Fatalf("malformed cursor must fail: %v",err)
	}
}

func TestNormalizeOrderHistoryEventCompatibility(t *testing.T) {
 legacy:=OrderHistoryEvent{Type:"order.state_changed",Payload:json.RawMessage(`{"from":"requested","to":"accepted"}`)}
 original:=string(legacy.Payload)
 if err:=normalizeOrderHistoryEvent(&legacy,"order-1","tenant-1");err!=nil { t.Fatal(err) }
 if string(legacy.Payload)!=original || len(legacy.DomainEvent)!=0 { t.Fatalf("legacy payload changed: %#v",legacy) }
legacyVersioned:=OrderHistoryEvent{Type:"order.state_changed",Payload:json.RawMessage(`{"version":7,"data":{"legacy_marker":true}}`)}
	legacyVersionedOriginal:=string(legacyVersioned.Payload)
	if err:=normalizeOrderHistoryEvent(&legacyVersioned,"order-1","tenant-1");err!=nil { t.Fatalf("legacy versioned data was rejected: %v",err) }
	if string(legacyVersioned.Payload)!=legacyVersionedOriginal || len(legacyVersioned.DomainEvent)!=0 { t.Fatalf("legacy versioned payload was reinterpreted: %#v",legacyVersioned) }
 domain:=outbox.DomainEvent{ID:"evt-1",Type:"order.created",Version:1,OccurredAt:time.Date(2026,11,22,12,0,0,0,time.UTC),TenantID:"tenant-1",Aggregate:outbox.EventAggregate{Type:"order",ID:"order-1"},Data:json.RawMessage(`{"order_id":"order-1","status":"requested"}`)}
 encoded,err:=json.Marshal(domain);if err!=nil { t.Fatal(err) }
 canonical:=OrderHistoryEvent{Type:"order.created",Payload:encoded}
 if err=normalizeOrderHistoryEvent(&canonical,"order-1","tenant-1");err!=nil { t.Fatal(err) }
 if string(canonical.Payload)!=string(domain.Data)||string(canonical.DomainEvent)!=string(encoded) { t.Fatalf("canonical event not normalized compatibly: %#v",canonical) }
 malformed:=OrderHistoryEvent{Type:"order.created",Payload:json.RawMessage(`{"version":1,"tenant_id":"tenant-1","data":{}}`)}
 if err=normalizeOrderHistoryEvent(&malformed,"order-1","tenant-1");!errors.Is(err,outbox.ErrInvalidPolicy) { t.Fatalf("malformed canonical envelope must fail closed: %v",err) }
 missingVersion:=OrderHistoryEvent{Type:"order.created",Payload:json.RawMessage(`{"id":"evt-2","type":"order.created","occurred_at":"2026-11-22T12:00:00Z","tenant_id":"tenant-1","aggregate":{"type":"order","id":"order-1"},"data":{"order_id":"order-1"}}`)}
 if err=normalizeOrderHistoryEvent(&missingVersion,"order-1","tenant-1");!errors.Is(err,outbox.ErrInvalidPolicy) { t.Fatalf("canonical envelope missing version must fail closed: %v",err) }
 wrongAggregate:=OrderHistoryEvent{Type:"order.created",Payload:json.RawMessage(`{"id":"evt-3","type":"order.created","version":1,"occurred_at":"2026-11-22T12:00:00Z","tenant_id":"tenant-1","aggregate":{"type":"order","id":"another-order"},"data":{"order_id":"another-order"}}`)}
 if err=normalizeOrderHistoryEvent(&wrongAggregate,"order-1","tenant-1");!errors.Is(err,outbox.ErrInvalidPolicy) { t.Fatalf("timeline envelope for another aggregate must fail closed: %v",err) }
 wrongTenant:=OrderHistoryEvent{Type:"order.created",Payload:json.RawMessage(`{"id":"evt-4","type":"order.created","version":1,"occurred_at":"2026-11-22T12:00:00Z","tenant_id":"another-tenant","aggregate":{"type":"order","id":"order-1"},"data":{"order_id":"order-1"}}`)}
 if err=normalizeOrderHistoryEvent(&wrongTenant,"order-1","tenant-1");!errors.Is(err,outbox.ErrInvalidPolicy) { t.Fatalf("timeline envelope for another tenant must fail closed: %v",err) }
	unsupportedVersion:=domain
	unsupportedVersion.Version=2
	unsupportedPayload,err:=json.Marshal(unsupportedVersion)
	if err!=nil { t.Fatal(err) }
	if err=normalizeOrderHistoryEvent(&OrderHistoryEvent{Type:"order.created",Payload:unsupportedPayload},"order-1","tenant-1");!errors.Is(err,outbox.ErrInvalidPolicy) {
		t.Fatalf("unsupported canonical version must fail closed: %v",err)
	}
	wrongAggregateType:=domain
	wrongAggregateType.Aggregate.Type="booking"
	wrongTypePayload,err:=json.Marshal(wrongAggregateType)
	if err!=nil { t.Fatal(err) }
	if err=normalizeOrderHistoryEvent(&OrderHistoryEvent{Type:"order.created",Payload:wrongTypePayload},"order-1","tenant-1");!errors.Is(err,outbox.ErrInvalidPolicy) {
		t.Fatalf("wrong aggregate type must fail closed: %v",err)
	}
}
