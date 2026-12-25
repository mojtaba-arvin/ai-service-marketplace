package analytics

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

const ProviderSupplyPolicyVersion = "provider-supply-event-time-v1"

const (
	providerServiceAreaBaselineEventType = "provider.service_area_baseline"
	providerServiceAreaCoverageAttestedEventType = "provider.service_area_coverage_attested"
)

var (
	ErrProviderSupplySnapshotInput = errors.New("invalid provider supply snapshot input")
)

type ProviderLifecycleEvent struct {
	ID           string
	TenantID     string
	ProviderID   string
	MarketCode   string
	TrafficClass string
	Type         string
	OccurredAt   time.Time
}

type ProviderSupplySnapshot struct {
	TenantID                     string    `json:"tenant_id"`
	GenerationID                 string    `json:"generation_id"`
	MarketCode                   string    `json:"market_code"`
	SnapshotAt                   time.Time `json:"snapshot_at"`
	TrafficClass                 string    `json:"traffic_class"`
	PolicyVersion                string    `json:"policy_version"`
	VerifiedActiveCount          int       `json:"verified_active_count"`
	SourceEventCount             int       `json:"source_event_count"`
	QuarantinedEventCount        int       `json:"quarantined_event_count"`
	PendingEventCount            int64     `json:"pending_event_count"`
	UntrustedEventCount          int64     `json:"untrusted_event_count"`
	LateEventCount               int64     `json:"late_event_count"`
	LateIncludedEventCount       int64     `json:"late_included_event_count"`
	ExcludedEventCount           int64     `json:"excluded_event_count"`
	DuplicateReorderConflictCount int64    `json:"duplicate_reorder_conflict_count"`
	EventTimeWatermark           time.Time `json:"event_time_watermark"`
	AllowedLatenessSeconds       int64     `json:"allowed_lateness_seconds"`
	Status                       string    `json:"status"`
}

type providerLifecycleState struct {
	verified bool
	active   bool
}

func sameProviderLifecycleEvent(a, b ProviderLifecycleEvent) bool {
	return a.ID == b.ID && a.TenantID == b.TenantID && a.ProviderID == b.ProviderID &&
		a.MarketCode == b.MarketCode && a.TrafficClass == b.TrafficClass &&
		a.Type == b.Type && a.OccurredAt.Equal(b.OccurredAt)
}

