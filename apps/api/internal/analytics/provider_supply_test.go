package analytics

import (
	"errors"
	"testing"
	"time"
)

func providerSupplyEvent(id, provider, eventType string, at time.Time) ProviderLifecycleEvent {
	return ProviderLifecycleEvent{ID:id,TenantID:"tenant-1",ProviderID:provider,MarketCode:"OM",TrafficClass:"production",Type:eventType,OccurredAt:at}
}

func TestBuildProviderSupplySnapshotAppliesLifecycleAndReactivation(t *testing.T) {
	base:=time.Date(2026,12,1,0,0,0,0,time.UTC)
	events:=[]ProviderLifecycleEvent{
		providerSupplyEvent("evt-4","provider-a","provider.activated",base.Add(4*time.Hour)),
		providerSupplyEvent("evt-2","provider-a","provider.verified",base.Add(2*time.Hour)),
		providerSupplyEvent("evt-1","provider-a","provider.verified",base),
		providerSupplyEvent("evt-3","provider-b","provider.verified",base.Add(3*time.Hour)),
		providerSupplyEvent("evt-5","provider-b","provider.revoked",base.Add(5*time.Hour)),
		providerSupplyEvent("evt-6","provider-b","provider.verified",base.Add(6*time.Hour)),
		providerSupplyEvent("evt-7","provider-b","provider.activated",base.Add(7*time.Hour)),
		providerSupplyEvent("evt-8","provider-a","provider.deactivated",base.Add(8*time.Hour)),
	}
	got,err:=BuildProviderSupplySnapshot("tenant-1","OM",base.Add(9*time.Hour),true,false,0,events)
	if err!=nil { t.Fatal(err) }
	if got.Status!="available"||got.VerifiedActiveCount!=1||got.SourceEventCount!=len(events) { t.Fatalf("unexpected snapshot: %+v",got) }
	reversed:=append([]ProviderLifecycleEvent(nil),events...)
	for i,j:=0,len(reversed)-1;i<j;i,j=i+1,j-1 { reversed[i],reversed[j]=reversed[j],reversed[i] }
	replayed,err:=BuildProviderSupplySnapshot("tenant-1","OM",base.Add(9*time.Hour),true,false,0,reversed)
	if err!=nil||replayed!=got { t.Fatalf("replay changed result: got=%+v replay=%+v err=%v",got,replayed,err) }
}

func TestBuildProviderSupplySnapshotDeduplicatesAndQuarantinesConflicts(t *testing.T) {
	base:=time.Date(2026,12,1,0,0,0,0,time.UTC)
	event:=providerSupplyEvent("evt-1","provider-a","provider.verified",base)
	got,err:=BuildProviderSupplySnapshot("tenant-1","OM",base.Add(time.Hour),true,false,0,[]ProviderLifecycleEvent{event,event})
	if err!=nil||got.Status!="available"||got.SourceEventCount!=1 { t.Fatalf("identical duplicate was not idempotent: %+v err=%v",got,err) }
	conflict:=event; conflict.Type="provider.revoked"
	got,err=BuildProviderSupplySnapshot("tenant-1","OM",base.Add(time.Hour),true,false,0,[]ProviderLifecycleEvent{event,conflict})
	if err!=nil||got.Status!="incomplete"||got.QuarantinedEventCount==0||got.VerifiedActiveCount!=0 { t.Fatalf("conflicting duplicate must fail closed: %+v err=%v",got,err) }
	conflict=event
	conflict.MarketCode="BH"
	got,err=BuildProviderSupplySnapshot("tenant-1","OM",base.Add(time.Hour),true,false,0,[]ProviderLifecycleEvent{event,conflict})
	if err!=nil||got.Status!="incomplete"||got.QuarantinedEventCount==0 { t.Fatalf("cross-market event-ID reuse must fail closed before market filtering: %+v err=%v",got,err) }
}

