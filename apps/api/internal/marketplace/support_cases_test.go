package marketplace

import (
 "context"
 "encoding/json"
 "errors"
 "os"
 "path/filepath"
 "testing"
 "time"

 "github.com/jackc/pgx/v5/pgxpool"
)

func ensureSupportCaseMarketFixture(t *testing.T,ctx context.Context,pool *pgxpool.Pool) {
	t.Helper()
	if _,err:=pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled) VALUES('QA','en','OMR','Asia/Muscat','test-v1',true) ON CONFLICT(code) DO NOTHING`);err!=nil{t.Fatal(err)}
	if _,err:=pool.Exec(ctx,`INSERT INTO market_locales(market_code,locale,is_default) VALUES('QA','en',true) ON CONFLICT DO NOTHING`);err!=nil{t.Fatal(err)}
}

func TestSupportCaseLifecycleAndTenantPrivacyPostgres(t *testing.T){
 dsn:=os.Getenv("TEST_DATABASE_URL");if dsn==""{t.Skip("TEST_DATABASE_URL is not configured")}
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 pool,err:=pgxpool.New(ctx,dsn);if err!=nil{t.Fatal(err)};defer pool.Close()
 for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","004_catalog.sql","007_market_config.sql","008_catalog_localization.sql","021_support_cases.sql","046_support_escalation_workflow.sql"}{
  raw,e:=os.ReadFile(filepath.Join("..","..","migrations",name));if e!=nil{t.Fatal(e)}
  if _,e=execMigrationScript(ctx, pool, raw);e!=nil{t.Fatalf("apply %s: %v",name,e)}
 }
 ensureSupportCaseMarketFixture(t,ctx,pool)
 store:=&Store{DB:pool}
 requester:=newTestIdentity(t,ctx,pool);agent:=newTestIdentity(t,ctx,pool);outsider:=newTestIdentity(t,ctx,pool)
 tenant:="support-tenant-"+newTestID(t)
 if _,err=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id) VALUES($1,$2)`,tenant,agent);err!=nil{t.Fatal(err)}
 if _,err=pool.Exec(ctx,`INSERT INTO support_agents(tenant_id,identity_id,active) VALUES($1,$2,false)`,tenant,outsider);err!=nil{t.Fatal(err)}
 customer:=Actor{SubjectID:requester,TenantID:tenant,Role:RoleCustomer}
 support:=Actor{SubjectID:agent,TenantID:tenant,Role:RoleSupport}
 created,err:=store.CreateSupportCase(ctx,customer,"billing","high","Refund status","Please review the refund timeline.",time.Now().Add(4*time.Hour),"QA","en")
 if err!=nil{t.Fatal(err)}
 if created.Status!="open"||created.SLADueAt.IsZero(){t.Fatalf("unexpected case: %+v",created)}
 inactiveSupport:=Actor{SubjectID:outsider,TenantID:tenant,Role:RoleSupport}
 if _,err=store.GetSupportCase(ctx,inactiveSupport,created.ID);!errors.Is(err,ErrSupportCaseNotFound){t.Fatalf("inactive support agent read: %v",err)}
 if _,err=store.AssignSupportCase(ctx,inactiveSupport,created.ID,agent,"unauthorized assignment");!errors.Is(err,ErrForbidden){t.Fatalf("inactive support agent assignment: %v",err)}
 if _,err=store.TransitionSupportCase(ctx,inactiveSupport,created.ID,"in_progress","unauthorized transition");!errors.Is(err,ErrForbidden){t.Fatalf("inactive support agent transition: %v",err)}
 if _,err=store.GetSupportCase(ctx,Actor{SubjectID:outsider,TenantID:tenant,Role:RoleCustomer},created.ID);!errors.Is(err,ErrSupportCaseNotFound){t.Fatalf("unrelated identity read: %v",err)}
 assigned,err:=store.AssignSupportCase(ctx,support,created.ID,agent,"Taking ownership")
 if err!=nil{t.Fatal(err)}
 if assigned.AssignedSupportIdentityID==nil||*assigned.AssignedSupportIdentityID!=agent{t.Fatalf("assignment missing: %+v",assigned)}
 moved,err:=store.TransitionSupportCase(ctx,support,created.ID,"in_progress","Review started")
 if err!=nil||moved.Status!="in_progress"{t.Fatalf("transition: %+v %v",moved,err)}
 moved,err=store.TransitionSupportCase(ctx,support,created.ID,"resolved","Resolution sent")
 if err!=nil||moved.Status!="resolved"{t.Fatalf("resolve: %+v %v",moved,err)}
 moved,err=store.TransitionSupportCase(ctx,support,created.ID,"closed","Customer confirmed")
 if err!=nil||moved.Status!="closed"||moved.ClosedAt==nil{t.Fatalf("close: %+v %v",moved,err)}
 if _,err=store.TransitionSupportCase(ctx,support,created.ID,"open","reopen");!errors.Is(err,ErrSupportCaseState){t.Fatalf("invalid transition: %v",err)}
 var events int
 if err=pool.QueryRow(ctx,`SELECT count(*) FROM support_case_events WHERE case_id=$1`,created.ID).Scan(&events);err!=nil{t.Fatal(err)}
 if events!=5{t.Fatalf("expected create, assign, and three transitions; got %d",events)}
}


