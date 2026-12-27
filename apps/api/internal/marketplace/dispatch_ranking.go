package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const dispatchRankingPolicyVersion = "weighted_fair_exploration_v1"

var (
	ErrDispatchRankingConfig = errors.New("invalid dispatch ranking configuration")
	ErrDispatchRankingConfigNotFound = errors.New("active dispatch ranking configuration not found")
)

type DispatchRankingConfig struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	MarketCode string `json:"market_code"`
	CategoryID string `json:"category_id"`
	Version int `json:"version"`
	DistanceWeightBps int `json:"distance_weight_bps"`
	SkillFitWeightBps int `json:"skill_fit_weight_bps"`
	QualityWeightBps int `json:"quality_weight_bps"`
	AvailabilityWeightBps int `json:"availability_weight_bps"`
	FairnessWeightBps int `json:"fairness_weight_bps"`
	FairnessLookbackDays int `json:"fairness_lookback_days"`
	ExposureWindowDays int `json:"exposure_window_days"`
	StarvationDays int `json:"starvation_days"`
	MaxOffersPerProvider int `json:"max_offers_per_provider"`
	MaxBookingsPerProvider int `json:"max_bookings_per_provider"`
	MaxConcentrationBps int `json:"max_concentration_bps"`
	ExplorationRateBps int `json:"exploration_rate_bps"`
	MaxExplorationCandidates int `json:"max_exploration_candidates"`
	AvailabilityMaxSlackMinutes int `json:"availability_max_slack_minutes"`
	Status string `json:"status"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
}

type DispatchRankingConfigInput struct {
	MarketCode string `json:"market_code"`
	CategoryID string `json:"category_id"`
	DistanceWeightBps int `json:"distance_weight_bps"`
	SkillFitWeightBps int `json:"skill_fit_weight_bps"`
	QualityWeightBps int `json:"quality_weight_bps"`
	AvailabilityWeightBps int `json:"availability_weight_bps"`
	FairnessWeightBps int `json:"fairness_weight_bps"`
	FairnessLookbackDays int `json:"fairness_lookback_days"`
	ExposureWindowDays int `json:"exposure_window_days"`
	StarvationDays int `json:"starvation_days"`
	MaxOffersPerProvider int `json:"max_offers_per_provider"`
	MaxBookingsPerProvider int `json:"max_bookings_per_provider"`
	MaxConcentrationBps int `json:"max_concentration_bps"`
	ExplorationRateBps int `json:"exploration_rate_bps"`
	MaxExplorationCandidates int `json:"max_exploration_candidates"`
	AvailabilityMaxSlackMinutes int `json:"availability_max_slack_minutes"`
}

func validateDispatchRankingConfig(in DispatchRankingConfigInput) error {
	in.MarketCode = strings.ToUpper(strings.TrimSpace(in.MarketCode))
	in.CategoryID = strings.TrimSpace(in.CategoryID)
	weights := in.DistanceWeightBps + in.SkillFitWeightBps + in.QualityWeightBps +
		in.AvailabilityWeightBps + in.FairnessWeightBps
	if len(in.MarketCode) < 2 || len(in.MarketCode) > 8 || in.CategoryID == "" ||
		in.DistanceWeightBps < 0 || in.DistanceWeightBps > 10000 ||
		in.SkillFitWeightBps < 0 || in.SkillFitWeightBps > 10000 ||
		in.QualityWeightBps < 0 || in.QualityWeightBps > 10000 ||
		in.AvailabilityWeightBps < 0 || in.AvailabilityWeightBps > 10000 ||
		in.FairnessWeightBps < 0 || in.FairnessWeightBps > 10000 ||
		weights != 10000 || in.DistanceWeightBps != 0 || in.SkillFitWeightBps != 0 || in.QualityWeightBps != 0 ||
		in.FairnessLookbackDays < 1 || in.FairnessLookbackDays > 365 ||
		in.ExposureWindowDays < 1 || in.ExposureWindowDays > 365 ||
		in.StarvationDays < 1 || in.StarvationDays > 365 ||
		in.MaxOffersPerProvider < 1 || in.MaxOffersPerProvider > 100 ||
		in.MaxBookingsPerProvider < 1 || in.MaxBookingsPerProvider > 100 ||
		in.MaxConcentrationBps < 1 || in.MaxConcentrationBps > 10000 ||
		in.ExplorationRateBps < 0 || in.ExplorationRateBps > 10000 ||
		in.MaxExplorationCandidates < 0 || in.MaxExplorationCandidates > 10 ||
		in.AvailabilityMaxSlackMinutes < 1 || in.AvailabilityMaxSlackMinutes > 1440 {
		return ErrDispatchRankingConfig
	}
	if (in.ExplorationRateBps == 0) != (in.MaxExplorationCandidates == 0) {
		return ErrDispatchRankingConfig
	}
	return nil
}

func scanDispatchRankingConfig(row pgx.Row) (DispatchRankingConfig,error) {
	var result DispatchRankingConfig
	err:=row.Scan(
		&result.ID,&result.TenantID,&result.MarketCode,&result.CategoryID,&result.Version,
		&result.DistanceWeightBps,&result.SkillFitWeightBps,&result.QualityWeightBps,
		&result.AvailabilityWeightBps,&result.FairnessWeightBps,
		&result.FairnessLookbackDays,&result.ExposureWindowDays,&result.StarvationDays,
		&result.MaxOffersPerProvider,&result.MaxBookingsPerProvider,&result.MaxConcentrationBps,
		&result.ExplorationRateBps,&result.MaxExplorationCandidates,&result.AvailabilityMaxSlackMinutes,
		&result.Status,&result.CreatedByIdentityID,&result.CreatedAt,
	)
	return result,err
}

const dispatchRankingConfigSelect = `
	SELECT id,tenant_id,market_code,category_id,version,
		distance_weight_bps,skill_fit_weight_bps,quality_weight_bps,availability_weight_bps,fairness_weight_bps,
		fairness_lookback_days,exposure_window_days,starvation_days,max_offers_per_provider,max_bookings_per_provider,
		max_concentration_bps,exploration_rate_bps,max_exploration_candidates,availability_max_slack_minutes,
		status,created_by_identity_id,created_at
	FROM dispatch_ranking_configs
