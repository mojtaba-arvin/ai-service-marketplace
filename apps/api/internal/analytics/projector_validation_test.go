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