func TestBuildProviderSupplySnapshotQuarantinesConflictingSameInstantState(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	verified := providerSupplyEvent("evt-a", "provider-a", "provider.verified", at)
	revoked := providerSupplyEvent("evt-b", "provider-a", "provider.revoked", at)
	got, err := BuildProviderSupplySnapshot("tenant-1", "OM", at.Add(time.Hour), true, false, 0, []ProviderLifecycleEvent{verified, revoked})
	if err != nil || got.Status != "incomplete" || got.QuarantinedEventCount == 0 {
		t.Fatalf("conflicting same-instant verification state must be quarantined: %+v err=%v", got, err)
	}

	activated := providerSupplyEvent("evt-c", "provider-a", "provider.activated", at)
	got, err = BuildProviderSupplySnapshot("tenant-1", "OM", at.Add(time.Hour), true, false, 0, []ProviderLifecycleEvent{verified, activated})
	if err != nil || got.Status != "available" || got.VerifiedActiveCount != 1 {
		t.Fatalf("independent verification and activation facts at one instant should compose: %+v err=%v", got, err)
	}
}

func TestBuildProviderSupplySnapshotNeverTurnsMissingCoverageIntoZero(t *testing.T) {
	base:=time.Date(2026,12,1,0,0,0,0,time.UTC)
	got,err:=BuildProviderSupplySnapshot("tenant-1","OM",base,false,false,0,nil)
	if err!=nil||got.Status!="incomplete"||got.VerifiedActiveCount!=0 { t.Fatalf("missing source coverage must be incomplete: %+v err=%v",got,err) }
	got,err=BuildProviderSupplySnapshot("tenant-1","OM",base,true,false,0,nil)
	if err!=nil||got.Status!="unavailable" { t.Fatalf("empty source must be unavailable, not zero: %+v err=%v",got,err) }
}

func TestBuildProviderSupplySnapshotScopesTenantMarketAndProduction(t *testing.T) {
	base:=time.Date(2026,12,1,0,0,0,0,time.UTC)
	foreign:=providerSupplyEvent("foreign","provider-x","provider.verified",base); foreign.TenantID="tenant-2"
	otherMarket:=providerSupplyEvent("market","provider-y","provider.verified",base); otherMarket.MarketCode="BH"
	demo:=providerSupplyEvent("demo","provider-z","provider.verified",base); demo.TrafficClass="demo"
	production:=providerSupplyEvent("production","provider-a","provider.verified",base)
	activation:=providerSupplyEvent("activation","provider-a","provider.activated",base)
	got,err:=BuildProviderSupplySnapshot("tenant-1","OM",base.Add(time.Hour),true,false,0,[]ProviderLifecycleEvent{foreign,otherMarket,demo,production,activation})
	if err!=nil||got.Status!="available"||got.VerifiedActiveCount!=1||got.SourceEventCount!=2 { t.Fatalf("scope filtering failed: %+v err=%v",got,err) }
}

func TestBuildProviderSupplySnapshotRequiresShadowCorrectionForLateFacts(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	verified := providerSupplyEvent("evt-1", "provider-a", "provider.verified", at)
	activated := providerSupplyEvent("evt-2", "provider-a", "provider.activated", at.Add(time.Minute))
	got, err := BuildProviderSupplySnapshot("tenant-1", "OM", at.Add(time.Hour), true, true, 0, []ProviderLifecycleEvent{verified, activated})
	if err != nil || got.Status != "correction_required" || got.VerifiedActiveCount != 0 {
		t.Fatalf("late facts must not silently produce a normal snapshot: %+v err=%v", got, err)
	}
}

func TestBuildProviderSupplySnapshotRejectsUnknownSourceMetadata(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	unknownTraffic := providerSupplyEvent("evt-1", "provider-a", "provider.verified", at)
	unknownTraffic.TrafficClass = "live"
	got, err := BuildProviderSupplySnapshot("tenant-1", "OM", at.Add(time.Hour), true, false, 0, []ProviderLifecycleEvent{unknownTraffic})
	if err != nil || got.Status != "incomplete" || got.QuarantinedEventCount == 0 {
		t.Fatalf("unknown traffic class must be quarantined: %+v err=%v", got, err)
	}
	invalidMarket := providerSupplyEvent("evt-2", "provider-a", "provider.verified", at)
	invalidMarket.MarketCode = "om"
	got, err = BuildProviderSupplySnapshot("tenant-1", "OM", at.Add(time.Hour), true, false, 0, []ProviderLifecycleEvent{invalidMarket})
	if err != nil || got.Status != "incomplete" || got.QuarantinedEventCount == 0 {
		t.Fatalf("invalid market metadata must be quarantined: %+v err=%v", got, err)
	}
}

