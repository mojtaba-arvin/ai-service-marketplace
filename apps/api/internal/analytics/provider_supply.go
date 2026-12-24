package analytics

import (
	"errors"
	"sort"
	"strings"
	"time"
)

const ProviderSupplyPolicyVersion = "provider-supply-event-time-v1"

var (
	ErrProviderSupplySnapshotInput = errors.New("invalid provider supply snapshot input")
)

type ProviderLifecycleEvent struct {
	ID           string
	TenantID     string
	ProviderID   string
	MarketCode   string
	TrafficClass string
	Type         string
	OccurredAt   time.Time
}

type ProviderSupplySnapshot struct {
	TenantID                     string    `json:"tenant_id"`
	GenerationID                 string    `json:"generation_id"`
	MarketCode                   string    `json:"market_code"`
	SnapshotAt                   time.Time `json:"snapshot_at"`
	TrafficClass                 string    `json:"traffic_class"`
	PolicyVersion                string    `json:"policy_version"`
	VerifiedActiveCount          int       `json:"verified_active_count"`
	SourceEventCount             int       `json:"source_event_count"`
	QuarantinedEventCount        int       `json:"quarantined_event_count"`
	PendingEventCount            int64     `json:"pending_event_count"`
	UntrustedEventCount          int64     `json:"untrusted_event_count"`
	LateEventCount               int64     `json:"late_event_count"`
	LateIncludedEventCount       int64     `json:"late_included_event_count"`
	ExcludedEventCount           int64     `json:"excluded_event_count"`
	DuplicateReorderConflictCount int64    `json:"duplicate_reorder_conflict_count"`
	EventTimeWatermark           time.Time `json:"event_time_watermark"`
	AllowedLatenessSeconds       int64     `json:"allowed_lateness_seconds"`
	Status                       string    `json:"status"`
}

type providerLifecycleState struct {
	verified bool
	active   bool
}

func sameProviderLifecycleEvent(a, b ProviderLifecycleEvent) bool {
	return a.ID == b.ID && a.TenantID == b.TenantID && a.ProviderID == b.ProviderID &&
		a.MarketCode == b.MarketCode && a.TrafficClass == b.TrafficClass &&
		a.Type == b.Type && a.OccurredAt.Equal(b.OccurredAt)
}

// BuildProviderSupplySnapshot reduces canonical provider lifecycle facts into
// a privacy-safe stock count. SnapshotAt must already be the UTC instant for
// the end of the market-local day, resolved from persisted market timezone.
// Source completeness is explicit; an empty or incomplete source is never
// interpreted as zero supply.
func BuildProviderSupplySnapshot(tenantID, marketCode string, snapshotAt time.Time, sourceComplete, correctionRequired bool, quarantinedEvents int, events []ProviderLifecycleEvent) (ProviderSupplySnapshot, error) {
	tenantID = strings.TrimSpace(tenantID)
	marketCode = strings.TrimSpace(marketCode)
	if tenantID == "" || len(marketCode) != 2 || marketCode[0] < 'A' || marketCode[0] > 'Z' ||
		marketCode[1] < 'A' || marketCode[1] > 'Z' || snapshotAt.IsZero() || quarantinedEvents < 0 {
		return ProviderSupplySnapshot{}, ErrProviderSupplySnapshotInput
	}

	result := ProviderSupplySnapshot{
		TenantID: tenantID, MarketCode: marketCode, SnapshotAt: snapshotAt.UTC(),
		TrafficClass: "production", PolicyVersion: ProviderSupplyPolicyVersion,
		QuarantinedEventCount: quarantinedEvents, Status: "unavailable",
	}
	unique := make(map[string]ProviderLifecycleEvent, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.TenantID) != tenantID {
			continue
		}
		if strings.TrimSpace(event.MarketCode) != event.MarketCode || len(event.MarketCode) != 2 ||
			event.MarketCode[0] < 'A' || event.MarketCode[0] > 'Z' ||
			event.MarketCode[1] < 'A' || event.MarketCode[1] > 'Z' ||
			(event.TrafficClass != "production" && event.TrafficClass != "demo" && event.TrafficClass != "test") ||
			strings.TrimSpace(event.ID) == "" || strings.TrimSpace(event.ID) != event.ID ||
			strings.TrimSpace(event.ProviderID) == "" || strings.TrimSpace(event.ProviderID) != event.ProviderID ||
			event.OccurredAt.IsZero() {
			result.Status = "incomplete"
			result.QuarantinedEventCount++
			continue
		}
		if prior, ok := unique[event.ID]; ok {
			if !sameProviderLifecycleEvent(prior, event) {
				result.Status = "incomplete"
				result.QuarantinedEventCount++
			}
			continue
		}
		unique[event.ID] = event
	}

	ordered := make([]ProviderLifecycleEvent, 0, len(unique))
	for _, event := range unique {
		if event.MarketCode != marketCode || event.TrafficClass != "production" || event.OccurredAt.After(snapshotAt) {
			continue
		}
		if event.Type != "provider.verified" && event.Type != "provider.activated" &&
			event.Type != "provider.deactivated" && event.Type != "provider.revoked" {
			result.Status = "incomplete"
			result.QuarantinedEventCount++
			continue
		}
		ordered = append(ordered, event)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].OccurredAt.Equal(ordered[j].OccurredAt) {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].OccurredAt.Before(ordered[j].OccurredAt)
	})
	if !sourceComplete || result.QuarantinedEventCount > 0 {
		result.Status = "incomplete"
		return result, nil
	}
	if correctionRequired {
		result.Status = "correction_required"
		return result, nil
	}
	if len(ordered) == 0 {
		result.Status = "unavailable"
		return result, nil
	}

	type lifecycleInstant struct {
		providerID string
		occurredAt string
	}
	instantChanges := make(map[lifecycleInstant]map[string]bool)
	for _, event := range ordered {
		instant := lifecycleInstant{providerID: event.ProviderID, occurredAt: event.OccurredAt.UTC().Format(time.RFC3339Nano)}
		changes := map[string]bool{}
		switch event.Type {
		case "provider.verified":
			changes["verified"] = true
		case "provider.activated":
			changes["active"] = true
		case "provider.deactivated":
			changes["active"] = false
		case "provider.revoked":
			changes["verified"] = false
			changes["active"] = false
		}
		seen := instantChanges[instant]
		if seen == nil {
			seen = make(map[string]bool)
			instantChanges[instant] = seen
		}
		for dimension, value := range changes {
			if prior, ok := seen[dimension]; ok && prior != value {
				result.Status = "incomplete"
				result.QuarantinedEventCount++
			}
			seen[dimension] = value
		}
	}
	if result.QuarantinedEventCount > 0 {
		return result, nil
	}

	states := make(map[string]providerLifecycleState)
	for _, event := range ordered {
		state := states[event.ProviderID]
		switch event.Type {
		case "provider.verified":
			state.verified = true
		case "provider.activated":
			state.active = true
		case "provider.deactivated":
			state.active = false
		case "provider.revoked":
			state.verified = false
			state.active = false
		}
		states[event.ProviderID] = state
	}
	for _, state := range states {
		if state.verified && state.active {
			result.VerifiedActiveCount++
		}
	}
	result.SourceEventCount = len(ordered)
	result.Status = "available"
	return result, nil
}