// BuildProviderSupplySnapshot reduces canonical provider lifecycle facts into
// a privacy-safe stock count. SnapshotAt must already be the UTC instant for
// the end of the market-local day, resolved from persisted market timezone.
// Source completeness is explicit; an empty or incomplete source is never
// interpreted as zero supply.
func BuildProviderSupplySnapshot(tenantID, marketCode string, snapshotAt time.Time, sourceComplete, correctionRequired bool, quarantinedEvents int, events []ProviderLifecycleEvent) (ProviderSupplySnapshot, error) {
	tenantID = strings.TrimSpace(tenantID)
	marketCode = strings.TrimSpace(marketCode)
	if tenantID == "" || len(marketCode) != 2 || marketCode[0] < 'A' || marketCode[0] > 'Z' ||
		marketCode[1] < 'A' || marketCode[1] > 'Z' || snapshotAt.IsZero() || quarantinedEvents < 0 {
		return ProviderSupplySnapshot{}, ErrProviderSupplySnapshotInput
	}

	result := ProviderSupplySnapshot{
		TenantID: tenantID, MarketCode: marketCode, SnapshotAt: snapshotAt.UTC(),
		TrafficClass: "production", PolicyVersion: ProviderSupplyPolicyVersion,
		QuarantinedEventCount: quarantinedEvents, Status: "unavailable",
	}
	unique := make(map[string]ProviderLifecycleEvent, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.TenantID) != tenantID {
			continue
		}
		if strings.TrimSpace(event.MarketCode) != event.MarketCode || len(event.MarketCode) != 2 ||
			event.MarketCode[0] < 'A' || event.MarketCode[0] > 'Z' ||
			event.MarketCode[1] < 'A' || event.MarketCode[1] > 'Z' ||
			(event.TrafficClass != "production" && event.TrafficClass != "demo" && event.TrafficClass != "test") ||
			strings.TrimSpace(event.ID) == "" || strings.TrimSpace(event.ID) != event.ID ||
			strings.TrimSpace(event.ProviderID) == "" || strings.TrimSpace(event.ProviderID) != event.ProviderID ||
			event.OccurredAt.IsZero() {
			result.Status = "incomplete"
			result.QuarantinedEventCount++
			continue
		}
		if prior, ok := unique[event.ID]; ok {
			if !sameProviderLifecycleEvent(prior, event) {
				result.Status = "incomplete"
				result.QuarantinedEventCount++
			}
			continue
		}
		unique[event.ID] = event
	}

	ordered := make([]ProviderLifecycleEvent, 0, len(unique))
	for _, event := range unique {
		if event.MarketCode != marketCode || event.TrafficClass != "production" || event.OccurredAt.After(snapshotAt) {
			continue
		}
		if event.Type != "provider.verified" && event.Type != "provider.activated" &&
			event.Type != "provider.deactivated" && event.Type != "provider.revoked" {
			result.Status = "incomplete"
			result.QuarantinedEventCount++
			continue
		}
		ordered = append(ordered, event)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].OccurredAt.Equal(ordered[j].OccurredAt) {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].OccurredAt.Before(ordered[j].OccurredAt)
	})
	if !sourceComplete || result.QuarantinedEventCount > 0 {
		result.Status = "incomplete"
		return result, nil
	}
	if correctionRequired {
		result.Status = "correction_required"
		return result, nil
	}
	if len(ordered) == 0 {
		result.Status = "unavailable"
		return result, nil
	}

	type lifecycleInstant struct {
		providerID string
		occurredAt string
	}
	instantChanges := make(map[lifecycleInstant]map[string]bool)
	for _, event := range ordered {
		instant := lifecycleInstant{providerID: event.ProviderID, occurredAt: event.OccurredAt.UTC().Format(time.RFC3339Nano)}
		changes := map[string]bool{}
		switch event.Type {
		case "provider.verified":
			changes["verified"] = true
		case "provider.activated":
			changes["active"] = true
		case "provider.deactivated":
			changes["active"] = false
		case "provider.revoked":
			changes["verified"] = false
			changes["active"] = false
		}
		seen := instantChanges[instant]
		if seen == nil {
			seen = make(map[string]bool)
			instantChanges[instant] = seen
		}
		for dimension, value := range changes {
			if prior, ok := seen[dimension]; ok && prior != value {
				result.Status = "incomplete"
				result.QuarantinedEventCount++
			}
			seen[dimension] = value
		}
	}
	if result.QuarantinedEventCount > 0 {
		return result, nil
	}

	states := make(map[string]providerLifecycleState)
	for _, event := range ordered {
		state := states[event.ProviderID]
		switch event.Type {
		case "provider.verified":
			state.verified = true
		case "provider.activated":
			state.active = true
		case "provider.deactivated":
			state.active = false
		case "provider.revoked":
			state.verified = false
			state.active = false
		}
		states[event.ProviderID] = state
	}
	for _, state := range states {
		if state.verified && state.active {
			result.VerifiedActiveCount++
		}
	}
	result.SourceEventCount = len(ordered)
	result.Status = "available"
	return result, nil
}


type providerSupplyEventData struct {
	ProviderID string `json:"provider_id"`
	ServiceAreaID string `json:"service_area_id,omitempty"`
	Action string `json:"action,omitempty"`
	RegionCode string `json:"region_code,omitempty"`
	CityCode string `json:"city_code,omitempty"`
	AreaCode string `json:"area_code,omitempty"`
	Active bool `json:"active,omitempty"`
	Version int `json:"version,omitempty"`
	PreviousRegionCode string `json:"previous_region_code,omitempty"`
	PreviousCityCode string `json:"previous_city_code,omitempty"`
	PreviousAreaCode string `json:"previous_area_code,omitempty"`
	PreviousActive *bool `json:"previous_active,omitempty"`
	PreviousVersion *int `json:"previous_version,omitempty"`
	BaselineID string `json:"baseline_id,omitempty"`
	SourceRevision string `json:"source_revision,omitempty"`
	CatalogVersion string `json:"catalog_version,omitempty"`
	CatalogRevision string `json:"catalog_revision,omitempty"`
	BaselineAt *time.Time `json:"baseline_at,omitempty"`
	SourceUpdatedAt *time.Time `json:"source_updated_at,omitempty"`
}

