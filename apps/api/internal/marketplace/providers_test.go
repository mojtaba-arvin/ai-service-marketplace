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

func TestProviderEligibilityPostgres(t *testing.T) {
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
	defer cancel()
	pool,err:=pgxpool.New(ctx,dsn)
	if err!=nil { t.Fatal(err) }
	defer pool.Close()
	for _,name:=range []string{"001_walking_skeleton.sql","002_identity.sql","003_sessions.sql","004_catalog.sql","005_pricing.sql","006_provider_eligibility.sql","007_market_config.sql","019_outbox_delivery.sql","022_identity_memberships.sql","025_auth_devices.sql","052_identity_membership_lifecycle.sql","072_provider_market_memberships.sql","073_provider_service_area_lifecycle.sql","076_provider_lifecycle_traffic_class.sql"} {
		migration,readErr:=os.ReadFile(filepath.Join("..","..","migrations",name))
		if readErr!=nil { t.Fatal(readErr) }
		if _,err=execMigrationScript(ctx, pool, migration); err!=nil { t.Fatalf("apply %s: %v",name,err) }
	}
	store:=&Store{DB:pool}
	marketCode:=unusedProviderMarketCode(t,ctx,pool)
	writeProviderServiceAreaCatalog(t,marketCode)
	category,err:=store.CreateCategory(ctx,nil,fmt.Sprintf("electrical-%d",time.Now().UnixNano()),"Electrical")
	if err!=nil { t.Fatal(err) }
	identityIDs:=make([]string,3)
	for i:=range identityIDs {
		identityIDs[i],err=newID()
		if err!=nil { t.Fatal(err) }
		phone:=fmt.Sprintf("+1996%011d",(time.Now().UnixNano()+int64(i))%100_000_000_000)
		if _,err=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,identityIDs[i],phone); err!=nil { t.Fatal(err) }
	}
	professional1:=Actor{SubjectID:identityIDs[0],TenantID:"market-a",Role:RoleProfessional}
	professional2:=Actor{SubjectID:identityIDs[1],TenantID:"market-a",Role:RoleProfessional}
	operator:=Actor{SubjectID:identityIDs[2],TenantID:"market-a",Role:RoleOperator}
	if err=ensureTestOperatorGrants(ctx,pool,operator,ActionProviderVerify); err!=nil { t.Fatal(err) }
	marketOperator:=Actor{SubjectID:identityIDs[2],TenantID:platformTenantID,Role:RoleOperator}
	if err=ensureTestOperatorGrants(ctx,pool,marketOperator,ActionMarketConfigure); err!=nil { t.Fatal(err) }
	provider1,err:=store.CreateProviderProfile(ctx,professional1,"Verified electrician")
	if err!=nil { t.Fatal(err) }
	provider2,err:=store.CreateProviderProfile(ctx,professional2,"Unverified electrician")
	if err!=nil { t.Fatal(err) }
	for _,provider:=range []struct{actor Actor;id string}{{professional1,provider1.ID},{professional2,provider2.ID}} {
		if err=store.AddProviderSkill(ctx,provider.actor,provider.id,category.ID); err!=nil { t.Fatal(err) }
		enrollProviderMarketForTest(t,ctx,pool,store,provider.actor,marketCode)
		if err=store.AddProviderServiceArea(ctx,provider.actor,provider.id,marketCode,"muscat-region","muscat-city","al-khuwair"); err!=nil { t.Fatal(err) }
	}
	var legacyMarketClass string
