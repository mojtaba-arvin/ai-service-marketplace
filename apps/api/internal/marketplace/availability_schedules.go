package marketplace

import (
    "context"
    "encoding/json"
    "errors"
    "fmt"
    "reflect"
    "sort"
    "strings"
    "time"

    "github.com/jackc/pgx/v5"
)

var (
    ErrAvailabilityVersionConflict = errors.New("provider availability schedule version conflict")
    ErrAvailabilityPreconditionRequired = errors.New("provider availability schedule If-Match precondition is required")
    ErrInvalidAvailabilityPrecondition = errors.New("invalid provider availability schedule If-Match precondition")
    ErrAvailabilityServiceAreaNotFound = errors.New("availability references a service area not owned and active for this professional")
)

type ProviderWeeklyAvailabilityWindow struct {
    ServiceAreaID string `json:"service_area_id"`
    Weekday int `json:"weekday"`
    StartTime string `json:"start_time"`
    EndTime string `json:"end_time"`
}

type ProviderAvailabilityException struct {
    ServiceAreaID string `json:"service_area_id"`
    Date string `json:"date"`
    StartTime string `json:"start_time"`
    EndTime string `json:"end_time"`
    Type string `json:"type"`
}

type ProviderAvailabilityScheduleInput struct {
    Timezone string `json:"timezone"`
    WeeklyWindows []ProviderWeeklyAvailabilityWindow `json:"weekly_windows"`
    Exceptions []ProviderAvailabilityException `json:"exceptions"`
}

type ProviderAvailabilitySchedule struct {
    ProviderID string `json:"provider_id"`
    Timezone string `json:"timezone"`
    Enabled bool `json:"enabled"`
    Version int `json:"version"`
    WeeklyWindows []ProviderWeeklyAvailabilityWindow `json:"weekly_windows"`
    Exceptions []ProviderAvailabilityException `json:"exceptions"`
    UpdatedAt time.Time `json:"updated_at"`
}

