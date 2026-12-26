package marketplace

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "errors"
    "sort"
    "strings"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgconn"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var (
    ErrProviderServiceAreaNotFound = errors.New("provider service area not found")
    ErrProviderServiceAreaPreconditionRequired = errors.New("provider service area version is required")
    ErrInvalidProviderServiceAreaVersion = errors.New("invalid provider service area version")
    ErrProviderServiceAreaVersionConflict = errors.New("provider service area version conflict")
    ErrProviderServiceAreaAlreadyExists = errors.New("provider service area already exists")
    ErrProviderServiceAreaMarketUnavailable = errors.New("provider must have active membership in an enabled market")
)

type ProviderServiceArea struct {
    ID string `json:"id"`
    MarketCode string `json:"market_code"`
    RegionCode string `json:"region_code"`
    CityCode string `json:"city_code"`
    AreaCode string `json:"area_code"`
    Active bool `json:"active"`
    Version int `json:"version"`
    CreatedAt time.Time `json:"created_at"`
    UpdatedAt time.Time `json:"updated_at"`
    DeactivatedAt *time.Time `json:"deactivated_at,omitempty"`
}

func normalizeProviderServiceAreaInput(marketCode, regionCode, cityCode, areaCode string) (string,string,string,string,error) {
    marketCode,err := normalizeProviderMarketCode(marketCode)
    if err != nil { return "","","","",err }
    regionCode = strings.TrimSpace(regionCode)
    cityCode = strings.TrimSpace(cityCode)
    areaCode = strings.TrimSpace(areaCode)
    if !geographyNodeCodePattern.MatchString(regionCode) ||
       !geographyNodeCodePattern.MatchString(cityCode) ||
       !geographyNodeCodePattern.MatchString(areaCode) {
        return "","","","",ErrInvalidGeographyRequest
    }
    return marketCode,regionCode,cityCode,areaCode,nil
}

func validateProviderServiceAreaCatalog(directory, marketCode, regionCode, cityCode, areaCode string) error {
    catalog,err := LoadGeographyCatalog(directory,marketCode)
    if err != nil { return err }
    return validateProviderServiceAreaCatalogSnapshot(catalog,regionCode,cityCode,areaCode)
}

func validateProviderServiceAreaCatalogSnapshot(catalog GeographyCatalog, regionCode, cityCode, areaCode string) error {
    region,ok := catalog.nodes[regionCode]
    if !ok || region.Level != GeographyLevelRegion || region.Active == nil || !*region.Active {
        return ErrGeographyNodeUnavailable
    }
    city,ok := catalog.nodes[cityCode]
    if !ok || city.Level != GeographyLevelCity || city.Active == nil || !*city.Active ||
       city.ParentCode == nil || *city.ParentCode != regionCode {
        return ErrGeographyNodeUnavailable
    }
    area,ok := catalog.nodes[areaCode]
    if !ok || area.Level != GeographyLevelArea || area.Active == nil || !*area.Active ||
       area.ParentCode == nil || *area.ParentCode != cityCode {
        return ErrGeographyNodeUnavailable
    }
    return nil
}

