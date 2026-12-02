package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/financerules"
)

func newFinanceApplicationPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	pool, cleanup := newOrderPaymentAttributionPool(t)
	t.Cleanup(cleanup)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	for _, name := range []string{
		"031_operator_action_grants.sql",
		"032_operator_permission_event_integrity.sql",
		"033_incident_report_intake.sql",
		"034_incident_reviewer_workflow.sql",
		"035_private_incident_evidence.sql",
		"036_ledger_truncate_guard.sql",
		"037_incident_evidence_lifecycle.sql",
		"038_incident_evidence_deletion.sql",
		"039_incident_evidence_orphan_inventory.sql",
		"040_finance_rule_lifecycle.sql",
		"041_operator_audit_read_grant.sql",
		"043_finance_ledger_account_mappings.sql",
		"044_finance_rule_applications.sql",
		"057_finance_non_cash_entitlement_expiry_policy.sql",
	} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
		if err != nil { t.Fatal(err) }
		if _, err = execMigrationScript(ctx, pool, raw); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
	}
	return pool, ctx
}

func seedFinanceApplicationOperator(t *testing.T, ctx context.Context, pool *pgxpool.Pool, tenant string, actions ...Action) Actor {
	t.Helper()
	identityID := newTestIdentity(t, ctx, pool)
	actor := Actor{SubjectID: identityID, TenantID: tenant, Role: RoleOperator}
	if _, err := pool.Exec(ctx, `INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'operator')`, "membership-"+newTestID(t), identityID, tenant); err != nil { t.Fatal(err) }
	for _, action := range actions {
		grantID := "grant-" + newTestID(t)
		if _, err := pool.Exec(ctx, `INSERT INTO operator_action_grants(
			id,identity_id,tenant_id,action,granted_by_kind,grant_reason
		) VALUES($1,$2,$3,$4,'system_bootstrap','Explicit finance application integration-test grant')`,
			grantID, identityID, tenant, string(action)); err != nil { t.Fatal(err) }
		if _, err := pool.Exec(ctx, `INSERT INTO operator_permission_events(
			grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state
		) VALUES($1,$2,$3,$4,'granted','system_bootstrap',
			'Explicit finance application integration-test grant','{"active":true}'::jsonb)`,
			grantID, tenant, identityID, string(action)); err != nil { t.Fatal(err) }
	}
	return actor
}

func createActiveFinanceApplicationRule(t *testing.T, ctx context.Context, store *Store, tenant, market string, valueClass financerules.ValueClass, now time.Time) string {
	policy:=financerules.EntitlementExpiryPolicy("")
	if valueClass==financerules.NonCashEntitlement{policy=financerules.EntitlementExpiryNone}
	return createActiveFinanceApplicationRuleWithExpiry(t,ctx,store,tenant,market,valueClass,policy,nil,now)
}

