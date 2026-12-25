package marketplace

import (
    "context"
    "errors"
    "fmt"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "testing"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

var providerMarketTestSessionPepper = []byte("0123456789abcdef0123456789abcdef")

func openProviderMarketTestDB(t *testing.T) (*pgxpool.Pool,context.Context) {
    t.Helper()
    dsn := os.Getenv("TEST_DATABASE_URL")
    if dsn == "" {
        t.Skip("TEST_DATABASE_URL is not configured")
    }
    ctx,cancel := context.WithTimeout(context.Background(),90*time.Second)
    t.Cleanup(cancel)
    adminPool,err := pgxpool.New(ctx,dsn)
    if err != nil {
        t.Fatal(err)
    }
    schemaID,err := newID()
    if err != nil {
        adminPool.Close()
        t.Fatal(err)
    }
    schemaName := "provider_market_test_" + strings.ReplaceAll(schemaID,"-","")
    if _,err = adminPool.Exec(ctx,"CREATE SCHEMA "+schemaName); err != nil {
        adminPool.Close()
        t.Fatal(err)
    }
    config,err := pgxpool.ParseConfig(dsn)
    if err != nil {
        _,_ = adminPool.Exec(ctx,"DROP SCHEMA "+schemaName+" CASCADE")
        adminPool.Close()
        t.Fatal(err)
    }
    if config.ConnConfig.RuntimeParams == nil {
        config.ConnConfig.RuntimeParams = map[string]string{}
    }
    config.ConnConfig.RuntimeParams["search_path"] = schemaName + ",public"
    pool,err := pgxpool.NewWithConfig(ctx,config)
    if err != nil {
        _,_ = adminPool.Exec(ctx,"DROP SCHEMA "+schemaName+" CASCADE")
        adminPool.Close()
        t.Fatal(err)
    }
    t.Cleanup(func() {
        pool.Close()
        cleanupCtx,cleanupCancel := context.WithTimeout(context.Background(),15*time.Second)
        defer cleanupCancel()
        _,_ = adminPool.Exec(cleanupCtx,"DROP SCHEMA "+schemaName+" CASCADE")
        adminPool.Close()
    })
    migrations := []string{
        "001_walking_skeleton.sql",
        "002_identity.sql",
        "003_sessions.sql",
        "004_catalog.sql",
        "005_pricing.sql",
        "006_provider_eligibility.sql",
        "007_market_config.sql",
        "019_outbox_delivery.sql",
        "022_identity_memberships.sql",
        "025_auth_devices.sql",
        "052_identity_membership_lifecycle.sql",
        "072_provider_market_memberships.sql",
        "076_provider_lifecycle_traffic_class.sql",
    }
    for _,name := range migrations {
        raw,readErr := os.ReadFile(filepath.Join("..","..","migrations",name))
        if readErr != nil {
            t.Fatal(readErr)
        }
        if _,err = execMigrationScript(ctx,pool,raw); err != nil {
            t.Fatalf("apply %s: %v",name,err)
        }
    }
    return pool,ctx
}

func createProviderMarketTestActor(t *testing.T, ctx context.Context, pool *pgxpool.Pool, store *Store, tenantID, phonePrefix, displayName string) (Actor,string,ProviderProfile) {
    t.Helper()
    suffix := fmt.Sprintf("%010d",time.Now().UnixNano()%10000000000)
    phone := phonePrefix + suffix
    identityID,err := newID()
    if err != nil {
        t.Fatal(err)
    }
    if _,err = pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,identityID,phone); err != nil {
        t.Fatal(err)
    }
    actor := Actor{SubjectID:identityID,TenantID:tenantID,Role:RoleProfessional}
    if err = store.EnsureIdentityMembership(ctx,identityID,tenantID,RoleProfessional); err != nil {
        t.Fatal(err)
    }
    profile,err := store.CreateProviderProfile(ctx,actor,displayName)
    if err != nil {
        t.Fatal(err)
    }
    if _,err = store.ResolveActor(ctx,identityID,tenantID,RoleProfessional); err != nil {
        t.Fatalf("professional membership is not active after provisioning: %v",err)
    }
    session,err := store.IssueSession(ctx,VerifiedIdentity{phone:phone},providerMarketTestSessionPepper,15*time.Minute,24*time.Hour)
    if err != nil {
        t.Fatal(err)
    }
    principal,err := store.AuthenticateAccessToken(ctx,session.AccessToken,providerMarketTestSessionPepper)
    if err != nil || principal.IdentityID != identityID {
        t.Fatalf("issued session did not authenticate the expected identity: principal=%#v err=%v",principal,err)
    }
    if _,err = store.ResolveActor(ctx,principal.IdentityID,tenantID,RoleProfessional); err != nil {
        t.Fatalf("authenticated professional membership cannot be resolved: %v",err)
    }
    return actor,session.AccessToken,profile
}

