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
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

func financeRuleTestPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	t.Cleanup(cancel)
	admin,err:=pgxpool.New(ctx,dsn);if err!=nil{t.Fatal(err)}
	schemaID,err:=newID();if err!=nil{t.Fatal(err)}
	schema:="finance_rule_test_"+schemaID
	if _,err=admin.Exec(ctx,"CREATE SCHEMA "+schema);err!=nil{admin.Close();t.Fatal(err)}
	t.Cleanup(func(){_,_=admin.Exec(context.Background(),"DROP SCHEMA "+schema+" CASCADE");admin.Close()})
	config,err:=pgxpool.ParseConfig(dsn);if err!=nil{t.Fatal(err)}
	config.ConnConfig.RuntimeParams["search_path"]=schema
	pool,err:=pgxpool.NewWithConfig(ctx,config);if err!=nil{t.Fatal(err)}
	t.Cleanup(pool.Close)
	for _,name:=range []string{
		"001_walking_skeleton.sql","002_identity.sql","003_sessions.sql","007_market_config.sql","009_ledger_accounts.sql","011_payment_adapter_contract.sql","012_settlement_reconciliation.sql","015_order_schedule.sql","022_identity_memberships.sql","023_order_tenant_scope.sql","025_auth_devices.sql",
		"031_operator_action_grants.sql","032_operator_permission_event_integrity.sql",
		"033_incident_report_intake.sql","034_incident_reviewer_workflow.sql","035_private_incident_evidence.sql","036_ledger_truncate_guard.sql",
		"037_incident_evidence_lifecycle.sql","038_incident_evidence_deletion.sql","039_incident_evidence_orphan_inventory.sql",
		"040_finance_rule_lifecycle.sql","041_operator_audit_read_grant.sql","042_order_payment_attribution.sql","043_finance_ledger_account_mappings.sql",
		"044_finance_rule_applications.sql","057_finance_non_cash_entitlement_expiry_policy.sql",
	"096_order_lifecycle_state_machine.sql",} {
		raw,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil{t.Fatal(readErr)}
		if _,applyErr:=execMigrationScript(ctx,pool,raw);applyErr!=nil{t.Fatalf("apply %s: %v",name,applyErr)}
	}
	return pool,ctx
}

func financeRuleTestActor(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenant string, actions ...Action) Actor {
	t.Helper()
	id,err:=newID();if err!=nil{t.Fatal(err)}
	actor:=Actor{SubjectID:id,TenantID:tenant,Role:RoleOperator}
	if err=ensureTestOperatorGrants(ctx,pool,actor,actions...);err!=nil{t.Fatal(err)}
	return actor
}

