package marketplace

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/analytics"
)

func readyAIProductForecastDemand() analytics.RegionalOrderDemandSnapshot {
	observedFrom := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	observedTo := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	serviceTo := observedTo.Add(24 * time.Hour)
	return analytics.RegionalOrderDemandSnapshot{
		TenantID: "tenant-private", GenerationID: "generation-1", GenerationStatus: "active",
		MarketCode: "OM", TrafficClass: "production",
		ObservedFrom: observedFrom, ObservedTo: observedTo,
		ServiceFrom: observedTo, ServiceTo: serviceTo,
		Status: "finalized", SourceCoverageStatus: "complete",
		EventTimeCompleteness: "finalized", IngestionBacklogStatus: "drained",
		EventTimeWatermark: observedTo.Add(time.Hour), EligibleOrderCount: 30,
		DataReady: true,
		DemandBuckets: func() []analytics.RegionalOrderDemandBucket {
			buckets := make([]analytics.RegionalOrderDemandBucket, 0, 24)
			for hour := 0; hour < 24; hour++ {
				count := int64(1)
				if hour >= 18 {
					count = 2
				}
				buckets = append(buckets, analytics.RegionalOrderDemandBucket{
					RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1",
					ScheduledHour: observedTo.Add(time.Duration(hour) * time.Hour), OrderCount: count,
				})
			}
			return buckets
		}(),
	}
}

func TestBuildAIProductForecastBundleExposesOnlyHonestScheduledDemandProxy(t *testing.T) {
	input := AIProductForecastInput{
		DispatchForecastInput: DispatchForecastInput{
			MarketCode: "OM", RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1",
			AsOfDay: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), HorizonDays: 1,
		},
	}
	demand := readyAIProductForecastDemand()
	generatedAt := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	bundle := BuildAIProductForecastBundle(input, "Asia/Muscat", demand.ServiceFrom, demand.ServiceTo, demand.ObservedTo, &demand, "", generatedAt)
	if len(bundle.Forecasts) != 3 {
		t.Fatalf("expected demand, ETA and price forecast contracts, got %#v", bundle.Forecasts)
	}
	demandForecast := bundle.Forecasts[0]
	if demandForecast.ForecastKind != "demand" || demandForecast.Status != "proxy_available" ||
		demandForecast.Estimate == nil || *demandForecast.Estimate != 30 {
		t.Fatalf("expected only the ready scheduled-order demand proxy, got %#v", demandForecast)
	}
	if demandForecast.ModelVersion != aiDemandProxyModelVersion ||
		demandForecast.TrainingVersion != aiDemandProxyTrainingVersion ||
		demandForecast.EvaluationVersion != aiForecastEvaluationVersion ||
		demandForecast.EvaluationStatus != "contract_and_safety_only" {
		t.Fatalf("forecast provenance must not imply a trained or accuracy-validated model: %#v", demandForecast)
	}
	if demandForecast.Confidence == "" || demandForecast.SourceDataWatermark == nil ||
		!demandForecast.GeneratedAt.Equal(generatedAt) {
		t.Fatalf("forecast must expose confidence, watermark and generation time: %#v", demandForecast)
	}
	if bundle.Forecasts[1].ForecastKind != "eta" ||
		bundle.Forecasts[1].Status != "unavailable" ||
		bundle.Forecasts[1].Uncertainty.ConfidenceLevel != "unknown" ||
		len(bundle.Forecasts[1].ReasonCodes) != 1 ||
		bundle.Forecasts[1].ReasonCodes[0] != "arrival_observation_source_unavailable" {
		t.Fatalf("ETA must fail closed without approved arrival facts: %#v", bundle.Forecasts[1])
	}
	if bundle.Forecasts[2].ForecastKind != "price_range" ||
		bundle.Forecasts[2].Status != "unavailable" ||
		bundle.Forecasts[2].Uncertainty.ConfidenceLevel != "unknown" ||
		len(bundle.Forecasts[2].ReasonCodes) != 1 ||
		bundle.Forecasts[2].ReasonCodes[0] != "canonical_price_fact_source_unavailable" {
		t.Fatalf("price forecast must fail closed without canonical price facts: %#v", bundle.Forecasts[2])
	}
}

