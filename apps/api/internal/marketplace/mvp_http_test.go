package marketplace

import (
    "bytes"
    "context"
    "encoding/json"
    "fmt"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strconv"
    "testing"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

type captureOTPDelivery struct {
    phone string
    code string
    key string
}

func (d *captureOTPDelivery) SendOTP(_ context.Context, phone, code, key string) error {
    d.phone,d.code,d.key=phone,code,key
    return nil
}

func TestMVPHTTPVerticalSlicePostgres(t *testing.T) {
    dsn := os.Getenv("TEST_DATABASE_URL")
    if dsn == "" {
        t.Skip("TEST_DATABASE_URL is not configured")
    }
    ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
    defer cancel()
    pool, err := pgxpool.New(ctx, dsn)
    if err != nil {
        t.Fatal(err)
    }
    defer pool.Close()

    migrations := []string{
        "001_walking_skeleton.sql","002_identity.sql","003_sessions.sql","004_catalog.sql",
        "005_pricing.sql","006_provider_eligibility.sql","007_market_config.sql","008_catalog_localization.sql",
        "009_ledger_accounts.sql","010_ledger_idempotency_reversal.sql","011_payment_adapter_contract.sql",
        "012_settlement_reconciliation.sql","013_inspection_quotes.sql","014_quote_variations.sql",
        "015_order_schedule.sql","016_cancellation_policy.sql","017_provider_availability.sql",
        "018_dispatch_offers.sql","019_outbox_delivery.sql","020_professional_verification.sql",
        "021_support_cases.sql","022_identity_memberships.sql","023_order_tenant_scope.sql","026_market_config_audit.sql","027_service_form_versions.sql","028_order_service_form_answers.sql","025_auth_devices.sql","029_order_completion_approval.sql","030_analytics_event_projection.sql",        "031_operator_action_grants.sql","032_operator_permission_event_integrity.sql","041_operator_audit_read_grant.sql","052_identity_membership_lifecycle.sql","062_immutable_order_audit_outbox.sql","063_order_variation_commands.sql","064_identity_address_book.sql","065_inspection_quote_commands.sql","068_analytics_event_time_finality.sql","069_purpose_specific_consent.sql",
        "072_provider_market_memberships.sql","073_provider_service_area_lifecycle.sql","076_provider_lifecycle_traffic_class.sql","075_professional_availability_schedules.sql","081_growth_referral_attribution.sql","082_growth_recurrence_pause_resume.sql",
    }
    for _, name := range migrations {
        raw, readErr := os.ReadFile(filepath.Join("..","..","migrations",name))
        if readErr != nil {
            t.Fatal(readErr)
        }
        if _, err = execMigrationScript(ctx, pool, raw); err != nil {
            t.Fatalf("apply %s: %v",name,err)
        }
    }

    suffix := fmt.Sprint(time.Now().UnixNano())
    tenantID := "mvp-test-" + suffix
    marketCode := ""
    startCode := time.Now().UnixNano() % 676
    for offset:=int64(0);offset<676;offset++ {
        value := (startCode+offset)%676
        candidate := string([]byte{byte('A'+value/26),byte('A'+value%26)})
        if candidate=="ZZ" { continue }
        var exists bool
        if err=pool.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM markets WHERE code=$1)`,candidate).Scan(&exists);err!=nil {
            t.Fatal(err)
        }
        if !exists { marketCode=candidate;break }
    }
    if marketCode=="" { t.Fatal("no unused two-letter market code available for test") }
    operatorPhone := "+1996" + suffix[len(suffix)-11:]
    professionalPhone := "+1997" + suffix[len(suffix)-11:]
    customerPhone := "+1998" + suffix[len(suffix)-11:]
    otherCustomerPhone := "+1999" + suffix[len(suffix)-11:]
    for _, phone := range []string{operatorPhone,professionalPhone,customerPhone,otherCustomerPhone} {
        if len(phone) > 16 {
            t.Fatalf("test phone is too long: %s",phone)
        }
    }

    store := &Store{DB:pool}
    writeProviderServiceAreaCatalog(t,marketCode)
    if _, err = pool.Exec(ctx,`
        INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
        VALUES($1,'en','USD','UTC','mvp-test-1',true)
        ON CONFLICT(code) DO UPDATE SET enabled=true,currency='USD',timezone='UTC'
    `,marketCode); err != nil {
        t.Fatal(err)
    }
    if _, err = pool.Exec(ctx,`
        INSERT INTO market_locales(market_code,locale,is_default)
        VALUES($1,'en',true) ON CONFLICT(market_code,locale) DO NOTHING
    `,marketCode); err != nil {
        t.Fatal(err)
    }

    identities := make(map[string]string)
    for name, phone := range map[string]string{
        "operator":operatorPhone,"professional":professionalPhone,
        "customer":customerPhone,"other":otherCustomerPhone,
    } {
        id, idErr := newID()
        if idErr != nil {
            t.Fatal(idErr)
        }
        if _, err = pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,id,phone); err != nil {
            t.Fatal(err)
        }
        identities[name] = id
    }

    operator := Actor{SubjectID:identities["operator"],TenantID:tenantID,Role:RoleOperator}
    professional := Actor{SubjectID:identities["professional"],TenantID:tenantID,Role:RoleProfessional}
    customer := Actor{SubjectID:identities["customer"],TenantID:tenantID,Role:RoleCustomer}
    otherCustomer := Actor{SubjectID:identities["other"],TenantID:tenantID,Role:RoleCustomer}
    for _, actor := range []Actor{operator,professional,customer,otherCustomer} {
        if err = store.EnsureIdentityMembership(ctx,actor.SubjectID,tenantID,actor.Role); err != nil {
            t.Fatal(err)
        }
    }
    if err = ensureTestOperatorGrants(ctx,pool,operator,ActionProviderVerify,ActionOrderAssign,ActionOrderRead,ActionAnalyticsRead,ActionOperatorPermissionsManage,ActionIncidentReview); err != nil {
        t.Fatal(err)
    }
    platformOperator := Actor{SubjectID:operator.SubjectID,TenantID:platformTenantID,Role:RoleOperator}
    if err = ensureTestOperatorGrants(ctx,pool,platformOperator,ActionCatalogManage); err != nil { t.Fatal(err) }

    category, err := store.CreateCategory(ctx,nil,"mvp-test-"+suffix,"MVP Test Service")
    if err != nil {
        t.Fatal(err)
    }
    if _, err = pool.Exec(ctx,`
        INSERT INTO market_category_visibility(market_code,category_id,visible)
        VALUES($1,$2,true)
    `,marketCode,category.ID); err != nil {
        t.Fatal(err)
    }
    menu, err := store.CreatePriceMenu(ctx,category.ID,"standard-service")
    if err != nil {
        t.Fatal(err)
    }
    if _, err = store.CreatePriceVersion(ctx,menu.ID,4500,"USD"); err != nil {
        t.Fatal(err)
    }

    profile, err := store.CreateProviderProfile(ctx,professional,"MVP Test Professional")
    if err != nil {
        t.Fatal(err)
    }
    if err = store.AddProviderSkill(ctx,professional,profile.ID,category.ID); err != nil {
        t.Fatal(err)
    }
    enrollProviderMarketForTest(t,ctx,pool,store,professional,marketCode)
    if err = store.AddProviderServiceArea(ctx,professional,profile.ID,marketCode,"test-region","test-city","test-area"); err != nil {
        t.Fatal(err)
    }
    now := time.Now().UTC()
    if _, err = store.SetProviderAvailability(ctx,professional,profile.ID,"available",
        now.Add(-time.Hour),now.Add(12*time.Hour),"UTC"); err != nil {
        t.Fatal(err)
    }

    // Seed a zero-fee cancellation policy. Cancellation records an outcome only;
    // it does not move funds or create a payment ledger posting.
    for _, status := range []string{"requested","accepted"} {
        if _, err = pool.Exec(ctx,`
            INSERT INTO cancellation_policies(
                id,market_code,policy_version,actor_role,from_status,cutoff_minutes,
                fee_basis_points,effective_from,created_by_identity_id
            ) VALUES($1,$2,'mvp-test-1','customer',$3,0,0,now()-interval '1 hour',$4)
            ON CONFLICT(market_code,policy_version,actor_role,from_status) DO NOTHING
        `,"cancel-"+status+"-"+suffix,marketCode,status,operator.SubjectID); err != nil {
            t.Fatal(err)
        }
    }

    pepper := []byte("0123456789abcdef0123456789abcdef")
    delivery := &captureOTPDelivery{}
    handler := &Handler{
        Store:store,OTPPepper:pepper,SessionPepper:pepper,OTPDelivery:delivery,
        AccessTTL:15*time.Minute,RefreshTTL:24*time.Hour,
        DefaultTenantID:tenantID,DefaultMarketCode:marketCode,BootstrapOperatorPhone:operatorPhone,
    }
    tokens := make(map[string]string)
    call := func(method,path,token,key string,payload any) (*httptest.ResponseRecorder,map[string]any) {
        var body bytes.Buffer
        if payload != nil {
            if encodeErr := json.NewEncoder(&body).Encode(payload); encodeErr != nil {
                t.Fatal(encodeErr)
            }
        }
        req := httptest.NewRequest(method,path,&body)
        if token != "" {
            req.Header.Set("Authorization","Bearer "+token)
        }
        if key != "" {
            req.Header.Set("Idempotency-Key",key)
        }
        rec := httptest.NewRecorder()
        handler.ServeHTTP(rec,req)
        var decoded map[string]any
        _ = json.Unmarshal(rec.Body.Bytes(),&decoded)
        return rec,decoded
    }
    findProfessionalOrder := func(body map[string]any, wantedID string) map[string]any {
        items, ok := body["orders"].([]any)
        if !ok {
            t.Fatalf("professional order response has no orders array: %#v", body)
        }
        for _, raw := range items {
            item, ok := raw.(map[string]any)
            if ok && item["id"] == wantedID {
                return item
            }
        }
        return nil
    }

    otpRequest,otpRequestBody := call(http.MethodPost,"/v1/auth/otp/request","", "",map[string]string{"phone":operatorPhone})
    if otpRequest.Code != http.StatusAccepted || delivery.code == "" || delivery.key == "" {
        t.Fatalf("operator OTP request: status=%d body=%s",otpRequest.Code,otpRequest.Body.String())
    }
    otpVerify,otpVerifyBody := call(http.MethodPost,"/v1/auth/otp/verify","", "",map[string]string{
        "challenge_id":otpRequestBody["challenge_id"].(string),"code":delivery.code,
    })
    if otpVerify.Code != http.StatusOK {
        t.Fatalf("operator OTP verification: status=%d body=%s",otpVerify.Code,otpVerify.Body.String())
    }
    tokens["operator"] = otpVerifyBody["access_token"].(string)

    grantTargetID := newTestIdentity(t,ctx,pool)
    if err = store.EnsureIdentityMembership(ctx,grantTargetID,tenantID,RoleOperator); err != nil { t.Fatal(err) }
    permissionList, _ := call(http.MethodGet,"/v1/operator/permissions",tokens["operator"],"",nil)
    if permissionList.Code != http.StatusOK { t.Fatalf("operator permission list: status=%d body=%s",permissionList.Code,permissionList.Body.String()) }
    grantResponse, grantBody := call(http.MethodPost,"/v1/operator/permissions/grants",tokens["operator"],"",map[string]string{
        "identity_id":grantTargetID,"action":string(ActionOrderRead),"reason":"MVP HTTP permission grant test",
    })
    if grantResponse.Code != http.StatusCreated { t.Fatalf("operator permission grant: status=%d body=%s",grantResponse.Code,grantResponse.Body.String()) }
    grantObject, ok := grantBody["grant"].(map[string]any)
    if !ok || grantObject["id"] == nil { t.Fatalf("grant response missing grant ID: %#v",grantBody) }
    grantID := grantObject["id"].(string)
    revokeResponse, _ := call(http.MethodPost,"/v1/operator/permissions/grants/"+grantID+"/revoke",tokens["operator"],"",map[string]string{
        "reason":"MVP HTTP permission revocation test",
    })
    if revokeResponse.Code != http.StatusOK { t.Fatalf("operator permission revoke: status=%d body=%s",revokeResponse.Code,revokeResponse.Body.String()) }
    selfGrantResponse, _ := call(http.MethodPost,"/v1/operator/permissions/grants",tokens["operator"],"",map[string]string{
        "identity_id":operator.SubjectID,"action":string(ActionOrderRead),"reason":"self-grant must be denied",
    })
    if selfGrantResponse.Code != http.StatusForbidden { t.Fatalf("self-grant must be denied: status=%d body=%s",selfGrantResponse.Code,selfGrantResponse.Body.String()) }

    meResponse,meBody := call(http.MethodGet,"/v1/auth/me",tokens["operator"],"",nil)
    if meResponse.Code != http.StatusOK {
        t.Fatalf("operator identity endpoint: status=%d body=%s",meResponse.Code,meResponse.Body.String())
    }
    roles := meBody["roles"].([]any)
    hasOperatorRole := false
    for _, role := range roles {
        if role == string(RoleOperator) { hasOperatorRole=true }
    }
    if !hasOperatorRole { t.Fatalf("bootstrap operator role was not provisioned: %#v",roles) }

    for name, phone := range map[string]string{
        "professional":professionalPhone,"customer":customerPhone,"other":otherCustomerPhone,
    } {
        session, issueErr := store.IssueSession(ctx,VerifiedIdentity{phone:phone},pepper,15*time.Minute,24*time.Hour)
        if issueErr != nil { t.Fatal(issueErr) }
        tokens[name] = session.AccessToken
    }

    providersResponse,providersBody := call(http.MethodGet,"/v1/operator/providers",tokens["operator"],"",nil)
    if providersResponse.Code != http.StatusOK || len(providersBody["providers"].([]any))!=1 {
        t.Fatalf("operator provider queue: status=%d body=%s",providersResponse.Code,providersResponse.Body.String())
    }
    verifyResponse,_ := call(http.MethodPost,"/v1/operator/providers/"+profile.ID+"/verify",tokens["operator"],"",map[string]string{"category_id":category.ID})
    if verifyResponse.Code != http.StatusOK {
        t.Fatalf("verify provider: status=%d body=%s",verifyResponse.Code,verifyResponse.Body.String())
    }

    catalogResponse,catalog := call(http.MethodGet,"/v1/catalog","","",nil)
    if catalogResponse.Code != http.StatusOK {
        t.Fatalf("catalog: status=%d body=%s",catalogResponse.Code,catalogResponse.Body.String())
    }
    catalogItems,ok := catalog["items"].([]any)
    if !ok || len(catalogItems)!=1 {
        t.Fatalf("expected one visible catalog item, got %#v",catalog)
    }

    scheduleOne := time.Now().UTC().Add(2*time.Hour).Truncate(time.Microsecond)
    orderInput := map[string]any{
        "menu_id":menu.ID,"scheduled_at":scheduleOne.Format(time.RFC3339Nano),
        "country_code":marketCode,"region_code":"test-region","city_code":"test-city","area_code":"test-area",
    }
    orderResponse,orderBody := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-1-"+suffix,orderInput)
    if orderResponse.Code != http.StatusCreated {
        t.Fatalf("create order: status=%d body=%s",orderResponse.Code,orderResponse.Body.String())
    }
    order := orderBody["order"].(map[string]any)
    orderID := order["id"].(string)
    incident, incidentErr := store.CreateIncidentReport(ctx, customer, IncidentReportInput{
        OrderID:orderID,Category:"safety_concern",Narrative:"The service visit left a safety hazard.",
    })
    if incidentErr != nil { t.Fatalf("create incident for reviewer HTTP test: %v",incidentErr) }
    reviewerQueue, _ := call(http.MethodGet,"/v1/operator/incidents",tokens["operator"],"",nil)
    if reviewerQueue.Code != http.StatusOK { t.Fatalf("reviewer incident queue: status=%d body=%s",reviewerQueue.Code,reviewerQueue.Body.String()) }
    reviewerDetail, _ := call(http.MethodGet,"/v1/operator/incidents/"+incident.ID,tokens["operator"],"",nil)
    if reviewerDetail.Code != http.StatusOK { t.Fatalf("reviewer incident detail: status=%d body=%s",reviewerDetail.Code,reviewerDetail.Body.String()) }
    transitionResponse, _ := call(http.MethodPost,"/v1/operator/incidents/"+incident.ID+"/transition",tokens["operator"],"",map[string]string{
        "action":"status","status":"triaged","reason":"HTTP reviewer triage test",
    })
    if transitionResponse.Code != http.StatusOK { t.Fatalf("reviewer incident transition: status=%d body=%s",transitionResponse.Code,transitionResponse.Body.String()) }
    reviewerTargetID := newTestIdentity(t,ctx,pool)
    if err = store.EnsureIdentityMembership(ctx,reviewerTargetID,tenantID,RoleOperator); err != nil { t.Fatal(err) }
    if _, err = store.GrantOperatorAction(ctx,operator,tenantID,reviewerTargetID,ActionIncidentReview,"HTTP reviewer assignment target"); err != nil { t.Fatal(err) }
    assignmentResponse, _ := call(http.MethodPost,"/v1/operator/incidents/"+incident.ID+"/transition",tokens["operator"],"",map[string]string{
        "action":"assign","assigned_reviewer_identity_id":reviewerTargetID,"reason":"HTTP reviewer assignment test",
    })
    if assignmentResponse.Code != http.StatusOK { t.Fatalf("reviewer incident assignment: status=%d body=%s",assignmentResponse.Code,assignmentResponse.Body.String()) }

    replayResponse,replayBody := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-1-"+suffix,orderInput)
    if replayResponse.Code != http.StatusOK || replayBody["created"] != false ||
        replayBody["order"].(map[string]any)["id"] != orderID {
        t.Fatalf("idempotent replay failed: status=%d body=%s",replayResponse.Code,replayResponse.Body.String())
    }

    conflictingOrderInput := map[string]any{}
    for key,value := range orderInput { conflictingOrderInput[key]=value }
    conflictingOrderInput["scheduled_at"] = time.Now().UTC().Add(5*time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano)
    conflictingReplay,_ := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-1-"+suffix,conflictingOrderInput)
    if conflictingReplay.Code != http.StatusConflict {
        t.Fatalf("same idempotency key with changed schedule must conflict: status=%d body=%s",conflictingReplay.Code,conflictingReplay.Body.String())
    }
    var idempotentOrderCount,idempotentCreateEvents int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM orders WHERE tenant_id=$1 AND customer_id=$2 AND idempotency_key=$3`,tenantID,customer.SubjectID,"mvp-order-1-"+suffix).Scan(&idempotentOrderCount);err!=nil { t.Fatal(err) }
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='order.created'`,orderID).Scan(&idempotentCreateEvents);err!=nil { t.Fatal(err) }
    if idempotentOrderCount!=1 || idempotentCreateEvents!=1 {
        t.Fatalf("idempotency replay/conflict must retain one order and one creation event: orders=%d events=%d",idempotentOrderCount,idempotentCreateEvents)
    }

    forbiddenResponse,_ := call(http.MethodPost,"/v1/operator/orders/"+orderID+"/dispatch",tokens["customer"],"",nil)
    if forbiddenResponse.Code != http.StatusForbidden {
        t.Fatalf("customer must not dispatch orders: status=%d body=%s",forbiddenResponse.Code,forbiddenResponse.Body.String())
    }

    dispatchResponse,dispatchBody := call(http.MethodPost,"/v1/operator/orders/"+orderID+"/dispatch",tokens["operator"],"",nil)
    if dispatchResponse.Code != http.StatusCreated {
        t.Fatalf("dispatch: status=%d body=%s",dispatchResponse.Code,dispatchResponse.Body.String())
    }
    offers := dispatchBody["offers"].([]any)
    if len(offers)!=1 {
        t.Fatalf("expected one provider offer, got %#v",offers)
    }
    offerID := offers[0].(map[string]any)["id"].(string)

    offersResponse,offersBody := call(http.MethodGet,"/v1/professional/offers",tokens["professional"],"",nil)
    if offersResponse.Code != http.StatusOK || len(offersBody["offers"].([]any))!=1 {
        t.Fatalf("professional offers: status=%d body=%s",offersResponse.Code,offersResponse.Body.String())
    }

    if err = store.EnsureIdentityMembership(ctx,identities["other"],tenantID,RoleProfessional); err != nil {
        t.Fatal(err)
    }
    otherProfessional, err := store.ResolveActor(ctx,identities["other"],tenantID,RoleProfessional)
    if err != nil {
        t.Fatal(err)
    }
    otherProfile, err := store.CreateProviderProfile(ctx,otherProfessional,"MVP Other Professional")
    if err != nil || otherProfile.ID == profile.ID {
        t.Fatalf("create distinct same-tenant professional profile: profile=%#v err=%v",otherProfile,err)
    }
    otherAccept,_ := call(http.MethodPost,"/v1/professional/offers/"+offerID+"/accept",tokens["other"],"",nil)
    if otherAccept.Code != http.StatusForbidden {
        t.Fatalf("unassigned professional must not accept offer: status=%d body=%s",otherAccept.Code,otherAccept.Body.String())
    }
    acceptResponse,acceptBody := call(http.MethodPost,"/v1/professional/offers/"+offerID+"/accept",tokens["professional"],"",nil)
    if acceptResponse.Code != http.StatusOK {
        t.Fatalf("accept offer: status=%d body=%s",acceptResponse.Code,acceptResponse.Body.String())
    }
    assignment, ok := acceptBody["assignment"].(map[string]any)
    if !ok {
        t.Fatalf("acceptance did not return an assignment: %s",acceptResponse.Body.String())
    }
    assignmentID, ok := assignment["id"].(string)
    if !ok || assignmentID == "" {
        t.Fatalf("assignment response is missing its ID: %#v",assignment)
    }
    assignedOfferID, ok := assignment["offer_id"].(string)
    if !ok || assignedOfferID != offerID {
        t.Fatalf("assignment response does not reference the accepted offer: %#v",assignment)
    }

    professionalOrdersResponse, professionalOrdersBody := call(http.MethodGet,"/v1/professional/orders",tokens["professional"],"",nil)
    if professionalOrdersResponse.Code != http.StatusOK {
        t.Fatalf("professional assigned-order projection: status=%d body=%s",professionalOrdersResponse.Code,professionalOrdersResponse.Body.String())
    }
    projectedOrder := findProfessionalOrder(professionalOrdersBody,orderID)
    if projectedOrder == nil || projectedOrder["assignment_id"] != assignmentID || projectedOrder["offer_id"] != offerID {
        t.Fatalf("professional projection must expose the exact persisted assignment context: %#v",professionalOrdersBody)
    }

    otherProfessionalOrdersResponse, otherProfessionalOrdersBody := call(http.MethodGet,"/v1/professional/orders",tokens["other"],"",nil)
    if otherProfessionalOrdersResponse.Code != http.StatusOK || findProfessionalOrder(otherProfessionalOrdersBody,orderID) != nil {
        t.Fatalf("another professional must not see the assigned order or its identifiers: status=%d body=%s",otherProfessionalOrdersResponse.Code,otherProfessionalOrdersResponse.Body.String())
    }

    otherTenantID := "mvp-other-tenant-" + suffix
    otherTenantIdentity := newTestIdentity(t,ctx,pool)
    var otherTenantPhone string
    if err = pool.QueryRow(ctx,`SELECT phone_e164 FROM phone_identities WHERE id=$1`,otherTenantIdentity).Scan(&otherTenantPhone); err != nil {
        t.Fatal(err)
    }
    if err = store.EnsureIdentityMembership(ctx,otherTenantIdentity,otherTenantID,RoleProfessional); err != nil {
        t.Fatal(err)
    }
    otherTenantActor, err := store.ResolveActor(ctx,otherTenantIdentity,otherTenantID,RoleProfessional)
    if err != nil {
        t.Fatal(err)
    }
    if _, err = store.CreateProviderProfile(ctx,otherTenantActor,"MVP Other Tenant Professional"); err != nil {
        t.Fatal(err)
    }
    otherTenantSession, err := store.IssueSession(ctx,VerifiedIdentity{phone:otherTenantPhone},pepper,15*time.Minute,24*time.Hour)
    if err != nil {
        t.Fatal(err)
    }
    otherTenantHandler := *handler
    otherTenantHandler.DefaultTenantID = otherTenantID
    otherTenantRequest := httptest.NewRequest(http.MethodGet,"/v1/professional/orders",nil)
    otherTenantRequest.Header.Set("Authorization","Bearer "+otherTenantSession.AccessToken)
    otherTenantRecorder := httptest.NewRecorder()
    otherTenantHandler.ServeHTTP(otherTenantRecorder,otherTenantRequest)
    var otherTenantBody map[string]any
    if err = json.Unmarshal(otherTenantRecorder.Body.Bytes(),&otherTenantBody); err != nil {
        t.Fatal(err)
    }
    if otherTenantRecorder.Code != http.StatusOK || findProfessionalOrder(otherTenantBody,orderID) != nil {
        t.Fatalf("a different tenant must not see this order or its identifiers: status=%d body=%s",otherTenantRecorder.Code,otherTenantRecorder.Body.String())
    }
    crossTenantOrders, err := store.ListProfessionalOrders(ctx,Actor{
        SubjectID:identities["professional"],
        TenantID:otherTenantID,
        Role:RoleProfessional,
    })
    if err != nil {
        t.Fatal(err)
    }
    if len(crossTenantOrders) != 0 {
        t.Fatalf("same professional identity must not read orders through a different tenant scope: %#v",crossTenantOrders)
    }

    missingTenantMembershipResponse,_ := call(http.MethodGet,"/v1/professional/orders",otherTenantSession.AccessToken,"",nil)
    if missingTenantMembershipResponse.Code != http.StatusForbidden {
        t.Fatalf("a professional without membership in the requested tenant must not access the projection: status=%d body=%s",missingTenantMembershipResponse.Code,missingTenantMembershipResponse.Body.String())
    }

    startResponse,_ := call(http.MethodPost,"/v1/professional/orders/"+orderID+"/transition",tokens["professional"],"",map[string]string{"to":"in_progress"})
    if startResponse.Code != http.StatusOK {
        t.Fatalf("start order: status=%d body=%s",startResponse.Code,startResponse.Body.String())
    }
    prematureApproval,_ := call(http.MethodPost,"/v1/orders/"+orderID+"/completion-approval",tokens["customer"],"",nil)
    if prematureApproval.Code != http.StatusConflict {
        t.Fatalf("customer approval before professional completion must conflict: status=%d body=%s",prematureApproval.Code,prematureApproval.Body.String())
    }
    completeResponse,_ := call(http.MethodPost,"/v1/professional/orders/"+orderID+"/transition",tokens["professional"],"",map[string]string{"to":"completed"})
    if completeResponse.Code != http.StatusOK {
        t.Fatalf("complete order: status=%d body=%s",completeResponse.Code,completeResponse.Body.String())
    }

    invalidAfterCompletion,_ := call(http.MethodPost,"/v1/professional/orders/"+orderID+"/transition",tokens["professional"],"",map[string]string{"to":"in_progress"})
    if invalidAfterCompletion.Code != http.StatusConflict {
        t.Fatalf("completed order cannot transition backwards: status=%d body=%s",invalidAfterCompletion.Code,invalidAfterCompletion.Body.String())
    }
    var unchangedStatus string
    if err=pool.QueryRow(ctx,`SELECT status FROM orders WHERE id=$1`,orderID).Scan(&unchangedStatus);err!=nil || unchangedStatus!="completed" {
        t.Fatalf("rejected transition must preserve completed state: status=%q err=%v",unchangedStatus,err)
    }
    var stateEventCount,startedEventCount,completedEventCount int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='order.state_changed'`,orderID).Scan(&stateEventCount);err!=nil { t.Fatal(err) }
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='order.state_changed' AND payload->>'tenant_id'=$2 AND payload->'aggregate'->>'id'=$1 AND payload->'data'->>'from'='accepted' AND payload->'data'->>'to'='in_progress'`,orderID,tenantID).Scan(&startedEventCount);err!=nil { t.Fatal(err) }
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1 AND event_type='order.state_changed' AND payload->>'tenant_id'=$2 AND payload->'aggregate'->>'id'=$1 AND payload->'data'->>'from'='in_progress' AND payload->'data'->>'to'='completed'`,orderID,tenantID).Scan(&completedEventCount);err!=nil { t.Fatal(err) }
    if stateEventCount!=2 || startedEventCount!=1 || completedEventCount!=1 {
        t.Fatalf("order audit must contain exactly the two committed, tenant-scoped state transitions: total=%d started=%d completed=%d",stateEventCount,startedEventCount,completedEventCount)
    }

    otherApproval,_ := call(http.MethodPost,"/v1/orders/"+orderID+"/completion-approval",tokens["other"],"",nil)
    if otherApproval.Code != http.StatusForbidden {
        t.Fatalf("another customer must not approve this order: status=%d body=%s",otherApproval.Code,otherApproval.Body.String())
    }
    approvalResponse,approvalBody := call(http.MethodPost,"/v1/orders/"+orderID+"/completion-approval",tokens["customer"],"",nil)
    if approvalResponse.Code != http.StatusCreated || approvalBody["created"] != true {
        t.Fatalf("customer completion approval: status=%d body=%s",approvalResponse.Code,approvalResponse.Body.String())
    }
    approval := approvalBody["approval"].(map[string]any)
    approvalReplay,approvalReplayBody := call(http.MethodPost,"/v1/orders/"+orderID+"/completion-approval",tokens["customer"],"",nil)
    if approvalReplay.Code != http.StatusOK || approvalReplayBody["created"] != false ||
        approvalReplayBody["approval"].(map[string]any)["approved_at"] != approval["approved_at"] {
        t.Fatalf("completion approval replay must return the original approval: status=%d body=%s",approvalReplay.Code,approvalReplay.Body.String())
    }
    var approvalCount int
    if err = pool.QueryRow(ctx,`SELECT count(*) FROM order_completion_approvals WHERE order_id=$1`,orderID).Scan(&approvalCount); err != nil || approvalCount != 1 {
        t.Fatalf("expected exactly one completion approval, count=%d err=%v",approvalCount,err)
    }
    if _,err = pool.Exec(ctx,`UPDATE order_completion_approvals SET approved_at=now() WHERE order_id=$1`,orderID); err == nil {
        t.Fatal("completion approval history must be immutable")
    }

    timelineResponse,timeline := call(http.MethodGet,"/v1/orders/"+orderID,tokens["customer"],"",nil)
    if timelineResponse.Code != http.StatusOK || timeline["order"].(map[string]any)["status"]!="completed" {
        t.Fatalf("customer timeline: status=%d body=%s",timelineResponse.Code,timelineResponse.Body.String())
    }
    if timeline["completion_approval"] == nil {
        t.Fatalf("customer timeline must expose the immutable completion approval: %s",timelineResponse.Body.String())
    }
    crossTenantResponse,_ := call(http.MethodGet,"/v1/orders/"+orderID,tokens["other"],"",nil)
    if crossTenantResponse.Code != http.StatusNotFound {
        t.Fatalf("customer must not read another customer's order: status=%d body=%s",crossTenantResponse.Code,crossTenantResponse.Body.String())
    }

    operatorOrdersResponse,operatorOrders := call(http.MethodGet,"/v1/operator/orders",tokens["operator"],"",nil)
    if operatorOrdersResponse.Code != http.StatusOK || len(operatorOrders["orders"].([]any))!=1 {
        t.Fatalf("operator order queue: status=%d body=%s",operatorOrdersResponse.Code,operatorOrdersResponse.Body.String())
    }

    analyticsPath:="/v1/operator/analytics/summary?from="+time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)+"&to="+time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
    analyticsResponse,analyticsBody:=call(http.MethodGet,analyticsPath,tokens["operator"],"",nil)
    if analyticsResponse.Code!=http.StatusOK || analyticsResponse.Header().Get("Cache-Control")!="private, no-store" {
        t.Fatalf("operator analytics summary: status=%d headers=%v body=%s",analyticsResponse.Code,analyticsResponse.Header(),analyticsResponse.Body.String())
    }
    if ready,ok:=analyticsBody["data_ready"].(bool);!ok||ready {
        t.Fatalf("analytics must not claim readiness without an active populated projection: %#v",analyticsBody)
    }
    forbiddenAnalytics,_:=call(http.MethodGet,analyticsPath,tokens["customer"],"",nil)
    if forbiddenAnalytics.Code!=http.StatusForbidden { t.Fatalf("customer must not read operator analytics: status=%d",forbiddenAnalytics.Code) }
    invalidAnalytics,_:=call(http.MethodGet,"/v1/operator/analytics/summary?from=invalid&to=invalid",tokens["operator"],"",nil)
    if invalidAnalytics.Code!=http.StatusBadRequest { t.Fatalf("invalid analytics window must be rejected: status=%d",invalidAnalytics.Code) }

    // An operator must not see another tenant's orders, even when both tenants
    // use the same market/country configuration.
    otherTenant := "mvp-other-" + suffix
    otherCustomerID := newTestIdentity(t,ctx,pool)
    otherOperatorID := newTestIdentity(t,ctx,pool)
    otherCustomerActor := Actor{SubjectID:otherCustomerID,TenantID:otherTenant,Role:RoleCustomer}
    otherOperatorActor := Actor{SubjectID:otherOperatorID,TenantID:otherTenant,Role:RoleOperator}
    if err = store.EnsureIdentityMembership(ctx,otherCustomerID,otherTenant,RoleCustomer); err != nil { t.Fatal(err) }
    if err = store.EnsureIdentityMembership(ctx,otherOperatorID,otherTenant,RoleOperator); err != nil { t.Fatal(err) }
    if err = ensureTestOperatorGrants(ctx,pool,otherOperatorActor,ActionOrderRead); err != nil { t.Fatal(err) }
    otherTenantOrder,createdOther,createOtherErr := store.CreateScheduledOrder(ctx,otherCustomerActor,
        "other-tenant-order-"+suffix,menu.ID,time.Now().UTC().Add(6*time.Hour),marketCode,
        "Test Region","Test City","Test Area")
    if createOtherErr != nil || !createdOther { t.Fatalf("create other-tenant order: %#v created=%v err=%v",otherTenantOrder,createdOther,createOtherErr) }
    originalTenantOrders, listErr := store.ListOperatorOrders(ctx,operator,marketCode)
    if listErr != nil || len(originalTenantOrders)!=1 || originalTenantOrders[0].ID!=orderID {
        t.Fatalf("operator saw cross-tenant order: orders=%#v err=%v",originalTenantOrders,listErr)
    }
    otherTenantOrders, listErr := store.ListOperatorOrders(ctx,otherOperatorActor,marketCode)
    if listErr != nil || len(otherTenantOrders)!=1 || otherTenantOrders[0].ID!=otherTenantOrder.ID {
        t.Fatalf("other tenant operator queue: orders=%#v err=%v",otherTenantOrders,listErr)
    }

    newPrice,err := store.CreatePriceVersion(ctx,menu.ID,5100,"USD")
    if err != nil { t.Fatalf("publish updated price before reorder: %v",err) }
    reorderAt := time.Now().UTC().Add(8*time.Hour).Truncate(time.Microsecond)
    reorderPayload := map[string]any{"scheduled_at":reorderAt.Format(time.RFC3339Nano)}
    reorderResponse,reorderBody := call(http.MethodPost,"/v1/orders/"+orderID+"/reorder",tokens["customer"],"mvp-reorder-1-"+suffix,reorderPayload)
    if reorderResponse.Code != http.StatusCreated {
        t.Fatalf("reorder completed order: status=%d body=%s",reorderResponse.Code,reorderResponse.Body.String())
    }
    reordered := reorderBody["order"].(map[string]any)
    if reordered["id"] == orderID || reordered["amount_minor"] != float64(newPrice.AmountMinor) {
        t.Fatalf("reorder must create a distinct order using the current price: %#v",reordered)
    }
    reorderReplay,reorderReplayBody := call(http.MethodPost,"/v1/orders/"+orderID+"/reorder",tokens["customer"],"mvp-reorder-1-"+suffix,reorderPayload)
    if reorderReplay.Code != http.StatusOK || reorderReplayBody["created"] != false ||
        reorderReplayBody["order"].(map[string]any)["id"] != reordered["id"] {
        t.Fatalf("reorder idempotency replay failed: status=%d body=%s",reorderReplay.Code,reorderReplay.Body.String())
    }
    unavailablePayload := map[string]any{"scheduled_at":time.Now().UTC().Add(24*time.Hour).Format(time.RFC3339Nano)}
    unavailableResponse,_ := call(http.MethodPost,"/v1/orders/"+orderID+"/reorder",tokens["customer"],"mvp-reorder-unavailable-"+suffix,unavailablePayload)
    if unavailableResponse.Code != http.StatusConflict {
        t.Fatalf("reorder must reject a slot without eligible professional availability: status=%d body=%s",unavailableResponse.Code,unavailableResponse.Body.String())
    }
    otherReorder,_ := call(http.MethodPost,"/v1/orders/"+orderID+"/reorder",tokens["other"],"mvp-reorder-other-"+suffix,reorderPayload)
    if otherReorder.Code != http.StatusNotFound {
        t.Fatalf("another customer must not reorder a customer order: status=%d body=%s",otherReorder.Code,otherReorder.Body.String())
    }


    scheduleTwo := time.Now().UTC().Add(4*time.Hour).Truncate(time.Microsecond)
    orderInput["scheduled_at"] = scheduleTwo.Format(time.RFC3339Nano)
    secondOrderResponse,secondOrderBody := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-2-"+suffix,orderInput)
    if secondOrderResponse.Code != http.StatusCreated {
        t.Fatalf("create second order: status=%d body=%s",secondOrderResponse.Code,secondOrderResponse.Body.String())
    }
    secondOrderID := secondOrderBody["order"].(map[string]any)["id"].(string)
    secondDispatchResponse,secondDispatchBody := call(http.MethodPost,"/v1/operator/orders/"+secondOrderID+"/dispatch",tokens["operator"],"",nil)
    if secondDispatchResponse.Code != http.StatusCreated {
        t.Fatalf("dispatch second order: status=%d body=%s",secondDispatchResponse.Code,secondDispatchResponse.Body.String())
    }
    secondOfferID := secondDispatchBody["offers"].([]any)[0].(map[string]any)["id"].(string)
    secondAcceptResponse,_ := call(http.MethodPost,"/v1/professional/offers/"+secondOfferID+"/accept",tokens["professional"],"",nil)
    if secondAcceptResponse.Code != http.StatusOK {
        t.Fatalf("accept second order: status=%d body=%s",secondAcceptResponse.Code,secondAcceptResponse.Body.String())
    }
    cancelResponse,cancelBody := call(http.MethodPost,"/v1/orders/"+secondOrderID+"/cancel",tokens["customer"],"mvp-cancel-1-"+suffix,map[string]string{"reason":"customer requested cancellation"})
    if cancelResponse.Code != http.StatusOK || cancelBody["funds_moved"]!=false {
        t.Fatalf("cancel order: status=%d body=%s",cancelResponse.Code,cancelResponse.Body.String())
    }
    var bookingStatus string
    if err = pool.QueryRow(ctx,`SELECT status FROM provider_bookings WHERE order_id=$1`,secondOrderID).Scan(&bookingStatus); err != nil {
        t.Fatal(err)
    }
    if bookingStatus!="cancelled" {
        t.Fatalf("cancellation must release the provider booking, got %q",bookingStatus)
    }

    operatorPriceMenus, priceMenusBody := call(http.MethodGet,"/v1/operator/pricing/menus",tokens["operator"],"",nil)
    if operatorPriceMenus.Code != http.StatusOK || len(priceMenusBody["items"].([]any)) != 1 {
        t.Fatalf("operator price menu read: status=%d body=%s",operatorPriceMenus.Code,operatorPriceMenus.Body.String())
    }
    customerPriceMenus,_ := call(http.MethodGet,"/v1/operator/pricing/menus",tokens["customer"],"",nil)
    if customerPriceMenus.Code != http.StatusForbidden {
        t.Fatalf("customer must not read operator price management: status=%d",customerPriceMenus.Code)
    }
    activePrice,err := store.GetCurrentPrice(ctx,menu.ID)
    if err != nil { t.Fatal(err) }
    publishPath := "/v1/operator/pricing/menus/"+menu.ID+"/publish"
    publishPayload := map[string]any{"amount_minor":5200,"currency":"USD","expected_active_version_id":activePrice.ID}
    publishResponse,publishBody := call(http.MethodPost,publishPath,tokens["operator"],"mvp-price-publish-1-"+suffix,publishPayload)
    if publishResponse.Code != http.StatusCreated || publishBody["created"] != true {
        t.Fatalf("operator price publication: status=%d body=%s",publishResponse.Code,publishResponse.Body.String())
    }
    publishedVersion := publishBody["version"].(map[string]any)
    if publishedVersion["amount_minor"] != float64(5200) || publishedVersion["currency"] != "USD" {
        t.Fatalf("published version does not match request: %#v",publishedVersion)
    }
    publishReplay,publishReplayBody := call(http.MethodPost,publishPath,tokens["operator"],"mvp-price-publish-1-"+suffix,publishPayload)
    if publishReplay.Code != http.StatusOK || publishReplayBody["created"] != false ||
        publishReplayBody["version"].(map[string]any)["id"] != publishedVersion["id"] {
        t.Fatalf("price publication idempotent replay: status=%d body=%s",publishReplay.Code,publishReplay.Body.String())
    }
    changedPublishPayload := map[string]any{"amount_minor":5300,"currency":"USD","expected_active_version_id":activePrice.ID}
    changedPublish,_ := call(http.MethodPost,publishPath,tokens["operator"],"mvp-price-publish-1-"+suffix,changedPublishPayload)
    if changedPublish.Code != http.StatusConflict {
        t.Fatalf("changed price publication payload under same key must conflict: status=%d",changedPublish.Code)
    }
    stalePublish,_ := call(http.MethodPost,publishPath,tokens["operator"],"mvp-price-publish-stale-"+suffix,publishPayload)
    if stalePublish.Code != http.StatusConflict {
        t.Fatalf("stale expected active version must conflict: status=%d body=%s",stalePublish.Code,stalePublish.Body.String())
    }
    forbiddenPublish,_ := call(http.MethodPost,publishPath,tokens["customer"],"mvp-price-publish-forbidden-"+suffix,publishPayload)
    if forbiddenPublish.Code != http.StatusForbidden {
        t.Fatalf("customer must not publish prices: status=%d",forbiddenPublish.Code)
    }

    afterPriceInput := map[string]any{
        "menu_id":menu.ID,"scheduled_at":time.Now().UTC().Add(6*time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano),
        "country_code":marketCode,"region_code":"test-region","city_code":"test-city","area_code":"test-area",
    }
    afterPriceResponse,afterPriceBody := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-after-price-"+suffix,afterPriceInput)
    if afterPriceResponse.Code != http.StatusCreated ||
        afterPriceBody["order"].(map[string]any)["amount_minor"] != float64(5200) {
        t.Fatalf("new order must snapshot newly published active price: status=%d body=%s",afterPriceResponse.Code,afterPriceResponse.Body.String())
    }
    updatedCatalogResponse,updatedCatalog := call(http.MethodGet,"/v1/catalog","","",nil)
    if updatedCatalogResponse.Code != http.StatusOK || updatedCatalog["items"].([]any)[0].(map[string]any)["amount_minor"] != float64(5200) {
        t.Fatalf("customer catalog must expose the newly active price: status=%d body=%s",updatedCatalogResponse.Code,updatedCatalogResponse.Body.String())
    }
    originalTimelineResponse,originalTimeline := call(http.MethodGet,"/v1/orders/"+orderID,tokens["customer"],"",nil)
    if originalTimelineResponse.Code != http.StatusOK || originalTimeline["order"].(map[string]any)["amount_minor"] != float64(4500) {
        t.Fatalf("existing order must retain its immutable original price snapshot: status=%d body=%s",originalTimelineResponse.Code,originalTimelineResponse.Body.String())
    }

    afterPriceOrderID := afterPriceBody["order"].(map[string]any)["id"].(string)
    variationDispatch,variationDispatchBody := call(http.MethodPost,"/v1/operator/orders/"+afterPriceOrderID+"/dispatch",tokens["operator"],"",nil)
    if variationDispatch.Code != http.StatusCreated {
        t.Fatalf("dispatch variation workflow order: status=%d body=%s",variationDispatch.Code,variationDispatch.Body.String())
    }
    variationOfferID := variationDispatchBody["offers"].([]any)[0].(map[string]any)["id"].(string)
    variationAccept,_ := call(http.MethodPost,"/v1/professional/offers/"+variationOfferID+"/accept",tokens["professional"],"",nil)
    if variationAccept.Code != http.StatusOK {
        t.Fatalf("accept variation workflow order: status=%d body=%s",variationAccept.Code,variationAccept.Body.String())
    }
    quotePayload := map[string]any{
        "scope":"Replace the damaged outdoor fixture",
        "expires_at":time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano),
        "lines":[]map[string]any{{"code":"labor","description":"Electrical labor","quantity":1,"unit_amount_minor":6000}},
        "evidence":[]map[string]any{{"kind":"photo","reference":"evidence://orders/"+afterPriceOrderID+"/fixture-before"}},
    }
    quoteCreatePath := "/v1/professional/orders/"+afterPriceOrderID+"/quotes"
    quoteCreateKey := "mvp-quote-create-"+suffix
    quoteCreate,quoteCreateBody := call(http.MethodPost,quoteCreatePath,tokens["professional"],quoteCreateKey,quotePayload)
    if quoteCreate.Code != http.StatusCreated || quoteCreateBody["created"] != true {
        t.Fatalf("professional creates inspection quote: status=%d body=%s",quoteCreate.Code,quoteCreate.Body.String())
    }
    firstQuote := quoteCreateBody["quote"].(map[string]any)
    firstQuoteID := firstQuote["id"].(string)
    quoteReplay,quoteReplayBody := call(http.MethodPost,quoteCreatePath,tokens["professional"],quoteCreateKey,quotePayload)
    if quoteReplay.Code != http.StatusOK || quoteReplayBody["created"] != false ||
        quoteReplayBody["quote"].(map[string]any)["id"] != firstQuoteID {
        t.Fatalf("quote creation exact idempotent replay: status=%d body=%s",quoteReplay.Code,quoteReplay.Body.String())
    }
    changedQuotePayload := map[string]any{
        "scope":"Replace the damaged outdoor fixture",
        "expires_at":quotePayload["expires_at"],
        "lines":[]map[string]any{{"code":"labor","description":"Electrical labor","quantity":1,"unit_amount_minor":6001}},
        "evidence":[]map[string]any{{"kind":"photo","reference":"evidence://orders/"+afterPriceOrderID+"/fixture-before"}},
    }
    changedQuote,_ := call(http.MethodPost,quoteCreatePath,tokens["professional"],quoteCreateKey,changedQuotePayload)
    if changedQuote.Code != http.StatusConflict {
        t.Fatalf("same quote idempotency key with changed payload must conflict: status=%d",changedQuote.Code)
    }
    firstRejectPath := "/v1/orders/"+afterPriceOrderID+"/quotes/"+firstQuoteID+"/reject"
    firstRejectPayload := map[string]string{"reason":"Customer declined the initial inspection scope"}
    firstReject,firstRejectBody := call(http.MethodPost,firstRejectPath,tokens["customer"],"",firstRejectPayload)
    if firstReject.Code != http.StatusOK || firstRejectBody["decision"].(map[string]any)["action"] != "rejected" {
        t.Fatalf("customer rejects inspection quote: status=%d body=%s",firstReject.Code,firstReject.Body.String())
    }
    firstRejectReplay,firstRejectReplayBody := call(http.MethodPost,firstRejectPath,tokens["customer"],"",firstRejectPayload)
    if firstRejectReplay.Code != http.StatusOK ||
        firstRejectReplayBody["decision"].(map[string]any)["id"] != firstRejectBody["decision"].(map[string]any)["id"] {
        t.Fatalf("quote rejection exact replay: status=%d body=%s",firstRejectReplay.Code,firstRejectReplay.Body.String())
    }

    secondQuoteKey := "mvp-quote-create-revision-2-"+suffix
    secondQuoteCreate,secondQuoteBody := call(http.MethodPost,quoteCreatePath,tokens["professional"],secondQuoteKey,quotePayload)
    if secondQuoteCreate.Code != http.StatusCreated || secondQuoteBody["created"] != true {
        t.Fatalf("professional creates revised quote after rejection: status=%d body=%s",secondQuoteCreate.Code,secondQuoteCreate.Body.String())
    }
    workflowQuoteID := secondQuoteBody["quote"].(map[string]any)["id"].(string)
    customerQuotes,customerQuotesBody := call(http.MethodGet,"/v1/orders/"+afterPriceOrderID+"/quotes",tokens["customer"],"",nil)
    if customerQuotes.Code != http.StatusOK || len(customerQuotesBody["quotes"].([]any)) != 2 {
        t.Fatalf("customer lists immutable quote history: status=%d body=%s",customerQuotes.Code,customerQuotes.Body.String())
    }
    professionalQuotes,professionalQuotesBody := call(http.MethodGet,"/v1/professional/orders/"+afterPriceOrderID+"/quotes",tokens["professional"],"",nil)
    if professionalQuotes.Code != http.StatusOK || len(professionalQuotesBody["quotes"].([]any)) != 2 {
        t.Fatalf("assigned professional lists authored quote history: status=%d body=%s",professionalQuotes.Code,professionalQuotes.Body.String())
    }
    otherCustomerQuotes,_ := call(http.MethodGet,"/v1/orders/"+afterPriceOrderID+"/quotes",tokens["other"],"",nil)
    if otherCustomerQuotes.Code != http.StatusForbidden {
        t.Fatalf("unrelated customer cannot read inspection quote history: status=%d",otherCustomerQuotes.Code)
    }

    approveQuotePath := "/v1/orders/"+afterPriceOrderID+"/quotes/"+workflowQuoteID+"/approve"
    quoteApproval,quoteApprovalBody := call(http.MethodPost,approveQuotePath,tokens["customer"],"",nil)
    if quoteApproval.Code != http.StatusOK || quoteApprovalBody["decision"].(map[string]any)["action"] != "approved" {
        t.Fatalf("customer approves inspection quote: status=%d body=%s",quoteApproval.Code,quoteApproval.Body.String())
    }
    quoteApprovalReplay,quoteApprovalReplayBody := call(http.MethodPost,approveQuotePath,tokens["customer"],"",nil)
    if quoteApprovalReplay.Code != http.StatusOK ||
        quoteApprovalReplayBody["decision"].(map[string]any)["id"] != quoteApprovalBody["decision"].(map[string]any)["id"] {
        t.Fatalf("quote approval exact replay: status=%d body=%s",quoteApprovalReplay.Code,quoteApprovalReplay.Body.String())
    }
    acceptQuotePath := "/v1/professional/orders/"+afterPriceOrderID+"/quotes/"+workflowQuoteID+"/accept"
    quoteAcceptance,quoteAcceptanceBody := call(http.MethodPost,acceptQuotePath,tokens["professional"],"",nil)
    if quoteAcceptance.Code != http.StatusOK || quoteAcceptanceBody["decision"].(map[string]any)["action"] != "accepted" {
        t.Fatalf("assigned professional accepts customer-approved quote: status=%d body=%s",quoteAcceptance.Code,quoteAcceptance.Body.String())
    }

    var outboxBefore int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1`,afterPriceOrderID).Scan(&outboxBefore); err!=nil { t.Fatal(err) }
    proposalPath := "/v1/professional/orders/"+afterPriceOrderID+"/quotes/"+workflowQuoteID+"/variations"
    proposalPayload := map[string]any{
        "scope_delta":"Add weatherproof junction cover",
        "reason":"Customer requested outdoor weather protection",
        "amount_delta_minor":500,
        "expires_at":time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano),
    }
    proposalResponse,proposalBody := call(http.MethodPost,proposalPath,tokens["professional"],"mvp-variation-proposal-"+suffix,proposalPayload)
    if proposalResponse.Code != http.StatusCreated || proposalBody["replayed"] != false {
        t.Fatalf("professional proposes order variation: status=%d body=%s",proposalResponse.Code,proposalResponse.Body.String())
    }
    proposalObject := proposalBody["variation"].(map[string]any)
    variationID := proposalObject["id"].(string)
    if proposalObject["proposed_total_minor"] != float64(6500) ||
        proposalBody["before"].(map[string]any)["amount_minor"] != float64(6000) ||
        proposalBody["after"].(map[string]any)["amount_minor"] != float64(6500) {
        t.Fatalf("variation must preserve before/after order price snapshots: %#v",proposalBody)
    }
    proposalReplay,proposalReplayBody := call(http.MethodPost,proposalPath,tokens["professional"],"mvp-variation-proposal-"+suffix,proposalPayload)
    if proposalReplay.Code != http.StatusOK || proposalReplayBody["replayed"] != true ||
        proposalReplayBody["variation"].(map[string]any)["id"] != variationID {
        t.Fatalf("variation proposal idempotent replay: status=%d body=%s",proposalReplay.Code,proposalReplay.Body.String())
    }
    changedProposalPayload := map[string]any{
        "scope_delta":"Add weatherproof junction cover",
        "reason":"Customer requested outdoor weather protection",
        "amount_delta_minor":501,
        "expires_at":proposalPayload["expires_at"],
    }
    changedProposal,_ := call(http.MethodPost,proposalPath,tokens["professional"],"mvp-variation-proposal-"+suffix,changedProposalPayload)
    if changedProposal.Code != http.StatusConflict {
        t.Fatalf("same variation idempotency key with changed payload must conflict: status=%d",changedProposal.Code)
    }
    customerVariations,customerVariationsBody := call(http.MethodGet,"/v1/orders/"+afterPriceOrderID+"/variations",tokens["customer"],"",nil)
    if customerVariations.Code != http.StatusOK || len(customerVariationsBody["variations"].([]any)) != 1 {
        t.Fatalf("customer reads proposed order variations: status=%d body=%s",customerVariations.Code,customerVariations.Body.String())
    }
    professionalVariations,professionalVariationsBody := call(http.MethodGet,"/v1/professional/orders/"+afterPriceOrderID+"/variations",tokens["professional"],"",nil)
    if professionalVariations.Code != http.StatusOK || len(professionalVariationsBody["variations"].([]any)) != 1 {
        t.Fatalf("assigned professional reads order variations: status=%d body=%s",professionalVariations.Code,professionalVariations.Body.String())
    }
    otherVariations,_ := call(http.MethodGet,"/v1/orders/"+afterPriceOrderID+"/variations",tokens["other"],"",nil)
    if otherVariations.Code != http.StatusForbidden {
        t.Fatalf("unrelated customer cannot read order variations: status=%d",otherVariations.Code)
    }
    approvePath := "/v1/orders/"+afterPriceOrderID+"/variations/"+variationID+"/approve"
    approveResponse,approveBody := call(http.MethodPost,approvePath,tokens["customer"],"mvp-variation-approval-"+suffix,nil)
    if approveResponse.Code != http.StatusCreated || approveBody["decision"].(map[string]any)["action"] != "approved" {
        t.Fatalf("customer approves order variation: status=%d body=%s",approveResponse.Code,approveResponse.Body.String())
    }
    approveReplay,approveReplayBody := call(http.MethodPost,approvePath,tokens["customer"],"mvp-variation-approval-"+suffix,nil)
    if approveReplay.Code != http.StatusOK || approveReplayBody["replayed"] != true ||
        approveReplayBody["decision"].(map[string]any)["id"] != approveBody["decision"].(map[string]any)["id"] {
        t.Fatalf("variation approval idempotent replay: status=%d body=%s",approveReplay.Code,approveReplay.Body.String())
    }
    var orderAmount int64
    if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,afterPriceOrderID).Scan(&orderAmount); err!=nil || orderAmount!=6500 {
        t.Fatalf("approved variation applies the order price exactly once: amount=%d err=%v",orderAmount,err)
    }

    secondProposalPayload := map[string]any{
        "scope_delta":"Remove optional weather shield",
        "reason":"Customer declined the optional accessory",
        "amount_delta_minor":-100,
        "expires_at":time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond).Format(time.RFC3339Nano),
    }
    secondProposal,secondProposalBody := call(http.MethodPost,proposalPath,tokens["professional"],"mvp-variation-proposal-2-"+suffix,secondProposalPayload)
    if secondProposal.Code != http.StatusCreated {
        t.Fatalf("propose second order variation: status=%d body=%s",secondProposal.Code,secondProposal.Body.String())
    }
    secondVariationID := secondProposalBody["variation"].(map[string]any)["id"].(string)
    rejectPath := "/v1/orders/"+afterPriceOrderID+"/variations/"+secondVariationID+"/reject"
    rejectPayload := map[string]string{"reason":"Customer declined the optional accessory"}
    rejectResponse,rejectBody := call(http.MethodPost,rejectPath,tokens["customer"],"mvp-variation-rejection-"+suffix,rejectPayload)
    if rejectResponse.Code != http.StatusCreated || rejectBody["decision"].(map[string]any)["action"] != "rejected" {
        t.Fatalf("customer rejects order variation: status=%d body=%s",rejectResponse.Code,rejectResponse.Body.String())
    }
    rejectReplay,rejectReplayBody := call(http.MethodPost,rejectPath,tokens["customer"],"mvp-variation-rejection-"+suffix,rejectPayload)
    if rejectReplay.Code != http.StatusOK || rejectReplayBody["replayed"] != true {
        t.Fatalf("variation rejection idempotent replay: status=%d body=%s",rejectReplay.Code,rejectReplay.Body.String())
    }
    changedReject,_ := call(http.MethodPost,rejectPath,tokens["customer"],"mvp-variation-rejection-"+suffix,
        map[string]string{"reason":"Changed rejection reason"})
    if changedReject.Code != http.StatusConflict {
        t.Fatalf("same rejection key with changed reason must conflict: status=%d",changedReject.Code)
    }
    if err=pool.QueryRow(ctx,`SELECT amount_minor FROM orders WHERE id=$1`,afterPriceOrderID).Scan(&orderAmount); err!=nil || orderAmount!=6500 {
        t.Fatalf("rejected variation must not change the order amount: amount=%d err=%v",orderAmount,err)
    }
    var outboxAfter int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM outbox_events WHERE aggregate_id=$1`,afterPriceOrderID).Scan(&outboxAfter); err!=nil { t.Fatal(err) }
    if outboxAfter!=outboxBefore {
        t.Fatalf("variation proposal/decision must not emit new order events before downstream compatibility: before=%d after=%d",outboxBefore,outboxAfter)
    }
    // Two accepted orders for the same provider ensure assignment IDs never cross rows.
    projectionSchedule := now.Add(8 * time.Hour).Truncate(time.Microsecond)
    projectionOrderInput := map[string]any{
        "menu_id":menu.ID,
        "scheduled_at":projectionSchedule.Format(time.RFC3339Nano),
        "country_code":marketCode,
        "region_code":"test-region",
        "city_code":"test-city",
        "area_code":"test-area",
    }
    projectionOrderResponse,projectionOrderBody := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-projection-"+suffix,projectionOrderInput)
    if projectionOrderResponse.Code != http.StatusCreated {
        t.Fatalf("create second professional projection order: status=%d body=%s",projectionOrderResponse.Code,projectionOrderResponse.Body.String())
    }
    projectionOrderID := projectionOrderBody["order"].(map[string]any)["id"].(string)
    projectionDispatch,projectionDispatchBody := call(http.MethodPost,"/v1/operator/orders/"+projectionOrderID+"/dispatch",tokens["operator"],"",nil)
    if projectionDispatch.Code != http.StatusCreated {
        t.Fatalf("dispatch second professional projection order: status=%d body=%s",projectionDispatch.Code,projectionDispatch.Body.String())
    }
    projectionOffers,ok := projectionDispatchBody["offers"].([]any)
    if !ok || len(projectionOffers) != 1 {
        t.Fatalf("second order must have one eligible professional offer: %#v",projectionDispatchBody)
    }
    projectionOfferID := projectionOffers[0].(map[string]any)["id"].(string)
    projectionAccept,projectionAcceptBody := call(http.MethodPost,"/v1/professional/offers/"+projectionOfferID+"/accept",tokens["professional"],"",nil)
    if projectionAccept.Code != http.StatusOK {
        t.Fatalf("accept second professional projection offer: status=%d body=%s",projectionAccept.Code,projectionAccept.Body.String())
    }
    projectionAssignment := projectionAcceptBody["assignment"].(map[string]any)
    projectionAssignmentID := projectionAssignment["id"].(string)

    projectionScheduleTwo := now.Add(10 * time.Hour).Truncate(time.Microsecond)
    projectionOrderInputTwo := map[string]any{
        "menu_id":menu.ID,
        "scheduled_at":projectionScheduleTwo.Format(time.RFC3339Nano),
        "country_code":marketCode,
        "region_code":"test-region",
        "city_code":"test-city",
        "area_code":"test-area",
    }
    projectionOrderResponseTwo,projectionOrderBodyTwo := call(http.MethodPost,"/v1/orders",tokens["customer"],"mvp-order-projection-two-"+suffix,projectionOrderInputTwo)
    if projectionOrderResponseTwo.Code != http.StatusCreated {
        t.Fatalf("create third professional projection order: status=%d body=%s",projectionOrderResponseTwo.Code,projectionOrderResponseTwo.Body.String())
    }
    projectionOrderIDTwo := projectionOrderBodyTwo["order"].(map[string]any)["id"].(string)
    projectionDispatchTwo,projectionDispatchBodyTwo := call(http.MethodPost,"/v1/operator/orders/"+projectionOrderIDTwo+"/dispatch",tokens["operator"],"",nil)
    if projectionDispatchTwo.Code != http.StatusCreated {
        t.Fatalf("dispatch third professional projection order: status=%d body=%s",projectionDispatchTwo.Code,projectionDispatchTwo.Body.String())
    }
    projectionOffersTwo,ok := projectionDispatchBodyTwo["offers"].([]any)
    if !ok || len(projectionOffersTwo) != 1 {
        t.Fatalf("third order must have one eligible professional offer: %#v",projectionDispatchBodyTwo)
    }
    projectionOfferIDTwo := projectionOffersTwo[0].(map[string]any)["id"].(string)
    projectionAcceptTwo,projectionAcceptBodyTwo := call(http.MethodPost,"/v1/professional/offers/"+projectionOfferIDTwo+"/accept",tokens["professional"],"",nil)
    if projectionAcceptTwo.Code != http.StatusOK {
        t.Fatalf("accept third professional projection offer: status=%d body=%s",projectionAcceptTwo.Code,projectionAcceptTwo.Body.String())
    }
    projectionAssignmentTwo := projectionAcceptBodyTwo["assignment"].(map[string]any)
    projectionAssignmentIDTwo := projectionAssignmentTwo["id"].(string)

    // Simulate a pre-dispatch-assignment legacy row. It is inserted as historical
    // state, without mutating the append-only dispatch_assignments table.
    legacyOrderID := "legacy-professional-order-" + suffix
    legacyOrderKey := "legacy-professional-order-key-" + suffix
    legacyInsert, err := pool.Exec(ctx,`
        INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,price_version_id,
            scheduled_at,country_code,region_code,city_code,area_code,tenant_id,assigned_provider_id,
            saved_address_id,order_address_snapshot,order_address_snapshot_at)
        SELECT $2,customer_id,$3,amount_minor,currency,'accepted',price_version_id,
            $4,country_code,region_code,city_code,area_code,tenant_id,$5,
            saved_address_id,order_address_snapshot,order_address_snapshot_at
        FROM orders WHERE id=$1
    `,orderID,legacyOrderID,legacyOrderKey,now.Add(3*time.Hour),profile.ID)
    if err != nil {
        t.Fatal(err)
    }
    if legacyInsert.RowsAffected() != 1 {
        t.Fatalf("expected one legacy assigned order fixture, got %d",legacyInsert.RowsAffected())
    }
    legacyOrdersResponse, legacyOrdersBody := call(http.MethodGet,"/v1/professional/orders",tokens["professional"],"",nil)
    if legacyOrdersResponse.Code != http.StatusOK {
        t.Fatalf("legacy professional order remains visible: status=%d body=%s",legacyOrdersResponse.Code,legacyOrdersResponse.Body.String())
    }
    legacyOrder := findProfessionalOrder(legacyOrdersBody,legacyOrderID)
    if legacyOrder == nil {
        t.Fatalf("legacy assigned order was dropped from professional projection: %#v",legacyOrdersBody)
    }
    if _, ok := legacyOrder["assignment_id"]; ok {
        t.Fatalf("legacy order without assignment row must omit assignment_id: %#v",legacyOrder)
    }
    if _, ok := legacyOrder["offer_id"]; ok {
        t.Fatalf("legacy order without assignment row must omit offer_id: %#v",legacyOrder)
    }

    projectionListResponse,projectionListBody := call(http.MethodGet,"/v1/professional/orders",tokens["professional"],"",nil)
    if projectionListResponse.Code != http.StatusOK {
        t.Fatalf("list multiple assigned professional orders: status=%d body=%s",projectionListResponse.Code,projectionListResponse.Body.String())
    }
    projectionItems,ok := projectionListBody["orders"].([]any)
    if !ok || len(projectionItems) != 4 {
        t.Fatalf("each assigned order and the legacy row must appear exactly once: %#v",projectionListBody)
    }
    afterPriceProjection := findProfessionalOrder(projectionListBody,afterPriceOrderID)
    if afterPriceProjection == nil || afterPriceProjection["assignment_id"] == nil || afterPriceProjection["offer_id"] == nil {
        t.Fatalf("the accepted post-price order must retain its assignment context: %#v",projectionListBody)
    }
    legacyProjectionAtEnd := findProfessionalOrder(projectionListBody,legacyOrderID)
    if legacyProjectionAtEnd == nil {
        t.Fatalf("legacy assigned order must remain visible after subsequent dispatches: %#v",projectionListBody)
    }
    if _, ok := legacyProjectionAtEnd["assignment_id"]; ok {
        t.Fatalf("legacy order must not gain a fabricated assignment ID: %#v",legacyProjectionAtEnd)
    }
    if _, ok := legacyProjectionAtEnd["offer_id"]; ok {
        t.Fatalf("legacy order must not gain a fabricated offer ID: %#v",legacyProjectionAtEnd)
    }
    firstProjection := findProfessionalOrder(projectionListBody,projectionOrderID)
    secondProjection := findProfessionalOrder(projectionListBody,projectionOrderIDTwo)
    if firstProjection == nil || firstProjection["assignment_id"] != projectionAssignmentID || firstProjection["offer_id"] != projectionOfferID {
        t.Fatalf("first order must retain its own assignment context: %#v",projectionListBody)
    }
    if secondProjection == nil || secondProjection["assignment_id"] != projectionAssignmentIDTwo || secondProjection["offer_id"] != projectionOfferIDTwo {
        t.Fatalf("second order must retain its own assignment context: %#v",projectionListBody)
    }

    var serviceAreaID string
    if err=pool.QueryRow(ctx,`SELECT id FROM provider_service_areas WHERE provider_id=$1 AND active=true ORDER BY created_at LIMIT 1`,profile.ID).Scan(&serviceAreaID);err!=nil {
        t.Fatalf("load professional service-area reference: %v",err)
    }
    availabilityCall:=func(method,etag string,payload any)(*httptest.ResponseRecorder,map[string]any) {
        var body bytes.Buffer
        if payload!=nil {
            if encodeErr:=json.NewEncoder(&body).Encode(payload);encodeErr!=nil { t.Fatal(encodeErr) }
        }
        req:=httptest.NewRequest(method,"/v1/professional/availability",&body)
        req.Header.Set("Authorization","Bearer "+tokens["professional"])
        if etag!="" { req.Header.Set("If-Match",etag) }
        rec:=httptest.NewRecorder()
        handler.ServeHTTP(rec,req)
        var decoded map[string]any
        _=json.Unmarshal(rec.Body.Bytes(),&decoded)
        return rec,decoded
    }
    unauthenticatedAvailabilityReq:=httptest.NewRequest(http.MethodGet,"/v1/professional/availability",nil)
    unauthenticatedAvailabilityRec:=httptest.NewRecorder()
    handler.ServeHTTP(unauthenticatedAvailabilityRec,unauthenticatedAvailabilityReq)
    if unauthenticatedAvailabilityRec.Code!=http.StatusUnauthorized {
        t.Fatalf("unauthenticated availability access must return 401: status=%d body=%s",unauthenticatedAvailabilityRec.Code,unauthenticatedAvailabilityRec.Body.String())
    }
    emptyAvailability,emptyAvailabilityBody:=call(http.MethodGet,"/v1/professional/availability",tokens["professional"],"",nil)
    if emptyAvailability.Code!=http.StatusOK || emptyAvailability.Header().Get("ETag")!=strconv.Quote("0") || emptyAvailabilityBody["schedule"]!=nil {
        t.Fatalf("empty professional availability: status=%d headers=%v body=%#v",emptyAvailability.Code,emptyAvailability.Header(),emptyAvailabilityBody)
    }
    scheduleInput:=ProviderAvailabilityScheduleInput{
        Timezone:"UTC",
        WeeklyWindows:[]ProviderWeeklyAvailabilityWindow{{ServiceAreaID:serviceAreaID,Weekday:1,StartTime:"09:00",EndTime:"17:00"}},
        Exceptions:[]ProviderAvailabilityException{},
    }
    createdSchedule,createdScheduleBody:=availabilityCall(http.MethodPut,strconv.Quote("0"),scheduleInput)
    if createdSchedule.Code!=http.StatusOK || createdSchedule.Header().Get("ETag")!=strconv.Quote("1") {
        t.Fatalf("create professional availability: status=%d body=%s",createdSchedule.Code,createdSchedule.Body.String())
    }
    scheduleObject,ok:=createdScheduleBody["schedule"].(map[string]any)
    if !ok || scheduleObject["version"]!=float64(1) || scheduleObject["enabled"]!=true {
        t.Fatalf("created availability schedule response: %#v",createdScheduleBody)
    }
    replaySchedule,_:=availabilityCall(http.MethodPut,strconv.Quote("0"),scheduleInput)
    if replaySchedule.Code!=http.StatusOK || replaySchedule.Header().Get("ETag")!=strconv.Quote("1") {
        t.Fatalf("idempotent availability retry: status=%d body=%s",replaySchedule.Code,replaySchedule.Body.String())
    }
    staleInput:=scheduleInput
    staleInput.WeeklyWindows=append([]ProviderWeeklyAvailabilityWindow(nil),scheduleInput.WeeklyWindows...)
    staleInput.WeeklyWindows[0].EndTime="18:00"
    staleSchedule,_:=availabilityCall(http.MethodPut,strconv.Quote("0"),staleInput)
    if staleSchedule.Code!=http.StatusConflict {
        t.Fatalf("stale availability update must conflict: status=%d body=%s",staleSchedule.Code,staleSchedule.Body.String())
    }
    var bookingsBeforePause int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE provider_id=$1`,profile.ID).Scan(&bookingsBeforePause);err!=nil { t.Fatal(err) }
    pausedSchedule,pausedScheduleBody:=availabilityCall(http.MethodDelete,strconv.Quote("1"),nil)
    if pausedSchedule.Code!=http.StatusOK || pausedSchedule.Header().Get("ETag")!=strconv.Quote("2") {
        t.Fatalf("pause professional availability: status=%d body=%s",pausedSchedule.Code,pausedSchedule.Body.String())
    }
    pausedObject,ok:=pausedScheduleBody["schedule"].(map[string]any)
    if !ok || pausedObject["version"]!=float64(2) || pausedObject["enabled"]!=false {
        t.Fatalf("paused availability schedule response: %#v",pausedScheduleBody)
    }
    pauseReplay,_:=availabilityCall(http.MethodDelete,strconv.Quote("1"),nil)
    if pauseReplay.Code!=http.StatusOK || pauseReplay.Header().Get("ETag")!=strconv.Quote("2") {
        t.Fatalf("idempotent pause retry: status=%d body=%s",pauseReplay.Code,pauseReplay.Body.String())
    }
    var bookingsAfterPause,auditRows int
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_bookings WHERE provider_id=$1`,profile.ID).Scan(&bookingsAfterPause);err!=nil { t.Fatal(err) }
    if bookingsAfterPause!=bookingsBeforePause { t.Fatalf("pausing future availability changed existing bookings: before=%d after=%d",bookingsBeforePause,bookingsAfterPause) }
    if err=pool.QueryRow(ctx,`SELECT count(*) FROM provider_availability_schedule_audit WHERE provider_id=$1`,profile.ID).Scan(&auditRows);err!=nil || auditRows!=2 {
        t.Fatalf("availability audit rows=%d err=%v; want create+pause only",auditRows,err)
    }
    forbiddenAvailability,_:=call(http.MethodGet,"/v1/professional/availability",tokens["customer"],"",nil)
    if forbiddenAvailability.Code!=http.StatusForbidden {
        t.Fatalf("non-professional availability access must be forbidden: status=%d body=%s",forbiddenAvailability.Code,forbiddenAvailability.Body.String())
    }

}
