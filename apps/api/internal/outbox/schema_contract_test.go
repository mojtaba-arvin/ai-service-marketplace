package outbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readRepositoryContractFile(t *testing.T, path ...string) []byte {
	t.Helper()
	parts := append([]string{"..", "..", "..", ".."}, path...)
	content, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatalf("read contract file %q: %v", filepath.Join(parts...), err)
	}
	return content
}

func objectValue(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := parent[key].(map[string]any)
	if !ok {
		t.Fatalf("%q must be an object, got %T", key, parent[key])
	}
	return value
}

func stringSet(t *testing.T, value any) map[string]bool {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("expected string array, got %T", value)
	}
	result := make(map[string]bool, len(items))
	for _, item := range items {
		name, ok := item.(string)
		if !ok {
			t.Fatalf("expected string array item, got %T", item)
		}
		result[name] = true
	}
	return result
}

func TestCanonicalDomainEventSchemaMatchesGoV1Contract(t *testing.T) {
	raw := readRepositoryContractFile(t, "schemas", "domain-event.schema.json")
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("schema must be valid JSON: %v", err)
	}
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("unexpected JSON Schema dialect: %v", schema["$schema"])
	}
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatal("canonical envelope must be a closed object schema")
	}
	wantRequired := map[string]bool{
		"id": true, "type": true, "version": true, "occurred_at": true,
		"tenant_id": true, "aggregate": true, "data": true,
	}
	if got := stringSet(t, schema["required"]); len(got) != len(wantRequired) {
		t.Fatalf("root required fields drifted: got %v", got)
	} else {
		for key := range wantRequired {
			if !got[key] {
				t.Errorf("root schema no longer requires %q", key)
			}
		}
	}

	properties := objectValue(t, schema, "properties")
	version := objectValue(t, properties, "version")
	if version["type"] != "integer" || version["const"] != float64(1) {
		t.Fatalf("v1 schema must require integer version 1, got %#v", version)
	}
	eventType := objectValue(t, properties, "type")
	pattern, ok := eventType["pattern"].(string)
	if !ok || pattern != domainEventTypePattern.String() {
		t.Fatalf("event type pattern differs from Go validator: schema=%q Go=%q", pattern, domainEventTypePattern.String())
	}
	if eventType["maxLength"] != float64(160) {
		t.Fatalf("event type maxLength drifted: %v", eventType["maxLength"])
	}
	if objectValue(t, properties, "id")["maxLength"] != float64(200) ||
		objectValue(t, properties, "tenant_id")["maxLength"] != float64(120) {
		t.Fatal("event identity or tenant length constraints drifted")
	}
	occurredAt := objectValue(t, properties, "occurred_at")
	if occurredAt["type"] != "string" || occurredAt["format"] != "date-time" {
		t.Fatal("occurred_at must remain a date-time string")
	}
	for _, optionalID := range []string{"correlation_id", "causation_id"} {
		if objectValue(t, properties, optionalID)["maxLength"] != float64(200) {
			t.Errorf("%s maxLength drifted", optionalID)
		}
	}
	if objectValue(t, properties, "data")["type"] != "object" {
		t.Fatal("event data must remain an object")
	}
	aggregate := objectValue(t, properties, "aggregate")
	if aggregate["type"] != "object" || aggregate["additionalProperties"] != false {
		t.Fatal("aggregate must remain a closed object")
	}
	aggregateRequired := stringSet(t, aggregate["required"])
	if len(aggregateRequired) != 2 || !aggregateRequired["type"] || !aggregateRequired["id"] {
		t.Fatalf("aggregate required fields drifted: %v", aggregateRequired)
	}
	aggregateProperties := objectValue(t, aggregate, "properties")
	if objectValue(t, aggregateProperties, "type")["maxLength"] != float64(80) ||
		objectValue(t, aggregateProperties, "id")["maxLength"] != float64(200) {
		t.Fatal("aggregate identity length constraints drifted")
	}
	metadata := objectValue(t, properties, "metadata")
	if metadata["type"] != "object" || metadata["additionalProperties"] != true {
		t.Fatal("metadata must remain an extensible object")
	}
}

