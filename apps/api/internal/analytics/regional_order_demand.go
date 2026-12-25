package analytics

import (
	"errors"
	"sort"
	"strings"
	"time"
)

var ErrRegionalOrderDemandInput = errors.New("invalid regional order demand input")

const RegionalOrderDemandPolicyVersion = "regional-order-demand-v1"

type RegionalOrderDemandFilter struct {
	ObservedFrom time.Time
	ObservedTo time.Time
	ServiceFrom time.Time
	ServiceTo time.Time
	MarketCode string
	RegionCode string
	CityCode string
	AreaCode string
}

type RegionalOrderDemandEventData struct {
	OrderID string `json:"order_id"`
	ScheduledAt time.Time `json:"scheduled_at"`
	RegionalDimensionsStatus string `json:"regional_dimensions_status"`
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code"`
	AreaCode string `json:"area_code"`
}

type RegionalOrderDemandEvent struct {
	ID string
	TenantID string
	MarketCode string
	TrafficClass string
	Type string
	OccurredAt time.Time
	Data RegionalOrderDemandEventData
}

type RegionalOrderDemandBucket struct {
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code"`
	AreaCode string `json:"area_code"`
	ScheduledHour time.Time `json:"scheduled_hour_utc"`
	OrderCount int64 `json:"order_count"`
}

type RegionalOrderDemandSnapshot struct {
	TenantID string `json:"tenant_id"`
	GenerationID string `json:"generation_id,omitempty"`
	GenerationStatus string `json:"generation_status,omitempty"`
	MarketCode string `json:"market_code"`
	TrafficClass string `json:"traffic_class"`
	ObservedFrom time.Time `json:"observed_from"`
	ObservedTo time.Time `json:"observed_to"`
	ServiceFrom time.Time `json:"service_from"`
	ServiceTo time.Time `json:"service_to"`
	Status string `json:"status"`
	SourceCoverageStatus string `json:"source_coverage_status"`
	EventTimeCompleteness string `json:"event_time_completeness"`
	IngestionBacklogStatus string `json:"ingestion_backlog_status"`
	EventTimeWatermark time.Time `json:"event_time_watermark"`
	EventTimePolicyVersion string `json:"event_time_policy_version"`
	AllowedLatenessSeconds int64 `json:"allowed_lateness_seconds"`
	SourceEventCount int64 `json:"source_event_count"`
	EligibleOrderCount int64 `json:"eligible_order_count"`
	MissingRegionalMetadataEventCount int64 `json:"missing_regional_metadata_event_count"`
	PendingEventCount int64 `json:"pending_event_count"`
	QuarantinedEventCount int64 `json:"quarantined_event_count"`
	UntrustedEventCount int64 `json:"untrusted_event_count"`
	LateEventCount int64 `json:"late_event_count"`
	LateIncludedEventCount int64 `json:"late_included_event_count"`
	ExcludedEventCount int64 `json:"excluded_event_count"`
	DuplicateReorderConflictCount int64 `json:"duplicate_reorder_conflict_count"`
	DuplicateOrderEventCount int64 `json:"duplicate_order_event_count"`
	DataReady bool `json:"data_ready"`
	DemandBuckets []RegionalOrderDemandBucket `json:"demand_buckets"`
}

type regionalOrderDemandBucketKey struct {
	region string
	city string
	area string
	hour time.Time
}

func validateRegionalOrderDemandFilter(tenantID string, filter RegionalOrderDemandFilter) error {
	tenantID = strings.TrimSpace(tenantID)
	filter.MarketCode = strings.TrimSpace(filter.MarketCode)
	filter.RegionCode = strings.TrimSpace(filter.RegionCode)
	filter.CityCode = strings.TrimSpace(filter.CityCode)
	filter.AreaCode = strings.TrimSpace(filter.AreaCode)
	if tenantID == "" || !marketCodePattern.MatchString(filter.MarketCode) ||
		filter.ObservedFrom.IsZero() || filter.ObservedTo.IsZero() || !filter.ObservedTo.After(filter.ObservedFrom) ||
		filter.ServiceFrom.IsZero() || filter.ServiceTo.IsZero() || !filter.ServiceTo.After(filter.ServiceFrom) ||
		filter.ObservedTo.Sub(filter.ObservedFrom) > 90*24*time.Hour ||
		filter.ServiceTo.Sub(filter.ServiceFrom) > 90*24*time.Hour {
		return ErrRegionalOrderDemandInput
	}
	if filter.RegionCode != "" && !geographyNodeCodePattern.MatchString(filter.RegionCode) {
		return ErrRegionalOrderDemandInput
	}
	if filter.CityCode != "" && (!geographyNodeCodePattern.MatchString(filter.CityCode) || filter.RegionCode == "") {
		return ErrRegionalOrderDemandInput
	}
	if filter.AreaCode != "" && (!geographyNodeCodePattern.MatchString(filter.AreaCode) || filter.CityCode == "") {
		return ErrRegionalOrderDemandInput
	}
	return nil
}