func normalizeAvailabilityScheduleInput(input ProviderAvailabilityScheduleInput) (ProviderAvailabilityScheduleInput,error) {
    input.Timezone=strings.TrimSpace(input.Timezone)
    loc,err:=time.LoadLocation(input.Timezone)
    if err!=nil { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
    if len(input.WeeklyWindows)>84 || len(input.Exceptions)>200 { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
    weekly:=append([]ProviderWeeklyAvailabilityWindow{},input.WeeklyWindows...)
    for i:=range weekly {
        weekly[i].ServiceAreaID=strings.TrimSpace(weekly[i].ServiceAreaID)
        if weekly[i].ServiceAreaID=="" || weekly[i].Weekday<0 || weekly[i].Weekday>6 { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        start,err:=parseAvailabilityClock(weekly[i].StartTime)
        if err!=nil { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        end,err:=parseAvailabilityClock(weekly[i].EndTime)
        if err!=nil || end<=start { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        weekly[i].StartTime=formatAvailabilityClock(start)
        weekly[i].EndTime=formatAvailabilityClock(end)
    }
    sort.Slice(weekly,func(i,j int)bool{
        if weekly[i].ServiceAreaID!=weekly[j].ServiceAreaID { return weekly[i].ServiceAreaID<weekly[j].ServiceAreaID }
        if weekly[i].Weekday!=weekly[j].Weekday { return weekly[i].Weekday<weekly[j].Weekday }
        if weekly[i].StartTime!=weekly[j].StartTime { return weekly[i].StartTime<weekly[j].StartTime }
        return weekly[i].EndTime<weekly[j].EndTime
    })
    for i:=1;i<len(weekly);i++ {
        previous,current:=weekly[i-1],weekly[i]
        if previous.ServiceAreaID==current.ServiceAreaID && previous.Weekday==current.Weekday && current.StartTime<previous.EndTime {
            return ProviderAvailabilityScheduleInput{},ErrAvailabilityOverlap
        }
    }

    exceptions:=append([]ProviderAvailabilityException{},input.Exceptions...)
    for i:=range exceptions {
        exceptions[i].ServiceAreaID=strings.TrimSpace(exceptions[i].ServiceAreaID)
        exceptions[i].Date=strings.TrimSpace(exceptions[i].Date)
        exceptions[i].Type=strings.ToLower(strings.TrimSpace(exceptions[i].Type))
        if exceptions[i].ServiceAreaID=="" || (exceptions[i].Type!="available" && exceptions[i].Type!="unavailable") {
            return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability
        }
        start,err:=parseAvailabilityClock(exceptions[i].StartTime)
        if err!=nil { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        end,err:=parseAvailabilityClock(exceptions[i].EndTime)
        if err!=nil || end<=start { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        startInstant,err:=resolveAvailabilityLocalTime(loc,exceptions[i].Date,exceptions[i].StartTime)
        if err!=nil { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        endInstant,err:=resolveAvailabilityLocalTime(loc,exceptions[i].Date,exceptions[i].EndTime)
        if err!=nil || !endInstant.After(startInstant) { return ProviderAvailabilityScheduleInput{},ErrInvalidAvailability }
        exceptions[i].StartTime=formatAvailabilityClock(start)
        exceptions[i].EndTime=formatAvailabilityClock(end)
    }
    sort.Slice(exceptions,func(i,j int)bool{
        if exceptions[i].ServiceAreaID!=exceptions[j].ServiceAreaID { return exceptions[i].ServiceAreaID<exceptions[j].ServiceAreaID }
        if exceptions[i].Date!=exceptions[j].Date { return exceptions[i].Date<exceptions[j].Date }
        if exceptions[i].StartTime!=exceptions[j].StartTime { return exceptions[i].StartTime<exceptions[j].StartTime }
        return exceptions[i].EndTime<exceptions[j].EndTime
    })
    for i:=1;i<len(exceptions);i++ {
        previous,current:=exceptions[i-1],exceptions[i]
        if previous.ServiceAreaID==current.ServiceAreaID && previous.Date==current.Date && current.StartTime<previous.EndTime {
            return ProviderAvailabilityScheduleInput{},ErrAvailabilityOverlap
        }
    }
    return ProviderAvailabilityScheduleInput{Timezone:input.Timezone,WeeklyWindows:weekly,Exceptions:exceptions},nil
}

func parseAvailabilityClock(value string)(int,error) {
    parsed,err:=time.Parse("15:04",strings.TrimSpace(value))
    if err!=nil { return 0,err }
    return parsed.Hour()*60+parsed.Minute(),nil
}

func formatAvailabilityClock(minutes int) string { return fmt.Sprintf("%02d:%02d",minutes/60,minutes%60) }

func resolveAvailabilityLocalTime(loc *time.Location,date,clock string)(time.Time,error) {
    parsedDate,err:=time.Parse("2006-01-02",date)
    if err!=nil { return time.Time{},ErrInvalidAvailability }
    minutes,err:=parseAvailabilityClock(clock)
    if err!=nil { return time.Time{},ErrInvalidAvailability }
    naive:=time.Date(parsedDate.Year(),parsedDate.Month(),parsedDate.Day(),minutes/60,minutes%60,0,0,time.UTC)
    offsets:=map[int]struct{}{}
    for _,delta:=range []time.Duration{-48*time.Hour,-24*time.Hour,0,24*time.Hour,48*time.Hour} {
        sample:=time.Date(parsedDate.Year(),parsedDate.Month(),parsedDate.Day(),12,0,0,0,loc).Add(delta)
        _,offset:=sample.Zone()
        offsets[offset]=struct{}{}
    }
    wall:=date+" "+formatAvailabilityClock(minutes)
    matches:=make([]time.Time,0,2)
    for offset:=range offsets {
        candidate:=naive.Add(-time.Duration(offset)*time.Second)
        if candidate.In(loc).Format("2006-01-02 15:04")==wall {
            duplicate:=false
            for _,existing:=range matches { if existing.Equal(candidate) { duplicate=true;break } }
            if !duplicate { matches=append(matches,candidate) }
        }
    }
    if len(matches)!=1 { return time.Time{},ErrInvalidAvailability }
    return matches[0],nil
}

func availabilitySnapshot(schedule ProviderAvailabilitySchedule)([]byte,error) { return json.Marshal(schedule) }

func providerAvailabilityProfileTx(ctx context.Context,tx pgx.Tx,actor Actor)(string,string,error) {
    if actor.Role!=RoleProfessional || actor.SubjectID=="" || actor.TenantID=="" { return "","",ErrForbidden }
    var providerID,tenantID string
    err:=tx.QueryRow(ctx,`
        SELECT id,tenant_id FROM provider_profiles
        WHERE identity_id=$1 AND tenant_id=$2 FOR UPDATE
    `,actor.SubjectID,actor.TenantID).Scan(&providerID,&tenantID)
    if errors.Is(err,pgx.ErrNoRows) { return "","",ErrProviderNotEligible }
    if err!=nil { return "","",err }
    return providerID,tenantID,nil
}

func validateAvailabilityServiceAreas(ctx context.Context,tx pgx.Tx,providerID,tenantID string,input ProviderAvailabilityScheduleInput) error {
    seen:=map[string]struct{}{}
    for _,window:=range input.WeeklyWindows { seen[window.ServiceAreaID]=struct{}{} }
    for _,exception:=range input.Exceptions { seen[exception.ServiceAreaID]=struct{}{} }
    for id:=range seen {
        var valid bool
        err:=tx.QueryRow(ctx,`
            SELECT EXISTS(
                SELECT 1 FROM provider_service_areas sa
                JOIN provider_market_memberships pm
                  ON pm.provider_id=sa.provider_id AND pm.tenant_id=$2
                 AND pm.market_code=sa.market_code AND pm.active=true
                JOIN markets m ON m.code=sa.market_code AND m.enabled=true
                WHERE sa.id=$1 AND sa.provider_id=$3 AND sa.active=true
            )
        `,id,tenantID,providerID).Scan(&valid)
        if err!=nil { return err }
        if !valid { return ErrAvailabilityServiceAreaNotFound }
    }
    return nil
}

func scanAvailabilitySchedule(row pgx.Row)(ProviderAvailabilitySchedule,error) {
    var schedule ProviderAvailabilitySchedule
    var weekly,exceptions []byte
    err:=row.Scan(&schedule.ProviderID,&schedule.Timezone,&schedule.Enabled,&schedule.Version,&weekly,&exceptions,&schedule.UpdatedAt)
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    if err=json.Unmarshal(weekly,&schedule.WeeklyWindows);err!=nil { return ProviderAvailabilitySchedule{},err }
    if err=json.Unmarshal(exceptions,&schedule.Exceptions);err!=nil { return ProviderAvailabilitySchedule{},err }
    if schedule.WeeklyWindows==nil { schedule.WeeklyWindows=[]ProviderWeeklyAvailabilityWindow{} }
    if schedule.Exceptions==nil { schedule.Exceptions=[]ProviderAvailabilityException{} }
    return schedule,nil
}

const availabilityScheduleSelect = `
    SELECT provider_id,timezone,enabled,version,weekly_windows,exceptions,updated_at
    FROM provider_availability_schedules WHERE provider_id=$1
`

func (s *Store) GetProviderAvailabilitySchedule(ctx context.Context,actor Actor)(ProviderAvailabilitySchedule,bool,error) {
    tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    defer tx.Rollback(ctx)
    providerID,_,err:=providerAvailabilityProfileTx(ctx,tx,actor)
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    schedule,err:=scanAvailabilitySchedule(tx.QueryRow(ctx,availabilityScheduleSelect,providerID))
    if errors.Is(err,pgx.ErrNoRows) {
        if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},false,err }
        return ProviderAvailabilitySchedule{},false,nil
    }
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},false,err }
    return schedule,true,nil
}

func getAvailabilityScheduleTx(ctx context.Context,tx pgx.Tx,providerID string)(ProviderAvailabilitySchedule,bool,error) {
    schedule,err:=scanAvailabilitySchedule(tx.QueryRow(ctx,availabilityScheduleSelect+" FOR UPDATE",providerID))
    if errors.Is(err,pgx.ErrNoRows) { return ProviderAvailabilitySchedule{},false,nil }
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    return schedule,true,nil
}

func (s *Store) ReplaceProviderAvailabilitySchedule(ctx context.Context,actor Actor,input ProviderAvailabilityScheduleInput,expectedVersion int)(ProviderAvailabilitySchedule,error) {
    if expectedVersion<0 { return ProviderAvailabilitySchedule{},ErrInvalidAvailability }
    normalized,err:=normalizeAvailabilityScheduleInput(input)
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    weeklyJSON,err:=json.Marshal(normalized.WeeklyWindows)
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    exceptionsJSON,err:=json.Marshal(normalized.Exceptions)
    if err!=nil { return ProviderAvailabilitySchedule{},err }

    tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    defer tx.Rollback(ctx)
    providerID,tenantID,err:=providerAvailabilityProfileTx(ctx,tx,actor)
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    if err=validateAvailabilityServiceAreas(ctx,tx,providerID,tenantID,normalized);err!=nil { return ProviderAvailabilitySchedule{},err }
    current,exists,err:=getAvailabilityScheduleTx(ctx,tx,providerID)
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    if exists && current.Enabled && current.Timezone==normalized.Timezone &&
        reflect.DeepEqual(current.WeeklyWindows,normalized.WeeklyWindows) &&
        reflect.DeepEqual(current.Exceptions,normalized.Exceptions) {
        if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},err }
        return current,nil
    }
    if (!exists && expectedVersion!=0) || (exists && expectedVersion!=current.Version) {
        return ProviderAvailabilitySchedule{},ErrAvailabilityVersionConflict
    }

    now:=time.Now().UTC()
    action:="created"
    var previousVersion any
    var previousSnapshot any
    nextVersion:=1
    if exists {
        nextVersion=current.Version+1
        previousVersion=current.Version
        snapshot,marshalErr:=availabilitySnapshot(current)
        if marshalErr!=nil { return ProviderAvailabilitySchedule{},marshalErr }
        previousSnapshot=string(snapshot)
        action="replaced"
        if !current.Enabled { action="resumed" }
    }
    var schedule ProviderAvailabilitySchedule
    if exists {
        err=tx.QueryRow(ctx,`
            UPDATE provider_availability_schedules
            SET timezone=$2,enabled=true,weekly_windows=$3::jsonb,exceptions=$4::jsonb,
                version=$5,updated_by_identity_id=$6,updated_at=$7
            WHERE provider_id=$1
            RETURNING provider_id,timezone,enabled,version,weekly_windows,exceptions,updated_at
        `,providerID,normalized.Timezone,string(weeklyJSON),string(exceptionsJSON),nextVersion,actor.SubjectID,now).Scan(
            &schedule.ProviderID,&schedule.Timezone,&schedule.Enabled,&schedule.Version,&weeklyJSON,&exceptionsJSON,&schedule.UpdatedAt)
    } else {
        err=tx.QueryRow(ctx,`
            INSERT INTO provider_availability_schedules(
                provider_id,tenant_id,timezone,enabled,weekly_windows,exceptions,version,
                created_by_identity_id,updated_by_identity_id,created_at,updated_at
            ) VALUES($1,$2,$3,true,$4::jsonb,$5::jsonb,1,$6,$6,$7,$7)
            RETURNING provider_id,timezone,enabled,version,weekly_windows,exceptions,updated_at
        `,providerID,tenantID,normalized.Timezone,string(weeklyJSON),string(exceptionsJSON),actor.SubjectID,now).Scan(
            &schedule.ProviderID,&schedule.Timezone,&schedule.Enabled,&schedule.Version,&weeklyJSON,&exceptionsJSON,&schedule.UpdatedAt)
    }
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    schedule.WeeklyWindows=normalized.WeeklyWindows
    schedule.Exceptions=normalized.Exceptions
    newSnapshot,err:=availabilitySnapshot(schedule)
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    auditID,err:=newID()
    if err!=nil { return ProviderAvailabilitySchedule{},err }
    if _,err=tx.Exec(ctx,`
        INSERT INTO provider_availability_schedule_audit(
            id,provider_id,tenant_id,actor_identity_id,action,previous_version,new_version,
            previous_snapshot,new_snapshot
        ) VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb)
    `,auditID,providerID,tenantID,actor.SubjectID,action,previousVersion,nextVersion,previousSnapshot,string(newSnapshot));err!=nil {
        return ProviderAvailabilitySchedule{},err
    }
    if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},err }
    return schedule,nil
}

