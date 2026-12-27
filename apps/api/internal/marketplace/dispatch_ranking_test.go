package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func validDispatchRankingConfigInput() DispatchRankingConfigInput {
	return DispatchRankingConfigInput{
		MarketCode: "OM", CategoryID: "home-cleaning",
		SkillFitWeightBps: 0, AvailabilityWeightBps: 0, FairnessWeightBps: 10000,
		FairnessLookbackDays: 30, ExposureWindowDays: 30, StarvationDays: 14,
		MaxOffersPerProvider: 10, MaxBookingsPerProvider: 10, MaxConcentrationBps: 8000,
		ExplorationRateBps: 0, MaxExplorationCandidates: 0, AvailabilityMaxSlackMinutes: 60,
	}
}

func TestValidateDispatchRankingConfig(t *testing.T) {
	if err := validateDispatchRankingConfig(validDispatchRankingConfigInput()); err != nil {
		t.Fatalf("valid explicit ranking config rejected: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*DispatchRankingConfigInput)
	}{
		{"empty market", func(in *DispatchRankingConfigInput) { in.MarketCode = " " }},
		{"empty category", func(in *DispatchRankingConfigInput) { in.CategoryID = " " }},
		{"distance signal without source", func(in *DispatchRankingConfigInput) { in.DistanceWeightBps = 1; in.FairnessWeightBps-- }},
		{"skill fit is only a hard eligibility gate", func(in *DispatchRankingConfigInput) { in.SkillFitWeightBps = 1; in.FairnessWeightBps-- }},
		{"quality signal without source", func(in *DispatchRankingConfigInput) { in.QualityWeightBps = 1; in.FairnessWeightBps-- }},
		{"weights do not sum to ten thousand", func(in *DispatchRankingConfigInput) { in.FairnessWeightBps-- }},
		{"negative weight", func(in *DispatchRankingConfigInput) { in.SkillFitWeightBps = -1 }},
		{"lookback out of range", func(in *DispatchRankingConfigInput) { in.FairnessLookbackDays = 366 }},
		{"exposure window out of range", func(in *DispatchRankingConfigInput) { in.ExposureWindowDays = 0 }},
		{"starvation threshold out of range", func(in *DispatchRankingConfigInput) { in.StarvationDays = 0 }},
		{"offer cap out of range", func(in *DispatchRankingConfigInput) { in.MaxOffersPerProvider = 101 }},
		{"booking cap out of range", func(in *DispatchRankingConfigInput) { in.MaxBookingsPerProvider = 0 }},
		{"concentration out of range", func(in *DispatchRankingConfigInput) { in.MaxConcentrationBps = 10001 }},
		{"exploration rate without candidate cap", func(in *DispatchRankingConfigInput) { in.ExplorationRateBps = 100; in.MaxExplorationCandidates = 0 }},
		{"candidate cap without exploration rate", func(in *DispatchRankingConfigInput) { in.MaxExplorationCandidates = 1 }},
		{"exploration candidate cap too large", func(in *DispatchRankingConfigInput) { in.ExplorationRateBps = 100; in.MaxExplorationCandidates = 11 }},
		{"availability slack out of range", func(in *DispatchRankingConfigInput) { in.AvailabilityMaxSlackMinutes = 1441 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validDispatchRankingConfigInput()
			tt.mutate(&input)
			if err := validateDispatchRankingConfig(input); !errors.Is(err, ErrDispatchRankingConfig) {
				t.Fatalf("invalid config must fail closed with ErrDispatchRankingConfig, got %v", err)
			}
		})
	}
}

func TestDispatchExplorationHashIsDeterministicAndBounded(t *testing.T) {
	first := dispatchExplorationHashBps("order-1", "provider-1", 3)
	if first < 0 || first >= 10000 {
		t.Fatalf("exploration hash outside basis-point range: %d", first)
	}
	if got := dispatchExplorationHashBps("order-1", "provider-1", 3); got != first {
		t.Fatalf("same order/provider/policy version must yield a stable hash: %d != %d", got, first)
	}
	if got := dispatchExplorationHashBps("order-1", "provider-1", 4); got == first {
		t.Fatal("a new policy version must change the deterministic exploration input")
	}
}

func TestRankDispatchCandidatesWithoutConfigFailsClosedToStableOrder(t *testing.T) {
	candidates := []DispatchCandidate{{ProviderID: "provider-z"}, {ProviderID: "provider-a"}, {ProviderID: "provider-m"}}
	got, err := rankDispatchCandidatesTx(context.Background(), nil, "order-1", "tenant-1", "OM", "category-1", 
		time.Time{}, time.Time{}, candidates, nil)
	if err != nil {
		t.Fatalf("no-config fallback must remain available: %v", err)
	}
	if len(got) != 3 || got[0].ProviderID != "provider-a" || got[1].ProviderID != "provider-m" || got[2].ProviderID != "provider-z" {
		t.Fatalf("no-config fallback must use deterministic provider ID order: %#v", got)
	}
	for _, candidate := range got {
		if candidate.RankingVersion != 0 || candidate.RankingConfigID != nil ||
			candidate.RankingEvidence["reason"] != "no_ranking_configuration" {
			t.Fatalf("no-config fallback must not claim configured ranking evidence: %#v", candidate)
		}
	}
}

func TestDispatchRankingConfigInputDecodesSnakeCaseJSON(t *testing.T) {
	var input DispatchRankingConfigInput
	payload := []byte(`{"market_code":"OM","category_id":"home-cleaning","skill_fit_weight_bps":0,"availability_weight_bps":2500,"fairness_weight_bps":7500,"fairness_lookback_days":30,"exposure_window_days":30,"starvation_days":14,"max_offers_per_provider":10,"max_bookings_per_provider":10,"max_concentration_bps":8000,"exploration_rate_bps":100,"max_exploration_candidates":2,"availability_max_slack_minutes":60}`)
	if err := json.Unmarshal(payload, &input); err != nil {
		t.Fatalf("decode public ranking config contract: %v", err)
	}
	if input.MarketCode != "OM" || input.CategoryID != "home-cleaning" ||
		input.SkillFitWeightBps != 0 || input.AvailabilityWeightBps != 2500 ||
		input.FairnessWeightBps != 7500 || input.MaxExplorationCandidates != 2 {
		t.Fatalf("snake_case API fields were not mapped to the input: %#v", input)
	}
	if err := validateDispatchRankingConfig(input); err != nil {
		t.Fatalf("decoded public ranking config should satisfy validation: %v", err)
	}
}

func TestDispatchStarvationPriorityRequiresCompleteExposureHistory(t *testing.T) {
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	oldOffer := now.Add(-48 * time.Hour)
	recentOffer := now.Add(-2 * time.Hour)
	outsideExposureWindowButNotStarved := now.Add(-45 * 24 * time.Hour)
	tests := []struct {
		name           string
		lastOfferAt    *time.Time
		complete       bool
		starvationDays int
		want           bool
	}{
		{name: "never exposed with complete history", lastOfferAt: nil, complete: true, starvationDays: 1, want: true},
		{name: "old exposure with complete history", lastOfferAt: &oldOffer, complete: true, starvationDays: 1, want: true},
		{name: "recent exposure", lastOfferAt: &recentOffer, complete: true, starvationDays: 1, want: false},
		{name: "unknown legacy exposure disables inference for never exposed", lastOfferAt: nil, complete: false, starvationDays: 1, want: false},
		{name: "unknown legacy exposure disables inference for old exposure", lastOfferAt: &oldOffer, complete: false, starvationDays: 1, want: false},
		{name: "last offer outside exposure count window but within starvation threshold", lastOfferAt: &outsideExposureWindowButNotStarved, complete: true, starvationDays: 60, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := dispatchStarvationPriority(tt.lastOfferAt, now, tt.starvationDays, tt.complete); got != tt.want {
				t.Fatalf("dispatchStarvationPriority() = %v, want %v", got, tt.want)
			}
		})
	}
}