// BuildRegionalOrderDemandSnapshot counts distinct, catalog-validated scheduled
// orders. It deliberately does not infer geography for legacy or unvalidated
// events and never returns order identifiers.
func BuildRegionalOrderDemandSnapshot(
	tenantID string,
	filter RegionalOrderDemandFilter,
	sourceComplete bool,
	missingRegionalMetadataEvents int64,
	correctionRequired bool,
	events []RegionalOrderDemandEvent,
) (RegionalOrderDemandSnapshot, error) {
	tenantID = strings.TrimSpace(tenantID)
	filter.MarketCode = strings.ToUpper(strings.TrimSpace(filter.MarketCode))
	filter.RegionCode = strings.TrimSpace(filter.RegionCode)
	filter.CityCode = strings.TrimSpace(filter.CityCode)
	filter.AreaCode = strings.TrimSpace(filter.AreaCode)
	if err := validateRegionalOrderDemandFilter(tenantID, filter); err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}
	policy, ok := EventTimePolicyFor("order.created")
	if !ok || policy.MetricFamily != "order_funnel" {
		return RegionalOrderDemandSnapshot{}, ErrRegionalOrderDemandInput
	}

	result := RegionalOrderDemandSnapshot{
		TenantID: tenantID,
		MarketCode: filter.MarketCode,
		TrafficClass: "production",
		ObservedFrom: filter.ObservedFrom.UTC(),
		ObservedTo: filter.ObservedTo.UTC(),
		ServiceFrom: filter.ServiceFrom.UTC(),
		ServiceTo: filter.ServiceTo.UTC(),
		EventTimePolicyVersion: policy.Version,
		AllowedLatenessSeconds: int64(policy.AllowedLateness.Seconds()),
		MissingRegionalMetadataEventCount: missingRegionalMetadataEvents,
		DemandBuckets: []RegionalOrderDemandBucket{},
	}
	events = append([]RegionalOrderDemandEvent(nil), events...)
	sort.SliceStable(events, func(i,j int) bool {
		if !events[i].OccurredAt.Equal(events[j].OccurredAt) { return events[i].OccurredAt.Before(events[j].OccurredAt) }
		return events[i].ID < events[j].ID
	})
	seenEventIDs := make(map[string]struct{}, len(events))
	seenOrders := make(map[string]struct{}, len(events))
	buckets := make(map[regionalOrderDemandBucketKey]int64)
	for _, event := range events {
		if event.ID == "" || event.Type != "order.created" || event.TenantID != tenantID ||
			event.MarketCode != filter.MarketCode || event.TrafficClass != "production" ||
			event.OccurredAt.Before(filter.ObservedFrom) || !event.OccurredAt.Before(filter.ObservedTo) {
			continue
		}
		if _, exists := seenEventIDs[event.ID]; exists {
			continue
		}
		seenEventIDs[event.ID] = struct{}{}
		result.SourceEventCount++
		data := event.Data
		if data.RegionalDimensionsStatus != "validated" || data.OrderID == "" || data.ScheduledAt.IsZero() ||
			!geographyNodeCodePattern.MatchString(data.RegionCode) ||
			!geographyNodeCodePattern.MatchString(data.CityCode) ||
			!geographyNodeCodePattern.MatchString(data.AreaCode) {
			result.MissingRegionalMetadataEventCount++
			continue
		}
		if data.ScheduledAt.Before(filter.ServiceFrom) || !data.ScheduledAt.Before(filter.ServiceTo) {
			continue
		}
		if filter.RegionCode != "" && data.RegionCode != filter.RegionCode ||
			filter.CityCode != "" && data.CityCode != filter.CityCode ||
			filter.AreaCode != "" && data.AreaCode != filter.AreaCode {
			continue
		}
		orderKey := event.MarketCode + "\x00" + data.OrderID
		if _, exists := seenOrders[orderKey]; exists {
			result.DuplicateOrderEventCount++
			continue
		}
		seenOrders[orderKey] = struct{}{}
		hour := data.ScheduledAt.UTC().Truncate(time.Hour)
		key := regionalOrderDemandBucketKey{region: data.RegionCode, city: data.CityCode, area: data.AreaCode, hour: hour}
		buckets[key]++
		result.EligibleOrderCount++
	}
	for key, count := range buckets {
		result.DemandBuckets = append(result.DemandBuckets, RegionalOrderDemandBucket{
			RegionCode: key.region,
			CityCode: key.city,
			AreaCode: key.area,
			ScheduledHour: key.hour,
			OrderCount: count,
		})
	}
	sort.Slice(result.DemandBuckets, func(i, j int) bool {
		a, b := result.DemandBuckets[i], result.DemandBuckets[j]
		if !a.ScheduledHour.Equal(b.ScheduledHour) { return a.ScheduledHour.Before(b.ScheduledHour) }
		if a.RegionCode != b.RegionCode { return a.RegionCode < b.RegionCode }
		if a.CityCode != b.CityCode { return a.CityCode < b.CityCode }
		return a.AreaCode < b.AreaCode
	})
	if !sourceComplete || result.MissingRegionalMetadataEventCount > 0 {
		result.SourceCoverageStatus = "incomplete"
		result.Status = "incomplete"
	} else if result.EligibleOrderCount == 0 {
		result.SourceCoverageStatus = "unavailable"
		result.Status = "unavailable"
	} else {
		result.SourceCoverageStatus = "complete"
		result.Status = "finalized"
	}
	if correctionRequired || result.DuplicateOrderEventCount > 0 {
		result.Status = "correction_required"
	}
	return result, nil
}