func createActiveFinanceApplicationRuleWithExpiry(
	t *testing.T,ctx context.Context,store *Store,tenant,market string,valueClass financerules.ValueClass,
	policy financerules.EntitlementExpiryPolicy,durationSeconds *int64,now time.Time,
) string {
	t.Helper()
	author:=seedFinanceApplicationOperator(t,ctx,store.DB,tenant,ActionFinanceRulesAuthor)
	reviewer:=seedFinanceApplicationOperator(t,ctx,store.DB,tenant,ActionFinanceRulesApprove)
	publisher:=seedFinanceApplicationOperator(t,ctx,store.DB,tenant,ActionFinanceRulesPublish)
	clock:=now
	service:=financerules.Service{Repository:store,Grants:store,Markets:store,Now:func()time.Time{return clock}}
	ruleID,err:=newID()
	if err!=nil{t.Fatal(err)}
	rule:=financerules.Rule{
		ID:ruleID,Version:1,MarketID:market,Currency:"OMR",
		Kind:financerules.Commission,ValueClass:valueClass,Status:financerules.StatusDraft,
		EntitlementExpiryPolicy:policy,EntitlementExpiryDurationSeconds:durationSeconds,
		Basis:financerules.FixedMinor,Rate:125,Rounding:financerules.HalfUp,
		EffectiveFrom:now.Add(time.Hour),Provenance:"adopter-policy:FIN-008/application-test-v1",
	}
	if _,err=service.CreateDraft(ctx,financerules.Actor{TenantID:tenant,IdentityID:author.SubjectID},rule,"test policy reference");err!=nil{
		t.Fatalf("create rule draft: %v",err)
	}
	if _,err=service.Approve(ctx,financerules.Actor{TenantID:tenant,IdentityID:reviewer.SubjectID},ruleID,1,"approval-"+ruleID,"reviewed test policy");err!=nil{
		t.Fatalf("approve rule: %v",err)
	}
	if _,err=service.Schedule(ctx,financerules.Actor{TenantID:tenant,IdentityID:publisher.SubjectID},ruleID,1,now.Add(2*time.Hour),"scheduled test rule");err!=nil{
		t.Fatalf("schedule rule: %v",err)
	}
	clock=now.Add(3*time.Hour)
	activated,err:=service.ActivateDue(ctx,10)
	if err!=nil||activated!=1{t.Fatalf("activate rule: count=%d err=%v",activated,err)}
	record,err:=store.Get(ctx,tenant,ruleID,1)
	if err!=nil||record.Rule.Status!=financerules.StatusActive{t.Fatalf("rule not active: %+v err=%v",record,err)}
	return ruleID
}

func createFinanceApplicationSource(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *Store, tenant, suffix string) string {
	t.Helper()
	seedOrderPaymentAttributionMarket(t, ctx, pool, "OM", "OMR", true)
	customer := seedOrderPaymentAttributionCustomer(t, ctx, pool, tenant)
	orderID := seedOrderPaymentAttributionOrder(t, ctx, pool, tenant, customer.SubjectID, "requested", "OM", "OMR", 5000)
	op, _ := createSucceededOrderCapture(t, ctx, pool, store, customer, orderID, "capture-"+suffix, suffix, 5000, "OMR")
	if _, err := store.AttributeSuccessfulOrderCapture(ctx, op.ID); err != nil { t.Fatalf("attribute successful order capture: %v", err) }
	return orderID
}