`

func getActiveDispatchRankingConfigTx(ctx context.Context,tx pgx.Tx,tenantID,marketCode,categoryID string) (DispatchRankingConfig,error) {
	return scanDispatchRankingConfig(tx.QueryRow(ctx,dispatchRankingConfigSelect+`
		WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3 AND status='active'
	`,tenantID,strings.ToUpper(strings.TrimSpace(marketCode)),strings.TrimSpace(categoryID)))
}

func (s *Store) SetDispatchRankingConfig(ctx context.Context,actor Actor,in DispatchRankingConfigInput) (DispatchRankingConfig,error) {
	if actor.Role!=RoleOperator || actor.SubjectID=="" || actor.TenantID=="" { return DispatchRankingConfig{},ErrForbidden }
	in.MarketCode=strings.ToUpper(strings.TrimSpace(in.MarketCode))
	in.CategoryID=strings.TrimSpace(in.CategoryID)
	if err:=validateDispatchRankingConfig(in);err!=nil { return DispatchRankingConfig{},err }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return DispatchRankingConfig{},err }
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionOrderAssign);err!=nil { return DispatchRankingConfig{},err }
	if _,err=tx.Exec(ctx,`SELECT pg_advisory_xact_lock(hashtextextended($1,0))`,actor.TenantID+"|"+in.MarketCode+"|"+in.CategoryID);err!=nil { return DispatchRankingConfig{},err }
	var enabled bool
	if err=tx.QueryRow(ctx,`
		SELECT m.enabled AND c.enabled FROM markets m CROSS JOIN service_categories c
		WHERE m.code=$1 AND c.id=$2
	`,in.MarketCode,in.CategoryID).Scan(&enabled);err!=nil {
		if errors.Is(err,pgx.ErrNoRows) { return DispatchRankingConfig{},ErrDispatchRankingConfig }
		return DispatchRankingConfig{},err
	}
	if !enabled { return DispatchRankingConfig{},ErrDispatchRankingConfig }
	current,currentErr:=getActiveDispatchRankingConfigTx(ctx,tx,actor.TenantID,in.MarketCode,in.CategoryID)
	if currentErr!=nil && !errors.Is(currentErr,pgx.ErrNoRows) { return DispatchRankingConfig{},currentErr }
	if currentErr==nil {
		auditID,idErr:=newID()
		if idErr!=nil { return DispatchRankingConfig{},idErr }
		snapshot,marshalErr:=json.Marshal(current)
		if marshalErr!=nil { return DispatchRankingConfig{},marshalErr }
		if _,err=tx.Exec(ctx,`
			INSERT INTO dispatch_ranking_config_audit(id,config_id,tenant_id,actor_identity_id,action,version,snapshot)
			VALUES($1,$2,$3,$4,'superseded',$5,$6::jsonb)
		`,auditID,current.ID,actor.TenantID,actor.SubjectID,current.Version,snapshot);err!=nil { return DispatchRankingConfig{},err }
		if _,err=tx.Exec(ctx,`
			UPDATE dispatch_ranking_configs SET status='superseded',superseded_at=now(),superseded_by_identity_id=$2
			WHERE id=$1 AND status='active'
		`,current.ID,actor.SubjectID);err!=nil { return DispatchRankingConfig{},err }
	}
	var version int
	if err=tx.QueryRow(ctx,`
		SELECT COALESCE(MAX(version),0)+1 FROM dispatch_ranking_configs
		WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3
	`,actor.TenantID,in.MarketCode,in.CategoryID).Scan(&version);err!=nil { return DispatchRankingConfig{},err }
	id,err:=newID()
	if err!=nil { return DispatchRankingConfig{},err }
	result,err:=scanDispatchRankingConfig(tx.QueryRow(ctx,`
		INSERT INTO dispatch_ranking_configs(
			id,tenant_id,market_code,category_id,version,distance_weight_bps,skill_fit_weight_bps,
			quality_weight_bps,availability_weight_bps,fairness_weight_bps,fairness_lookback_days,
			exposure_window_days,starvation_days,max_offers_per_provider,max_bookings_per_provider,
			max_concentration_bps,exploration_rate_bps,max_exploration_candidates,availability_max_slack_minutes,
			created_by_identity_id
		) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
		RETURNING id,tenant_id,market_code,category_id,version,distance_weight_bps,skill_fit_weight_bps,
			quality_weight_bps,availability_weight_bps,fairness_weight_bps,fairness_lookback_days,
			exposure_window_days,starvation_days,max_offers_per_provider,max_bookings_per_provider,
			max_concentration_bps,exploration_rate_bps,max_exploration_candidates,availability_max_slack_minutes,
			status,created_by_identity_id,created_at
	`,id,actor.TenantID,in.MarketCode,in.CategoryID,version,in.DistanceWeightBps,in.SkillFitWeightBps,
		in.QualityWeightBps,in.AvailabilityWeightBps,in.FairnessWeightBps,in.FairnessLookbackDays,
		in.ExposureWindowDays,in.StarvationDays,in.MaxOffersPerProvider,in.MaxBookingsPerProvider,
		in.MaxConcentrationBps,in.ExplorationRateBps,in.MaxExplorationCandidates,in.AvailabilityMaxSlackMinutes,
		actor.SubjectID))
	if err!=nil { return DispatchRankingConfig{},err }
	auditID,err:=newID()
	if err!=nil { return DispatchRankingConfig{},err }
	snapshot,err:=json.Marshal(result)
	if err!=nil { return DispatchRankingConfig{},err }
	if _,err=tx.Exec(ctx,`
		INSERT INTO dispatch_ranking_config_audit(id,config_id,tenant_id,actor_identity_id,action,version,snapshot)
		VALUES($1,$2,$3,$4,'created',$5,$6::jsonb)
	`,auditID,result.ID,actor.TenantID,actor.SubjectID,result.Version,snapshot);err!=nil { return DispatchRankingConfig{},err }
	eventID,err:=newID()
	if err!=nil { return DispatchRankingConfig{},err }
	eventPayload,err:=json.Marshal(map[string]any{"ranking_config_id":result.ID,"version":result.Version,"market_code":result.MarketCode,"category_id":result.CategoryID})
	if err!=nil { return DispatchRankingConfig{},err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
		ID:eventID,Type:"dispatch.ranking_config_changed",Version:1,OccurredAt:time.Now().UTC(),
		TenantID:actor.TenantID,Aggregate:outbox.EventAggregate{Type:"dispatch_ranking_config",ID:result.ID},Data:eventPayload,
	});err!=nil { return DispatchRankingConfig{},err }
	if err=tx.Commit(ctx);err!=nil { return DispatchRankingConfig{},err }
	return result,nil
}

func (s *Store) GetActiveDispatchRankingConfig(ctx context.Context,actor Actor,marketCode,categoryID string) (DispatchRankingConfig,error) {
	if actor.Role!=RoleOperator || actor.SubjectID=="" || actor.TenantID=="" { return DispatchRankingConfig{},ErrForbidden }
	marketCode=strings.ToUpper(strings.TrimSpace(marketCode))
	categoryID=strings.TrimSpace(categoryID)
	if len(marketCode)<2 || len(marketCode)>8 || categoryID=="" { return DispatchRankingConfig{},ErrDispatchRankingConfig }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return DispatchRankingConfig{},err }
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionOrderAssign);err!=nil { return DispatchRankingConfig{},err }
	result,err:=getActiveDispatchRankingConfigTx(ctx,tx,actor.TenantID,marketCode,categoryID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchRankingConfig{},ErrDispatchRankingConfigNotFound }
	if err!=nil { return DispatchRankingConfig{},err }
	if err=tx.Commit(ctx);err!=nil { return DispatchRankingConfig{},err }
	return result,nil
}

func (s *Store) GetActiveDispatchRankingConfigForOrder(ctx context.Context,actor Actor,orderID string) (DispatchRankingConfig,error) {
	if actor.Role!=RoleOperator || actor.SubjectID=="" || actor.TenantID=="" || strings.TrimSpace(orderID)=="" { return DispatchRankingConfig{},ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return DispatchRankingConfig{},err }
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionOrderAssign);err!=nil { return DispatchRankingConfig{},err }
	var marketCode,categoryID string
	err=tx.QueryRow(ctx,`
		SELECT o.country_code,m.category_id FROM orders o
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		WHERE o.id=$1 AND o.tenant_id=$2
	`,strings.TrimSpace(orderID),actor.TenantID).Scan(&marketCode,&categoryID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchRankingConfig{},ErrOrderNotFound }
	if err!=nil { return DispatchRankingConfig{},err }
	result,err:=getActiveDispatchRankingConfigTx(ctx,tx,actor.TenantID,marketCode,categoryID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchRankingConfig{},ErrDispatchRankingConfigNotFound }
	if err!=nil { return DispatchRankingConfig{},err }
	if err=tx.Commit(ctx);err!=nil { return DispatchRankingConfig{},err }
	return result,nil
}

func dispatchStarvationPriority(lastOfferAt *time.Time, now time.Time, starvationDays int, starvationHistoryComplete bool) bool {
	if !starvationHistoryComplete { return false }
	if lastOfferAt==nil { return true }
	return now.Sub(*lastOfferAt)>=time.Duration(starvationDays)*24*time.Hour
}

func dispatchExplorationHashBps(orderID,providerID string,version int) int {
	sum:=sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d",orderID,providerID,version)))
	return int(binary.BigEndian.Uint64(sum[:8])%10000)
}

func minInt(a,b int) int { if a<b { return a }; return b }

func rankDispatchCandidatesTx(ctx context.Context,tx pgx.Tx,orderID,tenantID,marketCode,categoryID string,
	startAt,endAt time.Time,candidates []DispatchCandidate,config *DispatchRankingConfig) ([]DispatchCandidate,error) {
	if len(candidates)==0 { return candidates,nil }
	if config==nil {
		sort.Slice(candidates,func(i,j int) bool { return candidates[i].ProviderID<candidates[j].ProviderID })
		for i:=range candidates {
			candidates[i].RankingEvidence=map[string]any{
				"ranking_policy_version":"stable_provider_id_v1","ranking_config_id":nil,"ranking_version":0,
				"score_bps":0,"reason":"no_ranking_configuration",
				"distance":map[string]any{"available":false,"weight_bps":0,"reason":"provider_coordinates_not_modelled"},
				"skill_fit":map[string]any{"available":false,"weight_bps":0,"reason":"verified_skill_is_hard_eligibility_gate_not_rank_signal"},
				"quality":map[string]any{"available":false,"weight_bps":0,"reason":"review_evidence_not_available"},
			}
			candidates[i].RankingVersion=0
			candidates[i].RankingConfigID=nil
		}
		return candidates,nil
	}
	providerIDs:=make([]string,0,len(candidates))
	for _,candidate:=range candidates { providerIDs=append(providerIDs,candidate.ProviderID) }
	now:=time.Now().UTC()

	bookingCounts:=make(map[string]int,len(candidates))
	rows,err:=tx.Query(ctx,`
		SELECT b.provider_id,count(*)::int,max(b.created_at)
		FROM provider_bookings b
		JOIN orders o ON o.id=b.order_id
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		WHERE b.provider_id=ANY($1) AND b.status='booked'
		  AND o.tenant_id=$2 AND o.country_code=$3 AND m.category_id=$4
		  AND b.created_at>=now()-($5::int*interval '1 day')
		GROUP BY b.provider_id
	`,providerIDs,tenantID,strings.ToUpper(strings.TrimSpace(marketCode)),categoryID,config.FairnessLookbackDays)
	if err!=nil { return nil,err }
	for rows.Next() { var id string; var count int; var last *time.Time; if err=rows.Scan(&id,&count,&last);err!=nil { rows.Close();return nil,err }; bookingCounts[id]=count; for i:=range candidates { if candidates[i].ProviderID==id { candidates[i].LastBookingAt=last; break } } }
	if err=rows.Err();err!=nil { rows.Close();return nil,err }; rows.Close()

	starvationHistoryDays := config.StarvationDays
	if config.ExposureWindowDays > starvationHistoryDays {
		starvationHistoryDays = config.ExposureWindowDays
	}

	type exposure struct {
		count int
		last  *time.Time
	}
	exposures := make(map[string]exposure, len(candidates))
	rows, err := tx.Query(ctx, `
		SELECT off.provider_id,
		       count(*) FILTER (
		           WHERE off.offered_at >= now()-($4::int*interval '1 day')
	       )::int,
	       max(off.offered_at)
		FROM dispatch_offers off
		JOIN orders o ON o.id=off.order_id
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		WHERE o.tenant_id=$1 AND o.country_code=$2 AND m.category_id=$3
		  AND off.offered_at >= now()-($5::int*interval '1 day')
		GROUP BY off.provider_id
	`, tenantID, strings.ToUpper(strings.TrimSpace(marketCode)), categoryID,
		config.ExposureWindowDays, starvationHistoryDays)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var count int
		var last *time.Time
		if err = rows.Scan(&id, &count, &last); err != nil {
			rows.Close()
			return nil, err
		}
		exposures[id] = exposure{count: count, last: last}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var totalExposures int
	if err = tx.QueryRow(ctx, `
		SELECT count(*)::int FROM dispatch_offers off
		JOIN orders o ON o.id=off.order_id
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		WHERE o.tenant_id=$1 AND o.country_code=$2 AND m.category_id=$3
		  AND off.offered_at>=now()-($4::int*interval '1 day')
	`, tenantID, strings.ToUpper(strings.TrimSpace(marketCode)), categoryID,
		config.ExposureWindowDays).Scan(&totalExposures); err != nil {
		return nil, err
	}

	var unknownExposureWindow, unknownStarvationWindow bool
	if err = tx.QueryRow(ctx, `
		WITH unknown_legacy_exposure AS (
			SELECT COALESCE(off.decided_at, off.expires_at, off.created_at) AS exposure_upper_bound
			FROM dispatch_offers off
			JOIN orders o ON o.id=off.order_id
			JOIN service_price_versions v ON v.id=o.price_version_id
			JOIN service_price_menus m ON m.id=v.menu_id
			WHERE o.tenant_id=$1 AND o.country_code=$2 AND m.category_id=$3
			  AND off.offered_at IS NULL AND off.status IN ('expired','superseded')
		)
		SELECT
			EXISTS(SELECT 1 FROM unknown_legacy_exposure WHERE exposure_upper_bound>=now()-($4::int*interval '1 day')),
			EXISTS(SELECT 1 FROM unknown_legacy_exposure WHERE exposure_upper_bound>=now()-($5::int*interval '1 day'))
	`, tenantID, strings.ToUpper(strings.TrimSpace(marketCode)), categoryID,
		config.ExposureWindowDays, starvationHistoryDays).Scan(&unknownExposureWindow, &unknownStarvationWindow); err != nil {
		return nil, err
	}
	exposureHistoryComplete := !unknownExposureWindow
	starvationHistoryComplete := !unknownStarvationWindow

	availabilitySlack:=make(map[string]int,len(candidates))
	rows,err=tx.Query(ctx,`
		SELECT provider_id,min(greatest(0,floor(extract(epoch FROM (($1-start_at)+(end_at-$2)))/60)::int))
		FROM provider_availability_windows
		WHERE provider_id=ANY($3) AND window_type='available' AND start_at<=$1 AND end_at>=$2
		GROUP BY provider_id
	`,startAt,endAt,providerIDs)
	if err!=nil { return nil,err }
	for rows.Next() { var id string; var slack int; if err=rows.Scan(&id,&slack);err!=nil { rows.Close();return nil,err }; availabilitySlack[id]=slack }
	if err=rows.Err();err!=nil { rows.Close();return nil,err }; rows.Close()

	type explorationCandidate struct { index int; hash int; providerID string }
	explorationCandidates:=make([]explorationCandidate,0,len(candidates))
	for i:=range candidates {
		candidate:=&candidates[i]
		candidate.RecentBookings=bookingCounts[candidate.ProviderID]
		exposureData:=exposures[candidate.ProviderID]
		candidate.OfferExposureCount=exposureData.count
		candidate.LastOfferAt=exposureData.last
		if last,ok:=availabilitySlack[candidate.ProviderID];ok { value:=last;candidate.AvailabilitySlackMinutes=&value } else { candidate.AvailabilitySlackMinutes=nil }
		starvationPriority := dispatchStarvationPriority(candidate.LastOfferAt, now, config.StarvationDays, starvationHistoryComplete)
		candidate.StarvationPriority=starvationPriority
		hashBps:=dispatchExplorationHashBps(orderID,candidate.ProviderID,config.Version)
		candidate.ExplorationHashBps=hashBps
		if exposureHistoryComplete && config.ExplorationRateBps > 0 && hashBps < config.ExplorationRateBps {
			explorationCandidates=append(explorationCandidates,explorationCandidate{index:i,hash:hashBps,providerID:candidate.ProviderID})
		}

		availabilityScore:=0
		availabilityOK:=candidate.AvailabilitySlackMinutes!=nil
		if availabilityOK { availabilityScore=minInt(10000,*candidate.AvailabilitySlackMinutes*10000/config.AvailabilityMaxSlackMinutes) }
		bookingScore:=10000-minInt(10000,candidate.RecentBookings*10000/config.MaxBookingsPerProvider)
		fairnessScore:=bookingScore
		concentrationBps:=0
		exposureAvailable:=exposureHistoryComplete
		if exposureAvailable {
			offerScore:=10000-minInt(10000,candidate.OfferExposureCount*10000/config.MaxOffersPerProvider)
			fairnessScore=(bookingScore+offerScore)/2
			if totalExposures>0 {
				concentrationBps=candidate.OfferExposureCount*10000/totalExposures
				if concentrationBps>config.MaxConcentrationBps { fairnessScore=0 }
			}
		}
		weightedSum,weightSum:=0,0
		if availabilityOK { weightedSum+=availabilityScore*config.AvailabilityWeightBps;weightSum+=config.AvailabilityWeightBps }
		weightedSum+=fairnessScore*config.FairnessWeightBps
		weightSum+=config.FairnessWeightBps
		if weightSum>0 { candidate.RankingScoreBps=weightedSum/weightSum } else { candidate.RankingScoreBps=0 }
		configID:=config.ID
		candidate.RankingConfigID=&configID
		candidate.RankingVersion=config.Version
		candidate.RankingEvidence=map[string]any{
			"ranking_policy_version":dispatchRankingPolicyVersion,"ranking_config_id":config.ID,"ranking_version":config.Version,
			"computed_at":now,"score_bps":candidate.RankingScoreBps,
			"weights_bps":map[string]int{
				"distance":config.DistanceWeightBps,"skill_fit":config.SkillFitWeightBps,
				"quality":config.QualityWeightBps,"availability":config.AvailabilityWeightBps,"fairness":config.FairnessWeightBps,
			},
			"distance":map[string]any{"available":false,"weight_bps":0,"reason":"provider_coordinates_not_modelled"},
			"quality":map[string]any{"available":false,"weight_bps":0,"reason":"review_evidence_not_available"},
			"skill_fit":map[string]any{"available":false,"weight_bps":0,"reason":"verified_skill_is_hard_eligibility_gate_not_rank_signal"},
			"availability":map[string]any{"available":availabilityOK,"value_bps":availabilityScore,"weight_bps":config.AvailabilityWeightBps,"source":"provider_availability_windows","slack_minutes":candidate.AvailabilitySlackMinutes,"observed_at":now,"missing_reason":func() string { if availabilityOK{return ""};return "availability_window_not_found" }()},
			"fairness":map[string]any{"available":true,"value_bps":fairnessScore,"weight_bps":config.FairnessWeightBps,
				"source":func() string { if exposureAvailable{return "provider_bookings.created_at+dispatch_offers.offered_at"};return "provider_bookings.created_at" }(),"booking_count":candidate.RecentBookings,
				"last_booking_at":candidate.LastBookingAt,"offer_exposure_count":candidate.OfferExposureCount,
				"last_offer_at":candidate.LastOfferAt,"exposure_history_complete":exposureAvailable,
				"starvation_history_complete":starvationHistoryComplete,
				"exposure_missing_reason":func() string { if exposureAvailable{return ""};return "legacy_expired_or_superseded_offer_exposure_unknown" }(),
				"starvation_missing_reason":func() string { if starvationHistoryComplete{return ""};return "legacy_expired_or_superseded_offer_exposure_unknown" }(),
				"concentration_bps":concentrationBps,"max_concentration_bps":config.MaxConcentrationBps,
				"starvation_priority":starvationPriority,"observed_at":now},
			"exploration":map[string]any{"available":exposureHistoryComplete,"missing_reason":func() string { if exposureHistoryComplete{return ""};return "legacy_exposure_history_incomplete" }(),"hash_bps":hashBps,"rate_bps":config.ExplorationRateBps,"selected":false,"max_candidates":config.MaxExplorationCandidates},
		}
	}
	sort.Slice(explorationCandidates,func(i,j int) bool {
		if explorationCandidates[i].hash!=explorationCandidates[j].hash { return explorationCandidates[i].hash<explorationCandidates[j].hash }
		return explorationCandidates[i].providerID<explorationCandidates[j].providerID
	})
	for i:=0;i<len(explorationCandidates) && i<config.MaxExplorationCandidates;i++ {
		candidate:=&candidates[explorationCandidates[i].index]
		candidate.ExplorationSelected=true
		if evidence,ok:=candidate.RankingEvidence["exploration"].(map[string]any);ok { evidence["selected"]=true }
	}
	sort.SliceStable(candidates,func(i,j int) bool {
		left,right:=candidates[i],candidates[j]
		if left.StarvationPriority!=right.StarvationPriority { return left.StarvationPriority }
		if left.ExplorationSelected!=right.ExplorationSelected { return left.ExplorationSelected }
		if left.RankingScoreBps!=right.RankingScoreBps { return left.RankingScoreBps>right.RankingScoreBps }
		if left.OfferExposureCount!=right.OfferExposureCount { return left.OfferExposureCount<right.OfferExposureCount }
		if left.LastOfferAt==nil && right.LastOfferAt!=nil { return true }
		if left.LastOfferAt!=nil && right.LastOfferAt==nil { return false }
		if left.LastOfferAt!=nil && right.LastOfferAt!=nil && !left.LastOfferAt.Equal(*right.LastOfferAt) { return left.LastOfferAt.Before(*right.LastOfferAt) }
		return left.ProviderID<right.ProviderID
	})
	return candidates,nil
}
