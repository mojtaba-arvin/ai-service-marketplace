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


func TestProviderServiceAreaCoverageBaselinePostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-baseline-" + suffix
    actor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1966","Baseline professional")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)
    writeProviderServiceAreaCatalog(t,marketCode)
    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err != nil {
        t.Fatalf("enroll baseline provider market: %v",err)
    }

    first,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1")
    if err != nil || !created { t.Fatalf("create first baseline area: %#v created=%v err=%v",first,created,err) }
    second,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-2","city-2","area-3")
    if err != nil || !created { t.Fatalf("create second baseline area: %#v created=%v err=%v",second,created,err) }
    second,err = store.DeactivateProviderServiceArea(ctx,actor,second.ID,1)
    if err != nil || second.Active || second.Version != 2 {
        t.Fatalf("deactivate second baseline area: %#v err=%v",second,err)
    }

    baseline,err := store.EmitProviderServiceAreaBaseline(ctx,tenantID,marketCode)
    if err != nil { t.Fatalf("emit baseline: %v",err) }
    if baseline.AlreadyEmitted || baseline.ExpectedAreaCount != 2 || !strings.HasPrefix(baseline.BaselineID,"psa-") ||
        len(baseline.SourceRevision) != 64 || len(baseline.CatalogRevision) != 64 ||
        baseline.CatalogVersion != "service-area-test-1" || baseline.TrafficClass != "test" ||
        baseline.BaselineAt.IsZero() || baseline.SourceHighWatermark == nil {
        t.Fatalf("invalid baseline result: %#v",baseline)
    }
    if baseline.SourceHighWatermark.After(baseline.BaselineAt) {
        t.Fatalf("source high-watermark %s is after baseline time %s",baseline.SourceHighWatermark,baseline.BaselineAt)
    }

    readBaselineEvents := func() ([]providerServiceAreaEventEnvelope,[]providerServiceAreaEventEnvelope) {
        t.Helper()
        rows,queryErr := pool.Query(ctx,`
            SELECT payload FROM outbox_events
            WHERE event_type IN ($1,$2) AND payload->>'tenant_id'=$3
              AND payload->'metadata'->>'market_code'=$4
            ORDER BY id
        `,providerServiceAreaBaselineEventType,providerServiceAreaCoverageAttestedEventType,tenantID,marketCode)
        if queryErr != nil { t.Fatal(queryErr) }
        defer rows.Close()
        baselineEvents := make([]providerServiceAreaEventEnvelope,0)
        markers := make([]providerServiceAreaEventEnvelope,0)
        for rows.Next() {
            var raw []byte
            if scanErr := rows.Scan(&raw); scanErr != nil { t.Fatal(scanErr) }
            var event providerServiceAreaEventEnvelope
            if decodeErr := json.Unmarshal(raw,&event); decodeErr != nil { t.Fatal(decodeErr) }
            if event.Type == providerServiceAreaBaselineEventType { baselineEvents = append(baselineEvents,event) }
            if event.Type == providerServiceAreaCoverageAttestedEventType { markers = append(markers,event) }
        }
        if rows.Err() != nil { t.Fatal(rows.Err()) }
        return baselineEvents,markers
    }

    baselineEvents,markers := readBaselineEvents()
    if len(baselineEvents) != 2 || len(markers) != 1 {
        t.Fatalf("baseline facts=%d markers=%d; want 2 and 1",len(baselineEvents),len(markers))
    }
    activeByArea := map[string]bool{}
    for _,event := range baselineEvents {
        if event.ID == "" || event.TenantID != tenantID || event.Type != providerServiceAreaBaselineEventType ||
            event.Version != 1 || event.OccurredAt.IsZero() ||
            event.Aggregate.Type != "provider_service_area_baseline" ||
            event.Data["baseline_id"] != baseline.BaselineID ||
            event.Data["source_revision"] != baseline.SourceRevision ||
            event.Data["catalog_version"] != baseline.CatalogVersion ||
            event.Data["catalog_revision"] != baseline.CatalogRevision ||
            event.Metadata["market_code"] != marketCode || event.Metadata["traffic_class"] != "test" {
            t.Fatalf("invalid baseline row envelope: %#v",event)
        }
        if event.Data["action"] != nil {
            t.Fatalf("baseline row was mislabeled as a historical transition: %#v",event.Data)
        }
        areaID,ok := event.Data["service_area_id"].(string)
        if !ok || areaID == "" || event.Aggregate.ID != areaID {
            t.Fatalf("baseline aggregate does not identify service area: %#v",event)
        }
        active,ok := event.Data["active"].(bool)
        if !ok { t.Fatalf("baseline active state is not boolean: %#v",event.Data) }
        activeByArea[areaID] = active
        encoded,_ := json.Marshal(event.Data)
        for _,forbidden := range []string{"phone","email","address","latitude","longitude","credential","evidence"} {
            if strings.Contains(strings.ToLower(string(encoded)),forbidden) {
                t.Fatalf("baseline contains forbidden field token %q: %s",forbidden,encoded)
            }
        }
    }
    if activeByArea[first.ID] != true || activeByArea[second.ID] != false {
        t.Fatalf("baseline did not preserve active and inactive row states: %#v",activeByArea)
    }
    marker := markers[0]
    if marker.Aggregate.Type != "provider_service_area_coverage" || marker.Aggregate.ID != baseline.BaselineID ||
        marker.Data["baseline_id"] != baseline.BaselineID || marker.Data["source_revision"] != baseline.SourceRevision ||
        marker.Data["catalog_revision"] != baseline.CatalogRevision ||
        marker.Data["expected_area_count"] != float64(2) ||
        marker.Metadata["market_code"] != marketCode || marker.Metadata["traffic_class"] != "test" {
        t.Fatalf("invalid coverage marker: %#v",marker)
    }
    markerBaselineAt,ok := marker.Data["baseline_at"].(string)
    if !ok || markerBaselineAt == "" { t.Fatalf("coverage marker missing baseline_at: %#v",marker.Data) }
    parsedBaselineAt,err := time.Parse(time.RFC3339Nano,markerBaselineAt)
    if err != nil || !parsedBaselineAt.Equal(baseline.BaselineAt) {
        t.Fatalf("marker baseline_at=%q result=%s err=%v",markerBaselineAt,baseline.BaselineAt,err)
    }

    replay,err := store.EmitProviderServiceAreaBaseline(ctx,tenantID,marketCode)
    if err != nil || !replay.AlreadyEmitted || replay.BaselineID != baseline.BaselineID ||
        !replay.BaselineAt.Equal(baseline.BaselineAt) {
        t.Fatalf("baseline replay = %#v err=%v",replay,err)
    }
    replayEvents,replayMarkers := readBaselineEvents()
    if len(replayEvents) != 2 || len(replayMarkers) != 1 {
        t.Fatalf("idempotent replay added baseline rows or markers: rows=%d markers=%d",len(replayEvents),len(replayMarkers))
    }

    third,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-2","city-2","area-4")
    if err != nil || !created { t.Fatalf("create changed-source area: %#v created=%v err=%v",third,created,err) }
    next,err := store.EmitProviderServiceAreaBaseline(ctx,tenantID,marketCode)
    if err != nil || next.AlreadyEmitted || next.BaselineID == baseline.BaselineID ||
        next.SourceRevision == baseline.SourceRevision || next.ExpectedAreaCount != 3 {
        t.Fatalf("changed source did not produce a new deterministic baseline: %#v err=%v",next,err)
    }
    nextEvents,nextMarkers := readBaselineEvents()
    if len(nextEvents) != 5 || len(nextMarkers) != 2 {
        t.Fatalf("new baseline rows=%d markers=%d; want 5 and 2",len(nextEvents),len(nextMarkers))
    }

    zeroTenant := "provider-service-area-zero-" + suffix
    zeroActor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,zeroTenant,"+1965","Zero baseline professional")
    zeroMarket := createProviderMarketTestMarket(t,ctx,pool,true)
    writeProviderServiceAreaCatalog(t,zeroMarket)
    if _,_,err = store.SetProviderMarketMembership(ctx,zeroActor,zeroMarket); err != nil {
        t.Fatalf("enroll zero-row market: %v",err)
    }
    zero,err := store.EmitProviderServiceAreaBaseline(ctx,zeroTenant,zeroMarket)
    if err != nil || zero.ExpectedAreaCount != 0 || zero.SourceHighWatermark != nil || zero.AlreadyEmitted {
        t.Fatalf("zero-row baseline = %#v err=%v",zero,err)
    }
    var zeroRows,zeroMarkers int
    if err = pool.QueryRow(ctx,`
        SELECT count(*) FILTER (WHERE event_type=$1),count(*) FILTER (WHERE event_type=$2)
        FROM outbox_events
        WHERE payload->>'tenant_id'=$3 AND payload->'metadata'->>'market_code'=$4
    `,providerServiceAreaBaselineEventType,providerServiceAreaCoverageAttestedEventType,zeroTenant,zeroMarket).Scan(&zeroRows,&zeroMarkers); err != nil {
        t.Fatal(err)
    }
    if zeroRows != 0 || zeroMarkers != 1 {
        t.Fatalf("zero-row baseline emitted rows=%d markers=%d; want 0 and 1",zeroRows,zeroMarkers)
    }

    missingTenant := "provider-service-area-no-catalog-" + suffix
    missingActor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,missingTenant,"+1964","Missing catalog professional")
    missingMarket := createProviderMarketTestMarket(t,ctx,pool,true)
    if _,_,err = store.SetProviderMarketMembership(ctx,missingActor,missingMarket); err != nil {
        t.Fatalf("enroll missing-catalog market: %v",err)
    }
    emptyCatalogDir := t.TempDir()
    t.Setenv("GEOGRAPHY_CATALOG_DIR",emptyCatalogDir)
    if _,err = store.EmitProviderServiceAreaBaseline(ctx,missingTenant,missingMarket); !errors.Is(err,ErrGeographyCatalogUnavailable) {
        t.Fatalf("baseline without catalog = %v; want ErrGeographyCatalogUnavailable",err)
    }
    var missingMarkers int
    if err = pool.QueryRow(ctx,`
        SELECT count(*) FROM outbox_events
        WHERE event_type=$1 AND payload->>'tenant_id'=$2
          AND payload->'metadata'->>'market_code'=$3
    `,providerServiceAreaCoverageAttestedEventType,missingTenant,missingMarket).Scan(&missingMarkers); err != nil {
        t.Fatal(err)
    }
    if missingMarkers != 0 { t.Fatalf("missing catalog emitted %d coverage markers",missingMarkers) }
}


