package marketplace

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/analytics"
)

const (
	dispatchForecastRuleVersion = "scheduled-order-provider-supply-ratio-v1"
	dispatchForecastObservedDays = 30
	dispatchForecastMaxHorizonDays = 7
)

var ErrDispatchForecastInput = errors.New("invalid dispatch forecast input")
var ErrDispatchForecastMarketUnavailable = errors.New("dispatch forecast market is unavailable")

type DispatchForecastInput struct {
	MarketCode string
	RegionCode string
	CityCode string
	AreaCode string
	AsOfDay time.Time
	HorizonDays int
}

type DispatchForecastSource struct {
	GenerationID string "json:\"generation_id,omitempty\""
	GenerationStatus string "json:\"generation_status,omitempty\""
	BaselineID string "json:\"baseline_id,omitempty\""
	SourceRevision string "json:\"source_revision,omitempty\""
	CatalogVersion string "json:\"catalog_version,omitempty\""
	CatalogRevision string "json:\"catalog_revision,omitempty\""
	BaselineAt *time.Time "json:\"baseline_at,omitempty\""
	SourceHighWatermark *time.Time "json:\"source_high_watermark,omitempty\""
	ExpectedAreaCount int "json:\"expected_area_count,omitempty\""
	ObservedBaselineAreaCount int "json:\"observed_baseline_area_count,omitempty\""
	Status string "json:\"status\""
	CoverageStatus string "json:\"coverage_status\""
	EventTimeWatermark *time.Time "json:\"event_time_watermark,omitempty\""
	AllowedLatenessSeconds int64 "json:\"allowed_lateness_seconds\""
	SourceEventCount int64 "json:\"source_event_count\""
	PendingEventCount int64 "json:\"pending_event_count\""
	QuarantinedEventCount int64 "json:\"quarantined_event_count\""
	UntrustedEventCount int64 "json:\"untrusted_event_count\""
	LateEventCount int64 "json:\"late_event_count\""
	LateIncludedEventCount int64 "json:\"late_included_event_count\""
	ExcludedEventCount int64 "json:\"excluded_event_count\""
	SourceCoverageGapCount int64 "json:\"source_coverage_gap_count,omitempty\""
	MissingRegionalMetadataEventCount int64 "json:\"missing_regional_metadata_event_count,omitempty\""
}

type DispatchForecastUncertainty struct {
	DemandSampleSize int64 "json:\"demand_sample_size\""
	BucketedDemandCount int64 "json:\"bucketed_demand_count\""
	OutOfHorizonBucketCount int "json:\"out_of_horizon_bucket_count\""
	HourlyBucketCount int "json:\"hourly_bucket_count\""
	MeanOrdersPerBucket float64 "json:\"mean_orders_per_bucket\""
	StdDevOrdersPerBucket float64 "json:\"stddev_orders_per_bucket\""
	CoefficientOfVariation float64 "json:\"coefficient_of_variation\""
	ConfidenceLevel string "json:\"confidence_level\""
	ConfidenceReasons []string "json:\"confidence_reasons,omitempty\""
}

type DispatchForecastResult struct {
	Status string "json:\"status\""
	ReasonCodes []string "json:\"reason_codes,omitempty\""
	Cohort string "json:\"cohort\""
	MarketCode string "json:\"market_code\""
	MarketTimezone string "json:\"market_timezone\""
	RegionCode string "json:\"region_code\""
	CityCode string "json:\"city_code,omitempty\""
	AreaCode string "json:\"area_code,omitempty\""
	AsOfDay string "json:\"as_of_day\""
	HorizonDays int "json:\"horizon_days\""
	HorizonStart time.Time "json:\"horizon_start\""
	HorizonEnd time.Time "json:\"horizon_end\""
	ObservedFrom time.Time "json:\"observed_from\""
	ObservedTo time.Time "json:\"observed_to\""
	SupplySnapshotAt *time.Time "json:\"supply_snapshot_at,omitempty\""
	GeographyCatalogVersion string "json:\"geography_catalog_version,omitempty\""
	GeographyCatalogRevision string "json:\"geography_catalog_revision,omitempty\""
	RuleVersion string "json:\"rule_version\""
	EligibleScheduledOrderCount *int64 "json:\"eligible_scheduled_order_count,omitempty\""
	VerifiedActiveProviderCount *int "json:\"verified_active_provider_count,omitempty\""
	DemandPerVerifiedActiveProvider *float64 "json:\"demand_per_verified_active_provider,omitempty\""
	RiskLevel string "json:\"risk_level\""
	Uncertainty DispatchForecastUncertainty "json:\"uncertainty\""
	SupplySource DispatchForecastSource "json:\"supply_source\""
	DemandSource DispatchForecastSource "json:\"demand_source\""
	ModelLimitations []string "json:\"model_limitations\""
}