// lockProviderServiceAreaScopeTx is shared by baseline generation and all
// membership/service-area mutations. Call it before acquiring row locks so the
// baseline and mutation paths cannot invert their PostgreSQL lock order.
func lockProviderServiceAreaScopeTx(ctx context.Context, tx pgx.Tx, tenantID, marketCode string) error {
    tenantID = strings.TrimSpace(tenantID)
    marketCode = strings.TrimSpace(marketCode)
    if tenantID == "" {
        return ErrForbidden
    }
    if marketCode == "" {
        return ErrInvalidGeographyRequest
    }
    _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))`, tenantID, marketCode)
    return err
}

func lockActiveProviderMarketTx(ctx context.Context, tx pgx.Tx, providerID, tenantID, marketCode string) error {
    var active,enabled bool
    err := tx.QueryRow(ctx,`
        SELECT pm.active,m.enabled
        FROM provider_market_memberships pm
        JOIN markets m ON m.code=pm.market_code
        WHERE pm.provider_id=$1 AND pm.tenant_id=$2 AND pm.market_code=$3
        FOR SHARE OF pm,m
    `,providerID,tenantID,marketCode).Scan(&active,&enabled)
    if errors.Is(err,pgx.ErrNoRows) || (err == nil && (!active || !enabled)) {
        return ErrProviderServiceAreaMarketUnavailable
    }
    return err
}

func (s *Store) ListProviderServiceAreas(ctx context.Context, actor Actor) ([]ProviderServiceArea,error) {
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil { return nil,err }
    defer tx.Rollback(ctx)
    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,false)
    if err != nil { return nil,err }
    rows,err := tx.Query(ctx,`
        SELECT id,COALESCE(market_code,''),region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
        FROM provider_service_areas
        WHERE provider_id=$1
        ORDER BY COALESCE(market_code,''),region_code,city_code,area_code,id
    `,providerID)
    if err != nil { return nil,err }
    items := make([]ProviderServiceArea,0)
    for rows.Next() {
        var item ProviderServiceArea
        if err = rows.Scan(&item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,
            &item.Active,&item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt); err != nil {
            rows.Close()
            return nil,err
        }
        items = append(items,item)
    }
    if err = rows.Err(); err != nil { rows.Close(); return nil,err }
    rows.Close()
    if err = tx.Commit(ctx); err != nil { return nil,err }
    return items,nil
}

func (s *Store) CreateProviderServiceArea(ctx context.Context, actor Actor, rawMarketCode, rawRegionCode, rawCityCode, rawAreaCode string) (ProviderServiceArea,bool,error) {
    marketCode,regionCode,cityCode,areaCode,err := normalizeProviderServiceAreaInput(rawMarketCode,rawRegionCode,rawCityCode,rawAreaCode)
    if err != nil { return ProviderServiceArea{},false,err }
    if err = validateProviderServiceAreaCatalog(GeographyCatalogDirectory(),marketCode,regionCode,cityCode,areaCode); err != nil {
        return ProviderServiceArea{},false,err
    }
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil { return ProviderServiceArea{},false,err }
    defer tx.Rollback(ctx)
    tenantID := strings.TrimSpace(actor.TenantID)
    if err = lockProviderServiceAreaScopeTx(ctx,tx,tenantID,marketCode); err != nil { return ProviderServiceArea{},false,err }
    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil { return ProviderServiceArea{},false,err }
    if err = lockActiveProviderMarketTx(ctx,tx,providerID,tenantID,marketCode); err != nil { return ProviderServiceArea{},false,err }

    var item ProviderServiceArea
    err = tx.QueryRow(ctx,`
        SELECT id,market_code,region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
        FROM provider_service_areas
        WHERE provider_id=$1 AND market_code=$2 AND region_code=$3 AND city_code=$4 AND area_code=$5
        FOR UPDATE
    `,providerID,marketCode,regionCode,cityCode,areaCode).Scan(
        &item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt,
    )
    if err == nil {
        if item.Active {
            if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},false,err }
            return item,false,nil
        }
        previous := item
        err = tx.QueryRow(ctx,`
            UPDATE provider_service_areas
            SET active=true,version=version+1,updated_by_identity_id=$2,updated_at=now(),deactivated_at=NULL
            WHERE id=$1
            RETURNING id,market_code,region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
        `,item.ID,actor.SubjectID).Scan(
            &item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
            &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt,
        )
        if err != nil { return ProviderServiceArea{},false,err }
        if err = insertProviderServiceAreaAudit(ctx,tx,actor,providerID,tenantID,item,"reactivated",&previous); err != nil {
            return ProviderServiceArea{},false,err
        }
        if err = appendProviderServiceAreaChangedEvent(ctx,tx,providerID,tenantID,item,"reactivated",&previous); err != nil {
            return ProviderServiceArea{},false,err
        }
        if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},false,err }
        return item,false,nil
    }
    if !errors.Is(err,pgx.ErrNoRows) { return ProviderServiceArea{},false,err }

    id,err := newID()
    if err != nil { return ProviderServiceArea{},false,err }
    err = tx.QueryRow(ctx,`
        INSERT INTO provider_service_areas(
            id,provider_id,country_code,region_code,city_code,area_code,active,
            market_code,version,created_by_identity_id,updated_by_identity_id,updated_at
        ) VALUES($1,$2,$3,$4,$5,$6,true,$3,1,$7,$7,now())
        RETURNING id,market_code,region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
    `,id,providerID,marketCode,regionCode,cityCode,areaCode,actor.SubjectID).Scan(
        &item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt,
    )
    if err != nil { return ProviderServiceArea{},false,err }
    if err = insertProviderServiceAreaAudit(ctx,tx,actor,providerID,tenantID,item,"created",nil); err != nil {
        return ProviderServiceArea{},false,err
    }
    if err = appendProviderServiceAreaChangedEvent(ctx,tx,providerID,tenantID,item,"created",nil); err != nil {
        return ProviderServiceArea{},false,err
    }
    if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},false,err }
    return item,true,nil
}

func (s *Store) UpdateProviderServiceArea(ctx context.Context, actor Actor, id, rawMarketCode, rawRegionCode, rawCityCode, rawAreaCode string, expectedVersion int) (ProviderServiceArea,error) {
    marketCode,regionCode,cityCode,areaCode,err := normalizeProviderServiceAreaInput(rawMarketCode,rawRegionCode,rawCityCode,rawAreaCode)
    if err != nil { return ProviderServiceArea{},err }
    if expectedVersion < 1 { return ProviderServiceArea{},ErrProviderServiceAreaPreconditionRequired }
    if err = validateProviderServiceAreaCatalog(GeographyCatalogDirectory(),marketCode,regionCode,cityCode,areaCode); err != nil {
        return ProviderServiceArea{},err
    }
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil { return ProviderServiceArea{},err }
    defer tx.Rollback(ctx)
    tenantID := strings.TrimSpace(actor.TenantID)
    if err = lockProviderServiceAreaScopeTx(ctx,tx,tenantID,marketCode); err != nil { return ProviderServiceArea{},err }
    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil { return ProviderServiceArea{},err }
    var item ProviderServiceArea
    err = tx.QueryRow(ctx,`
        SELECT id,market_code,region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
        FROM provider_service_areas
        WHERE id=$1 AND provider_id=$2
        FOR UPDATE
    `,id,providerID).Scan(&item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt)
    if errors.Is(err,pgx.ErrNoRows) { return ProviderServiceArea{},ErrProviderServiceAreaNotFound }
    if err != nil { return ProviderServiceArea{},err }
    if item.Version != expectedVersion { return ProviderServiceArea{},ErrProviderServiceAreaVersionConflict }
    if item.MarketCode != marketCode { return ProviderServiceArea{},ErrProviderServiceAreaMarketUnavailable }
    if err = lockActiveProviderMarketTx(ctx,tx,providerID,tenantID,marketCode); err != nil { return ProviderServiceArea{},err }
    if !item.Active { return ProviderServiceArea{},ErrProviderServiceAreaNotFound }
    if item.RegionCode == regionCode && item.CityCode == cityCode && item.AreaCode == areaCode {
        if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},err }
        return item,nil
    }
    previous := item
    err = tx.QueryRow(ctx,`
        UPDATE provider_service_areas
        SET region_code=$2,city_code=$3,area_code=$4,version=version+1,
            updated_by_identity_id=$5,updated_at=now()
        WHERE id=$1
        RETURNING id,market_code,region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
    `,id,regionCode,cityCode,areaCode,actor.SubjectID).Scan(
        &item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt)
    if err != nil {
        var pgErr *pgconn.PgError
        if errors.As(err,&pgErr) && pgErr.Code=="23505" && pgErr.ConstraintName=="provider_service_areas_market_tuple_uidx" {
            return ProviderServiceArea{},ErrProviderServiceAreaAlreadyExists
        }
        return ProviderServiceArea{},err
    }
    if err = insertProviderServiceAreaAudit(ctx,tx,actor,providerID,tenantID,item,"updated",&previous); err != nil {
        return ProviderServiceArea{},err
    }
    if err = appendProviderServiceAreaChangedEvent(ctx,tx,providerID,tenantID,item,"updated",&previous); err != nil {
        return ProviderServiceArea{},err
    }
    if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},err }
    return item,nil
}

func (s *Store) DeactivateProviderServiceArea(ctx context.Context, actor Actor, id string, expectedVersion int) (ProviderServiceArea,error) {
    if expectedVersion < 0 { return ProviderServiceArea{},ErrInvalidProviderServiceAreaVersion }
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil { return ProviderServiceArea{},err }
    defer tx.Rollback(ctx)
    tenantID := strings.TrimSpace(actor.TenantID)
    if actor.Role != RoleProfessional || actor.SubjectID == "" || tenantID == "" {
        return ProviderServiceArea{},ErrForbidden
    }
    // Read the immutable market scope without taking row locks so the shared
    // tenant/market baseline lock is always acquired before profile/area locks.
    var providerID string
    err = tx.QueryRow(ctx,`SELECT id FROM provider_profiles WHERE identity_id=$1 AND tenant_id=$2`,actor.SubjectID,tenantID).Scan(&providerID)
    if errors.Is(err,pgx.ErrNoRows) { return ProviderServiceArea{},ErrProviderNotFound }
    if err != nil { return ProviderServiceArea{},err }
    var scopeMarketCode string
    err = tx.QueryRow(ctx,`SELECT COALESCE(market_code,'') FROM provider_service_areas WHERE id=$1 AND provider_id=$2`,id,providerID).Scan(&scopeMarketCode)
    if errors.Is(err,pgx.ErrNoRows) { return ProviderServiceArea{},ErrProviderServiceAreaNotFound }
    if err != nil { return ProviderServiceArea{},err }
    if scopeMarketCode != "" {
        if err = lockProviderServiceAreaScopeTx(ctx,tx,tenantID,scopeMarketCode); err != nil {
            return ProviderServiceArea{},err
        }
    }
    providerID,err = providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil { return ProviderServiceArea{},err }
    var item ProviderServiceArea
    err = tx.QueryRow(ctx,`
        SELECT id,COALESCE(market_code,''),region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
        FROM provider_service_areas WHERE id=$1 AND provider_id=$2 FOR UPDATE
    `,id,providerID).Scan(&item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt)
    if errors.Is(err,pgx.ErrNoRows) { return ProviderServiceArea{},ErrProviderServiceAreaNotFound }
    if err != nil { return ProviderServiceArea{},err }
    if item.MarketCode != scopeMarketCode { return ProviderServiceArea{},ErrProviderServiceAreaMarketUnavailable }
    if !item.Active {
        if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},err }
        return item,nil
    }
    if expectedVersion == 0 { return ProviderServiceArea{},ErrProviderServiceAreaPreconditionRequired }
    if item.Version != expectedVersion { return ProviderServiceArea{},ErrProviderServiceAreaVersionConflict }
    previous := item
    err = tx.QueryRow(ctx,`
        UPDATE provider_service_areas
        SET active=false,version=version+1,updated_by_identity_id=$2,updated_at=now(),deactivated_at=now()
        WHERE id=$1
        RETURNING id,COALESCE(market_code,''),region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
    `,id,actor.SubjectID).Scan(&item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt)
    if err != nil { return ProviderServiceArea{},err }
    if err = insertProviderServiceAreaAudit(ctx,tx,actor,providerID,tenantID,item,"deactivated",&previous); err != nil {
        return ProviderServiceArea{},err
    }
    if err = appendProviderServiceAreaChangedEvent(ctx,tx,providerID,tenantID,item,"deactivated",&previous); err != nil {
        return ProviderServiceArea{},err
    }
    if err = tx.Commit(ctx); err != nil { return ProviderServiceArea{},err }
    return item,nil
}

func insertProviderServiceAreaAudit(ctx context.Context, tx pgx.Tx, actor Actor, providerID, tenantID string, item ProviderServiceArea, action string, previous *ProviderServiceArea) error {
    auditID,err := newID()
    if err != nil { return err }
    var previousRegion,previousCity,previousArea *string
    var previousActive *bool
    var previousVersion *int
    if previous != nil {
        previousRegion=&previous.RegionCode
        previousCity=&previous.CityCode
        previousArea=&previous.AreaCode
        previousActive=&previous.Active
        previousVersion=&previous.Version
    }
    var marketCode *string
    if item.MarketCode != "" { marketCode=&item.MarketCode }
    _,err = tx.Exec(ctx,`
        INSERT INTO provider_service_area_audit(
            id,service_area_id,provider_id,tenant_id,market_code,actor_identity_id,action,
            previous_region_code,previous_city_code,previous_area_code,new_region_code,new_city_code,new_area_code,
            previous_active,new_active,previous_version,new_version
        ) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
    `,auditID,item.ID,providerID,tenantID,marketCode,actor.SubjectID,action,
        previousRegion,previousCity,previousArea,item.RegionCode,item.CityCode,item.AreaCode,
        previousActive,item.Active,previousVersion,item.Version)
    return err
}


func appendProviderServiceAreaChangedEvent(ctx context.Context, tx pgx.Tx, providerID, tenantID string, item ProviderServiceArea, action string, previous *ProviderServiceArea) error {
    marketCode := strings.TrimSpace(item.MarketCode)
    if marketCode == "" || len(marketCode) != 2 {
        return nil
    }
    var trafficClass string
    if err := tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1 FOR SHARE`, marketCode).Scan(&trafficClass); err != nil {
        return err
    }
    // Match provider lifecycle event policy: an unclassified market is not
    // silently treated as production and does not emit analytics facts.
    if trafficClass == "" {
        return nil
    }
    if !validTrafficClass(trafficClass) {
        return ErrInvalidTrafficClass
    }
    data := map[string]any{
        "provider_id": providerID,
        "service_area_id": item.ID,
        "action": action,
        "region_code": item.RegionCode,
        "city_code": item.CityCode,
        "area_code": item.AreaCode,
        "active": item.Active,
        "version": item.Version,
    }
    if previous != nil {
        data["previous_region_code"] = previous.RegionCode
        data["previous_city_code"] = previous.CityCode
        data["previous_area_code"] = previous.AreaCode
        data["previous_active"] = previous.Active
        data["previous_version"] = previous.Version
    }
    payload, err := json.Marshal(data)
    if err != nil {
        return err
    }
    eventID, err := newID()
    if err != nil {
        return err
    }
    var occurredAt time.Time
    if err = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&occurredAt); err != nil {
        return err
    }
    _, err = outbox.AppendDomainEvent(ctx, tx, outbox.DomainEvent{
        ID: eventID,
        Type: "provider.service_area_changed",
        Version: 1,
        OccurredAt: occurredAt.UTC(),
        TenantID: tenantID,
        Aggregate: outbox.EventAggregate{Type: "provider_service_area", ID: item.ID},
        Data: json.RawMessage(payload),
        Metadata: map[string]string{"market_code": marketCode, "traffic_class": trafficClass},
    })
    return err
}