func TestProviderServiceAreaCoverageBaselineMarkerFailureRollsBackRows(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-atomic-" + suffix
    actor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1963","Atomic baseline professional")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)
    writeProviderServiceAreaCatalog(t,marketCode)
    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err != nil {
        t.Fatalf("enroll atomic baseline market: %v",err)
    }
    if _,created,err := store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1"); err != nil || !created {
        t.Fatalf("create atomic baseline area: created=%v err=%v",created,err)
    }

    if _,err := pool.Exec(ctx,`
        CREATE FUNCTION reject_provider_service_area_coverage_marker() RETURNS trigger AS $$
        BEGIN
            IF NEW.event_type='provider.service_area_coverage_attested' THEN
                RAISE EXCEPTION 'injected coverage marker failure';
            END IF;
            RETURN NEW;
        END;
        $$ LANGUAGE plpgsql
    `); err != nil {
        t.Fatalf("create marker failure function: %v",err)
    }
    if _,err := pool.Exec(ctx,`
        CREATE TRIGGER reject_provider_service_area_coverage_marker
        BEFORE INSERT ON outbox_events
        FOR EACH ROW EXECUTE FUNCTION reject_provider_service_area_coverage_marker()
    `); err != nil {
        t.Fatalf("create marker failure trigger: %v",err)
    }

    if _,err := store.EmitProviderServiceAreaBaseline(ctx,tenantID,marketCode); err == nil {
        t.Fatal("baseline emission must fail when the coverage marker cannot be appended")
    }
    var baselineRows,markers int
    if err := pool.QueryRow(ctx,`
        SELECT count(*) FILTER (WHERE event_type=$1),count(*) FILTER (WHERE event_type=$2)
        FROM outbox_events
        WHERE payload->>'tenant_id'=$3 AND payload->'metadata'->>'market_code'=$4
    `,providerServiceAreaBaselineEventType,providerServiceAreaCoverageAttestedEventType,tenantID,marketCode).Scan(&baselineRows,&markers); err != nil {
        t.Fatal(err)
    }
    if baselineRows != 0 || markers != 0 {
        t.Fatalf("marker failure left partial baseline rows=%d markers=%d",baselineRows,markers)
    }

    if _,err := pool.Exec(ctx,`DROP TRIGGER reject_provider_service_area_coverage_marker ON outbox_events`); err != nil {
        t.Fatalf("drop marker failure trigger: %v",err)
    }
    if _,err := pool.Exec(ctx,`DROP FUNCTION reject_provider_service_area_coverage_marker()`); err != nil {
        t.Fatalf("drop marker failure function: %v",err)
    }
    result,err := store.EmitProviderServiceAreaBaseline(ctx,tenantID,marketCode)
    if err != nil || result.ExpectedAreaCount != 1 || result.AlreadyEmitted {
        t.Fatalf("baseline should succeed after removing injected failure: %#v err=%v",result,err)
    }
}