func TestFinanceRuleLifecyclePostgresIsTenantScopedImmutableAndAudited(t *testing.T) {
	pool,ctx:=financeRuleTestPool(t)
	tenant:="finance-tenant-"+fmt.Sprint(time.Now().UnixNano())
	author:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesAuthor,ActionFinanceRulesApprove)
	reviewer:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesApprove,ActionFinanceRulesPublish)
	publisher:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesPublish)
	retirer:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesRetire)
	if _,err:=pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en-OM','OMR','Asia/Muscat','test-policy-v1',true)`);err!=nil{t.Fatal(err)}

	store:=&Store{DB:pool}
	now:=time.Now().UTC().Truncate(time.Microsecond)
	clock:=now
	service:=financerules.Service{Repository:store,Grants:store,Markets:store,Now:func()time.Time{return clock}}
	ruleID,err:=newID();if err!=nil{t.Fatal(err)}
	rule:=financerules.Rule{ID:ruleID,Version:1,MarketID:"OM",Currency:"OMR",
		Kind:financerules.Commission,ValueClass:financerules.Cash,Status:financerules.StatusDraft,
		Basis:financerules.FixedMinor,Rate:125,Rounding:financerules.HalfUp,
		EffectiveFrom:now.Add(time.Hour),Provenance:"adopter-policy:FIN-008/v1"}
	created,err:=service.CreateDraft(ctx,financerules.Actor{TenantID:tenant,IdentityID:author.SubjectID},rule,"approved policy reference")
	if err!=nil{t.Fatalf("create draft: %v",err)}
	if created.Rule.Status!=financerules.StatusDraft || created.CreatedBy!=author.SubjectID{t.Fatalf("unexpected draft: %+v",created)}

	if _,err=service.Approve(ctx,financerules.Actor{TenantID:tenant,IdentityID:author.SubjectID},ruleID,1,"approval-1","self approval");!errors.Is(err,financerules.ErrLifecycleConflict){t.Fatalf("author self-approval must fail: %v",err)}
	approved,err:=service.Approve(ctx,financerules.Actor{TenantID:tenant,IdentityID:reviewer.SubjectID},ruleID,1,"approval-1","reviewed against policy")
	if err!=nil{t.Fatalf("approve rule: %v",err)}
	if approved.ApprovedBy!=reviewer.SubjectID || approved.Rule.ApprovalID!="approval-1"{t.Fatalf("approval provenance missing: %+v",approved)}

	if _,err=service.Schedule(ctx,financerules.Actor{TenantID:tenant,IdentityID:reviewer.SubjectID},ruleID,1,now.Add(2*time.Hour),"same person cannot publish");!errors.Is(err,financerules.ErrLifecycleDenied){t.Fatalf("approver must not publish: %v",err)}
	scheduled,err:=service.Schedule(ctx,financerules.Actor{TenantID:tenant,IdentityID:publisher.SubjectID},ruleID,1,now.Add(2*time.Hour),"scheduled after review")
	if err!=nil{t.Fatalf("schedule rule: %v",err)}
	if scheduled.Rule.Status!=financerules.StatusScheduled{t.Fatalf("expected scheduled status: %+v",scheduled)}

	clock=now.Add(3*time.Hour)
	activated,err:=service.ActivateDue(ctx,10)
	if err!=nil || activated!=1{t.Fatalf("activate due rule: activated=%d err=%v",activated,err)}
	active,err:=store.Get(ctx,tenant,ruleID,1)
	if err!=nil || active.Rule.Status!=financerules.StatusActive || active.PublishedBy!="system:finance-rule-scheduler"{t.Fatalf("scheduled activation must be explicit and audited: %+v err=%v",active,err)}

	clock=now.Add(4*time.Hour)
	retired,err:=service.Retire(ctx,financerules.Actor{TenantID:tenant,IdentityID:retirer.SubjectID},ruleID,1,"policy superseded")
	if err!=nil || retired.Rule.Status!=financerules.StatusRetired{t.Fatalf("retire rule: %+v err=%v",retired,err)}

	versions,err:=store.ListVersions(ctx,tenant,ruleID)
	if err!=nil || len(versions)!=1{t.Fatalf("list versions: count=%d err=%v",len(versions),err)}
	if _,err=store.Get(ctx,"different-tenant",ruleID,1);!errors.Is(err,financerules.ErrRuleNotFound){t.Fatalf("cross-tenant read must not find rule: %v",err)}
	var eventCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM finance_rule_lifecycle_events WHERE tenant_id=$1 AND rule_id=$2 AND version=1`,tenant,ruleID).Scan(&eventCount);err!=nil{t.Fatal(err)}
	if eventCount!=5{t.Fatalf("expected create/approve/schedule/activate/retire events, got %d",eventCount)}
	if _,err=pool.Exec(ctx,`UPDATE finance_rule_versions SET rate=rate+1 WHERE tenant_id=$1 AND rule_id=$2 AND version=1`,tenant,ruleID);err==nil{t.Fatal("immutable calculation field update unexpectedly succeeded")}
	if _,err=pool.Exec(ctx,`UPDATE finance_rule_lifecycle_events SET reason='tampered' WHERE tenant_id=$1 AND rule_id=$2 AND version=1`,tenant,ruleID);err==nil{t.Fatal("append-only lifecycle event mutation unexpectedly succeeded")}
}

func TestFinanceRuleLifecyclePostgresSerializesConcurrentApproval(t *testing.T) {
	pool,ctx:=financeRuleTestPool(t)
	tenant:="finance-race-"+fmt.Sprint(time.Now().UnixNano())
	author:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesAuthor)
	reviewerA:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesApprove)
	reviewerB:=financeRuleTestActor(t,ctx,pool,tenant,ActionFinanceRulesApprove)
	if _,err:=pool.Exec(ctx,`INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES('OM','en-OM','OMR','Asia/Muscat','test-policy-v1',true)`);err!=nil{t.Fatal(err)}
	store:=&Store{DB:pool}
	now:=time.Now().UTC().Truncate(time.Microsecond)
	service:=financerules.Service{Repository:store,Grants:store,Markets:store,Now:func()time.Time{return now}}
	ruleID,err:=newID();if err!=nil{t.Fatal(err)}
	rule:=financerules.Rule{ID:ruleID,Version:1,MarketID:"OM",Currency:"OMR",Kind:financerules.Reward,
		ValueClass:financerules.NonCashEntitlement,EntitlementExpiryPolicy:financerules.EntitlementExpiryNone,
		Status:financerules.StatusDraft,Basis:financerules.FixedMinor,
		Rate:0,Rounding:financerules.HalfUp,EffectiveFrom:now.Add(time.Hour),Provenance:"adopter-policy:FIN-008/race"}
	if _,err=service.CreateDraft(ctx,financerules.Actor{TenantID:tenant,IdentityID:author.SubjectID},rule,"draft for concurrency test");err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`UPDATE finance_rule_versions
		SET entitlement_expiry_policy='after_duration',entitlement_expiry_duration_seconds=3600
		WHERE tenant_id=$1 AND rule_id=$2 AND version=1`,tenant,ruleID);err==nil{
		t.Fatal("immutable entitlement expiry policy update unexpectedly succeeded")
	}

	start:=make(chan struct{})
	errs:=make(chan error,2)
	for _,reviewer:=range []Actor{reviewerA,reviewerB}{
		reviewer:=reviewer
		go func(){<-start;_,approveErr:=service.Approve(ctx,financerules.Actor{TenantID:tenant,IdentityID:reviewer.SubjectID},ruleID,1,"approval-race","concurrent approval");errs<-approveErr}()
	}
	close(start)
	first,second:=<-errs,<-errs
	successes:=0;conflicts:=0
	for _,err:=range []error{first,second}{
		if err==nil{successes++}else if errors.Is(err,financerules.ErrLifecycleConflict){conflicts++}else{t.Fatalf("unexpected approval error: %v",err)}
	}
	if successes!=1 || conflicts!=1{t.Fatalf("expected one successful approval and one conflict; success=%d conflict=%d",successes,conflicts)}
}