const (
    providerServiceAreaBaselineEventType = "provider.service_area_baseline"
    providerServiceAreaCoverageAttestedEventType = "provider.service_area_coverage_attested"
    maxProviderServiceAreaBaselineRows = 10000
)

var (
    ErrProviderServiceAreaBaselineTooLarge = errors.New("provider service-area baseline exceeds the bounded row limit")
    ErrProviderServiceAreaBaselineConflict = errors.New("provider service-area baseline marker conflicts with its deterministic revision")
    ErrProviderServiceAreaBaselineIncomplete = errors.New("provider service-area baseline rows exist without a coverage marker")
    ErrProviderServiceAreaTenantUnavailable = errors.New("provider service-area baseline tenant is unavailable")
)

type ProviderServiceAreaBaselineResult struct {
    BaselineID string `json:"baseline_id"`
    SourceRevision string `json:"source_revision"`
    CatalogVersion string `json:"catalog_version"`
    CatalogRevision string `json:"catalog_revision"`
    TrafficClass string `json:"traffic_class"`
    BaselineAt time.Time `json:"baseline_at"`
    SourceHighWatermark *time.Time `json:"source_high_watermark"`
    ExpectedAreaCount int `json:"expected_area_count"`
    AlreadyEmitted bool `json:"already_emitted"`
}