type RegionalProviderSupplyEvent struct {
	ID, TenantID, MarketCode, TrafficClass, Type string
	OccurredAt time.Time
	Data providerSupplyEventData
}

type RegionalProviderSupplyCoverageAttestation struct {
	EventID string
	BaselineID string
	SourceRevision string
	CatalogVersion string
	CatalogRevision string
	BaselineAt time.Time
	SourceHighWatermark *time.Time
	ExpectedAreaCount int
}

type RegionalProviderSupplySnapshot struct {
	TenantID string `json:"tenant_id"`
	GenerationID string `json:"generation_id"`
	MarketCode string `json:"market_code"`
	TrafficClass string `json:"traffic_class"`
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code,omitempty"`
	AreaCode string `json:"area_code,omitempty"`
	ScopeLevel string `json:"scope_level"`
	SnapshotAt time.Time `json:"snapshot_at"`
	PolicyVersion string `json:"policy_version"`
	SourceCoverageStatus string `json:"source_coverage_status"`
	BaselineID string `json:"baseline_id,omitempty"`
	SourceRevision string `json:"source_revision,omitempty"`
	CatalogVersion string `json:"catalog_version,omitempty"`
	CatalogRevision string `json:"catalog_revision,omitempty"`
	BaselineAt *time.Time `json:"baseline_at,omitempty"`
	SourceHighWatermark *time.Time `json:"source_high_watermark,omitempty"`
	ExpectedAreaCount int `json:"expected_area_count"`
	ObservedBaselineAreaCount int `json:"observed_baseline_area_count"`
	VerifiedActiveCount int `json:"verified_active_count"`
	SourceEventCount int `json:"source_event_count"`
	LifecycleEventCount int `json:"lifecycle_event_count"`
	ServiceAreaEventCount int `json:"service_area_event_count"`
	QuarantinedEventCount int `json:"quarantined_event_count"`
	SourceCoverageGapCount int `json:"source_coverage_gap_count"`
	PendingEventCount int64 `json:"pending_event_count"`
	UntrustedEventCount int64 `json:"untrusted_event_count"`
	LateEventCount int64 `json:"late_event_count"`
	LateIncludedEventCount int64 `json:"late_included_event_count"`
	ExcludedEventCount int64 `json:"excluded_event_count"`
	DuplicateReorderConflictCount int64 `json:"duplicate_reorder_conflict_count"`
	EventTimeWatermark time.Time `json:"event_time_watermark"`
	AllowedLatenessSeconds int64 `json:"allowed_lateness_seconds"`
	Status string `json:"status"`
}

type regionalServiceAreaState struct {
	RegionCode, CityCode, AreaCode string
	Active bool
	Version int
}

func validProviderSupplyTrafficClass(v string) bool { return v=="production"||v=="demo"||v=="test" }

func providerServiceAreaEventDataErrorCode(d providerSupplyEventData) string {
	if strings.TrimSpace(d.ProviderID)==""||d.ProviderID!=strings.TrimSpace(d.ProviderID)||
		strings.TrimSpace(d.ServiceAreaID)==""||d.ServiceAreaID!=strings.TrimSpace(d.ServiceAreaID) {
		return "missing_required_event_data"
	}
	if d.Action!="created"&&d.Action!="updated"&&d.Action!="deactivated"&&d.Action!="reactivated" {
		return "invalid_provider_service_area_action"
	}
	if !geographyNodeCodePattern.MatchString(d.RegionCode)||!geographyNodeCodePattern.MatchString(d.CityCode)||
		!geographyNodeCodePattern.MatchString(d.AreaCode)||d.Version<1 {
		return "invalid_provider_service_area_scope_or_version"
	}
	if d.Action=="created" {
		if !d.Active||d.Version!=1||d.PreviousActive!=nil||d.PreviousVersion!=nil||
			d.PreviousRegionCode!=""||d.PreviousCityCode!=""||d.PreviousAreaCode!="" {
			return "invalid_provider_service_area_initial_state"
		}
		return ""
	}
	if d.PreviousActive==nil||d.PreviousVersion==nil||*d.PreviousVersion<1||d.Version!=*d.PreviousVersion+1||
		!geographyNodeCodePattern.MatchString(d.PreviousRegionCode)||
		!geographyNodeCodePattern.MatchString(d.PreviousCityCode)||
		!geographyNodeCodePattern.MatchString(d.PreviousAreaCode) {
		return "invalid_provider_service_area_previous_state"
	}
	switch d.Action {
	case "updated":
		if !*d.PreviousActive||!d.Active { return "invalid_provider_service_area_state_transition" }
	case "reactivated":
		if *d.PreviousActive||!d.Active||d.RegionCode!=d.PreviousRegionCode||d.CityCode!=d.PreviousCityCode||d.AreaCode!=d.PreviousAreaCode {
			return "invalid_provider_service_area_state_transition"
		}
	case "deactivated":
		if !*d.PreviousActive||d.Active||d.RegionCode!=d.PreviousRegionCode||d.CityCode!=d.PreviousCityCode||d.AreaCode!=d.PreviousAreaCode {
			return "invalid_provider_service_area_state_transition"
		}
	}
	return ""
}

