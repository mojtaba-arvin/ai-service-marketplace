package analytics

import (
	"encoding/json"
	"testing"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

func TestProjectionEnvelopeCompatibility(t *testing.T) {
	raw := []byte(`{
		"id":"evt-compat-01",
		"type":"order.created",
		"version":1,
		"occurred_at":"2026-12-24T10:00:00Z",
		"tenant_id":"tenant-a",
		"aggregate":{"type":"order","id":"order-01"},
		"data":{"order_id":"order-01","status":"requested","price_version_id":"price-v1","scheduled_at":"2026-12-25T10:00:00Z"},
		"future_optional_field":"ignored-by-v1-consumer"
	}`)
	var event outbox.DomainEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatalf("decode additive envelope field: %v", err)
	}
	if reason := projectionEnvelopeErrorCode(event); reason != "" {
		t.Fatalf("unknown optional envelope field must remain forward-compatible, got quarantine reason %q", reason)
	}

	event.Version = 2
	if reason := projectionEnvelopeErrorCode(event); reason != "unsupported_schema_version" {
		t.Fatalf("unsupported version must be quarantined explicitly, got %q", reason)
	}
}


func validProviderServiceAreaDomainEvent() outbox.DomainEvent {
	raw,_:=json.Marshal(providerSupplyEventData{ProviderID:"provider-1",ServiceAreaID:"area-1",Action:"created",
		RegionCode:"region-1",CityCode:"city-1",AreaCode:"area-1",Active:true,Version:1})
	return outbox.DomainEvent{Type:"provider.service_area_changed",Version:1,
		Aggregate:outbox.EventAggregate{Type:"provider_service_area",ID:"area-1"},Data:raw}
}

func TestProviderServiceAreaEventValidation(t *testing.T) {
	valid:=validProviderServiceAreaDomainEvent()
	if reason:=providerServiceAreaEventErrorCode(valid);reason!=""{t.Fatalf("valid event rejected: %s",reason)}
	invalid:=valid;invalid.Aggregate.Type="provider"
	if reason:=providerServiceAreaEventErrorCode(invalid);reason==""{t.Fatal("wrong aggregate type must be rejected")}
	invalid=valid;invalid.Aggregate.ID="different"
	if reason:=providerServiceAreaEventErrorCode(invalid);reason==""{t.Fatal("aggregate identity mismatch must be rejected")}
	d:=providerSupplyEventData{ProviderID:"provider-1",ServiceAreaID:"area-1",Action:"created",
		RegionCode:"bad code",CityCode:"city-1",AreaCode:"area-1",Active:true,Version:1}
	invalid=valid;invalid.Data,_=json.Marshal(d)
	if reason:=providerServiceAreaEventErrorCode(invalid);reason==""{t.Fatal("invalid geographic code must be rejected")}
}
