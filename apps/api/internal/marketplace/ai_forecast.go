package marketplace

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/analytics"
)

const (
	aiDemandProxyModelVersion = "scheduled-order-demand-proxy-v1"
	aiDemandProxyTrainingVersion = "not-applicable-deterministic"
	aiForecastEvaluationVersion = "product-scope/v1"
)

var ErrAIProductForecastUnavailable = errors.New("AI product forecast is unavailable")

type AIProductForecastInput struct {
	DispatchForecastInput
	CategoryCode string
}

type AIProductForecast struct {
	ForecastKind string `json:"forecast_kind"`
	MarketCode string `json:"market_code"`
	CategoryCode string `json:"category_code,omitempty"`
	CategoryScope string `json:"category_scope"`
	HorizonDays int `json:"horizon_days"`
	Estimate *float64 `json:"estimate,omitempty"`
	Range *AIProductForecastRange `json:"range,omitempty"`
	Uncertainty DispatchForecastUncertainty `json:"uncertainty"`
	Confidence string `json:"confidence"`
	ModelVersion string `json:"model_version"`
	TrainingVersion string `json:"training_version"`
	EvaluationVersion string `json:"evaluation_version"`
	EvaluationStatus string `json:"evaluation_status"`
	SourceDataWatermark *time.Time `json:"source_data_watermark,omitempty"`
	AsOf time.Time `json:"as_of"`
	GeneratedAt time.Time `json:"generated_at"`
	Status string `json:"status"`
	ReasonCodes []string `json:"reason_codes,omitempty"`
	Limitations []string `json:"limitations"`
}

type AIProductForecastRange struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
}

type AIProductForecastBundle struct {
	MarketCode string `json:"market_code"`
	MarketTimezone string `json:"market_timezone"`
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code,omitempty"`
	AreaCode string `json:"area_code,omitempty"`
	AsOfDay string `json:"as_of_day"`
	HorizonStart time.Time `json:"horizon_start"`
	HorizonEnd time.Time `json:"horizon_end"`
	GeneratedAt time.Time `json:"generated_at"`
	Forecasts []AIProductForecast `json:"forecasts"`
}

func unavailableAIProductForecast(kind string, input AIProductForecastInput, asOf, generatedAt time.Time, reason string) AIProductForecast {
	categoryScope := "all"
	if input.CategoryCode != "" {
		categoryScope = "requested_category_unavailable"
	}
	return AIProductForecast{
		ForecastKind: kind, MarketCode: input.MarketCode, CategoryCode: input.CategoryCode,
		CategoryScope: categoryScope, HorizonDays: input.HorizonDays,
		Uncertainty: DispatchForecastUncertainty{ConfidenceLevel: "unknown"},
		Confidence: "unknown", ModelVersion: "unavailable", TrainingVersion: "not-applicable",
		EvaluationVersion: "not-available", EvaluationStatus: "not-evaluated",
		AsOf: asOf.UTC(), GeneratedAt: generatedAt.UTC(), Status: "unavailable",
		ReasonCodes: []string{reason},
		Limitations: []string{"No estimate or range is emitted when its authoritative source facts or evaluation evidence are unavailable."},
	}
}