func sameProviderSupplyEventData(a,b providerSupplyEventData) bool {
	boolPtrEqual:=a.PreviousActive==nil&&b.PreviousActive==nil || a.PreviousActive!=nil&&b.PreviousActive!=nil&&*a.PreviousActive==*b.PreviousActive
	intPtrEqual:=a.PreviousVersion==nil&&b.PreviousVersion==nil || a.PreviousVersion!=nil&&b.PreviousVersion!=nil&&*a.PreviousVersion==*b.PreviousVersion
	baselineAtEqual:=a.BaselineAt==nil&&b.BaselineAt==nil || a.BaselineAt!=nil&&b.BaselineAt!=nil&&a.BaselineAt.Equal(*b.BaselineAt)
	sourceUpdatedAtEqual:=a.SourceUpdatedAt==nil&&b.SourceUpdatedAt==nil || a.SourceUpdatedAt!=nil&&b.SourceUpdatedAt!=nil&&a.SourceUpdatedAt.Equal(*b.SourceUpdatedAt)
	return boolPtrEqual&&intPtrEqual&&baselineAtEqual&&sourceUpdatedAtEqual&&
		a.ProviderID==b.ProviderID&&a.ServiceAreaID==b.ServiceAreaID&&a.Action==b.Action&&
		a.RegionCode==b.RegionCode&&a.CityCode==b.CityCode&&a.AreaCode==b.AreaCode&&a.Active==b.Active&&a.Version==b.Version&&
		a.PreviousRegionCode==b.PreviousRegionCode&&a.PreviousCityCode==b.PreviousCityCode&&a.PreviousAreaCode==b.PreviousAreaCode&&
		a.BaselineID==b.BaselineID&&a.SourceRevision==b.SourceRevision&&a.CatalogVersion==b.CatalogVersion&&a.CatalogRevision==b.CatalogRevision
}

func regionalScopeMatches(region,city,area,scopeRegion,scopeCity,scopeArea string) bool {
	return region==scopeRegion&&(scopeCity==""||city==scopeCity)&&(scopeArea==""||area==scopeArea)
}
func regionalServiceAreaEventAffectsScope(d providerSupplyEventData,region,city,area string) bool {
	return regionalScopeMatches(d.RegionCode,d.CityCode,d.AreaCode,region,city,area)||
		d.PreviousRegionCode!=""&&regionalScopeMatches(d.PreviousRegionCode,d.PreviousCityCode,d.PreviousAreaCode,region,city,area)
}

// BuildRegionalProviderSupplySnapshot returns a distinct-provider stock count.
// A mature event-time watermark is not a substitute for source coverage attestation.

type providerSupplyBaselineRevisionRow struct {
	ProviderID string `json:"provider_id"`
	ServiceAreaID string `json:"service_area_id"`
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code"`
	AreaCode string `json:"area_code"`
	Active bool `json:"active"`
	Version int `json:"version"`
	SourceUpdatedAt time.Time `json:"source_updated_at"`
}