func normalizeDispatchForecastInput(input DispatchForecastInput) (DispatchForecastInput, error) {
	input.MarketCode = strings.ToUpper(strings.TrimSpace(input.MarketCode))
	input.RegionCode = strings.TrimSpace(input.RegionCode)
	input.CityCode = strings.TrimSpace(input.CityCode)
	input.AreaCode = strings.TrimSpace(input.AreaCode)
	if !marketCodePattern.MatchString(input.MarketCode) ||
		!geographyNodeCodePattern.MatchString(input.RegionCode) ||
		(input.CityCode != "" && !geographyNodeCodePattern.MatchString(input.CityCode)) ||
		(input.AreaCode != "" && (!geographyNodeCodePattern.MatchString(input.AreaCode) || input.CityCode == "")) ||
		input.AsOfDay.IsZero() || input.HorizonDays < 1 || input.HorizonDays > dispatchForecastMaxHorizonDays {
		return DispatchForecastInput{}, ErrDispatchForecastInput
	}
	input.AsOfDay = time.Date(input.AsOfDay.Year(), input.AsOfDay.Month(), input.AsOfDay.Day(), 0, 0, 0, 0, time.UTC)
	return input, nil
}

func validateDispatchForecastGeography(directory, marketCode, regionCode, cityCode, areaCode string) (*GeographyCatalog, error) {
	catalog, err := LoadGeographyCatalog(directory, marketCode)
	if err != nil {
		return nil, err
	}
	activeRegions := make(map[string]struct{})
	regionsWithActiveAreas := make(map[string]struct{})
	for code, node := range catalog.nodes {
		if node.Level == GeographyLevelRegion && node.Active != nil && *node.Active {
			activeRegions[code] = struct{}{}
		}
	}
	for _, node := range catalog.nodes {
		if node.Level != GeographyLevelArea || node.Active == nil || !*node.Active || node.ParentCode == nil {
			continue
		}
		city, exists := catalog.nodes[*node.ParentCode]
		if !exists || city.Level != GeographyLevelCity || city.Active == nil || !*city.Active || city.ParentCode == nil {
			continue
		}
		region, exists := catalog.nodes[*city.ParentCode]
		if exists && region.Level == GeographyLevelRegion && region.Active != nil && *region.Active {
			regionsWithActiveAreas[*city.ParentCode] = struct{}{}
		}
	}
	// Oman has 11 governorates. For other markets, every active region must
	// still have at least one active area node before a forecast is available.
	expectedRegionCount := 0
	if marketCode == "OM" {
		expectedRegionCount = 11
	}
	if len(activeRegions) == 0 || len(regionsWithActiveAreas) != len(activeRegions) ||
		(expectedRegionCount > 0 && len(activeRegions) != expectedRegionCount) {
		return nil, ErrGeographyCatalogUnavailable
	}
	region, ok := catalog.nodes[regionCode]
	if !ok || region.Level != GeographyLevelRegion || region.Active == nil || !*region.Active {
		return nil, ErrGeographyNodeUnavailable
	}
	if cityCode != "" {
		city, exists := catalog.nodes[cityCode]
		if !exists || city.Level != GeographyLevelCity || city.Active == nil || !*city.Active ||
			city.ParentCode == nil || *city.ParentCode != regionCode {
			return nil, ErrGeographyNodeUnavailable
		}
	}
	if areaCode != "" {
		area, exists := catalog.nodes[areaCode]
		if !exists || area.Level != GeographyLevelArea || area.Active == nil || !*area.Active ||
			area.ParentCode == nil || *area.ParentCode != cityCode {
			return nil, ErrGeographyNodeUnavailable
		}
	}
	return &catalog, nil
}
func optionalForecastTimeValue(value *time.Time) *time.Time {
	if value == nil || value.IsZero() { return nil }
	return value
}

func optionalForecastTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func dispatchForecastSourceFromSupply(snapshot analytics.RegionalProviderSupplySnapshot) DispatchForecastSource {
	generationStatus := ""
	if snapshot.GenerationID != "" {
		generationStatus = "active"
	}
	return DispatchForecastSource{
		GenerationID: snapshot.GenerationID, GenerationStatus: generationStatus, BaselineID: snapshot.BaselineID,
		SourceRevision: snapshot.SourceRevision, CatalogVersion: snapshot.CatalogVersion, CatalogRevision: snapshot.CatalogRevision,
		BaselineAt: optionalForecastTimeValue(snapshot.BaselineAt), SourceHighWatermark: optionalForecastTimeValue(snapshot.SourceHighWatermark),
		ExpectedAreaCount: snapshot.ExpectedAreaCount, ObservedBaselineAreaCount: snapshot.ObservedBaselineAreaCount, Status: snapshot.Status,
		CoverageStatus: snapshot.SourceCoverageStatus, EventTimeWatermark: optionalForecastTime(snapshot.EventTimeWatermark),
		AllowedLatenessSeconds: snapshot.AllowedLatenessSeconds, SourceEventCount: int64(snapshot.SourceEventCount),
		PendingEventCount: snapshot.PendingEventCount, QuarantinedEventCount: int64(snapshot.QuarantinedEventCount),
		UntrustedEventCount: snapshot.UntrustedEventCount, LateEventCount: snapshot.LateEventCount,
		LateIncludedEventCount: snapshot.LateIncludedEventCount, ExcludedEventCount: snapshot.ExcludedEventCount,
		SourceCoverageGapCount: int64(snapshot.SourceCoverageGapCount),
	}
}

func dispatchForecastSourceFromDemand(snapshot analytics.RegionalOrderDemandSnapshot) DispatchForecastSource {
	return DispatchForecastSource{
		GenerationID: snapshot.GenerationID, GenerationStatus: snapshot.GenerationStatus, Status: snapshot.Status,
		CoverageStatus: snapshot.SourceCoverageStatus, EventTimeWatermark: optionalForecastTime(snapshot.EventTimeWatermark),
		AllowedLatenessSeconds: snapshot.AllowedLatenessSeconds, SourceEventCount: snapshot.SourceEventCount,
		PendingEventCount: snapshot.PendingEventCount, QuarantinedEventCount: snapshot.QuarantinedEventCount,
		UntrustedEventCount: snapshot.UntrustedEventCount, LateEventCount: snapshot.LateEventCount,
		LateIncludedEventCount: snapshot.LateIncludedEventCount, ExcludedEventCount: snapshot.ExcludedEventCount,
		MissingRegionalMetadataEventCount: snapshot.MissingRegionalMetadataEventCount,
	}
}