// BuildAIProductForecastBundle exposes the existing privacy-safe scheduled-order
// projection as a clearly labelled demand proxy. It is not a calibrated model.
// ETA and price remain unavailable until their independently owned source facts
// and numeric evaluation datasets exist.
func BuildAIProductForecastBundle(input AIProductForecastInput, timezone string, horizonStart, horizonEnd, asOf time.Time, demand *analytics.RegionalOrderDemandSnapshot, demandUnavailableReason string, generatedAt time.Time) AIProductForecastBundle {
	generatedAt = generatedAt.UTC()
	bundle := AIProductForecastBundle{
		MarketCode: input.MarketCode, MarketTimezone: timezone, RegionCode: input.RegionCode,
		CityCode: input.CityCode, AreaCode: input.AreaCode, AsOfDay: input.AsOfDay.Format("2006-01-02"),
		HorizonStart: horizonStart.UTC(), HorizonEnd: horizonEnd.UTC(), GeneratedAt: generatedAt,
		Forecasts: make([]AIProductForecast, 0, 3),
	}

	demandForecast := unavailableAIProductForecast("demand", input, asOf, generatedAt, "demand_projection_unavailable")
	demandForecast.ModelVersion = aiDemandProxyModelVersion
	demandForecast.TrainingVersion = aiDemandProxyTrainingVersion
	demandForecast.EvaluationVersion = aiForecastEvaluationVersion
	demandForecast.EvaluationStatus = "contract_and_safety_only"
	demandForecast.Limitations = []string{
		"Estimate is a privacy-minimized scheduled-order-created proxy, not total customer intent or a calibrated demand prediction.",
		"The deterministic proxy has no trained model; product-scope/v1 evaluates schema and authority boundaries, not numeric forecast accuracy.",
		"Category-specific demand is unavailable because the accepted projection does not expose a category dimension.",
	}
	if demandUnavailableReason != "" {
		demandForecast.ReasonCodes = []string{demandUnavailableReason}
	} else if input.CategoryCode != "" {
		demandForecast.ReasonCodes = []string{"category_source_unavailable"}
	} else if demand == nil {
		demandForecast.ReasonCodes = []string{"demand_projection_unavailable"}
	} else {
		demandForecast.SourceDataWatermark = optionalForecastTime(demand.EventTimeWatermark)
		demandForecast.AsOf = demand.ObservedTo.UTC()
		demandForecast.Uncertainty = dispatchForecastUncertainty(*demand)
		demandForecast.Confidence = demandForecast.Uncertainty.ConfidenceLevel
		reasons := make([]string, 0, 8)
		if demand.GenerationID == "" || demand.GenerationStatus != "active" {
			reasons = append(reasons, "demand_generation_not_active")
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
		if demand.EventTimeWatermark.IsZero() || demand.EventTimeWatermark.Before(demand.ObservedTo) {
			reasons = append(reasons, "demand_event_time_watermark_stale")
		}
		if demand.PendingEventCount > 0 || demand.QuarantinedEventCount > 0 || demand.UntrustedEventCount > 0 ||
			demand.LateEventCount > demand.LateIncludedEventCount || demand.ExcludedEventCount > 0 ||
			demand.MissingRegionalMetadataEventCount > 0 || demand.DuplicateReorderConflictCount > 0 {
			reasons = append(reasons, "demand_source_quality_incomplete")
		}
		if demand.IngestionBacklogStatus != "" && demand.IngestionBacklogStatus != "clear" && demand.IngestionBacklogStatus != "drained" {
			reasons = append(reasons, "demand_ingestion_backlog")
		}
		if demand.EligibleOrderCount <= 0 {
			reasons = append(reasons, "no_eligible_scheduled_demand")
		}
		if demandForecast.Uncertainty.ConfidenceLevel == "low" {
			reasons = append(reasons, "insufficient_sample_size_or_high_variability")
		}
		if demandForecast.Uncertainty.BucketedDemandCount != demand.EligibleOrderCount ||
			demandForecast.Uncertainty.OutOfHorizonBucketCount > 0 {
			reasons = append(reasons, "demand_bucket_integrity_failed")
		}
		if len(reasons) == 0 {
			estimate := float64(demand.EligibleOrderCount)
			demandForecast.Estimate = &estimate
			demandForecast.Status = "proxy_available"
			demandForecast.ReasonCodes = nil
		} else {
			sort.Strings(reasons)
			// Do not expose sub-threshold or incomplete aggregate counts.
			demandForecast.Uncertainty = DispatchForecastUncertainty{ConfidenceLevel: "unknown"}
			demandForecast.Confidence = "unknown"
			demandForecast.ReasonCodes = reasons
		}
	}
	bundle.Forecasts = append(bundle.Forecasts, demandForecast)
	bundle.Forecasts = append(bundle.Forecasts,
		unavailableAIProductForecast("eta", input, asOf, generatedAt, "arrival_observation_source_unavailable"),
		unavailableAIProductForecast("price_range", input, asOf, generatedAt, "canonical_price_fact_source_unavailable"),
	)
	return bundle
}

func (s *Store) QueryAIProductForecasts(ctx context.Context, actor Actor, rawInput AIProductForecastInput) (AIProductForecastBundle, error) {
	input, err := normalizeDispatchForecastInput(rawInput.DispatchForecastInput)
	if err != nil {
		return AIProductForecastBundle{}, err
	}
	rawInput.DispatchForecastInput = input
	rawInput.CategoryCode = strings.TrimSpace(rawInput.CategoryCode)
	if len(rawInput.CategoryCode) > 128 {
		return AIProductForecastBundle{}, ErrDispatchForecastInput
	}
	if actor.Role != RoleOperator || strings.TrimSpace(actor.TenantID) == "" {
		return AIProductForecastBundle{}, ErrForbidden
	}
	if s == nil || s.DB == nil {
		return AIProductForecastBundle{}, ErrAIProductForecastUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return AIProductForecastBundle{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionDispatchCapacityManage); err != nil {
		return AIProductForecastBundle{}, err
	}
	var enabled bool
	var timezone string
	err = tx.QueryRow(ctx, "SELECT enabled,timezone FROM markets WHERE code=$1", input.MarketCode).Scan(&enabled, &timezone)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !enabled) {
		_ = tx.Rollback(ctx)
		return AIProductForecastBundle{}, ErrDispatchForecastMarketUnavailable
	}
	if err != nil {
		return AIProductForecastBundle{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return AIProductForecastBundle{}, err
	}
	_, asOf, err := analytics.MarketLocalDayBounds(input.AsOfDay, timezone)
	if err != nil {
		return AIProductForecastBundle{}, ErrDispatchForecastMarketUnavailable
	}
	observedFrom, _, err := analytics.MarketLocalDayBounds(input.AsOfDay.AddDate(0, 0, -dispatchForecastObservedDays+1), timezone)
	if err != nil {
		return AIProductForecastBundle{}, ErrDispatchForecastMarketUnavailable
	}
	horizonEnd, _, err := analytics.MarketLocalDayBounds(input.AsOfDay.AddDate(0, 0, input.HorizonDays+1), timezone)
	if err != nil {
		return AIProductForecastBundle{}, ErrDispatchForecastMarketUnavailable
	}
	generatedAt := time.Now().UTC()
	catalog, catalogErr := validateDispatchForecastGeography(GeographyCatalogDirectory(), input.MarketCode, input.RegionCode, input.CityCode, input.AreaCode)
	if catalogErr != nil {
		reason := "geography_scope_unavailable"
		if errors.Is(catalogErr, ErrGeographyCatalogUnavailable) {
			reason = "geography_catalog_unavailable"
		}
		return BuildAIProductForecastBundle(rawInput, timezone, asOf, horizonEnd, asOf, nil, reason, generatedAt), nil
	}
	_ = catalog
	demand, err := analytics.QueryRegionalOrderDemandSnapshot(ctx, s.DB, actor.TenantID, analytics.RegionalOrderDemandFilter{
		ObservedFrom: observedFrom, ObservedTo: asOf, ServiceFrom: asOf, ServiceTo: horizonEnd,
		MarketCode: input.MarketCode, RegionCode: input.RegionCode, CityCode: input.CityCode, AreaCode: input.AreaCode,
	})
	if err != nil {
		return AIProductForecastBundle{}, err
	}
	return BuildAIProductForecastBundle(rawInput, timezone, asOf, horizonEnd, asOf, &demand, "", generatedAt), nil
}
