package marketplace

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"
    "time"

    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketplace/b2bintegration"
)

type fakeB2BCredentialRepository struct{ records map[string]b2bintegration.CredentialRecord }
func (f *fakeB2BCredentialRepository) Create(_ context.Context,r b2bintegration.CredentialRecord)error{
    if f.records==nil{f.records=map[string]b2bintegration.CredentialRecord{}}
    if _,ok:=f.records[r.ID];ok{return errors.New("duplicate")}
    f.records[r.ID]=r;return nil
}
func (f *fakeB2BCredentialRepository) GetByID(_ context.Context,tenant,id string)(b2bintegration.CredentialRecord,error){
    r,ok:=f.records[id];if !ok||r.TenantID!=tenant{return b2bintegration.CredentialRecord{},b2bintegration.ErrInvalidCredential};return r,nil
}
func (f *fakeB2BCredentialRepository) GetByDigest(_ context.Context,digest string)(b2bintegration.CredentialRecord,error){
    for _,r:=range f.records{if r.Digest==digest{return r,nil}}
    return b2bintegration.CredentialRecord{},b2bintegration.ErrInvalidCredential
}
func (f *fakeB2BCredentialRepository) Revoke(_ context.Context,tenant,id,actor,reason string,now time.Time)error{
    r,ok:=f.records[id];if !ok||r.TenantID!=tenant{return b2bintegration.ErrInvalidCredential}
    if r.RevokedAt==nil{r.RevokedAt=&now;f.records[id]=r};return nil
}
func (f *fakeB2BCredentialRepository) MarkUsed(_ context.Context,tenant,id string,now time.Time)error{return nil}

type fakeB2BCredentialTenantResolver struct{}
func (fakeB2BCredentialTenantResolver) ResolveTenantForOrganization(_ context.Context,identity,organization string)(string,error){
    if identity!="test-customer"||organization!="org-1"{return "",b2bintegration.ErrCredentialManagementDenied}
    return "tenant-derived-from-org",nil
}
func (fakeB2BCredentialTenantResolver) ResolveTenantForCredential(_ context.Context,identity,credential string)(string,error){
    if identity!="test-customer"||credential==""{return "",b2bintegration.ErrCredentialManagementDenied}
    return "tenant-derived-from-org",nil
}
type fakeB2BCredentialGrantChecker struct{}
func (fakeB2BCredentialGrantChecker) HasGrant(_ context.Context,tenant,identity,action string)(bool,error){
    return tenant=="tenant-derived-from-org"&&identity=="test-customer"&&action=="b2b:integrations:credentials:manage",nil
}

func TestB2BCredentialHTTPIssueAndRevokeDeriveTenantFromIdentity(t *testing.T){
    repo:=&fakeB2BCredentialRepository{}
    service:=&b2bintegration.CredentialService{
        Repository:repo,Grants:fakeB2BCredentialGrantChecker{},Tenants:fakeB2BCredentialTenantResolver{},
        Pepper:[]byte("http-b2b-credential-pepper-at-least-32-bytes"),
        Now:func()time.Time{return time.Date(2026,12,1,10,0,0,0,time.UTC)},
    }
    h:=&Handler{Store:&Store{},TestMode:true,B2BCredentials:service}
    body:=[]byte(`{"organization_id":"org-1","property_ids":["property-1"],"scopes":["properties:read"],"reason":"operator approved credential"}`)
    req:=httptest.NewRequest(http.MethodPost,b2bCredentialRoute,bytes.NewReader(body))
    req.Header.Set("Authorization","Bearer test-session")
    resp:=httptest.NewRecorder();h.ServeHTTP(resp,req)
    if resp.Code!=http.StatusCreated{t.Fatalf("issue status=%d body=%s",resp.Code,resp.Body.String())}
    if resp.Header().Get("Cache-Control")!="no-store"{t.Fatalf("credential response must not be cached: %v",resp.Header())}
    var issued struct{ID string `json:"credential_id"`;Token string `json:"token"`}
    if err:=json.Unmarshal(resp.Body.Bytes(),&issued);err!=nil{t.Fatal(err)}
    if issued.ID==""||issued.Token==""{t.Fatalf("one-time token missing: %+v",issued)}
    record,ok:=repo.records[issued.ID]
    if !ok||record.TenantID!="tenant-derived-from-org"||record.CreatedBy!="test-customer"{t.Fatalf("tenant/identity were not derived from authenticated context: %+v",record)}

    revokeBody:=[]byte(`{"reason":"operator revoked credential"}`)
    revokeReq:=httptest.NewRequest(http.MethodDelete,b2bCredentialRoute+"/"+issued.ID,bytes.NewReader(revokeBody))
    revokeReq.Header.Set("Authorization","Bearer test-session")
    revokeResp:=httptest.NewRecorder();h.ServeHTTP(revokeResp,revokeReq)
    if revokeResp.Code!=http.StatusOK{t.Fatalf("revoke status=%d body=%s",revokeResp.Code,revokeResp.Body.String())}
    if repo.records[issued.ID].RevokedAt==nil{t.Fatal("credential was not revoked")}
}

func TestB2BCredentialHTTPRejectsCallerTenantAndFailsClosed(t *testing.T){
    repo:=&fakeB2BCredentialRepository{}
    service:=&b2bintegration.CredentialService{Repository:repo,Grants:fakeB2BCredentialGrantChecker{},
        Tenants:fakeB2BCredentialTenantResolver{},Pepper:[]byte("http-b2b-credential-pepper-at-least-32-bytes")}
    h:=&Handler{Store:&Store{},TestMode:true,B2BCredentials:service}
    body:=[]byte(`{"tenant_id":"attacker-selected","organization_id":"org-1","property_ids":["property-1"],"scopes":["properties:read"],"reason":"try tenant override"}`)
    req:=httptest.NewRequest(http.MethodPost,b2bCredentialRoute,bytes.NewReader(body))
    req.Header.Set("Authorization","Bearer test-session")
    resp:=httptest.NewRecorder();h.ServeHTTP(resp,req)
    if resp.Code!=http.StatusBadRequest{t.Fatalf("caller tenant override should be rejected: %d %s",resp.Code,resp.Body.String())}
    if len(repo.records)!=0{t.Fatal("tenant override created a credential")}

    disabled:=&Handler{Store:&Store{},TestMode:true}
    disabledReq:=httptest.NewRequest(http.MethodPost,b2bCredentialRoute,strings.NewReader("{}"))
    disabledReq.Header.Set("Authorization","Bearer test-session")
    disabledResp:=httptest.NewRecorder();disabled.ServeHTTP(disabledResp,disabledReq)
    if disabledResp.Code!=http.StatusServiceUnavailable{t.Fatalf("disabled credential service should fail closed: %d",disabledResp.Code)}
    if disabledResp.Header().Get("Cache-Control")!="no-store"{t.Fatalf("disabled route must not be cached: %v",disabledResp.Header())}

    unauthenticated:=&Handler{Store:&Store{}}
    unauthReq:=httptest.NewRequest(http.MethodPost,b2bCredentialRoute,strings.NewReader("{}"))
    unauthResp:=httptest.NewRecorder();unauthenticated.ServeHTTP(unauthResp,unauthReq)
    if unauthResp.Code!=http.StatusUnauthorized{t.Fatalf("missing session should be unauthorized: %d",unauthResp.Code)}
}
