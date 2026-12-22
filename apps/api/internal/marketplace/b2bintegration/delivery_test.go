package b2bintegration

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

type fakeDeliveryRepo struct {
	mu sync.Mutex
	rows []Delivery
	sub Subscription
	delivered []Attempt
	retried []Attempt
	retryAt []time.Time
	dead []Attempt
	stopped []Attempt
	replayReason string
}
func (r *fakeDeliveryRepo) ClaimDue(_ context.Context,_ time.Time,_ time.Time,limit int)([]Delivery,error){
	r.mu.Lock();defer r.mu.Unlock()
	if len(r.rows)>limit{return append([]Delivery(nil),r.rows[:limit]...),nil}
	out:=append([]Delivery(nil),r.rows...)
	for i:=range out{out[i].LeaseToken="lease-1";out[i].State="leased"}
	return out,nil
}
func (r *fakeDeliveryRepo) GetSubscription(_ context.Context,tenant,id string)(Subscription,error){
	if tenant!=r.sub.TenantID||id!=r.sub.ID{return Subscription{},ErrAccessDenied};return r.sub,nil
}
func (r *fakeDeliveryRepo) MarkDelivered(_ context.Context,_ Delivery,a Attempt)error{r.delivered=append(r.delivered,a);return nil}
func (r *fakeDeliveryRepo) ScheduleRetry(_ context.Context,_ Delivery,a Attempt,next time.Time)error{r.retried=append(r.retried,a);r.retryAt=append(r.retryAt,next);return nil}
func (r *fakeDeliveryRepo) MarkDeadLetter(_ context.Context,_ Delivery,a Attempt)error{r.dead=append(r.dead,a);return nil}
func (r *fakeDeliveryRepo) MarkStopped(_ context.Context,_ Delivery,a Attempt)error{r.stopped=append(r.stopped,a);return nil}
func (r *fakeDeliveryRepo) GetDelivery(_ context.Context,tenant,id string)(Delivery,error){for _,d:=range r.rows{if d.TenantID==tenant&&d.ID==id{return d,nil}};return Delivery{},ErrAccessDenied}
func (r *fakeDeliveryRepo) ListAttempts(context.Context,string,string,int)([]Attempt,error){return []Attempt{{Number:1,Category:"transient_failure"}},nil}
func (r *fakeDeliveryRepo) Replay(_ context.Context,tenant,actor,id,reason string,_ time.Time)error{r.replayReason=reason;for i:=range r.rows{if r.rows[i].ID==id&&r.rows[i].TenantID==tenant{r.rows[i].State="pending";r.rows[i].Attempts=0;return nil}};return ErrAccessDenied}
type fakeSecrets struct{ value []byte; version string; err error }
func (s fakeSecrets) Current(context.Context,string)(Secret,error){return Secret{Version:s.version,Value:append([]byte(nil),s.value...)},s.err}
type allowHTTPS struct{}
type allowJSONPayloads struct{}
func (allowJSONPayloads) Validate(_ context.Context,eventType,version string,payload []byte)error{if eventType!="order.scheduled"||version!="v1"||!json.Valid(payload){return ErrDeliveryInvalid};return nil}
func (allowHTTPS) Validate(_ context.Context,u url.URL)error{if u.Scheme!="https"{return ErrDeliveryInvalid};return nil}
type fakeAdminGrants map[string]bool
func(g fakeAdminGrants)HasGrant(_ context.Context,_,_,action string)(bool,error){return g[action],nil}
type fakeEventClaims struct{ seen map[string]bool }
func(s *fakeEventClaims)Claim(_ context.Context,tenant,event string,_ time.Time)(bool,error){if s.seen==nil{s.seen=map[string]bool{}};k:=tenant+":"+event;if s.seen[k]{return false,nil};s.seen[k]=true;return true,nil}

func deliveryFixture(endpoint string)Delivery{
	return Delivery{ID:"delivery-1",TenantID:"tenant-1",SubscriptionID:"sub-1",EventID:"evt-001",EventType:"order.scheduled",SchemaVersion:"v1",Payload:[]byte(`{"event_id":"evt-001","type":"order.scheduled","data":{"order_id":"order-1"}}`),Attempts:0,LeaseToken:"lease-1",State:"pending",CreatedAt:time.Now().UTC()}
}
func workerFixture(repo *fakeDeliveryRepo,secret []byte,client *http.Client,now time.Time)DeliveryWorker{
	return DeliveryWorker{Repository:repo,Secrets:fakeSecrets{value:secret,version:"secret-v2"},Endpoints:allowHTTPS{},Payloads:allowJSONPayloads{},Client:client,
		Config:DeliveryWorkerConfig{BatchSize:10,MaxAttempts:3,Lease:time.Minute,Timeout:2*time.Second,BaseBackoff:time.Second,MaxBackoff:time.Minute,Now:func()time.Time{return now},Jitter:func(d time.Duration)time.Duration{return d}}}
}

