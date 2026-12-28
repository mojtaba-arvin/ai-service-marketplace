package marketplace

import (
	"context"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/professionaloffline"
)

func TestDispatchOffersSingleWinnerDeclineAndExpiryPostgres(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	defer pool.Close()
	for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","003_sessions.sql","004_catalog.sql","005_pricing.sql","006_provider_eligibility.sql","007_market_config.sql","026_market_config_audit.sql","008_catalog_localization.sql","015_order_schedule.sql","022_identity_memberships.sql","052_identity_membership_lifecycle.sql","023_order_tenant_scope.sql","025_auth_devices.sql","026_market_config_audit.sql","027_service_form_versions.sql","028_order_service_form_answers.sql","016_cancellation_policy.sql","017_provider_availability.sql","018_dispatch_offers.sql","049_professional_offline_commands.sql","051_professional_offline_command_key_ring.sql","064_identity_address_book.sql","072_provider_market_memberships.sql","073_provider_service_area_lifecycle.sql","075_professional_availability_schedules.sql","076_provider_lifecycle_traffic_class.sql","085_dispatch_strategies_reassignment.sql","087_dispatch_reassignment_release_guard.sql","088_dispatch_assignment_release_guard.sql","089_order_provider_release_guard.sql","090_order_provider_release_guard_hardening.sql","091_dispatch_ranking_configs.sql"} {
		// Do not replay migration 018 over an already-installed strategy schema:
		// its legacy trigger definition would overwrite the later 085/091 guard.
		if name=="018_dispatch_offers.sql" {
			var strategiesInstalled bool
			if err=pool.QueryRow(ctx,`SELECT to_regclass('dispatch_strategy_configs') IS NOT NULL`).Scan(&strategiesInstalled);err!=nil { t.Fatal(err) }
			if strategiesInstalled { continue }
		}
		if name=="085_dispatch_strategies_reassignment.sql" {
			var installed bool
			if err=pool.QueryRow(ctx,`SELECT to_regclass('dispatch_strategy_configs') IS NOT NULL`).Scan(&installed);err!=nil { t.Fatal(err) }
			if installed { continue }
		}
		if name=="091_dispatch_ranking_configs.sql" {
			var installed bool
			if err=pool.QueryRow(ctx,`SELECT to_regclass('dispatch_ranking_configs') IS NOT NULL`).Scan(&installed);err!=nil { t.Fatal(err) }
			if installed { continue }
		}
		migration,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx, pool, migration); err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	store:=&Store{DB:pool}
	ids:=make([]string,7)
	for i:=range ids {
		ids[i],err=newID()
		if err!=nil { t.Fatal(err) }
		phone:=fmt.Sprintf("+1980%011d",(time.Now().UnixNano()+int64(i))%100_000_000_000)
		if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,ids[i],phone); err!=nil { t.Fatal(err) }
	}
	customer:=Actor{SubjectID:ids[0],TenantID:"market-dispatch",Role:RoleCustomer}
	proA:=Actor{SubjectID:ids[1],TenantID:"market-dispatch",Role:RoleProfessional}
	proB:=Actor{SubjectID:ids[2],TenantID:"market-dispatch",Role:RoleProfessional}
	operator:=Actor{SubjectID:ids[3],TenantID:"market-dispatch",Role:RoleOperator}
	proNoMarketMembership:=Actor{SubjectID:ids[4],TenantID:"market-dispatch",Role:RoleProfessional}
	proC:=Actor{SubjectID:ids[5],TenantID:"market-dispatch",Role:RoleProfessional}
	proD:=Actor{SubjectID:ids[6],TenantID:"market-dispatch",Role:RoleProfessional}
	for _,actor:=range []Actor{customer,proA,proB,operator,proC,proD} {
		if err=store.EnsureIdentityMembership(ctx,actor.SubjectID,actor.TenantID,actor.Role);err!=nil { t.Fatal(err) }
	}
	marketOperator:=Actor{SubjectID:ids[3],TenantID:platformTenantID,Role:RoleOperator}
	if err=ensureTestOperatorGrants(ctx,pool,marketOperator,ActionMarketConfigure); err!=nil { t.Fatal(err) }
	var capacitySchemaInstalled bool
	if err = pool.QueryRow(ctx, `SELECT to_regclass('dispatch_capacity_scopes') IS NOT NULL AND to_regclass('dispatch_capacity_scope_audit') IS NOT NULL`).Scan(&capacitySchemaInstalled); err != nil {
		t.Fatal(err)
	}
	if !capacitySchemaInstalled {
		capacityMigration,readErr:=os.ReadFile(filepath.Join("..","..","migrations","080_dispatch_capacity_controls.sql"))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx,pool,capacityMigration);err!=nil { t.Fatalf("apply dispatch capacity migration: %v",err) }
	}
	if err=ensureTestOperatorGrants(ctx,pool,operator,ActionProviderVerify,ActionOrderAssign); err!=nil { t.Fatal(err) }
	if _,err=store.SaveMarket(ctx,marketOperator,MarketConfig{Code:"OM",DefaultLocale:"en",Currency:"OMR",Timezone:"Asia/Muscat",PolicyVersion:"dispatch-offers-v1",Enabled:true,Locales:[]string{"en","ar"},TrafficClass:TrafficClassTest}); err!=nil { t.Fatal(err) }
	writeProviderServiceAreaCatalog(t,"OM")
	category,err:=store.CreateCategory(ctx,nil,fmt.Sprintf("offers-%d",time.Now().UnixNano()),"Offers")
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO market_category_visibility(market_code,category_id,visible) VALUES('OM',$1,true)`,category.ID);err!=nil { t.Fatal(err) }
	configV1,configErr:=store.SetDispatchStrategyConfig(ctx,operator,DispatchStrategyConfigInput{
		MarketCode:"OM",CategoryID:category.ID,StrategyType:DispatchStrategySequential,
		FanoutLimit:3,OfferTTLSeconds:300,CustomerChoiceTTLSeconds:600,
	})
	if configErr!=nil || configV1.Version!=1 || configV1.Status!="active" {
		t.Fatalf("create first immutable dispatch strategy version: %#v %v",configV1,configErr)
	}
	activeConfig,configErr:=store.GetActiveDispatchStrategyConfig(ctx,operator,"OM",category.ID)
	if configErr!=nil || activeConfig.ID!=configV1.ID || activeConfig.StrategyType!=DispatchStrategySequential {
		t.Fatalf("read active dispatch strategy version: %#v %v",activeConfig,configErr)
	}
	configV2,configErr:=store.SetDispatchStrategyConfig(ctx,operator,DispatchStrategyConfigInput{
		MarketCode:"OM",CategoryID:category.ID,StrategyType:DispatchStrategyBroadcast,
		FanoutLimit:5,OfferTTLSeconds:300,CustomerChoiceTTLSeconds:900,
	})
	if configErr!=nil || configV2.Version!=2 || configV2.Status!="active" {
		t.Fatalf("replace dispatch strategy with a new immutable version: %#v %v",configV2,configErr)
	}
	var supersededStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM dispatch_strategy_configs WHERE id=$1`,configV1.ID).Scan(&supersededStatus);err!=nil || supersededStatus!="superseded" {
		t.Fatalf("prior strategy version must be retained as superseded: status=%q err=%v",supersededStatus,err)
	}
	var strategyAuditCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_strategy_config_audit WHERE tenant_id=$1`,operator.TenantID).Scan(&strategyAuditCount);err!=nil || strategyAuditCount!=3 {
		t.Fatalf("strategy config audit should contain create/supersede/create, got %d err=%v",strategyAuditCount,err)
	}
	if _,err=pool.Exec(ctx,`UPDATE dispatch_strategy_configs SET fanout_limit=9 WHERE id=$1`,configV2.ID);err==nil {
		t.Fatal("published dispatch strategy version must reject in-place edits")
	}

	menu,err:=store.CreatePriceMenu(ctx,category.ID,"dispatch-service")
	if err!=nil { t.Fatal(err) }
	if _,err=store.CreatePriceVersion(ctx,menu.ID,3000,"OMR"); err!=nil { t.Fatal(err) }
	createProvider:=func(actor Actor,name string) ProviderProfile {
		p,createErr:=store.CreateProviderProfile(ctx,actor,name)
		if createErr!=nil { t.Fatal(createErr) }
		if createErr=store.AddProviderSkill(ctx,actor,p.ID,category.ID); createErr!=nil { t.Fatal(createErr) }
		enrollProviderMarketForTest(t,ctx,pool,store,actor,"OM")
		if createErr=store.AddProviderServiceArea(ctx,actor,p.ID,"OM","muscat-region","muscat-city","al-khuwair"); createErr!=nil { t.Fatal(createErr) }
		if createErr=store.VerifyProviderProfile(ctx,operator,p.ID); createErr!=nil { t.Fatal(createErr) }
		if createErr=store.VerifyProviderSkill(ctx,operator,p.ID,category.ID); createErr!=nil { t.Fatal(createErr) }
		if createErr=store.SetProviderActive(ctx,operator,p.ID,true); createErr!=nil { t.Fatal(createErr) }
		return p
	}
	providerA:=createProvider(proA,"Provider A")
	providerB:=createProvider(proB,"Provider B")
	providerNoMarketMembership:=createProvider(proNoMarketMembership,"Unassigned Provider")
	providerRevoked:=createProvider(proD,"Revoked Provider")
	if _,err=store.DeactivateProviderMarketMembership(ctx,proNoMarketMembership,"OM",1); err!=nil { t.Fatalf("deactivate unassigned provider market: %v",err) }
	loc,err:=time.LoadLocation("Asia/Muscat")
	if err!=nil { t.Fatal(err) }
	base:=time.Now().In(loc).Add(3*time.Hour).Truncate(time.Minute)
	if _,err=store.SetProviderAvailability(ctx,proA,providerA.ID,"available",base.Add(-time.Hour),base.Add(12*time.Hour),loc.String()); err!=nil { t.Fatal(err) }
	if _,err=store.SetProviderAvailability(ctx,proB,providerB.ID,"available",base.Add(-time.Hour),base.Add(12*time.Hour),loc.String()); err!=nil { t.Fatal(err) }

	if _,err=store.SetProviderAvailability(ctx,proNoMarketMembership,providerNoMarketMembership.ID,"available",base.Add(-time.Hour),base.Add(12*time.Hour),loc.String());err!=nil { t.Fatal(err) }
	if _,err=store.SetProviderAvailability(ctx,proD,providerRevoked.ID,"available",base.Add(14*time.Hour),base.Add(18*time.Hour),loc.String());err!=nil { t.Fatal(err) }

	suspendedOrder,createdSuspended,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-unassigned-provider-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(2*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !createdSuspended { t.Fatalf("create suspended-provider order: %#v %v",suspendedOrder,err) }
	if _,err=store.CreateDispatchOffers(ctx,operator,suspendedOrder.ID,[]string{providerNoMarketMembership.ID},1,time.Now().UTC().Add(5*time.Minute));!errors.Is(err,ErrProviderUnavailable) {
		t.Fatalf("professional without an active provider-market membership must not receive dispatch offers: %v",err)
	}
	suspendedRoundID,err:=newID()
	if err!=nil { t.Fatal(err) }
	suspendedOfferID,err:=newID()
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id) VALUES($1,$2,1,1,1,now()+interval '5 minutes',$3)`,suspendedRoundID,suspendedOrder.ID,operator.SubjectID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at,status,offered_at) VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat',now()+interval '5 minutes','offered',now())`,suspendedOfferID,suspendedRoundID,suspendedOrder.ID,providerNoMarketMembership.ID,base.Add(90*time.Minute),base.Add(150*time.Minute));err!=nil { t.Fatal(err) }
	if _,err=store.AcceptDispatchOffer(ctx,proNoMarketMembership,suspendedOfferID);!errors.Is(err,ErrProviderUnavailable) {
		t.Fatalf("professional without an active provider-market membership must not accept a pre-existing offer: %v",err)
	}
	var suspendedOrderStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1`,suspendedOrder.ID).Scan(&suspendedOrderStatus);err!=nil || suspendedOrderStatus!="requested" {
		t.Fatalf("unauthorized professional acceptance must not mutate order: status=%q err=%v",suspendedOrderStatus,err)
	}

	t.Run("verification revocation blocks stale dispatch offer acceptance",func(t *testing.T) {
		revocationOrder,createdRevocation,createErr:=store.CreateScheduledOrder(ctx,customer,"dispatch-verification-revocation-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(15*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
		if createErr!=nil || !createdRevocation { t.Fatalf("create verification-revocation order: %#v %v",revocationOrder,createErr) }
		revocationOffers,offerErr:=store.CreateDispatchOffers(ctx,operator,revocationOrder.ID,[]string{providerRevoked.ID},1,time.Now().UTC().Add(5*time.Minute))
		if offerErr!=nil || len(revocationOffers)!=1 { t.Fatalf("verified provider must receive the control offer before revocation: %#v %v",revocationOffers,offerErr) }
		if revokeErr:=store.RevokeProviderVerification(ctx,operator,providerRevoked.ID);revokeErr!=nil { t.Fatalf("revoke provider verification: %v",revokeErr) }
		candidates,candidateErr:=store.FindDispatchCandidatesForOrder(ctx,operator,revocationOrder.ID,base.Add(15*time.Hour),base.Add(16*time.Hour))
		if candidateErr!=nil { t.Fatalf("find candidates after verification revocation: %v",candidateErr) }
		for _,candidate:=range candidates {
			if candidate.ProviderID==providerRevoked.ID { t.Fatal("revoked professional must be excluded from restricted dispatch candidates") }
		}
		if _,acceptErr:=store.AcceptDispatchOffer(ctx,proD,revocationOffers[0].ID);!errors.Is(acceptErr,ErrProviderUnavailable) {
			t.Fatalf("a stale offer must not let an unverified professional accept restricted work: %v",acceptErr)
		}
		var status,assignedProvider,offerStatus string
		if queryErr:=pool.QueryRow(ctx,`SELECT status,COALESCE(assigned_provider_id,'') FROM orders WHERE id=$1`,revocationOrder.ID).Scan(&status,&assignedProvider);queryErr!=nil {
			t.Fatal(queryErr)
		}
		if status!="requested" || assignedProvider!="" { t.Fatalf("rejected acceptance must not mutate order assignment: status=%q provider=%q",status,assignedProvider) }
		if queryErr:=pool.QueryRow(ctx,`SELECT status FROM dispatch_offers WHERE id=$1`,revocationOffers[0].ID).Scan(&offerStatus);queryErr!=nil { t.Fatal(queryErr) }
		if offerStatus!="offered" { t.Fatalf("rejected acceptance must not consume the offer, got %q",offerStatus) }
		var bookings,assignments,assignmentEvents int
		if queryErr:=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE order_id=$1 AND status='booked'`,revocationOrder.ID).Scan(&bookings);queryErr!=nil { t.Fatal(queryErr) }
		if queryErr:=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_assignments WHERE order_id=$1`,revocationOrder.ID).Scan(&assignments);queryErr!=nil { t.Fatal(queryErr) }
		if queryErr:=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='order.provider_assigned' AND aggregate_id=$1`,revocationOrder.ID).Scan(&assignmentEvents);queryErr!=nil { t.Fatal(queryErr) }
		if bookings!=0 || assignments!=0 || assignmentEvents!=0 { t.Fatalf("rejected acceptance must have no booking/assignment/outbox side effects: bookings=%d assignments=%d events=%d",bookings,assignments,assignmentEvents) }
	})

	order,created,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-offer-race-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base,"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !created { t.Fatalf("create scheduled order: %#v %v",order,err) }
	expires:=time.Now().UTC().Add(5*time.Minute)
	wrongTenantOperator:=operator
	wrongTenantOperator.TenantID="market-other"
	if _,err=store.CreateDispatchOffers(ctx,wrongTenantOperator,order.ID,[]string{providerA.ID},1,expires); !errors.Is(err,ErrForbidden) {
		t.Fatalf("operator from another tenant must not create offers: %v",err)
	}
	offers,err:=store.CreateDispatchOffers(ctx,operator,order.ID,[]string{providerA.ID,providerB.ID},2,expires)
	if err!=nil || len(offers)!=2 { t.Fatalf("create two bounded offers: %#v %v",offers,err) }
	var roundConfigID *string
	var roundStrategyType string
	var roundStrategyVersion int
	if err=pool.QueryRow(ctx,`SELECT strategy_config_id,strategy_type,strategy_version FROM dispatch_rounds WHERE id=$1`,offers[0].RoundID).Scan(&roundConfigID,&roundStrategyType,&roundStrategyVersion);err!=nil {
		t.Fatal(err)
	}
	if roundConfigID==nil || *roundConfigID!=configV2.ID || roundStrategyType!=string(DispatchStrategyBroadcast) || roundStrategyVersion!=configV2.Version {
		t.Fatalf("dispatch round must pin exact active strategy version: config=%v type=%s version=%d",roundConfigID,roundStrategyType,roundStrategyVersion)
	}
	var candidateEvidenceCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_round_candidate_evidence WHERE round_id=$1`,offers[0].RoundID).Scan(&candidateEvidenceCount);err!=nil || candidateEvidenceCount!=2 {
		t.Fatalf("round must retain immutable candidate evidence for every selected candidate: count=%d err=%v",candidateEvidenceCount,err)
	}
	for _,recipient := range []Actor{proA,proB} {
		var notificationCount int
		if err=pool.QueryRow(ctx,`
			SELECT count(*) FROM outbox_events
			WHERE event_type='notification.requested' AND aggregate_type='notification'
			  AND payload->'data'->>'recipient_id'=$1
			  AND payload->'data'->>'market_id'='OM'
			  AND payload->'data'->>'locale'='en'
			  AND payload->'data'->>'purpose'='dispatch.offer_created'
			  AND payload->'data'->'payload'->>'order_id'=$2
		`,recipient.SubjectID,order.ID).Scan(&notificationCount);err!=nil { t.Fatal(err) }
		if notificationCount!=1 {
			t.Fatalf("provider %s should receive one exact-scope offer notification, got %d",recipient.SubjectID,notificationCount)
		}
	}
	wrongTenantProfessional:=proA
	wrongTenantProfessional.TenantID="market-other"
	if _,err=store.AcceptDispatchOffer(ctx,wrongTenantProfessional,offers[0].ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("professional from another tenant must not accept an offer: %v",err)
	}
	sameTenantWrongProfessional := proA
	if offers[0].ProviderID == providerA.ID {
		sameTenantWrongProfessional = proB
	}
	if _,err=store.AcceptDispatchOffer(ctx,sameTenantWrongProfessional,offers[0].ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("a different professional in the same tenant must not accept another professional's offer: %v",err)
	}
	if _,err=pool.Exec(ctx,`UPDATE dispatch_rounds SET round_no=round_no+1 WHERE id=$1`,offers[0].RoundID); err==nil {
		t.Fatal("dispatch rounds must be immutable audit records")
	}
	if _,err=pool.Exec(ctx,`UPDATE dispatch_offers SET provider_id=$2 WHERE id=$1`,offers[0].ID,providerB.ID); err==nil {
		t.Fatal("dispatch offer recipient must be immutable")
	}
	if _,err=store.CreateDispatchOffers(ctx,operator,order.ID,[]string{providerA.ID},1,expires); !errors.Is(err,ErrDispatchRoundActive) {
		t.Fatalf("active offer round must prevent duplicate fan-out: %v",err)
	}
	var wg sync.WaitGroup
	type result struct { assignment DispatchAssignment; err error }
	results:=make(chan result,2)
	for _,offer:=range offers {
		wg.Add(1)
		offerID,offerProviderID:=offer.ID,offer.ProviderID
		go func(id,providerID string) {
			defer wg.Done()
			assignment,acceptErr:=store.AcceptDispatchOffer(context.Background(),map[string]Actor{providerA.ID:proA,providerB.ID:proB}[providerID],id)
			results<-result{assignment:assignment,err:acceptErr}
		}(offerID,offerProviderID)
	}
	wg.Wait()
	close(results)
	wins:=0
	for result:=range results {
		if result.err==nil { wins++; continue }
		if !errors.Is(result.err,ErrOrderAlreadyAssigned) && !errors.Is(result.err,ErrDispatchOfferUnavailable) {
			t.Fatalf("unexpected competing acceptance result: %v",result.err)
		}
	}
	if wins!=1 { t.Fatalf("exactly one provider must win, got %d",wins) }
	var assignments,bookings int
	var assignedProvider string
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_assignments WHERE order_id=$1`,order.ID).Scan(&assignments); err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE order_id=$1 AND status='booked'`,order.ID).Scan(&bookings); err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT assigned_provider_id FROM orders WHERE id=$1 AND status='accepted'`,order.ID).Scan(&assignedProvider); err!=nil { t.Fatal(err) }
	if assignments!=1 || bookings!=1 || assignedProvider=="" { t.Fatalf("single-winner invariants failed: assignments=%d bookings=%d provider=%q",assignments,bookings,assignedProvider) }
	winnerActor,loserActor:=proA,proB
	if assignedProvider==providerB.ID { winnerActor,loserActor=proB,proA }
	winnerOrders,err:=store.ListProfessionalOrders(ctx,winnerActor)
	if err!=nil || len(winnerOrders)!=1 || winnerOrders[0].ID!=order.ID {
		t.Fatalf("only the assigned professional should see the active order: orders=%#v err=%v",winnerOrders,err)
	}
	loserOrders,err:=store.ListProfessionalOrders(ctx,loserActor)
	if err!=nil { t.Fatal(err) }
	for _,item:=range loserOrders {
		if item.ID==order.ID { t.Fatalf("unassigned professional can read another professional's order: %#v",item) }
	}
	var superseded int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_offers WHERE order_id=$1 AND status='superseded'`,order.ID).Scan(&superseded); err!=nil { t.Fatal(err) }
	if superseded!=1 { t.Fatalf("losing offer should be superseded, got %d",superseded) }

	declineOrder,created,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-offer-decline-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(90*time.Minute),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !created { t.Fatalf("create decline order: %#v %v",declineOrder,err) }
	declineOffers,err:=store.CreateDispatchOffers(ctx,operator,declineOrder.ID,[]string{providerA.ID},1,time.Now().UTC().Add(5*time.Minute))
	if err!=nil { t.Fatal(err) }
	if err=store.DeclineDispatchOffer(ctx,proA,declineOffers[0].ID); err!=nil { t.Fatalf("decline own offer: %v",err) }
	var declined string
	if err=pool.QueryRow(ctx,`SELECT status FROM dispatch_offers WHERE id=$1`,declineOffers[0].ID).Scan(&declined); err!=nil || declined!="declined" {
		t.Fatalf("declined offer state mismatch: %q %v",declined,err)
	}
	if err=store.DeclineDispatchOffer(ctx,proB,declineOffers[0].ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("another provider cannot decline offer: %v",err)
	}

	expiredRound,err:=newID()
	if err!=nil { t.Fatal(err) }
	expiredOffer,err:=newID()
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id) VALUES($1,$2,2,1,1,now()-interval '1 minute',$3)`,expiredRound,declineOrder.ID,ids[3]); err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at,status,offered_at) VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat',now()-interval '1 minute','offered',now())`,expiredOffer,expiredRound,declineOrder.ID,providerB.ID,base,base.Add(30*time.Minute)); err!=nil { t.Fatal(err) }
	if _,err=store.AcceptDispatchOffer(ctx,proB,expiredOffer); !errors.Is(err,ErrDispatchOfferExpired) {
		t.Fatalf("an offer past its expiry must not be accepted even before the expiry worker runs: %v",err)
	}
	var expiredOrderStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1`,declineOrder.ID).Scan(&expiredOrderStatus); err!=nil || expiredOrderStatus!="requested" {
		t.Fatalf("expired offer acceptance must not mutate order status: status=%q err=%v",expiredOrderStatus,err)
	}
	expiredCount,err:=store.ExpireDispatchOffers(ctx,25)
	if err!=nil || expiredCount!=1 { t.Fatalf("expire due offers: count=%d err=%v",expiredCount,err) }
	var expiredStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM dispatch_offers WHERE id=$1`,expiredOffer).Scan(&expiredStatus); err!=nil || expiredStatus!="expired" {
		t.Fatalf("expired offer state mismatch: %q %v",expiredStatus,err)
	}
	// The same authenticated professional can replay only work against the
	// currently accepted assignment and offer. The journal stores encrypted
	// command payloads and status intent commits with the canonical outbox event.
	var assignmentID, acceptedOfferID string
	if err = pool.QueryRow(ctx, `SELECT id,offer_id FROM dispatch_assignments WHERE order_id=$1`, order.ID).Scan(&assignmentID,&acceptedOfferID); err != nil { t.Fatal(err) }
	proIdentityID := proA.SubjectID
	if assignedProvider == providerB.ID { proIdentityID = proB.SubjectID }
	if err = store.EnsureIdentityMembership(ctx,proIdentityID,operator.TenantID,RoleProfessional); err != nil { t.Fatal(err) }
	sessionID, err := newID()
	if err != nil { t.Fatal(err) }
	accessHash := bytes.Repeat([]byte{0x31},32)
	refreshHash := bytes.Repeat([]byte{0x32},32)
	if _,err = pool.Exec(ctx,`
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours')
	`,sessionID,"offline-family-"+sessionID,proIdentityID,accessHash,refreshHash); err != nil { t.Fatal(err) }
	applier := postgresProfessionalOfflineApplier{store:store,encryptionKey:bytes.Repeat([]byte{7},32)}
	principal := professionaloffline.Principal{IdentityID:proIdentityID,TenantID:operator.TenantID,SessionID:sessionID}
	noteKey,err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	statusKey,err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	noteCommand := professionaloffline.Command{
		IdempotencyKey:noteKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:1,
		Note:"Arrived and started the approved checklist",
	}
	statusCommand := professionaloffline.Command{
		IdempotencyKey:statusKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandStatusIntent,CreatedAt:time.Now().UTC(),Sequence:2,
		DependsOn:noteKey,TargetStatus:"in_progress",
	}
	syncResults,err := professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{noteCommand,statusCommand},applier)
	if err != nil { t.Fatal(err) }
	if len(syncResults)!=2 || syncResults[0].State!=professionaloffline.StateSynced || syncResults[1].State!=professionaloffline.StateSynced {
		t.Fatalf("offline commands were not synced: %#v",syncResults)
	}
	var ciphertext []byte
	if err=pool.QueryRow(ctx,`SELECT payload_ciphertext FROM professional_offline_commands WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3`,operator.TenantID,proIdentityID,noteKey).Scan(&ciphertext);err!=nil { t.Fatal(err) }
	if bytes.Contains(ciphertext,[]byte(noteCommand.Note)) { t.Fatal("offline note was persisted in plaintext") }
	replayed,err := professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{noteCommand,statusCommand},applier)
	if err != nil || len(replayed)!=2 || replayed[0].State!=professionaloffline.StateSynced || replayed[1].State!=professionaloffline.StateSynced {
		t.Fatalf("exact replay did not return committed results: %#v %v",replayed,err)
	}
	changed := noteCommand
	changed.Note = "Changed note with same idempotency key"
	conflict,err := professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{changed},applier)
	if err != nil || len(conflict)!=1 || conflict[0].State!=professionaloffline.StateConflict || conflict[0].Code!="idempotency_payload_conflict" {
		t.Fatalf("changed-payload key reuse must conflict: %#v %v",conflict,err)
	}
	legacyKey := bytes.Repeat([]byte{7}, 32)
	activeKey := bytes.Repeat([]byte{8}, 32)
	encodedRing, err := json.Marshal(map[string]string{
		"legacy": base64.StdEncoding.EncodeToString(legacyKey),
		"2026-12-a": base64.StdEncoding.EncodeToString(activeKey),
	})
	if err != nil { t.Fatal(err) }
	keyRing, err := ParseOfflineSyncKeyRing(string(encodedRing), "2026-12-a", legacyKey)
	if err != nil { t.Fatal(err) }
	rotationApplier := postgresProfessionalOfflineApplier{store:store,keyRing:keyRing}
	rotationID := "rotation-" + sessionID
	rotated, err := rotationApplier.ReencryptBatch(ctx, rotationID, 1)
	if err != nil || rotated != 1 { t.Fatalf("first bounded key rotation batch: rows=%d err=%v",rotated,err) }
	totalRotated := rotated
	rotated, err = rotationApplier.ReencryptBatch(ctx, rotationID, 1)
	if err != nil || rotated != 1 { t.Fatalf("resumed key rotation batch: rows=%d err=%v",rotated,err) }
	totalRotated += rotated
	for {
		rotated, err = rotationApplier.ReencryptBatch(ctx, rotationID, 100)
		if err != nil { t.Fatalf("continue key rotation after interruption: %v",err) }
		if rotated == 0 { break }
		totalRotated += rotated
		if totalRotated > 10000 { t.Fatal("key rotation exceeded bounded integration-test row limit") }
	}
	if totalRotated < 2 { t.Fatalf("key rotation processed only %d rows",totalRotated) }
	liveKeyIDs, err := OfflineSyncKeyIDsInUse(ctx, store)
	if err != nil || len(liveKeyIDs) != 1 || liveKeyIDs[0] != "2026-12-a" {
		t.Fatalf("live journal key IDs after rotation = %#v err=%v",liveKeyIDs,err)
	}
	var rotationAuditCount int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM professional_offline_command_key_rotations WHERE rotation_id=$1", rotationID).Scan(&rotationAuditCount); err != nil || rotationAuditCount != totalRotated {
		t.Fatalf("key rotation audit rows=%d rotated=%d err=%v",rotationAuditCount,totalRotated,err)
	}
	rollbackRing, err := ParseOfflineSyncKeyRing(string(encodedRing), "legacy", legacyKey)
	if err != nil { t.Fatal(err) }
	if _, err = (postgresProfessionalOfflineApplier{store:store,keyRing:rollbackRing}).ReencryptBatch(ctx, "rollback-"+sessionID, 1); err == nil {
		t.Fatal("a key ID already rotated away must not be reactivated")
	}

	if _, err = pool.Exec(ctx, "UPDATE professional_offline_command_key_rotations SET reason='tampered' WHERE rotation_id=$1", rotationID); err == nil {
		t.Fatal("offline sync key rotation audit must reject UPDATE")
	}
	if _, err = pool.Exec(ctx, "DELETE FROM professional_offline_command_key_rotations WHERE rotation_id=$1", rotationID); err == nil {
		t.Fatal("offline sync key rotation audit must reject DELETE")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE professional_offline_command_key_rotations"); err == nil {
		t.Fatal("offline sync key rotation audit must reject TRUNCATE")
	}
	if _, err = pool.Exec(ctx, `UPDATE professional_offline_commands SET payload_ciphertext=$1 WHERE tenant_id=$2 AND identity_id=$3 AND idempotency_key=$4`, []byte("tampered"), operator.TenantID, proIdentityID, noteKey); err == nil {
		t.Fatal("offline sync command ciphertext must reject unaudited mutation")
	}
	var rotatedKeyID string
	var rotatedCiphertext []byte
	if err = pool.QueryRow(ctx, `SELECT key_id,payload_ciphertext FROM professional_offline_commands WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3`, operator.TenantID, proIdentityID, noteKey).Scan(&rotatedKeyID,&rotatedCiphertext); err != nil {
		t.Fatal(err)
	}
	decodedCommand, err := keyRing.DecryptCommand(rotatedKeyID, rotatedCiphertext)
	if err != nil || decodedCommand.Note != noteCommand.Note {
		t.Fatalf("rotated ciphertext did not decrypt with its key ID: %#v err=%v",decodedCommand,err)
	}
	postRotationKey, err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	postRotationCommand := professionaloffline.Command{
		IdempotencyKey:postRotationKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:3,
		Note:"Recorded after active key rotation",
	}
	postRotationResults, err := professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{postRotationCommand},rotationApplier)
	if err != nil || len(postRotationResults)!=1 || postRotationResults[0].State!=professionaloffline.StateSynced {
		t.Fatalf("new command did not use active key ring: %#v err=%v",postRotationResults,err)
	}
	var postRotationKeyID string
	if err = pool.QueryRow(ctx, `SELECT key_id FROM professional_offline_commands WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3`, operator.TenantID, proIdentityID, postRotationKey).Scan(&postRotationKeyID); err != nil || postRotationKeyID != "2026-12-a" {
		t.Fatalf("new command key ID=%q err=%v",postRotationKeyID,err)
	}
	rollbackWriteKey, err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	rollbackWrite := professionaloffline.Command{IdempotencyKey:rollbackWriteKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:4,Note:"must not be written with retired key"}
	if _, err = (postgresProfessionalOfflineApplier{store:store,keyRing:rollbackRing}).Apply(ctx,principal,rollbackWrite); err == nil {
		t.Fatal("API writes must reject a key ID that was previously rotated away")
	}
	applier = rotationApplier
	var status string
	if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1`,order.ID).Scan(&status);err!=nil || status!="in_progress" {
		t.Fatalf("status intent was not committed: status=%q err=%v",status,err)
	}
	var stateEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='order.state_changed' AND aggregate_id=$1`,order.ID).Scan(&stateEvents);err!=nil || stateEvents!=1 {
		t.Fatalf("status intent must emit exactly one canonical event: count=%d err=%v",stateEvents,err)
	}
	// Concurrent exact replay must create one journal row and return the committed result to every caller.
	concurrentKey, err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	concurrentCommand := professionaloffline.Command{
		IdempotencyKey:concurrentKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:4,
		Note:"Concurrent replay note",
	}
	type offlineSyncOutcome struct {
		results []professionaloffline.CommandResult
		err error
	}
	const concurrentAttempts = 8
	concurrentResults := make(chan offlineSyncOutcome, concurrentAttempts)
	var concurrentWG sync.WaitGroup
	for i:=0;i<concurrentAttempts;i++ {
		concurrentWG.Add(1)
		go func() {
			defer concurrentWG.Done()
			results,syncErr:=professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{concurrentCommand},applier)
			concurrentResults<-offlineSyncOutcome{results:results,err:syncErr}
		}()
	}
	concurrentWG.Wait()
	close(concurrentResults)
	for outcome:=range concurrentResults {
		if outcome.err!=nil || len(outcome.results)!=1 || outcome.results[0].State!=professionaloffline.StateSynced {
			t.Fatalf("concurrent exact replay must return synced to every caller: %#v %v",outcome.results,outcome.err)
		}
	}
	var concurrentRows int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM professional_offline_commands WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3`,operator.TenantID,proIdentityID,concurrentKey).Scan(&concurrentRows);err!=nil || concurrentRows!=1 {
		t.Fatalf("concurrent exact replay journal rows=%d err=%v",concurrentRows,err)
	}

	// Concurrent reuse of one key with different payloads has one immutable winner.
	raceKey, err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	raceA := professionaloffline.Command{
		IdempotencyKey:raceKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:5,Note:"Concurrent payload A",
	}
	raceB := raceA
	raceB.Sequence = 6
	raceB.Note = "Concurrent payload B"
	raceResults := make(chan offlineSyncOutcome, 2)
	for _,command:=range []professionaloffline.Command{raceA,raceB} {
		command:=command
		concurrentWG.Add(1)
		go func() {
			defer concurrentWG.Done()
			results,syncErr:=professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{command},applier)
			raceResults<-offlineSyncOutcome{results:results,err:syncErr}
		}()
	}
	concurrentWG.Wait()
	close(raceResults)
	raceSynced, raceConflicts := 0, 0
	for outcome:=range raceResults {
		if outcome.err!=nil || len(outcome.results)!=1 {
			t.Fatalf("concurrent changed-payload replay returned an unexpected batch error: %#v %v",outcome.results,outcome.err)
		}
		switch outcome.results[0].State {
		case professionaloffline.StateSynced:
			raceSynced++
		case professionaloffline.StateConflict:
			if outcome.results[0].Code!="idempotency_payload_conflict" { t.Fatalf("unexpected concurrent replay conflict: %#v",outcome.results[0]) }
			raceConflicts++
		default:
			t.Fatalf("unexpected concurrent replay state: %#v",outcome.results[0])
		}
	}
	if raceSynced!=1 || raceConflicts!=1 {
		t.Fatalf("concurrent changed-payload replay must have one winner and one conflict: synced=%d conflicts=%d",raceSynced,raceConflicts)
	}
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM professional_offline_commands WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3`,operator.TenantID,proIdentityID,raceKey).Scan(&concurrentRows);err!=nil || concurrentRows!=1 {
		t.Fatalf("concurrent changed-payload journal rows=%d err=%v",concurrentRows,err)
	}

	// The authenticated identity cannot replay a command for another tenant.
	wrongTenantPrincipal:=principal
	wrongTenantPrincipal.TenantID="market-other"
	wrongTenantKey,err:=professionaloffline.NewIdempotencyKey()
	if err!=nil { t.Fatal(err) }
	wrongTenantCommand:=professionaloffline.Command{
		IdempotencyKey:wrongTenantKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:7,Note:"Wrong tenant replay",
	}
	wrongTenantResults,err:=professionaloffline.SyncBatch(ctx,wrongTenantPrincipal,[]professionaloffline.Command{wrongTenantCommand},applier)
	if err!=nil || len(wrongTenantResults)!=1 || wrongTenantResults[0].State!=professionaloffline.StateRejected || wrongTenantResults[0].Code!="unauthorized" {
		t.Fatalf("cross-tenant offline replay must be rejected: %#v %v",wrongTenantResults,err)
	}

	// A valid assignment belonging to another professional is not authority for this principal.
	otherOrder,otherCreated,err:=store.CreateScheduledOrder(ctx,customer,"offline-reassigned-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(2*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !otherCreated { t.Fatalf("create second professional order: %#v %v",otherOrder,err) }
	loserProviderID:=providerA.ID
	if loserActor.SubjectID==proB.SubjectID { loserProviderID=providerB.ID }
	otherOffers,err:=store.CreateDispatchOffers(ctx,operator,otherOrder.ID,[]string{loserProviderID},1,time.Now().UTC().Add(5*time.Minute))
	if err!=nil || len(otherOffers)!=1 { t.Fatalf("create other professional offer: %#v %v",otherOffers,err) }
	if _,err=store.AcceptDispatchOffer(ctx,loserActor,otherOffers[0].ID);err!=nil { t.Fatalf("accept other professional offer: %v",err) }
	var otherAssignmentID,otherOfferID string
	if err=pool.QueryRow(ctx,`SELECT id,offer_id FROM dispatch_assignments WHERE order_id=$1`,otherOrder.ID).Scan(&otherAssignmentID,&otherOfferID);err!=nil { t.Fatal(err) }
	wrongAssignmentKey,err:=professionaloffline.NewIdempotencyKey()
	if err!=nil { t.Fatal(err) }
	wrongAssignmentCommand:=professionaloffline.Command{
		IdempotencyKey:wrongAssignmentKey,OrderID:otherOrder.ID,AssignmentID:otherAssignmentID,OfferID:otherOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:1,Note:"Attempt against another professional's assignment",
	}
	wrongAssignmentResults,err:=professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{wrongAssignmentCommand},applier)
	if err!=nil || len(wrongAssignmentResults)!=1 || wrongAssignmentResults[0].State!=professionaloffline.StateConflict || wrongAssignmentResults[0].Code!="reassigned" {
		t.Fatalf("another professional's valid assignment must conflict: %#v %v",wrongAssignmentResults,err)
	}

	// A status intent cannot be replayed after the order has already advanced.
	staleStatusKey,err:=professionaloffline.NewIdempotencyKey()
	if err!=nil { t.Fatal(err) }
	staleStatusCommand:=professionaloffline.Command{
		IdempotencyKey:staleStatusKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandStatusIntent,CreatedAt:time.Now().UTC(),Sequence:7,TargetStatus:"in_progress",
	}
	staleStatusResults,err:=professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{staleStatusCommand},applier)
	if err!=nil || len(staleStatusResults)!=1 || staleStatusResults[0].State!=professionaloffline.StateConflict || staleStatusResults[0].Code!="stale_order" {
		t.Fatalf("status intent against an already advanced order must conflict: %#v %v",staleStatusResults,err)
	}

	// An offer accepted after its expiry is not a valid offline precondition.
	expiredOrder,expiredCreated,err:=store.CreateScheduledOrder(ctx,customer,"offline-expired-acceptance-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(3*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !expiredCreated { t.Fatalf("create expired-acceptance order: %#v %v",expiredOrder,err) }
	expiredRoundID,err:=newID()
	if err!=nil { t.Fatal(err) }
	expiredOfferID,err:=newID()
	if err!=nil { t.Fatal(err) }
	expiredAssignmentID,err:=newID()
	if err!=nil { t.Fatal(err) }
	expiredAt:=time.Now().UTC().Add(-time.Minute)
	decidedAfterExpiry:=time.Now().UTC()
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id) VALUES($1,$2,1,1,1,$3,$4)`,expiredRoundID,expiredOrder.ID,time.Now().UTC().Add(time.Hour),operator.SubjectID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,decided_at,offered_at) VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat','accepted',$7,$8,$9)`,expiredOfferID,expiredRoundID,expiredOrder.ID,assignedProvider,base.Add(3*time.Hour),base.Add(210*time.Minute),expiredAt,decidedAfterExpiry,expiredAt.Add(-time.Hour));err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id) VALUES($1,$2,$3,$4)`,expiredAssignmentID,expiredOrder.ID,assignedProvider,expiredOfferID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`UPDATE orders SET status='accepted',assigned_provider_id=$2,updated_at=now() WHERE id=$1`,expiredOrder.ID,assignedProvider);err!=nil { t.Fatalf("assign deliberately expired offer fixture: %v",err) }
	expiredCommandKey,err:=professionaloffline.NewIdempotencyKey()
	if err!=nil { t.Fatal(err) }
	expiredCommand:=professionaloffline.Command{
		IdempotencyKey:expiredCommandKey,OrderID:expiredOrder.ID,AssignmentID:expiredAssignmentID,OfferID:expiredOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:1,Note:"Must not replay an offer accepted after expiry",
	}
	expiredResults,err:=professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{expiredCommand},applier)
	if err!=nil || len(expiredResults)!=1 || expiredResults[0].State!=professionaloffline.StateConflict || expiredResults[0].Code!="offer_expired" {
		t.Fatalf("offer accepted after expiry must conflict: %#v %v",expiredResults,err)
	}
	var offlineExpiredOrderStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1`,expiredOrder.ID).Scan(&offlineExpiredOrderStatus);err!=nil || offlineExpiredOrderStatus!="accepted" {
		t.Fatalf("expired offer replay must not mutate order status: status=%q err=%v",offlineExpiredOrderStatus,err)
	}

	// A revoked device invalidates an otherwise active session for offline replay.
	deviceID,err:=newID()
	if err!=nil { t.Fatal(err) }
	deviceSessionID,err:=newID()
	if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO auth_devices(id,identity_id,label) VALUES($1,$2,'offline integration test device')`,deviceID,proIdentityID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`
		INSERT INTO auth_sessions(id,family_id,phone_identity_id,access_token_hash,refresh_token_hash,access_expires_at,refresh_expires_at,device_id)
		VALUES($1,$2,$3,$4,$5,now()+interval '1 hour',now()+interval '2 hours',$6)
	`,deviceSessionID,"offline-device-family-"+deviceSessionID,proIdentityID,bytes.Repeat([]byte{0x41},32),bytes.Repeat([]byte{0x42},32),deviceID);err!=nil { t.Fatal(err) }
	devicePrincipal:=professionaloffline.Principal{IdentityID:proIdentityID,TenantID:operator.TenantID,SessionID:deviceSessionID}
	deviceKey,err:=professionaloffline.NewIdempotencyKey()
	if err!=nil { t.Fatal(err) }
	deviceCommand:=professionaloffline.Command{
		IdempotencyKey:deviceKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandNote,CreatedAt:time.Now().UTC(),Sequence:8,Note:"Device-bound offline replay",
	}
	deviceResults,err:=professionaloffline.SyncBatch(ctx,devicePrincipal,[]professionaloffline.Command{deviceCommand},applier)
	if err!=nil || len(deviceResults)!=1 || deviceResults[0].State!=professionaloffline.StateSynced {
		t.Fatalf("active device-bound session should replay: %#v %v",deviceResults,err)
	}
	if _,err=pool.Exec(ctx,`UPDATE auth_devices SET revoked_at=now() WHERE id=$1`,deviceID);err!=nil { t.Fatal(err) }
	deviceRevokedKey,err:=professionaloffline.NewIdempotencyKey()
	if err!=nil { t.Fatal(err) }
	deviceRevokedCommand:=deviceCommand
	deviceRevokedCommand.IdempotencyKey=deviceRevokedKey
	deviceRevokedCommand.Sequence=9
	deviceRevokedCommand.Note="Must not replay after device revocation"
	deviceRevokedResults,err:=professionaloffline.SyncBatch(ctx,devicePrincipal,[]professionaloffline.Command{deviceRevokedCommand},applier)
	if err!=nil || len(deviceRevokedResults)!=1 || deviceRevokedResults[0].State!=professionaloffline.StateRejected || deviceRevokedResults[0].Code!="session_revoked" {
		t.Fatalf("revoked device must reject offline replay: %#v %v",deviceRevokedResults,err)
	}

	if _,err=pool.Exec(ctx,`UPDATE auth_sessions SET revoked_at=now() WHERE id=$1`,sessionID);err!=nil { t.Fatal(err) }
	revokedKey,err := professionaloffline.NewIdempotencyKey()
	if err != nil { t.Fatal(err) }
	revokedCommand := professionaloffline.Command{
		IdempotencyKey:revokedKey,OrderID:order.ID,AssignmentID:assignmentID,OfferID:acceptedOfferID,
		Kind:professionaloffline.CommandChecklist,CreatedAt:time.Now().UTC(),Sequence:10,
		ChecklistItem:"arrival_check",
	}
	checked := true
	revokedCommand.Checked = &checked
	revoked,err := professionaloffline.SyncBatch(ctx,principal,[]professionaloffline.Command{revokedCommand},applier)
	if err != nil || len(revoked)!=1 || revoked[0].State!=professionaloffline.StateRejected || revoked[0].Code!="session_revoked" {
		t.Fatalf("revoked session must be rejected: %#v %v",revoked,err)
	}

	eventScopes:=map[string][]string{
		"dispatch.offer_created":{offers[0].ID,offers[1].ID},
		"order.provider_assigned":{order.ID},
		"dispatch.offer_declined":{declineOffers[0].ID},
		"dispatch.offer_expired":{expiredOffer},
	}
	for eventType,aggregateIDs:=range eventScopes {
		var got int
		if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type=$1 AND aggregate_id=ANY($2::text[])`,eventType,aggregateIDs).Scan(&got); err!=nil || got!=len(aggregateIDs) {
			t.Fatalf("outbox event %s count=%d want=%d err=%v",eventType,got,len(aggregateIDs),err)
		}
		for _,aggregateID:=range aggregateIDs {
			var raw []byte
			if err=pool.QueryRow(ctx,`SELECT payload FROM outbox_events WHERE event_type=$1 AND aggregate_id=$2`,eventType,aggregateID).Scan(&raw); err!=nil { t.Fatal(err) }
			var event outbox.DomainEvent
			if err=json.Unmarshal(raw,&event); err!=nil { t.Fatalf("decode %s event: %v",eventType,err) }
			if err=outbox.ValidateDomainEvent(event); err!=nil || event.TenantID!=operator.TenantID {
				t.Fatalf("%s must be canonical and tenant-scoped: event=%+v err=%v",eventType,event,err)
			}
		}
	}
	// Assignment facts remain append-only. A release timestamp without its durable
	// release row, a fact mutation, and deletion must all be rejected.
	if _,err=pool.Exec(ctx,`UPDATE dispatch_assignments SET released_at=now() WHERE id=$1`,otherAssignmentID);err==nil {
		t.Fatal("assignment release timestamp must require a matching durable release row")
	}
	if _,err=pool.Exec(ctx,`UPDATE dispatch_assignments SET provider_id=$2 WHERE id=$1`,otherAssignmentID,loserProviderID);err==nil {
		t.Fatal("dispatch assignment provider facts must remain immutable")
	}
	if _,err=pool.Exec(ctx,`DELETE FROM dispatch_assignments WHERE id=$1`,otherAssignmentID);err==nil {
		t.Fatal("dispatch assignments must not be deleted")
	}
	// An accepted order cannot be unassigned without a durable release row.
	if _,err=pool.Exec(ctx,`UPDATE orders SET assigned_provider_id=NULL WHERE id=$1`,otherOrder.ID);err==nil {
		t.Fatal("order provider assignment must require durable release evidence before unassignment")
	}
	// Reassignment release is durable, idempotent, and followed by a fresh transactional booking.
	release,err:=store.ReleaseDispatchAssignment(ctx,operator,otherOrder.ID,"delay","Provider delay requires a replacement assignment")
	if err!=nil || release.AssignmentID!=otherAssignmentID || release.ProviderID!=loserProviderID {
		t.Fatalf("release accepted assignment: %#v %v",release,err)
	}
	if _,err=pool.Exec(ctx,`UPDATE dispatch_assignments SET released_at=NULL WHERE id=$1`,release.AssignmentID);err==nil {
		t.Fatal("a durable assignment release timestamp must not be cleared")
	}
	if _,err=pool.Exec(ctx,`UPDATE dispatch_assignments SET released_at=$2 WHERE id=$1`,release.AssignmentID,release.ReleasedAt.Add(time.Second));err==nil {
		t.Fatal("a durable assignment release timestamp must not be changed")
	}
	type releaseRetryResult struct { release DispatchAssignmentRelease; err error }
	releaseRetries:=make(chan releaseRetryResult,2)
	var releaseRetryWG sync.WaitGroup
	for i:=0;i<2;i++ {
		releaseRetryWG.Add(1)
		go func() {
			defer releaseRetryWG.Done()
			retry,retryErr:=store.ReleaseDispatchAssignment(ctx,operator,otherOrder.ID,"delay","concurrent retry after timeout release")
			releaseRetries<-releaseRetryResult{release:retry,err:retryErr}
		}()
	}
	releaseRetryWG.Wait()
	close(releaseRetries)
	for retry:=range releaseRetries {
		if retry.err!=nil || retry.release.ID!=release.ID {
			t.Fatalf("concurrent release retry must return the original immutable release: %#v %v",retry.release,retry.err)
		}
	}
	var oldBookingStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM provider_bookings WHERE id=$1`,release.BookingID).Scan(&oldBookingStatus);err!=nil || oldBookingStatus!="cancelled" {
		t.Fatalf("old booking must be released in the same transaction: status=%q err=%v",oldBookingStatus,err)
	}
	var activeAssignments,activeBookings int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_assignments WHERE order_id=$1 AND released_at IS NULL`,otherOrder.ID).Scan(&activeAssignments);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE order_id=$1 AND status='booked'`,otherOrder.ID).Scan(&activeBookings);err!=nil { t.Fatal(err) }
	if activeAssignments!=0 || activeBookings!=0 {
		t.Fatalf("released assignment must not remain active: assignments=%d bookings=%d",activeAssignments,activeBookings)
	}
	var unassignedProvider *string
	if err=pool.QueryRow(ctx,`SELECT assigned_provider_id FROM orders WHERE id=$1`,otherOrder.ID).Scan(&unassignedProvider);err!=nil || unassignedProvider!=nil {
		t.Fatalf("order provider binding must be cleared only after durable release: provider=%v err=%v",unassignedProvider,err)
	}
	var releaseEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='dispatch.assignment_released' AND aggregate_id=$1`,release.ID).Scan(&releaseEvents);err!=nil || releaseEvents!=1 {
		t.Fatalf("release event must be emitted once: count=%d err=%v",releaseEvents,err)
	}
	candidates,err:=store.FindDispatchCandidatesForOrder(ctx,operator,otherOrder.ID,time.Time{},time.Time{})
	if err!=nil || len(candidates)==0 {
		t.Fatalf("reassignment must resolve fresh eligible candidates: %#v %v",candidates,err)
	}
	for _,candidate:=range candidates {
		if candidate.ProviderID==loserProviderID {
			t.Fatal("previously assigned provider must not be re-offered in the same order")
		}
	}
	selected:=candidates[0]
	reassignmentOffers,err:=store.CreateDispatchOffers(ctx,operator,otherOrder.ID,[]string{selected.ProviderID},1,time.Now().UTC().Add(5*time.Minute))
	if err!=nil || len(reassignmentOffers)!=1 {
		t.Fatalf("create a fresh offer after release: %#v %v",reassignmentOffers,err)
	}
	replacementActor:=Actor{Role:RoleProfessional,SubjectID:selected.IdentityID,TenantID:operator.TenantID}
	replacementAssignment,err:=store.AcceptDispatchOffer(ctx,replacementActor,reassignmentOffers[0].ID)
	if err!=nil || replacementAssignment.ProviderID!=selected.ProviderID {
		t.Fatalf("replacement acceptance must reserve the new booking transactionally: %#v %v",replacementAssignment,err)
	}
	var currentProvider string
	if err=pool.QueryRow(ctx,`SELECT assigned_provider_id FROM orders WHERE id=$1`,otherOrder.ID).Scan(&currentProvider);err!=nil || currentProvider!=selected.ProviderID {
		t.Fatalf("order must point to the replacement provider: provider=%q want=%q err=%v",currentProvider,selected.ProviderID,err)
	}
	var currentBookingCount int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE order_id=$1 AND status='booked'`,otherOrder.ID).Scan(&currentBookingCount);err!=nil || currentBookingCount!=1 {
		t.Fatalf("exactly one replacement booking must be active: count=%d err=%v",currentBookingCount,err)
	}
	secondRelease,err:=store.ReleaseDispatchAssignment(ctx,operator,otherOrder.ID,"cancellation","customer cancelled after replacement provider accepted")
	if err!=nil || secondRelease.ID==release.ID {
		t.Fatalf("cancellation must release the current replacement assignment: %#v err=%v",secondRelease,err)
	}
	repeatedCancellation,err:=store.ReleaseDispatchAssignment(ctx,operator,otherOrder.ID,"cancellation","retry after cancellation release")
	if err!=nil || repeatedCancellation.ID!=secondRelease.ID {
		t.Fatalf("repeated cancellation release must be idempotent: %#v err=%v",repeatedCancellation,err)
	}
	var totalReleaseEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='dispatch.assignment_released' AND aggregate_id IN (SELECT id FROM dispatch_assignment_releases WHERE order_id=$1)`,otherOrder.ID).Scan(&totalReleaseEvents);err!=nil || totalReleaseEvents!=2 {
		t.Fatalf("each actual release must emit one event and retries none: count=%d err=%v",totalReleaseEvents,err)
	}

	// Add a recent booking for provider A so the fair candidate order prefers the lower-load provider B.
	fairnessLoadOrder,fairnessOrderCreated,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-fairness-load-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(5*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !fairnessOrderCreated { t.Fatalf("create fairness load order: %#v %v",fairnessLoadOrder,err) }
	fairnessLoadOffers,err:=store.CreateDispatchOffers(ctx,operator,fairnessLoadOrder.ID,[]string{providerA.ID},1,time.Now().UTC().Add(5*time.Minute))
	if err!=nil || len(fairnessLoadOffers)!=1 { t.Fatalf("create fairness load offer: %#v %v",fairnessLoadOffers,err) }
	if _,err=store.AcceptDispatchOffer(ctx,proA,fairnessLoadOffers[0].ID);err!=nil { t.Fatalf("accept fairness load offer: %v",err) }

	// Sequential strategy activates only the first candidate and advances after decline.
	sequentialConfig,err:=store.SetDispatchStrategyConfig(ctx,operator,DispatchStrategyConfigInput{
		MarketCode:"OM",CategoryID:category.ID,StrategyType:DispatchStrategySequential,
		FanoutLimit:2,OfferTTLSeconds:300,CustomerChoiceTTLSeconds:600,
	})
	if err!=nil || sequentialConfig.Version!=3 { t.Fatalf("publish sequential strategy v3: %#v %v",sequentialConfig,err) }
	rankingConfig,err:=store.SetDispatchRankingConfig(ctx,operator,DispatchRankingConfigInput{
		MarketCode:"OM",CategoryID:category.ID,
		SkillFitWeightBps:0,AvailabilityWeightBps:0,FairnessWeightBps:10000,
		FairnessLookbackDays:30,ExposureWindowDays:30,StarvationDays:14,
		MaxOffersPerProvider:10,MaxBookingsPerProvider:10,MaxConcentrationBps:8000,
		ExplorationRateBps:0,MaxExplorationCandidates:0,AvailabilityMaxSlackMinutes:60,
	})
	if err!=nil || rankingConfig.Version!=1 || rankingConfig.Status!="active" {
		t.Fatalf("publish explicit tenant/market/category ranking policy: %#v %v",rankingConfig,err)
	}
	sequentialOrder,sequentialCreated,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-sequential-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(7*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !sequentialCreated { t.Fatalf("create sequential order: %#v %v",sequentialOrder,err) }
	rankedCandidates,err:=store.FindDispatchCandidatesForOrder(ctx,operator,sequentialOrder.ID,time.Time{},time.Time{})
	if err!=nil || len(rankedCandidates)!=2 { t.Fatalf("resolve fair sequential candidates: %#v %v",rankedCandidates,err) }
	for _,candidate:=range rankedCandidates {
		fairness,ok:=candidate.RankingEvidence["fairness"].(map[string]any)
		if !ok { t.Fatalf("candidate fairness evidence missing: %#v",candidate.RankingEvidence) }
		historyComplete,ok:=fairness["exposure_history_complete"].(bool)
		if !ok { t.Fatalf("exposure-history completeness missing: %#v",fairness) }
		starvationPriority,ok:=fairness["starvation_priority"].(bool)
		if !ok { t.Fatalf("starvation evidence missing: %#v",fairness) }
		if !historyComplete && starvationPriority { t.Fatalf("unknown legacy exposure must disable starvation inference: %#v",fairness) }
		if historyComplete && candidate.LastOfferAt==nil && !starvationPriority { t.Fatalf("never-exposed provider must receive starvation priority when history is complete: %#v",fairness) }
	}
	if rankedCandidates[0].ProviderID!=providerB.ID || rankedCandidates[0].RecentBookings>rankedCandidates[1].RecentBookings ||
		(rankedCandidates[0].LastBookingAt!=nil && rankedCandidates[1].LastBookingAt!=nil &&
			!rankedCandidates[0].LastBookingAt.Before(*rankedCandidates[1].LastBookingAt)) {
		t.Fatalf("oldest last-booking age must rank first and retain every eligible candidate: %#v",rankedCandidates)
	}
	providerIDs:=[]string{rankedCandidates[0].ProviderID,rankedCandidates[1].ProviderID}
	sequentialOffers,err:=store.CreateDispatchOffers(ctx,operator,sequentialOrder.ID,providerIDs,2,time.Now().UTC().Add(10*time.Minute))
	if err!=nil || len(sequentialOffers)!=2 { t.Fatalf("create sequential candidate queue: %#v %v",sequentialOffers,err) }
	var rankingEvidenceRaw []byte
	if err=pool.QueryRow(ctx,`SELECT eligibility_evidence FROM dispatch_round_candidate_evidence WHERE round_id=$1 AND provider_id=$2`,sequentialOffers[0].RoundID,providerA.ID).Scan(&rankingEvidenceRaw);err!=nil { t.Fatal(err) }
	var rankingEvidence map[string]any
	if err=json.Unmarshal(rankingEvidenceRaw,&rankingEvidence);err!=nil { t.Fatal(err) }
	fairnessEvidence,fairnessOK:=rankingEvidence["fairness"].(map[string]any)
	rankingVersion,versionOK:=rankingEvidence["ranking_version"].(float64)
	bookingCount,bookingCountOK:=fairnessEvidence["booking_count"].(float64)
	if rankingEvidence["ranking_policy_version"]!=dispatchRankingPolicyVersion ||
		rankingEvidence["ranking_config_id"]!=rankingConfig.ID ||
		!versionOK || rankingVersion!=1 || !fairnessOK || !bookingCountOK || bookingCount<=0 {
		t.Fatalf("candidate evidence must pin the versioned fairness policy and source inputs: %#v",rankingEvidence)
	}
	var pinnedConfigID string
	var pinnedVersion int
	if err=pool.QueryRow(ctx,`SELECT ranking_config_id,ranking_version FROM dispatch_rounds WHERE id=$1`,sequentialOffers[0].RoundID).Scan(&pinnedConfigID,&pinnedVersion);err!=nil || pinnedConfigID!=rankingConfig.ID || pinnedVersion!=1 {
		t.Fatalf("dispatch round must pin the exact ranking version: id=%q version=%d err=%v",pinnedConfigID,pinnedVersion,err)
	}
	if err=pool.QueryRow(ctx,`SELECT ranking_config_id,ranking_version FROM dispatch_round_candidate_evidence WHERE round_id=$1 AND provider_id=$2`,sequentialOffers[0].RoundID,providerA.ID).Scan(&pinnedConfigID,&pinnedVersion);err!=nil || pinnedConfigID!=rankingConfig.ID || pinnedVersion!=1 {
		t.Fatalf("candidate evidence row must pin the exact ranking version: id=%q version=%d err=%v",pinnedConfigID,pinnedVersion,err)
	}
	rankingConfigV2,err:=store.SetDispatchRankingConfig(ctx,operator,DispatchRankingConfigInput{
		MarketCode:"OM",CategoryID:category.ID,SkillFitWeightBps:0,AvailabilityWeightBps:1000,FairnessWeightBps:9000,
		FairnessLookbackDays:30,ExposureWindowDays:30,StarvationDays:60,MaxOffersPerProvider:10,MaxBookingsPerProvider:10,
		MaxConcentrationBps:1,ExplorationRateBps:10000,MaxExplorationCandidates:1,AvailabilityMaxSlackMinutes:60,
	})
	if err!=nil || rankingConfigV2.Version!=2 || rankingConfigV2.Status!="active" { t.Fatalf("replace ranking policy with immutable v2: %#v %v",rankingConfigV2,err) }
	explorationOrder,explorationCreated,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-exploration-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(11*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !explorationCreated { t.Fatalf("create exploration order: %#v %v",explorationOrder,err) }
	explorationCandidates,err:=store.FindDispatchCandidatesForOrder(ctx,operator,explorationOrder.ID,time.Time{},time.Time{})
	if err!=nil || len(explorationCandidates)!=2 { t.Fatalf("resolve exploration candidates: %#v %v",explorationCandidates,err) }
	explorationSelected,concentrationPenalized:=0,0
	for _,candidate:=range explorationCandidates {
		if candidate.ExplorationSelected { explorationSelected++ }
		explorationEvidence,explorationOK:=candidate.RankingEvidence["exploration"].(map[string]any)
		if !explorationOK || explorationEvidence["available"]!=true { t.Fatalf("complete exposure history must permit exploration: %#v",candidate.RankingEvidence) }
		fairness,ok:=candidate.RankingEvidence["fairness"].(map[string]any)
		if !ok { t.Fatalf("exploration candidate fairness evidence missing: %#v",candidate.RankingEvidence) }
		historyComplete,_:=fairness["exposure_history_complete"].(bool)
		concentration,concentrationOK:=fairness["concentration_bps"].(int)
		fairnessScore,scoreOK:=fairness["value_bps"].(int)
		if historyComplete && concentrationOK && scoreOK && concentration>1 {
			if fairnessScore!=0 { t.Fatalf("provider above configured concentration cap must receive zero fairness score: %#v",fairness) }
			concentrationPenalized++
		}
	}
	if explorationSelected!=1 { t.Fatalf("exploration must remain bounded to one candidate, selected=%d",explorationSelected) }
	if concentrationPenalized==0 { t.Fatal("skewed offer exposure did not exercise the concentration guardrail") }

	// A last offer outside the 30-day exposure-count window still participates in
	// the independently configured 60-day starvation window.
	providerC:=createProvider(proC,"Starvation History Provider")
	if _,err=store.SetProviderAvailability(ctx,proC,providerC.ID,"available",base.Add(-time.Hour),base.Add(24*time.Hour),loc.String());err!=nil { t.Fatal(err) }
	starvationOrder,starvationOrderCreated,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-starvation-history-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(13*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !starvationOrderCreated { t.Fatalf("create starvation history order: %#v %v",starvationOrder,err) }
	historyNow:=time.Now().UTC()
	lastOfferAt:=historyNow.Add(-45*24*time.Hour)
	historyRoundID,err:=newID();if err!=nil { t.Fatal(err) }
	historyOfferID,err:=newID();if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id) VALUES($1,$2,1,1,1,$3,$4)`,historyRoundID,starvationOrder.ID,historyNow.Add(time.Hour),operator.SubjectID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,decided_at,offered_at) VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat','accepted',$7,$8,$9)`,historyOfferID,historyRoundID,starvationOrder.ID,providerC.ID,base.Add(12*time.Hour),base.Add(14*time.Hour),historyNow.Add(time.Hour),historyNow.Add(time.Minute),lastOfferAt);err!=nil { t.Fatal(err) }
	historyCandidates,err:=store.FindDispatchCandidatesForOrder(ctx,operator,starvationOrder.ID,time.Time{},time.Time{})
	if err!=nil { t.Fatal(err) }
	var historyCandidate *DispatchCandidate
	for i:=range historyCandidates { if historyCandidates[i].ProviderID==providerC.ID { historyCandidate=&historyCandidates[i];break } }
	if historyCandidate==nil || historyCandidate.LastOfferAt==nil || historyCandidate.StarvationPriority {
		t.Fatalf("an offer 45 days ago must not imply starvation under a 60-day threshold: %#v",historyCandidate)
	}
	if age:=historyNow.Sub(*historyCandidate.LastOfferAt);age<44*24*time.Hour || age>46*24*time.Hour {
		t.Fatalf("starvation history query must retain the 45-day offer outside the 30-day exposure-count window: age=%s candidate=%#v",age,historyCandidate)
	}

	// Unknown legacy exposure disables exposure-dependent concentration, starvation,
	// and exploration inference rather than treating missing history as zero.
	legacyRoundID,err:=newID();if err!=nil { t.Fatal(err) }
	legacyOfferID,err:=newID();if err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id,created_at) VALUES($1,$2,1,1,1,now()-interval '1 minute',$3,now()-interval '45 days')`,legacyRoundID,explorationOrder.ID,operator.SubjectID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at,status,strategy_position,decided_at,created_at) VALUES($1,$2,$3,$4,$5,$6,'Asia/Muscat',now()-interval '1 minute','expired',1,now(),now()-interval '45 days')`,legacyOfferID,legacyRoundID,explorationOrder.ID,providerNoMarketMembership.ID,base.Add(11*time.Hour),base.Add(12*time.Hour));err!=nil { t.Fatal(err) }
	unknownHistoryTx,err:=pool.Begin(ctx);if err!=nil { t.Fatal(err) }
	unknownHistory,unknownHistoryErr:=rankDispatchCandidatesTx(ctx,unknownHistoryTx,"unknown-history-regression",operator.TenantID,"OM",category.ID,base.Add(11*time.Hour),base.Add(12*time.Hour),[]DispatchCandidate{{ProviderID:providerNoMarketMembership.ID}},&rankingConfigV2)
	_ = unknownHistoryTx.Rollback(ctx)
	if unknownHistoryErr!=nil || len(unknownHistory)!=1 || unknownHistory[0].StarvationPriority || unknownHistory[0].ExplorationSelected { t.Fatalf("unknown legacy exposure must disable starvation and exploration inference: %#v %v",unknownHistory,unknownHistoryErr) }
	unknownFairness,ok:=unknownHistory[0].RankingEvidence["fairness"].(map[string]any)
	if !ok || unknownFairness["exposure_history_complete"]!=false || unknownFairness["starvation_history_complete"]!=false || unknownFairness["starvation_priority"]!=false || unknownFairness["exposure_missing_reason"]!="legacy_expired_or_superseded_offer_exposure_unknown" { t.Fatalf("unknown-history evidence must disclose the exact missing source: %#v",unknownHistory[0].RankingEvidence) }
	unknownExploration,ok:=unknownHistory[0].RankingEvidence["exploration"].(map[string]any)
	if !ok || unknownExploration["available"]!=false || unknownExploration["selected"]!=false || unknownExploration["missing_reason"]!="legacy_exposure_history_incomplete" { t.Fatalf("unknown exposure history must disable exploration and explain why: %#v",unknownHistory[0].RankingEvidence) }
	type rankingUpdateResult struct { config DispatchRankingConfig; err error }
	updates:=make(chan rankingUpdateResult,2)
	inputs:=[]DispatchRankingConfigInput{
		{MarketCode:"OM",CategoryID:category.ID,SkillFitWeightBps:0,AvailabilityWeightBps:0,FairnessWeightBps:10000,FairnessLookbackDays:30,ExposureWindowDays:30,StarvationDays:14,MaxOffersPerProvider:10,MaxBookingsPerProvider:10,MaxConcentrationBps:8000,AvailabilityMaxSlackMinutes:60},
		{MarketCode:"OM",CategoryID:category.ID,SkillFitWeightBps:0,AvailabilityWeightBps:2000,FairnessWeightBps:8000,FairnessLookbackDays:30,ExposureWindowDays:30,StarvationDays:14,MaxOffersPerProvider:10,MaxBookingsPerProvider:10,MaxConcentrationBps:8000,AvailabilityMaxSlackMinutes:60},
	}
	var rankingWG sync.WaitGroup
	for _,input:=range inputs { input:=input; rankingWG.Add(1); go func(){ defer rankingWG.Done(); config,updateErr:=store.SetDispatchRankingConfig(ctx,operator,input); updates<-rankingUpdateResult{config:config,err:updateErr} }() }
	rankingWG.Wait(); close(updates)
	versions:=map[int]bool{}
	for result:=range updates { if result.err!=nil { t.Fatalf("concurrent ranking policy replacement: %v",result.err) }; versions[result.config.Version]=true }
	if !versions[3] || !versions[4] || len(versions)!=2 { t.Fatalf("concurrent policy updates must serialize to versions 3 and 4: %#v",versions) }
	activeRanking,err:=store.GetActiveDispatchRankingConfig(ctx,operator,"OM",category.ID)
	if err!=nil || activeRanking.Version!=4 { t.Fatalf("active policy must be the final serialized version: %#v %v",activeRanking,err) }
	var rankingAuditCount,rankingEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_ranking_config_audit WHERE tenant_id=$1`,operator.TenantID).Scan(&rankingAuditCount);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE payload->>'tenant_id'=$1 AND event_type='dispatch.ranking_config_changed'`,operator.TenantID).Scan(&rankingEvents);err!=nil { t.Fatal(err) }
	if rankingAuditCount!=7 || rankingEvents!=4 { t.Fatalf("ranking audit/outbox provenance mismatch: audit=%d events=%d",rankingAuditCount,rankingEvents) }
	if _,mutationErr:=pool.Exec(ctx,`UPDATE dispatch_ranking_config_audit SET action='tampered' WHERE tenant_id=$1`,operator.TenantID);mutationErr==nil { t.Fatal("ranking audit accepted UPDATE") }
	if _,mutationErr:=pool.Exec(ctx,`DELETE FROM dispatch_ranking_config_audit WHERE tenant_id=$1`,operator.TenantID);mutationErr==nil { t.Fatal("ranking audit accepted DELETE") }
	if _,mutationErr:=pool.Exec(ctx,`TRUNCATE dispatch_ranking_config_audit`);mutationErr==nil { t.Fatal("ranking audit accepted TRUNCATE") }
	if _,mutationErr:=pool.Exec(ctx,`UPDATE dispatch_ranking_configs SET fairness_weight_bps=1 WHERE id=$1`,rankingConfig.ID);mutationErr==nil { t.Fatal("ranking config accepted an in-place weight mutation") }
	if _,mutationErr:=pool.Exec(ctx,`DELETE FROM dispatch_ranking_configs WHERE id=$1`,rankingConfig.ID);mutationErr==nil { t.Fatal("ranking config accepted DELETE") }
	if err=pool.QueryRow(ctx,`SELECT ranking_config_id,ranking_version FROM dispatch_rounds WHERE id=$1`,sequentialOffers[0].RoundID).Scan(&pinnedConfigID,&pinnedVersion);err!=nil || pinnedConfigID!=rankingConfig.ID || pinnedVersion!=1 {
		t.Fatalf("later policy changes must not rewrite historical round pins: id=%q version=%d err=%v",pinnedConfigID,pinnedVersion,err)
	}
	if err=pool.QueryRow(ctx,`SELECT ranking_config_id,ranking_version FROM dispatch_round_candidate_evidence WHERE round_id=$1 AND provider_id=$2`,sequentialOffers[0].RoundID,providerA.ID).Scan(&pinnedConfigID,&pinnedVersion);err!=nil || pinnedConfigID!=rankingConfig.ID || pinnedVersion!=1 {
		t.Fatalf("later policy changes must not rewrite candidate evidence pins: id=%q version=%d err=%v",pinnedConfigID,pinnedVersion,err)
	}
	if sequentialOffers[0].Status!="offered" || sequentialOffers[1].Status!="pending" {
		t.Fatalf("sequential strategy must expose only its first offer: statuses=%q,%q",sequentialOffers[0].Status,sequentialOffers[1].Status)
	}
	var queuedNotificationCount int
	if err=pool.QueryRow(ctx,`
		SELECT count(*) FROM outbox_events
		WHERE event_type='notification.requested' AND payload->'data'->>'recipient_id'=$1
		  AND payload->'data'->'payload'->>'order_id'=$2
	`,map[string]Actor{providerA.ID:proA,providerB.ID:proB}[sequentialOffers[1].ProviderID].SubjectID,sequentialOrder.ID).Scan(&queuedNotificationCount);err!=nil || queuedNotificationCount!=0 {
		t.Fatalf("pending sequential candidate must not be notified before activation: count=%d err=%v",queuedNotificationCount,err)
	}
	providerActors:=map[string]Actor{providerA.ID:proA,providerB.ID:proB}
	if err=store.DeclineDispatchOffer(ctx,providerActors[sequentialOffers[0].ProviderID],sequentialOffers[0].ID);err!=nil {
		t.Fatalf("decline first sequential offer: %v",err)
	}
	var firstSequentialStatus,secondSequentialStatus string
	if err=pool.QueryRow(ctx,`SELECT status FROM dispatch_offers WHERE id=$1`,sequentialOffers[0].ID).Scan(&firstSequentialStatus);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT status FROM dispatch_offers WHERE id=$1`,sequentialOffers[1].ID).Scan(&secondSequentialStatus);err!=nil { t.Fatal(err) }
	if firstSequentialStatus!="declined" || secondSequentialStatus!="offered" {
		t.Fatalf("decline must atomically advance to the next eligible candidate: statuses=%q,%q",firstSequentialStatus,secondSequentialStatus)
	}
	sequentialAssignment,err:=store.AcceptDispatchOffer(ctx,providerActors[sequentialOffers[1].ProviderID],sequentialOffers[1].ID)
	if err!=nil || sequentialAssignment.ProviderID!=sequentialOffers[1].ProviderID {
		t.Fatalf("second sequential provider must be able to accept after activation: %#v %v",sequentialAssignment,err)
	}

	// Customer-choice strategy exposes pending choices only to the order owner.
	customerChoiceConfig,err:=store.SetDispatchStrategyConfig(ctx,operator,DispatchStrategyConfigInput{
		MarketCode:"OM",CategoryID:category.ID,StrategyType:DispatchStrategyCustomerChoice,
		FanoutLimit:2,OfferTTLSeconds:300,CustomerChoiceTTLSeconds:600,
	})
	if err!=nil || customerChoiceConfig.Version!=4 { t.Fatalf("publish customer-choice strategy v4: %#v %v",customerChoiceConfig,err) }
	customerChoiceOrder,choiceOrderCreated,err:=store.CreateScheduledOrder(ctx,customer,"dispatch-customer-choice-"+fmt.Sprint(time.Now().UnixNano()),menu.ID,base.Add(10*time.Hour),"OM","muscat-region","muscat-city","al-khuwair")
	if err!=nil || !choiceOrderCreated { t.Fatalf("create customer-choice order: %#v %v",customerChoiceOrder,err) }
	customerChoiceOffers,err:=store.CreateDispatchOffers(ctx,operator,customerChoiceOrder.ID,providerIDs,2,time.Now().UTC().Add(10*time.Minute))
	if err!=nil || len(customerChoiceOffers)!=2 { t.Fatalf("create customer-choice candidates: %#v %v",customerChoiceOffers,err) }
	if customerChoiceOffers[0].Status!="pending" || customerChoiceOffers[1].Status!="pending" {
		t.Fatalf("customer-choice candidates must remain pending until customer selection: %q,%q",customerChoiceOffers[0].Status,customerChoiceOffers[1].Status)
	}
	choices,err:=store.ListCustomerDispatchChoices(ctx,customer,customerChoiceOrder.ID)
	if err!=nil || len(choices)!=2 { t.Fatalf("order owner must see both customer-choice candidates: %#v %v",choices,err) }
	type customerChoiceResult struct { offer DispatchOffer; err error }
	choiceResults:=make(chan customerChoiceResult,len(choices))
	var choiceWG sync.WaitGroup
	for _,choice:=range choices {
		choice:=choice
		choiceWG.Add(1)
		go func() {
			defer choiceWG.Done()
			selected,selectErr:=store.SelectCustomerDispatchChoice(ctx,customer,customerChoiceOrder.ID,choice.ProviderID)
			choiceResults<-customerChoiceResult{offer:selected,err:selectErr}
		}()
	}
	choiceWG.Wait()
	close(choiceResults)
	choiceWins:=0
	var selectedOffer DispatchOffer
	for result:=range choiceResults {
		if result.err==nil {
			choiceWins++
			selectedOffer=result.offer
			continue
		}
		if !errors.Is(result.err,ErrDispatchChoiceAlreadySelected) && !errors.Is(result.err,ErrDispatchChoiceUnavailable) {
			t.Fatalf("unexpected concurrent customer-choice result: %v",result.err)
		}
	}
	selectedProviderID:=selectedOffer.ProviderID
	if choiceWins!=1 || selectedOffer.Status!="offered" || selectedProviderID=="" {
		t.Fatalf("concurrent customer choice must activate exactly one provider: wins=%d offer=%#v",choiceWins,selectedOffer)
	}
	if _,err=store.ListCustomerDispatchChoices(ctx,customer,customerChoiceOrder.ID);!errors.Is(err,ErrDispatchChoiceAlreadySelected) {
		t.Fatalf("customer choice must be immutable after selection: %v",err)
	}
	var selectedRows,offeredChoices,supersededChoices int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_round_customer_selections WHERE order_id=$1`,customerChoiceOrder.ID).Scan(&selectedRows);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_offers WHERE order_id=$1 AND status='offered'`,customerChoiceOrder.ID).Scan(&offeredChoices);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM dispatch_offers WHERE order_id=$1 AND status='superseded'`,customerChoiceOrder.ID).Scan(&supersededChoices);err!=nil { t.Fatal(err) }
	if selectedRows!=1 || offeredChoices!=1 || supersededChoices!=1 {
		t.Fatalf("customer choice must create one immutable selection and one active offer: selections=%d offered=%d superseded=%d",selectedRows,offeredChoices,supersededChoices)
	}
	customerChoiceAssignment,err:=store.AcceptDispatchOffer(ctx,providerActors[selectedProviderID],selectedOffer.ID)
	if err!=nil || customerChoiceAssignment.ProviderID!=selectedProviderID {
		t.Fatalf("selected customer-choice provider must accept the activated offer: %#v %v",customerChoiceAssignment,err)
	}
}
