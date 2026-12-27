package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNormalizeDispatchCapacityInput(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.FixedZone("test", 2*60*60))
	valid := DispatchCapacityScopeInput{
		MarketCode: " om ", CategoryID: "category-1", RegionCode: " region ",
		CityCode: " city ", AreaCode: " area ", EffectiveFrom: now,
		EffectiveUntil: now.Add(time.Hour), Reason: " planned maintenance ",
	}
	got, err := normalizeDispatchCapacityInput(valid)
	if err != nil { t.Fatalf("valid input rejected: %v", err) }
	if got.MarketCode != "OM" || got.RegionCode != "region" || got.Reason != "planned maintenance" {
		t.Fatalf("input was not normalized: %#v", got)
	}
	if got.EffectiveFrom.Location() != time.UTC { t.Fatalf("effective_from must normalize to UTC: %v", got.EffectiveFrom.Location()) }
	invalid := []DispatchCapacityScopeInput{
		{MarketCode:"OM",CategoryID:"category-1",RegionCode:"r",CityCode:"c",AreaCode:"a",EffectiveFrom:now,EffectiveUntil:now,Reason:"reason"},
		{MarketCode:"OM",CategoryID:"category-1",RegionCode:"r",CityCode:"c",AreaCode:"a",EffectiveFrom:now,EffectiveUntil:now.Add(time.Hour),Reason:" "},
		{MarketCode:"bad market",CategoryID:"category-1",RegionCode:"r",CityCode:"c",AreaCode:"a",EffectiveFrom:now,EffectiveUntil:now.Add(time.Hour),Reason:"reason"},
	}
	for i, input := range invalid {
		if _, err := normalizeDispatchCapacityInput(input); !errors.Is(err, ErrDispatchCapacityInput) {
			t.Errorf("invalid input %d should fail closed, got %v", i, err)
		}
	}
}