type providerSupplyBaselineRevisionPayload struct {
	TenantID string `json:"tenant_id"`
	MarketCode string `json:"market_code"`
	TrafficClass string `json:"traffic_class"`
	CatalogVersion string `json:"catalog_version"`
	CatalogRevision string `json:"catalog_revision"`
	Rows []providerSupplyBaselineRevisionRow `json:"rows"`
}

func providerSupplyBaselineSourceRevision(tenantID,marketCode,trafficClass,catalogVersion,catalogRevision string, baselineEvents []RegionalProviderSupplyEvent) (string,*time.Time,error) {
	rows:=make([]providerSupplyBaselineRevisionRow,0,len(baselineEvents))
	var highWatermark *time.Time
	for _,event:=range baselineEvents {
		d:=event.Data
		if d.SourceUpdatedAt==nil { return "",nil,ErrProviderSupplySnapshotInput }
		updatedAt:=d.SourceUpdatedAt.UTC()
		rows=append(rows,providerSupplyBaselineRevisionRow{
			ProviderID:d.ProviderID,ServiceAreaID:d.ServiceAreaID,RegionCode:d.RegionCode,
			CityCode:d.CityCode,AreaCode:d.AreaCode,Active:d.Active,Version:d.Version,
			SourceUpdatedAt:updatedAt,
		})
		if highWatermark==nil||updatedAt.After(*highWatermark) {
			value:=updatedAt
			highWatermark=&value
		}
	}
	sort.Slice(rows,func(i,j int)bool{
		if rows[i].ProviderID!=rows[j].ProviderID{return rows[i].ProviderID<rows[j].ProviderID}
		return rows[i].ServiceAreaID<rows[j].ServiceAreaID
	})
	payload:=providerSupplyBaselineRevisionPayload{
		TenantID:tenantID,MarketCode:marketCode,TrafficClass:trafficClass,
		CatalogVersion:catalogVersion,CatalogRevision:catalogRevision,Rows:rows,
	}
	raw,err:=json.Marshal(payload)
	if err!=nil{return "",nil,err}
	sum:=sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]),highWatermark,nil
}

func providerSupplyBaselineID(tenantID,marketCode,sourceRevision string) string {
	sum:=sha256.Sum256([]byte("provider.service_area_baseline.v1\x00"+tenantID+"\x00"+marketCode+"\x00"+sourceRevision))
	return "psa-"+hex.EncodeToString(sum[:16])
}

func providerServiceAreaBaselineEventDataErrorCode(d providerSupplyEventData) string {
	if strings.TrimSpace(d.ProviderID)==""||d.ProviderID!=strings.TrimSpace(d.ProviderID)||
		strings.TrimSpace(d.ServiceAreaID)==""||d.ServiceAreaID!=strings.TrimSpace(d.ServiceAreaID) {
		return "invalid_provider_service_area_baseline_identity"
	}
	if !providerServiceAreaBaselineIDPattern.MatchString(d.BaselineID)||
		!providerServiceAreaSHA256Pattern.MatchString(d.SourceRevision)||
		!providerServiceAreaSHA256Pattern.MatchString(d.CatalogRevision)||
		strings.TrimSpace(d.CatalogVersion)==""||len(d.CatalogVersion)>120 {
		return "invalid_provider_service_area_baseline_revision"
	}
	if d.BaselineAt==nil||d.BaselineAt.IsZero()||d.SourceUpdatedAt==nil||
		d.SourceUpdatedAt.IsZero()||d.SourceUpdatedAt.After(*d.BaselineAt) {
		return "invalid_provider_service_area_baseline_time"
	}
	if d.Version<1||!geographyNodeCodePattern.MatchString(d.RegionCode)||
		!geographyNodeCodePattern.MatchString(d.CityCode)||!geographyNodeCodePattern.MatchString(d.AreaCode) {
		return "invalid_provider_service_area_baseline_state"
	}
	return ""
}

