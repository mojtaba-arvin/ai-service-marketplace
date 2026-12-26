package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type regionalOrderDemandSnapshotDB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

// QueryRegionalOrderDemandSnapshot reads only the active Analytics generation
// and event-ingestion bookkeeping. It never joins operational Orders or
// Provider/Trust tables. Service-hour buckets are UTC.
func QueryRegionalOrderDemandSnapshot(
	ctx context.Context,
	db regionalOrderDemandSnapshotDB,
	tenantID string,
	filter RegionalOrderDemandFilter,
) (RegionalOrderDemandSnapshot, error) {
	tenantID = strings.TrimSpace(tenantID)
	filter.MarketCode = strings.ToUpper(strings.TrimSpace(filter.MarketCode))
	filter.RegionCode = strings.TrimSpace(filter.RegionCode)
	filter.CityCode = strings.TrimSpace(filter.CityCode)
	filter.AreaCode = strings.TrimSpace(filter.AreaCode)
	filter.ObservedFrom = filter.ObservedFrom.UTC()
	filter.ObservedTo = filter.ObservedTo.UTC()
	filter.ServiceFrom = filter.ServiceFrom.UTC()
	filter.ServiceTo = filter.ServiceTo.UTC()
	policy, ok := EventTimePolicyFor("order.created")
	if !ok || policy.MetricFamily != "order_funnel" {
		return RegionalOrderDemandSnapshot{}, ErrRegionalOrderDemandInput
	}
	result, err := BuildRegionalOrderDemandSnapshot(tenantID, filter, false, 0, false, nil)
	if err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}

	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}
	defer tx.Rollback(ctx)

	var generationID, consumerName, generationStatus string
	err = tx.QueryRow(ctx, `
		SELECT ag.generation_id,g.consumer_name,g.status
		FROM analytics_active_generations ag
		JOIN analytics_projection_generations g
		  ON g.tenant_id=ag.tenant_id AND g.generation_id=ag.generation_id AND g.status='active'
		WHERE ag.tenant_id=$1
	`, tenantID).Scan(&generationID, &consumerName, &generationStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		if err = tx.QueryRow(ctx, `SELECT clock_timestamp()-make_interval(secs=>$1)`,
			result.AllowedLatenessSeconds).Scan(&result.EventTimeWatermark); err != nil {
			return RegionalOrderDemandSnapshot{}, err
		}
		result.Status = "incomplete"
		result.SourceCoverageStatus = "unavailable"
		result.EventTimeCompleteness = "incomplete"
		result.IngestionBacklogStatus = "unknown"
		return result, tx.Commit(ctx)
	}
	if err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}

	const eventType = "order.created"
	const trafficClass = "production"
	var pending, quarantined, untrusted, late, lateIncluded, excluded, duplicateConflicts int64
	var watermark time.Time
	err = tx.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM outbox_events e
			 WHERE (e.payload->>'tenant_id'=$1 OR NULLIF(e.payload->>'tenant_id','') IS NULL)
			   AND e.event_type=$2
			   AND (NULLIF(e.payload->'metadata'->>'market_code','')=$3 OR NULLIF(e.payload->'metadata'->>'market_code','') IS NULL)
			   AND (NULLIF(e.payload->'metadata'->>'traffic_class','')=$9 OR NULLIF(e.payload->'metadata'->>'traffic_class','') IS NULL)
			   AND CASE WHEN e.payload->>'occurred_at' ~ $7 THEN
			       (e.payload->>'occurred_at')::timestamptz >= $10 AND (e.payload->>'occurred_at')::timestamptz < $4
			       ELSE true END
			   AND NOT EXISTS(SELECT 1 FROM processed_events p WHERE p.consumer_name=$5 AND p.event_id=e.id)),
			(SELECT count(*) FROM analytics_event_quarantine q
			 JOIN outbox_events qe ON qe.id=q.outbox_event_id
			 WHERE q.tenant_id=$1 AND q.generation_id=$6 AND q.event_time_family='order_funnel' AND q.event_type=$2
			   AND (q.market_code=$3 OR q.market_code IS NULL)
			   AND (NULLIF(qe.payload->'metadata'->>'traffic_class','')=$9 OR NULLIF(qe.payload->'metadata'->>'traffic_class','') IS NULL)
			   AND (q.occurred_at IS NULL OR (q.occurred_at >= $10 AND q.occurred_at < $4))),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='order_funnel' AND f.event_type=$2
			   AND f.market_code=$3 AND f.traffic_class=$9 AND f.occurred_at >= $10 AND f.occurred_at < $4
			   AND (f.ingested_at IS NULL OR NOT f.ingestion_time_trusted)),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='order_funnel' AND f.event_type=$2
			   AND f.market_code=$3 AND f.traffic_class=$9 AND f.occurred_at >= $10 AND f.occurred_at < $4
			   AND f.late_arrival),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='order_funnel' AND f.event_type=$2
			   AND f.market_code=$3 AND f.traffic_class=$9 AND f.occurred_at >= $10 AND f.occurred_at < $4
			   AND f.late_arrival AND f.included_in_metrics),
			(SELECT count(*) FROM analytics_event_facts f
			 WHERE f.tenant_id=$1 AND f.generation_id=$6 AND f.event_time_family='order_funnel' AND f.event_type=$2
			   AND f.occurred_at >= $10 AND f.occurred_at < $4
			   AND (f.market_code=$3 OR f.market_code IS NULL)
			   AND (f.traffic_class=$9 OR f.traffic_class IS NULL)
			   AND (f.market_code IS NULL OR f.traffic_class IS NULL OR NOT f.included_in_metrics)),
			(SELECT count(*) FROM analytics_event_duplicates d
			 JOIN analytics_event_facts f
			   ON f.tenant_id=d.tenant_id AND f.generation_id=d.generation_id AND f.event_id=d.event_id
			 WHERE d.tenant_id=$1 AND d.generation_id=$6 AND d.event_time_family='order_funnel'
			   AND f.event_type=$2 AND f.traffic_class=$9 AND d.market_code=$3
			   AND d.occurred_at >= $10 AND d.occurred_at < $4
			   AND d.outbox_event_id < d.canonical_outbox_event_id),
			clock_timestamp()-make_interval(secs=>$8)
	`, tenantID, eventType, filter.MarketCode, filter.ObservedTo, consumerName, generationID,
		providerSupplyOccurredAtPattern.String(), result.AllowedLatenessSeconds, trafficClass, filter.ObservedFrom).Scan(
		&pending, &quarantined, &untrusted, &late, &lateIncluded, &excluded, &duplicateConflicts, &watermark)
	if err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}

	rows, err := tx.Query(ctx, `
		SELECT event_id,tenant_id,market_code,traffic_class,event_type,occurred_at,data
		FROM analytics_event_facts
		WHERE tenant_id=$1 AND generation_id=$2 AND event_time_family='order_funnel' AND event_type=$3
		  AND market_code=$4 AND traffic_class=$5 AND included_in_metrics=true
		  AND occurred_at >= $6 AND occurred_at < $7
		ORDER BY occurred_at,event_id
	`, tenantID, generationID, eventType, filter.MarketCode, trafficClass, filter.ObservedFrom, filter.ObservedTo)
	if err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}
	events := make([]RegionalOrderDemandEvent, 0)
	var dataQuarantine int64
	for rows.Next() {
		var event RegionalOrderDemandEvent
		var raw []byte
		if err = rows.Scan(&event.ID, &event.TenantID, &event.MarketCode, &event.TrafficClass, &event.Type, &event.OccurredAt, &raw); err != nil {
			rows.Close()
			return RegionalOrderDemandSnapshot{}, err
		}
		if err = json.Unmarshal(raw, &event.Data); err != nil {
			dataQuarantine++
			continue
		}
		events = append(events, event)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return RegionalOrderDemandSnapshot{}, err
	}
	rows.Close()

	sourceComplete := pending == 0 && quarantined == 0 && untrusted == 0 && excluded == 0 && dataQuarantine == 0
	correctionRequired := duplicateConflicts > 0 || late > lateIncluded
	result, err = BuildRegionalOrderDemandSnapshot(tenantID, filter, sourceComplete,
		0, correctionRequired, events)
	if err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}
	result.GenerationID = generationID
	result.GenerationStatus = generationStatus
	result.EventTimeWatermark = watermark.UTC()
	result.PendingEventCount = pending
	result.QuarantinedEventCount = quarantined + dataQuarantine
	result.UntrustedEventCount = untrusted
	result.LateEventCount = late
	result.LateIncludedEventCount = lateIncluded
	result.ExcludedEventCount = excluded
	result.DuplicateReorderConflictCount = duplicateConflicts
	result.SourceEventCount += dataQuarantine
	result.AllowedLatenessSeconds = int64(policy.AllowedLateness.Seconds())
	result.EventTimeCompleteness = EventTimeCompleteness(filter.ObservedTo, result.EventTimeWatermark,
		pending, result.QuarantinedEventCount, untrusted, duplicateConflicts+result.DuplicateOrderEventCount, late, lateIncluded, excluded, result.SourceEventCount)
	if pending > 0 {
		result.IngestionBacklogStatus = "pending"
	} else {
		result.IngestionBacklogStatus = "drained"
	}
	switch {
	case result.EventTimeCompleteness == "incomplete" || result.EventTimeCompleteness == "correction_required" || result.EventTimeCompleteness == "immature":
		result.Status = result.EventTimeCompleteness
	case result.SourceCoverageStatus == "incomplete":
		result.Status = "incomplete"
	case result.EligibleOrderCount == 0:
		result.Status = "unavailable"
	case result.SourceCoverageStatus != "complete":
		result.Status = "unavailable"
	default:
		result.Status = result.EventTimeCompleteness
	}
	result.DataReady = (result.Status == "finalized" || result.Status == "corrected") &&
		result.SourceCoverageStatus == "complete" && result.PendingEventCount == 0 && result.EligibleOrderCount > 0
	if err = tx.Commit(ctx); err != nil {
		return RegionalOrderDemandSnapshot{}, err
	}
	return result, nil
}