func unusedProviderMarketCode(t *testing.T, ctx context.Context, pool *pgxpool.Pool) string {
    t.Helper()
    start := int(time.Now().UnixNano()%676)
    for offset:=0;offset<676;offset++ {
        value := (start+offset)%676
        code := string([]byte{byte('A'+value/26),byte('A'+value%26)})
        var exists bool
        if err := pool.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM markets WHERE code=$1)`,code).Scan(&exists); err != nil {
            t.Fatal(err)
        }
        if !exists {
            return code
        }
    }
    t.Fatal("no unused two-letter market code available")
    return ""
}

func createProviderMarketTestMarket(t *testing.T, ctx context.Context, pool *pgxpool.Pool, enabled bool) string {
    t.Helper()
    code := unusedProviderMarketCode(t,ctx,pool)
    _,err := pool.Exec(ctx,`
        INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled,traffic_class)
        VALUES($1,'en','USD','UTC','provider-market-test-1',$2,'test')
    `,code,enabled)
    if err != nil {
        t.Fatalf("insert test market %s: %v",code,err)
    }
    return code
}

func countProviderMarketAudit(t *testing.T, ctx context.Context, pool *pgxpool.Pool, membershipID string) int {
    t.Helper()
    var count int
    if err := pool.QueryRow(ctx,`SELECT count(*) FROM provider_market_membership_audit WHERE membership_id=$1`,membershipID).Scan(&count); err != nil {
        t.Fatal(err)
    }
    return count
}

func TestProviderMarketMembershipPostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    store := &Store{DB:pool}
    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "provider-market-test-" + suffix
    actor,_,profile := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1997","Market owner")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)

    first,created,err := store.SetProviderMarketMembership(ctx,actor,strings.ToLower(marketCode))
    if err != nil || !created || !first.Active || !first.MarketEnabled || first.Version != 1 || first.ProviderID != profile.ID {
        t.Fatalf("initial enrollment = %#v, created=%v, err=%v",first,created,err)
    }
    replay,created,err := store.SetProviderMarketMembership(ctx,actor,marketCode)
    if err != nil || created || replay.ID != first.ID || replay.Version != 1 {
        t.Fatalf("idempotent enrollment = %#v, created=%v, err=%v",replay,created,err)
    }
    if count := countProviderMarketAudit(t,ctx,pool,first.ID); count != 1 {
        t.Fatalf("idempotent enrollment produced %d audit events; want 1",count)
    }
    if _,err = pool.Exec(ctx,`UPDATE markets SET enabled=false WHERE code=$1`,marketCode); err != nil {
        t.Fatal(err)
    }
    disabledReplay,created,err := store.SetProviderMarketMembership(ctx,actor,marketCode)
    if err != nil || created || disabledReplay.MarketEnabled || disabledReplay.Version != 1 {
        t.Fatalf("existing enrollment after market disable = %#v, created=%v, err=%v",disabledReplay,created,err)
    }
    if _,err = pool.Exec(ctx,`UPDATE markets SET enabled=true WHERE code=$1`,marketCode); err != nil {
        t.Fatal(err)
    }

    if _,err = store.DeactivateProviderMarketMembership(ctx,actor,marketCode,0); !errors.Is(err,ErrProviderMarketPreconditionRequired) {
        t.Fatalf("active deactivation without If-Match = %v; want precondition required",err)
    }
    if _,err = store.DeactivateProviderMarketMembership(ctx,actor,marketCode,99); !errors.Is(err,ErrProviderMarketVersionConflict) {
        t.Fatalf("stale deactivation = %v; want version conflict",err)
    }
    inactive,err := store.DeactivateProviderMarketMembership(ctx,actor,marketCode,1)
    if err != nil || inactive.Active || inactive.Version != 2 {
        t.Fatalf("deactivation = %#v, %v; want inactive version 2",inactive,err)
    }
    repeatedDelete,err := store.DeactivateProviderMarketMembership(ctx,actor,marketCode,0)
    if err != nil || repeatedDelete.Active || repeatedDelete.Version != 2 {
        t.Fatalf("idempotent repeated deactivation = %#v, %v",repeatedDelete,err)
    }
    reactivated,created,err := store.SetProviderMarketMembership(ctx,actor,marketCode)
    if err != nil || created || !reactivated.Active || reactivated.Version != 3 {
        t.Fatalf("reactivation = %#v, created=%v, err=%v",reactivated,created,err)
    }
    if count := countProviderMarketAudit(t,ctx,pool,first.ID); count != 3 {
        t.Fatalf("membership lifecycle has %d audit events; want 3",count)
    }

    var auditTenant,auditActor string
    if err = pool.QueryRow(ctx,`
        SELECT tenant_id,actor_identity_id FROM provider_market_membership_audit
        WHERE membership_id=$1 ORDER BY new_version LIMIT 1
    `,first.ID).Scan(&auditTenant,&auditActor); err != nil {
        t.Fatal(err)
    }
    if auditTenant != tenantID || auditActor != actor.SubjectID {
        t.Fatalf("audit attribution tenant=%q actor=%q; want %q/%q",auditTenant,auditActor,tenantID,actor.SubjectID)
    }

    var auditID string
    if err = pool.QueryRow(ctx,`SELECT id FROM provider_market_membership_audit WHERE membership_id=$1 ORDER BY new_version LIMIT 1`,first.ID).Scan(&auditID); err != nil {
        t.Fatal(err)
    }
    if _,err = pool.Exec(ctx,`UPDATE provider_market_membership_audit SET action='deactivated' WHERE id=$1`,auditID); err == nil {
        t.Fatal("audit UPDATE unexpectedly succeeded")
    }
    if _,err = pool.Exec(ctx,`DELETE FROM provider_market_membership_audit WHERE id=$1`,auditID); err == nil {
        t.Fatal("audit DELETE unexpectedly succeeded")
    }
    if _,err = pool.Exec(ctx,`TRUNCATE provider_market_membership_audit`); err == nil {
        t.Fatal("audit TRUNCATE unexpectedly succeeded")
    }
    if count := countProviderMarketAudit(t,ctx,pool,first.ID); count != 3 {
        t.Fatalf("append-only guard changed audit history; count=%d",count)
    }

    otherActor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1998","Concurrent market owner")
    const workers = 8
    type result struct {
        membership ProviderMarketMembership
        created bool
        err error
    }
    results := make(chan result,workers)
    var wait sync.WaitGroup
    for i:=0;i<workers;i++ {
        wait.Add(1)
        go func() {
            defer wait.Done()
            membership,created,callErr := store.SetProviderMarketMembership(ctx,otherActor,marketCode)
            results <- result{membership:membership,created:created,err:callErr}
        }()
    }
    wait.Wait()
    close(results)
    var concurrentID string
    createdCount := 0
    for item := range results {
        if item.err != nil {
            t.Fatalf("concurrent enrollment failed: %v",item.err)
        }
        if concurrentID == "" {
            concurrentID = item.membership.ID
        }
        if item.membership.ID != concurrentID || item.membership.Version != 1 || !item.membership.Active {
            t.Fatalf("concurrent enrollment returned inconsistent membership: %#v",item.membership)
        }
        if item.created {
            createdCount++
        }
    }
    if createdCount != 1 {
        t.Fatalf("concurrent enrollment created %d rows; want exactly 1",createdCount)
    }
    if count := countProviderMarketAudit(t,ctx,pool,concurrentID); count != 1 {
        t.Fatalf("concurrent enrollment produced %d audit events; want 1",count)
    }

    crossTenant := actor
    crossTenant.TenantID = "another-tenant"
    if _,err = store.ListProviderMarketMemberships(ctx,crossTenant); !errors.Is(err,ErrForbidden) {
        t.Fatalf("cross-tenant membership list = %v; want forbidden",err)
    }
    thirdActor,_,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1999","Unenrolled professional")
    if _,err = store.DeactivateProviderMarketMembership(ctx,thirdActor,marketCode,1); !errors.Is(err,ErrProviderMarketNotFound) {
        t.Fatalf("cross-provider deactivation = %v; want not found",err)
    }

    disabledCode := createProviderMarketTestMarket(t,ctx,pool,false)
    if _,_,err = store.SetProviderMarketMembership(ctx,thirdActor,disabledCode); !errors.Is(err,ErrMarketUnavailable) {
        t.Fatalf("enrollment in disabled market = %v; want market unavailable",err)
    }
}

func callProviderMarketHTTP(t *testing.T, handler http.Handler, method,path,token,ifMatch string) *httptest.ResponseRecorder {
    t.Helper()
    request := httptest.NewRequest(method,path,nil)
    request.Header.Set("Authorization","Bearer "+token)
    if ifMatch != "" {
        request.Header.Set("If-Match",ifMatch)
    }
    response := httptest.NewRecorder()
    handler.ServeHTTP(response,request)
    return response
}

func TestProfessionalMarketHTTPPostgres(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    store := &Store{DB:pool}
    tenantID := "provider-market-http-" + fmt.Sprint(time.Now().UnixNano())
    actor,token,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1888","HTTP professional")
    _,otherToken,_ := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1777","Other HTTP professional")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)
    handler := &Handler{Store:store,DefaultTenantID:tenantID,SessionPepper:providerMarketTestSessionPepper}
    authRequest := httptest.NewRequest(http.MethodGet,"/v1/professional/markets",nil)
    authRequest.Header.Set("Authorization","Bearer "+token)
    resolvedActor,authErr := handler.actorForRole(authRequest,RoleProfessional)
    if authErr != nil || resolvedActor.SubjectID != actor.SubjectID || resolvedActor.TenantID != tenantID {
        t.Fatalf("handler professional authentication mismatch: actor=%#v err=%v",resolvedActor,authErr)
    }
    unauthenticated := callProviderMarketHTTP(t,handler,http.MethodGet,"/v1/professional/markets","","")
    if unauthenticated.Code != http.StatusUnauthorized {
        t.Fatalf("unauthenticated GET status=%d body=%s; want 401",unauthenticated.Code,unauthenticated.Body.String())
    }

    list := callProviderMarketHTTP(t,handler,http.MethodGet,"/v1/professional/markets",token,"")
    if list.Code != http.StatusOK || list.Header().Get("Cache-Control") != "private, no-store" {
        t.Fatalf("GET memberships status=%d headers=%v body=%s",list.Code,list.Header(),list.Body.String())
    }

    enroll := callProviderMarketHTTP(t,handler,http.MethodPut,"/v1/professional/markets/"+marketCode,token,"")
    if enroll.Code != http.StatusCreated || enroll.Header().Get("ETag") != "\"1\"" {
        t.Fatalf("PUT enrollment status=%d ETag=%q body=%s",enroll.Code,enroll.Header().Get("ETag"),enroll.Body.String())
    }
    replay := callProviderMarketHTTP(t,handler,http.MethodPut,"/v1/professional/markets/"+marketCode,token,"")
    if replay.Code != http.StatusOK || replay.Header().Get("ETag") != "\"1\"" {
        t.Fatalf("PUT replay status=%d ETag=%q body=%s",replay.Code,replay.Header().Get("ETag"),replay.Body.String())
    }
    missingVersion := callProviderMarketHTTP(t,handler,http.MethodDelete,"/v1/professional/markets/"+marketCode,token,"")
    if missingVersion.Code != http.StatusPreconditionRequired {
        t.Fatalf("DELETE without active ETag status=%d body=%s",missingVersion.Code,missingVersion.Body.String())
    }
    stale := callProviderMarketHTTP(t,handler,http.MethodDelete,"/v1/professional/markets/"+marketCode,token,"\"9\"")
    if stale.Code != http.StatusConflict {
        t.Fatalf("stale DELETE status=%d body=%s",stale.Code,stale.Body.String())
    }
    deactivate := callProviderMarketHTTP(t,handler,http.MethodDelete,"/v1/professional/markets/"+marketCode,token,"\"1\"")
    if deactivate.Code != http.StatusOK || deactivate.Header().Get("ETag") != "\"2\"" {
        t.Fatalf("DELETE status=%d ETag=%q body=%s",deactivate.Code,deactivate.Header().Get("ETag"),deactivate.Body.String())
    }
    repeated := callProviderMarketHTTP(t,handler,http.MethodDelete,"/v1/professional/markets/"+marketCode,token,"")
    if repeated.Code != http.StatusOK || repeated.Header().Get("ETag") != "\"2\"" {
        t.Fatalf("idempotent DELETE status=%d ETag=%q body=%s",repeated.Code,repeated.Header().Get("ETag"),repeated.Body.String())
    }
    reactivated := callProviderMarketHTTP(t,handler,http.MethodPut,"/v1/professional/markets/"+marketCode,token,"")
    if reactivated.Code != http.StatusOK || reactivated.Header().Get("ETag") != "\"3\"" {
        t.Fatalf("reactivation status=%d ETag=%q body=%s",reactivated.Code,reactivated.Header().Get("ETag"),reactivated.Body.String())
    }

    crossProvider := callProviderMarketHTTP(t,handler,http.MethodDelete,"/v1/professional/markets/"+marketCode,otherToken,"\"3\"")
    if crossProvider.Code != http.StatusNotFound {
        t.Fatalf("cross-provider DELETE status=%d body=%s",crossProvider.Code,crossProvider.Body.String())
    }
    otherList := callProviderMarketHTTP(t,handler,http.MethodGet,"/v1/professional/markets",otherToken,"")
    if otherList.Code != http.StatusOK || strings.Contains(otherList.Body.String(),marketCode) {
        t.Fatalf("cross-provider list leaked membership: status=%d body=%s",otherList.Code,otherList.Body.String())
    }

    unknownCode := unusedProviderMarketCode(t,ctx,pool)
    unknown := callProviderMarketHTTP(t,handler,http.MethodPut,"/v1/professional/markets/"+unknownCode,token,"")
    if unknown.Code != http.StatusNotFound {
        t.Fatalf("unknown market enrollment status=%d body=%s",unknown.Code,unknown.Body.String())
    }
}


func TestProviderMarketMembershipAuditFailureRollsBackEnrollment(t *testing.T) {
    pool,ctx := openProviderMarketTestDB(t)
    store := &Store{DB:pool}
    tenantID := "provider-market-audit-rollback-" + fmt.Sprint(time.Now().UnixNano())
    actor,_,profile := createProviderMarketTestActor(t,ctx,pool,store,tenantID,"+1666","Audit rollback professional")
    marketCode := createProviderMarketTestMarket(t,ctx,pool,true)

    if _,err := pool.Exec(ctx,`
        CREATE FUNCTION reject_provider_market_audit_insert()
        RETURNS trigger LANGUAGE plpgsql AS $fn$
        BEGIN
            RAISE EXCEPTION 'injected provider market audit failure';
        END;
        $fn$
    `); err != nil {
        t.Fatal(err)
    }
    if _,err := pool.Exec(ctx,`
        CREATE TRIGGER reject_provider_market_audit_insert
        BEFORE INSERT ON provider_market_membership_audit
        FOR EACH ROW EXECUTE FUNCTION reject_provider_market_audit_insert()
    `); err != nil {
        t.Fatal(err)
    }

    if _,_,err := store.SetProviderMarketMembership(ctx,actor,marketCode); err == nil {
        t.Fatal("enrollment unexpectedly succeeded after audit insert failure")
    }
    var membershipCount,auditCount int
    if err := pool.QueryRow(ctx,`
        SELECT count(*) FROM provider_market_memberships
        WHERE provider_id=$1 AND tenant_id=$2 AND market_code=$3
    `,profile.ID,tenantID,marketCode).Scan(&membershipCount); err != nil {
        t.Fatal(err)
    }
    if err := pool.QueryRow(ctx,`
        SELECT count(*) FROM provider_market_membership_audit
        WHERE provider_id=$1 AND tenant_id=$2 AND market_code=$3
    `,profile.ID,tenantID,marketCode).Scan(&auditCount); err != nil {
        t.Fatal(err)
    }
    if membershipCount != 0 || auditCount != 0 {
        t.Fatalf("failed audit left partial state: memberships=%d audit=%d",membershipCount,auditCount)
    }
}
