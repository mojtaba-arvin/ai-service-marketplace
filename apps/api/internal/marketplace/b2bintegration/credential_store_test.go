package b2bintegration

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeCredentialRepo struct{ records map[string]CredentialRecord; used int; revoked int; plaintext string }
func(f *fakeCredentialRepo)Create(_ context.Context,r CredentialRecord)error{
	if r.Digest==""{return ErrInvalidCredential};f.records[r.Digest]=r;return nil
}
func(f *fakeCredentialRepo)GetByID(_ context.Context,tenant,id string)(CredentialRecord,error){for _,r:=range f.records{if r.ID==id&&r.TenantID==tenant{return r,nil}};return CredentialRecord{},ErrInvalidCredential}
func(f *fakeCredentialRepo)GetByDigest(_ context.Context,digest string)(CredentialRecord,error){r,ok:=f.records[digest];if !ok{return CredentialRecord{},ErrInvalidCredential};return r,nil}
func(f *fakeCredentialRepo)Revoke(_ context.Context,tenant,id,actor,reason string,now time.Time)error{for digest,r:=range f.records{if r.ID==id&&r.TenantID==tenant{r.RevokedAt=&now;f.records[digest]=r;f.revoked++;return nil}};return ErrInvalidCredential}
func(f *fakeCredentialRepo)MarkUsed(context.Context,string,string,time.Time)error{f.used++;return nil}
type credentialGrants map[string]bool
func(g credentialGrants)HasGrant(_ context.Context,_,_,action string)(bool,error){return g[action],nil}
type credentialResolver struct{ request AuthorizationContext; err error }
func(r credentialResolver)ResolveCurrent(context.Context,string,string,string,string)(AuthorizationContext,error){return r.request,r.err}
type credentialGates map[Scope]bool
func(g credentialGates)Enabled(_ context.Context,s Scope)(bool,error){return g[s],nil}
func credentialService() (CredentialService,*fakeCredentialRepo){
	now:=time.Date(2026,11,30,10,0,0,0,time.UTC)
	repo:=&fakeCredentialRepo{records:map[string]CredentialRecord{}}
	return CredentialService{Repository:repo,Grants:credentialGrants{credentialManageGrant:true},
		Resolver:credentialResolver{request:AuthorizationContext{TenantID:"tenant-1",OrganizationID:"org-1",PropertyID:"property-1",ActiveMembership:true,PropertyVisible:true}},
		Gates:credentialGates{ScopeOrdersRead:true},Pepper:[]byte("0123456789abcdef0123456789abcdef"),Now:func()time.Time{return now}},repo
}
func TestIssueStoresOnlyPepperedDigestAndReturnsTokenOnce(t *testing.T){
	s,repo:=credentialService()
	issued,err:=s.Issue(context.Background(),"operator-1",IssueCredentialInput{TenantID:"tenant-1",OrganizationID:"org-1",PropertyIDs:[]string{"property-1"},Scopes:[]Scope{ScopePropertiesRead},Reason:"approved integration"})
	if err!=nil{t.Fatal(err)}
	if issued.Token==""||len(repo.records)!=1{t.Fatalf("credential not issued: %#v",issued)}
	for digest,r:=range repo.records{if digest==issued.Token||r.Digest==issued.Token{t.Fatal("plaintext token persisted")};if !VerifyToken(issued.Token,s.Pepper,r.Digest){t.Fatal("stored digest does not verify")}}
}
func TestAuthenticateRevalidatesTenantMembershipPropertyAndScope(t *testing.T){
	s,repo:=credentialService()
	issued,err:=s.Issue(context.Background(),"operator-1",IssueCredentialInput{TenantID:"tenant-1",OrganizationID:"org-1",PropertyIDs:[]string{"property-1"},Scopes:[]Scope{ScopeOrdersRead},Reason:"approved"})
	if err!=nil{t.Fatal(err)}
	if _,err=s.Authenticate(context.Background(),"customer-1",issued.Token,"property-1",ScopeOrdersRead);err!=nil{t.Fatal(err)}
	if repo.used!=1{t.Fatal("successful auth not recorded")}
	if _,err=s.Authenticate(context.Background(),"customer-1",issued.Token,"property-2",ScopeOrdersRead);!errors.Is(err,ErrAccessDenied){t.Fatalf("unscoped property accepted: %v",err)}
	s.Resolver=credentialResolver{err:errors.New("membership store unavailable")}
	if _,err=s.Authenticate(context.Background(),"customer-1",issued.Token,"property-1",ScopeOrdersRead);!errors.Is(err,ErrAccessDenied){t.Fatalf("resolver failure did not fail closed: %v",err)}
}
func TestRevocationImmediatelyStopsCredentialAuthentication(t *testing.T){
	s,repo:=credentialService()
	issued,err:=s.Issue(context.Background(),"operator-1",IssueCredentialInput{TenantID:"tenant-1",OrganizationID:"org-1",PropertyIDs:[]string{"property-1"},Scopes:[]Scope{ScopePropertiesRead},Reason:"approved"})
	if err!=nil{t.Fatal(err)}
	if err=s.Revoke(context.Background(),"operator-1","tenant-1",issued.ID,"operator revoked");err!=nil{t.Fatal(err)}
	if repo.revoked!=1{t.Fatal("revocation not persisted")}
	if _,err=s.Authenticate(context.Background(),"customer-1",issued.Token,"property-1",ScopePropertiesRead);!errors.Is(err,ErrInvalidCredential){t.Fatalf("revoked credential accepted: %v",err)}
}
func TestIssueRejectsDuplicateUnknownScopesAndExpiredCredential(t *testing.T){
	s,_:=credentialService()
	base:=IssueCredentialInput{TenantID:"tenant-1",OrganizationID:"org-1",PropertyIDs:[]string{"property-1"},Scopes:[]Scope{ScopePropertiesRead,ScopePropertiesRead},Reason:"approved"}
	if _,err:=s.Issue(context.Background(),"operator-1",base);!errors.Is(err,ErrInvalidCredential){t.Fatalf("duplicate scope accepted: %v",err)}
	base.Scopes=[]Scope{Scope("admin:*")}
	if _,err:=s.Issue(context.Background(),"operator-1",base);!errors.Is(err,ErrInvalidCredential){t.Fatalf("unknown scope accepted: %v",err)}
	expired:=time.Date(2026,11,30,9,0,0,0,time.UTC);base.Scopes=[]Scope{ScopePropertiesRead};base.ExpiresAt=&expired
	if _,err:=s.Issue(context.Background(),"operator-1",base);!errors.Is(err,ErrInvalidCredential){t.Fatalf("expired credential accepted: %v",err)}
}

func TestRevocationRemainsAvailableWhenIssuancePepperIsUnavailable(t *testing.T){
	s,repo:=credentialService()
	issued,err:=s.Issue(context.Background(),"operator-1",IssueCredentialInput{TenantID:"tenant-1",OrganizationID:"org-1",PropertyIDs:[]string{"property-1"},Scopes:[]Scope{ScopePropertiesRead},Reason:"approved"})
	if err!=nil{t.Fatal(err)}
	s.Pepper=nil
	if err:=s.Revoke(context.Background(),"operator-1","tenant-1",issued.ID,"emergency revoke");err!=nil{t.Fatalf("pepper outage must not block revocation: %v",err)}
	if repo.revoked!=1{t.Fatal("emergency revocation not persisted")}
}
