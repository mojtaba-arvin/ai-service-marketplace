package marketplace

import (
    "context"
    "errors"
    "fmt"
    "os"
    "path/filepath"
    "testing"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

func installAvailabilityScheduleMigration(t *testing.T,ctx context.Context,pool *pgxpool.Pool) {
    t.Helper()
    for _,name:=range []string{"075_professional_availability_schedules.sql","076_provider_lifecycle_traffic_class.sql"} {
        raw,err:=os.ReadFile(filepath.Join("..","..","migrations",name))
        if err!=nil { t.Fatal(err) }
        if _,err=execMigrationScript(ctx,pool,raw);err!=nil { t.Fatalf("apply %s: %v",name,err) }
    }
}

func TestProfessionalAvailabilityScheduleLifecyclePostgres(t *testing.T) {
    pool,ctx:=openProviderMarketTestDB(t)
    installProviderServiceAreaMigration(t,ctx,pool)
    installAvailabilityScheduleMigration(t,ctx,pool)
    store:=&Store{DB:pool}
    suffix:=fmt.Sprint(time.Now().UnixNano())
    tenantID:="availability-schedule-"+suffix
    actor,_,profile:=createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1977","Schedule professional")
    marketCode:=createProviderMarketTestMarket(t,ctx,pool,true)
    writeProviderServiceAreaCatalog(t,marketCode)
    enrollProviderMarketForTest(t,ctx,pool,store,actor,marketCode)
    area,created,err:=store.CreateProviderServiceArea(ctx,actor,marketCode,"region-1","city-1","area-1")
    if err!=nil || !created { t.Fatalf("create service area: %#v %v",area,err) }
    if _,exists,pauseErr:=store.PauseProviderAvailabilitySchedule(ctx,actor,1); !errors.Is(pauseErr,ErrAvailabilityVersionConflict) || exists {
        t.Fatalf("delete without a schedule and stale version: exists=%v err=%v; want version conflict",exists,pauseErr)
    }
    if _,exists,pauseErr:=store.PauseProviderAvailabilitySchedule(ctx,actor,0); pauseErr!=nil || exists {
        t.Fatalf("delete without a schedule at version zero: exists=%v err=%v; want no-op",exists,pauseErr)
    }

    input:=ProviderAvailabilityScheduleInput{
        Timezone:"Asia/Muscat",
        WeeklyWindows:[]ProviderWeeklyAvailabilityWindow{
            {ServiceAreaID:area.ID,Weekday:1,StartTime:"09:00",EndTime:"17:00"},
            {ServiceAreaID:area.ID,Weekday:3,StartTime:"10:00",EndTime:"16:00"},
        },
        Exceptions:[]ProviderAvailabilityException{
            {ServiceAreaID:area.ID,Date:"2026-12-21",StartTime:"12:00",EndTime:"13:00",Type:"unavailable"},
        },
    }
    schedule,err:=store.ReplaceProviderAvailabilitySchedule(ctx,actor,input,0)
    if err!=nil || schedule.Version!=1 || !schedule.Enabled || schedule.ProviderID!=profile.ID {
        t.Fatalf("create schedule: %#v %v",schedule,err)
    }
    replay,err:=store.ReplaceProviderAvailabilitySchedule(ctx,actor,input,0)
    if err!=nil || replay.Version!=1 { t.Fatalf("idempotent schedule retry: %#v %v",replay,err) }
    changed:=input
    changed.WeeklyWindows=append([]ProviderWeeklyAvailabilityWindow(nil),input.WeeklyWindows...)
    changed.WeeklyWindows[0].EndTime="18:00"
    if _,err=store.ReplaceProviderAvailabilitySchedule(ctx,actor,changed,0); !errors.Is(err,ErrAvailabilityVersionConflict) {
        t.Fatalf("stale schedule update = %v; want version conflict",err)
    }
    schedule,err=store.ReplaceProviderAvailabilitySchedule(ctx,actor,changed,1)
    if err!=nil || schedule.Version!=2 || schedule.WeeklyWindows[0].EndTime!="18:00" {
        t.Fatalf("replace schedule: %#v %v",schedule,err)
    }
    paused,exists,err:=store.PauseProviderAvailabilitySchedule(ctx,actor,2)
    if err!=nil || !exists || paused.Enabled || paused.Version!=3 {
        t.Fatalf("pause schedule: %#v exists=%v err=%v",paused,exists,err)
    }
    replayPause,_,err:=store.PauseProviderAvailabilitySchedule(ctx,actor,2)
    if err!=nil || replayPause.Version!=3 || replayPause.Enabled {
        t.Fatalf("idempotent pause retry: %#v %v",replayPause,err)
    }
    loaded,exists,err:=store.GetProviderAvailabilitySchedule(ctx,actor)
    if err!=nil || !exists || loaded.Version!=3 || loaded.Enabled {
        t.Fatalf("load paused schedule: %#v exists=%v err=%v",loaded,exists,err)
    }

    otherActor,_,_:=createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1976","Other schedule professional")
    otherSchedule,otherScheduleExists,otherScheduleErr:=store.GetProviderAvailabilitySchedule(ctx,otherActor)
    if otherScheduleErr!=nil || otherScheduleExists || otherSchedule.ProviderID==profile.ID {
        t.Fatalf("another professional must not see this provider's schedule: schedule=%#v exists=%v err=%v",otherSchedule,otherScheduleExists,otherScheduleErr)
    }
    otherTenantActor,_,_:=createProviderMarketTestActor(t,ctx,pool,store,"other-"+suffix,"+1975","Other tenant professional")
    if _,err=store.ReplaceProviderAvailabilitySchedule(ctx,otherTenantActor,input,0); !errors.Is(err,ErrAvailabilityServiceAreaNotFound) {
        t.Fatalf("cross-tenant service-area reference = %v; want not found",err)
    }
    foreignInput:=input
    foreignInput.WeeklyWindows=[]ProviderWeeklyAvailabilityWindow{{ServiceAreaID:"missing-service-area",Weekday:1,StartTime:"09:00",EndTime:"10:00"}}
    if _,err=store.ReplaceProviderAvailabilitySchedule(ctx,otherActor,foreignInput,0); !errors.Is(err,ErrAvailabilityServiceAreaNotFound) {
        t.Fatalf("cross-provider service-area reference = %v; want not found",err)
    }

    resumed,err:=store.ReplaceProviderAvailabilitySchedule(ctx,actor,input,3)
    if err!=nil || !resumed.Enabled || resumed.Version!=4 { t.Fatalf("resume schedule: %#v %v",resumed,err) }
    type result struct { schedule ProviderAvailabilitySchedule; err error }
    start:=make(chan struct{})
    results:=make(chan result,2)
    for _,endTime:=range []string{"17:30","18:00"} {
        endTime:=endTime
        go func(){
            <-start
            candidate:=input
            candidate.WeeklyWindows=append([]ProviderWeeklyAvailabilityWindow(nil),input.WeeklyWindows...)
            candidate.WeeklyWindows[0].EndTime=endTime
            updated,updateErr:=store.ReplaceProviderAvailabilitySchedule(ctx,actor,candidate,4)
            results<-result{schedule:updated,err:updateErr}
        }()
    }
    close(start)
    succeeded,conflicted:=0,0
    for range 2 {
        outcome:=<-results
        if outcome.err==nil { succeeded++;continue }
        if errors.Is(outcome.err,ErrAvailabilityVersionConflict) { conflicted++;continue }
        t.Fatalf("concurrent schedule update: %v",outcome.err)
    }
    if succeeded!=1 || conflicted!=1 { t.Fatalf("concurrent schedule updates succeeded=%d conflicted=%d; want one each",succeeded,conflicted) }

    var auditCount int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_availability_schedule_audit WHERE provider_id=$1`,profile.ID).Scan(&auditCount);err!=nil || auditCount!=5 {
        t.Fatalf("schedule audit count=%d err=%v; want 5",auditCount,err)
    }
    if _,err=pool.Exec(ctx,`UPDATE provider_availability_schedule_audit SET action='paused' WHERE provider_id=$1`,profile.ID);err==nil {
        t.Fatal("schedule audit must reject updates")
    }
    if _,err=pool.Exec(ctx,`DELETE FROM provider_availability_schedule_audit WHERE provider_id=$1`,profile.ID);err==nil {
        t.Fatal("schedule audit must reject deletes")
    }
    if _,err=pool.Exec(ctx,`TRUNCATE provider_availability_schedule_audit`);err==nil {
        t.Fatal("schedule audit must reject truncation")
    }
}
