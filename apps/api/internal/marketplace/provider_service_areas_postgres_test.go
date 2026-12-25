package marketplace

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

func providerServiceAreaBoolPointer(value bool) *bool { return &value }

func installProviderServiceAreaMigration(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
    t.Helper()
    for _,name:=range []string{"073_provider_service_area_lifecycle.sql"} {
        raw,err:=os.ReadFile(filepath.Join("..","..","migrations",name))
        if err!=nil { t.Fatal(err) }
        if _,err=execMigrationScript(ctx,pool,raw);err!=nil { t.Fatalf("apply %s: %v",name,err) }
    }
}

type providerServiceAreaEventEnvelope struct {
    ID string `json:"id"`
    Type string `json:"type"`
    Version int `json:"version"`
    OccurredAt time.Time `json:"occurred_at"`
    TenantID string `json:"tenant_id"`
    Aggregate struct {
        Type string `json:"type"`
        ID string `json:"id"`
    } `json:"aggregate"`
    Data map[string]any `json:"data"`
    Metadata map[string]string `json:"metadata"`
}

func providerServiceAreaEventCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, serviceAreaID string) int {
    t.Helper()
    var count int
    if err := pool.QueryRow(ctx, `
        SELECT count(*) FROM outbox_events
        WHERE aggregate_type='provider_service_area' AND aggregate_id=$1
          AND event_type='provider.service_area_changed'
    `, serviceAreaID).Scan(&count); err != nil {
        t.Fatal(err)
    }
    return count
}

func assertProviderServiceAreaEvent(t *testing.T, ctx context.Context, pool *pgxpool.Pool, serviceAreaID, providerID, tenantID, marketCode, action, regionCode, cityCode, areaCode string, version int, active bool, previousArea string, previousActive *bool) {
    t.Helper()
    var raw []byte
    if err := pool.QueryRow(ctx, `
        SELECT payload FROM outbox_events
        WHERE aggregate_type='provider_service_area' AND aggregate_id=$1
          AND event_type='provider.service_area_changed'
        ORDER BY id DESC LIMIT 1
    `, serviceAreaID).Scan(&raw); err != nil {
        t.Fatal(err)
    }
    var event providerServiceAreaEventEnvelope
    if err := json.Unmarshal(raw, &event); err != nil {
        t.Fatalf("decode provider service-area event: %v", err)
    }
    if event.ID == "" || event.Type != "provider.service_area_changed" || event.Version != 1 || event.OccurredAt.IsZero() ||
        event.TenantID != tenantID || event.Aggregate.Type != "provider_service_area" || event.Aggregate.ID != serviceAreaID {
        t.Fatalf("invalid provider service-area event envelope: %#v", event)
    }
    if event.Metadata["market_code"] != marketCode || event.Metadata["traffic_class"] != "test" {
        t.Fatalf("event market metadata = %#v; want market=%q traffic_class=test", event.Metadata, marketCode)
    }
    if event.Data["provider_id"] != providerID || event.Data["service_area_id"] != serviceAreaID ||
        event.Data["action"] != action || event.Data["region_code"] != regionCode ||
        event.Data["city_code"] != cityCode || event.Data["area_code"] != areaCode ||
        event.Data["active"] != active || event.Data["version"] != float64(version) {
        t.Fatalf("event data = %#v; want provider=%q action=%q scope=%s/%s/%s version=%d active=%v",
            event.Data, providerID, action, regionCode, cityCode, areaCode, version, active)
    }
    if previousArea != "" && event.Data["previous_area_code"] != previousArea {
        t.Fatalf("previous area = %#v; want %q", event.Data["previous_area_code"], previousArea)
    }
    if previousActive != nil && event.Data["previous_active"] != *previousActive {
        t.Fatalf("previous active = %#v; want %v", event.Data["previous_active"], *previousActive)
    }
    encoded, err := json.Marshal(event.Data)
    if err != nil {
        t.Fatal(err)
    }
    for _, forbidden := range []string{"phone", "email", "address", "latitude", "longitude", "credential", "evidence"} {
        if strings.Contains(strings.ToLower(string(encoded)), forbidden) {
            t.Fatalf("provider service-area event contains forbidden field token %q: %s", forbidden, encoded)
        }
    }
}

func enrollProviderMarketForTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *Store, actor Actor, marketCode string) {
    t.Helper()
    if _,err := pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES($1,'en','USD','UTC','service-area-test-1',true) ON CONFLICT(code) DO NOTHING`,marketCode); err != nil { t.Fatal(err) }
    if err := store.EnsureIdentityMembership(ctx,actor.SubjectID,actor.TenantID,RoleProfessional); err != nil { t.Fatal(err) }
    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err != nil { t.Fatal(err) }
}

func writeProviderServiceAreaCatalog(t *testing.T, marketCode string) {
    t.Helper()
    directory := t.TempDir()
    active := true
    one := 1
    region := "region-1"
    city := "city-1"
    document := map[string]any{
        "market_code":marketCode,
        "catalog_version":"service-area-test-1",
        "default_locale":"en",
        "supported_locales":[]string{"en"},
        "nodes":[]any{
            map[string]any{"code":region,"parent_code":nil,"level":"region","active":active,"sort_order":one,"labels":map[string]string{"en":"Region"}},
            map[string]any{"code":city,"parent_code":region,"level":"city","active":active,"sort_order":one,"labels":map[string]string{"en":"City"}},
            map[string]any{"code":"area-1","parent_code":city,"level":"area","active":active,"sort_order":one,"labels":map[string]string{"en":"Area"}},
            map[string]any{"code":"area-2","parent_code":city,"level":"area","active":active,"sort_order":2,"labels":map[string]string{"en":"Other area"}},
            map[string]any{"code":"muscat-region","parent_code":nil,"level":"region","active":active,"sort_order":3,"labels":map[string]string{"en":"Muscat Region"}},
            map[string]any{"code":"muscat-city","parent_code":"muscat-region","level":"city","active":active,"sort_order":3,"labels":map[string]string{"en":"Muscat City"}},
            map[string]any{"code":"al-khuwair","parent_code":"muscat-city","level":"area","active":active,"sort_order":3,"labels":map[string]string{"en":"Al Khuwair"}},
            map[string]any{"code":"test-region","parent_code":nil,"level":"region","active":active,"sort_order":4,"labels":map[string]string{"en":"Test Region"}},
            map[string]any{"code":"test-city","parent_code":"test-region","level":"city","active":active,"sort_order":4,"labels":map[string]string{"en":"Test City"}},
            map[string]any{"code":"test-area","parent_code":"test-city","level":"area","active":active,"sort_order":4,"labels":map[string]string{"en":"Test Area"}},
            map[string]any{"code":"region-2","parent_code":nil,"level":"region","active":active,"sort_order":5,"labels":map[string]string{"en":"Region Two"}},
            map[string]any{"code":"city-2","parent_code":"region-2","level":"city","active":active,"sort_order":5,"labels":map[string]string{"en":"City Two"}},
            map[string]any{"code":"area-3","parent_code":"city-2","level":"area","active":active,"sort_order":5,"labels":map[string]string{"en":"Area Three"}},
            map[string]any{"code":"area-4","parent_code":"city-2","level":"area","active":active,"sort_order":6,"labels":map[string]string{"en":"Area Four"}},
            map[string]any{"code":"area-5","parent_code":"city-2","level":"area","active":active,"sort_order":7,"labels":map[string]string{"en":"Area Five"}},
        },
    }
    raw,err := json.Marshal(document)
    if err != nil { t.Fatal(err) }
    if err = os.WriteFile(filepath.Join(directory,marketCode+".json"),raw,0600); err != nil { t.Fatal(err) }
    t.Setenv("GEOGRAPHY_CATALOG_DIR",directory)
}

func TestProviderServiceAreaLifecyclePostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-test-" + suffix
    actor,_,profile := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1999","Service area owner")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)
    writeProviderServiceAreaCatalog(t,marketCode)
    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err != nil {
        t.Fatalf("enroll provider market: %v",err)
    }

    first,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1")
    if err != nil || !created || !first.Active || first.Version != 1 || first.MarketCode != marketCode {
        t.Fatalf("create service area = %#v created=%v err=%v",first,created,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,first.ID); count != 1 {
        t.Fatalf("created service area produced %d canonical events; want 1",count)
    }
    assertProviderServiceAreaEvent(t,ctx,pool,first.ID,profile.ID,tenantID,marketCode,"created","region-1","city-1","area-1",1,true,"",nil)

    replay,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1")
    if err != nil || created || replay.ID != first.ID || replay.Version != 1 {
        t.Fatalf("idempotent create = %#v created=%v err=%v",replay,created,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,first.ID); count != 1 {
        t.Fatalf("idempotent create produced %d canonical events; want 1",count)
    }

    items,err := store.ListProviderServiceAreas(ctx,actor)
    if err != nil || len(items) != 1 || items[0].ID != first.ID {
        t.Fatalf("list service areas = %#v err=%v",items,err)
    }
    updated,err := store.UpdateProviderServiceArea(ctx,actor,first.ID,marketCode,"region-1","city-1","area-2",1)
    if err != nil || updated.Version != 2 || updated.AreaCode != "area-2" {
        t.Fatalf("update service area = %#v err=%v",updated,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,first.ID); count != 2 {
        t.Fatalf("updated service area produced %d canonical events; want 2",count)
    }
    assertProviderServiceAreaEvent(t,ctx,pool,first.ID,profile.ID,tenantID,marketCode,"updated","region-1","city-1","area-2",2,true,"area-1",providerServiceAreaBoolPointer(true))
    duplicateTarget,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1")
    if err != nil || !created { t.Fatalf("create duplicate target: %#v %v",duplicateTarget,err) }
    if _,err = store.UpdateProviderServiceArea(ctx,actor,first.ID,marketCode,"region-1","city-1","area-1",2); !errors.Is(err,ErrProviderServiceAreaAlreadyExists) {
        t.Fatalf("duplicate service-area update = %v; want conflict",err)
    }
    if _,err = store.UpdateProviderServiceArea(ctx,actor,"missing-service-area",marketCode,"region-1","city-1","area-1",1); !errors.Is(err,ErrProviderServiceAreaNotFound) {
        t.Fatalf("stale service-area ID = %v; want not found",err)
    }

    concurrentArea,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-2","city-2","area-3")
    if err != nil || !created { t.Fatalf("create concurrent service area: %#v %v",concurrentArea,err) }
    type updateResult struct { item ProviderServiceArea; err error }
    startUpdates := make(chan struct{})
    results := make(chan updateResult,2)
    for _,targetArea := range []string{"area-4","area-5"} {
        targetArea := targetArea
        go func() {
            <-startUpdates
            item,updateErr := store.UpdateProviderServiceArea(ctx,actor,concurrentArea.ID,marketCode,"region-2","city-2",targetArea,1)
            results <- updateResult{item:item,err:updateErr}
        }()
    }
    close(startUpdates)
    succeeded,conflicted := 0,0
    for range 2 {
        result := <-results
        if result.err == nil { succeeded++; continue }
        if errors.Is(result.err,ErrProviderServiceAreaVersionConflict) { conflicted++; continue }
        t.Fatalf("concurrent update returned unexpected error: %v",result.err)
    }
    if succeeded != 1 || conflicted != 1 {
        t.Fatalf("concurrent versioned updates: succeeded=%d conflicted=%d; want one each",succeeded,conflicted)
    }
    if _,err = store.UpdateProviderServiceArea(ctx,actor,first.ID,marketCode,"region-1","city-1","area-1",1); !errors.Is(err,ErrProviderServiceAreaVersionConflict) {
        t.Fatalf("stale update = %v; want version conflict",err)
    }

    otherActor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1996","Other professional")
    if _,err = store.UpdateProviderServiceArea(ctx,otherActor,first.ID,marketCode,"region-1","city-1","area-1",2); !errors.Is(err,ErrProviderServiceAreaNotFound) {
        t.Fatalf("cross-provider update = %v; want not found",err)
    }
    otherTenantActor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,"other-tenant-"+suffix,"+1994","Other tenant professional")
    if _,err = store.UpdateProviderServiceArea(ctx,otherTenantActor,first.ID,marketCode,"region-1","city-1","area-1",2); !errors.Is(err,ErrProviderServiceAreaNotFound) {
        t.Fatalf("cross-tenant update = %v; want not found",err)
    }

    inactive,err := store.DeactivateProviderServiceArea(ctx,actor,first.ID,2)
    if err != nil || inactive.Active || inactive.Version != 3 || inactive.DeactivatedAt == nil {
        t.Fatalf("deactivate service area = %#v err=%v",inactive,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,first.ID); count != 3 {
        t.Fatalf("deactivated service area produced %d canonical events; want 3",count)
    }
    assertProviderServiceAreaEvent(t,ctx,pool,first.ID,profile.ID,tenantID,marketCode,"deactivated","region-1","city-1","area-2",3,false,"area-2",providerServiceAreaBoolPointer(true))
    repeated,err := store.DeactivateProviderServiceArea(ctx,actor,first.ID,0)
    if err != nil || repeated.Active || repeated.Version != 3 {
        t.Fatalf("idempotent deactivate = %#v err=%v",repeated,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,first.ID); count != 3 {
        t.Fatalf("idempotent deactivate produced %d canonical events; want 3",count)
    }
    reactivated,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-2")
    if err != nil || created || !reactivated.Active || reactivated.Version != 4 {
        t.Fatalf("reactivate service area = %#v created=%v err=%v",reactivated,created,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,first.ID); count != 4 {
        t.Fatalf("reactivated service area produced %d canonical events; want 4",count)
    }
    assertProviderServiceAreaEvent(t,ctx,pool,first.ID,profile.ID,tenantID,marketCode,"reactivated","region-1","city-1","area-2",4,true,"area-2",providerServiceAreaBoolPointer(false))

    var auditCount int
    if err = pool.QueryRow(ctx,`SELECT count(*) FROM provider_service_area_audit WHERE service_area_id=$1`,first.ID).Scan(&auditCount); err != nil {
        t.Fatal(err)
    }
    if auditCount != 4 { t.Fatalf("audit count=%d; want 4",auditCount) }
    var auditID string
    if err = pool.QueryRow(ctx,`SELECT id FROM provider_service_area_audit WHERE service_area_id=$1 ORDER BY new_version LIMIT 1`,first.ID).Scan(&auditID); err != nil {
        t.Fatal(err)
    }
    if _,err = pool.Exec(ctx,`UPDATE provider_service_area_audit SET action='updated' WHERE id=$1`,auditID); err == nil {
        t.Fatal("audit UPDATE unexpectedly succeeded")
    }
    if _,err = pool.Exec(ctx,`DELETE FROM provider_service_area_audit WHERE id=$1`,auditID); err == nil {
        t.Fatal("audit DELETE unexpectedly succeeded")
    }
    if _,err = pool.Exec(ctx,`TRUNCATE provider_service_area_audit`); err == nil {
        t.Fatal("audit TRUNCATE unexpectedly succeeded")
    }

    legacyID,err := newID()
    if err != nil { t.Fatal(err) }
    if _,err = pool.Exec(ctx,`
        INSERT INTO provider_service_areas(id,provider_id,country_code,region_code,city_code,area_code,active)
        VALUES($1,$2,$3,'test-region','test-city','test-area',true)
    `,legacyID,profile.ID,marketCode); err != nil {
        t.Fatalf("insert legacy service area: %v",err)
    }
    coexisting,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"test-region","test-city","test-area")
    if err != nil || !created || coexisting.MarketCode!=marketCode {
        t.Fatalf("legacy and market-scoped service areas must coexist: %#v created=%v err=%v",coexisting,created,err)
    }
    legacy,err := store.DeactivateProviderServiceArea(ctx,actor,legacyID,1)
    if err != nil || legacy.Active || legacy.Version != 2 {
        t.Fatalf("deactivate legacy area = %#v err=%v",legacy,err)
    }
    var legacyAuditMarket *string
    if err = pool.QueryRow(ctx,`SELECT market_code FROM provider_service_area_audit WHERE service_area_id=$1`,legacyID).Scan(&legacyAuditMarket); err != nil {
        t.Fatal(err)
    }
    if legacyAuditMarket != nil {
        t.Fatalf("legacy audit inferred market %q; want NULL",*legacyAuditMarket)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,legacyID); count != 0 {
        t.Fatalf("legacy service area without an explicit market emitted %d canonical events; want 0",count)
    }

    if _,err = store.DeactivateProviderMarketMembership(ctx,actor,marketCode,1); err != nil {
        t.Fatalf("deactivate market membership: %v",err)
    }
    if _,_,err = store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-2"); !errors.Is(err,ErrProviderServiceAreaMarketUnavailable) {
        t.Fatalf("create without active market membership = %v",err)
    }
}

func TestProviderServiceAreaSupportsExtendedMarketCodePostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-extended-market-" + suffix
    actor,_,profile := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1988","Extended market professional")
    writeProviderServiceAreaCatalog(t,"MENA")
    enrollProviderMarketForTest(t,ctx,pool,store,actor,"MENA")
    item,created,err := store.CreateProviderServiceArea(ctx,actor,"MENA","region-1","city-1","area-1")
    if err != nil || !created || item.MarketCode!="MENA" {
        t.Fatalf("create extended-market service area = %#v created=%v err=%v",item,created,err)
    }
    var legacyCountryCode string
    if err = pool.QueryRow(ctx,`SELECT country_code FROM provider_service_areas WHERE id=$1 AND provider_id=$2`,item.ID,profile.ID).Scan(&legacyCountryCode); err != nil {
        t.Fatal(err)
    }
    if legacyCountryCode!="MENA" {
        t.Fatalf("compatibility country_code=%q; want explicit market code MENA",legacyCountryCode)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,item.ID); count != 0 {
        t.Fatalf("extended market without an approved two-letter analytics code emitted %d events; want 0",count)
    }
}

 
func TestProviderServiceAreaUnclassifiedMarketSkipsCanonicalEventPostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-unclassified-" + suffix
    actor,_,profile := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1977","Unclassified market professional")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)
    if _,err := pool.Exec(ctx,`UPDATE markets SET traffic_class=NULL WHERE code=$1`,marketCode); err != nil {
        t.Fatal(err)
    }
    writeProviderServiceAreaCatalog(t,marketCode)
    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err != nil {
        t.Fatalf("enroll unclassified market: %v",err)
    }
    item,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1")
    if err != nil || !created || !item.Active {
        t.Fatalf("create service area in unclassified market = %#v created=%v err=%v",item,created,err)
    }
    if count := providerServiceAreaEventCount(t,ctx,pool,item.ID); count != 0 {
        t.Fatalf("unclassified market emitted %d provider service-area events; want 0",count)
    }
    var auditCount int
    if err := pool.QueryRow(ctx,`SELECT count(*) FROM provider_service_area_audit WHERE provider_id=$1 AND market_code=$2`,profile.ID,marketCode).Scan(&auditCount); err != nil {
        t.Fatal(err)
    }
    if auditCount != 1 {
        t.Fatalf("unclassified market audit count=%d; want 1",auditCount)
    }
}

func TestProviderServiceAreaOutboxFailureRollsBackPostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-outbox-failure-" + suffix
    actor,_,profile := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1976","Outbox failure professional")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)
    writeProviderServiceAreaCatalog(t,marketCode)
    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err != nil {
        t.Fatalf("enroll provider market: %v",err)
    }
    _,err := pool.Exec(ctx,`
        CREATE FUNCTION reject_provider_service_area_outbox_insert() RETURNS trigger
        LANGUAGE plpgsql AS $$
        BEGIN
            IF NEW.event_type='provider.service_area_changed' THEN
                RAISE EXCEPTION 'injected provider service-area outbox failure';
            END IF;
            RETURN NEW;
        END;
        $$
    `)
    if err != nil {
        t.Fatal(err)
    }
    if _,err = pool.Exec(ctx,`
        CREATE TRIGGER reject_provider_service_area_outbox_insert
        BEFORE INSERT ON outbox_events
        FOR EACH ROW EXECUTE FUNCTION reject_provider_service_area_outbox_insert()
    `); err != nil {
        t.Fatal(err)
    }
    if _,_,err = store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1"); err == nil {
        t.Fatal("service-area create unexpectedly succeeded when canonical outbox append failed")
    }
    var stateCount,auditCount,eventCount int
    if err = pool.QueryRow(ctx,`SELECT count(*) FROM provider_service_areas WHERE provider_id=$1 AND market_code=$2`,profile.ID,marketCode).Scan(&stateCount); err != nil {
        t.Fatal(err)
    }
    if err = pool.QueryRow(ctx,`SELECT count(*) FROM provider_service_area_audit WHERE provider_id=$1 AND market_code=$2`,profile.ID,marketCode).Scan(&auditCount); err != nil {
        t.Fatal(err)
    }
    if err = pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.service_area_changed'`).Scan(&eventCount); err != nil {
        t.Fatal(err)
    }
    if stateCount != 0 || auditCount != 0 || eventCount != 0 {
        t.Fatalf("failed outbox append leaked state/audit/event rows: state=%d audit=%d events=%d",stateCount,auditCount,eventCount)
    }
}

func TestProviderServiceAreaChangedV1Schema(t *testing.T) {
    raw,err := os.ReadFile(filepath.Join("..","..","..","..","packages","contracts","events","provider.service_area_changed.v1.json"))
    if err != nil {
        t.Fatal(err)
    }
    var schema struct {
        Title string `json:"title"`
        Type string `json:"type"`
        AdditionalProperties bool `json:"additionalProperties"`
        Required []string `json:"required"`
        Properties map[string]json.RawMessage `json:"properties"`
    }
    if err = json.Unmarshal(raw,&schema); err != nil {
        t.Fatal(err)
    }
    if schema.Title != "ProviderServiceAreaChangedV1" || schema.Type != "object" || schema.AdditionalProperties {
        t.Fatalf("unexpected provider service-area schema envelope: %#v",schema)
    }
    required := map[string]bool{}
    for _,field := range schema.Required { required[field] = true }
    for _,field := range []string{"provider_id","service_area_id","action","region_code","city_code","area_code","active","version"} {
        if !required[field] {
            t.Fatalf("provider service-area schema does not require %q",field)
        }
        if _,ok := schema.Properties[field]; !ok {
            t.Fatalf("provider service-area schema omits property %q",field)
        }
    }
}