func dispatchForecastUncertainty(snapshot analytics.RegionalOrderDemandSnapshot) DispatchForecastUncertainty {
	result := DispatchForecastUncertainty{DemandSampleSize: snapshot.EligibleOrderCount}
	start := snapshot.ServiceFrom.UTC().Truncate(time.Hour)
	end := snapshot.ServiceTo.UTC()
	if snapshot.ServiceFrom.IsZero() || snapshot.ServiceTo.IsZero() || !end.After(start) {
		result.ConfidenceLevel = "low"
		result.ConfidenceReasons = []string{"invalid_service_horizon"}
		return result
	}
	counts := make(map[time.Time]float64, len(snapshot.DemandBuckets))
	var bucketedDemandCount int64
	for _, bucket := range snapshot.DemandBuckets {
		hour := bucket.ScheduledHour.UTC().Truncate(time.Hour)
		if hour.Before(start) || !hour.Before(end) {
			result.OutOfHorizonBucketCount++
			continue
		}
		bucketedDemandCount += bucket.OrderCount
		counts[hour] += float64(bucket.OrderCount)
	}
	values := make([]float64, 0, int(end.Sub(start)/time.Hour))
	var total float64
	for hour := start; hour.Before(end); hour = hour.Add(time.Hour) {
		value := counts[hour]
		values = append(values, value)
		total += value
	}
	result.HourlyBucketCount = len(values)
	result.BucketedDemandCount = bucketedDemandCount
	if len(values) == 0 {
		result.ConfidenceLevel = "low"
		result.ConfidenceReasons = []string{"insufficient_hourly_demand_buckets"}
		return result
	}
	result.MeanOrdersPerBucket = total / float64(len(values))
	variance := 0.0
	for _, value := range values {
		delta := value - result.MeanOrdersPerBucket
		variance += delta * delta
	}
	variance /= float64(len(values))
	result.StdDevOrdersPerBucket = math.Sqrt(variance)
	if result.MeanOrdersPerBucket > 0 {
		result.CoefficientOfVariation = result.StdDevOrdersPerBucket / result.MeanOrdersPerBucket
	}
	switch {
	case snapshot.EligibleOrderCount < 10 || len(values) < 3:
		result.ConfidenceLevel = "low"
		result.ConfidenceReasons = append(result.ConfidenceReasons, "small_demand_sample")
	case snapshot.EligibleOrderCount < 30:
		result.ConfidenceLevel = "medium"
	default:
		result.ConfidenceLevel = "high"
	}
	if result.CoefficientOfVariation > 1 {
		result.ConfidenceReasons = append(result.ConfidenceReasons, "high_hourly_demand_variability")
		if result.ConfidenceLevel == "high" {
			result.ConfidenceLevel = "medium"
		} else if result.ConfidenceLevel == "medium" {
			result.ConfidenceLevel = "low"
		}
	}
	if snapshot.Status == "corrected" || snapshot.LateIncludedEventCount > 0 {
		result.ConfidenceReasons = append(result.ConfidenceReasons, "late_events_included_in_corrected_projection")
		if result.ConfidenceLevel == "high" {
			result.ConfidenceLevel = "medium"
		} else if result.ConfidenceLevel == "medium" {
			result.ConfidenceLevel = "low"
		}
	}
	sort.Strings(result.ConfidenceReasons)
	return result
}
func unavailableDispatchForecast(input DispatchForecastInput, horizonStart, horizonEnd, observedFrom, observedTo time.Time, reason string) DispatchForecastResult {
	return DispatchForecastResult{
		Status: "unavailable", ReasonCodes: []string{reason}, Cohort: "production",
		MarketCode: input.MarketCode, RegionCode: input.RegionCode, CityCode: input.CityCode, AreaCode: input.AreaCode,
		AsOfDay: input.AsOfDay.Format("2006-01-02"), HorizonDays: input.HorizonDays,
		HorizonStart: horizonStart, HorizonEnd: horizonEnd, ObservedFrom: observedFrom, ObservedTo: observedTo,
		RuleVersion: dispatchForecastRuleVersion, RiskLevel: "unknown",
		ModelLimitations: []string{"This is a scheduled-demand/provider-count pressure heuristic, not a provider-throughput model or calibrated shortage probability.", "The forecast is advisory only and never changes dispatch capacity automatically."},
	}
}