func TestBuildAIProductForecastBundleFailsClosedForIncompleteAndCategoryDemand(t *testing.T) {
	input := AIProductForecastInput{
		DispatchForecastInput: DispatchForecastInput{
			MarketCode: "OM", RegionCode: "region-1",
			AsOfDay: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), HorizonDays: 1,
		},
	}
	generatedAt := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	demand := readyAIProductForecastDemand()
	demand.PendingEventCount = 1
	bundle := BuildAIProductForecastBundle(input, "Asia/Muscat", demand.ServiceFrom, demand.ServiceTo, demand.ObservedTo, &demand, "", generatedAt)
	if bundle.Forecasts[0].Status != "unavailable" ||
		!containsString(bundle.Forecasts[0].ReasonCodes, "demand_source_quality_incomplete") {
		t.Fatalf("pending ingestion must suppress demand output: %#v", bundle.Forecasts[0])
	}
	input.CategoryCode = "restricted-category"
	demand = readyAIProductForecastDemand()
	bundle = BuildAIProductForecastBundle(input, "Asia/Muscat", demand.ServiceFrom, demand.ServiceTo, demand.ObservedTo, &demand, "", generatedAt)
	if bundle.Forecasts[0].Status != "unavailable" ||
		!containsString(bundle.Forecasts[0].ReasonCodes, "category_source_unavailable") ||
		bundle.Forecasts[0].CategoryScope != "requested_category_unavailable" {
		t.Fatalf("unsupported category filtering must fail closed: %#v", bundle.Forecasts[0])
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestBuildAIProductForecastBundleSuppressesInsufficientDemandSample(t *testing.T) {
	input := AIProductForecastInput{
		DispatchForecastInput: DispatchForecastInput{
			MarketCode: "OM", RegionCode: "region-1",
			AsOfDay: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), HorizonDays: 1,
		},
	}
	demand := readyAIProductForecastDemand()
	demand.EligibleOrderCount = 2
	demand.DemandBuckets = []analytics.RegionalOrderDemandBucket{
		{RegionCode: "region-1", CityCode: "city-1", AreaCode: "area-1", ScheduledHour: demand.ServiceFrom, OrderCount: 2},
	}
	bundle := BuildAIProductForecastBundle(input, "Asia/Muscat", demand.ServiceFrom, demand.ServiceTo, demand.ObservedTo, &demand, "", time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	if bundle.Forecasts[0].Status != "unavailable" ||
		!containsString(bundle.Forecasts[0].ReasonCodes, "insufficient_sample_size_or_high_variability") ||
		bundle.Forecasts[0].Estimate != nil ||
		bundle.Forecasts[0].Uncertainty.DemandSampleSize != 0 ||
		bundle.Forecasts[0].Confidence != "unknown" {
		t.Fatalf("low-confidence sample must not produce an estimate: %#v", bundle.Forecasts[0])
	}
}

func TestParseAIProductForecastQueryRejectsUnknownAndAmbiguousFields(t *testing.T) {
	query := url.Values{
		"market_code": {"OM"},
		"region_code": {"region-1"},
		"as_of_day": {"2026-12-29"},
		"horizon_days": {"3"},
		"category_code": {"cleaning"},
	}
	input, err := parseAIProductForecastQuery(query)
	if err != nil {
		t.Fatalf("valid forecast query rejected: %v", err)
	}
	if input.MarketCode != "OM" || input.RegionCode != "region-1" ||
		input.HorizonDays != 3 || input.CategoryCode != "cleaning" {
		t.Fatalf("forecast query fields were not preserved: %#v", input)
	}
	query["unexpected"] = []string{"value"}
	if _, err = parseAIProductForecastQuery(query); err == nil {
		t.Fatal("unknown query parameters must be rejected")
	}
	delete(query, "unexpected")
	query["category_code"] = []string{"cleaning", "repairs"}
	if _, err = parseAIProductForecastQuery(query); err == nil {
		t.Fatal("ambiguous category filters must be rejected")
	}
	query["category_code"] = []string{""}
	if _, err = parseAIProductForecastQuery(query); err == nil {
		t.Fatal("empty category filters must be rejected")
	}
}

func TestBuildAIProductForecastBundleSuppressesStaleDemandWatermark(t *testing.T) {
	input := AIProductForecastInput{
		DispatchForecastInput: DispatchForecastInput{
			MarketCode: "OM", RegionCode: "region-1",
			AsOfDay: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), HorizonDays: 1,
		},
	}
	demand := readyAIProductForecastDemand()
	demand.EventTimeWatermark = demand.ObservedTo.Add(-time.Hour)
	bundle := BuildAIProductForecastBundle(input, "Asia/Muscat", demand.ServiceFrom, demand.ServiceTo, demand.ObservedTo, &demand, "", time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC))
	if bundle.Forecasts[0].Status != "unavailable" ||
		!containsString(bundle.Forecasts[0].ReasonCodes, "demand_event_time_watermark_stale") ||
		bundle.Forecasts[0].Estimate != nil ||
		bundle.Forecasts[0].Uncertainty.DemandSampleSize != 0 ||
		bundle.Forecasts[0].Confidence != "unknown" {
		t.Fatalf("stale demand watermark must suppress the proxy: %#v", bundle.Forecasts[0])
	}
}

func TestServeAIProductForecastsIsPrivateAndReadOnly(t *testing.T) {
	handler := &Handler{TestMode: true}
	get := httptest.NewRecorder()
	getRequest := httptest.NewRequest(http.MethodGet, aiProductForecastPath, nil)
	handler.ServeHTTP(get, getRequest)
	if get.Code != http.StatusNotFound {
		t.Fatal("forecast route was not handled")
	}
	if get.Code != http.StatusNotFound || get.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("forecast route must remain private and no-store in test mode: status=%d headers=%v", get.Code, get.Header())
	}
	post := httptest.NewRecorder()
	postRequest := httptest.NewRequest(http.MethodPost, aiProductForecastPath, nil)
	handler.ServeHTTP(post, postRequest)
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatal("forecast route did not handle unsupported method")
	}
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("forecast route must be read-only: status=%d allow=%q", post.Code, post.Header().Get("Allow"))
	}
}

func TestServeAIProductForecastsReportsUnavailableStore(t *testing.T) {
	handler := &Handler{}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, aiProductForecastPath, nil)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing forecast store must fail closed with 503, got %d", recorder.Code)
	}
	if recorder.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("forecast errors must not be cached: %v", recorder.Header())
	}
}