func TestNotificationRequestedSchemaMatchesTransactionalProducers(t *testing.T) {
	raw := readRepositoryContractFile(t, "packages", "contracts", "events", "notification.requested.v1.json")
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("notification event schema must be valid JSON: %v", err)
	}
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatal("notification event envelope must be a closed object")
	}
	properties := objectValue(t, schema, "properties")
	if objectValue(t, properties, "type")["const"] != "notification.requested" ||
		objectValue(t, properties, "version")["const"] != float64(1) {
		t.Fatal("notification event schema must describe notification.requested v1")
	}
	data := objectValue(t, properties, "data")
	dataRequired := stringSet(t, data["required"])
	for _, key := range []string{"notification_id", "recipient_id", "market_id", "locale", "purpose", "class", "payload"} {
		if !dataRequired[key] {
			t.Errorf("notification data must require %q", key)
		}
	}
	dataProperties := objectValue(t, data, "properties")
	payload := objectValue(t, dataProperties, "payload")
	if payload["type"] != "object" || payload["additionalProperties"] != false {
		t.Fatal("notification payload must be a closed, minimal object")
	}
	payloadProperties := objectValue(t, payload, "properties")
	for _, key := range []string{"order_id", "cancellation_id", "booking_id", "offer_id", "status", "expires_at"} {
		if _, ok := payloadProperties[key]; !ok {
			t.Errorf("notification payload schema is missing %q", key)
		}
	}
	if alternatives, ok := payload["anyOf"].([]any); !ok || len(alternatives) != 3 {
		t.Fatal("notification payload must cover the three transactional producer shapes")
	}
}

func TestCanonicalDomainEventExampleValidates(t *testing.T) {
	raw := readRepositoryContractFile(t, "schemas", "examples", "order-created.v1.json")
	var event DomainEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatalf("decode canonical example: %v", err)
	}
	if err := ValidateDomainEvent(event); err != nil {
		t.Fatalf("canonical example must satisfy the Go v1 validator: %v", err)
	}
}

func TestValidateDomainEventRequiresPositiveSchemaVersion(t *testing.T) {
	event := DomainEvent{
		ID: "evt-version-check",
		Type: "order.created",
		Version: 1,
		OccurredAt: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		TenantID: "tenant-a",
		Aggregate: EventAggregate{Type: "order", ID: "order-01"},
		Data: json.RawMessage(`{"status":"requested"}`),
	}
	event.Version = 0
	if err := ValidateDomainEvent(event); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("non-positive versions must be rejected, got %v", err)
	}
	for _, version := range []int{1, 2} {
		event.Version = version
		if err := ValidateDomainEvent(event); err != nil {
			t.Errorf("generic envelope validation must accept positive version %d for consumer-specific handling: %v", version, err)
		}
	}
}

func TestDomainEventConsumerDecodeIgnoresUnknownOptionalEnvelopeFields(t *testing.T) {
	raw := []byte(`{
		"id":"evt-additive-01",
		"type":"order.created",
		"version":1,
		"occurred_at":"2026-12-24T10:00:00Z",
		"tenant_id":"tenant-a",
		"aggregate":{"type":"order","id":"order-01"},
		"data":{"status":"requested"},
		"future_optional_field":"ignored-by-v1-consumer"
	}`)
	var event DomainEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatalf("consumer must decode additive optional fields: %v", err)
	}
	if err := ValidateDomainEvent(event); err != nil {
		t.Fatalf("known v1 fields must remain valid after additive decoding: %v", err)
	}
}