func (s *Store) PauseProviderAvailabilitySchedule(ctx context.Context,actor Actor,expectedVersion int)(ProviderAvailabilitySchedule,bool,error) {
    if expectedVersion<0 { return ProviderAvailabilitySchedule{},false,ErrInvalidAvailability }
    tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    defer tx.Rollback(ctx)
    providerID,tenantID,err:=providerAvailabilityProfileTx(ctx,tx,actor)
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    current,exists,err:=getAvailabilityScheduleTx(ctx,tx,providerID)
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    if !exists {
        if expectedVersion!=0 { return ProviderAvailabilitySchedule{},false,ErrAvailabilityVersionConflict }
        if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},false,err }
        return ProviderAvailabilitySchedule{},false,nil
    }
    if !current.Enabled {
        if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},false,err }
        return current,true,nil
    }
    if expectedVersion!=current.Version { return ProviderAvailabilitySchedule{},false,ErrAvailabilityVersionConflict }
    previous,err:=availabilitySnapshot(current)
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    next:=current
    next.Enabled=false
    next.Version=current.Version+1
    next.UpdatedAt=time.Now().UTC()
    newSnapshot,err:=availabilitySnapshot(next)
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    if _,err=tx.Exec(ctx,`
        UPDATE provider_availability_schedules
        SET enabled=false,version=$2,updated_by_identity_id=$3,updated_at=$4
        WHERE provider_id=$1
    `,providerID,next.Version,actor.SubjectID,next.UpdatedAt);err!=nil { return ProviderAvailabilitySchedule{},false,err }
    auditID,err:=newID()
    if err!=nil { return ProviderAvailabilitySchedule{},false,err }
    if _,err=tx.Exec(ctx,`
        INSERT INTO provider_availability_schedule_audit(
            id,provider_id,tenant_id,actor_identity_id,action,previous_version,new_version,
            previous_snapshot,new_snapshot
        ) VALUES($1,$2,$3,$4,'paused',$5,$6,$7::jsonb,$8::jsonb)
    `,auditID,providerID,tenantID,actor.SubjectID,current.Version,next.Version,string(previous),string(newSnapshot));err!=nil {
        return ProviderAvailabilitySchedule{},false,err
    }
    if err=tx.Commit(ctx);err!=nil { return ProviderAvailabilitySchedule{},false,err }
    return next,true,nil
}