func BuildDispatchSupplyForecast(input DispatchForecastInput, catalogVersion, catalogRevision string, supply analytics.RegionalProviderSupplySnapshot, demand analytics.RegionalOrderDemandSnapshot) DispatchForecastResult {
	result := DispatchForecastResult{
		Status: "incomplete", Cohort: "production", MarketCode: input.MarketCode,
		RegionCode: input.RegionCode, CityCode: input.CityCode, AreaCode: input.AreaCode,
		AsOfDay: input.AsOfDay.Format("2006-01-02"), HorizonDays: input.HorizonDays,
		HorizonStart: demand.ServiceFrom, HorizonEnd: demand.ServiceTo,
		ObservedFrom: demand.ObservedFrom, ObservedTo: demand.ObservedTo,
		SupplySnapshotAt: optionalForecastTime(supply.SnapshotAt), GeographyCatalogVersion: catalogVersion, GeographyCatalogRevision: catalogRevision,
		RuleVersion: dispatchForecastRuleVersion, RiskLevel: "unknown",
		SupplySource: dispatchForecastSourceFromSupply(supply),
		DemandSource: dispatchForecastSourceFromDemand(demand),
		Uncertainty: dispatchForecastUncertainty(demand),
		ModelLimitations: []string{"This is a scheduled-demand/provider-count pressure heuristic, not a provider-throughput model or calibrated shortage probability.", "The forecast is advisory only and never changes dispatch capacity automatically."},
	}
	if supply.Status == "corrected" || supply.LateIncludedEventCount > 0 {
		result.Uncertainty.ConfidenceReasons = append(result.Uncertainty.ConfidenceReasons, "supply_projection_contains_late_events")
		if result.Uncertainty.ConfidenceLevel == "high" {
			result.Uncertainty.ConfidenceLevel = "medium"
		} else if result.Uncertainty.ConfidenceLevel == "medium" {
			result.Uncertainty.ConfidenceLevel = "low"
		}
		sort.Strings(result.Uncertainty.ConfidenceReasons)
	}
	reasons := make([]string, 0, 12)
	if supply.GenerationID == "" || demand.GenerationID == "" {
		reasons = append(reasons, "analytics_generation_unavailable")
	}
	if demand.GenerationStatus != "active" {
		reasons = append(reasons, "demand_generation_not_active")
	}
	if supply.MarketCode != input.MarketCode || demand.MarketCode != input.MarketCode ||
		supply.TrafficClass != "production" || demand.TrafficClass != "production" {
		reasons = append(reasons, "source_scope_mismatch")
	}
	if supply.RegionCode != input.RegionCode || supply.CityCode != input.CityCode || supply.AreaCode != input.AreaCode {
		reasons = append(reasons, "supply_geography_scope_mismatch")
	}
	if supply.SourceCoverageStatus != "attested" || supply.SourceCoverageGapCount > 0 {
		reasons = append(reasons, "supply_coverage_unattested")
	}
	if supply.BaselineID == "" || supply.SourceRevision == "" || supply.CatalogVersion == "" ||
		supply.CatalogRevision == "" || supply.BaselineAt == nil || supply.BaselineAt.IsZero() ||
		supply.SourceHighWatermark == nil || supply.SourceHighWatermark.IsZero() ||
		supply.ExpectedAreaCount <= 0 || supply.ObservedBaselineAreaCount != supply.ExpectedAreaCount {
		reasons = append(reasons, "supply_baseline_provenance_incomplete")
	}
	if supply.CatalogVersion != catalogVersion || supply.CatalogRevision != catalogRevision {
		reasons = append(reasons, "supply_geography_catalog_revision_mismatch")
	}
	if supply.Status != "finalized" && supply.Status != "corrected" {
		reasons = append(reasons, "supply_snapshot_incomplete")
	}
	if supply.SnapshotAt.IsZero() || supply.EventTimeWatermark.IsZero() || supply.EventTimeWatermark.Before(supply.SnapshotAt) {
		reasons = append(reasons, "supply_event_time_watermark_stale")
	}
	if supply.PendingEventCount > 0 || supply.QuarantinedEventCount > 0 || supply.UntrustedEventCount > 0 ||
		supply.LateEventCount > supply.LateIncludedEventCount || supply.ExcludedEventCount > 0 {
		reasons = append(reasons, "supply_source_quality_incomplete")
	}
	if !demand.DataReady || demand.SourceCoverageStatus != "complete" {
		reasons = append(reasons, "demand_projection_not_ready")
	}
	if demand.Status != "finalized" && demand.Status != "corrected" {
		reasons = append(reasons, "demand_snapshot_incomplete")
	}
	if demand.EventTimeCompleteness != "finalized" && demand.EventTimeCompleteness != "corrected" {
		reasons = append(reasons, "demand_event_time_not_final")
	}
	if demand.IngestionBacklogStatus != "clear" {
		reasons = append(reasons, "demand_ingestion_backlog")
	}
	if demand.ObservedTo.IsZero() || demand.EventTimeWatermark.IsZero() || demand.EventTimeWatermark.Before(demand.ObservedTo) {
		reasons = append(reasons, "demand_event_time_watermark_stale")
	}
	if demand.PendingEventCount > 0 || demand.QuarantinedEventCount > 0 || demand.UntrustedEventCount > 0 ||
		demand.LateEventCount > demand.LateIncludedEventCount || demand.ExcludedEventCount > 0 ||
		demand.MissingRegionalMetadataEventCount > 0 {
		reasons = append(reasons, "demand_source_quality_incomplete")
	}
	if demand.EligibleOrderCount <= 0 {
		reasons = append(reasons, "no_eligible_scheduled_demand")
	}
	if result.Uncertainty.BucketedDemandCount != demand.EligibleOrderCount {
		reasons = append(reasons, "demand_bucket_count_mismatch")
	}
	if result.Uncertainty.OutOfHorizonBucketCount > 0 {
		reasons = append(reasons, "demand_bucket_outside_horizon")
	}
	if len(reasons) > 0 {
		sort.Strings(reasons)
		result.ReasonCodes = reasons
		return result
	}
	eligibleOrders := demand.EligibleOrderCount
	verifiedProviders := supply.VerifiedActiveCount
	result.EligibleScheduledOrderCount = &eligibleOrders
	result.VerifiedActiveProviderCount = &verifiedProviders
	if supply.VerifiedActiveCount == 0 {
		result.Status = "ready"
		result.RiskLevel = "high"
		result.ReasonCodes = []string{"zero_verified_provider_supply"}
		result.Uncertainty.ConfidenceReasons = append(result.Uncertainty.ConfidenceReasons, "zero_supply_count")
		sort.Strings(result.Uncertainty.ConfidenceReasons)
		return result
	}
	ratio := float64(demand.EligibleOrderCount) / float64(supply.VerifiedActiveCount)
	result.DemandPerVerifiedActiveProvider = &ratio
	switch {
	case ratio >= 1:
		result.RiskLevel = "high"
	case ratio >= 0.5:
		result.RiskLevel = "elevated"
	default:
		result.RiskLevel = "low"
	}
	result.Status = "ready"
	return result
}