func TestProviderServiceAreaChangedSchemaMatchesProducerContract(t *testing.T) {
	raw := readRepositoryContractFile(t, "packages", "contracts", "events", "provider.service_area_changed.v1.json")
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("provider service-area event schema must be valid JSON: %v", err)
	}
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("unexpected provider service-area schema dialect: %v", schema["$schema"])
	}
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatal("provider service-area event data must be a closed object")
	}
	properties := objectValue(t, schema, "properties")
	required := stringSet(t, schema["required"])
	for _, key := range []string{"provider_id", "service_area_id", "action", "region_code", "city_code", "area_code", "active", "version"} {
		if !required[key] {
			t.Errorf("provider service-area event schema must require %q", key)
		}
	}
	for _, key := range []string{"provider_id", "service_area_id"} {
		field := objectValue(t, properties, key)
		if field["type"] != "string" || field["minLength"] != float64(1) || field["maxLength"] != float64(200) {
			t.Errorf("%s must be a bounded non-empty identifier", key)
		}
	}
	for _, key := range []string{"region_code", "city_code", "area_code", "previous_region_code", "previous_city_code", "previous_area_code"} {
		field := objectValue(t, properties, key)
		if field["type"] != "string" || field["pattern"] != "^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$" {
			t.Errorf("%s must use the canonical bounded geography-code pattern", key)
		}
	}
	action := objectValue(t, properties, "action")
	actions := stringSet(t, action["enum"])
	if action["type"] != "string" || len(actions) != 4 {
		t.Fatalf("provider service-area action enum drifted: %#v", action)
	}
	for _, want := range []string{"created", "reactivated", "updated", "deactivated"} {
		if !actions[want] {
			t.Errorf("provider service-area action enum is missing %q", want)
		}
	}
	if objectValue(t, properties, "active")["type"] != "boolean" {
		t.Fatal("provider service-area active must remain boolean")
	}
	version := objectValue(t, properties, "version")
	if version["type"] != "integer" || version["minimum"] != float64(1) {
		t.Fatal("provider service-area version must be a positive integer")
	}
	if objectValue(t, properties, "previous_active")["type"] != "boolean" {
		t.Fatal("previous_active must remain boolean")
	}
	if objectValue(t, properties, "previous_version")["minimum"] != float64(1) {
		t.Fatal("previous_version must remain a positive integer")
	}
}


func TestProviderServiceAreaBaselineSchemaAndExampleMatchProducerContract(t *testing.T) {
    raw := readRepositoryContractFile(t,"packages","contracts","events","provider.service_area_baseline.v1.json")
    var schema map[string]any
    if err := json.Unmarshal(raw,&schema); err != nil { t.Fatalf("baseline schema must be valid JSON: %v",err) }
    if schema["type"] != "object" || schema["additionalProperties"] != false {
        t.Fatal("baseline data schema must be a closed object")
    }
    required := stringSet(t,schema["required"])
    properties := objectValue(t,schema,"properties")
    for _,key := range []string{"provider_id","service_area_id","baseline_id","source_revision","catalog_version","catalog_revision","baseline_at","source_updated_at","region_code","city_code","area_code","active","version"} {
        if !required[key] { t.Errorf("baseline schema must require %q",key) }
    }
    if objectValue(t,properties,"baseline_id")["pattern"] != "^psa-[a-f0-9]{32}$" ||
        objectValue(t,properties,"source_revision")["pattern"] != "^[a-f0-9]{64}$" ||
        objectValue(t,properties,"catalog_revision")["pattern"] != "^[a-f0-9]{64}$" {
        t.Fatal("baseline identity and revision digests must use canonical SHA-256 formats")
    }
    if objectValue(t,properties,"active")["type"] != "boolean" ||
        objectValue(t,properties,"version")["minimum"] != float64(1) {
        t.Fatal("baseline state must preserve a boolean active flag and positive version")
    }

    exampleRaw := readRepositoryContractFile(t,"schemas","examples","provider-service-area-baseline.v1.json")
    var event DomainEvent
    if err := json.Unmarshal(exampleRaw,&event); err != nil { t.Fatalf("decode baseline example: %v",err) }
    if err := ValidateDomainEvent(event); err != nil { t.Fatalf("baseline example must satisfy the canonical envelope: %v",err) }
    if event.Type != "provider.service_area_baseline" || event.Aggregate.Type != "provider_service_area_baseline" {
        t.Fatalf("baseline example must be a current-state fact, not a lifecycle transition: %#v",event)
    }
}