type providerServiceAreaBaselineRow struct {
    ID string
    ProviderID string
    TenantID string
    MarketCode string
    RegionCode string
    CityCode string
    AreaCode string
    Active bool
    Version int
    UpdatedAt time.Time
}

type providerServiceAreaBaselineRevisionRow struct {
    ProviderID string `json:"provider_id"`
    ServiceAreaID string `json:"service_area_id"`
    RegionCode string `json:"region_code"`
    CityCode string `json:"city_code"`
    AreaCode string `json:"area_code"`
    Active bool `json:"active"`
    Version int `json:"version"`
    SourceUpdatedAt time.Time `json:"source_updated_at"`
}

type providerServiceAreaBaselineRevisionPayload struct {
    TenantID string `json:"tenant_id"`
    MarketCode string `json:"market_code"`
    TrafficClass string `json:"traffic_class"`
    CatalogVersion string `json:"catalog_version"`
    CatalogRevision string `json:"catalog_revision"`
    Rows []providerServiceAreaBaselineRevisionRow `json:"rows"`
}

type providerServiceAreaCatalogRevisionNode struct {
    Code string `json:"code"`
    ParentCode *string `json:"parent_code"`
    Level string `json:"level"`
    Active *bool `json:"active"`
}

type providerServiceAreaBaselineEventData struct {
    ProviderID string `json:"provider_id"`
    ServiceAreaID string `json:"service_area_id"`
    BaselineID string `json:"baseline_id"`
    SourceRevision string `json:"source_revision"`
    CatalogVersion string `json:"catalog_version"`
    CatalogRevision string `json:"catalog_revision"`
    BaselineAt time.Time `json:"baseline_at"`
    SourceUpdatedAt time.Time `json:"source_updated_at"`
    RegionCode string `json:"region_code"`
    CityCode string `json:"city_code"`
    AreaCode string `json:"area_code"`
    Active bool `json:"active"`
    Version int `json:"version"`
}