func TestFinanceRuleApplicationPostgresCashEffectIsAtomicIdempotentAndReversible(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	tenant := "finance-app-tenant-" + newTestID(t)
	store := &Store{DB: pool}
	now := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	orderID := createFinanceApplicationSource(t, ctx, pool, store, tenant, "cash")
	if _, err := store.Resolve(ctx, "another-tenant", orderID); !errors.Is(err, financerules.ErrApplicationUnavailable) {
		t.Fatalf("cross-tenant source must fail closed: %v", err)
	}
	ruleID := createActiveFinanceApplicationRule(t, ctx, store, tenant, "OM", financerules.Cash, now)
	manager := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceAccountsManage)
	applier := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceRulesApply, ActionFinanceRulesReverse)
	suffix := newTestID(t)
	debit, err := store.CreateLedgerAccount(ctx, "fa_debit_"+suffix[:8], "OMR", "debit")
	if err != nil { t.Fatal(err) }
	credit, err := store.CreateLedgerAccount(ctx, "fa_credit_"+suffix[:8], "OMR", "credit")
	if err != nil { t.Fatal(err) }
	if _, err = store.CreateFinanceLedgerAccountMapping(ctx, manager, FinanceLedgerAccountMappingInput{
		MarketID: "OM", Currency: "OMR", Kind: "commission", ValueClass: "cash",
		DebitAccountCode: debit.Code, CreditAccountCode: credit.Code,
	}, "explicit integration-test mapping"); err != nil { t.Fatalf("create account mapping: %v", err) }

	clock := now.Add(3*time.Hour + time.Minute)
	service := financerules.ApplicationService{
		Rules: store, Applications: store, Sources: store, Grants: store, Markets: store,
		Now: func() time.Time { return clock },
	}
	command := financerules.ApplicationCommand{
		Actor: financerules.Actor{TenantID: tenant, IdentityID: applier.SubjectID},
		RuleID: ruleID, RuleVersion: 1, SourceID: orderID,
		IdempotencyKey: "apply-cash-"+suffix, Reason: "approved finance rule application",
	}
	type applyResult struct { record financerules.ApplicationRecord; replayed bool; err error }
	results := make(chan applyResult, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); record, replayed, applyErr := service.Apply(ctx, command); results <- applyResult{record, replayed, applyErr} }()
	}
	wg.Wait()
	close(results)
	var application financerules.ApplicationRecord
	replays := 0
	for result := range results {
		if result.err != nil { t.Fatalf("concurrent apply: %v", result.err) }
		if result.replayed { replays++ }
		if application.ID == "" { application = result.record } else if application.ID != result.record.ID { t.Fatalf("same key created multiple applications: %s vs %s", application.ID, result.record.ID) }
	}
	if replays != 1 || application.JournalID == "" || application.EffectKind != financerules.EffectCash {
		t.Fatalf("expected one atomic cash application and one replay: %+v replays=%d", application, replays)
	}
	var appEvents, journalEntries int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_rule_application_events WHERE application_id=$1", application.ID).Scan(&appEvents); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM ledger_entries WHERE journal_id=$1", application.JournalID).Scan(&journalEntries); err != nil { t.Fatal(err) }
	if appEvents != 1 || journalEntries != 2 { t.Fatalf("application audit/journal not atomic: events=%d entries=%d", appEvents, journalEntries) }

	changed := command
	changed.Reason = "changed payload"
	if _, _, err = service.Apply(ctx, changed); !errors.Is(err, financerules.ErrApplicationConflict) {
		t.Fatalf("same idempotency key with changed payload must conflict: %v", err)
	}
	duplicate := command
	duplicate.IdempotencyKey = "different-key-same-rule"
	if _, _, err = service.Apply(ctx, duplicate); !errors.Is(err, financerules.ErrApplicationConflict) {
		t.Fatalf("same order/rule version must not be applied twice: %v", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE markets SET enabled=false WHERE code='OM'"); err != nil { t.Fatal(err) }
	replayedAfterDisable, replayed, err := service.Apply(ctx, command)
	if err != nil || !replayed || replayedAfterDisable.ID != application.ID {
		t.Fatalf("committed idempotent replay must survive market disablement: %+v replayed=%v err=%v", replayedAfterDisable, replayed, err)
	}

	reversalService := financerules.ApplicationReversalService{
		Applications: store, Repository: store, Grants: store, Now: func() time.Time { return clock.Add(time.Minute) },
	}
	reversalCommand := financerules.ApplicationReversalCommand{
		Actor: financerules.Actor{TenantID: tenant, IdentityID: applier.SubjectID},
		ApplicationID: application.ID, IdempotencyKey: "reverse-cash-"+suffix, Reason: "approved cash application reversal",
	}
	reversal, replayed, err := reversalService.Reverse(ctx, reversalCommand)
	if err != nil || replayed || reversal.ReversalJournalID == "" { t.Fatalf("cash reversal: %+v replayed=%v err=%v", reversal, replayed, err) }
	replay, replayed, err := reversalService.Reverse(ctx, reversalCommand)
	if err != nil || !replayed || replay.ID != reversal.ID { t.Fatalf("cash reversal replay: %+v replayed=%v err=%v", replay, replayed, err) }
	otherKey := reversalCommand
	otherKey.IdempotencyKey = "second-reversal-"+suffix
	if _, _, err = reversalService.Reverse(ctx, otherKey); !errors.Is(err, financerules.ErrApplicationNotReversible) {
		t.Fatalf("application must not be reversed twice: %v", err)
	}
	var reversalEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_rule_application_reversal_events WHERE reversal_id=$1", reversal.ID).Scan(&reversalEvents); err != nil { t.Fatal(err) }
	if reversalEvents != 1 { t.Fatalf("expected one immutable reversal event, got %d", reversalEvents) }
}

func TestFinanceRuleApplicationPostgresNonCashEntitlementLifecycleIsOneWay(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	tenant := "finance-entitlement-tenant-" + newTestID(t)
	store := &Store{DB: pool}
	now := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	orderID := createFinanceApplicationSource(t, ctx, pool, store, tenant, "entitlement")
	ruleID := createActiveFinanceApplicationRule(t, ctx, store, tenant, "OM", financerules.NonCashEntitlement, now)
	operator := seedFinanceApplicationOperator(t, ctx, pool, tenant,
		ActionFinanceRulesApply, ActionFinanceRulesReverse,
		ActionFinanceEntitlementsRedeem, ActionFinanceEntitlementsExpire, ActionFinanceEntitlementsRevoke)
	clock := now.Add(3*time.Hour + time.Minute)
	applyService := financerules.ApplicationService{
		Rules: store, Applications: store, Sources: store, Grants: store, Markets: store,
		Now: func() time.Time { return clock },
	}
	command := financerules.ApplicationCommand{
		Actor: financerules.Actor{TenantID: tenant, IdentityID: operator.SubjectID},
		RuleID: ruleID, RuleVersion: 1, SourceID: orderID,
		IdempotencyKey: "issue-entitlement-"+newTestID(t), Reason: "approved non-cash entitlement",
	}
	application, replayed, err := applyService.Apply(ctx, command)
	if err != nil || replayed || application.EntitlementID == "" || application.JournalID != "" ||
		application.EffectKind != financerules.EffectEntitlement {
		t.Fatalf("issue entitlement: %+v replayed=%v err=%v", application, replayed, err)
	}
	var expiresAt *time.Time
	if err = pool.QueryRow(ctx, "SELECT expires_at FROM finance_entitlements WHERE id=$1", application.EntitlementID).Scan(&expiresAt); err != nil { t.Fatal(err) }
	if expiresAt != nil { t.Fatalf("expiry must not be inferred: %v", expiresAt) }

	entitlementService := financerules.EntitlementService{Repository: store, Grants: store, Now: func() time.Time { return clock.Add(time.Minute) }}
	if _, err = entitlementService.Expire(ctx, financerules.Actor{TenantID: tenant, IdentityID: operator.SubjectID},
		application.EntitlementID, "attempt expiry without adopter expiry"); !errors.Is(err, financerules.ErrLifecycleConflict) {
		t.Fatalf("expiry without explicit expiry must fail: %v", err)
	}
	reversalService := financerules.ApplicationReversalService{
		Applications: store, Repository: store, Grants: store, Now: func() time.Time { return clock.Add(2*time.Minute) },
	}
	reversal, _, err := reversalService.Reverse(ctx, financerules.ApplicationReversalCommand{
		Actor: financerules.Actor{TenantID: tenant, IdentityID: operator.SubjectID},
		ApplicationID: application.ID, IdempotencyKey: "reverse-entitlement-"+newTestID(t),
		Reason: "approved entitlement revocation",
	})
	if err != nil || reversal.RevokedEntitlementID != application.EntitlementID {
		t.Fatalf("entitlement reversal must revoke issued value: %+v err=%v", reversal, err)
	}
	record, err := entitlementService.Repository.GetEntitlement(ctx, tenant, application.EntitlementID)
	if err != nil || record.State != financerules.EntitlementStateRevoked { t.Fatalf("entitlement not revoked: %+v err=%v", record, err) }

	// A separate rule version produces a separate entitlement; redemption is
	// terminal and must prevent a later application reversal.
	ruleID2 := createActiveFinanceApplicationRule(t, ctx, store, tenant, "OM", financerules.NonCashEntitlement, now)
	command.RuleID = ruleID2
	command.IdempotencyKey = "issue-redeem-"+newTestID(t)
	application2, _, err := applyService.Apply(ctx, command)
	if err != nil { t.Fatalf("second entitlement: %v", err) }
	redeemed, err := entitlementService.Redeem(ctx, financerules.Actor{TenantID: tenant, IdentityID: operator.SubjectID},
		application2.EntitlementID, "customer redeemed entitlement")
	if err != nil || redeemed.State != financerules.EntitlementStateRedeemed { t.Fatalf("redeem entitlement: %+v err=%v", redeemed, err) }
	if _, _, err = reversalService.Reverse(ctx, financerules.ApplicationReversalCommand{
		Actor: financerules.Actor{TenantID: tenant, IdentityID: operator.SubjectID},
		ApplicationID: application2.ID, IdempotencyKey: "reverse-redeemed-"+newTestID(t),
		Reason: "must not reverse redeemed value",
	}); !errors.Is(err, financerules.ErrApplicationNotReversible) {
		t.Fatalf("redeemed entitlement must not be reversible: %v", err)
	}
	var issuedEvents, revokedEvents, redeemedEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_entitlement_events WHERE entitlement_id=$1 AND event_type='issued'", application.EntitlementID).Scan(&issuedEvents); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_entitlement_events WHERE entitlement_id=$1 AND event_type='revoked'", application.EntitlementID).Scan(&revokedEvents); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_entitlement_events WHERE entitlement_id=$1 AND event_type='redeemed'", application2.EntitlementID).Scan(&redeemedEvents); err != nil { t.Fatal(err) }
	if issuedEvents != 1 || revokedEvents != 1 || redeemedEvents != 1 {
		t.Fatalf("unexpected entitlement audit events: issued=%d revoked=%d redeemed=%d", issuedEvents, revokedEvents, redeemedEvents)
	}
}