func providerSupplyCoverageAttestationErrorCode(attestation *RegionalProviderSupplyCoverageAttestation,tenantID,marketCode string,snapshotAt time.Time) string {
	if attestation==nil{return "missing_provider_service_area_coverage_attestation"}
	if strings.TrimSpace(attestation.EventID)==""||
		!providerServiceAreaBaselineIDPattern.MatchString(attestation.BaselineID)||
		!providerServiceAreaSHA256Pattern.MatchString(attestation.SourceRevision)||
		!providerServiceAreaSHA256Pattern.MatchString(attestation.CatalogRevision)||
		strings.TrimSpace(attestation.CatalogVersion)==""||len(attestation.CatalogVersion)>120||
		attestation.ExpectedAreaCount<0||attestation.ExpectedAreaCount>10000 {
		return "invalid_provider_service_area_coverage_attestation"
	}
	if attestation.BaselineAt.IsZero()||attestation.BaselineAt.After(snapshotAt)||
		(attestation.SourceHighWatermark!=nil&&(attestation.SourceHighWatermark.IsZero()||attestation.SourceHighWatermark.After(attestation.BaselineAt))) {
		return "invalid_provider_service_area_coverage_time"
	}
	if providerSupplyBaselineID(tenantID,marketCode,attestation.SourceRevision)!=attestation.BaselineID {
		return "provider_service_area_coverage_baseline_id_mismatch"
	}
	return ""
}

