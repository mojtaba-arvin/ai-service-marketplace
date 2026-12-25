package analytics

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func openRegionalOrderDemandQueryTestDB(t *testing.T) (*pgx.Conn,context.Context) {
	t.Helper()
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	t.Cleanup(cancel)
	conn,err:=pgx.Connect(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	t.Cleanup(func(){ _=conn.Close(context.Background()) })
	statements:=[]string{
		`CREATE TEMP TABLE analytics_projection_generations (tenant_id text,generation_id text,consumer_name text,status text)`,
		`CREATE TEMP TABLE analytics_active_generations (tenant_id text,generation_id text)`,
		`CREATE TEMP TABLE analytics_event_facts (tenant_id text,generation_id text,event_id text,outbox_event_id bigint,event_type text,occurred_at timestamptz,market_code char(2),traffic_class text,data jsonb,event_time_family text,included_in_metrics boolean,late_arrival boolean,ingested_at timestamptz,ingestion_time_trusted boolean)`,
		`CREATE TEMP TABLE analytics_event_quarantine (tenant_id text,generation_id text,outbox_event_id bigint,event_type text,event_time_family text,occurred_at timestamptz,market_code char(2))`,
		`CREATE TEMP TABLE analytics_event_duplicates (tenant_id text,generation_id text,event_id text,event_time_family text,occurred_at timestamptz,market_code char(2),outbox_event_id bigint,canonical_outbox_event_id bigint)`,
		`CREATE TEMP TABLE outbox_events (id bigint,event_type text,payload jsonb)`,
		`CREATE TEMP TABLE processed_events (consumer_name text,event_id bigint)`,
	}
	for _,statement:=range statements { if _,err=conn.Exec(ctx,statement);err!=nil { t.Fatal(err) } }
	if _,err=conn.Exec(ctx,`INSERT INTO analytics_projection_generations VALUES('tenant-a','generation-1','analytics-a','active')`);err!=nil { t.Fatal(err) }
	if _,err=conn.Exec(ctx,`INSERT INTO analytics_active_generations VALUES('tenant-a','generation-1')`);err!=nil { t.Fatal(err) }
	return conn,ctx
}

func regionalDemandQueryTestFilter() RegionalOrderDemandFilter {
	return RegionalOrderDemandFilter{
		ObservedFrom:time.Date(2026,12,20,0,0,0,0,time.UTC),
		ObservedTo:time.Date(2026,12,21,0,0,0,0,time.UTC),
		ServiceFrom:time.Date(2026,12,21,0,0,0,0,time.UTC),
		ServiceTo:time.Date(2026,12,22,0,0,0,0,time.UTC),
		MarketCode:"OM",
	}
}

func insertRegionalOrderDemandOutbox(t *testing.T,ctx context.Context,conn *pgx.Conn,id int64,tenant,market,traffic string,occurred time.Time) {
	t.Helper()
	payload,err:=json.Marshal(map[string]any{
		"id":"pending-"+time.Now().UTC().Format("150405.000000000"),
		"version":1,"type":"order.created","tenant_id":tenant,"occurred_at":occurred.UTC(),
		"metadata":map[string]string{"market_code":market,"traffic_class":traffic},
	})
	if err!=nil { t.Fatal(err) }
	if _,err=conn.Exec(ctx,`INSERT INTO outbox_events(id,event_type,payload) VALUES($1,'order.created',$2::jsonb)`,id,payload);err!=nil { t.Fatal(err) }
}

func insertRegionalOrderDemandFact(t *testing.T,ctx context.Context,conn *pgx.Conn,id string,outboxID int64,tenant,market,traffic string,occurred,scheduled time.Time,status,region,city,area string,late,included,trusted bool) {
	t.Helper()
	data:=map[string]any{"order_id":"private-"+id,"scheduled_at":scheduled.UTC(),"regional_dimensions_status":status}
	if region!="" { data["region_code"]=region }
	if city!="" { data["city_code"]=city }
	if area!="" { data["area_code"]=area }
	raw,err:=json.Marshal(data)
	if err!=nil { t.Fatal(err) }
	if _,err=conn.Exec(ctx,`
		INSERT INTO analytics_event_facts
			(tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,
			 data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted)
		VALUES($1,'generation-1',$2,$3,'order.created',$4,NULLIF($5,'')::char(2),NULLIF($6,''),$7::jsonb,
		       'order_funnel',$8,$9,$4::timestamptz+interval '1 minute',$10)
	`,tenant,id,outboxID,occurred,market,traffic,raw,included,late,trusted);err!=nil { t.Fatal(err) }
	insertRegionalOrderDemandOutbox(t,ctx,conn,outboxID,tenant,market,traffic,occurred)
	if _,err=conn.Exec(ctx,`INSERT INTO processed_events VALUES('analytics-a',$1)`,outboxID);err!=nil { t.Fatal(err) }
}

func TestQueryRegionalOrderDemandSnapshotUsesOnlyAnalyticsFactsAndProtectsPrivacy(t *testing.T) {
	conn,ctx:=openRegionalOrderDemandQueryTestDB(t)
	occurred:=time.Date(2026,12,20,12,0,0,0,time.UTC)
	scheduled:=time.Date(2026,12,21,9,15,0,0,time.UTC)
	insertRegionalOrderDemandFact(t,ctx,conn,"evt-1",1,"tenant-a","OM","production",occurred,scheduled,"validated","region-north","city-muscat","area-khuwair",false,true,true)
	insertRegionalOrderDemandFact(t,ctx,conn,"evt-2",2,"tenant-a","OM","production",occurred.Add(time.Minute),scheduled.Add(20*time.Minute),"validated","region-north","city-muscat","area-khuwair",false,true,true)
	insertRegionalOrderDemandFact(t,ctx,conn,"evt-3",3,"tenant-a","OM","production",occurred.Add(2*time.Minute),scheduled.Add(time.Hour),"validated","region-south","city-sur","area-rustaq",false,true,true)
	// Other tenants, markets and non-production traffic are not part of this snapshot.
	if _,err:=conn.Exec(ctx,`
		INSERT INTO analytics_event_facts
			(tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted)
		VALUES
		('tenant-b','generation-b','other-tenant',30,'order.created',$1,'OM','production',$2::jsonb,'order_funnel',true,false,$1,true),
		('tenant-a','generation-1','other-market',31,'order.created',$1,'AE','production',$2::jsonb,'order_funnel',true,false,$1,true),
		('tenant-a','generation-1','test-traffic',32,'order.created',$1,'OM','test',$2::jsonb,'order_funnel',true,false,$1,true)
	`,occurred,[]byte(`{"order_id":"ignored","scheduled_at":"2026-12-21T09:00:00Z","regional_dimensions_status":"validated","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair"}`));err!=nil { t.Fatal(err) }

	// The temporary database contains Analytics/outbox tables only. No
	// operational orders, customers, providers or service-area tables exist.
	snapshot,err:=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",regionalDemandQueryTestFilter())
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="finalized" || !snapshot.DataReady || snapshot.GenerationID!="generation-1" || snapshot.EligibleOrderCount!=3 || snapshot.SourceCoverageStatus!="complete" {
		t.Fatalf("unexpected complete demand snapshot: %#v",snapshot)
	}
	if len(snapshot.DemandBuckets)!=2 || snapshot.DemandBuckets[0].OrderCount!=2 || snapshot.DemandBuckets[1].OrderCount!=1 {
		t.Fatalf("unexpected demand buckets: %#v",snapshot.DemandBuckets)
	}
	encoded,err:=json.Marshal(snapshot)
	if err!=nil { t.Fatal(err) }
	for _,private:=range []string{"private-evt-1","private-evt-2","private-evt-3","customer-id","provider-id"} {
		if strings.Contains(string(encoded),private) { t.Fatalf("private identifier leaked: %s",encoded) }
	}
}

func TestQueryRegionalOrderDemandSnapshotFailsClosedForMissingGeographyAndPendingEvents(t *testing.T) {
	conn,ctx:=openRegionalOrderDemandQueryTestDB(t)
	occurred:=time.Date(2026,12,20,12,0,0,0,time.UTC)
	scheduled:=time.Date(2026,12,21,9,0,0,0,time.UTC)
	insertRegionalOrderDemandFact(t,ctx,conn,"evt-1",1,"tenant-a","OM","production",occurred,scheduled,"catalog_unavailable","","","",false,true,true)
	snapshot,err:=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",regionalDemandQueryTestFilter())
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="incomplete" || snapshot.DataReady || snapshot.MissingRegionalMetadataEventCount!=1 || snapshot.EligibleOrderCount!=0 {
		t.Fatalf("unvalidated geography must remain incomplete: %#v",snapshot)
	}

	insertRegionalOrderDemandOutbox(t,ctx,conn,2,"tenant-a","OM","production",occurred.Add(2*time.Minute))
	snapshot,err=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",regionalDemandQueryTestFilter())
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="incomplete" || snapshot.PendingEventCount!=1 || snapshot.DataReady {
		t.Fatalf("pending order event must prevent readiness: %#v",snapshot)
	}
}

func TestQueryRegionalOrderDemandSnapshotDetectsQuarantineDuplicateAndImmatureWindow(t *testing.T) {
	conn,ctx:=openRegionalOrderDemandQueryTestDB(t)
	occurred:=time.Date(2026,12,20,12,0,0,0,time.UTC)
	scheduled:=time.Date(2026,12,21,9,0,0,0,time.UTC)
	insertRegionalOrderDemandFact(t,ctx,conn,"evt-1",1,"tenant-a","OM","production",occurred,scheduled,"validated","region-north","city-muscat","area-khuwair",false,true,true)
	if _,err:=conn.Exec(ctx,`INSERT INTO analytics_event_duplicates VALUES('tenant-a','generation-1','evt-1','order_funnel',$1,'OM',0,1)`,occurred);err!=nil { t.Fatal(err) }
	snapshot,err:=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",regionalDemandQueryTestFilter())
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="correction_required" || snapshot.DuplicateReorderConflictCount!=1 || snapshot.DataReady {
		t.Fatalf("duplicate reorder conflict must require correction: %#v",snapshot)
	}
	if _,err=conn.Exec(ctx,`DELETE FROM analytics_event_duplicates`);err!=nil { t.Fatal(err) }

	// An event with invalid scheduled_at cannot be unmarshalled into a
	// projection fact and keeps the source incomplete.
	badData:=[]byte(`{"order_id":"bad","scheduled_at":"not-a-time","regional_dimensions_status":"validated","region_code":"region-north","city_code":"city-muscat","area_code":"area-khuwair"}`)
	if _,err=conn.Exec(ctx,`
		INSERT INTO analytics_event_facts
			(tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted)
		VALUES('tenant-a','generation-1','bad-time',4,'order.created',$1,'OM','production',$2::jsonb,'order_funnel',true,false,$1,true)
	`,occurred,badData);err!=nil { t.Fatal(err) }
	insertRegionalOrderDemandOutbox(t,ctx,conn,4,"tenant-a","OM","production",occurred)
	if _,err=conn.Exec(ctx,`INSERT INTO processed_events VALUES('analytics-a',4)`);err!=nil { t.Fatal(err) }
	snapshot,err=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",regionalDemandQueryTestFilter())
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="incomplete" || snapshot.QuarantinedEventCount==0 || snapshot.DataReady {
		t.Fatalf("invalid scheduled time must be incomplete: %#v",snapshot)
	}
	insertRegionalOrderDemandOutbox(t,ctx,conn,6,"tenant-a","OM","production",occurred.Add(4*time.Minute))
	if _,err=conn.Exec(ctx,`INSERT INTO processed_events VALUES('analytics-a',6)`);err!=nil { t.Fatal(err) }
	if _,err=conn.Exec(ctx,`INSERT INTO analytics_event_quarantine VALUES('tenant-a','generation-1',6,'order.created','order_funnel',$1,'OM')`,occurred.Add(4*time.Minute));err!=nil { t.Fatal(err) }
	snapshot,err=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",regionalDemandQueryTestFilter())
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="incomplete" || snapshot.QuarantinedEventCount==0 || snapshot.DataReady {
		t.Fatalf("quarantined order event must be incomplete: %#v",snapshot)
	}

	// A recent observation-window end is newer than the 72-hour watermark.
	now:=time.Now().UTC()
	recentFilter:=RegionalOrderDemandFilter{
		ObservedFrom:now.Add(-24*time.Hour),ObservedTo:now.Add(-time.Hour),
		ServiceFrom:now.Add(time.Hour),ServiceTo:now.Add(24*time.Hour),MarketCode:"OM",
	}
	if _,err=conn.Exec(ctx,`DELETE FROM analytics_event_facts WHERE event_id='bad-time'`);err!=nil { t.Fatal(err) }
	if _,err=conn.Exec(ctx,`DELETE FROM outbox_events WHERE id=4`);err!=nil { t.Fatal(err) }
	if _,err=conn.Exec(ctx,`DELETE FROM processed_events WHERE event_id=4`);err!=nil { t.Fatal(err) }
	recentOccurred:=now.Add(-2*time.Hour)
	recentScheduled:=now.Add(3*time.Hour)
	insertRegionalOrderDemandFact(t,ctx,conn,"recent",5,"tenant-a","OM","production",recentOccurred,recentScheduled,"validated","region-north","city-muscat","area-khuwair",false,true,true)
	snapshot,err=QueryRegionalOrderDemandSnapshot(ctx,conn,"tenant-a",recentFilter)
	if err!=nil { t.Fatal(err) }
	if snapshot.Status!="immature" || snapshot.DataReady {
		t.Fatalf("event window newer than watermark must be immature: %#v",snapshot)
	}
}
