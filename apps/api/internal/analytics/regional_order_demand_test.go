package analytics

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func regionalDemandTestFilter() RegionalOrderDemandFilter {
	return RegionalOrderDemandFilter{
		ObservedFrom: time.Date(2026,12,1,0,0,0,0,time.UTC),
		ObservedTo: time.Date(2026,12,10,0,0,0,0,time.UTC),
		ServiceFrom: time.Date(2026,12,10,0,0,0,0,time.UTC),
		ServiceTo: time.Date(2026,12,11,0,0,0,0,time.UTC),
		MarketCode:"OM",
	}
}

func regionalDemandTestEvent(id,orderID,tenant,market,traffic,region,city,area string,occurred,scheduled time.Time,status string) RegionalOrderDemandEvent {
	return RegionalOrderDemandEvent{
		ID:id,TenantID:tenant,MarketCode:market,TrafficClass:traffic,Type:"order.created",OccurredAt:occurred,
		Data:RegionalOrderDemandEventData{OrderID:orderID,ScheduledAt:scheduled,RegionalDimensionsStatus:status,RegionCode:region,CityCode:city,AreaCode:area},
	}
}

func TestBuildRegionalOrderDemandSnapshotCountsDistinctOrdersByUTCServiceHour(t *testing.T) {
	filter:=regionalDemandTestFilter()
	occurred:=time.Date(2026,12,5,8,0,0,0,time.UTC)
	hour:=time.Date(2026,12,10,9,0,0,0,time.UTC)
	events:=[]RegionalOrderDemandEvent{
		regionalDemandTestEvent("evt-1","private-order-1","tenant-a","OM","production","region-north","city-muscat","area-khuwair",occurred,hour.Add(15*time.Minute),"validated"),
		regionalDemandTestEvent("evt-2","private-order-2","tenant-a","OM","production","region-north","city-muscat","area-khuwair",occurred.Add(time.Minute),hour.Add(45*time.Minute),"validated"),
		regionalDemandTestEvent("evt-3","private-order-3","tenant-a","OM","production","region-south","city-sur","area-rustaq",occurred.Add(2*time.Minute),hour.Add(time.Hour+15*time.Minute),"validated"),
		// A second created fact for the same order is a correction conflict,
		// not a second unit of demand. Earliest event time wins deterministically.
		regionalDemandTestEvent("evt-4","private-order-1","tenant-a","OM","production","region-north","city-muscat","area-khuwair",occurred.Add(3*time.Minute),hour.Add(30*time.Minute),"validated"),
	}
	got,err:=BuildRegionalOrderDemandSnapshot("tenant-a",filter,true,0,false,events)
	if err!=nil { t.Fatal(err) }
	if got.EligibleOrderCount!=3 || got.SourceEventCount!=4 || got.DuplicateOrderEventCount!=1 {
		t.Fatalf("unexpected demand counts: %#v",got)
	}
	if got.Status!="correction_required" || got.SourceCoverageStatus!="complete" {
		t.Fatalf("duplicate order fact must require correction: status=%q coverage=%q",got.Status,got.SourceCoverageStatus)
	}
	if len(got.DemandBuckets)!=2 || got.DemandBuckets[0].OrderCount!=2 || got.DemandBuckets[1].OrderCount!=1 {
		t.Fatalf("unexpected UTC service-hour buckets: %#v",got.DemandBuckets)
	}
	encoded,err:=json.Marshal(got)
	if err!=nil { t.Fatal(err) }
	for _,private:=range []string{"private-order-1","private-order-2","private-order-3","customer-id","provider-id"} {
		if strings.Contains(string(encoded),private) { t.Fatalf("snapshot leaked private identifier %q: %s",private,encoded) }
	}
}

func TestBuildRegionalOrderDemandSnapshotFailsClosedForUnvalidatedGeography(t *testing.T) {
	filter:=regionalDemandTestFilter()
	event:=regionalDemandTestEvent("evt-1","order-1","tenant-a","OM","production","","","",time.Date(2026,12,5,8,0,0,0,time.UTC),time.Date(2026,12,10,9,0,0,0,time.UTC),"catalog_unavailable")
	got,err:=BuildRegionalOrderDemandSnapshot("tenant-a",filter,true,0,false,[]RegionalOrderDemandEvent{event})
	if err!=nil { t.Fatal(err) }
	if got.EligibleOrderCount!=0 || got.MissingRegionalMetadataEventCount!=1 || got.SourceCoverageStatus!="incomplete" || got.Status!="incomplete" {
		t.Fatalf("unvalidated location must remain incomplete: %#v",got)
	}
	if len(got.DemandBuckets)!=0 { t.Fatalf("unvalidated location created a demand bucket: %#v",got.DemandBuckets) }
}

func TestBuildRegionalOrderDemandSnapshotIsolatesTenantMarketTrafficAndWindows(t *testing.T) {
	filter:=regionalDemandTestFilter()
	filter.RegionCode="region-north"
	occurred:=time.Date(2026,12,5,8,0,0,0,time.UTC)
	scheduled:=time.Date(2026,12,10,9,0,0,0,time.UTC)
	events:=[]RegionalOrderDemandEvent{
		regionalDemandTestEvent("good","order-good","tenant-a","OM","production","region-north","city-muscat","area-khuwair",occurred,scheduled,"validated"),
		regionalDemandTestEvent("tenant","order-tenant","tenant-b","OM","production","region-north","city-muscat","area-khuwair",occurred,scheduled,"validated"),
		regionalDemandTestEvent("market","order-market","tenant-a","AE","production","region-north","city-muscat","area-khuwair",occurred,scheduled,"validated"),
		regionalDemandTestEvent("traffic","order-traffic","tenant-a","OM","test","region-north","city-muscat","area-khuwair",occurred,scheduled,"validated"),
		regionalDemandTestEvent("service-window","order-service-window","tenant-a","OM","production","region-north","city-muscat","area-khuwair",occurred,scheduled.Add(48*time.Hour),"validated"),
		regionalDemandTestEvent("region","order-region","tenant-a","OM","production","region-south","city-sur","area-rustaq",occurred,scheduled,"validated"),
	}
	got,err:=BuildRegionalOrderDemandSnapshot("tenant-a",filter,true,0,false,events)
	if err!=nil { t.Fatal(err) }
	if got.EligibleOrderCount!=1 || got.SourceEventCount!=2 || len(got.DemandBuckets)!=1 || got.DemandBuckets[0].OrderCount!=1 {
		t.Fatalf("scope filters were not enforced: %#v",got)
	}
}

func TestBuildRegionalOrderDemandSnapshotValidatesScopeHierarchy(t *testing.T) {
	filter:=regionalDemandTestFilter()
	filter.AreaCode="area-khuwair"
	if _,err:=BuildRegionalOrderDemandSnapshot("tenant-a",filter,true,0,false,nil);!errors.Is(err,ErrRegionalOrderDemandInput) {
		t.Fatalf("area without region/city must be rejected, got %v",err)
	}
	filter=regionalDemandTestFilter()
	filter.CityCode="city-muscat"
	if _,err:=BuildRegionalOrderDemandSnapshot("tenant-a",filter,true,0,false,nil);!errors.Is(err,ErrRegionalOrderDemandInput) {
		t.Fatalf("city without region must be rejected, got %v",err)
	}
}