func BuildRegionalProviderSupplySnapshot(
	tenantID,marketCode,trafficClass,regionCode,cityCode,areaCode string,
	snapshotAt time.Time,sourceComplete,correctionRequired bool,
	quarantinedEvents int,coverageAttestation *RegionalProviderSupplyCoverageAttestation,
	events []RegionalProviderSupplyEvent,
)(RegionalProviderSupplySnapshot,error){
	tenantID,marketCode,trafficClass=strings.TrimSpace(tenantID),strings.TrimSpace(marketCode),strings.TrimSpace(trafficClass)
	regionCode,cityCode,areaCode=strings.TrimSpace(regionCode),strings.TrimSpace(cityCode),strings.TrimSpace(areaCode)
	if tenantID==""||!marketCodePattern.MatchString(marketCode)||!validProviderSupplyTrafficClass(trafficClass)||
		!geographyNodeCodePattern.MatchString(regionCode)||(cityCode!=""&&!geographyNodeCodePattern.MatchString(cityCode))||
		(areaCode!=""&&!geographyNodeCodePattern.MatchString(areaCode))||(areaCode!=""&&cityCode=="")||
		snapshotAt.IsZero()||quarantinedEvents<0{return RegionalProviderSupplySnapshot{},ErrProviderSupplySnapshotInput}
	result:=RegionalProviderSupplySnapshot{TenantID:tenantID,MarketCode:marketCode,TrafficClass:trafficClass,
		RegionCode:regionCode,CityCode:cityCode,AreaCode:areaCode,ScopeLevel:"region",SnapshotAt:snapshotAt.UTC(),
		PolicyVersion:ProviderSupplyPolicyVersion,SourceCoverageStatus:"unattested",QuarantinedEventCount:quarantinedEvents,Status:"unavailable"}
	if cityCode!=""{result.ScopeLevel="city"};if areaCode!=""{result.ScopeLevel="area"}
	if coverageAttestation!=nil {
		result.BaselineID=coverageAttestation.BaselineID
		result.SourceRevision=coverageAttestation.SourceRevision
		result.CatalogVersion=coverageAttestation.CatalogVersion
		result.CatalogRevision=coverageAttestation.CatalogRevision
		baselineAt:=coverageAttestation.BaselineAt.UTC()
		result.BaselineAt=&baselineAt
		result.SourceHighWatermark=coverageAttestation.SourceHighWatermark
		result.ExpectedAreaCount=coverageAttestation.ExpectedAreaCount
	}

	unique:=map[string]RegionalProviderSupplyEvent{}
	for _,e:=range events{
		if strings.TrimSpace(e.TenantID)!=tenantID{continue}
		if strings.TrimSpace(e.ID)==""||e.ID!=strings.TrimSpace(e.ID)||e.MarketCode!=strings.TrimSpace(e.MarketCode)||
			!marketCodePattern.MatchString(e.MarketCode)||!validProviderSupplyTrafficClass(e.TrafficClass)||
			strings.TrimSpace(e.Data.ProviderID)==""||e.Data.ProviderID!=strings.TrimSpace(e.Data.ProviderID)||e.OccurredAt.IsZero(){
			result.QuarantinedEventCount++;continue
		}
		if prior,ok:=unique[e.ID];ok{if prior.Type!=e.Type||prior.MarketCode!=e.MarketCode||prior.TrafficClass!=e.TrafficClass||
			!prior.OccurredAt.Equal(e.OccurredAt)||!sameProviderSupplyEventData(prior.Data,e.Data){result.QuarantinedEventCount++};continue}
		unique[e.ID]=e
	}
	ordered:=make([]RegionalProviderSupplyEvent,0,len(unique))
	for _,e:=range unique{
		if e.MarketCode!=marketCode||e.TrafficClass!=trafficClass||e.OccurredAt.After(snapshotAt){continue}
		switch e.Type{
		case "provider.verified","provider.activated","provider.deactivated","provider.revoked":
		case "provider.service_area_changed":
			if reason:=providerServiceAreaEventDataErrorCode(e.Data);reason!=""{result.QuarantinedEventCount++;continue}
			if coverageAttestation!=nil&&!e.OccurredAt.After(coverageAttestation.BaselineAt){continue}
		case "provider.service_area_baseline":
			if reason:=providerServiceAreaBaselineEventDataErrorCode(e.Data);reason!=""{result.QuarantinedEventCount++;continue}
			if coverageAttestation==nil||e.Data.BaselineID!=coverageAttestation.BaselineID{continue}
			if e.Data.SourceRevision!=coverageAttestation.SourceRevision||e.Data.CatalogVersion!=coverageAttestation.CatalogVersion||
				e.Data.CatalogRevision!=coverageAttestation.CatalogRevision||e.Data.BaselineAt==nil||
				!e.Data.BaselineAt.Equal(coverageAttestation.BaselineAt)||!e.OccurredAt.Equal(coverageAttestation.BaselineAt) {
				result.SourceCoverageGapCount++;continue
			}
		default:result.QuarantinedEventCount++;continue
		}
		ordered=append(ordered,e)
	}
	sort.Slice(ordered,func(i,j int)bool{if ordered[i].OccurredAt.Equal(ordered[j].OccurredAt){return ordered[i].ID<ordered[j].ID};return ordered[i].OccurredAt.Before(ordered[j].OccurredAt)})
	result.SourceEventCount=len(ordered)

	baselineEvents:=make([]RegionalProviderSupplyEvent,0)
	baselineAreaKeys:=map[string]bool{}
	for _,e:=range ordered{
		if e.Type!="provider.service_area_baseline"{continue}
		key:=e.Data.ProviderID+"\x00"+e.Data.ServiceAreaID
		if baselineAreaKeys[key]{result.SourceCoverageGapCount++;continue}
		baselineAreaKeys[key]=true
		baselineEvents=append(baselineEvents,e)
	}
	result.ObservedBaselineAreaCount=len(baselineEvents)
	attestationReason:=providerSupplyCoverageAttestationErrorCode(coverageAttestation,tenantID,marketCode,snapshotAt)
	if attestationReason=="" {
		revision,highWatermark,revisionErr:=providerSupplyBaselineSourceRevision(
			tenantID,marketCode,trafficClass,coverageAttestation.CatalogVersion,
			coverageAttestation.CatalogRevision,baselineEvents,
		)
		if revisionErr!=nil||revision!=coverageAttestation.SourceRevision||
			coverageAttestation.ExpectedAreaCount!=len(baselineEvents)||
			!sameOptionalProviderSupplyTime(highWatermark,coverageAttestation.SourceHighWatermark) {
			attestationReason="provider_service_area_coverage_row_set_mismatch"
		}
	}
	if attestationReason=="" {
		result.SourceCoverageStatus="attested"
	} else {
		result.SourceCoverageGapCount++
		result.SourceCoverageStatus="unattested"
	}

	if !sourceComplete||result.QuarantinedEventCount>0{result.Status="incomplete";return result,nil}
	if correctionRequired{result.Status="correction_required";return result,nil}
	if len(ordered)==0 {
		if result.SourceCoverageStatus=="attested"&&result.ExpectedAreaCount==0{return result,nil}
		if result.SourceCoverageStatus=="unattested"{result.Status="incomplete"}
		return result,nil
	}

	type instantKey struct{providerID,at string}
	type areaInstantKey struct{providerID,areaID,at string}
	lifecycleChanges:=map[instantKey]map[string]bool{}
	areaChanges:=map[areaInstantKey]providerSupplyEventData{}
	for _,e:=range ordered{
		at:=e.OccurredAt.UTC().Format(time.RFC3339Nano)
		if e.Type=="provider.service_area_changed"{
			k:=areaInstantKey{e.Data.ProviderID,e.Data.ServiceAreaID,at}
			if prior,ok:=areaChanges[k];ok&&!sameProviderSupplyEventData(prior,e.Data){result.QuarantinedEventCount++}else{areaChanges[k]=e.Data}
			continue
		}
		if e.Type=="provider.service_area_baseline"{continue}
		k:=instantKey{e.Data.ProviderID,at};changes:=map[string]bool{}
		switch e.Type{case "provider.verified":changes["verified"]=true;case "provider.activated":changes["active"]=true;case "provider.deactivated":changes["active"]=false;case "provider.revoked":changes["verified"]=false;changes["active"]=false}
		if lifecycleChanges[k]==nil{lifecycleChanges[k]=map[string]bool{}}
		for dim,val:=range changes{if old,ok:=lifecycleChanges[k][dim];ok&&old!=val{result.QuarantinedEventCount++};lifecycleChanges[k][dim]=val}
	}
	if result.QuarantinedEventCount>0{result.Status="incomplete";return result,nil}

	lifecycle:=map[string]providerLifecycleState{}
	areas:=map[string]regionalServiceAreaState{}
	for _,e:=range ordered{
		if e.Type!="provider.service_area_changed"&&e.Type!="provider.service_area_baseline"{
			result.LifecycleEventCount++;st:=lifecycle[e.Data.ProviderID]
			switch e.Type{case "provider.verified":st.verified=true;case "provider.activated":st.active=true;case "provider.deactivated":st.active=false;case "provider.revoked":st.verified=false;st.active=false}
			lifecycle[e.Data.ProviderID]=st;continue
		}
		d:=e.Data
		if regionalServiceAreaEventAffectsScope(d,regionCode,cityCode,areaCode){result.ServiceAreaEventCount++}
		key:=d.ProviderID+"\x00"+d.ServiceAreaID
		next:=regionalServiceAreaState{RegionCode:d.RegionCode,CityCode:d.CityCode,AreaCode:d.AreaCode,Active:d.Active,Version:d.Version}
		if e.Type=="provider.service_area_baseline"{
			if prior,ok:=areas[key];ok{if prior!=next{result.SourceCoverageGapCount++};continue}
			areas[key]=next
			continue
		}
		if d.Action=="created"{if prior,ok:=areas[key];ok{if prior!=next{result.SourceCoverageGapCount++};continue};areas[key]=next;continue}
		prev:=regionalServiceAreaState{RegionCode:d.PreviousRegionCode,CityCode:d.PreviousCityCode,AreaCode:d.PreviousAreaCode,Active:*d.PreviousActive,Version:*d.PreviousVersion}
		if prior,ok:=areas[key];ok&&(prior.Version>prev.Version||(prior.Version==prev.Version&&prior!=prev)){result.SourceCoverageGapCount++;continue}
		areas[key]=prev;areas[key]=next
	}
	// A missing or mismatched coverage marker keeps the snapshot incomplete,
	// but the observed event stream may still provide a useful provisional
	// count. Consumers must gate on Status and never treat this count as final.
	if result.SourceCoverageStatus=="attested"&&result.ExpectedAreaCount==0{return result,nil}
	providers:=map[string]struct{}{}
	for key,a:=range areas{
		if !a.Active||!regionalScopeMatches(a.RegionCode,a.CityCode,a.AreaCode,regionCode,cityCode,areaCode){continue}
		providerID,_,ok:=strings.Cut(key,"\x00");if !ok{continue}
		st:=lifecycle[providerID];if st.verified&&st.active{providers[providerID]=struct{}{}}
	}
	result.VerifiedActiveCount=len(providers)
	if result.SourceCoverageGapCount>0||result.SourceCoverageStatus!="attested"{
		result.Status="incomplete"
		return result,nil
	}
	result.Status="available"
	return result,nil
}

func sameOptionalProviderSupplyTime(a,b *time.Time) bool {
	if a==nil||b==nil{return a==nil&&b==nil}
	return a.Equal(*b)
}