type providerServiceAreaCoverageAttestedEventData struct {
    BaselineID string `json:"baseline_id"`
    SourceRevision string `json:"source_revision"`
    CatalogVersion string `json:"catalog_version"`
    CatalogRevision string `json:"catalog_revision"`
    BaselineAt time.Time `json:"baseline_at"`
    SourceHighWatermark *time.Time `json:"source_high_watermark"`
    ExpectedAreaCount int `json:"expected_area_count"`
}

func providerServiceAreaCatalogRevision(catalog GeographyCatalog) (string,error) {
    nodes := make([]providerServiceAreaCatalogRevisionNode,0,len(catalog.nodes))
    for code,node := range catalog.nodes {
        nodes = append(nodes,providerServiceAreaCatalogRevisionNode{
            Code:code,ParentCode:node.ParentCode,Level:string(node.Level),Active:node.Active,
        })
    }
    sort.Slice(nodes,func(i,j int) bool { return nodes[i].Code < nodes[j].Code })
    raw,err := json.Marshal(nodes)
    if err != nil { return "",err }
    sum := sha256.Sum256(raw)
    return hex.EncodeToString(sum[:]),nil
}

func providerServiceAreaBaselineSourceRevision(tenantID,marketCode,trafficClass,catalogVersion,catalogRevision string, rows []providerServiceAreaBaselineRow) (string,error) {
    revisionRows := make([]providerServiceAreaBaselineRevisionRow,0,len(rows))
    for _,row := range rows {
        revisionRows = append(revisionRows,providerServiceAreaBaselineRevisionRow{
            ProviderID:row.ProviderID,ServiceAreaID:row.ID,RegionCode:row.RegionCode,
            CityCode:row.CityCode,AreaCode:row.AreaCode,Active:row.Active,Version:row.Version,
            SourceUpdatedAt:row.UpdatedAt.UTC(),
        })
    }
    sort.Slice(revisionRows,func(i,j int) bool {
        if revisionRows[i].ProviderID != revisionRows[j].ProviderID {
            return revisionRows[i].ProviderID < revisionRows[j].ProviderID
        }
        return revisionRows[i].ServiceAreaID < revisionRows[j].ServiceAreaID
    })
    payload := providerServiceAreaBaselineRevisionPayload{
        TenantID:tenantID,MarketCode:marketCode,TrafficClass:trafficClass,
        CatalogVersion:catalogVersion,CatalogRevision:catalogRevision,Rows:revisionRows,
    }
    raw,err := json.Marshal(payload)
    if err != nil { return "",err }
    sum := sha256.Sum256(raw)
    return hex.EncodeToString(sum[:]),nil
}