func (s *Store) QueryDispatchSupplyForecast(ctx context.Context, actor Actor, rawInput DispatchForecastInput) (DispatchForecastResult, error) {
	input, err := normalizeDispatchForecastInput(rawInput)
	if err != nil {
		return DispatchForecastResult{}, err
	}
	if actor.Role != RoleOperator || strings.TrimSpace(actor.TenantID) == "" {
		return DispatchForecastResult{}, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return DispatchForecastResult{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionDispatchCapacityManage); err != nil {
		return DispatchForecastResult{}, err
	}
	var enabled bool
	var timezone string
	err = tx.QueryRow(ctx, "SELECT enabled,timezone FROM markets WHERE code=$1", input.MarketCode).Scan(&enabled, &timezone)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !enabled) {
		_ = tx.Rollback(ctx)
		return DispatchForecastResult{}, ErrDispatchForecastMarketUnavailable
	}
	if err != nil {
		return DispatchForecastResult{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return DispatchForecastResult{}, err
	}
	_, end, err := analytics.MarketLocalDayBounds(input.AsOfDay, timezone)
	if err != nil {
		return DispatchForecastResult{}, ErrDispatchForecastMarketUnavailable
	}
	observedStart, _, err := analytics.MarketLocalDayBounds(input.AsOfDay.AddDate(0, 0, -dispatchForecastObservedDays+1), timezone)
	if err != nil {
		return DispatchForecastResult{}, ErrDispatchForecastMarketUnavailable
	}
	horizonEnd, _, err := analytics.MarketLocalDayBounds(input.AsOfDay.AddDate(0, 0, input.HorizonDays+1), timezone)
	if err != nil {
		return DispatchForecastResult{}, ErrDispatchForecastMarketUnavailable
	}
	catalog, catalogErr := validateDispatchForecastGeography(GeographyCatalogDirectory(), input.MarketCode, input.RegionCode, input.CityCode, input.AreaCode)
	if catalogErr != nil {
		reason := "geography_scope_unavailable"
		if errors.Is(catalogErr, ErrGeographyCatalogUnavailable) {
			reason = "geography_catalog_unavailable"
		}
		result := unavailableDispatchForecast(input, end, horizonEnd, observedStart, end, reason)
		result.MarketTimezone = timezone
		return result, nil
	}
	catalogRevision, catalogRevisionErr := providerServiceAreaCatalogRevision(*catalog)
	if catalogRevisionErr != nil {
		result := unavailableDispatchForecast(input, end, horizonEnd, observedStart, end, "geography_catalog_revision_unavailable")
		result.MarketTimezone = timezone
		return result, nil
	}
	supply, err := analytics.QueryRegionalProviderSupplySnapshot(ctx, s.DB, actor.TenantID, input.MarketCode, "production",
		input.RegionCode, input.CityCode, input.AreaCode, input.AsOfDay, timezone)
	if err != nil {
		return DispatchForecastResult{}, err
	}
	demand, err := analytics.QueryRegionalOrderDemandSnapshot(ctx, s.DB, actor.TenantID, analytics.RegionalOrderDemandFilter{
		ObservedFrom: observedStart, ObservedTo: end, ServiceFrom: end, ServiceTo: horizonEnd,
		MarketCode: input.MarketCode, RegionCode: input.RegionCode, CityCode: input.CityCode, AreaCode: input.AreaCode,
	})
	if err != nil {
		return DispatchForecastResult{}, err
	}
	result := BuildDispatchSupplyForecast(input, catalog.CatalogVersion, catalogRevision, supply, demand)
	result.MarketTimezone = timezone
	return result, nil
}
