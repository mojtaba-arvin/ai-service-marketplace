package marketplace

import (
    "context"
    "encoding/json"
    "errors"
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
    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil { return ProviderServiceArea{},false,err }
    tenantID := strings.TrimSpace(actor.TenantID)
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
    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil { return ProviderServiceArea{},err }
    tenantID := strings.TrimSpace(actor.TenantID)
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
    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil { return ProviderServiceArea{},err }
    var item ProviderServiceArea
    err = tx.QueryRow(ctx,`
        SELECT id,COALESCE(market_code,''),region_code,city_code,area_code,active,version,created_at,updated_at,deactivated_at
        FROM provider_service_areas WHERE id=$1 AND provider_id=$2 FOR UPDATE
    `,id,providerID).Scan(&item.ID,&item.MarketCode,&item.RegionCode,&item.CityCode,&item.AreaCode,&item.Active,
        &item.Version,&item.CreatedAt,&item.UpdatedAt,&item.DeactivatedAt)
    if errors.Is(err,pgx.ErrNoRows) { return ProviderServiceArea{},ErrProviderServiceAreaNotFound }
    if err != nil { return ProviderServiceArea{},err }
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
    var tenantID string
    if err = tx.QueryRow(ctx,`SELECT tenant_id FROM provider_profiles WHERE id=$1`,providerID).Scan(&tenantID); err != nil {
        return ProviderServiceArea{},err
    }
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