func providerServiceAreaBaselineID(tenantID,marketCode,sourceRevision string) string {
    sum := sha256.Sum256([]byte("provider.service_area_baseline.v1\x00"+tenantID+"\x00"+marketCode+"\x00"+sourceRevision))
    return "psa-"+hex.EncodeToString(sum[:16])
}

func providerServiceAreaBaselineEventID(baselineID,serviceAreaID string) string {
    sum := sha256.Sum256([]byte(baselineID+"\x00"+serviceAreaID))
    return "psab-"+hex.EncodeToString(sum[:20])
}

func providerServiceAreaCoverageEventID(baselineID string) string {
    sum := sha256.Sum256([]byte("coverage\x00"+baselineID))
    return "psac-"+hex.EncodeToString(sum[:20])
}

// EmitProviderServiceAreaBaseline emits one bounded, deterministic current-state
// baseline for a tenant/market. It is an operator-triggered snapshot, not a
// replay of historical transitions. The coverage marker is appended last in
// the same transaction, so Analytics never sees a committed partial baseline.
func (s *Store) EmitProviderServiceAreaBaseline(ctx context.Context, tenantID, rawMarketCode string) (ProviderServiceAreaBaselineResult,error) {
    if s == nil || s.DB == nil { return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineIncomplete }
    tenantID = strings.TrimSpace(tenantID)
    if tenantID == "" || len(tenantID) > 120 { return ProviderServiceAreaBaselineResult{},ErrInvalidGeographyRequest }
    marketCode,err := normalizeProviderMarketCode(rawMarketCode)
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    // The provider-supply projection currently accepts only explicit ISO
    // alpha-2 market metadata; never emit a baseline it will quarantine.
    if len(marketCode) != 2 { return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaMarketUnavailable }

    catalog,err := LoadGeographyCatalog(GeographyCatalogDirectory(),marketCode)
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    catalogRevision,err := providerServiceAreaCatalogRevision(catalog)
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    if strings.TrimSpace(catalog.CatalogVersion) == "" { return ProviderServiceAreaBaselineResult{},ErrGeographyCatalogUnavailable }

    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    defer tx.Rollback(ctx)

    // Serialize baseline generation with every membership/service-area
    // mutation for this tenant/market. Mutations acquire this same advisory
    // lock before taking profile, membership, market, or service-area row locks.
    if err = lockProviderServiceAreaScopeTx(ctx,tx,tenantID,marketCode); err != nil {
        return ProviderServiceAreaBaselineResult{},err
    }
    var tenantExists bool
    if err = tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM identity_memberships WHERE tenant_id=$1 AND status='active')`,tenantID).Scan(&tenantExists); err != nil {
        return ProviderServiceAreaBaselineResult{},err
    }
    if !tenantExists { return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaTenantUnavailable }

    var trafficClass string
    var marketEnabled bool
    err = tx.QueryRow(ctx,`
        SELECT COALESCE(traffic_class,''),enabled
        FROM markets WHERE code=$1 FOR UPDATE
    `,marketCode).Scan(&trafficClass,&marketEnabled)
    if errors.Is(err,pgx.ErrNoRows) || (err == nil && !marketEnabled) {
        return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaMarketUnavailable
    }
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    if trafficClass == "" || !validTrafficClass(trafficClass) { return ProviderServiceAreaBaselineResult{},ErrInvalidTrafficClass }

    membershipRows,err := tx.Query(ctx,`
        SELECT provider_id
        FROM provider_market_memberships
        WHERE tenant_id=$1 AND market_code=$2 AND active=true
        ORDER BY provider_id
        FOR UPDATE
    `,tenantID,marketCode)
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    for membershipRows.Next() {
        var ignoredProviderID string
        if err = membershipRows.Scan(&ignoredProviderID); err != nil {
            membershipRows.Close()
            return ProviderServiceAreaBaselineResult{},err
        }
    }
    if err = membershipRows.Err(); err != nil {
        membershipRows.Close()
        return ProviderServiceAreaBaselineResult{},err
    }
    membershipRows.Close()

    rows,err := tx.Query(ctx,`
        SELECT psa.id,psa.provider_id,pp.tenant_id,psa.market_code,
               psa.region_code,psa.city_code,psa.area_code,psa.active,psa.version,psa.updated_at
        FROM provider_service_areas psa
        JOIN provider_profiles pp ON pp.id=psa.provider_id
        JOIN provider_market_memberships pm
          ON pm.provider_id=psa.provider_id AND pm.tenant_id=pp.tenant_id
         AND pm.market_code=psa.market_code AND pm.active=true
        WHERE pp.tenant_id=$1 AND psa.market_code=$2
        ORDER BY psa.provider_id,psa.id
        FOR SHARE OF psa,pp
    `,tenantID,marketCode)
    if err != nil { return ProviderServiceAreaBaselineResult{},err }

    baselineRows := make([]providerServiceAreaBaselineRow,0)
    seenIDs := make(map[string]bool)
    for rows.Next() {
        var row providerServiceAreaBaselineRow
        if err = rows.Scan(&row.ID,&row.ProviderID,&row.TenantID,&row.MarketCode,
            &row.RegionCode,&row.CityCode,&row.AreaCode,&row.Active,&row.Version,&row.UpdatedAt); err != nil {
            rows.Close()
            return ProviderServiceAreaBaselineResult{},err
        }
        if row.ID == "" || row.ProviderID == "" || row.TenantID != tenantID || row.MarketCode != marketCode ||
            row.Version < 1 || row.UpdatedAt.IsZero() || seenIDs[row.ID] {
            rows.Close()
            return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineConflict
        }
        if err = validateProviderServiceAreaCatalogSnapshot(catalog,row.RegionCode,row.CityCode,row.AreaCode); err != nil {
            rows.Close()
            return ProviderServiceAreaBaselineResult{},err
        }
        seenIDs[row.ID] = true
        baselineRows = append(baselineRows,row)
        if len(baselineRows) > maxProviderServiceAreaBaselineRows {
            rows.Close()
            return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineTooLarge
        }
    }
    if err = rows.Err(); err != nil {
        rows.Close()
        return ProviderServiceAreaBaselineResult{},err
    }
    rows.Close()

    var baselineAt time.Time
    if err = tx.QueryRow(ctx,`SELECT clock_timestamp()`).Scan(&baselineAt); err != nil {
        return ProviderServiceAreaBaselineResult{},err
    }
    baselineAt = baselineAt.UTC()

    var sourceHighWatermark *time.Time
    for _,row := range baselineRows {
        updatedAt := row.UpdatedAt.UTC()
        if sourceHighWatermark == nil || updatedAt.After(*sourceHighWatermark) {
            watermark := updatedAt
            sourceHighWatermark = &watermark
        }
    }

    sourceRevision,err := providerServiceAreaBaselineSourceRevision(
        tenantID,marketCode,trafficClass,catalog.CatalogVersion,catalogRevision,baselineRows,
    )
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    baselineID := providerServiceAreaBaselineID(tenantID,marketCode,sourceRevision)
    result := ProviderServiceAreaBaselineResult{
        BaselineID:baselineID,SourceRevision:sourceRevision,CatalogVersion:catalog.CatalogVersion,
        CatalogRevision:catalogRevision,TrafficClass:trafficClass,BaselineAt:baselineAt,
        SourceHighWatermark:sourceHighWatermark,ExpectedAreaCount:len(baselineRows),
    }

    var existingRaw []byte
    err = tx.QueryRow(ctx,`
        SELECT payload
        FROM outbox_events
        WHERE event_type=$1 AND aggregate_type='provider_service_area_coverage'
          AND aggregate_id=$2
        ORDER BY id DESC LIMIT 1
    `,providerServiceAreaCoverageAttestedEventType,baselineID).Scan(&existingRaw)
    if err == nil {
        var existing outbox.DomainEvent
        if json.Unmarshal(existingRaw,&existing) != nil { return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineConflict }
        var marker providerServiceAreaCoverageAttestedEventData
        if json.Unmarshal(existing.Data,&marker) != nil ||
            existing.ID != providerServiceAreaCoverageEventID(baselineID) ||
            existing.Type != providerServiceAreaCoverageAttestedEventType || existing.Version != 1 ||
            existing.TenantID != tenantID || existing.Aggregate.Type != "provider_service_area_coverage" ||
            existing.Aggregate.ID != baselineID || existing.Metadata["market_code"] != marketCode ||
            existing.Metadata["traffic_class"] != trafficClass ||
            marker.BaselineID != baselineID || marker.SourceRevision != sourceRevision ||
            marker.CatalogVersion != catalog.CatalogVersion || marker.CatalogRevision != catalogRevision ||
            marker.ExpectedAreaCount != len(baselineRows) || marker.BaselineAt.IsZero() ||
            !existing.OccurredAt.Equal(marker.BaselineAt) {
            return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineConflict
        }
        watermarkMatches := marker.SourceHighWatermark == nil && sourceHighWatermark == nil ||
            marker.SourceHighWatermark != nil && sourceHighWatermark != nil &&
                marker.SourceHighWatermark.Equal(*sourceHighWatermark)
        if !watermarkMatches { return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineConflict }
        var existingRowCount int
        if err = tx.QueryRow(ctx,`
            SELECT count(*) FROM outbox_events
            WHERE event_type=$1 AND payload->>'tenant_id'=$2
              AND payload->'data'->>'baseline_id'=$3
              AND payload->'metadata'->>'market_code'=$4
        `,providerServiceAreaBaselineEventType,tenantID,baselineID,marketCode).Scan(&existingRowCount); err != nil {
            return ProviderServiceAreaBaselineResult{},err
        }
        if existingRowCount != len(baselineRows) {
            return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineIncomplete
        }
        result.BaselineAt = marker.BaselineAt.UTC()
        result.SourceHighWatermark = marker.SourceHighWatermark
        result.AlreadyEmitted = true
        if err = tx.Commit(ctx); err != nil { return ProviderServiceAreaBaselineResult{},err }
        return result,nil
    }
    if !errors.Is(err,pgx.ErrNoRows) { return ProviderServiceAreaBaselineResult{},err }

    var orphanCount int
    if err = tx.QueryRow(ctx,`
        SELECT count(*) FROM outbox_events
        WHERE event_type=$1 AND payload->>'tenant_id'=$2
          AND payload->'data'->>'baseline_id'=$3
          AND payload->'metadata'->>'market_code'=$4
    `,providerServiceAreaBaselineEventType,tenantID,baselineID,marketCode).Scan(&orphanCount); err != nil {
        return ProviderServiceAreaBaselineResult{},err
    }
    if orphanCount != 0 { return ProviderServiceAreaBaselineResult{},ErrProviderServiceAreaBaselineIncomplete }

    for _,row := range baselineRows {
        data,marshalErr := json.Marshal(providerServiceAreaBaselineEventData{
            ProviderID:row.ProviderID,ServiceAreaID:row.ID,BaselineID:baselineID,
            SourceRevision:sourceRevision,CatalogVersion:catalog.CatalogVersion,
            CatalogRevision:catalogRevision,BaselineAt:baselineAt,SourceUpdatedAt:row.UpdatedAt.UTC(),
            RegionCode:row.RegionCode,CityCode:row.CityCode,AreaCode:row.AreaCode,
            Active:row.Active,Version:row.Version,
        })
        if marshalErr != nil { return ProviderServiceAreaBaselineResult{},marshalErr }
        event := outbox.DomainEvent{
            ID:providerServiceAreaBaselineEventID(baselineID,row.ID),
            Type:providerServiceAreaBaselineEventType,Version:1,OccurredAt:baselineAt,
            TenantID:tenantID,
            Aggregate:outbox.EventAggregate{Type:"provider_service_area_baseline",ID:row.ID},
            Data:data,Metadata:map[string]string{"market_code":marketCode,"traffic_class":trafficClass},
        }
        if _,err = outbox.AppendDomainEvent(ctx,tx,event); err != nil { return ProviderServiceAreaBaselineResult{},err }
    }

    markerData,err := json.Marshal(providerServiceAreaCoverageAttestedEventData{
        BaselineID:baselineID,SourceRevision:sourceRevision,CatalogVersion:catalog.CatalogVersion,
        CatalogRevision:catalogRevision,BaselineAt:baselineAt,SourceHighWatermark:sourceHighWatermark,
        ExpectedAreaCount:len(baselineRows),
    })
    if err != nil { return ProviderServiceAreaBaselineResult{},err }
    marker := outbox.DomainEvent{
        ID:providerServiceAreaCoverageEventID(baselineID),
        Type:providerServiceAreaCoverageAttestedEventType,Version:1,OccurredAt:baselineAt,
        TenantID:tenantID,
        Aggregate:outbox.EventAggregate{Type:"provider_service_area_coverage",ID:baselineID},
        Data:markerData,Metadata:map[string]string{"market_code":marketCode,"traffic_class":trafficClass},
    }
    if _,err = outbox.AppendDomainEvent(ctx,tx,marker); err != nil { return ProviderServiceAreaBaselineResult{},err }
    if err = tx.Commit(ctx); err != nil { return ProviderServiceAreaBaselineResult{},err }
    return result,nil
}