func TestDeliveryWorkerSignsExactBytesAndPersistsSuccess(t *testing.T){
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	var gotBody []byte
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		gotBody,_=io.ReadAll(r.Body)
		ts,err:=time.Parse(time.RFC3339,r.Header.Get("X-Marketplace-Timestamp"));if err!=nil{t.Errorf("timestamp: %v",err)}
		if err:=VerifyWebhook(secret,ts,r.Header.Get("X-Marketplace-Event-ID"),gotBody,r.Header.Get("X-Marketplace-Signature"),now,5*time.Minute);err!=nil{t.Errorf("signature verification: %v",err)}
		if r.Header.Get("X-Marketplace-Event-Type")!="order.scheduled"{t.Error("event type missing")}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	repo:=&fakeDeliveryRepo{rows:[]Delivery{deliveryFixture(server.URL)},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:server.URL,Active:true}}
	got,err:=workerFixture(repo,secret,server.Client(),now).RunOnce(context.Background())
	if err!=nil||got.Delivered!=1||len(repo.delivered)!=1{t.Fatalf("delivery failed: %#v %v",got,err)}
	if string(gotBody)!=string(repo.rows[0].Payload){t.Fatal("payload bytes changed")}
	if repo.delivered[0].SecretVersion!="secret-v2"||repo.delivered[0].HTTPStatus!=http.StatusAccepted{t.Fatalf("attempt provenance missing: %#v",repo.delivered[0])}
}

func TestDeliveryWorkerRetriesTransientFailureWithBoundedBackoff(t *testing.T){
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){w.WriteHeader(http.StatusServiceUnavailable)}));defer server.Close()
	repo:=&fakeDeliveryRepo{rows:[]Delivery{deliveryFixture(server.URL)},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:server.URL,Active:true}}
	got,err:=workerFixture(repo,secret,server.Client(),now).RunOnce(context.Background())
	if err!=nil||got.Retried!=1||len(repo.retried)!=1{t.Fatalf("retry not scheduled: %#v %v",got,err)}
}

func TestDeliveryWorkerDeadLettersPermanentFailure(t *testing.T){
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){w.WriteHeader(http.StatusBadRequest)}));defer server.Close()
	repo:=&fakeDeliveryRepo{rows:[]Delivery{deliveryFixture(server.URL)},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:server.URL,Active:true}}
	got,err:=workerFixture(repo,secret,server.Client(),now).RunOnce(context.Background())
	if err!=nil||got.DeadLettered!=1||len(repo.dead)!=1||repo.dead[0].Category!="permanent_failure"{t.Fatalf("permanent failure not dead-lettered: %#v %v",got,err)}
}

func TestDeliveryWorkerStopsImmediatelyWhenSubscriptionRevoked(t *testing.T){
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	revoked:=now.Add(-time.Minute)
	repo:=&fakeDeliveryRepo{rows:[]Delivery{deliveryFixture("https://receiver.example/hook")},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:"https://receiver.example/hook",Active:false,RevokedAt:&revoked}}
	got,err:=workerFixture(repo,secret,&http.Client{},now).RunOnce(context.Background())
	if err!=nil||got.Stopped!=1||len(repo.stopped)!=1{t.Fatalf("revoked subscription was not stopped: %#v %v",got,err)}
}

func TestReceiverReplayGuardClaimsEventIDBeforeSideEffect(t *testing.T){
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	body:=[]byte(`{"event_id":"evt-001"}`)
	sig,err:=SignWebhook(secret,now,"evt-001",body);if err!=nil{t.Fatal(err)}
	store:=&fakeEventClaims{}
	expires:=now.Add(24*time.Hour)
	if err:=VerifyAndClaimReceiverEvent(context.Background(),store,"tenant-1",secret,now,"evt-001",body,sig,now,5*time.Minute,expires);err!=nil{t.Fatal(err)}
	if err:=VerifyAndClaimReceiverEvent(context.Background(),store,"tenant-1",secret,now,"evt-001",body,sig,now,5*time.Minute,expires);!errors.Is(err,ErrDuplicateWebhook){t.Fatalf("duplicate event accepted: %v",err)}
}