func TestBuildProviderSupplySnapshotRejectsInvalidInput(t *testing.T) {
	_,err:=BuildProviderSupplySnapshot("","OM",time.Now(),true,false,0,nil)
	if !errors.Is(err,ErrProviderSupplySnapshotInput) { t.Fatalf("missing tenant must be rejected: %v",err) }
}


func TestBuildRegionalProviderSupplySnapshotDeduplicatesAndTracksServiceAreaLifecycle(t *testing.T) {
	base:=time.Date(2026,12,1,0,0,0,0,time.UTC)
	prev:=providerSupplyEventData{RegionCode:"region-1",CityCode:"city-1",AreaCode:"area-1",Active:true,Version:1}
	prevInactive:=providerSupplyEventData{RegionCode:"region-2",CityCode:"city-2",AreaCode:"area-2",Active:false,Version:3}
	makeLifecycle:=func(id,typ string,at time.Time)RegionalProviderSupplyEvent{
		return RegionalProviderSupplyEvent{ID:id,TenantID:"tenant-1",MarketCode:"OM",TrafficClass:"production",Type:typ,OccurredAt:at,
			Data:providerSupplyEventData{ProviderID:"provider-a"}}
	}
	makeArea:=func(id,action,region,city,area string,active bool,version int,at time.Time,previous *providerSupplyEventData)RegionalProviderSupplyEvent{
		d:=providerSupplyEventData{ProviderID:"provider-a",ServiceAreaID:"sa-1",Action:action,RegionCode:region,CityCode:city,AreaCode:area,Active:active,Version:version}
		if previous!=nil{d.PreviousRegionCode=previous.RegionCode;d.PreviousCityCode=previous.CityCode;d.PreviousAreaCode=previous.AreaCode;d.PreviousActive=&previous.Active;d.PreviousVersion=&previous.Version}
		return RegionalProviderSupplyEvent{ID:id,TenantID:"tenant-1",MarketCode:"OM",TrafficClass:"production",Type:"provider.service_area_changed",OccurredAt:at,Data:d}
	}
	events:=[]RegionalProviderSupplyEvent{
		makeLifecycle("v","provider.verified",base),makeLifecycle("a","provider.activated",base.Add(time.Minute)),
		makeArea("create","created","region-1","city-1","area-1",true,1,base.Add(2*time.Minute),nil),
		makeArea("move","updated","region-2","city-2","area-2",true,2,base.Add(3*time.Minute),&prev),
		makeArea("deactivate","deactivated","region-2","city-2","area-2",false,3,base.Add(4*time.Minute),func()*providerSupplyEventData{x:=providerSupplyEventData{RegionCode:"region-2",CityCode:"city-2",AreaCode:"area-2",Active:true,Version:2};return &x}()),
		makeArea("reactivate","reactivated","region-2","city-2","area-2",true,4,base.Add(5*time.Minute),&prevInactive),
	}
	old,err:=BuildRegionalProviderSupplySnapshot("tenant-1","OM","production","region-1","","",base.Add(time.Hour),true,true,false,0,events)
	if err!=nil||old.Status!="available"||old.VerifiedActiveCount!=0{t.Fatalf("moved provider must leave old region: %+v err=%v",old,err)}
	current,err:=BuildRegionalProviderSupplySnapshot("tenant-1","OM","production","region-2","","",base.Add(time.Hour),true,true,false,0,events)
	if err!=nil||current.VerifiedActiveCount!=1{t.Fatalf("reactivated provider must count in new region: %+v err=%v",current,err)}
	closed,err:=BuildRegionalProviderSupplySnapshot("tenant-1","OM","production","region-2","","",base.Add(4*time.Minute+time.Second),true,true,false,0,events)
	if err!=nil||closed.VerifiedActiveCount!=0{t.Fatalf("deactivation must remove regional supply: %+v err=%v",closed,err)}
	unattested,err:=BuildRegionalProviderSupplySnapshot("tenant-1","OM","production","region-2","","",base.Add(time.Hour),true,false,false,0,events)
	if err!=nil||unattested.Status!="incomplete"||unattested.SourceCoverageStatus!="unattested"||unattested.VerifiedActiveCount!=1{
		t.Fatalf("unattested source must expose provisional count as incomplete: %+v err=%v",unattested,err)}
}
