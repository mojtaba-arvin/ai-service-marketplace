package analytics

import (
	"encoding/json"
	"testing"
	"time"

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


func TestProviderServiceAreaBaselineProjectionValidation(t *testing.T) {
	baselineAt:=time.Date(2026,12,24,10,0,0,0,time.UTC)
	sourceUpdatedAt:=baselineAt.Add(-time.Hour)
	active:=true
	version:=2
	data:=providerServiceAreaBaselineProjectionData{
		ProviderID:"provider-1",ServiceAreaID:"area-1",
		BaselineID:"psa-0123456789abcdef0123456789abcdef",
		SourceRevision:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		CatalogVersion:"geo-v1",
		CatalogRevision:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		BaselineAt:baselineAt,SourceUpdatedAt:sourceUpdatedAt,
		RegionCode:"region-1",CityCode:"city-1",AreaCode:"area-1",
		Active:&active,Version:&version,
	}
	raw,_:=json.Marshal(data)
	event:=outbox.DomainEvent{
		Type:"provider.service_area_baseline",Version:1,OccurredAt:baselineAt,
		Aggregate:outbox.EventAggregate{Type:"provider_service_area_baseline",ID:"area-1"},
		Data:raw,Metadata:map[string]string{"market_code":"OM","traffic_class":"production"},
	}
	if reason:=providerServiceAreaBaselineProjectionErrorCode(event);reason!=""{
		t.Fatalf("valid baseline row rejected: %s",reason)
	}
	invalid:=event
	invalid.Aggregate.ID="different-area"
	if reason:=providerServiceAreaBaselineProjectionErrorCode(invalid);reason==""{
		t.Fatal("baseline aggregate identity mismatch must be rejected")
	}
	data.SourceUpdatedAt=baselineAt.Add(time.Minute)
	invalid.Data,_=json.Marshal(data)
	if reason:=providerServiceAreaBaselineProjectionErrorCode(invalid);reason==""{
		t.Fatal("source row updated after baseline time must be rejected")
	}
	data.SourceUpdatedAt=sourceUpdatedAt
	data.Active=nil
	invalid.Data,_=json.Marshal(data)
	if reason:=providerServiceAreaBaselineProjectionErrorCode(invalid);reason==""{
		t.Fatal("missing active state must be rejected")
	}
}

func TestProviderServiceAreaCoverageProjectionValidation(t *testing.T) {
	baselineAt:=time.Date(2026,12,24,10,0,0,0,time.UTC)
	highWatermark:=baselineAt.Add(-time.Hour)
	count:=3
	data:=providerServiceAreaCoverageProjectionData{
		BaselineID:"psa-0123456789abcdef0123456789abcdef",
		SourceRevision:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		CatalogVersion:"geo-v1",
		CatalogRevision:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		BaselineAt:baselineAt,SourceHighWatermark:&highWatermark,ExpectedAreaCount:&count,
	}
	raw,_:=json.Marshal(data)
	event:=outbox.DomainEvent{
		Type:"provider.service_area_coverage_attested",Version:1,OccurredAt:baselineAt,
		Aggregate:outbox.EventAggregate{Type:"provider_service_area_coverage",ID:data.BaselineID},
		Data:raw,Metadata:map[string]string{"market_code":"OM","traffic_class":"production"},
	}
	if reason:=providerServiceAreaCoverageProjectionErrorCode(event);reason!=""{
		t.Fatalf("valid coverage marker rejected: %s",reason)
	}
	invalid:=event
	invalid.Aggregate.ID="different-baseline"
	if reason:=providerServiceAreaCoverageProjectionErrorCode(invalid);reason==""{
		t.Fatal("coverage aggregate must identify its baseline")
	}
	count=-1
	data.ExpectedAreaCount=&count
	invalid.Data,_=json.Marshal(data)
	if reason:=providerServiceAreaCoverageProjectionErrorCode(invalid);reason==""{
		t.Fatal("negative expected row count must be rejected")
	}
	count=3
	tooLate:=baselineAt.Add(time.Minute)
	data.ExpectedAreaCount=&count
	data.SourceHighWatermark=&tooLate
	invalid.Data,_=json.Marshal(data)
	if reason:=providerServiceAreaCoverageProjectionErrorCode(invalid);reason==""{
		t.Fatal("source high-watermark after baseline time must be rejected")
	}
}
