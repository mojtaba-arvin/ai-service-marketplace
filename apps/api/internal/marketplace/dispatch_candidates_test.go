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
)


func revokeMembershipForDispatchTest(ctx context.Context, pool *pgxpool.Pool, tenantID, actorID, membershipID, suffix string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var identityID, role, status string
	var version int64
	var updatedAt time.Time
	if err = tx.QueryRow(ctx, `SELECT identity_id,role,status,version,updated_at
		FROM identity_memberships WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, membershipID, tenantID).
		Scan(&identityID, &role, &status, &version, &updatedAt); err != nil {
		return err
	}
	if status != "active" {
		return fmt.Errorf("membership %s is %q, want active", membershipID, status)
	}
	now := time.Now().UTC()
	if !now.After(updatedAt) {
		now = updatedAt.Add(time.Microsecond)
	}
	commandID := "dispatch-test-membership-command-" + suffix
	eventID := "dispatch-test-membership-event-" + suffix
	idempotencyKey := "dispatch-test-membership-" + suffix
	reason := "dispatch candidate membership regression fixture"

	if _, err = tx.Exec(ctx, `INSERT INTO identity_membership_commands
		(id,tenant_id,actor_identity_id,idempotency_key,request_sha256,action,target_identity_id,target_role,target_membership_id,expected_version,reason)
		VALUES($1,$2,$3,$4,repeat('a',64),'revoke',$5,$6,$7,$8,$9)`,
		commandID, tenantID, actorID, idempotencyKey, identityID, role, membershipID, version, reason); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO identity_membership_events
		(id,command_id,membership_id,identity_id,tenant_id,actor_kind,actor_identity_id,action,reason,before_state,after_state,before_version,after_version)
		VALUES($1,$2,$3,$4,$5,'operator',$6,'revoke',$7,
			jsonb_build_object('id',$3::text,'identity_id',$4::text,'tenant_id',$5::text,'role',$8::text,'status',$9::text,'version',$10::bigint),
			jsonb_build_object('id',$3::text,'identity_id',$4::text,'tenant_id',$5::text,'role',$8::text,'status','revoked','version',$10::bigint+1),
			$10,$10+1)`,
		eventID, commandID, membershipID, identityID, tenantID, actorID, reason, role, status, version); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE identity_memberships
		SET status='revoked',version=$2,updated_at=$3,revoked_at=$3,suspended_at=NULL,updated_by_identity_id=$4
		WHERE id=$1`, membershipID, version+1, now, actorID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func TestDispatchCandidatesRequireAllEligibilityAndAvailabilityGatesPostgres(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	defer pool.Close()
	for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","004_catalog.sql","005_pricing.sql","006_provider_eligibility.sql","007_market_config.sql","026_market_config_audit.sql","008_catalog_localization.sql","015_order_schedule.sql","022_identity_memberships.sql","023_order_tenant_scope.sql","026_market_config_audit.sql","027_service_form_versions.sql","028_order_service_form_answers.sql","016_cancellation_policy.sql","017_provider_availability.sql","018_dispatch_offers.sql","064_identity_address_book.sql","072_provider_market_memberships.sql","073_provider_service_area_lifecycle.sql","075_professional_availability_schedules.sql","076_provider_lifecycle_traffic_class.sql","096_order_lifecycle_state_machine.sql",} {
		migration,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx, pool, migration); err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	store:=&Store{DB:pool}
	ids:=make([]string,5)
	for i:=range ids {
		ids[i],err=newID()
		if err!=nil { t.Fatal(err) }
		phone:=fmt.Sprintf("+1990%011d",(time.Now().UnixNano()+int64(i))%100_000_000_000)
		if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,ids[i],phone); err!=nil { t.Fatal(err) }
	}
	customer:=Actor{SubjectID:ids[0],TenantID:"market-dispatch",Role:RoleCustomer}
	proA:=Actor{SubjectID:ids[1],TenantID:"market-dispatch",Role:RoleProfessional}
	proB:=Actor{SubjectID:ids[2],TenantID:"market-dispatch",Role:RoleProfessional}
	revokedPro:=Actor{SubjectID:ids[4],TenantID:"market-dispatch",Role:RoleProfessional}
	operator:=Actor{SubjectID:ids[3],TenantID:"market-dispatch",Role:RoleOperator}
	marketOperator:=Actor{SubjectID:ids[3],TenantID:platformTenantID,Role:RoleOperator}
	if err=ensureTestOperatorGrants(ctx,pool,marketOperator,ActionMarketConfigure); err!=nil { t.Fatal(err) }
	if err=ensureTestOperatorGrants(ctx,pool,operator,ActionProviderVerify,ActionOrderAssign); err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,'customer') ON CONFLICT DO NOTHING`, "dispatch-customer-membership-"+customer.SubjectID,customer.SubjectID,customer.TenantID); err!=nil { t.Fatal(err) }
	capacitySchema,readErr:=os.ReadFile(filepath.Join("..","..","migrations","080_dispatch_capacity_controls.sql"))
	if readErr!=nil { t.Fatal(readErr) }
	if _,err=execMigrationScript(ctx,pool,capacitySchema);err!=nil { t.Fatalf("apply dispatch capacity test schema: %v",err) }
	for _,name:=range []string{"085_dispatch_strategies_reassignment.sql","087_dispatch_reassignment_release_guard.sql","088_dispatch_assignment_release_guard.sql","089_order_provider_release_guard.sql","090_order_provider_release_guard_hardening.sql","091_dispatch_ranking_configs.sql"} {
		raw,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name));if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx,pool,raw);err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	if _,err=store.SaveMarket(ctx,marketOperator,MarketConfig{Code:"OM",DefaultLocale:"en",Currency:"OMR",Timezone:"Asia/Muscat",PolicyVersion:"dispatch-candidates-v1",Enabled:true,Locales:[]string{"en","ar"}}); err!=nil { t.Fatal(err) }
	writeProviderServiceAreaCatalog(t,"OM")
	category,err:=store.CreateCategory(ctx,nil,fmt.Sprintf("dispatch-%d",time.Now().UnixNano()),"Dispatch")
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES('OM',$1,true)`,category.ID);err!=nil { t.Fatal(err) }
	menu,err:=store.CreatePriceMenu(ctx,category.ID,"dispatch-service")
	if err!=nil { t.Fatal(err) }
	if _,err=store.CreatePriceVersion(ctx,menu.ID,3000,"OMR"); err!=nil { t.Fatal(err) }

	createProvider:=func(actor Actor,name string) ProviderProfile {
		provider,createErr:=store.CreateProviderProfile(ctx,actor,name)
		if createErr!=nil { t.Fatal(createErr) }
		if createErr=store.AddProviderSkill(ctx,actor,provider.ID,category.ID); createErr!=nil { t.Fatal(createErr) }
		enrollProviderMarketForTest(t,ctx,pool,store,actor,"OM")
		if createErr=store.AddProviderServiceArea(ctx,actor,provider.ID,"OM","muscat-region","muscat-city","al-khuwair"); createErr!=nil { t.Fatal(createErr) }
		if createErr=store.VerifyProviderProfile(ctx,operator,provider.ID); createErr!=nil { t.Fatal(createErr) }
		if createErr=store.VerifyProviderSkill(ctx,operator,provider.ID,category.ID); createErr!=nil { t.Fatal(createErr) }
		if createErr=store.SetProviderActive(ctx,operator,provider.ID,true); createErr!=nil { t.Fatal(createErr) }
		return provider
	}
	providerA:=createProvider(proA,"Available provider")
	providerB:=createProvider(proB,"Provider without calendar")
	revokedProvider:=createProvider(revokedPro,"Provider with revoked membership")
	unverifiedIdentity:=newTestIdentity(t,ctx,pool)
	unverifiedActor:=Actor{SubjectID:unverifiedIdentity,TenantID:"market-dispatch",Role:RoleProfessional}
	unverifiedProvider,err:=store.CreateProviderProfile(ctx,unverifiedActor,"Unverified but otherwise eligible provider")
	if err!=nil { t.Fatal(err) }
	if err=store.AddProviderSkill(ctx,unverifiedActor,unverifiedProvider.ID,category.ID);err!=nil { t.Fatal(err) }
	if err=store.VerifyProviderSkill(ctx,operator,unverifiedProvider.ID,category.ID);err!=nil { t.Fatal(err) }
	enrollProviderMarketForTest(t,ctx,pool,store,unverifiedActor,"OM")
	if err=store.AddProviderServiceArea(ctx,unverifiedActor,unverifiedProvider.ID,"OM","muscat-region","muscat-city","al-khuwair");err!=nil { t.Fatal(err) }
	if err=store.SetProviderActive(ctx,operator,unverifiedProvider.ID,true);!errors.Is(err,ErrProviderNotEligible) {
		t.Fatalf("normal activation must reject an unverified profile: %v",err)
	}
	// Simulate a legacy/inconsistent active row to prove the dispatch
	// boundary itself rejects an unverified profile, independently of the
	// normal activation API's earlier verification guard.
	if _,err=pool.Exec(ctx,`UPDATE provider_profiles SET active=true WHERE id=$1`,unverifiedProvider.ID);err!=nil { t.Fatal(err) }
	loc,err:=time.LoadLocation("Asia/Muscat")
	if err!=nil { t.Fatal(err) }
	start:=time.Now().In(loc).Add(2*time.Hour).Truncate(time.Minute)
	end:=start.Add(90*time.Minute)
	if _,err=store.SetProviderAvailability(ctx,proA,providerA.ID,"available",start.Add(-15*time.Minute),end.Add(15*time.Minute),loc.String()); err!=nil {
		t.Fatal(err)
	}
	if _,err=store.SetProviderAvailability(ctx,revokedPro,revokedProvider.ID,"available",start.Add(-15*time.Minute),end.Add(15*time.Minute),loc.String());err!=nil { t.Fatal(err) }
	if _,err=store.SetProviderAvailability(ctx,unverifiedActor,unverifiedProvider.ID,"available",start.Add(-15*time.Minute),end.Add(15*time.Minute),loc.String());err!=nil { t.Fatal(err) }
	var revokedMembershipID string
	if err=pool.QueryRow(ctx,`SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role='professional'`,revokedPro.SubjectID,revokedPro.TenantID).Scan(&revokedMembershipID);err!=nil { t.Fatalf("load provider membership: %v",err) }
	if err=revokeMembershipForDispatchTest(ctx,pool,revokedPro.TenantID,operator.SubjectID,revokedMembershipID,"provider-"+fmt.Sprint(time.Now().UnixNano()));err!=nil {
		t.Fatalf("revoke provider membership fixture: %v",err)
	}
	var revokedProfileActive bool
	if err=pool.QueryRow(ctx,`SELECT active FROM provider_profiles WHERE id=$1`,revokedProvider.ID).Scan(&revokedProfileActive);err!=nil { t.Fatal(err) }
	if !revokedProfileActive { t.Fatal("membership revocation must remain independent from provider profile state") }
	order,created,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-order-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,
		start.Add(30*time.Minute),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !created { t.Fatalf("create dispatch order: %#v %v",order,err) }

	candidates,err:=store.FindDispatchCandidatesForOrder(ctx,customer,order.ID,start,end)
	if err!=nil { t.Fatal(err) }
	if len(candidates)!=1 || candidates[0].ProviderID!=providerA.ID {
		t.Fatalf("only verified and fully eligible provider should appear: %#v",candidates)
	}
	for _,candidate:=range candidates { if candidate.ProviderID==unverifiedProvider.ID { t.Fatal("unverified profile entered dispatch candidates") } }
	if _,err=store.CreateDispatchOffers(ctx,operator,order.ID,[]string{unverifiedProvider.ID},1,time.Now().UTC().Add(5*time.Minute));!errors.Is(err,ErrProviderUnavailable) {
		t.Fatalf("unverified profile must not receive a new offer: %v",err)
	}
	if _,err=store.CreateDispatchOffers(ctx,operator,order.ID,[]string{revokedProvider.ID},1,time.Now().UTC().Add(5*time.Minute));!errors.Is(err,ErrProviderUnavailable) {
		t.Fatalf("revoked professional membership must not receive a new offer: %v",err)
	}
	if _,err=store.FindDispatchCandidatesForOrder(ctx,Actor{SubjectID:ids[2],TenantID:"market-dispatch",Role:RoleCustomer},order.ID,start,end); !errors.Is(err,ErrForbidden) {
		t.Fatalf("another customer cannot search dispatch candidates for this order: %v",err)
	}
	wrongArea,queryErr:=store.FindDispatchCandidates(ctx,customer,category.ID,"OM","Muscat","Seeb","Al-Khuwair",start,end)
	if queryErr!=nil || len(wrongArea)!=0 { t.Fatalf("wrong area must exclude providers: %#v %v",wrongArea,queryErr) }
	if _,err=store.CreateProviderBooking(ctx,operator,providerA.ID,order.ID,start,end,loc.String()); err!=nil {
		t.Fatalf("reserve eligible provider: %v",err)
	}
	afterBooking,err:=store.FindDispatchCandidatesForOrder(ctx,customer,order.ID,start,end)
	if err!=nil || len(afterBooking)!=0 { t.Fatalf("booked provider must not be offered again: %#v %v",afterBooking,err) }

	// A previously valid offer must become unusable immediately after
	// provider verification is revoked, without any assignment side effects.
	revokeStart:=end.Add(2*time.Hour)
	revokeEnd:=revokeStart.Add(90*time.Minute)
	if _,err=store.SetProviderAvailability(ctx,proB,providerB.ID,"available",revokeStart.Add(-15*time.Minute),revokeEnd.Add(15*time.Minute),loc.String());err!=nil { t.Fatal(err) }
	revokeOrder,revokeCreated,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-verification-revocation-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,revokeStart.Add(30*time.Minute),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !revokeCreated { t.Fatalf("create verification-revocation order: %#v %v",revokeOrder,err) }
	revokeRoundID,err:=newID()
	if err!=nil { t.Fatal(err) }
	revokeOfferID,err:=newID()
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id) VALUES($1,$2,1,1,1,now()+interval '5 minutes',$3)`,revokeRoundID,revokeOrder.ID,operator.SubjectID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at,status,offered_at) VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat',now()+interval '5 minutes','offered',now())`,revokeOfferID,revokeRoundID,revokeOrder.ID,providerB.ID,revokeStart,revokeEnd);err!=nil { t.Fatal(err) }
	// Simulate the persisted revocation state directly; this regression is
	// specifically about the dispatch authorization boundary, not event emission.
	if err=store.RevokeProviderVerification(ctx,operator,providerB.ID);err!=nil { t.Fatalf("revoke provider verification: %v",err) }
	revokedCandidates,err:=store.FindDispatchCandidatesForOrder(ctx,customer,revokeOrder.ID,revokeStart,revokeEnd)
	if err!=nil { t.Fatalf("find candidates after verification revocation: %v",err) }
	if len(revokedCandidates)!=0 { t.Fatalf("revoked provider must not remain dispatch-eligible: %#v",revokedCandidates) }
	if _,err=store.AcceptDispatchOffer(ctx,proB,revokeOfferID);!errors.Is(err,ErrProviderUnavailable) {
		t.Fatalf("stale offer must not let an unverified professional accept restricted work: %v",err)
	}
	var revokedOrderStatus,assignedProviderID,revokedOfferStatus string
	if err=pool.QueryRow(ctx,`SELECT status,COALESCE(assigned_provider_id,'') FROM orders WHERE id=$1`,revokeOrder.ID).Scan(&revokedOrderStatus,&assignedProviderID);err!=nil { t.Fatal(err) }
	if revokedOrderStatus!="requested" || assignedProviderID!="" { t.Fatalf("failed acceptance changed order assignment: status=%q provider=%q",revokedOrderStatus,assignedProviderID) }
	if err=pool.QueryRow(ctx,`SELECT status FROM dispatch_offers WHERE id=$1`,revokeOfferID).Scan(&revokedOfferStatus);err!=nil { t.Fatal(err) }
	if revokedOfferStatus!="offered" { t.Fatalf("failed acceptance consumed the offer: %q",revokedOfferStatus) }
	var revokedBookings,revokedAssignments,assignmentEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE order_id=$1`,revokeOrder.ID).Scan(&revokedBookings);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_assignments WHERE order_id=$1`,revokeOrder.ID).Scan(&revokedAssignments);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='order.provider_assigned' AND aggregate_id=$1`,revokeOrder.ID).Scan(&assignmentEvents);err!=nil { t.Fatal(err) }
	if revokedBookings!=0 || revokedAssignments!=0 || assignmentEvents!=0 { t.Fatalf("failed acceptance must not create booking/assignment/outbox side effects: bookings=%d assignments=%d events=%d",revokedBookings,revokedAssignments,assignmentEvents) }

	if err=store.SetCategoryEnabled(ctx,category.ID,false); err!=nil { t.Fatal(err) }
	disabled,err:=store.FindDispatchCandidatesForOrder(ctx,customer,order.ID,start,end)
	if err!=nil || len(disabled)!=0 { t.Fatalf("disabled category must exclude every candidate: %#v %v",disabled,err) }

	// An invalid candidate window must roll back the protected read transaction.
	if _,err=store.FindDispatchCandidatesForOrder(ctx,operator,order.ID,start,start); !errors.Is(err,ErrInvalidAvailability) {
		t.Fatalf("invalid candidate window should fail closed: %v",err)
	}
	var orderStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1 AND tenant_id=$2`,order.ID,operator.TenantID).Scan(&orderStatus); err!=nil || orderStatus!="requested" {
		t.Fatalf("failed read must not mutate order state: status=%q err=%v",orderStatus,err)
	}

	// Queue a state transition ahead of the protected read while both contend
	// on the same order row. The dispatch transaction must observe the committed
	// non-requested state rather than a stale pre-transition snapshot.
	stateBlocker,err:=pool.Begin(ctx)
	if err!=nil { t.Fatal(err) }
	var lockedOrderID string
	if err=stateBlocker.QueryRow(ctx,`SELECT id FROM orders WHERE id=$1 FOR UPDATE`,order.ID).Scan(&lockedOrderID); err!=nil {
		_ = stateBlocker.Rollback(ctx); t.Fatal(err)
	}
	stateChangeDone:=make(chan error,1)
	go func() {
		_,changeErr:=pool.Exec(ctx,`UPDATE orders SET status='accepted' WHERE id=$1`,order.ID)
		stateChangeDone<-changeErr
	}()
	waitForDBLock:=func(pattern string) {
		t.Helper()
		deadline:=time.Now().Add(5*time.Second)
		for time.Now().Before(deadline) {
			var waiting bool
			checkErr:=pool.QueryRow(ctx,`
				SELECT EXISTS(SELECT 1 FROM pg_stat_activity
				WHERE datname=current_database() AND pid<>pg_backend_pid()
				AND wait_event_type='Lock' AND query ILIKE $1)
			`,pattern).Scan(&waiting)
			if checkErr!=nil { t.Fatal(checkErr) }
			if waiting { return }
			time.Sleep(10*time.Millisecond)
		}
		t.Fatalf("timed out waiting for PostgreSQL lock: %s",pattern)
	}
	waitForDBLock("%UPDATE orders SET status%")
	stateDispatchDone:=make(chan error,1)
	go func() {
		_,callErr:=store.FindDispatchCandidatesForOrder(ctx,operator,order.ID,start,end)
		stateDispatchDone<-callErr
	}()
	waitForDBLock("%FROM orders%")
	if err=stateBlocker.Commit(ctx); err!=nil { t.Fatal(err) }
	if err=<-stateChangeDone; err!=nil { t.Fatal(err) }
	if err=<-stateDispatchDone; !errors.Is(err,ErrProviderUnavailable) {
		t.Fatalf("dispatch must observe concurrent accepted state: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE orders SET status='requested' WHERE id=$1`,order.ID); err!=nil { t.Fatal(err) }

	// Even an otherwise authorized operator cannot resolve an order ID outside
	// the tenant bound to the authenticated Actor.
	if _,err=pool.Exec(ctx,`UPDATE orders SET tenant_id='market-foreign' WHERE id=$1`,order.ID); err!=nil { t.Fatal(err) }
	if _,err=store.FindDispatchCandidatesForOrder(ctx,operator,order.ID,start,end); !errors.Is(err,ErrOrderNotFound) {
		t.Fatalf("authorized operator must not distinguish a foreign-tenant order: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE orders SET tenant_id=$2 WHERE id=$1`,order.ID,operator.TenantID); err!=nil { t.Fatal(err) }

	// Prepare a separate permission administrator to revoke the dispatch grant.
	adminID:=newTestIdentity(t,ctx,pool)
	adminTenant:=operator.TenantID
	if _,err=pool.Exec(ctx,`INSERT INTO identity_memberships(id,identity_id,tenant_id,role) VALUES($1,$2,$3,'operator')`,
		"dispatch-admin-membership-"+adminID,adminID,adminTenant); err!=nil { t.Fatal(err) }
	adminGrantID:="dispatch-admin-grant-"+adminID
	if _,err=pool.Exec(ctx,`
		INSERT INTO operator_action_grants(id,identity_id,tenant_id,action,granted_by_kind,grant_reason)
		VALUES($1,$2,$3,'operator:permissions:manage','system_bootstrap','Dispatch race test administrator')
	`,adminGrantID,adminID,adminTenant); err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`
		INSERT INTO operator_permission_events(grant_id,tenant_id,identity_id,action,event_type,actor_kind,reason,after_state)
		VALUES($1,$2,$3,'operator:permissions:manage','granted','system_bootstrap',
			'Dispatch race test administrator','{"active":true}'::jsonb)
	`,adminGrantID,adminTenant,adminID); err!=nil { t.Fatal(err) }
	var dispatchGrantID string
	if err=pool.QueryRow(ctx,`
		SELECT id FROM operator_action_grants
		WHERE identity_id=$1 AND tenant_id=$2 AND action='order:assign' AND revoked_at IS NULL
	`,operator.SubjectID,operator.TenantID).Scan(&dispatchGrantID); err!=nil { t.Fatal(err) }

	// Hold the order row so the dispatch call pauses after acquiring the
	// authorization FOR SHARE locks. Revocation must then wait for the complete
	// protected read, not merely for an earlier standalone authorization check.
	blockerTx,err:=pool.Begin(ctx)
	if err!=nil { t.Fatal(err) }
	if err=blockerTx.QueryRow(ctx,`SELECT id FROM orders WHERE id=$1 FOR UPDATE`,order.ID).Scan(&lockedOrderID); err!=nil {
		_ = blockerTx.Rollback(ctx); t.Fatal(err)
	}
	type dispatchResult struct { candidates []DispatchCandidate; err error }
	dispatchDone:=make(chan dispatchResult,1)
	go func() {
		items,callErr:=store.FindDispatchCandidatesForOrder(ctx,operator,order.ID,start,end)
		dispatchDone<-dispatchResult{candidates:items,err:callErr}
	}()
	waitForLock:=func(pattern string) {
		t.Helper()
		deadline:=time.Now().Add(5*time.Second)
		for time.Now().Before(deadline) {
			var waiting bool
			checkErr:=pool.QueryRow(ctx,`
				SELECT EXISTS(SELECT 1 FROM pg_stat_activity
				WHERE datname=current_database() AND pid<>pg_backend_pid()
				AND wait_event_type='Lock' AND query ILIKE $1)
			`,pattern).Scan(&waiting)
			if checkErr!=nil { t.Fatal(checkErr) }
			if waiting { return }
			time.Sleep(10*time.Millisecond)
		}
		t.Fatalf("timed out waiting for PostgreSQL lock: %s",pattern)
	}
	waitForLock("%FROM orders%")
	type revokeResult struct { grant OperatorActionGrant; err error }
	revokeDone:=make(chan revokeResult,1)
	admin:=Actor{SubjectID:adminID,TenantID:adminTenant,Role:RoleOperator}
	go func() {
		grant,revokeErr:=store.RevokeOperatorAction(ctx,admin,adminTenant,dispatchGrantID,"Dispatch race regression")
		revokeDone<-revokeResult{grant:grant,err:revokeErr}
	}()
	waitForLock("%operator_action_grants%")
	if err=blockerTx.Commit(ctx); err!=nil { t.Fatal(err) }
	select {
	case result:=<-dispatchDone:
		if result.err!=nil { t.Fatalf("in-flight protected read should complete before revocation: %v",result.err) }
	case <-ctx.Done(): t.Fatal("dispatch read did not finish after releasing order lock")
	}
	select {
	case result:=<-revokeDone:
		if result.err!=nil || result.grant.RevokedAt==nil { t.Fatalf("serialized revocation failed: %+v %v",result.grant,result.err) }
	case <-ctx.Done(): t.Fatal("revocation did not finish after protected read committed")
	}
	if _,err=store.FindDispatchCandidatesForOrder(ctx,operator,order.ID,start,end); !errors.Is(err,ErrForbidden) {
		t.Fatalf("revoked order:assign grant must deny replay: %v",err)
	}

	// A stale tenant context and a role without persisted operator membership
	// cannot use the same order ID.
	staleActor:=Actor{SubjectID:operator.SubjectID,TenantID:"market-stale-context",Role:RoleOperator}
	if _,err=store.FindDispatchCandidatesForOrder(ctx,staleActor,order.ID,start,end); !errors.Is(err,ErrForbidden) {
		t.Fatalf("stale tenant context must deny: %v",err)
	}
	missingMembership:=Actor{SubjectID:proA.SubjectID,TenantID:operator.TenantID,Role:RoleOperator}
	if _,err=store.FindDispatchCandidatesForOrder(ctx,missingMembership,order.ID,start,end); !errors.Is(err,ErrForbidden) {
		t.Fatalf("operator role without membership/grant must deny: %v",err)
	}

	// Once the order belongs to another tenant, its ID is indistinguishable
	// from an unknown order to the original tenant.
	if _,err=pool.Exec(ctx,`UPDATE orders SET tenant_id='market-foreign' WHERE id=$1`,order.ID); err!=nil { t.Fatal(err) }
	if _,err=store.FindDispatchCandidatesForOrder(ctx,customer,order.ID,start,end); !errors.Is(err,ErrOrderNotFound) {
		t.Fatalf("cross-tenant order ID must be indistinguishable from missing: %v",err)
	}

	// Revocation is checked inside both customer candidate-search transactions.
	var customerMembershipID string
	if err=pool.QueryRow(ctx,`SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role='customer'`,customer.SubjectID,customer.TenantID).Scan(&customerMembershipID);err!=nil {
		t.Fatalf("load customer membership: %v",err)
	}
	if err=revokeMembershipForDispatchTest(ctx,pool,customer.TenantID,operator.SubjectID,customerMembershipID,"customer-"+fmt.Sprint(time.Now().UnixNano()));err!=nil {
		t.Fatalf("revoke customer membership fixture: %v",err)
	}
	if _,err=store.FindDispatchCandidatesForOrder(ctx,customer,order.ID,start,end);!errors.Is(err,ErrForbidden) {
		t.Fatalf("revoked customer membership must deny order candidate search: %v",err)
	}
	if _,err=store.FindDispatchCandidates(ctx,customer,category.ID,"OM","Muscat","Muscat","Al-Khuwair",start,end);!errors.Is(err,ErrForbidden) {
		t.Fatalf("revoked customer membership must deny generic candidate search: %v",err)
	}

}
