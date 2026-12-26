package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMarketLocalDayBoundsUsesDST(t *testing.T) {
	day := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
	start, end, err := MarketLocalDayBounds(day, "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if got := end.Sub(start); got != 23*time.Hour {
		t.Fatalf("spring-forward market day duration=%s, want 23h", got)
	}
	day = time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	start, end, err = MarketLocalDayBounds(day, "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if got := end.Sub(start); got != 25*time.Hour {
		t.Fatalf("fall-back market day duration=%s, want 25h", got)
	}
	if _, _, err = MarketLocalDayBounds(day, "Not/A-Timezone"); err == nil {
		t.Fatal("invalid timezone must fail closed")
	}
}

func openProviderSupplyQueryTestDB(t *testing.T) (*pgx.Conn, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	statements := []string{
		`CREATE TEMP TABLE analytics_projection_generations (tenant_id text,generation_id text,consumer_name text,status text)`,
		`CREATE TEMP TABLE analytics_active_generations (tenant_id text,generation_id text)`,
		`CREATE TEMP TABLE analytics_event_facts (tenant_id text,generation_id text,event_id text,outbox_event_id bigint,event_type text,occurred_at timestamptz,market_code char(2),traffic_class text,data jsonb,event_time_family text,included_in_metrics boolean,late_arrival boolean,ingested_at timestamptz,ingestion_time_trusted boolean)`,
		`CREATE TEMP TABLE analytics_event_quarantine (tenant_id text,generation_id text,outbox_event_id bigint,event_type text,event_time_family text,occurred_at timestamptz,market_code char(2))`,
		`CREATE TEMP TABLE analytics_event_duplicates (tenant_id text,generation_id text,event_id text,event_time_family text,occurred_at timestamptz,market_code char(2),outbox_event_id bigint,canonical_outbox_event_id bigint)`,
		`CREATE TEMP TABLE outbox_events (id bigint,event_type text,payload jsonb)`,
		`CREATE TEMP TABLE processed_events (consumer_name text,event_id bigint)`,
	}
	for _, statement := range statements {
		if _, err = conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = conn.Exec(ctx, `INSERT INTO analytics_projection_generations VALUES ('tenant-a','generation-1','analytics-a','active')`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `INSERT INTO analytics_active_generations VALUES ('tenant-a','generation-1')`); err != nil {
		t.Fatal(err)
	}
	return conn, ctx
}

func insertProviderSupplyFact(t *testing.T, ctx context.Context, conn *pgx.Conn, id string, outboxID int64, eventType, providerID string, occurredAt time.Time, marketCode, trafficClass string, late, included, trusted bool) {
	t.Helper()
	data, err := json.Marshal(map[string]string{"provider_id": providerID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `
		INSERT INTO analytics_event_facts
			(tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,
			 data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted)
		VALUES('tenant-a','generation-1',$1,$2,$3,$4::timestamptz,NULLIF($5,'')::char(2),NULLIF($6,''),
		       $7::jsonb,'provider_supply',$8,$9,$4::timestamptz + interval '1 minute',$10)
	`, id, outboxID, eventType, occurredAt, marketCode, trafficClass, data, included, late, trusted)
	if err != nil {
		t.Fatal(err)
	}
}

func insertProviderOutboxEvent(t *testing.T, ctx context.Context, conn *pgx.Conn, id int64, eventType, tenantID, marketCode string, occurredAt time.Time) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"id": "pending-" + time.Now().UTC().Format("150405.000000000"),
		"version": 1,
		"type": eventType,
		"tenant_id": tenantID,
		"occurred_at": occurredAt.UTC(),
		"metadata": map[string]string{"market_code": marketCode, "traffic_class": "production"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `INSERT INTO outbox_events(id,event_type,payload) VALUES($1,$2,$3::jsonb)`, id, eventType, payload)
	if err != nil {
		t.Fatal(err)
	}
}

func TestQueryProviderSupplySnapshotCompletenessAndPrivacy(t *testing.T) {
	conn, ctx := openProviderSupplyQueryTestDB(t)
	occurredAt := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	insertProviderSupplyFact(t, ctx, conn, "verified-1", 1, "provider.verified", "private-provider-id", occurredAt, "OM", "production", false, true, true)
	insertProviderSupplyFact(t, ctx, conn, "active-1", 2, "provider.activated", "private-provider-id", occurredAt.Add(time.Second), "OM", "production", false, true, true)
	insertProviderOutboxEvent(t, ctx, conn, 1, "provider.verified", "tenant-a", "OM", occurredAt)
	insertProviderOutboxEvent(t, ctx, conn, 2, "provider.activated", "tenant-a", "OM", occurredAt.Add(time.Second))
	_, err := conn.Exec(ctx, `INSERT INTO processed_events VALUES('analytics-a',1),('analytics-a',2)`)
	if err != nil {
		t.Fatal(err)
	}

	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	snapshot, err := QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Status != "finalized" || snapshot.GenerationID != "generation-1" || snapshot.VerifiedActiveCount != 1 || snapshot.SourceEventCount != 2 {
		t.Fatalf("unexpected complete snapshot: %#v", snapshot)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-provider-id") {
		t.Fatal("provider identity leaked from aggregate snapshot")
	}

	// Facts belonging to another tenant never enter this tenant's snapshot.
	if _, err = conn.Exec(ctx, `
		INSERT INTO analytics_event_facts
			(tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,
			 data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted)
		VALUES('tenant-b','generation-b','other-tenant-event',30,'provider.activated',$1,'OM','production',
		       '{"provider_id":"other-tenant-private"}'::jsonb,'provider_supply',true,false,$1,true)
	`, occurredAt); err != nil {
		t.Fatal(err)
	}
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.SourceEventCount != 2 || snapshot.VerifiedActiveCount != 1 {
		t.Fatalf("cross-tenant fact affected snapshot: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_facts WHERE tenant_id='tenant-b'`)

	// A relevant unprocessed source event prevents a false zero/final count.
	insertProviderOutboxEvent(t, ctx, conn, 3, "provider.activated", "tenant-a", "OM", occurredAt.Add(2*time.Second))
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "incomplete" || snapshot.PendingEventCount != 1 {
		t.Fatalf("pending source must be incomplete: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM outbox_events WHERE id=3`)

	insertProviderOutboxEvent(t, ctx, conn, 9, "provider.activated", "tenant-a", "OM", occurredAt)
	if _, err = conn.Exec(ctx, `INSERT INTO processed_events VALUES('analytics-a',9)`); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, `INSERT INTO analytics_event_quarantine VALUES('tenant-a','generation-1',9,'provider.activated','provider_supply',$1,'OM')`, occurredAt)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "incomplete" || snapshot.QuarantinedEventCount != 1 {
		t.Fatalf("quarantined source must be incomplete: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_quarantine`)
	_, _ = conn.Exec(ctx, `DELETE FROM outbox_events WHERE id=9`)
	_, _ = conn.Exec(ctx, `DELETE FROM processed_events WHERE event_id=9`)

	// A legacy fact with untrusted ingestion provenance cannot be finalized.
	insertProviderSupplyFact(t, ctx, conn, "untrusted", 7, "provider.activated", "private-provider-id", occurredAt.Add(2500*time.Millisecond), "OM", "production", false, true, false)
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "incomplete" || snapshot.UntrustedEventCount != 1 {
		t.Fatalf("untrusted ingestion time must be incomplete: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_facts WHERE event_id='untrusted'`)

	// A duplicate delivered before its canonical row requires deterministic correction.
	if _, err = conn.Exec(ctx, `INSERT INTO analytics_event_duplicates VALUES('tenant-a','generation-1','verified-1','provider_supply',$1,'OM',0,1)`, occurredAt); err != nil {
		t.Fatal(err)
	}
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "correction_required" || snapshot.DuplicateReorderConflictCount != 1 {
		t.Fatalf("duplicate reorder conflict must require correction: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_duplicates`)

	insertProviderSupplyFact(t, ctx, conn, "late-excluded", 4, "provider.deactivated", "private-provider-id", occurredAt.Add(3*time.Second), "OM", "production", true, false, true)
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "correction_required" || snapshot.LateEventCount != 1 || snapshot.LateIncludedEventCount != 0 {
		t.Fatalf("excluded late event must require correction: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_facts WHERE event_id='late-excluded'`)

	insertProviderSupplyFact(t, ctx, conn, "late-included", 5, "provider.deactivated", "private-provider-id", occurredAt.Add(4*time.Second), "OM", "production", true, true, true)
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "corrected" || snapshot.LateEventCount != 1 || snapshot.LateIncludedEventCount != 1 {
		t.Fatalf("included late event must mark a corrected snapshot: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_facts WHERE event_id='late-included'`)

	insertProviderSupplyFact(t, ctx, conn, "missing-metadata", 6, "provider.activated", "private-provider-id", occurredAt.Add(5*time.Second), "", "", false, true, true)
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "incomplete" || snapshot.ExcludedEventCount != 1 {
		t.Fatalf("missing market metadata must be incomplete: snapshot=%#v err=%v", snapshot, err)
	}
	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_facts WHERE event_id='missing-metadata'`)

	_, _ = conn.Exec(ctx, `DELETE FROM analytics_event_facts`)
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil || snapshot.Status != "unavailable" || snapshot.VerifiedActiveCount != 0 {
		t.Fatalf("empty source must be unavailable, not zero supply: snapshot=%#v err=%v", snapshot, err)
	}

	// A current market-local day with source events cannot be finalized before the 72-hour watermark.
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(location)
	localStart := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
	currentEventAt := localStart.Add(time.Hour).UTC()
	insertProviderSupplyFact(t, ctx, conn, "today-verified", 20, "provider.verified", "private-provider-id", currentEventAt, "OM", "production", false, true, true)
	insertProviderSupplyFact(t, ctx, conn, "today-active", 21, "provider.activated", "private-provider-id", currentEventAt.Add(time.Second), "OM", "production", false, true, true)
	insertProviderOutboxEvent(t, ctx, conn, 20, "provider.verified", "tenant-a", "OM", currentEventAt)
	insertProviderOutboxEvent(t, ctx, conn, 21, "provider.activated", "tenant-a", "OM", currentEventAt.Add(time.Second))
	if _, err = conn.Exec(ctx, `INSERT INTO processed_events VALUES('analytics-a',20),('analytics-a',21)`); err != nil {
		t.Fatal(err)
	}
	snapshot, err = QueryProviderSupplySnapshot(ctx, conn, "tenant-a", "OM", today, "Europe/Berlin")
	if err != nil || snapshot.Status != "immature" {
		t.Fatalf("current day must not be presented as finalized: snapshot=%#v err=%v", snapshot, err)
	}
}

type blockingProviderSupplyDB struct {
	conn *pgx.Conn
	started chan struct{}
	release chan struct{}
	once sync.Once
}

func (db *blockingProviderSupplyDB) BeginTx(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	tx, err := db.conn.BeginTx(ctx, options)
	if err != nil { return nil, err }
	return &blockingProviderSupplyTx{Tx: tx, started: db.started, release: db.release, once: &db.once}, nil
}

type blockingProviderSupplyTx struct {
	pgx.Tx
	started chan struct{}
	release chan struct{}
	once *sync.Once
}

func (tx *blockingProviderSupplyTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	row := tx.Tx.QueryRow(ctx, sql, args...)
	tx.once.Do(func() { close(tx.started); <-tx.release })
	return row
}

func openProviderSupplyConcurrencyDB(t *testing.T) (*pgx.Conn, *pgx.Conn, context.Context) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	reader, err := pgx.Connect(ctx, dsn)
	if err != nil { t.Fatal(err) }
	writer, err := pgx.Connect(ctx, dsn)
	if err != nil { _ = reader.Close(context.Background()); t.Fatal(err) }
	schema := fmt.Sprintf("provider_supply_concurrency_%d", time.Now().UTC().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err = writer.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil { t.Fatal(err) }
	if _, err = reader.Exec(ctx, "SET search_path TO "+quotedSchema); err != nil { t.Fatal(err) }
	if _, err = writer.Exec(ctx, "SET search_path TO "+quotedSchema); err != nil { t.Fatal(err) }
	statements := []string{
		`CREATE TABLE analytics_projection_generations (tenant_id text,generation_id text,consumer_name text,status text)`,
		`CREATE TABLE analytics_active_generations (tenant_id text,generation_id text)`,
		`CREATE TABLE analytics_event_facts (tenant_id text,generation_id text,event_id text,outbox_event_id bigint,event_type text,occurred_at timestamptz,market_code char(2),traffic_class text,data jsonb,event_time_family text,included_in_metrics boolean,late_arrival boolean,ingested_at timestamptz,ingestion_time_trusted boolean)`,
		`CREATE TABLE analytics_event_quarantine (tenant_id text,generation_id text,outbox_event_id bigint,event_type text,event_time_family text,occurred_at timestamptz,market_code char(2))`,
		`CREATE TABLE analytics_event_duplicates (tenant_id text,generation_id text,event_id text,event_time_family text,occurred_at timestamptz,market_code char(2),outbox_event_id bigint,canonical_outbox_event_id bigint)`,
		`CREATE TABLE outbox_events (id bigint,event_type text,payload jsonb)`,
		`CREATE TABLE processed_events (consumer_name text,event_id bigint)`,
	}
	for _, statement := range statements { if _, err = writer.Exec(ctx, statement); err != nil { t.Fatal(err) } }
	if _, err = writer.Exec(ctx, `INSERT INTO analytics_projection_generations VALUES ('tenant-a','generation-1','analytics-a','active')`); err != nil { t.Fatal(err) }
	if _, err = writer.Exec(ctx, `INSERT INTO analytics_active_generations VALUES ('tenant-a','generation-1')`); err != nil { t.Fatal(err) }
	t.Cleanup(func() {
		_ = reader.Close(context.Background())
		_, _ = writer.Exec(context.Background(), "DROP SCHEMA "+quotedSchema+" CASCADE")
		_ = writer.Close(context.Background())
	})
	return reader, writer, ctx
}

func TestQueryProviderSupplySnapshotUsesRepeatableReadDuringConcurrentDelivery(t *testing.T) {
	reader, writer, ctx := openProviderSupplyConcurrencyDB(t)
	occurredAt := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	writerTx, err := writer.Begin(ctx)
	if err != nil { t.Fatal(err) }
	defer writerTx.Rollback(ctx)
	for i, eventType := range []string{"provider.verified", "provider.activated"} {
		outboxID := int64(100 + i)
		eventID := fmt.Sprintf("concurrent-event-%d", i)
		payload, marshalErr := json.Marshal(map[string]any{
			"id": eventID, "version": 1, "type": eventType, "tenant_id": "tenant-a",
			"occurred_at": occurredAt.Add(time.Duration(i) * time.Second),
			"metadata": map[string]string{"market_code": "OM", "traffic_class": "production"},
		})
		if marshalErr != nil { t.Fatal(marshalErr) }
		if _, err = writerTx.Exec(ctx, `INSERT INTO outbox_events(id,event_type,payload) VALUES($1,$2,$3::jsonb)`, outboxID, eventType, payload); err != nil { t.Fatal(err) }
		if _, err = writerTx.Exec(ctx, `INSERT INTO analytics_event_facts (tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted) VALUES ('tenant-a','generation-1',$1,$2,$3,$4::timestamptz,'OM','production',jsonb_build_object('provider_id','private-provider'), 'provider_supply',true,false,$4::timestamptz + interval '1 minute',true)`, eventID, outboxID, eventType, occurredAt.Add(time.Duration(i)*time.Second)); err != nil { t.Fatal(err) }
		if _, err = writerTx.Exec(ctx, `INSERT INTO processed_events(consumer_name,event_id) VALUES('analytics-a',$1)`, outboxID); err != nil { t.Fatal(err) }
	}
	blockingDB := &blockingProviderSupplyDB{conn: reader, started: make(chan struct{}), release: make(chan struct{})}
	type queryResult struct { snapshot ProviderSupplySnapshot; err error }
	resultCh := make(chan queryResult, 1)
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	go func() { snapshot, queryErr := QueryProviderSupplySnapshot(ctx, blockingDB, "tenant-a", "OM", day, "Europe/Berlin"); resultCh <- queryResult{snapshot: snapshot, err: queryErr} }()
	select { case <-blockingDB.started: case <-time.After(5*time.Second): close(blockingDB.release); t.Fatal("snapshot query did not establish its read transaction") }
	if err = writerTx.Commit(ctx); err != nil { close(blockingDB.release); t.Fatal(err) }
	close(blockingDB.release)
	first := <-resultCh
	if first.err != nil { t.Fatal(first.err) }
	if first.snapshot.SourceEventCount != 0 || first.snapshot.VerifiedActiveCount != 0 { t.Fatalf("repeatable-read snapshot observed a partially committed consumer delivery: %+v", first.snapshot) }
	second, err := QueryProviderSupplySnapshot(ctx, reader, "tenant-a", "OM", day, "Europe/Berlin")
	if err != nil { t.Fatal(err) }
	if second.SourceEventCount != 2 || second.VerifiedActiveCount != 1 || second.Status != "finalized" { t.Fatalf("committed delivery was not visible atomically to the next snapshot: %+v", second) }
}

func insertRegionalProviderSupplyFact(t *testing.T,ctx context.Context,conn *pgx.Conn,id string,outboxID int64,eventType string,occurredAt time.Time,data map[string]any) {
	t.Helper()
	raw,err:=json.Marshal(data)
	if err!=nil{t.Fatal(err)}
	_,err=conn.Exec(ctx,`
		INSERT INTO analytics_event_facts
			(tenant_id,generation_id,event_id,outbox_event_id,event_type,occurred_at,market_code,traffic_class,
			 data,event_time_family,included_in_metrics,late_arrival,ingested_at,ingestion_time_trusted)
		VALUES('tenant-a','generation-1',$1,$2,$3,$4::timestamptz,'OM','production',
		       $5::jsonb,'provider_supply',true,false,$4::timestamptz + interval '1 minute',true)
	`,id,outboxID,eventType,occurredAt,raw)
	if err!=nil{t.Fatal(err)}
}

func insertRegionalProviderOutboxEvent(t *testing.T,ctx context.Context,conn *pgx.Conn,id int64,eventID,eventType string,occurredAt time.Time,data map[string]any,aggregate map[string]string,processed bool) {
	t.Helper()
	payload,err:=json.Marshal(map[string]any{
		"id":eventID,"version":1,"type":eventType,"tenant_id":"tenant-a","occurred_at":occurredAt.UTC(),
		"aggregate":aggregate,"data":data,
		"metadata":map[string]string{"market_code":"OM","traffic_class":"production"},
	})
	if err!=nil{t.Fatal(err)}
	if _,err=conn.Exec(ctx,`INSERT INTO outbox_events(id,event_type,payload) VALUES($1,$2,$3::jsonb)`,id,eventType,payload);err!=nil{t.Fatal(err)}
	if processed {
		if _,err=conn.Exec(ctx,`INSERT INTO processed_events(consumer_name,event_id) VALUES('analytics-a',$1)`,id);err!=nil{t.Fatal(err)}
	}
}

func TestQueryRegionalProviderSupplySnapshotVerifiesCoverageAndGenerationCompleteness(t *testing.T) {
	conn,ctx:=openProviderSupplyQueryTestDB(t)
	location,err:=time.LoadLocation("Europe/Berlin")
	if err!=nil{t.Fatal(err)}
	day:=time.Now().In(location).AddDate(0,0,-5)
	_,periodEnd,err:=MarketLocalDayBounds(day,"Europe/Berlin")
	if err!=nil{t.Fatal(err)}
	snapshotAt:=periodEnd.Add(-time.Nanosecond)
	// PostgreSQL timestamptz stores microsecond precision; mirror the producer's database timestamp.
	baselineAt:=snapshotAt.Add(-2*time.Hour).Truncate(time.Microsecond)
	sourceUpdatedAt:=baselineAt.Add(-time.Hour)
	catalogRevision:=strings.Repeat("a",64)
	baselineData:=providerSupplyEventData{
		ProviderID:"private-provider-id",ServiceAreaID:"private-service-area-id",
		RegionCode:"region-1",CityCode:"city-1",AreaCode:"area-1",Active:true,Version:1,
		CatalogVersion:"geo-v1",CatalogRevision:catalogRevision,
		BaselineAt:&baselineAt,SourceUpdatedAt:&sourceUpdatedAt,
	}
	baselineEvent:=RegionalProviderSupplyEvent{
		ID:"regional-baseline-row",TenantID:"tenant-a",MarketCode:"OM",TrafficClass:"production",
		Type:"provider.service_area_baseline",OccurredAt:baselineAt,Data:baselineData,
	}
	sourceRevision,sourceHighWatermark,err:=providerSupplyBaselineSourceRevision(
		"tenant-a","OM","production","geo-v1",catalogRevision,[]RegionalProviderSupplyEvent{baselineEvent},
	)
	if err!=nil{t.Fatal(err)}
	baselineID:=providerSupplyBaselineID("tenant-a","OM",sourceRevision)
	baselineData.BaselineID=baselineID
	baselineData.SourceRevision=sourceRevision
	baselineDataMap:=map[string]any{
		"provider_id":baselineData.ProviderID,"service_area_id":baselineData.ServiceAreaID,
		"baseline_id":baselineID,"source_revision":sourceRevision,"catalog_version":"geo-v1",
		"catalog_revision":catalogRevision,"baseline_at":baselineAt.UTC(),"source_updated_at":sourceUpdatedAt.UTC(),
		"region_code":"region-1","city_code":"city-1","area_code":"area-1","active":true,"version":1,
	}
	markerData:=map[string]any{
		"baseline_id":baselineID,"source_revision":sourceRevision,"catalog_version":"geo-v1",
		"catalog_revision":catalogRevision,"baseline_at":baselineAt.UTC(),
		"source_high_watermark":sourceHighWatermark.UTC(),"expected_area_count":1,
	}
	verifiedAt:=baselineAt.Add(-2*time.Hour)
	activatedAt:=baselineAt.Add(-time.Hour)
	lifecycleData:=map[string]any{"provider_id":"private-provider-id"}
	insertRegionalProviderSupplyFact(t,ctx,conn,"regional-verified",1,"provider.verified",verifiedAt,lifecycleData)
	insertRegionalProviderSupplyFact(t,ctx,conn,"regional-activated",2,"provider.activated",activatedAt,lifecycleData)
	insertRegionalProviderSupplyFact(t,ctx,conn,"regional-baseline-row",3,providerServiceAreaBaselineEventType,baselineAt,baselineDataMap)
	insertRegionalProviderSupplyFact(t,ctx,conn,"regional-coverage-marker",4,providerServiceAreaCoverageAttestedEventType,baselineAt,markerData)
	insertRegionalProviderOutboxEvent(t,ctx,conn,1,"regional-verified","provider.verified",verifiedAt,lifecycleData,map[string]string{"type":"provider","id":"private-provider-id"},true)
	insertRegionalProviderOutboxEvent(t,ctx,conn,2,"regional-activated","provider.activated",activatedAt,lifecycleData,map[string]string{"type":"provider","id":"private-provider-id"},true)
	insertRegionalProviderOutboxEvent(t,ctx,conn,3,"regional-baseline-row",providerServiceAreaBaselineEventType,baselineAt,baselineDataMap,map[string]string{"type":"provider_service_area_baseline","id":"private-service-area-id"},true)
	insertRegionalProviderOutboxEvent(t,ctx,conn,4,"regional-coverage-marker",providerServiceAreaCoverageAttestedEventType,baselineAt,markerData,map[string]string{"type":"provider_service_area_coverage","id":baselineID},true)

	snapshot,err:=QueryRegionalProviderSupplySnapshot(ctx,conn,"tenant-a","OM","production","region-1","","",day,"Europe/Berlin")
	if err!=nil{t.Fatal(err)}
	if snapshot.Status!="finalized"||snapshot.SourceCoverageStatus!="attested"||
		snapshot.VerifiedActiveCount!=1||snapshot.ExpectedAreaCount!=1||snapshot.ObservedBaselineAreaCount!=1||
		snapshot.BaselineID!=baselineID||snapshot.SourceRevision!=sourceRevision {
		t.Fatalf("complete baseline generation was not attested: %#v",snapshot)
	}
	encoded,err:=json.Marshal(snapshot)
	if err!=nil{t.Fatal(err)}
	if strings.Contains(string(encoded),"private-provider-id")||strings.Contains(string(encoded),"private-service-area-id") {
		t.Fatal("regional supply snapshot leaked provider or service-area identity")
	}

	// Removing the marker must not turn a mature event-time watermark into coverage.
	if _,err=conn.Exec(ctx,`DELETE FROM analytics_event_facts WHERE event_id='regional-coverage-marker'`);err!=nil{t.Fatal(err)}
	if _,err=conn.Exec(ctx,`DELETE FROM outbox_events WHERE id=4`);err!=nil{t.Fatal(err)}
	if _,err=conn.Exec(ctx,`DELETE FROM processed_events WHERE event_id=4`);err!=nil{t.Fatal(err)}
	snapshot,err=QueryRegionalProviderSupplySnapshot(ctx,conn,"tenant-a","OM","production","region-1","","",day,"Europe/Berlin")
	if err!=nil||snapshot.Status!="incomplete"||snapshot.SourceCoverageStatus!="unattested"||snapshot.SourceCoverageGapCount==0 {
		t.Fatalf("missing coverage marker must remain unattested: %#v err=%v",snapshot,err)
	}

	// Restore a marker with a wrong expected count; the baseline row-set check must reject it.
	markerData["expected_area_count"]=2
	insertRegionalProviderSupplyFact(t,ctx,conn,"regional-coverage-marker-bad",4,providerServiceAreaCoverageAttestedEventType,baselineAt,markerData)
	insertRegionalProviderOutboxEvent(t,ctx,conn,4,"regional-coverage-marker-bad",providerServiceAreaCoverageAttestedEventType,baselineAt,markerData,map[string]string{"type":"provider_service_area_coverage","id":baselineID},true)
	snapshot,err=QueryRegionalProviderSupplySnapshot(ctx,conn,"tenant-a","OM","production","region-1","","",day,"Europe/Berlin")
	if err!=nil||snapshot.Status!="incomplete"||snapshot.SourceCoverageStatus!="unattested"||snapshot.SourceCoverageGapCount==0 {
		t.Fatalf("mismatched baseline row count must remain unattested: %#v err=%v",snapshot,err)
	}

	// A stale event-time watermark prevents the same otherwise-valid marker from
	// being presented as an attested, final source.
	today:=time.Now().In(location)
	snapshot,err=QueryRegionalProviderSupplySnapshot(ctx,conn,"tenant-a","OM","production","region-1","","",today,"Europe/Berlin")
	if err!=nil||snapshot.Status!="immature"||snapshot.SourceCoverageStatus!="unattested" {
		t.Fatalf("stale watermark must withhold coverage attestation: %#v err=%v",snapshot,err)
	}
}
