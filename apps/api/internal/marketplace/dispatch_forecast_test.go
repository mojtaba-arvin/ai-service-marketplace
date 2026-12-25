package marketplace

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/analytics"
)

func TestNormalizeDispatchForecastInput(t *testing.T) {
	valid := DispatchForecastInput{
		MarketCode: " om ", RegionCode: " region-1 ", CityCode: " city-1 ", AreaCode: " area-1 ",
		AsOfDay: time.Date(2026, 12, 25, 18, 30, 0, 0, time.FixedZone("local", 4*60*60)),
		HorizonDays: 7,
	}
	got, err := normalizeDispatchForecastInput(valid)
	if err != nil {
		t.Fatalf("valid forecast input rejected: %v", err)
	}
	if got.MarketCode != "OM" || got.RegionCode != "region-1" || got.CityCode != "city-1" || got.AreaCode != "area-1" {
		t.Fatalf("input was not normalized: %#v", got)
	}
	if got.AsOfDay.Format("2006-01-02") != "2026-12-25" || got.AsOfDay.Location() != time.UTC {
		t.Fatalf("as_of_day must be normalized as a UTC date: %v", got.AsOfDay)
	}
	invalid := []DispatchForecastInput{
		{MarketCode: "bad market", RegionCode: "r", AsOfDay: valid.AsOfDay, HorizonDays: 1},
		{MarketCode: "OM", AsOfDay: valid.AsOfDay, HorizonDays: 1},
		{MarketCode: "OM", RegionCode: "r", AreaCode: "a", AsOfDay: valid.AsOfDay, HorizonDays: 1},
		{MarketCode: "OM", RegionCode: "r", CityCode: "c", AsOfDay: valid.AsOfDay, HorizonDays: 0},
		{MarketCode: "OM", RegionCode: "r", CityCode: "c", AsOfDay: valid.AsOfDay, HorizonDays: 8},
		{MarketCode: "OM", RegionCode: "r", AsOfDay: time.Time{}, HorizonDays: 1},
	}
	for i, input := range invalid {
		if _, err := normalizeDispatchForecastInput(input); !errors.Is(err, ErrDispatchForecastInput) {
			t.Errorf("invalid input %d should fail closed, got %v", i, err)
		}
	}
}

func TestParseDispatchForecastQuery(t *testing.T) {
	query := url.Values{
		"market_code": {"om"}, "region_code": {"region-1"},
		"as_of_day": {"2026-12-25"}, "horizon_days": {"3"},
	}
	got, err := parseDispatchForecastQuery(query)
	if err != nil {
		t.Fatalf("valid query rejected: %v", err)
	}
	if got.MarketCode != "OM" || got.HorizonDays != 3 || got.AsOfDay.Format("2006-01-02") != "2026-12-25" {
		t.Fatalf("unexpected parsed query: %#v", got)
	}
	invalid := []url.Values{
		{"market_code": {"OM", "AE"}, "region_code": {"r"}, "as_of_day": {"2026-12-25"}, "horizon_days": {"1"}},
		{"market_code": {"OM"}, "region_code": {"r"}, "as_of_day": {"2026-12-25"}, "horizon_days": {"1"}, "traffic_class": {"demo"}},
		{"market_code": {"OM"}, "region_code": {"r"}, "as_of_day": {"not-a-date"}, "horizon_days": {"1"}},
		{"market_code": {"OM"}, "region_code": {"r"}, "as_of_day": {"2026-12-25"}, "horizon_days": {"1.5"}},
	}
	for i, values := range invalid {
		if _, err := parseDispatchForecastQuery(values); !errors.Is(err, ErrDispatchForecastInput) {
			t.Errorf("invalid query %d should fail closed, got %v", i, err)
		}
	}
}