func TestSupportCaseAuditIsolationAndConcurrentTransitionsPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, name := range []string{"001_walking_skeleton.sql", "002_identity.sql", "004_catalog.sql", "007_market_config.sql", "008_catalog_localization.sql", "021_support_cases.sql", "046_support_escalation_workflow.sql"} {
		raw, readErr := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, readErr = execMigrationScript(ctx, pool, raw); readErr != nil {
			t.Fatalf("apply %s: %v", name, readErr)
		}
	}

	ensureSupportCaseMarketFixture(t,ctx,pool)
	store := &Store{DB: pool}
	requester := newTestIdentity(t, ctx, pool)
	agent := newTestIdentity(t, ctx, pool)
	otherTenantAgent := newTestIdentity(t, ctx, pool)
	secondAgent := newTestIdentity(t, ctx, pool)
	tenant := "support-audit-tenant-" + newTestID(t)
	otherTenant := "support-other-tenant-" + newTestID(t)
	for _, membership := range []struct{ tenant, identity string }{
		{tenant, agent},
		{tenant, secondAgent},
		{otherTenant, otherTenantAgent},
	} {
		if _, err = pool.Exec(ctx, `INSERT INTO support_agents(tenant_id,identity_id) VALUES($1,$2)`, membership.tenant, membership.identity); err != nil {
			t.Fatal(err)
		}
	}

	customer := Actor{SubjectID: requester, TenantID: tenant, Role: RoleCustomer}
	support := Actor{SubjectID: agent, TenantID: tenant, Role: RoleSupport}
	foreignSupport := Actor{SubjectID: otherTenantAgent, TenantID: otherTenant, Role: RoleSupport}
	created, err := store.CreateSupportCase(ctx, customer, "billing", "high", "Audit verification", "Verify immutable audit evidence.", time.Now().Add(4*time.Hour),"QA","en")
	if err != nil {
		t.Fatal(err)
	}

	if _, err = store.GetSupportCase(ctx, Actor{SubjectID: requester, TenantID: otherTenant, Role: RoleCustomer}, created.ID); !errors.Is(err, ErrSupportCaseNotFound) {
		t.Fatalf("cross-tenant requester read: %v", err)
	}
	if _, err = store.GetSupportCase(ctx, foreignSupport, created.ID); !errors.Is(err, ErrSupportCaseNotFound) {
		t.Fatalf("cross-tenant support read: %v", err)
	}
	if _, err = store.AssignSupportCase(ctx, foreignSupport, created.ID, otherTenantAgent, "cross tenant"); !errors.Is(err, ErrSupportCaseNotFound) {
		t.Fatalf("cross-tenant assignment: %v", err)
	}
	if _, err = store.TransitionSupportCase(ctx, foreignSupport, created.ID, "in_progress", "cross tenant"); !errors.Is(err, ErrSupportCaseNotFound) {
		t.Fatalf("cross-tenant transition: %v", err)
	}

	if _, err = store.AssignSupportCase(ctx, support, created.ID, agent, "Taking ownership"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.TransitionSupportCase(ctx, support, created.ID, "in_progress", "Review started"); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(ctx, `SELECT actor_identity_id, action, reason, before_state, after_state FROM support_case_events WHERE case_id=$1 ORDER BY id`, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	type auditRow struct {
		actor, action, reason string
		before, after         []byte
	}
	var audit []auditRow
	for rows.Next() {
		var event auditRow
		if err = rows.Scan(&event.actor, &event.action, &event.reason, &event.before, &event.after); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		audit = append(audit, event)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(audit) != 3 {
		t.Fatalf("expected create, assign and transition audit rows; got %d", len(audit))
	}
	if audit[0].actor != requester || audit[0].action != "created" || audit[0].reason != "case opened" {
		t.Fatalf("unexpected creation audit provenance: %+v", audit[0])
	}
	var createdAfter map[string]any
	if err = json.Unmarshal(audit[0].after, &createdAfter); err != nil {
		t.Fatal(err)
	}
	if createdAfter["status"] != "open" || createdAfter["priority"] != "high" || createdAfter["category"] != "billing" || string(audit[0].before) != "{}" {
		t.Fatalf("unexpected creation snapshots: before=%s after=%s", audit[0].before, audit[0].after)
	}
	var assignmentBefore, assignmentAfter map[string]any
	if err = json.Unmarshal(audit[1].before, &assignmentBefore); err != nil { t.Fatal(err) }
	if err = json.Unmarshal(audit[1].after, &assignmentAfter); err != nil { t.Fatal(err) }
	if audit[1].actor != agent || audit[1].action != "assigned" || audit[1].reason != "Taking ownership" || assignmentBefore["assigned_support_identity_id"] != nil || assignmentAfter["assigned_support_identity_id"] != agent {
		t.Fatalf("unexpected assignment audit: %+v before=%v after=%v", audit[1], assignmentBefore, assignmentAfter)
	}
	var transitionBefore, transitionAfter map[string]any
	if err = json.Unmarshal(audit[2].before, &transitionBefore); err != nil { t.Fatal(err) }
	if err = json.Unmarshal(audit[2].after, &transitionAfter); err != nil { t.Fatal(err) }
	if audit[2].actor != agent || audit[2].action != "status_changed" || audit[2].reason != "Review started" || transitionBefore["status"] != "open" || transitionAfter["status"] != "in_progress" {
		t.Fatalf("unexpected transition audit: %+v before=%v after=%v", audit[2], transitionBefore, transitionAfter)
	}
	for _, statement := range []string{
		`UPDATE support_case_events SET reason='tampered' WHERE case_id=$1`,
		`DELETE FROM support_case_events WHERE case_id=$1`,
	} {
		if _, err = pool.Exec(ctx, statement, created.ID); err == nil {
			t.Fatalf("append-only trigger allowed mutation: %s", statement)
		}
	}
	var preserved int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM support_case_events WHERE case_id=$1`, created.ID).Scan(&preserved); err != nil {
		t.Fatal(err)
	}
	if preserved != 3 {
		t.Fatalf("audit rows changed after rejected mutation: %d", preserved)
	}

	concurrentCase, err := store.CreateSupportCase(ctx, customer, "billing", "normal", "Concurrent transition", "Only one transition may win.", time.Now().Add(4*time.Hour),"QA","en")
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			_, transitionErr := store.TransitionSupportCase(ctx, support, concurrentCase.ID, "in_progress", "Concurrent review")
			errs <- transitionErr
		}()
	}
	close(start)
	var successes, invalidStates int
	for i := 0; i < 2; i++ {
		transitionErr := <-errs
		switch {
		case transitionErr == nil:
			successes++
		case errors.Is(transitionErr, ErrSupportCaseState):
			invalidStates++
		default:
			t.Fatalf("unexpected concurrent transition result: %v", transitionErr)
		}
	}
	if successes != 1 || invalidStates != 1 {
		t.Fatalf("expected one successful transition and one stale-state rejection; successes=%d invalid=%d", successes, invalidStates)
	}


	assignCase, err := store.CreateSupportCase(ctx, customer, "billing", "normal", "Concurrent assignment", "Assignments must serialize with audit provenance.", time.Now().Add(4*time.Hour),"QA","en")
	if err != nil {
		t.Fatal(err)
	}
	assignStart := make(chan struct{})
	assignErrs := make(chan error, 2)
	for _, target := range []string{agent, secondAgent} {
		target := target
		go func() {
			<-assignStart
			_, assignErr := store.AssignSupportCase(ctx, support, assignCase.ID, target, "Concurrent assignment")
			assignErrs <- assignErr
		}()
	}
	close(assignStart)
	for i := 0; i < 2; i++ {
		if assignErr := <-assignErrs; assignErr != nil {
			t.Fatalf("concurrent assignment failed: %v", assignErr)
		}
	}
	assignmentRows, err := pool.Query(ctx, `SELECT before_state, after_state FROM support_case_events WHERE case_id=$1 AND action='assigned' ORDER BY id`, assignCase.ID)
	if err != nil {
		t.Fatal(err)
	}
	var assignmentSnapshots []struct{ before, after []byte }
	for assignmentRows.Next() {
		var snapshot struct{ before, after []byte }
		if err = assignmentRows.Scan(&snapshot.before, &snapshot.after); err != nil {
			assignmentRows.Close()
			t.Fatal(err)
		}
		assignmentSnapshots = append(assignmentSnapshots, snapshot)
	}
	assignmentRows.Close()
	if err = assignmentRows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(assignmentSnapshots) != 2 {
		t.Fatalf("expected two serialized assignment audit rows; got %d", len(assignmentSnapshots))
	}
	var firstBefore, firstAfter, secondBefore, secondAfter map[string]any
	for _, pair := range []struct{ raw []byte; target *map[string]any }{
		{assignmentSnapshots[0].before, &firstBefore},
		{assignmentSnapshots[0].after, &firstAfter},
		{assignmentSnapshots[1].before, &secondBefore},
		{assignmentSnapshots[1].after, &secondAfter},
	} {
		if err = json.Unmarshal(pair.raw, pair.target); err != nil {
			t.Fatal(err)
		}
	}
	if firstBefore["assigned_support_identity_id"] != nil || firstAfter["assigned_support_identity_id"] == nil ||
		secondBefore["assigned_support_identity_id"] != firstAfter["assigned_support_identity_id"] ||
		secondAfter["assigned_support_identity_id"] == secondBefore["assigned_support_identity_id"] {
		t.Fatalf("concurrent assignment audit snapshots are not a serialized chain: first=%v -> %v, second=%v -> %v", firstBefore, firstAfter, secondBefore, secondAfter)
	}
	var finalAssignee string
	if err = pool.QueryRow(ctx, `SELECT assigned_support_identity_id FROM support_cases WHERE id=$1`, assignCase.ID).Scan(&finalAssignee); err != nil {
		t.Fatal(err)
	}
	if secondAfter["assigned_support_identity_id"] != finalAssignee {
		t.Fatalf("final assignment does not match last audit event: audit=%v case=%s", secondAfter, finalAssignee)
	}

	if _, err = pool.Exec(ctx, `UPDATE support_agents SET active=false WHERE tenant_id=$1 AND identity_id=$2`, tenant, agent); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GetSupportCase(ctx, support, created.ID); !errors.Is(err, ErrSupportCaseNotFound) {
		t.Fatalf("revoked support membership remained readable: %v", err)
	}
	if _, err = store.AssignSupportCase(ctx, support, created.ID, agent, "after revocation"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked support membership remained assignable: %v", err)
	}
	if _, err = store.TransitionSupportCase(ctx, support, created.ID, "resolved", "after revocation"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked support membership remained actionable: %v", err)
	}
}
