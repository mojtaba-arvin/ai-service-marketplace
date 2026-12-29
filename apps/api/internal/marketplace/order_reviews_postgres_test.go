package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	reviewdomain "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/reviews"
)

func newOrderReviewPostgresPool(t *testing.T) (*pgxpool.Pool, context.Context) {
	t.Helper()
	dsn:=os.Getenv("TEST_DATABASE_URL")
	if dsn=="" { t.Skip("TEST_DATABASE_URL is not configured") }
	ctx,cancel:=context.WithTimeout(context.Background(),3*time.Minute)
	admin,err:=pgxpool.New(ctx,dsn)
	if err!=nil { cancel();t.Fatalf("create admin pool: %v",err) }
	if err=admin.Ping(ctx);err!=nil { admin.Close();cancel();t.Fatalf("ping PostgreSQL: %v",err) }
	schema:=fmt.Sprintf("order_reviews_test_%d",time.Now().UnixNano())
	if _,err=admin.Exec(ctx,"CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize());err!=nil {
		admin.Close();cancel();t.Fatalf("create test schema: %v",err)
	}
	config,err:=pgxpool.ParseConfig(dsn)
	if err!=nil { _,_=admin.Exec(ctx,"DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE");admin.Close();cancel();t.Fatal(err) }
	config.ConnConfig.RuntimeParams["search_path"]=schema+",public"
	pool,err:=pgxpool.NewWithConfig(ctx,config)
	if err!=nil { _,_=admin.Exec(ctx,"DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE");admin.Close();cancel();t.Fatal(err) }
	t.Cleanup(func(){
		pool.Close()
		cleanupCtx,cleanupCancel:=context.WithTimeout(context.Background(),15*time.Second)
		defer cleanupCancel()
		_,_=admin.Exec(cleanupCtx,"DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		admin.Close()
		cancel()
	})
	migrationDir:=filepath.Join("..","..","migrations")
	entries,err:=os.ReadDir(migrationDir)
	if err!=nil { t.Fatal(err) }
	for _,entry:=range entries {
		if entry.IsDir()||!strings.HasSuffix(entry.Name(),".sql"){continue}
		raw,readErr:=os.ReadFile(filepath.Join(migrationDir,entry.Name()))
		if readErr!=nil { t.Fatalf("read migration %s: %v",entry.Name(),readErr) }
		if _,err=execMigrationScript(ctx,pool,raw);err!=nil { t.Fatalf("apply migration %s: %v",entry.Name(),err) }
	}
	return pool,ctx
}

func seedOrderReviewIdentity(t *testing.T,ctx context.Context,pool *pgxpool.Pool,id,tenantID,role string) {
	t.Helper()
	phone:=fmt.Sprintf("+1555%07d",time.Now().UnixNano()%10000000)
	if _,err:=pool.Exec(ctx,`INSERT INTO phone_identities(id,phone_e164) VALUES($1,$2)`,id,phone);err!=nil {
		t.Fatalf("seed identity %s: %v",id,err)
	}
	if _,err:=pool.Exec(ctx,`
		INSERT INTO identity_memberships(id,identity_id,tenant_id,role)
		VALUES($1,$2,$3,$4)
	`,"review-membership-"+id,id,tenantID,role);err!=nil {
		t.Fatalf("seed %s membership: %v",role,err)
	}
}

func createOrderReviewLifecycle(t *testing.T,ctx context.Context,pool *pgxpool.Pool,
	orderID,tenantID,customerID,providerID string,customer,professional,operator Actor,disputed bool) {
	t.Helper()
	if _,err:=pool.Exec(ctx,`
		INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,assigned_provider_id)
		VALUES($1,$2,$1,2500,'OMR','requested',$3,$4)
	`,orderID,customerID,tenantID,providerID);err!=nil { t.Fatalf("insert order %s: %v",orderID,err) }
	tx,err:=pool.Begin(ctx)
	if err!=nil { t.Fatal(err) }
	steps:=[]struct{actor Actor;from,to OrderLifecycleState;reason string}{
		{customer,OrderLifecycleRequested,OrderLifecycleRequested,"order_created"},
		{operator,OrderLifecycleRequested,OrderLifecycleMatching,"dispatch_matching_started"},
		{operator,OrderLifecycleMatching,OrderLifecycleOffered,"dispatch_offer_created"},
		{professional,OrderLifecycleOffered,OrderLifecycleAccepted,"offer_accepted"},
		{professional,OrderLifecycleAccepted,OrderLifecycleInProgress,"work_started"},
		{professional,OrderLifecycleInProgress,OrderLifecycleCompletedByPro,"work_completed"},
		{customer,OrderLifecycleCompletedByPro,OrderLifecycleConfirmed,"customer_confirmed"},
	}
	for _,step:=range steps {
		if err=recordOrderLifecycleTransitionTx(ctx,tx,step.actor,orderID,step.from,step.to,step.reason);err!=nil {
			_ = tx.Rollback(ctx);t.Fatalf("transition %s to %s: %v",step.from,step.to,err)
		}
	}
	if disputed {
		if err=recordOrderLifecycleTransitionTx(ctx,tx,customer,orderID,OrderLifecycleConfirmed,OrderLifecycleDisputed,"order_disputed");err!=nil {
			_ = tx.Rollback(ctx);t.Fatalf("dispute order: %v",err)
		}
	}
	if err=tx.Commit(ctx);err!=nil { t.Fatalf("commit order lifecycle: %v",err) }
}


func callOrderReviewHTTP(t *testing.T,handler *Handler,method,path string,body []byte,idempotencyKey string) *httptest.ResponseRecorder {
	t.Helper()
	req:=httptest.NewRequest(method,path,bytes.NewReader(body))
	req.Header.Set("Authorization","Bearer test-session")
	if idempotencyKey!="" { req.Header.Set("Idempotency-Key",idempotencyKey) }
	recorder:=httptest.NewRecorder()
	handler.ServeHTTP(recorder,req)
	return recorder
}

func TestOrderReviewsBilateralIdempotencyModerationAppealAndDisputeReleasePostgres(t *testing.T) {
	pool,ctx:=newOrderReviewPostgresPool(t)
	tenantID:="reviews-tenant"
	customerID:="reviews-customer"
	professionalID:="reviews-professional"
	operator1ID:="reviews-operator-one"
	operator2ID:="reviews-operator-two"
	seedOrderReviewIdentity(t,ctx,pool,customerID,tenantID,string(RoleCustomer))
	seedOrderReviewIdentity(t,ctx,pool,professionalID,tenantID,string(RoleProfessional))
	seedOrderReviewIdentity(t,ctx,pool,operator1ID,tenantID,string(RoleOperator))
	seedOrderReviewIdentity(t,ctx,pool,operator2ID,tenantID,string(RoleOperator))
	outsiderCustomerID:="reviews-outsider-customer"
	outsiderProfessionalID:="reviews-outsider-professional"
	seedOrderReviewIdentity(t,ctx,pool,outsiderCustomerID,tenantID,string(RoleCustomer))
	seedOrderReviewIdentity(t,ctx,pool,outsiderProfessionalID,tenantID,string(RoleProfessional))

	operator1:=Actor{SubjectID:operator1ID,TenantID:tenantID,Role:RoleOperator}
	operator2:=Actor{SubjectID:operator2ID,TenantID:tenantID,Role:RoleOperator}
	if err:=ensureTestOperatorGrants(ctx,pool,operator1,ActionTrustReviewModerate,ActionTrustReviewAppeal);err!=nil { t.Fatalf("grant operator one: %v",err) }
	if err:=ensureTestOperatorGrants(ctx,pool,operator2,ActionTrustReviewModerate,ActionTrustReviewAppeal);err!=nil { t.Fatalf("grant operator two: %v",err) }
	customer:=Actor{SubjectID:customerID,TenantID:tenantID,Role:RoleCustomer}
	professional:=Actor{SubjectID:professionalID,TenantID:tenantID,Role:RoleProfessional}
	outsiderCustomer:=Actor{SubjectID:outsiderCustomerID,TenantID:tenantID,Role:RoleCustomer}
	outsiderProfessional:=Actor{SubjectID:outsiderProfessionalID,TenantID:tenantID,Role:RoleProfessional}
	providerID:="reviews-provider"
	if _,err:=pool.Exec(ctx,`
		INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name,active,verified_at,verified_by_identity_id)
		VALUES($1,$2,$3,'Verified test professional',true,now(),$4)
	`,providerID,professionalID,tenantID,operator1ID);err!=nil { t.Fatalf("insert provider profile: %v",err) }

	store:=&Store{DB:pool}
	order1:="reviews-order-one"
	createOrderReviewLifecycle(t,ctx,pool,order1,tenantID,customerID,providerID,customer,professional,operator1,false)
	if _,_,submitErr:=store.SubmitOrderReview(ctx,outsiderCustomer,order1,"review-outsider-customer",reviewdomain.Submission{Rating:5});!errors.Is(submitErr,ErrOrderReviewNotFound) {
		t.Fatalf("same-tenant nonparticipant customer submission error=%v, want not found",submitErr)
	}
	if _,_,submitErr:=store.SubmitOrderReview(ctx,outsiderProfessional,order1,"review-outsider-professional",reviewdomain.Submission{Rating:5});!errors.Is(submitErr,ErrOrderReviewNotFound) {
		t.Fatalf("unassigned same-tenant professional submission error=%v, want not found",submitErr)
	}
	if _,readErr:=store.GetOrderReviewPair(ctx,outsiderCustomer,order1);!errors.Is(readErr,ErrOrderReviewNotFound) {
		t.Fatalf("same-tenant nonparticipant read error=%v, want not found",readErr)
	}
	customerInput:=reviewdomain.Submission{Rating:5,Text:"Excellent work",EvidenceRefs:[]string{"private-evidence-001"}}
	customerReview,created,err:=store.SubmitOrderReview(ctx,customer,order1,"review-customer-001",customerInput)
	if err!=nil||!created { t.Fatalf("submit customer review: created=%v err=%v",created,err) }
	if customerReview.PolicyVersion!="order-review-v1" { t.Fatalf("policy version = %q",customerReview.PolicyVersion) }
	replayed,created,err:=store.SubmitOrderReview(ctx,customer,order1,"review-customer-001",customerInput)
	if err!=nil||created||replayed.ID!=customerReview.ID { t.Fatalf("idempotent replay: created=%v id=%s err=%v",created,replayed.ID,err) }
	changed:=customerInput;changed.Rating=4
	if _,_,err=store.SubmitOrderReview(ctx,customer,order1,"review-customer-001",changed);!errors.Is(err,ErrOrderReviewConflict) {
		t.Fatalf("changed idempotent payload error=%v, want conflict",err)
	}
	if _,_,err=store.SubmitOrderReview(ctx,customer,order1,"review-customer-002",customerInput);!errors.Is(err,ErrOrderReviewConflict) {
		t.Fatalf("second customer review error=%v, want one-per-direction conflict",err)
	}
	if _,_,err=store.SubmitOrderReview(ctx,customer,order1,"review-invalid-rating",reviewdomain.Submission{Rating:0});!errors.Is(err,reviewdomain.ErrInvalidRating) {
		t.Fatalf("invalid rating error=%v",err)
	}
	professionalReview,created,err:=store.SubmitOrderReview(ctx,professional,order1,"review-professional-001",reviewdomain.Submission{Rating:5,Text:"Clear communication"})
	if err!=nil||!created { t.Fatalf("submit professional review: created=%v err=%v",created,err) }
	if _,err=pool.Exec(ctx,`UPDATE order_reviews SET review_text='tampered' WHERE id=$1`,customerReview.ID);err==nil {
		t.Fatal("submitted review content must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE order_reviews SET moderation_status='approved',moderated_by_identity_id=$2,moderation_reason='bypass',updated_at=now() WHERE id=$1`,customerReview.ID,operator1ID);err==nil {
		t.Fatal("review moderation state must require an append-only audit event")
	}

	own,err:=store.GetOrderReviewPair(ctx,customer,order1)
	if err!=nil||len(own)!=1||own[0].ID!=customerReview.ID { t.Fatalf("customer pre-release visibility: items=%+v err=%v",own,err) }
	own,err=store.GetOrderReviewPair(ctx,professional,order1)
	if err!=nil||len(own)!=1||own[0].ID!=professionalReview.ID { t.Fatalf("professional pre-release visibility: items=%+v err=%v",own,err) }
	page,err:=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=0||len(page.Items)!=0 { t.Fatalf("unmoderated reviews became public: page=%+v err=%v",page,err) }

	if _,err=store.ModerateOrderReview(ctx,operator1,customerReview.ID,"approve","customer review passed moderation");err!=nil { t.Fatalf("approve customer review: %v",err) }
	queue,err:=store.ListOrderReviewModerationQueue(ctx,operator1)
	if err!=nil||len(queue)!=1||queue[0].ID!=professionalReview.ID { t.Fatalf("moderation queue after one approval: %+v err=%v",queue,err) }
	if _,err=store.ModerateOrderReview(ctx,operator1,professionalReview.ID,"approve","professional review passed moderation");err!=nil { t.Fatalf("approve professional review: %v",err) }
	page,err=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=1||page.Summary.AverageRating!=5||len(page.Items)!=1 { t.Fatalf("approved bilateral pair not public: page=%+v err=%v",page,err) }
	publicJSON,_:=json.Marshal(page)
	if strings.Contains(string(publicJSON),"reviewer_identity_id")||strings.Contains(string(publicJSON),"evidence_refs")||strings.Contains(string(publicJSON),customerID) {
		t.Fatalf("public provider review leaked private identity/evidence: %s",publicJSON)
	}
	pair,err:=store.GetOrderReviewPair(ctx,customer,order1)
	if err!=nil||len(pair)!=2 { t.Fatalf("published participant pair: items=%+v err=%v",pair,err) }
	for _,item:=range pair { if item.ID!=customerReview.ID&&len(item.EvidenceRefs)!=0 { t.Fatalf("counterpart evidence leaked: %+v",item) } }

	if _,err=store.ModerateOrderReview(ctx,operator1,customerReview.ID,"hide","later abuse report");err!=nil { t.Fatalf("hide published review: %v",err) }
	page,err=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=0 { t.Fatalf("hidden review still contributes publicly: %+v err=%v",page,err) }
	appeal,err:=store.SubmitOrderReviewAppeal(ctx,customer,customerReview.ID,"I disagree with the moderation decision")
	if err!=nil||appeal.Status!="pending"||appeal.OriginalModeratorIdentityID!=operator1ID { t.Fatalf("submit appeal: %+v err=%v",appeal,err) }
	appeals,err:=store.ListOrderReviewAppeals(ctx,operator2)
	if err!=nil||len(appeals)!=1||appeals[0].OriginalModeratorIdentityID!=operator1ID { t.Fatalf("appeal queue: %+v err=%v",appeals,err) }
	if _,err=store.DecideOrderReviewAppeal(ctx,operator1,appeal.ID,"reverse","same moderator cannot decide own appeal");!errors.Is(err,ErrForbidden) {
		t.Fatalf("original moderator appeal decision error=%v, want forbidden",err)
	}
	// A reviewee who also holds an operator grant must not decide an appeal
	// concerning their own reputation.
	professionalOperator:=Actor{SubjectID:professionalID,TenantID:tenantID,Role:RoleOperator}
	if err=ensureTestOperatorGrants(ctx,pool,professionalOperator,ActionTrustReviewAppeal);err!=nil { t.Fatalf("grant professional operator appeal action: %v",err) }
	if _,err=store.DecideOrderReviewAppeal(ctx,professionalOperator,appeal.ID,"reverse","reviewee must not decide their own reputation appeal");!errors.Is(err,ErrForbidden) {
		t.Fatalf("reviewee appeal decision error=%v, want forbidden",err)
	}
	if _,err=store.DecideOrderReviewAppeal(ctx,operator2,appeal.ID,"reverse","independent appeal review reversed the decision");err!=nil {
		t.Fatalf("independent appeal decision: %v",err)
	}
	if _,err=store.ModerateOrderReview(ctx,operator2,customerReview.ID,"approve","review re-approved after appeal");err!=nil {
		t.Fatalf("re-moderate reversed review: %v",err)
	}
	page,err=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=1 { t.Fatalf("reversed appeal did not restore bilateral publication: %+v err=%v",page,err) }
	if _,err=store.WithdrawOrderReview(ctx,professional,professionalReview.ID,"professional withdrew the review");err!=nil {
		t.Fatalf("withdraw professional review: %v",err)
	}
	page,err=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=0 { t.Fatalf("withdrawn pair still public: %+v err=%v",page,err) }
	if _,err=store.ModerateOrderReview(ctx,operator1,customerReview.ID,"hide","repeat appeal attempt after an earlier appeal");err!=nil {
		t.Fatalf("hide review for duplicate appeal regression: %v",err)
	}
	if _,err=store.SubmitOrderReviewAppeal(ctx,customer,customerReview.ID,"second appeal must not create another appeal record");!errors.Is(err,ErrOrderReviewAppealUnavailable) {
		t.Fatalf("duplicate appeal error=%v, want unavailable conflict",err)
	}

	var appealID string
	if err=pool.QueryRow(ctx,`SELECT id FROM order_review_appeals WHERE review_id=$1`,customerReview.ID).Scan(&appealID);err!=nil { t.Fatal(err) }
	if _,err=pool.Exec(ctx,`UPDATE order_review_appeals SET reason='tampered' WHERE id=$1`,appealID);err==nil {
		t.Fatal("appeal identity and reason must be immutable")
	}
	if _,err=pool.Exec(ctx,`UPDATE order_review_events SET reason='tampered' WHERE review_id=$1`,customerReview.ID);err==nil {
		t.Fatal("order review audit events must be append-only")
	}

	// Idempotency keys are scoped to order as well as tenant and reviewer.
	order2:="reviews-order-disputed"
	createOrderReviewLifecycle(t,ctx,pool,order2,tenantID,customerID,providerID,customer,professional,operator1,true)
	customer2,created,err:=store.SubmitOrderReview(ctx,customer,order2,"review-customer-001",customerInput)
	if err!=nil||!created { t.Fatalf("same key on a different order must be independent: created=%v err=%v",created,err) }
	professional2,created,err:=store.SubmitOrderReview(ctx,professional,order2,"review-professional-001",reviewdomain.Submission{Rating:4,Text:"Good work"})
	if err!=nil||!created { t.Fatalf("submit disputed professional review: created=%v err=%v",created,err) }
	if _,err=store.ModerateOrderReview(ctx,operator1,customer2.ID,"approve","private disputed review passed moderation");err!=nil { t.Fatalf("approve disputed customer review: %v",err) }
	if _,err=store.ModerateOrderReview(ctx,operator1,professional2.ID,"approve","private disputed review passed moderation");err!=nil { t.Fatalf("approve disputed professional review: %v",err) }
	page,err=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=0 { t.Fatalf("disputed pair was publicly released: %+v err=%v",page,err) }
	own,err=store.GetOrderReviewPair(ctx,customer,order2)
	if err!=nil||len(own)!=1||own[0].ID!=customer2.ID { t.Fatalf("disputed pair exposed counterpart: %+v err=%v",own,err) }

	tx,err:=pool.Begin(ctx)
	if err!=nil { t.Fatal(err) }
	if err=recordOrderLifecycleTransitionTx(ctx,tx,operator1,order2,OrderLifecycleDisputed,OrderLifecycleResolved,"dispute_resolved");err!=nil {
		_ = tx.Rollback(ctx);t.Fatalf("resolve dispute: %v",err)
	}
	if err=tx.Commit(ctx);err!=nil { t.Fatal(err) }
	page,err=store.ListPublicProviderReviews(ctx,providerID)
	if err!=nil||page.Summary.Count!=1||page.Summary.AverageRating!=5 { t.Fatalf("resolved pair was not reconciled on public read: %+v err=%v",page,err) }
	pair,err=store.GetOrderReviewPair(ctx,customer,order2)
	if err!=nil||len(pair)!=2 { t.Fatalf("resolved participant pair: %+v err=%v",pair,err) }


	// Concurrent submissions with distinct idempotency keys must still
	// produce exactly one review for the customer-to-professional direction.
	// The order-row lock serializes eligibility and the unique constraint is
	// the durable backstop against duplicate directions.
	concurrentOrder:="reviews-order-concurrent"
	createOrderReviewLifecycle(t,ctx,pool,concurrentOrder,tenantID,customerID,providerID,customer,professional,operator1,false)
	const concurrentAttempts=8
	type concurrentResult struct { created bool; err error }
	concurrentResults:=make(chan concurrentResult,concurrentAttempts)
	var concurrentWG sync.WaitGroup
	for i:=0;i<concurrentAttempts;i++ {
		concurrentWG.Add(1)
		go func(index int) {
			defer concurrentWG.Done()
			key:=fmt.Sprintf("review-concurrent-%03d",index)
			_,wasCreated,submitErr:=store.SubmitOrderReview(ctx,customer,concurrentOrder,key,reviewdomain.Submission{Rating:4,Text:"Concurrent submission"})
			concurrentResults<-concurrentResult{created:wasCreated,err:submitErr}
		}(i)
	}
	concurrentWG.Wait()
	close(concurrentResults)
	createdCount,conflictCount:=0,0
	for result:=range concurrentResults {
		if result.err==nil&&result.created { createdCount++;continue }
		if errors.Is(result.err,ErrOrderReviewConflict) { conflictCount++;continue }
		t.Fatalf("unexpected concurrent review result: created=%v err=%v",result.created,result.err)
	}
	if createdCount!=1||conflictCount!=concurrentAttempts-1 {
		t.Fatalf("concurrent review submissions created=%d conflicts=%d, want 1 and %d",createdCount,conflictCount,concurrentAttempts-1)
	}
	var concurrentReviewCount int
	if err=pool.QueryRow(ctx,`
		SELECT count(*) FROM order_reviews
		WHERE tenant_id=$1 AND order_id=$2 AND direction='customer_to_professional'
	`,tenantID,concurrentOrder).Scan(&concurrentReviewCount);err!=nil { t.Fatal(err) }
	if concurrentReviewCount!=1 { t.Fatalf("concurrent review rows=%d, want exactly one",concurrentReviewCount) }

	// A non-completed order cannot accept a review.
	order3:="reviews-order-incomplete"
	if _,err=pool.Exec(ctx,`
		INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,tenant_id,assigned_provider_id)
		VALUES($1,$2,$1,2500,'OMR','requested',$3,$4)
	`,order3,customerID,tenantID,providerID);err!=nil { t.Fatalf("insert incomplete order: %v",err) }
	if _,_,err=store.SubmitOrderReview(ctx,customer,order3,"review-incomplete-001",reviewdomain.Submission{Rating:5});!errors.Is(err,ErrOrderReviewNotEligible) {
		t.Fatalf("incomplete order review error=%v, want not eligible",err)
	}

	// Cross-tenant reads and submissions fail closed.
	crossTenant:=customer
	crossTenant.TenantID="other-tenant"
	if _,err=store.GetOrderReviewPair(ctx,crossTenant,order2);!errors.Is(err,ErrOrderNotFound) {
		t.Fatalf("cross-tenant read error=%v, want not found",err)
	}
	if _,_,err=store.SubmitOrderReview(ctx,crossTenant,order2,"review-cross-tenant-001",reviewdomain.Submission{Rating:5});!errors.Is(err,ErrOrderNotFound) {
		t.Fatalf("cross-tenant submission error=%v, want not found",err)
	}

	// Exercise the actual HTTP routes with role-scoped test principals.
	customerHandler:=&Handler{Store:store,TestMode:true,TestModeRole:RoleCustomer,TestModeIdentityID:customerID,DefaultTenantID:tenantID}
	getResponse:=callOrderReviewHTTP(t,customerHandler,http.MethodGet,"/v1/customer/orders/"+order2+"/reviews",nil,"")
	if getResponse.Code!=http.StatusOK { t.Fatalf("customer review GET status=%d body=%s",getResponse.Code,getResponse.Body.String()) }
	var httpPair struct { Items []OrderReview `json:"items"` }
	if err=json.Unmarshal(getResponse.Body.Bytes(),&httpPair);err!=nil||len(httpPair.Items)!=2 {
		t.Fatalf("customer review GET pair=%+v err=%v body=%s",httpPair,err,getResponse.Body.String())
	}
	customerBody,_:=json.Marshal(customerInput)
	replayResponse:=callOrderReviewHTTP(t,customerHandler,http.MethodPost,"/v1/customer/orders/"+order2+"/reviews",customerBody,"review-customer-001")
	if replayResponse.Code!=http.StatusOK { t.Fatalf("customer idempotent POST status=%d body=%s",replayResponse.Code,replayResponse.Body.String()) }
	missingKeyResponse:=callOrderReviewHTTP(t,customerHandler,http.MethodPost,"/v1/customer/orders/"+order2+"/reviews",customerBody,"")
	if missingKeyResponse.Code!=http.StatusBadRequest { t.Fatalf("missing Idempotency-Key status=%d body=%s",missingKeyResponse.Code,missingKeyResponse.Body.String()) }

	professionalHandler:=&Handler{Store:store,TestMode:true,TestModeRole:RoleProfessional,TestModeIdentityID:professionalID,DefaultTenantID:tenantID}
	professionalGet:=callOrderReviewHTTP(t,professionalHandler,http.MethodGet,"/v1/professional/orders/"+order2+"/reviews",nil,"")
	if professionalGet.Code!=http.StatusOK { t.Fatalf("professional review GET status=%d body=%s",professionalGet.Code,professionalGet.Body.String()) }
	operatorHandler:=&Handler{Store:store,TestMode:true,TestModeRole:RoleOperator,TestModeIdentityID:operator2ID,DefaultTenantID:tenantID}
	appealQueueResponse:=callOrderReviewHTTP(t,operatorHandler,http.MethodGet,"/v1/operator/order-review-appeals",nil,"")
	if appealQueueResponse.Code!=http.StatusOK { t.Fatalf("operator appeal queue status=%d body=%s",appealQueueResponse.Code,appealQueueResponse.Body.String()) }
	publicResponse:=callOrderReviewHTTP(t,&Handler{Store:store},http.MethodGet,"/v1/providers/"+providerID+"/reviews",nil,"")
	if publicResponse.Code!=http.StatusOK||strings.Contains(publicResponse.Body.String(),"reviewer_identity_id")||strings.Contains(publicResponse.Body.String(),"evidence_refs") {
		t.Fatalf("public provider HTTP projection status=%d body=%s",publicResponse.Code,publicResponse.Body.String())
	}
}