func TestDispatchCapacityScopeAuditAndTenantIsolationPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil { t.Fatal(err) }
	defer admin.Close()
	schema := "dispatch_capacity_test_" + fmt.Sprint(time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil { t.Fatal(err) }
	defer func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil { t.Fatal(err) }
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil { t.Fatal(err) }
	defer pool.Close()

	for _, name := range []string{"001_walking_skeleton.sql","002_identity.sql","004_catalog.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil { t.Fatal(readErr) }
		if _, err = execMigrationScript(ctx, pool, raw); err != nil { t.Fatalf("apply %s: %v", name, err) }
	}

	tenantA := "capacity-tenant-a"
	tenantB := "capacity-tenant-b"
	operatorA := Actor{SubjectID:"capacity-operator-a-"+newTestID(t),TenantID:tenantA,Role:RoleOperator}
	operatorB := Actor{SubjectID:"capacity-operator-b-"+newTestID(t),TenantID:tenantB,Role:RoleOperator}
	for _, actor := range []Actor{operatorA,operatorB} {
		if err = ensureTestOperatorGrants(ctx,pool,actor,ActionOrderAssign); err != nil { t.Fatal(err) }
	}
	store := &Store{DB:pool}
	if _, err = store.ListDispatchCapacityScopes(ctx, operatorA, "OM"); !errors.Is(err, ErrDispatchCapacityUnavailable) {
		t.Fatalf("capacity listing must report unavailable before migration, got %v", err)
	}
	unavailableInput := DispatchCapacityScopeInput{
		MarketCode:"OM",CategoryID:"category-1",RegionCode:"region-1",CityCode:"city-1",AreaCode:"area-1",
		Open:false,EffectiveFrom:time.Now().UTC(),EffectiveUntil:time.Now().UTC().Add(time.Hour),Reason:"pre-migration test",
	}
	if _, err = store.SetDispatchCapacityScope(ctx, operatorA, unavailableInput); !errors.Is(err, ErrDispatchCapacityUnavailable) {
		t.Fatalf("capacity mutation must report unavailable before migration, got %v", err)
	}
	txBeforeMigration, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	allowedBeforeMigration, gateErr := dispatchCapacityAllowsTx(ctx, txBeforeMigration, tenantA, "OM", "category-1", "region-1", "city-1", "area-1", time.Now().UTC(), time.Now().UTC().Add(time.Hour))
	_ = txBeforeMigration.Rollback(ctx)
	if gateErr != nil || !allowedBeforeMigration {
		t.Fatalf("pre-migration dispatch must preserve legacy behavior: allowed=%v err=%v", allowedBeforeMigration, gateErr)
	}
	capacityMigration, err := os.ReadFile(filepath.Join("..","..","migrations","080_dispatch_capacity_controls.sql"))
	if err != nil { t.Fatal(err) }
	if _, err = execMigrationScript(ctx, pool, capacityMigration); err != nil { t.Fatalf("apply capacity migration: %v", err) }

	for _, actor := range []Actor{operatorA,operatorB} {
		grantID := "capacity-grant-" + actor.TenantID
		if _, err = pool.Exec(ctx, `
			INSERT INTO operator_action_grants
				(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
			VALUES($1,$2,$3,$4,'system_bootstrap','Capacity integration test')
		`,grantID,actor.SubjectID,actor.TenantID,string(ActionDispatchCapacityManage)); err != nil { t.Fatal(err) }
		if _, err = pool.Exec(ctx, `
			INSERT INTO operator_permission_events
				(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
			VALUES($1,$2,$3,$4,'granted','system_bootstrap','Capacity integration test','{"active":true}'::jsonb)
		`,grantID,actor.TenantID,actor.SubjectID,string(ActionDispatchCapacityManage)); err != nil { t.Fatal(err) }
	}
	if _, err = pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en','OMR','Asia/Muscat','capacity-test-v1',true)
	`); err != nil { t.Fatal(err) }
	categoryID := "capacity-category"
	if _, err = pool.Exec(ctx, `
		INSERT INTO service_categories(id,slug,display_name,enabled)
		VALUES($1,'capacity-category','Capacity category',true)
	`,categoryID); err != nil { t.Fatal(err) }

	writeProviderServiceAreaCatalog(t,"OM")
	start := time.Now().UTC().Add(time.Hour).Truncate(time.Minute)
	end := start.Add(2*time.Hour)
	input := DispatchCapacityScopeInput{
		MarketCode:"OM",CategoryID:categoryID,RegionCode:"region-1",CityCode:"city-1",AreaCode:"area-1",
		Open:false,EffectiveFrom:start,EffectiveUntil:end,Reason:"temporary capacity closure",ExpectedVersion:0,
	}
	invalidArea := input
	invalidArea.AreaCode = "missing-area"
	if _, err = store.SetDispatchCapacityScope(ctx,operatorA,invalidArea); !errors.Is(err,ErrGeographyNodeUnavailable) {
		t.Fatalf("unknown geography area must be rejected, got %v",err)
	}
	scope, err := store.SetDispatchCapacityScope(ctx,operatorA,input)
	if err != nil { t.Fatalf("close scope: %v",err) }
	if scope.Status != "closed" || scope.Version != 1 { t.Fatalf("unexpected first scope: %#v",scope) }
	gateTx, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	gateStart, gateEnd := start.Add(30*time.Minute), start.Add(time.Hour)
	candidates, gateErr := findDispatchCandidatesTx(ctx,gateTx,tenantA,categoryID,"OM","region-1","city-1","area-1",gateStart,gateEnd,true)
	if gateErr != nil || len(candidates) != 0 {
		_ = gateTx.Rollback(ctx)
		t.Fatalf("closed capacity must block candidate selection before ranking: %#v %v",candidates,gateErr)
	}
	eligible, gateErr := dispatchProviderEligibleTx(ctx,gateTx,tenantA,"missing-provider",categoryID,"OM","region-1","city-1","area-1",gateStart,gateEnd)
	_ = gateTx.Rollback(ctx)
	if gateErr != nil || eligible {
		t.Fatalf("closed capacity must be rechecked before offer creation: eligible=%v err=%v",eligible,gateErr)
	}
	listedA, err := store.ListDispatchCapacityScopes(ctx, operatorA, "OM")
	if err != nil || len(listedA) != 1 || listedA[0].ID != scope.ID {
		t.Fatalf("operator must list only its tenant's capacity scopes: %#v %v", listedA, err)
	}
	listedB, err := store.ListDispatchCapacityScopes(ctx, operatorB, "OM")
	if err != nil || len(listedB) != 0 {
		t.Fatalf("foreign tenant scope must not be visible: %#v %v", listedB, err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	allowed, err := dispatchCapacityAllowsTx(ctx,tx,tenantA,"OM",categoryID,"region-1","city-1","area-1",start.Add(30*time.Minute),start.Add(time.Hour))
	_ = tx.Rollback(ctx)
	if err != nil || allowed { t.Fatalf("overlapping closed capacity must block dispatch: allowed=%v err=%v",allowed,err) }

	tx, err = pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	allowed, err = dispatchCapacityAllowsTx(ctx,tx,tenantA,"OM",categoryID,"region-1","city-1","area-1",end,end.Add(time.Hour))
	_ = tx.Rollback(ctx)
	if err != nil || !allowed { t.Fatalf("non-overlapping interval must remain available: allowed=%v err=%v",allowed,err) }

	tx, err = pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	allowed, err = dispatchCapacityAllowsTx(ctx,tx,tenantB,"OM",categoryID,"region-1","city-1","area-1",start.Add(30*time.Minute),start.Add(time.Hour))
	_ = tx.Rollback(ctx)
	if err != nil || !allowed { t.Fatalf("tenant A closure must not affect tenant B: allowed=%v err=%v",allowed,err) }

	input.Open = true
	input.Reason = "capacity restored"
	input.ExpectedVersion = 1
	updated, err := store.SetDispatchCapacityScope(ctx,operatorA,input)
	if err != nil { t.Fatalf("reopen scope: %v",err) }
	if updated.Status != "open" || updated.Version != 2 { t.Fatalf("unexpected reopened scope: %#v",updated) }
	if _, err = store.SetDispatchCapacityScope(ctx,operatorA,input); !errors.Is(err,ErrDispatchCapacityVersionConflict) {
		t.Fatalf("stale expected version must conflict, got %v",err)
	}
	// Restore a closed scope before asserting that concurrent readers observe
	// the same fail-closed policy while sharing the transaction-scoped lock.
	input.Open = false
	input.Reason = "capacity closed for concurrent reader verification"
	input.ExpectedVersion = 2
	closedAgain, err := store.SetDispatchCapacityScope(ctx,operatorA,input)
	if err != nil || closedAgain.Status != "closed" || closedAgain.Version != 3 {
		t.Fatalf("close scope before concurrent reader checks: %#v %v",closedAgain,err)
	}
	// Concurrent dispatch readers share the scope lock; a close still waits for them.
	readerOne, err := pool.Begin(ctx)
	if err != nil { t.Fatal(err) }
	if _, err = dispatchCapacityAllowsTx(ctx,readerOne,tenantA,"OM",categoryID,"region-1","city-1","area-1",start.Add(30*time.Minute),start.Add(time.Hour)); err != nil {
		_ = readerOne.Rollback(context.Background())
		t.Fatal(err)
	}
	readerTwoCtx, cancelReaderTwo := context.WithTimeout(ctx,2*time.Second)
	defer cancelReaderTwo()
	readerTwo, err := pool.Begin(readerTwoCtx)
	if err != nil { _ = readerOne.Rollback(context.Background()); t.Fatal(err) }
	readerDone := make(chan error,1)
	go func() {
		allowedTwo, readErr := dispatchCapacityAllowsTx(readerTwoCtx,readerTwo,tenantA,"OM",categoryID,"region-1","city-1","area-1",start.Add(30*time.Minute),start.Add(time.Hour))
		if readErr == nil && allowedTwo { readErr = errors.New("closed capacity unexpectedly allowed a concurrent reader") }
		if readErr == nil { readErr = readerTwo.Commit(readerTwoCtx) } else { _ = readerTwo.Rollback(context.Background()) }
		readerDone <- readErr
	}()
	select {
	case readErr := <-readerDone:
		if readErr != nil { _ = readerOne.Rollback(context.Background()); t.Fatal(readErr) }
	case <-time.After(time.Second):
		_ = readerOne.Rollback(context.Background())
		readErr := <-readerDone
		t.Fatalf("shared capacity readers serialized unexpectedly: %v",readErr)
	}
	_ = readerOne.Rollback(context.Background())

	var concurrentWG sync.WaitGroup
	concurrentResults := make(chan error,2)
	for _, reason := range []string{"concurrent close A","concurrent close B"} {
		concurrentWG.Add(1)
		go func(reason string) {
			defer concurrentWG.Done()
			concurrentInput := input
			concurrentInput.Open = false
			concurrentInput.Reason = reason
			concurrentInput.ExpectedVersion = 3
			_, updateErr := store.SetDispatchCapacityScope(ctx,operatorA,concurrentInput)
			concurrentResults <- updateErr
		}(reason)
	}
	concurrentWG.Wait()
	close(concurrentResults)
	successes, conflicts := 0, 0
	for updateErr := range concurrentResults {
		switch {
		case updateErr == nil:
			successes++
		case errors.Is(updateErr,ErrDispatchCapacityVersionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent capacity update error: %v",updateErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent updates must produce one commit and one version conflict: successes=%d conflicts=%d",successes,conflicts)
	}
var auditCount int
	if err = pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_capacity_scope_audit WHERE scope_id=$1`,scope.ID).Scan(&auditCount); err != nil { t.Fatal(err) }
	if auditCount != 4 { t.Fatalf("expected one immutable audit per transition, got %d",auditCount) }
	if _, err = pool.Exec(ctx,`UPDATE dispatch_capacity_scope_audit SET reason='tampered' WHERE scope_id=$1`,scope.ID); err == nil {
		t.Fatal("capacity audit mutation must be rejected")
	}
	if _, err = pool.Exec(ctx,`DELETE FROM dispatch_capacity_scope_audit WHERE scope_id=$1`,scope.ID); err == nil {
		t.Fatal("capacity audit deletion must be rejected")
	}
	if _, err = pool.Exec(ctx,`TRUNCATE dispatch_capacity_scope_audit`); err == nil {
		t.Fatal("capacity audit truncation must be rejected")
	}

}
