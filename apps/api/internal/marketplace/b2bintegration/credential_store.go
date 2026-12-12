package b2bintegration

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const credentialManageGrant = "b2b:integrations:credentials:manage"

var ErrCredentialManagementDenied = errors.New("integration credential management denied")

type CredentialRecord struct {
	ID string
	TenantID string
	OrganizationID string
	PropertyIDs []string
	Scopes []Scope
	Digest string
	CreatedBy string
	Reason string
	CreatedAt time.Time
	ExpiresAt *time.Time
	RevokedAt *time.Time
	LastUsedAt *time.Time
}

type CredentialRepository interface {
	// Create must verify tenant/org/property ownership and current creator membership, persist only the digest, and append an issuance audit atomically.
	Create(context.Context,CredentialRecord) error
	GetByID(context.Context,string,string)(CredentialRecord,error)
	GetByDigest(context.Context,string)(CredentialRecord,error)
	// Revoke is tenant-scoped, idempotent and appends an audit event in the same transaction.
	Revoke(context.Context,string,string,string,string,time.Time) error
	MarkUsed(context.Context,string,string,time.Time) error
}

type CredentialTenantResolver interface {
    ResolveTenantForOrganization(context.Context,string,string)(string,error)
    ResolveTenantForCredential(context.Context,string,string)(string,error)
}

type CredentialGrantChecker interface {
	HasGrant(context.Context,string,string,string)(bool,error)
}

type CredentialService struct {
	Repository CredentialRepository
	Grants CredentialGrantChecker
	Tenants CredentialTenantResolver
	Resolver AuthorizationResolver
	Gates FeatureGateResolver
	Pepper []byte
	Now func()time.Time
}

type IssueCredentialInput struct {
	TenantID string
	OrganizationID string
	PropertyIDs []string
	Scopes []Scope
	ExpiresAt *time.Time
	Reason string
}

type IssuedCredential struct {
	ID string
	Token string
	CreatedAt time.Time
	ExpiresAt *time.Time
	PropertyIDs []string
	Scopes []Scope
}

func (s CredentialService) now()time.Time{
	if s.Now!=nil{return s.Now().UTC()}
	return time.Now().UTC()
}

func (s CredentialService) authorizeManagement(ctx context.Context,tenantID,actorID string)error{
	if s.Repository==nil||s.Grants==nil||
		strings.TrimSpace(tenantID)==""||strings.TrimSpace(actorID)==""{
		return ErrCredentialManagementDenied
	}
	allowed,err:=s.Grants.HasGrant(ctx,tenantID,actorID,credentialManageGrant)
	if err!=nil||!allowed{return ErrCredentialManagementDenied}
	return nil
}

func (s CredentialService) IssueForOrganization(ctx context.Context,actorID string,input IssueCredentialInput)(IssuedCredential,error){
    if s.Tenants==nil||strings.TrimSpace(actorID)==""||strings.TrimSpace(input.OrganizationID)==""{
        return IssuedCredential{},ErrCredentialManagementDenied
    }
    tenantID,err:=s.Tenants.ResolveTenantForOrganization(ctx,strings.TrimSpace(actorID),strings.TrimSpace(input.OrganizationID))
    if err!=nil||strings.TrimSpace(tenantID)==""{return IssuedCredential{},ErrCredentialManagementDenied}
    input.TenantID=tenantID
    return s.Issue(ctx,actorID,input)
}

func (s CredentialService) Issue(ctx context.Context,actorID string,input IssueCredentialInput)(IssuedCredential,error){
	input.TenantID=strings.TrimSpace(input.TenantID)
	actorID=strings.TrimSpace(actorID)
	if err:=s.authorizeManagement(ctx,input.TenantID,actorID);err!=nil{return IssuedCredential{},err}
	if len(s.Pepper)<minimumPepperBytes{return IssuedCredential{},ErrInvalidCredential}
	input.OrganizationID=strings.TrimSpace(input.OrganizationID)
	input.Reason=strings.TrimSpace(input.Reason)
	if input.OrganizationID==""||len(input.OrganizationID)>128||len(input.TenantID)>128||len(actorID)>128||
		input.Reason==""||len(input.Reason)>500||len(input.PropertyIDs)==0||len(input.PropertyIDs)>100||len(input.Scopes)==0||len(input.Scopes)>len(knownScopes()){
		return IssuedCredential{},ErrInvalidCredential
	}
	properties:=make([]string,0,len(input.PropertyIDs))
	seenProperties:=map[string]struct{}{}
	for _,id:=range input.PropertyIDs{
		id=strings.TrimSpace(id)
		if id==""||len(id)>128{return IssuedCredential{},ErrInvalidCredential}
		if _,ok:=seenProperties[id];ok{return IssuedCredential{},ErrInvalidCredential}
		seenProperties[id]=struct{}{};properties=append(properties,id)
	}
	scopes:=make([]Scope,0,len(input.Scopes))
	seenScopes:=map[Scope]struct{}{}
	for _,scope:=range input.Scopes{
		if !knownScope(scope){return IssuedCredential{},ErrInvalidCredential}
		if _,ok:=seenScopes[scope];ok{return IssuedCredential{},ErrInvalidCredential}
		seenScopes[scope]=struct{}{};scopes=append(scopes,scope)
	}
	now:=s.now()
	if input.ExpiresAt!=nil&&!input.ExpiresAt.After(now){return IssuedCredential{},ErrInvalidCredential}
	token,digest,err:=IssueToken(s.Pepper)
	if err!=nil{return IssuedCredential{},err}
	id,err:=newCredentialID()
	if err!=nil{return IssuedCredential{},err}
	var expiresAt *time.Time
	if input.ExpiresAt!=nil { value:=input.ExpiresAt.UTC(); expiresAt=&value }
	record:=CredentialRecord{ID:id,TenantID:input.TenantID,OrganizationID:input.OrganizationID,
		PropertyIDs:properties,Scopes:scopes,Digest:digest,CreatedBy:actorID,Reason:input.Reason,CreatedAt:now,ExpiresAt:expiresAt}
	if err:=s.Repository.Create(ctx,record);err!=nil{return IssuedCredential{},errors.New("persist integration credential")}
	return IssuedCredential{ID:record.ID,Token:token,CreatedAt:now,ExpiresAt:expiresAt,
		PropertyIDs:append([]string(nil),properties...),Scopes:append([]Scope(nil),scopes...)},nil
}

