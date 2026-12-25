package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type providerSupplySnapshotDB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

var providerSupplyOccurredAtPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$`)

var geographyNodeCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

var providerSupplyEventTypes = []string{
	"provider.verified",
	"provider.activated",
	"provider.deactivated",
	"provider.revoked",
}

// MarketLocalDayBounds resolves a calendar date with the persisted IANA market
// timezone. The returned interval is [start,end), so DST days may be 23 or 25
// hours. Callers must obtain marketTimezone from persisted market configuration.
func MarketLocalDayBounds(day time.Time, marketTimezone string) (time.Time, time.Time, error) {
	marketTimezone = strings.TrimSpace(marketTimezone)
	if day.IsZero() || marketTimezone == "" {
		return time.Time{}, time.Time{}, ErrProviderSupplySnapshotInput
	}
	location, err := time.LoadLocation(marketTimezone)
	if err != nil {
		return time.Time{}, time.Time{}, ErrProviderSupplySnapshotInput
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, location)
	end := start.AddDate(0, 0, 1)
	return start.UTC(), end.UTC(), nil
}

var regionalProviderSupplyEventTypes=[]string{"provider.verified","provider.activated","provider.deactivated","provider.revoked","provider.service_area_changed","provider.service_area_baseline","provider.service_area_coverage_attested"}

func QueryRegionalProviderSupplySnapshot(ctx context.Context,db providerSupplySnapshotDB,
	tenantID,marketCode,trafficClass,regionCode,cityCode,areaCode string,day time.Time,marketTimezone string,
)(RegionalProviderSupplySnapshot,error){
	tenantID,marketCode,trafficClass=strings.TrimSpace(tenantID),strings.TrimSpace(marketCode),strings.TrimSpace(trafficClass)
	regionCode,cityCode,areaCode=strings.TrimSpace(regionCode),strings.TrimSpace(cityCode),strings.TrimSpace(areaCode)
	_,periodEnd,err:=MarketLocalDayBounds(day,marketTimezone);if err!=nil{return RegionalProviderSupplySnapshot{},err}
	if tenantID==""||!marketCodePattern.MatchString(marketCode)||!validProviderSupplyTrafficClass(trafficClass)||
		!geographyNodeCodePattern.MatchString(regionCode)||(cityCode!=""&&!geographyNodeCodePattern.MatchString(cityCode))||
		(areaCode!=""&&!geographyNodeCodePattern.MatchString(areaCode))||(areaCode!=""&&cityCode==""){
		return RegionalProviderSupplySnapshot{},ErrProviderSupplySnapshotInput
	}
	policy,ok:=EventTimePolicyFor("provider.service_area_changed")
	if !ok||policy.MetricFamily!="provider_supply"||policy.Version!=ProviderSupplyPolicyVersion{return RegionalProviderSupplySnapshot{},ErrProviderSupplySnapshotInput}
	snapshotAt:=periodEnd.Add(-time.Nanosecond)
	result,err:=BuildRegionalProviderSupplySnapshot(tenantID,marketCode,trafficClass,regionCode,cityCode,areaCode,snapshotAt,false,false,0,nil,nil)
	if err!=nil{return RegionalProviderSupplySnapshot{},err}
	result.AllowedLatenessSeconds=int64(policy.AllowedLateness.Seconds())
	tx,err:=db.BeginTx(ctx,pgx.TxOptions{IsoLevel:pgx.RepeatableRead,AccessMode:pgx.ReadOnly});if err!=nil{return RegionalProviderSupplySnapshot{},err};defer tx.Rollback(ctx)
	var generationID,consumerName string
	err=tx.QueryRow(ctx,`SELECT ag.generation_id,g.consumer_name FROM analytics_active_generations ag
		JOIN analytics_projection_generations g ON g.tenant_id=ag.tenant_id AND g.generation_id=ag.generation_id AND g.status='active'
		WHERE ag.tenant_id=$1`,tenantID).Scan(&generationID,&consumerName)
	if errors.Is(err,pgx.ErrNoRows){
		if err=tx.QueryRow(ctx,`SELECT clock_timestamp()-make_interval(secs=>$1)`,result.AllowedLatenessSeconds).Scan(&result.EventTimeWatermark);err!=nil{return RegionalProviderSupplySnapshot{},err}
		result.Status="incomplete";return result,tx.Commit(ctx)
	};if err!=nil{return RegionalProviderSupplySnapshot{},err}
	var pending,quarantined,untrusted,late,lateIncluded,excluded,duplicateConflicts int64
	var watermark time.Time
	err=tx.QueryRow(ctx,`
		SELECT
		(SELECT count(*) FROM outbox_events e WHERE (e.payload->>'tenant_id'=$1 OR NULLIF(e.payload->>'tenant_id','') IS NULL)
		 AND e.event_type=ANY($2::text[]) AND (NULLIF(e.payload->'metadata'->>'market_code','')=$3 OR NULLIF(e.payload->'metadata'->>'market_code','') IS NULL)
		 AND (NULLIF(e.payload->'metadata'->>'traffic_class','')=$9 OR NULLIF(e.payload->'metadata'->>'traffic_class','') IS NULL)
		 AND CASE WHEN e.payload->>'occurred_at' ~ $7 THEN (e.payload->>'occurred_at')::timestamptz<=$4 ELSE true END
		 AND NOT EXISTS(SELECT 1 FROM processed_events p WHERE p.consumer_name=$5 AND p.event_id=e.id)),
		(SELECT count(*) FROM analytics_event_quarantine q JOIN outbox_events qe ON qe.id=q.outbox_event_id
		 WHERE q.tenant_id=$1 AND q.generation_id=$6 AND q.event_time_family='provider_supply' AND q.event_type=ANY($2::text[])
		 AND (q.market_code=$3 OR q.market_code IS NULL)
		 AND (NULLIF(qe.payload->'metadata'->>'traffic_class','')=$9 OR NULLIF(qe.payload->'metadata'->>'traffic_class','') IS NULL)
		 AND (q.occurred_at IS NULL OR q.occurred_at<=$4)),
		(SELECT count(*) FROM analytics_event_facts f WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='provider_supply'
		 AND f.event_type=ANY($2::text[]) AND f.market_code=$3 AND f.traffic_class=$9 AND f.occurred_at<=$4
		 AND (f.ingested_at IS NULL OR NOT f.ingestion_time_trusted)),
		(SELECT count(*) FROM analytics_event_facts f WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='provider_supply'
		 AND f.event_type=ANY($2::text[]) AND f.market_code=$3 AND f.traffic_class=$9 AND f.occurred_at<=$4 AND f.late_arrival),
		(SELECT count(*) FROM analytics_event_facts f WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='provider_supply'
		 AND f.event_type=ANY($2::text[]) AND f.market_code=$3 AND f.traffic_class=$9 AND f.occurred_at<=$4
		 AND f.late_arrival AND f.included_in_metrics),
		(SELECT count(*) FROM analytics_event_facts f WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='provider_supply'
		 AND f.event_type=ANY($2::text[]) AND f.occurred_at<=$4 AND (f.market_code=$3 OR f.market_code IS NULL)
		 AND (f.traffic_class=$9 OR f.traffic_class IS NULL) AND (f.market_code IS NULL OR f.traffic_class IS NULL)),
		(SELECT count(*) FROM analytics_event_duplicates d JOIN analytics_event_facts f
		 ON f.tenant_id=d.tenant_id AND f.generation_id=d.generation_id AND f.event_id=d.event_id
		 WHERE d.tenant_id=$1 AND d.generation_id=$6 AND d.event_time_family='provider_supply' AND f.event_type=ANY($2::text[])
		 AND f.traffic_class=$9 AND d.market_code=$3 AND d.occurred_at<=$4 AND d.outbox_event_id<d.canonical_outbox_event_id),
		clock_timestamp()-make_interval(secs=>$8)
	`,tenantID,regionalProviderSupplyEventTypes,marketCode,snapshotAt,consumerName,generationID,
		providerSupplyOccurredAtPattern.String(),result.AllowedLatenessSeconds,trafficClass).Scan(
		&pending,&quarantined,&untrusted,&late,&lateIncluded,&excluded,&duplicateConflicts,&watermark)
	if err!=nil{return RegionalProviderSupplySnapshot{},err}
	rows,err:=tx.Query(ctx,`SELECT event_id,tenant_id,market_code,traffic_class,event_type,occurred_at,data
		FROM analytics_event_facts WHERE tenant_id=$1 AND generation_id=$2 AND event_time_family='provider_supply'
		AND event_type=ANY($3::text[]) AND market_code=$4 AND traffic_class=$5 AND included_in_metrics=true AND occurred_at<=$6
		ORDER BY occurred_at,event_id`,tenantID,generationID,regionalProviderSupplyEventTypes,marketCode,trafficClass,snapshotAt)
	if err!=nil{return RegionalProviderSupplySnapshot{},err}
	events:=[]RegionalProviderSupplyEvent{};dataQuarantine:=0
	var coverageAttestation *RegionalProviderSupplyCoverageAttestation
	for rows.Next(){var e RegionalProviderSupplyEvent;var data []byte
		if err=rows.Scan(&e.ID,&e.TenantID,&e.MarketCode,&e.TrafficClass,&e.Type,&e.OccurredAt,&data);err!=nil{rows.Close();return RegionalProviderSupplySnapshot{},err}
		if e.Type=="provider.service_area_coverage_attested" {
			var marker providerServiceAreaCoverageProjectionData
			if err=json.Unmarshal(data,&marker);err!=nil||marker.ExpectedAreaCount==nil||
				marker.BaselineAt.IsZero()||!marker.BaselineAt.Equal(e.OccurredAt) {
				dataQuarantine++;continue
			}
			candidate:=&RegionalProviderSupplyCoverageAttestation{
				EventID:e.ID,BaselineID:marker.BaselineID,SourceRevision:marker.SourceRevision,
				CatalogVersion:marker.CatalogVersion,CatalogRevision:marker.CatalogRevision,
				BaselineAt:marker.BaselineAt,SourceHighWatermark:marker.SourceHighWatermark,
				ExpectedAreaCount:*marker.ExpectedAreaCount,
			}
			if coverageAttestation==nil||candidate.BaselineAt.After(coverageAttestation.BaselineAt) {
				coverageAttestation=candidate
			} else if candidate.BaselineAt.Equal(coverageAttestation.BaselineAt)&&candidate.BaselineID!=coverageAttestation.BaselineID {
				dataQuarantine++
			}
			continue
		}
		if err=json.Unmarshal(data,&e.Data);err!=nil{dataQuarantine++;continue}
		events=append(events,e)}
	if err=rows.Err();err!=nil{rows.Close();return RegionalProviderSupplySnapshot{},err};rows.Close()
	sourceComplete:=pending==0&&quarantined==0&&untrusted==0&&excluded==0&&dataQuarantine==0
	correctionRequired:=duplicateConflicts>0||late>lateIncluded
	result,err=BuildRegionalProviderSupplySnapshot(tenantID,marketCode,trafficClass,regionCode,cityCode,areaCode,snapshotAt,
		sourceComplete,correctionRequired,int(quarantined)+dataQuarantine,coverageAttestation,events)
	if err!=nil{return RegionalProviderSupplySnapshot{},err}
	result.GenerationID=generationID;result.EventTimeWatermark=watermark.UTC()
	result.PendingEventCount=pending;result.UntrustedEventCount=untrusted;result.LateEventCount=late;result.LateIncludedEventCount=lateIncluded
	result.ExcludedEventCount=excluded;result.DuplicateReorderConflictCount=duplicateConflicts
	result.AllowedLatenessSeconds=int64(policy.AllowedLateness.Seconds())
	status:=EventTimeCompleteness(periodEnd,result.EventTimeWatermark,pending,int64(result.QuarantinedEventCount),
		untrusted,duplicateConflicts,late,lateIncluded,excluded,int64(result.SourceEventCount))
	switch{case status=="incomplete"||status=="correction_required"||status=="immature":
		result.SourceCoverageStatus="unattested";result.Status=status
	case result.SourceCoverageGapCount>0:
		result.SourceCoverageStatus="unattested";result.Status="incomplete"
	case result.SourceCoverageStatus!="attested":result.Status="incomplete"
	case result.ExpectedAreaCount==0:result.Status="unavailable"
	case result.SourceEventCount==0:result.Status="unavailable"
	default:result.Status=status}
	if err=tx.Commit(ctx);err!=nil{return RegionalProviderSupplySnapshot{},err};return result,nil
}

// QueryProviderSupplySnapshot computes a deterministic market-local stock
// snapshot from one active Analytics generation. It deliberately stores no
// second copy of derived snapshot state and never reads Provider/Trust tables.
func QueryProviderSupplySnapshot(
	ctx context.Context,
	db providerSupplySnapshotDB,
	tenantID, marketCode string,
	day time.Time,
	marketTimezone string,
) (ProviderSupplySnapshot, error) {
	tenantID = strings.TrimSpace(tenantID)
	marketCode = strings.TrimSpace(marketCode)
	_, periodEnd, err := MarketLocalDayBounds(day, marketTimezone)
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}
	if tenantID == "" || len(marketCode) != 2 || marketCode[0] < 'A' || marketCode[0] > 'Z' ||
		marketCode[1] < 'A' || marketCode[1] > 'Z' {
		return ProviderSupplySnapshot{}, ErrProviderSupplySnapshotInput
	}
	policy, ok := EventTimePolicyFor("provider.verified")
	if !ok || policy.MetricFamily != "provider_supply" {
		return ProviderSupplySnapshot{}, ErrProviderSupplySnapshotInput
	}
	snapshotAt := periodEnd.Add(-time.Nanosecond)
	result, err := BuildProviderSupplySnapshot(tenantID, marketCode, snapshotAt, false, false, 0, nil)
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}
	result.AllowedLatenessSeconds = int64(policy.AllowedLateness.Seconds())

	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}
	defer tx.Rollback(ctx)

	var generationID, consumerName string
	err = tx.QueryRow(ctx, `
		SELECT ag.generation_id, g.consumer_name
		FROM analytics_active_generations ag
		JOIN analytics_projection_generations g
		  ON g.tenant_id=ag.tenant_id AND g.generation_id=ag.generation_id AND g.status='active'
		WHERE ag.tenant_id=$1
	`, tenantID).Scan(&generationID, &consumerName)
	if errors.Is(err, pgx.ErrNoRows) {
		if err = tx.QueryRow(ctx, `SELECT clock_timestamp() - make_interval(secs => $1)`,
			result.AllowedLatenessSeconds).Scan(&result.EventTimeWatermark); err != nil {
			return ProviderSupplySnapshot{}, err
		}
		result.Status = "incomplete"
		return result, tx.Commit(ctx)
	}
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}

	var pending, quarantined, untrusted, late, lateIncluded, excluded, duplicateConflicts int64
	var watermark time.Time
	err = tx.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM outbox_events e
			 WHERE (e.payload->>'tenant_id'=$1 OR NULLIF(e.payload->>'tenant_id','') IS NULL)
			   AND e.event_type=ANY($2::text[])
			   AND (NULLIF(e.payload->'metadata'->>'market_code','')=$3 OR NULLIF(e.payload->'metadata'->>'market_code','') IS NULL)
			   AND (NULLIF(e.payload->'metadata'->>'traffic_class','')='production' OR NULLIF(e.payload->'metadata'->>'traffic_class','') IS NULL)
			   AND CASE
			       WHEN e.payload->>'occurred_at' ~ $7
			       THEN (e.payload->>'occurred_at')::timestamptz <= $4
			       ELSE true
			   END
			   AND NOT EXISTS (
			       SELECT 1 FROM processed_events p
			       WHERE p.consumer_name=$5 AND p.event_id=e.id
			   )),
			(SELECT count(*) FROM analytics_event_quarantine q
			 JOIN outbox_events qe ON qe.id=q.outbox_event_id
			 WHERE q.tenant_id=$1 AND q.generation_id=$6
			   AND q.event_time_family='provider_supply' AND q.event_type=ANY($2::text[])
			   AND (q.market_code=$3 OR q.market_code IS NULL)
			   AND (NULLIF(qe.payload->'metadata'->>'traffic_class','')='production' OR NULLIF(qe.payload->'metadata'->>'traffic_class','') IS NULL)
			   AND (q.occurred_at IS NULL OR q.occurred_at <= $4)),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6
			   AND f.event_time_family='provider_supply' AND f.event_type=ANY($2::text[])
			   AND f.market_code=$3 AND f.traffic_class='production'
			   AND f.occurred_at <= $4 AND (f.ingested_at IS NULL OR NOT f.ingestion_time_trusted)),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6
			   AND f.event_time_family='provider_supply' AND f.event_type=ANY($2::text[])
			   AND f.market_code=$3 AND f.traffic_class='production'
			   AND f.occurred_at <= $4 AND f.late_arrival),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6
			   AND f.event_time_family='provider_supply' AND f.event_type=ANY($2::text[])
			   AND f.market_code=$3 AND f.traffic_class='production'
			   AND f.occurred_at <= $4 AND f.late_arrival AND f.included_in_metrics),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6
			   AND f.event_time_family='provider_supply' AND f.event_type=ANY($2::text[])
			   AND f.occurred_at <= $4 AND (f.market_code=$3 OR f.market_code IS NULL)
			   AND (f.traffic_class='production' OR f.traffic_class IS NULL)
			   AND (f.market_code IS NULL OR f.traffic_class IS NULL)),
			(SELECT count(*) FROM analytics_event_duplicates d
			 JOIN analytics_event_facts f
			   ON f.tenant_id=d.tenant_id AND f.generation_id=d.generation_id AND f.event_id=d.event_id
			 WHERE d.tenant_id=$1 AND d.generation_id=$6
			   AND d.event_time_family='provider_supply' AND f.event_type=ANY($2::text[])
			   AND f.traffic_class='production' AND d.market_code=$3 AND d.occurred_at <= $4
			   AND d.outbox_event_id < d.canonical_outbox_event_id),
			clock_timestamp() - make_interval(secs => $8)
	`, tenantID, providerSupplyEventTypes, marketCode, snapshotAt, consumerName, generationID,
		providerSupplyOccurredAtPattern.String(), result.AllowedLatenessSeconds).Scan(
		&pending, &quarantined, &untrusted, &late, &lateIncluded, &excluded, &duplicateConflicts,
		&watermark,
	)
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}

	rows, err := tx.Query(ctx, `
		SELECT event_id,tenant_id,data->>'provider_id',market_code,traffic_class,event_type,occurred_at
		FROM analytics_event_facts
		WHERE tenant_id=$1 AND generation_id=$2
		  AND event_time_family='provider_supply' AND event_type=ANY($3::text[])
		  AND market_code=$4 AND traffic_class='production'
		  AND included_in_metrics=true AND occurred_at <= $5
		ORDER BY occurred_at,event_id
	`, tenantID, generationID, providerSupplyEventTypes, marketCode, snapshotAt)
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}
	events := make([]ProviderLifecycleEvent, 0)
	for rows.Next() {
		var event ProviderLifecycleEvent
		if err = rows.Scan(&event.ID, &event.TenantID, &event.ProviderID, &event.MarketCode,
			&event.TrafficClass, &event.Type, &event.OccurredAt); err != nil {
			rows.Close()
			return ProviderSupplySnapshot{}, err
		}
		events = append(events, event)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return ProviderSupplySnapshot{}, err
	}
	rows.Close()

	sourceComplete := pending == 0 && quarantined == 0 && untrusted == 0 && excluded == 0
	correctionRequired := duplicateConflicts > 0 || late > lateIncluded
	result, err = BuildProviderSupplySnapshot(tenantID, marketCode, snapshotAt,
		sourceComplete, correctionRequired, int(quarantined), events)
	if err != nil {
		return ProviderSupplySnapshot{}, err
	}
	result.GenerationID = generationID
	result.EventTimeWatermark = watermark.UTC()
	result.PendingEventCount = pending
	result.UntrustedEventCount = untrusted
	result.LateEventCount = late
	result.LateIncludedEventCount = lateIncluded
	result.ExcludedEventCount = excluded
	result.DuplicateReorderConflictCount = duplicateConflicts
	result.EventTimeWatermark = result.EventTimeWatermark.UTC()
	result.AllowedLatenessSeconds = int64(policy.AllowedLateness.Seconds())
	result.Status = EventTimeCompleteness(periodEnd, result.EventTimeWatermark,
		pending, int64(result.QuarantinedEventCount), untrusted, duplicateConflicts, late, lateIncluded, excluded,
		int64(result.SourceEventCount))

	if err = tx.Commit(ctx); err != nil {
		return ProviderSupplySnapshot{}, err
	}
	return result, nil
}