func TestFinanceRuleApplicationPostgresMissingMappingFailsWithoutPartialEffect(t *testing.T) {
	pool, ctx := newFinanceApplicationPool(t)
	tenant := "finance-no-mapping-tenant-" + newTestID(t)
	store := &Store{DB: pool}
	now := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	orderID := createFinanceApplicationSource(t, ctx, pool, store, tenant, "no-mapping")
	ruleID := createActiveFinanceApplicationRule(t, ctx, store, tenant, "OM", financerules.Cash, now)
	operator := seedFinanceApplicationOperator(t, ctx, pool, tenant, ActionFinanceRulesApply)
	service := financerules.ApplicationService{Rules: store, Applications: store, Sources: store, Grants: store, Markets: store}
	_, _, err := service.Apply(ctx, financerules.ApplicationCommand{
		Actor: financerules.Actor{TenantID: tenant, IdentityID: operator.SubjectID},
		RuleID: ruleID, RuleVersion: 1, SourceID: orderID,
		IdempotencyKey: "no-mapping-"+newTestID(t), Reason: "must fail closed without account mapping",
	})
	if !errors.Is(err, financerules.ErrApplicationUnavailable) { t.Fatalf("missing mapping must fail closed: %v", err) }
	var applications, applicationEvents int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_rule_applications WHERE tenant_id=$1", tenant).Scan(&applications); err != nil { t.Fatal(err) }
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM finance_rule_application_events WHERE tenant_id=$1", tenant).Scan(&applicationEvents); err != nil { t.Fatal(err) }
	if applications != 0 || applicationEvents != 0 { t.Fatalf("partial application escaped transaction: apps=%d events=%d", applications, applicationEvents) }
}