func writeDispatchForecastCatalog(t *testing.T, directory string, withArea bool) {
	t.Helper()
	nodes := make([]map[string]any, 0, 33)
	for i := 1; i <= 11; i++ {
		regionCode := fmt.Sprintf("region-%d", i)
		cityCode := fmt.Sprintf("city-%d", i)
		nodes = append(nodes, map[string]any{
			"code": regionCode, "level": "region", "active": true, "sort_order": i,
			"labels": map[string]string{"en": fmt.Sprintf("Region %d", i)},
		})
		nodes = append(nodes, map[string]any{
			"code": cityCode, "parent_code": regionCode, "level": "city", "active": true, "sort_order": i,
			"labels": map[string]string{"en": fmt.Sprintf("City %d", i)},
		})
		if withArea {
			nodes = append(nodes, map[string]any{
				"code": fmt.Sprintf("area-%d", i), "parent_code": cityCode, "level": "area", "active": true, "sort_order": i,
				"labels": map[string]string{"en": fmt.Sprintf("Area %d", i)},
			})
		}
	}
	raw, err := json.Marshal(map[string]any{
		"market_code": "OM", "catalog_version": "om-test-v1",
		"default_locale": "en", "supported_locales": []string{"en"}, "nodes": nodes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, "OM.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestValidateDispatchForecastGeographyRequiresNationwideAreaLevel(t *testing.T) {
	dir := t.TempDir()
	writeDispatchForecastCatalog(t, dir, true)
	catalog, err := validateDispatchForecastGeography(dir, "OM", "region-1", "city-1", "area-1")
	if err != nil || catalog.CatalogVersion != "om-test-v1" {
		t.Fatalf("valid area hierarchy rejected: catalog=%#v err=%v", catalog, err)
	}
	if _, err = validateDispatchForecastGeography(dir, "OM", "region-1", "city-1", "missing-area"); !errors.Is(err, ErrGeographyNodeUnavailable) {
		t.Fatalf("unknown area must be unavailable, got %v", err)
	}
	writeDispatchForecastCatalog(t, dir, false)
	if _, err = validateDispatchForecastGeography(dir, "OM", "region-1", "city-1", ""); !errors.Is(err, ErrGeographyCatalogUnavailable) {
		t.Fatalf("catalog without active area nodes must be unavailable, got %v", err)
	}
}

func readyDispatchForecastSupply() analytics.RegionalProviderSupplySnapshot {
	baselineAt := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	sourceHighWatermark := time.Date(2026, 12, 25, 19, 30, 0, 0, time.UTC)
	return analytics.RegionalProviderSupplySnapshot{
		TenantID: "tenant-a", GenerationID: "generation-1", MarketCode: "OM", TrafficClass: "production",
		RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1", ScopeLevel: "area",
		SnapshotAt: time.Date(2026, 12, 25, 19, 59, 59, 999999999, time.UTC),
		SourceCoverageStatus: "attested", BaselineID: "baseline-1", SourceRevision: "source-revision-1",
		CatalogVersion: "om-test-v1", CatalogRevision: "catalog-revision-1", BaselineAt: &baselineAt,
		SourceHighWatermark: &sourceHighWatermark, ExpectedAreaCount: 11, ObservedBaselineAreaCount: 11,
		VerifiedActiveCount: 10, SourceEventCount: 20,
		SourceCoverageGapCount: 0, PendingEventCount: 0, QuarantinedEventCount: 0,
		UntrustedEventCount: 0, LateEventCount: 0, LateIncludedEventCount: 0, ExcludedEventCount: 0,
		EventTimeWatermark: time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC), AllowedLatenessSeconds: 3600,
		Status: "finalized",
	}
}

func readyDispatchForecastDemand(count int64, bucketCounts ...int64) analytics.RegionalOrderDemandSnapshot {
	serviceFrom := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	buckets := make([]analytics.RegionalOrderDemandBucket, 0, len(bucketCounts))
	for i, bucketCount := range bucketCounts {
		buckets = append(buckets, analytics.RegionalOrderDemandBucket{
			RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1",
			ScheduledHour: serviceFrom.Add(time.Duration(i) * time.Hour), OrderCount: bucketCount,
		})
	}
	return analytics.RegionalOrderDemandSnapshot{
		TenantID: "tenant-a", GenerationID: "generation-1", GenerationStatus: "active",
		MarketCode: "OM", TrafficClass: "production",
		ObservedFrom: time.Date(2026, 11, 26, 20, 0, 0, 0, time.UTC),
		ObservedTo: time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC),
		ServiceFrom: serviceFrom,
		ServiceTo: serviceFrom.Add(72 * time.Hour),
		Status: "finalized", SourceCoverageStatus: "complete", EventTimeCompleteness: "finalized",
		IngestionBacklogStatus: "clear", EventTimeWatermark: time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC),
		AllowedLatenessSeconds: 3600, SourceEventCount: count, EligibleOrderCount: count,
		DataReady: true, DemandBuckets: buckets,
	}
}

func baseDispatchForecastInput() DispatchForecastInput {
	return DispatchForecastInput{
		MarketCode: "OM", RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1",
		AsOfDay: time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), HorizonDays: 3,
	}
}

