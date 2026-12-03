package b2bintegration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

func TestOutboxPublisherFansOutCanonicalEventsIdempotentlyByTenantAndSubscription(t *testing.T) {
	pool, ctx, tenantID, _ := newDeliveryPostgresFixture(t)
	repository := PostgresDeliveryRepository{DB: pool}
	for _, subscription := range []struct{ id, tenant, endpoint string; active bool }{
		{"subscription-active-1",tenantID,"https://receiver-one.example.test/webhook",true},
		{"subscription-active-2",tenantID,"https://receiver-two.example.test/webhook",true},
		{"subscription-revoked",tenantID,"https://receiver-revoked.example.test/webhook",false},
		{"subscription-other-tenant","other-tenant","https://receiver-other.example.test/webhook",true},
	} {
		revoked := any(nil)
		if !subscription.active { revoked = time.Now().UTC() }
		if _, err := pool.Exec(ctx, `
			INSERT INTO b2b_webhook_subscriptions(id,tenant_id,endpoint,active,revoked_at)
			VALUES($1,$2,$3,$4,$5)
		`,subscription.id,subscription.tenant,subscription.endpoint,subscription.active,revoked); err != nil {
			t.Fatal(err)
		}
	}
	domain := outbox.DomainEvent{
		ID:"domain-event-001",Type:"order.scheduled",Version:1,OccurredAt:time.Now().UTC(),
		TenantID:tenantID,Aggregate:outbox.EventAggregate{Type:"order",ID:"order-001"},
		Data:json.RawMessage(`{"order_id":"order-001","status":"scheduled"}`),
	}
	payload,err:=json.Marshal(domain)
	if err!=nil { t.Fatal(err) }
	publisher:=OutboxPublisher{
		Repository:repository,Enabled:true,
		CompatibilityEvidenceRef:"https://github.com/mojtaba-arvin/ai-service-marketplace/issues/626#issuecomment-100",
		SecretLifecycleEvidenceRef:"https://github.com/mojtaba-arvin/ai-service-marketplace/issues/747#issuecomment-101",
		AllowedEventTypes:map[string]struct{}{"order.scheduled":{}},
	}
	event:=outbox.Event{ID:17,AggregateType:"order",AggregateID:"order-001",EventType:"order.scheduled",Payload:payload}
	if err=publisher.Publish(ctx,event,"17");err!=nil { t.Fatalf("publish canonical event: %v",err) }
	if err=publisher.Publish(ctx,event,"17");err!=nil { t.Fatalf("idempotent outbox retry: %v",err) }
	var count int
	if err=pool.QueryRow(ctx,"SELECT count(*) FROM b2b_webhook_deliveries WHERE tenant_id=$1 AND event_id=$2",tenantID,domain.ID).Scan(&count);err!=nil { t.Fatal(err) }
	if count!=2 { t.Fatalf("expected one delivery per active tenant subscription, got %d",count) }
	counts,err:=repository.CountStates(ctx)
	if err!=nil||counts.Due!=2||counts.Leased!=0 { t.Fatalf("aggregate delivery state counts: %+v err=%v",counts,err) }
	var exactPayload []byte
	if err=pool.QueryRow(ctx,"SELECT payload FROM b2b_webhook_deliveries WHERE tenant_id=$1 AND event_id=$2 ORDER BY subscription_id LIMIT 1",tenantID,domain.ID).Scan(&exactPayload);err!=nil { t.Fatal(err) }
	if string(exactPayload)!=string(payload) { t.Fatal("delivery did not preserve the exact canonical event bytes") }

	changed:=domain
	changed.Data=json.RawMessage(`{"order_id":"order-001","status":"cancelled"}`)
	changedPayload,_:=json.Marshal(changed)
	conflicting:=event
	conflicting.Payload=changedPayload
	if err=publisher.Publish(ctx,conflicting,"17");!errors.Is(err,ErrOutboxFanout) {
		t.Fatalf("same tenant/event identity with changed payload must fail closed: %v",err)
	}
	var afterConflict int
	if err=pool.QueryRow(ctx,"SELECT count(*) FROM b2b_webhook_deliveries WHERE tenant_id=$1 AND event_id=$2",tenantID,domain.ID).Scan(&afterConflict);err!=nil||afterConflict!=2 {
		t.Fatalf("conflicting retry mutated deliveries: count=%d err=%v",afterConflict,err)
	}

	notAllowed:=domain
	notAllowed.ID="domain-event-not-allowed"
	notAllowed.Type="identity.phone_verified"
	notAllowed.Aggregate=outbox.EventAggregate{Type:"identity",ID:"identity-001"}
	notAllowedPayload,_:=json.Marshal(notAllowed)
	skipped:=outbox.Event{ID:18,AggregateType:"identity",AggregateID:"identity-001",EventType:notAllowed.Type,Payload:notAllowedPayload}
	if err=publisher.Publish(ctx,skipped,"18");err!=nil { t.Fatalf("unapproved event type should be skipped without delivery: %v",err) }
	if err=pool.QueryRow(ctx,"SELECT count(*) FROM b2b_webhook_deliveries WHERE event_id=$1",notAllowed.ID).Scan(&count);err!=nil||count!=0 {
		t.Fatalf("unapproved event was delivered: count=%d err=%v",count,err)
	}
	unsupportedVersion:=domain
	unsupportedVersion.ID="domain-event-v2"
	unsupportedVersion.Version=2
	unsupportedPayload,_:=json.Marshal(unsupportedVersion)
	unsupported:=outbox.Event{ID:21,AggregateType:"order",AggregateID:"order-001",EventType:"order.scheduled",Payload:unsupportedPayload}
	if err=publisher.Publish(ctx,unsupported,"21");err!=nil { t.Fatalf("unsupported but valid canonical version should be skipped: %v",err) }
	if err=pool.QueryRow(ctx,"SELECT count(*) FROM b2b_webhook_deliveries WHERE event_id=$1",unsupportedVersion.ID).Scan(&count);err!=nil||count!=0 { t.Fatalf("unsupported schema version was delivered: count=%d err=%v",count,err) }
	legacy := outbox.Event{ID:19,AggregateType:"legacy",AggregateID:"legacy-001",EventType:"legacy.changed",Payload:json.RawMessage(`{"legacy":"payload"}`)}
	if err=publisher.Publish(ctx,legacy,"19");err!=nil { t.Fatalf("legacy outbox row should be skipped for B2B: %v",err) }
	legacyTenant := outbox.Event{ID:20,AggregateType:"legacy",AggregateID:"legacy-002",EventType:"legacy.tenant_event",Payload:json.RawMessage(`{"tenant_id":"`+tenantID+`","legacy":"payload"}`)}
	if err=publisher.Publish(ctx,legacyTenant,"20");err!=nil { t.Fatalf("incomplete legacy tenant payload should not block outbox: %v",err) }

	invalidGate:=publisher
	invalidGate.CompatibilityEvidenceRef=""
	if err=invalidGate.Publish(ctx,event,"17");!errors.Is(err,ErrOutboxFanout) {
		t.Fatalf("missing adopter evidence must fail closed when enabled: %v",err)
	}
}