func availabilityLocalOffset(value time.Time) time.Duration {
    return time.Duration(value.Hour())*time.Hour +
        time.Duration(value.Minute())*time.Minute +
        time.Duration(value.Second())*time.Second +
        time.Duration(value.Nanosecond())
}

func availabilityScheduleAllowsBooking(schedule ProviderAvailabilitySchedule,serviceAreaID string,startAt,endAt time.Time) bool {
    if !schedule.Enabled || serviceAreaID=="" { return false }
    loc,err:=time.LoadLocation(schedule.Timezone)
    if err!=nil { return false }
    startLocal,endLocal:=startAt.In(loc),endAt.In(loc)
    if startLocal.Format("2006-01-02")!=endLocal.Format("2006-01-02") { return false }
    date:=startLocal.Format("2006-01-02")
    startOffset,endOffset:=availabilityLocalOffset(startLocal),availabilityLocalOffset(endLocal)
    for _,exception:=range schedule.Exceptions {
        if exception.ServiceAreaID!=serviceAreaID || exception.Date!=date { continue }
        exceptionStart,err1:=parseAvailabilityClock(exception.StartTime)
        exceptionEnd,err2:=parseAvailabilityClock(exception.EndTime)
        if err1!=nil || err2!=nil { return false }
        startBound:=time.Duration(exceptionStart)*time.Minute
        endBound:=time.Duration(exceptionEnd)*time.Minute
        if exception.Type=="unavailable" && startOffset<endBound && startBound<endOffset { return false }
    }
    for _,exception:=range schedule.Exceptions {
        if exception.ServiceAreaID!=serviceAreaID || exception.Date!=date || exception.Type!="available" { continue }
        exceptionStart,err1:=parseAvailabilityClock(exception.StartTime)
        exceptionEnd,err2:=parseAvailabilityClock(exception.EndTime)
        if err1!=nil || err2!=nil { return false }
        if startOffset>=time.Duration(exceptionStart)*time.Minute && endOffset<=time.Duration(exceptionEnd)*time.Minute { return true }
    }
    weekday:=int(startLocal.Weekday())
    for _,window:=range schedule.WeeklyWindows {
        if window.ServiceAreaID!=serviceAreaID || window.Weekday!=weekday { continue }
        windowStart,err1:=parseAvailabilityClock(window.StartTime)
        windowEnd,err2:=parseAvailabilityClock(window.EndTime)
        if err1!=nil || err2!=nil { return false }
        if startOffset>=time.Duration(windowStart)*time.Minute && endOffset<=time.Duration(windowEnd)*time.Minute { return true }
    }
    return false
}