func TestBuildDispatchSupplyForecastRiskBandsAndProvenance(t *testing.T) {
	tests := []struct {
		name string
		demand int64
		wantRisk string
		wantRatio float64
	}{
		{name: "high", demand: 10, wantRisk: "high", wantRatio: 1},
		{name: "elevated", demand: 5, wantRisk: "elevated", wantRatio: 0.5},
		{name: "low", demand: 4, wantRisk: "low", wantRatio: 0.4},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			supply := readyDispatchForecastSupply()
			demand := readyDispatchForecastDemand(test.demand, test.demand/3, test.demand/3, test.demand-test.demand/3-test.demand/3)
			result := BuildDispatchSupplyForecast(baseDispatchForecastInput(), "om-test-v1", "catalog-revision-1", supply, demand)
			if result.Status != "ready" || result.RiskLevel != test.wantRisk {
				t.Fatalf("unexpected forecast: %#v", result)
			}
			if result.DemandPerVerifiedActiveProvider == nil || *result.DemandPerVerifiedActiveProvider != test.wantRatio {
				t.Fatalf("unexpected demand/supply ratio: %#v", result.DemandPerVerifiedActiveProvider)
			}
			if result.RuleVersion != dispatchForecastRuleVersion || result.Cohort != "production" ||
				result.SupplySource.GenerationID != "generation-1" || result.DemandSource.GenerationID != "generation-1" ||
				result.SupplySource.GenerationStatus != "active" || result.DemandSource.GenerationStatus != "active" ||
				result.GeographyCatalogVersion != "om-test-v1" || result.GeographyCatalogRevision != "catalog-revision-1" {
				t.Fatalf("forecast provenance is incomplete: %#v", result)
			}
			if result.HorizonStart.IsZero() || result.HorizonEnd.IsZero() || result.ObservedFrom.IsZero() || result.ObservedTo.IsZero() {
				t.Fatalf("forecast windows must be explicit: %#v", result)
			}
		})
	}
}

func TestBuildDispatchSupplyForecastPreservesIndependentGenerations(t *testing.T) {
	supply := readyDispatchForecastSupply()
	demand := readyDispatchForecastDemand(12, 4, 4, 4)
	demand.GenerationID = "order-demand-generation-7"
	result := BuildDispatchSupplyForecast(baseDispatchForecastInput(), "om-test-v1", "catalog-revision-1", supply, demand)
	if result.Status != "ready" {
		t.Fatalf("independent active projection generations should be usable: %#v", result)
	}
	if result.SupplySource.GenerationID != "generation-1" || result.DemandSource.GenerationID != "order-demand-generation-7" {
		t.Fatalf("both projection generation identifiers must be preserved: %#v", result)
	}
}

func TestBuildDispatchSupplyForecastZeroSupplyAndFailClosedSources(t *testing.T) {
	supply := readyDispatchForecastSupply()
	demand := readyDispatchForecastDemand(4, 1, 1, 2)
	supply.VerifiedActiveCount = 0
	result := BuildDispatchSupplyForecast(baseDispatchForecastInput(), "om-test-v1", "catalog-revision-1", supply, demand)
	if result.Status != "ready" || result.RiskLevel != "high" || result.DemandPerVerifiedActiveProvider != nil || result.VerifiedActiveProviderCount == nil || *result.VerifiedActiveProviderCount != 0 || result.EligibleScheduledOrderCount == nil || *result.EligibleScheduledOrderCount != 4 {
		t.Fatalf("positive demand with zero verified supply must be high risk without an infinite ratio: %#v", result)
	}

	tests := []struct {
		name string
		mutateSupply func(*analytics.RegionalProviderSupplySnapshot)
		mutateDemand func(*analytics.RegionalOrderDemandSnapshot)
		wantReason string
	}{
		{name: "unattested supply", mutateSupply: func(s *analytics.RegionalProviderSupplySnapshot) { s.SourceCoverageStatus = "unattested" }, wantReason: "supply_coverage_unattested"},
		{name: "supply gap", mutateSupply: func(s *analytics.RegionalProviderSupplySnapshot) { s.SourceCoverageGapCount = 1 }, wantReason: "supply_coverage_unattested"},
		{name: "missing baseline provenance", mutateSupply: func(s *analytics.RegionalProviderSupplySnapshot) { s.BaselineID = "" }, wantReason: "supply_baseline_provenance_incomplete"},
		{name: "baseline area count mismatch", mutateSupply: func(s *analytics.RegionalProviderSupplySnapshot) { s.ObservedBaselineAreaCount = 10 }, wantReason: "supply_baseline_provenance_incomplete"},
		{name: "catalog revision mismatch", mutateSupply: func(s *analytics.RegionalProviderSupplySnapshot) { s.CatalogRevision = "old-catalog-revision" }, wantReason: "supply_geography_catalog_revision_mismatch"},
		{name: "demand not ready", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.DataReady = false }, wantReason: "demand_projection_not_ready"},
		{name: "inactive demand generation", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.GenerationStatus = "superseded" }, wantReason: "demand_generation_not_active"},
		{name: "missing geography", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.MissingRegionalMetadataEventCount = 1 }, wantReason: "demand_source_quality_incomplete"},
		{name: "pending events", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.PendingEventCount = 1 }, wantReason: "demand_source_quality_incomplete"},
		{name: "late event excluded", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.LateEventCount = 1 }, wantReason: "demand_source_quality_incomplete"},
		{name: "stale supply watermark", mutateSupply: func(s *analytics.RegionalProviderSupplySnapshot) { s.EventTimeWatermark = time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC) }, wantReason: "supply_event_time_watermark_stale"},
		{name: "stale demand watermark", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.EventTimeWatermark = time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC) }, wantReason: "demand_event_time_watermark_stale"},
		{name: "demand backlog", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.IngestionBacklogStatus = "backlogged" }, wantReason: "demand_ingestion_backlog"},
		{name: "demand event time incomplete", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.EventTimeCompleteness = "immature" }, wantReason: "demand_event_time_not_final"},
		{name: "bucket count mismatch", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.DemandBuckets[0].OrderCount++ }, wantReason: "demand_bucket_count_mismatch"},
		{name: "bucket outside horizon", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.DemandBuckets[0].ScheduledHour = d.ServiceTo.Add(time.Hour) }, wantReason: "demand_bucket_outside_horizon"},
		{name: "empty demand", mutateDemand: func(d *analytics.RegionalOrderDemandSnapshot) { d.EligibleOrderCount = 0; d.DataReady = false }, wantReason: "demand_projection_not_ready"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			currentSupply := readyDispatchForecastSupply()
			currentDemand := readyDispatchForecastDemand(4, 1, 1, 2)
			if test.mutateSupply != nil { test.mutateSupply(&currentSupply) }
			if test.mutateDemand != nil { test.mutateDemand(&currentDemand) }
			got := BuildDispatchSupplyForecast(baseDispatchForecastInput(), "om-test-v1", "catalog-revision-1", currentSupply, currentDemand)
			if got.Status != "incomplete" || got.DemandPerVerifiedActiveProvider != nil || got.EligibleScheduledOrderCount != nil || got.VerifiedActiveProviderCount != nil {
				t.Fatalf("incomplete inputs must not produce a numeric forecast: %#v", got)
			}
			found := false
			for _, reason := range got.ReasonCodes { if reason == test.wantReason { found = true } }
			if !found { t.Fatalf("reason %q missing from %#v", test.wantReason, got.ReasonCodes) }
		})
	}
}