if err=pool.QueryRow(ctx,`SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1`,marketCode).Scan(&legacyMarketClass);err!=nil { t.Fatal(err) }
if legacyMarketClass!="" { t.Fatalf("legacy provider market unexpectedly has traffic class %q before platform configuration",legacyMarketClass) }
if err=store.VerifyProviderProfile(ctx,Actor{SubjectID:identityIDs[2],TenantID:"market-b",Role:RoleOperator},provider1.ID); !errors.Is(err,ErrForbidden) {
		t.Fatalf("cross-tenant operator must not verify profile: %v",err)
	}
	if err=store.VerifyProviderProfile(ctx,operator,provider1.ID); err!=nil { t.Fatal(err) }
	if err=store.VerifyProviderSkill(ctx,operator,provider1.ID,category.ID); err!=nil { t.Fatal(err) }
	if err=store.SetProviderActive(ctx,operator,provider1.ID,true); err!=nil { t.Fatal(err) }
	if err=store.SetMarketTrafficClass(ctx,marketOperator,marketCode,TrafficClassProduction); err!=nil { t.Fatalf("classify legacy market and seed current provider state: %v",err) }
	if err=store.VerifyProviderProfile(ctx,operator,provider1.ID);err!=nil { t.Fatal(err) }
	if err=store.SetProviderActive(ctx,operator,provider1.ID,true);err!=nil { t.Fatal(err) }
	var verifiedEvents,activatedEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.verified' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&verifiedEvents);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.activated' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&activatedEvents);err!=nil { t.Fatal(err) }
	if verifiedEvents!=1 || activatedEvents!=1 { t.Fatalf("idempotent provider transitions emitted verified=%d activated=%d events; want one each",verifiedEvents,activatedEvents) }
	var eventTenant,eventMarket,eventTraffic string
	if err=pool.QueryRow(ctx,`SELECT payload->>'tenant_id',payload->'metadata'->>'market_code',payload->'metadata'->>'traffic_class' FROM outbox_events WHERE event_type='provider.verified' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&eventTenant,&eventMarket,&eventTraffic);err!=nil { t.Fatal(err) }
	if eventTenant!=professional1.TenantID || eventMarket!=marketCode || eventTraffic!="production" { t.Fatalf("provider event dimensions = %q/%q/%q",eventTenant,eventMarket,eventTraffic) }
	var membershipVersion int
	if err=pool.QueryRow(ctx,`SELECT version FROM provider_market_memberships WHERE provider_id=$1 AND tenant_id=$2 AND market_code=$3`,provider1.ID,professional1.TenantID,marketCode).Scan(&membershipVersion);err!=nil { t.Fatal(err) }
	if _,err=store.DeactivateProviderMarketMembership(ctx,professional1,marketCode,membershipVersion);err!=nil { t.Fatal(err) }
	if _,_,err=store.SetProviderMarketMembership(ctx,professional1,marketCode);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.verified' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&verifiedEvents);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.activated' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&activatedEvents);err!=nil { t.Fatal(err) }
	var deactivatedEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.deactivated' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&deactivatedEvents);err!=nil { t.Fatal(err) }
	if verifiedEvents!=2 || activatedEvents!=2 || deactivatedEvents!=1 { t.Fatalf("market membership lifecycle counts verified=%d activated=%d deactivated=%d",verifiedEvents,activatedEvents,deactivatedEvents) }
	secondMarketCode:=unusedProviderMarketCode(t,ctx,pool)
	enrollProviderMarketForTest(t,ctx,pool,store,professional1,secondMarketCode)
	if err=store.SetMarketTrafficClass(ctx,marketOperator,secondMarketCode,TrafficClassDemo); err!=nil { t.Fatalf("classify second market: %v",err) }
	if err=store.SetProviderActive(ctx,operator,provider1.ID,false); err!=nil { t.Fatalf("global provider deactivation: %v",err) }
	if err=store.SetProviderActive(ctx,operator,provider1.ID,true); err!=nil { t.Fatalf("global provider reactivation: %v",err) }
	for _,market:=range []struct{code,traffic string;deactivated,activated int}{{marketCode,TrafficClassProduction,2,3},{secondMarketCode,TrafficClassDemo,1,2}} {
		var deactivated,activated int
		if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.deactivated' AND payload->'data'->>'provider_id'=$1 AND payload->'metadata'->>'market_code'=$2 AND payload->'metadata'->>'traffic_class'=$3`,provider1.ID,market.code,market.traffic).Scan(&deactivated);err!=nil { t.Fatal(err) }
		if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.activated' AND payload->'data'->>'provider_id'=$1 AND payload->'metadata'->>'market_code'=$2 AND payload->'metadata'->>'traffic_class'=$3`,provider1.ID,market.code,market.traffic).Scan(&activated);err!=nil { t.Fatal(err) }
		if deactivated!=market.deactivated || activated!=market.activated { t.Fatalf("market %s lifecycle counts deactivated=%d activated=%d; want %d/%d",market.code,deactivated,activated,market.deactivated,market.activated) }
	}
	if _,err=pool.Exec(ctx,`CREATE OR REPLACE FUNCTION test_fail_provider_revocation_outbox() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_type='provider.revoked' THEN RAISE EXCEPTION 'injected provider outbox failure'; END IF; RETURN NEW; END $$`);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`DROP TRIGGER IF EXISTS test_fail_provider_revocation_outbox ON outbox_events`);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`CREATE TRIGGER test_fail_provider_revocation_outbox BEFORE INSERT ON outbox_events FOR EACH ROW EXECUTE FUNCTION test_fail_provider_revocation_outbox()`);err!=nil { t.Fatal(err) }
	if err=store.RevokeProviderVerification(ctx,operator,provider1.ID);err==nil { t.Fatal("outbox failure must abort provider verification revocation") }
	if _,err=pool.Exec(ctx,`DROP TRIGGER test_fail_provider_revocation_outbox ON outbox_events`);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`DROP FUNCTION test_fail_provider_revocation_outbox()`);err!=nil { t.Fatal(err) }
	var remainsVerified bool
	if err=pool.QueryRow(ctx,`SELECT verified_at IS NOT NULL FROM provider_profiles WHERE id=$1`,provider1.ID).Scan(&remainsVerified);err!=nil || !remainsVerified { t.Fatalf("provider state changed despite outbox rollback: verified=%v err=%v",remainsVerified,err) }
	if err=store.RevokeProviderVerification(ctx,operator,provider1.ID);err!=nil { t.Fatal(err) }
	var revokedEvents int
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.revoked' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&revokedEvents);err!=nil { t.Fatal(err) }
	if revokedEvents!=2 { t.Fatalf("revocation events=%d; want one per active market membership (2)",revokedEvents) }
	if err=store.VerifyProviderProfile(ctx,operator,provider1.ID);err!=nil { t.Fatal(err) }
	if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE event_type='provider.verified' AND payload->'data'->>'provider_id'=$1`,provider1.ID).Scan(&verifiedEvents);err!=nil { t.Fatal(err) }
	if verifiedEvents!=5 { t.Fatalf("re-verification events=%d; want five total including market classification and membership reactivation",verifiedEvents) }
	if err=store.SetProviderActive(ctx,operator,provider2.ID,true); !errors.Is(err,ErrProviderNotEligible) {
		t.Fatalf("unverified provider must not activate: %v",err)
	}
	candidates,err:=store.FindEligibleProviders(ctx,category.ID,marketCode,"muscat-region","muscat-city","al-khuwair")
	if err!=nil { t.Fatal(err) }
	if len(candidates)!=1 || candidates[0].ProviderID!=provider1.ID {
		t.Fatalf("expected only verified eligible provider, got %#v",candidates)
	}
	wrongArea,err:=store.FindEligibleProviders(ctx,category.ID,marketCode,"other-region","other-city","other-area")
	if err!=nil || len(wrongArea)!=0 { t.Fatalf("wrong area must return no providers: %#v %v",wrongArea,err) }
	if err=store.SetCategoryEnabled(ctx,category.ID,false); err!=nil { t.Fatal(err) }
	candidates,err=store.FindEligibleProviders(ctx,category.ID,marketCode,"muscat-region","muscat-city","al-khuwair")
	if err!=nil || len(candidates)!=0 { t.Fatalf("disabled category must return no candidates: %#v %v",candidates,err) }
}