func TestFinanceRuleApplicationPostgresNonCashExpiryUsesDatabaseIssuanceTime(t *testing.T) {
	pool,ctx:=newFinanceApplicationPool(t)
	store:=&Store{DB:pool}
	tenant:="expiry-tenant-"+newTestID(t)
	seedOrderPaymentAttributionMarket(t,ctx,pool,"OM","OMR",true)
	now:=time.Now().UTC().Add(-2*time.Hour).Truncate(time.Microsecond)
	orderID:=createFinanceApplicationSource(t,ctx,pool,store,tenant,"expiry-duration")
	durationSeconds:=int64(90)
	ruleID:=createActiveFinanceApplicationRuleWithExpiry(t,ctx,store,tenant,"OM",financerules.NonCashEntitlement,
		financerules.EntitlementExpiryAfterDuration,&durationSeconds,now)
	operator:=seedFinanceApplicationOperator(t,ctx,pool,tenant,ActionFinanceRulesApply)
	service:=financerules.ApplicationService{Rules:store,Applications:store,Sources:store,Grants:store,Markets:store}
	record,replayed,err:=service.Apply(ctx,financerules.ApplicationCommand{
		Actor:financerules.Actor{TenantID:tenant,IdentityID:operator.SubjectID},
		RuleID:ruleID,RuleVersion:1,SourceID:orderID,
		IdempotencyKey:"expiry-duration-"+newTestID(t),Reason:"issue entitlement with explicit expiry",
	})
	if err!=nil{t.Fatal(err)}
	if replayed||record.EntitlementID==""{t.Fatalf("expected a new entitlement application, replayed=%v: %+v",replayed,record)}
	var issuedAt,expiresAt time.Time
	if err=pool.QueryRow(ctx,`SELECT issued_at,expires_at FROM finance_entitlements WHERE id=$1 AND tenant_id=$2`,
		record.EntitlementID,tenant).Scan(&issuedAt,&expiresAt);err!=nil{t.Fatal(err)}
	if !issuedAt.Equal(record.AppliedAt){t.Fatalf("entitlement issued_at %s differs from application timestamp %s",issuedAt,record.AppliedAt)}
	if !expiresAt.Equal(issuedAt.Add(time.Duration(durationSeconds)*time.Second)){
		t.Fatalf("expiry %s, want issuance %s + %d seconds",expiresAt,issuedAt,durationSeconds)
	}
	var snapshot []byte
	if err=pool.QueryRow(ctx,`SELECT rule_snapshot FROM finance_rule_applications WHERE id=$1 AND tenant_id=$2`,
		record.ID,tenant).Scan(&snapshot);err!=nil{t.Fatal(err)}
	var ruleSnapshot map[string]any
	if err=json.Unmarshal(snapshot,&ruleSnapshot);err!=nil{t.Fatal(err)}
	if ruleSnapshot["entitlement_expiry_policy"]!=string(financerules.EntitlementExpiryAfterDuration){
		t.Fatalf("expiry policy missing from immutable rule snapshot: %s",snapshot)
	}
	if ruleSnapshot["entitlement_expiry_duration_seconds"]!=float64(durationSeconds){
		t.Fatalf("expiry duration missing from immutable rule snapshot: %s",snapshot)
	}
	expiryActor:=seedFinanceApplicationOperator(t,ctx,pool,tenant,ActionFinanceEntitlementsExpire)
	earlyService:=financerules.EntitlementService{Repository:store,Grants:store,Now:func()time.Time{return expiresAt.Add(-time.Nanosecond)}}
	if _,err=earlyService.Expire(ctx,financerules.Actor{TenantID:tenant,IdentityID:expiryActor.SubjectID},record.EntitlementID,"early expiry must fail");
		!errors.Is(err,financerules.ErrLifecycleConflict){t.Fatalf("entitlement expired before boundary: %v",err)}
	boundaryService:=financerules.EntitlementService{Repository:store,Grants:store,Now:func()time.Time{return expiresAt}}
	expired,err:=boundaryService.Expire(ctx,financerules.Actor{TenantID:tenant,IdentityID:expiryActor.SubjectID},record.EntitlementID,"expire at configured boundary")
	if err!=nil{t.Fatal(err)}
	if expired.State!=financerules.EntitlementStateExpired{t.Fatalf("entitlement state at expiry boundary: %s",expired.State)}
}