func TestCorrectedSupplyProjectionDowngradesForecastConfidence(t *testing.T) {
	supply := readyDispatchForecastSupply()
	supply.Status = "corrected"
	supply.LateEventCount = 1
	supply.LateIncludedEventCount = 1
	demand := readyDispatchForecastDemand(45, 15, 15, 15)
	demand.ServiceTo = demand.ServiceFrom.Add(3 * time.Hour)
	result := BuildDispatchSupplyForecast(baseDispatchForecastInput(), "om-test-v1", "catalog-revision-1", supply, demand)
	if result.Status != "ready" || result.Uncertainty.ConfidenceLevel != "medium" {
		t.Fatalf("corrected supply must downgrade confidence without hiding a ready result: %#v", result)
	}
	found := false
	for _, reason := range result.Uncertainty.ConfidenceReasons {
		if reason == "supply_projection_contains_late_events" { found = true }
	}
	if !found { t.Fatalf("supply correction reason missing: %#v", result.Uncertainty.ConfidenceReasons) }
}

func TestDispatchForecastConfidenceReflectsSampleAndVariability(t *testing.T) {
	lowDemand := readyDispatchForecastDemand(6, 2, 2, 2)
	mediumDemand := readyDispatchForecastDemand(18, 6, 6, 6)
	highDemand := readyDispatchForecastDemand(45, 15, 15, 15)
	variableDemand := readyDispatchForecastDemand(40, 30, 1, 1, 8)
	lowDemand.ServiceTo = lowDemand.ServiceFrom.Add(3 * time.Hour)
	mediumDemand.ServiceTo = mediumDemand.ServiceFrom.Add(3 * time.Hour)
	highDemand.ServiceTo = highDemand.ServiceFrom.Add(3 * time.Hour)
	variableDemand.ServiceTo = variableDemand.ServiceFrom.Add(4 * time.Hour)
	low := dispatchForecastUncertainty(lowDemand)
	medium := dispatchForecastUncertainty(mediumDemand)
	high := dispatchForecastUncertainty(highDemand)
	variable := dispatchForecastUncertainty(variableDemand)
	if low.ConfidenceLevel != "low" || medium.ConfidenceLevel != "medium" || high.ConfidenceLevel != "high" {
		t.Fatalf("unexpected sample confidence levels: low=%#v medium=%#v high=%#v", low, medium, high)
	}
	if variable.CoefficientOfVariation <= 1 || variable.ConfidenceLevel != "medium" {
		t.Fatalf("high variability must downgrade confidence: %#v", variable)
	}
}