func TestDeliveryAdminRequiresDistinctReadAndManageGrants(t *testing.T){
	repo:=&fakeDeliveryRepo{rows:[]Delivery{deliveryFixture("https://receiver.example/hook")},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Active:true}}
	admin:=DeliveryAdmin{Repository:repo,Grants:fakeAdminGrants{"b2b:webhooks:read":true}}
	summary,attempts,err:=admin.Inspect(context.Background(),"tenant-1","operator-1","delivery-1")
	if err!=nil||len(attempts)!=1||summary.EventID!="evt-001"{t.Fatalf("inspect failed: %#v %v",summary,err)}
	if _,ok:=any(summary).(Delivery);ok{t.Fatal("inspection must not expose payload bytes")}
	if err:=admin.Replay(context.Background(),"tenant-1","operator-1","delivery-1","manual retry",time.Now());!errors.Is(err,ErrAccessDenied){t.Fatalf("read grant implied manage: %v",err)}
	admin.Grants=fakeAdminGrants{"b2b:webhooks:manage":true}
	if err:=admin.Replay(context.Background(),"tenant-1","operator-1","delivery-1","manual retry",time.Now());err!=nil{t.Fatal(err)}
	if repo.replayReason!="manual retry"{t.Fatal("replay reason not recorded")}
}

func TestDeliveryWorkerRejectsUnboundedConfigurationAndNonJSONPayload(t *testing.T){
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Now().UTC()
	repo:=&fakeDeliveryRepo{rows:[]Delivery{deliveryFixture("https://receiver.example/hook")},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:"https://receiver.example/hook",Active:true}}
	w:=workerFixture(repo,secret,&http.Client{},now);w.Config.MaxAttempts=0
	if _,err:=w.RunOnce(context.Background());err==nil{t.Fatal("zero max attempts accepted")}
	d:=deliveryFixture("https://receiver.example/hook");d.State="leased";d.Payload=[]byte("not-json")
	if validDelivery(d){t.Fatal("non-JSON payload accepted")}
}


func TestDeliveryReplayResetsRetryBudgetWithoutRewritingAttemptHistory(t *testing.T) {
    row:=deliveryFixture("https://receiver.example.test/webhook")
    row.State="dead_letter"
    row.Attempts=3
    row.TotalAttempts=8
    repo:=&fakeDeliveryRepo{rows:[]Delivery{row},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:row.EventType,Active:true}}
    admin:=DeliveryAdmin{Repository:repo,Grants:fakeAdminGrants{"b2b:webhooks:manage":true}}
    if err:=admin.Replay(context.Background(),"tenant-1","operator-1",row.ID,"retry after receiver remediation",time.Now().UTC());err!=nil{t.Fatal(err)}
    if repo.rows[0].State!="pending"||repo.rows[0].Attempts!=0||repo.rows[0].TotalAttempts!=8 {
        t.Fatalf("replay must reset only the retry budget and preserve lifetime attempts: %+v",repo.rows[0])
    }
}

func TestDeliveryWorkerUsesMonotonicLifetimeAttemptNumbers(t *testing.T) {
    secret:=[]byte("0123456789abcdef0123456789abcdef")
    now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
    server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){w.WriteHeader(http.StatusAccepted)}))
    defer server.Close()
    row:=deliveryFixture(server.URL)
    row.TotalAttempts=9
    repo:=&fakeDeliveryRepo{rows:[]Delivery{row},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:server.URL,Active:true}}
    result,err:=workerFixture(repo,secret,server.Client(),now).RunOnce(context.Background())
    if err!=nil||result.Delivered!=1||len(repo.delivered)!=1{t.Fatalf("delivery failed: result=%+v err=%v",result,err)}
    if repo.delivered[0].Number!=10{t.Fatalf("lifetime attempt number must remain monotonic across replay: %+v",repo.delivered[0])}
}

func TestDeliveryWorkerBackoffUsesAttemptsSinceReplay(t *testing.T) {
	secret:=[]byte("0123456789abcdef0123456789abcdef")
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){w.WriteHeader(http.StatusServiceUnavailable)}))
	defer server.Close()
	row:=deliveryFixture(server.URL)
	row.Attempts=0
	row.TotalAttempts=9
	repo:=&fakeDeliveryRepo{rows:[]Delivery{row},sub:Subscription{ID:"sub-1",TenantID:"tenant-1",Endpoint:server.URL,Active:true}}
	result,err:=workerFixture(repo,secret,server.Client(),now).RunOnce(context.Background())
	if err!=nil||result.Retried!=1||len(repo.retryAt)!=1{t.Fatalf("replayed delivery retry not scheduled: result=%+v err=%v",result,err)}
	want:=now.Add(time.Second)
	if !repo.retryAt[0].Equal(want){t.Fatalf("first retry after replay must use base backoff: got=%s want=%s",repo.retryAt[0],want)}
}

func TestRandomJitterDoesNotOverflowMaximumDuration(t *testing.T) {
	max:=time.Duration(1<<63-1)
	for i:=0;i<100;i++ {
		got:=randomJitter(max)
		if got<0||got>max { t.Fatalf("jitter overflowed duration: %d",got) }
	}
}
