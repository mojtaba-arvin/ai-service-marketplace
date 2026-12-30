package analytics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

type professionalArrivalProjectionData struct {
	CategoryCode string `json:"category_code"`
	RegionKey string `json:"region_key"`
	ScheduledHour time.Time `json:"scheduled_hour"`
	MarketTimezone string `json:"market_timezone"`
	SourceVersion string `json:"source_version"`
	ConsentPolicyVersion string `json:"consent_policy_version"`
	ObservedDurationSeconds int64 `json:"observed_duration_seconds"`
	ObservedAt time.Time `json:"observed_at"`
}

var (
	professionalArrivalCategoryPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,119}$`)
	professionalArrivalRegionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$`)
	professionalArrivalVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
)

const maxProfessionalArrivalDurationSeconds int64 = 30 * 24 * 60 * 60

func professionalArrivalAggregateID(tenantID, marketCode, trafficClass string, data professionalArrivalProjectionData) string {
	identity := strings.Join([]string{
		tenantID, marketCode, trafficClass, data.CategoryCode, data.RegionKey,
		data.ScheduledHour.Format(time.RFC3339), data.MarketTimezone, data.SourceVersion, data.ConsentPolicyVersion,
	}, "\x00")
	digest := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(digest[:])
}

func professionalArrivalProjectionErrorCode(domain outbox.DomainEvent, marketCode, trafficClass string) string {
	if domain.Type != "professional.arrival_observed" || domain.Version != 1 ||
		domain.Aggregate.Type != "professional_arrival_bucket" ||
		!marketCodePattern.MatchString(marketCode) ||
		(trafficClass != "production" && trafficClass != "demo" && trafficClass != "test") {
		return "invalid_professional_arrival_envelope"
	}
	var data professionalArrivalProjectionData
	if err := json.Unmarshal(domain.Data, &data); err != nil {
		return "invalid_professional_arrival_data"
	}
	if !professionalArrivalCategoryPattern.MatchString(data.CategoryCode) ||
		!professionalArrivalRegionPattern.MatchString(data.RegionKey) || data.RegionKey == "unknown" ||
		data.SourceVersion != "professional-tracking-v1" ||
		!professionalArrivalVersionPattern.MatchString(data.ConsentPolicyVersion) {
		return "invalid_professional_arrival_dimensions"
	}
	location, err := time.LoadLocation(data.MarketTimezone)
	if err != nil || data.ScheduledHour.IsZero() {
		return "invalid_professional_arrival_timezone"
	}
	localHour := data.ScheduledHour.In(location)
	if localHour.Minute() != 0 || localHour.Second() != 0 || localHour.Nanosecond() != 0 {
		return "invalid_professional_arrival_scheduled_hour"
	}
	if data.ObservedAt.IsZero() || !data.ObservedAt.Equal(domain.OccurredAt) ||
		data.ObservedDurationSeconds < 0 || data.ObservedDurationSeconds > maxProfessionalArrivalDurationSeconds {
		return "invalid_professional_arrival_observation"
	}
	if domain.Aggregate.ID != professionalArrivalAggregateID(domain.TenantID, marketCode, trafficClass, data) {
		return "professional_arrival_aggregate_identity_mismatch"
	}
	return ""
}

func (p Projector) projectProfessionalArrival(
	ctx context.Context,
	tx pgx.Tx,
	domain outbox.DomainEvent,
	marketCode, trafficClass string,
) error {
	var data professionalArrivalProjectionData
	if err := json.Unmarshal(domain.Data, &data); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO professional_arrival_buckets
			(tenant_id,market_code,traffic_class,category_code,region_key,scheduled_hour,market_timezone,
			 source_version,consent_policy_version,observation_count,duration_sum_seconds,
			 duration_min_seconds,duration_max_seconds,last_observed_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1,$10,$10,$10,$11,transaction_timestamp())
		ON CONFLICT(tenant_id,market_code,traffic_class,category_code,region_key,scheduled_hour,market_timezone,source_version,consent_policy_version)
		DO UPDATE SET
			observation_count=professional_arrival_buckets.observation_count+1,
			duration_sum_seconds=professional_arrival_buckets.duration_sum_seconds+EXCLUDED.duration_sum_seconds,
			duration_min_seconds=LEAST(professional_arrival_buckets.duration_min_seconds,EXCLUDED.duration_min_seconds),
			duration_max_seconds=GREATEST(professional_arrival_buckets.duration_max_seconds,EXCLUDED.duration_max_seconds),
			last_observed_at=GREATEST(professional_arrival_buckets.last_observed_at,EXCLUDED.last_observed_at),
			updated_at=transaction_timestamp()
	`, domain.TenantID, marketCode, trafficClass, data.CategoryCode, data.RegionKey,
		data.ScheduledHour, data.MarketTimezone, data.SourceVersion, data.ConsentPolicyVersion,
		data.ObservedDurationSeconds, data.ObservedAt.UTC())
	return err
}
