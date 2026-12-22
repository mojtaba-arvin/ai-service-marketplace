package marketplace

import (
    "errors"
    "net/http"
    "testing"
    "time"
)

func TestNormalizeAvailabilityScheduleInput(t *testing.T) {
    input:=ProviderAvailabilityScheduleInput{
        Timezone:" UTC ",
        WeeklyWindows:[]ProviderWeeklyAvailabilityWindow{
            {ServiceAreaID:"area-b",Weekday:2,StartTime:"13:00",EndTime:"17:00"},
            {ServiceAreaID:"area-b",Weekday:2,StartTime:"09:00",EndTime:"12:00"},
        },
        Exceptions:[]ProviderAvailabilityException{
            {ServiceAreaID:"area-b",Date:"2026-01-05",StartTime:"10:00",EndTime:"11:00",Type:"available"},
        },
    }
    normalized,err:=normalizeAvailabilityScheduleInput(input)
    if err!=nil { t.Fatal(err) }
    if normalized.Timezone!="UTC" || normalized.WeeklyWindows[0].StartTime!="09:00" || normalized.WeeklyWindows[1].StartTime!="13:00" {
        t.Fatalf("schedule normalization = %#v",normalized)
    }
    overlap:=input
    overlap.WeeklyWindows=[]ProviderWeeklyAvailabilityWindow{
        {ServiceAreaID:"area-b",Weekday:2,StartTime:"09:00",EndTime:"12:00"},
        {ServiceAreaID:"area-b",Weekday:2,StartTime:"11:00",EndTime:"13:00"},
    }
    if _,err=normalizeAvailabilityScheduleInput(overlap); !errors.Is(err,ErrAvailabilityOverlap) {
        t.Fatalf("overlapping weekly windows = %v; want overlap",err)
    }
    invalidTimezone:=input
    invalidTimezone.Timezone="Invalid/Timezone"
    if _,err=normalizeAvailabilityScheduleInput(invalidTimezone); !errors.Is(err,ErrInvalidAvailability) {
        t.Fatalf("invalid timezone = %v; want invalid availability",err)
    }
    overlappingExceptions:=input
    overlappingExceptions.Exceptions=[]ProviderAvailabilityException{
        {ServiceAreaID:"area-b",Date:"2026-01-05",StartTime:"10:00",EndTime:"12:00",Type:"available"},
        {ServiceAreaID:"area-b",Date:"2026-01-05",StartTime:"11:00",EndTime:"13:00",Type:"unavailable"},
    }
    if _,err=normalizeAvailabilityScheduleInput(overlappingExceptions); !errors.Is(err,ErrAvailabilityOverlap) {
        t.Fatalf("overlapping exceptions = %v; want overlap",err)
    }
}

func TestAvailabilityScheduleRejectsDSTGapAndFold(t *testing.T) {
    cases:=[]ProviderAvailabilityException{
        {ServiceAreaID:"area",Date:"2025-03-09",StartTime:"02:30",EndTime:"03:30",Type:"available"},
        {ServiceAreaID:"area",Date:"2025-11-02",StartTime:"01:30",EndTime:"02:30",Type:"available"},
    }
    for _,exception:=range cases {
        input:=ProviderAvailabilityScheduleInput{Timezone:"America/New_York",Exceptions:[]ProviderAvailabilityException{exception}}
        if _,err:=normalizeAvailabilityScheduleInput(input); !errors.Is(err,ErrInvalidAvailability) {
            t.Fatalf("DST transition exception %#v = %v; want invalid availability",exception,err)
        }
    }
}

func TestAvailabilityScheduleAllowsBooking(t *testing.T) {
    schedule:=ProviderAvailabilitySchedule{
        Timezone:"UTC",Enabled:true,
        WeeklyWindows:[]ProviderWeeklyAvailabilityWindow{
            {ServiceAreaID:"area-1",Weekday:int(time.Monday),StartTime:"09:00",EndTime:"17:00"},
        },
        Exceptions:[]ProviderAvailabilityException{
            {ServiceAreaID:"area-1",Date:"2026-01-06",StartTime:"12:00",EndTime:"13:00",Type:"available"},
            {ServiceAreaID:"area-1",Date:"2026-01-05",StartTime:"10:30",EndTime:"10:45",Type:"unavailable"},
        },
    }
    mondayStart:=time.Date(2026,1,5,9,0,0,0,time.UTC)
    if !availabilityScheduleAllowsBooking(schedule,"area-1",mondayStart,mondayStart.Add(time.Hour)) {
        t.Fatal("weekly window should allow booking outside the unavailable exception")
    }
    windowEndStart:=time.Date(2026,1,5,16,59,0,0,time.UTC)
    if availabilityScheduleAllowsBooking(schedule,"area-1",windowEndStart,windowEndStart.Add(90*time.Second)) {
        t.Fatal("booking that exceeds the weekly window by sub-minute precision must be rejected")
    }
    unavailableStart:=time.Date(2026,1,5,10,30,0,0,time.UTC)
    if availabilityScheduleAllowsBooking(schedule,"area-1",unavailableStart,unavailableStart.Add(15*time.Minute)) {
        t.Fatal("unavailable exception must block an overlapping booking")
    }
    tuesdayStart:=time.Date(2026,1,6,12,0,0,0,time.UTC)
    if !availabilityScheduleAllowsBooking(schedule,"area-1",tuesdayStart,tuesdayStart.Add(30*time.Minute)) {
        t.Fatal("available exception should add a booking window")
    }
    schedule.Enabled=false
    if availabilityScheduleAllowsBooking(schedule,"area-1",mondayStart,mondayStart.Add(time.Hour)) {
        t.Fatal("paused schedule must not allow future booking")
    }
    schedule.Enabled=true
    if availabilityScheduleAllowsBooking(schedule,"area-1",mondayStart,mondayStart.Add(15*time.Hour)) {
        t.Fatal("booking spanning beyond the local day/window must be rejected")
    }
}


func TestParseAvailabilityIfMatchRequiresStrongQuotedVersion(t *testing.T) {
    cases:=[]struct{
        name string
        header string
        want int
        wantErr error
    }{
        {name:"initial version",header:"\"0\"",want:0},
        {name:"current version",header:"\"12\"",want:12},
        {name:"missing",wantErr:ErrAvailabilityPreconditionRequired},
        {name:"weak validator",header:"W/\"12\"",wantErr:ErrInvalidAvailabilityPrecondition},
        {name:"unquoted",header:"12",wantErr:ErrInvalidAvailabilityPrecondition},
        {name:"unterminated",header:"\"12",wantErr:ErrInvalidAvailabilityPrecondition},
        {name:"negative",header:"\"-1\"",wantErr:ErrInvalidAvailabilityPrecondition},
        {name:"wildcard",header:"*",wantErr:ErrInvalidAvailabilityPrecondition},
    }
    for _,tt:=range cases {
        t.Run(tt.name,func(t *testing.T) {
            request:=&http.Request{Header:make(http.Header)}
            if tt.header!="" { request.Header.Set("If-Match",tt.header) }
            got,err:=parseAvailabilityIfMatch(request)
            if err!=tt.wantErr { t.Fatalf("error=%v; want %v",err,tt.wantErr) }
            if err==nil && got!=tt.want { t.Fatalf("version=%d; want %d",got,tt.want) }
        })
    }
}