func TestProviderServiceAreaCoverageAttestationSchemaAndExampleMatchProducerContract(t *testing.T) {
    raw := readRepositoryContractFile(t,"packages","contracts","events","provider.service_area_coverage_attested.v1.json")
    var schema map[string]any
    if err := json.Unmarshal(raw,&schema); err != nil { t.Fatalf("coverage schema must be valid JSON: %v",err) }
    if schema["type"] != "object" || schema["additionalProperties"] != false {
        t.Fatal("coverage attestation data schema must be a closed object")
    }
    required := stringSet(t,schema["required"])
    properties := objectValue(t,schema,"properties")
    for _,key := range []string{"baseline_id","source_revision","catalog_version","catalog_revision","baseline_at","source_high_watermark","expected_area_count"} {
        if !required[key] { t.Errorf("coverage schema must require %q",key) }
    }
    if objectValue(t,properties,"expected_area_count")["type"] != "integer" ||
        objectValue(t,properties,"expected_area_count")["minimum"] != float64(0) ||
        objectValue(t,properties,"expected_area_count")["maximum"] != float64(10000) {
        t.Fatal("coverage marker must carry an explicit bounded row count, including zero")
    }
    highWatermark := objectValue(t,properties,"source_high_watermark")
    if alternatives,ok := highWatermark["oneOf"].([]any); !ok || len(alternatives) != 2 {
        t.Fatal("source high-watermark must be a date-time or explicit null for an empty baseline")
    }

    exampleRaw := readRepositoryContractFile(t,"schemas","examples","provider-service-area-coverage-attested.v1.json")
    var event DomainEvent
    if err := json.Unmarshal(exampleRaw,&event); err != nil { t.Fatalf("decode coverage example: %v",err) }
    if err := ValidateDomainEvent(event); err != nil { t.Fatalf("coverage example must satisfy the canonical envelope: %v",err) }
    if event.Type != "provider.service_area_coverage_attested" || event.Aggregate.Type != "provider_service_area_coverage" {
        t.Fatalf("coverage example must be a separate attestation marker: %#v",event)
    }
}


func TestOrderChatMessageCreatedSchemaIsMetadataOnly(t *testing.T) {
	raw := readRepositoryContractFile(t, "packages", "contracts", "events", "order.chat.message.created.v1.json")
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("order chat event schema must be valid JSON: %v", err)
	}
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatal("order chat event envelope must be a closed object")
	}
	properties := objectValue(t, schema, "properties")
	if objectValue(t, properties, "type")["const"] != "order.chat.message.created" ||
		objectValue(t, properties, "version")["const"] != float64(1) {
		t.Fatal("order chat event schema must describe order.chat.message.created v1")
	}
	aggregate := objectValue(t, properties, "aggregate")
	aggregateProperties := objectValue(t, aggregate, "properties")
	if objectValue(t, aggregateProperties, "type")["const"] != "order" {
		t.Fatal("order chat event aggregate type must be order")
	}
	data := objectValue(t, properties, "data")
	if data["additionalProperties"] != false {
		t.Fatal("order chat event data must be a closed metadata-only object")
	}
	required := stringSet(t, data["required"])
	for _, key := range []string{"message_id", "order_id", "sender_role", "created_at", "contact_redacted", "redaction_reasons"} {
		if !required[key] {
			t.Errorf("order chat event data must require %q", key)
		}
	}
	dataProperties := objectValue(t, data, "properties")
	for _, forbidden := range []string{"body", "message_body", "email", "phone", "address", "raw_contact", "contact_value"} {
		if _, exists := dataProperties[forbidden]; exists {
			t.Errorf("order chat event data must not expose %q", forbidden)
		}
	}
	if objectValue(t, dataProperties, "sender_role")["enum"] == nil {
		t.Fatal("sender_role must be restricted to participant roles")
	}
	if objectValue(t, dataProperties, "redaction_reasons")["type"] != "array" {
		t.Fatal("redaction reasons must be reason codes, not matched source values")
	}
}