func (s CredentialService) Authenticate(ctx context.Context,identityID,token,propertyID string,scope Scope)(Credential,error){
	if s.Repository==nil||len(s.Pepper)<minimumPepperBytes||
		!strings.HasPrefix(token,tokenPrefix)||len(token)!=len(tokenPrefix)+43{return Credential{},ErrInvalidCredential}
	digest:=tokenDigest(token,s.Pepper)
	record,err:=s.Repository.GetByDigest(ctx,fmt.Sprintf("%x",digest))
	if err!=nil||!VerifyToken(token,s.Pepper,record.Digest){return Credential{},ErrInvalidCredential}
	now:=s.now()
	if record.RevokedAt!=nil||(record.ExpiresAt!=nil&&!now.Before(*record.ExpiresAt)){return Credential{},ErrInvalidCredential}
	credential:=Credential{TenantID:record.TenantID,OrganizationID:record.OrganizationID,
		PropertyIDs:append([]string(nil),record.PropertyIDs...),Scopes:append([]Scope(nil),record.Scopes...),
		ExpiresAt:record.ExpiresAt,RevokedAt:record.RevokedAt}
	if err:=Authorize(ctx,credential,identityID,propertyID,scope,s.Resolver,s.Gates,now);err!=nil{return Credential{},err}
	if err:=s.Repository.MarkUsed(ctx,record.TenantID,record.ID,now);err!=nil{return Credential{},ErrAccessDenied}
	return credential,nil
}

func (s CredentialService) RevokeForIdentity(ctx context.Context,actorID,credentialID,reason string)error{
    if s.Tenants==nil||strings.TrimSpace(actorID)==""||strings.TrimSpace(credentialID)==""{
        return ErrCredentialManagementDenied
    }
    tenantID,err:=s.Tenants.ResolveTenantForCredential(ctx,strings.TrimSpace(actorID),strings.TrimSpace(credentialID))
    if err!=nil||strings.TrimSpace(tenantID)==""{return ErrCredentialManagementDenied}
    return s.Revoke(ctx,actorID,tenantID,credentialID,reason)
}

func (s CredentialService) Revoke(ctx context.Context,actorID,tenantID,credentialID,reason string)error{
	actorID=strings.TrimSpace(actorID);tenantID=strings.TrimSpace(tenantID);credentialID=strings.TrimSpace(credentialID)
	if err:=s.authorizeManagement(ctx,tenantID,actorID);err!=nil{return err}
	reason=strings.TrimSpace(reason)
	if credentialID==""||len(credentialID)>128||reason==""||len(reason)>500||len(tenantID)>128||len(actorID)>128{return ErrInvalidCredential}
	record,err:=s.Repository.GetByID(ctx,tenantID,credentialID)
	if err!=nil||record.TenantID!=tenantID{return ErrInvalidCredential}
	return s.Repository.Revoke(ctx,tenantID,credentialID,actorID,reason,s.now())
}

func knownScopes()[]Scope{
	return []Scope{ScopePropertiesRead,ScopeOrdersRead,ScopeOrdersCreate,ScopeFinancialReportsRead,ScopeBillingRead,ScopeWebhooksManage,ScopeWebhooksDeliver}
}

func newCredentialID()(string,error){
	raw:=make([]byte,16)
	if _,err:=rand.Read(raw);err!=nil{return "",fmt.Errorf("generate integration credential id: %w",err)}
	return hex.EncodeToString(raw),nil
}