func waitForProviderServiceAreaScopeLockWait(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID, marketCode string) {
    t.Helper()
    deadline := time.Now().Add(3 * time.Second)
    for time.Now().Before(deadline) {
        var waiting bool
        err := pool.QueryRow(ctx, `
            SELECT EXISTS (
                SELECT 1 FROM pg_locks
                WHERE locktype='advisory' AND NOT granted
                  AND classid=hashtext($1)::oid AND objid=hashtext($2)::oid
                  AND objsubid=2
            )
        `, tenantID, marketCode).Scan(&waiting)
        if err != nil {
            t.Fatalf("inspect baseline advisory-lock wait: %v", err)
        }
        if waiting {
            return
        }
        time.Sleep(10 * time.Millisecond)
    }
    t.Fatal("mutation did not wait for the tenant/market baseline advisory lock")
}

func runProviderServiceAreaMutationBehindBaseline(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenantID, marketCode string, mutate func(context.Context) error) {
    t.Helper()
    baselineTx, err := pool.Begin(ctx)
    if err != nil {
        t.Fatal(err)
    }
    defer baselineTx.Rollback(ctx)
    if _, err = baselineTx.Exec(ctx, `SET LOCAL lock_timeout='1s'`); err != nil {
        t.Fatal(err)
    }
    if _, err = baselineTx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))`, tenantID, marketCode); err != nil {
        t.Fatal(err)
    }
    var enabled bool
    if err = baselineTx.QueryRow(ctx, `SELECT enabled FROM markets WHERE code=$1 FOR UPDATE`, marketCode).Scan(&enabled); err != nil || !enabled {
        t.Fatalf("lock baseline market: enabled=%v err=%v", enabled, err)
    }

    mutationCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
    defer cancel()
    done := make(chan error, 1)
    go func() { done <- mutate(mutationCtx) }()
    waitForProviderServiceAreaScopeLockWait(t, ctx, pool, tenantID, marketCode)

    membershipRows, err := baselineTx.Query(ctx, `
        SELECT provider_id
        FROM provider_market_memberships
        WHERE tenant_id=$1 AND market_code=$2 AND active=true
        ORDER BY provider_id
        FOR UPDATE
    `, tenantID, marketCode)
    if err != nil {
        t.Fatalf("lock baseline memberships while mutation waits: %v", err)
    }
    for membershipRows.Next() {
        var ignored string
        if err = membershipRows.Scan(&ignored); err != nil {
            membershipRows.Close()
            t.Fatal(err)
        }
    }
    if err = membershipRows.Err(); err != nil {
        membershipRows.Close()
        t.Fatal(err)
    }
    membershipRows.Close()

    areaRows, err := baselineTx.Query(ctx, `
        SELECT psa.id
        FROM provider_service_areas psa
        JOIN provider_profiles pp ON pp.id=psa.provider_id
        JOIN provider_market_memberships pm
          ON pm.provider_id=psa.provider_id AND pm.tenant_id=pp.tenant_id
         AND pm.market_code=psa.market_code AND pm.active=true
        WHERE pp.tenant_id=$1 AND psa.market_code=$2
        ORDER BY psa.provider_id,psa.id
        FOR SHARE OF psa,pp
    `, tenantID, marketCode)
    if err != nil {
        t.Fatalf("lock baseline service areas while mutation waits: %v", err)
    }
    for areaRows.Next() {
        var ignored string
        if err = areaRows.Scan(&ignored); err != nil {
            areaRows.Close()
            t.Fatal(err)
        }
    }
    if err = areaRows.Err(); err != nil {
        areaRows.Close()
        t.Fatal(err)
    }
    areaRows.Close()

    if err = baselineTx.Commit(ctx); err != nil {
        t.Fatalf("commit baseline locks: %v", err)
    }
    select {
    case err = <-done:
        if err != nil {
            t.Fatalf("mutation after baseline commit: %v", err)
        }
    case <-mutationCtx.Done():
        t.Fatalf("mutation did not resume after baseline commit: %v", mutationCtx.Err())
    }
}

func TestProviderServiceAreaBaselineScopeLockSerializesMutations(t *testing.T) {
    pool, ctx := openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t, ctx, pool)
    store := &Store{DB: pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-service-area-lock-test-" + suffix
    actor, _, _ := createProviderMarketTestActor(t, ctx, pool, store, tenantID, "+1993", "Baseline lock owner")
    marketCode := createProviderMarketTestMarket(t, ctx, pool, true)
    writeProviderServiceAreaCatalog(t, marketCode)
    enrollProviderMarketForTest(t, ctx, pool, store, actor, marketCode)
    area, created, err := store.CreateProviderServiceArea(ctx, actor, marketCode, "region-1", "city-1", "area-1")
    if err != nil || !created {
        t.Fatalf("create service area for lock test: %#v created=%v err=%v", area, created, err)
    }

    runProviderServiceAreaMutationBehindBaseline(t, ctx, pool, tenantID, marketCode, func(mutationCtx context.Context) error {
        _, updateErr := store.UpdateProviderServiceArea(mutationCtx, actor, area.ID, marketCode, "region-2", "city-2", "area-3", 1)
        return updateErr
    })
    runProviderServiceAreaMutationBehindBaseline(t, ctx, pool, tenantID, marketCode, func(mutationCtx context.Context) error {
        _, deactivateErr := store.DeactivateProviderServiceArea(mutationCtx, actor, area.ID, 2)
        return deactivateErr
    })
    runProviderServiceAreaMutationBehindBaseline(t, ctx, pool, tenantID, marketCode, func(mutationCtx context.Context) error {
        _, deactivateErr := store.DeactivateProviderMarketMembership(mutationCtx, actor, marketCode, 1)
        return deactivateErr
    })

    var areaVersion int
    var areaActive bool
    if err = pool.QueryRow(ctx, `SELECT version,active FROM provider_service_areas WHERE id=$1`, area.ID).Scan(&areaVersion, &areaActive); err != nil {
        t.Fatal(err)
    }
    if areaVersion != 3 || areaActive {
        t.Fatalf("service area after serialized mutations: version=%d active=%v; want version=3 inactive", areaVersion, areaActive)
    }
    var membershipVersion int
    var membershipActive bool
    if err = pool.QueryRow(ctx, `SELECT version,active FROM provider_market_memberships WHERE tenant_id=$1 AND market_code=$2`, tenantID, marketCode).Scan(&membershipVersion, &membershipActive); err != nil {
        t.Fatal(err)
    }
    if membershipVersion != 2 || membershipActive {
        t.Fatalf("membership after serialized mutations: version=%d active=%v; want version=2 inactive", membershipVersion, membershipActive)
    }
}
