package b2bintegration

import (
    "context"
    "fmt"
    "os"
    "path/filepath"
    "strings"
    "testing"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
)

type credentialPostgresFixture struct {
    ctx context.Context
    pool *pgxpool.Pool
    repo PostgresCredentialRepository
    tenantID string
    organizationID string
    propertyID string
    actorID string
}

func newCredentialPostgresFixture(t *testing.T) *credentialPostgresFixture {
    t.Helper()
    dsn:=os.Getenv("TEST_DATABASE_URL")
    if dsn==""{t.Skip("TEST_DATABASE_URL is not configured")}
    ctx,cancel:=context.WithTimeout(context.Background(),45*time.Second)
    t.Cleanup(cancel)
    admin,err:=pgxpool.New(ctx,dsn)
    if err!=nil{t.Fatal(err)}
    schemaID,err:=newCredentialID()
    if err!=nil{t.Fatal(err)}
    schema:="b2b_credential_test_"+schemaID
    if _,err=admin.Exec(ctx,"CREATE SCHEMA "+schema);err!=nil{admin.Close();t.Fatal(err)}
    t.Cleanup(func(){_,_=admin.Exec(context.Background(),"DROP SCHEMA "+schema+" CASCADE");admin.Close()})
    config,err:=pgxpool.ParseConfig(dsn)
    if err!=nil{t.Fatal(err)}
    config.ConnConfig.RuntimeParams["search_path"]=schema
    pool,err:=pgxpool.NewWithConfig(ctx,config)
    if err!=nil{t.Fatal(err)}
    t.Cleanup(pool.Close)
    ddl:=`
        CREATE TABLE phone_identities(id text PRIMARY KEY);
        CREATE TABLE organizations(id text NOT NULL,tenant_id text NOT NULL,status text NOT NULL,UNIQUE(id,tenant_id));
        CREATE TABLE identity_memberships(id text PRIMARY KEY,identity_id text NOT NULL,tenant_id text NOT NULL,role text NOT NULL,status text NOT NULL,UNIQUE(identity_id,tenant_id,role));
        CREATE TABLE organization_memberships(id text PRIMARY KEY,organization_id text NOT NULL,tenant_id text NOT NULL,identity_id text NOT NULL,identity_role text NOT NULL,role text NOT NULL,status text NOT NULL,UNIQUE(organization_id,tenant_id,identity_id,identity_role));
        CREATE TABLE properties(id text NOT NULL,tenant_id text NOT NULL,organization_id text NOT NULL,status text NOT NULL,UNIQUE(id,tenant_id,organization_id));
        CREATE TABLE property_memberships(id text PRIMARY KEY,property_id text NOT NULL,organization_id text NOT NULL,tenant_id text NOT NULL,identity_id text NOT NULL,identity_role text NOT NULL,status text NOT NULL);
        CREATE TABLE operator_action_grants(id text PRIMARY KEY,identity_id text NOT NULL,tenant_id text NOT NULL,action text NOT NULL,revoked_at timestamptz);
        CREATE TABLE operator_permission_events(id text PRIMARY KEY,action text NOT NULL);
    `
    if _,err=pool.Exec(ctx,ddl,pgx.QueryExecModeSimpleProtocol);err!=nil{t.Fatalf("create fixture schema: %v",err)}
    migration,err:=os.ReadFile(filepath.Join("..","..","..","migrations","055_b2b_integration_credentials.sql"))
    if err!=nil{t.Fatal(err)}
    if _,err=pool.Exec(ctx,string(migration),pgx.QueryExecModeSimpleProtocol);err!=nil{t.Fatalf("apply migration 055: %v",err)}
    var automaticGrants int
    if err=pool.QueryRow(ctx,"SELECT count(*) FROM operator_action_grants WHERE action='b2b:integrations:credentials:manage'").Scan(&automaticGrants);err!=nil{t.Fatal(err)}
    if automaticGrants!=0{t.Fatalf("migration must not auto-grant B2B credential management: %d",automaticGrants)}
    tenantID,organizationID,propertyID:="tenant-"+schemaID,"org-"+schemaID,"property-"+schemaID
    if _,err=pool.Exec(ctx,"INSERT INTO organizations(id,tenant_id,status) VALUES($1,$2,'active')",organizationID,tenantID);err!=nil{t.Fatal(err)}
    if _,err=pool.Exec(ctx,"INSERT INTO properties(id,tenant_id,organization_id,status) VALUES($1,$2,$3,'active')",propertyID,tenantID,organizationID);err!=nil{t.Fatal(err)}
    actorID:=addCredentialTestIdentity(t,ctx,pool,tenantID,organizationID,propertyID,true,true)
    return &credentialPostgresFixture{ctx:ctx,pool:pool,repo:PostgresCredentialRepository{DB:pool},tenantID:tenantID,organizationID:organizationID,propertyID:propertyID,actorID:actorID}
}

func addCredentialTestIdentity(t *testing.T,ctx context.Context,pool *pgxpool.Pool,tenantID,organizationID,propertyID string,withProperty,withGrant bool)string{
    t.Helper()
    identityID,err:=newCredentialID()
    if err!=nil{t.Fatal(err)}
    if _,err=pool.Exec(ctx,"INSERT INTO phone_identities(id) VALUES($1)",identityID);err!=nil{t.Fatal(err)}
    if _,err=pool.Exec(ctx,"INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status) VALUES($1,$2,$3,'operator','active')","im-"+identityID,identityID,tenantID);err!=nil{t.Fatal(err)}
    if _,err=pool.Exec(ctx,"INSERT INTO organization_memberships(id,organization_id,tenant_id,identity_id,identity_role,role,status) VALUES($1,$2,$3,$4,'operator','member','active')","om-"+identityID,organizationID,tenantID,identityID);err!=nil{t.Fatal(err)}
    if withProperty {
        if _,err=pool.Exec(ctx,"INSERT INTO property_memberships(id,property_id,organization_id,tenant_id,identity_id,identity_role,status) VALUES($1,$2,$3,$4,$5,'operator','active')","pm-"+identityID,propertyID,organizationID,tenantID,identityID);err!=nil{t.Fatal(err)}
    }
    if withGrant {
        if _,err=pool.Exec(ctx,"INSERT INTO operator_action_grants(id,identity_id,tenant_id,action) VALUES($1,$2,$3,$4)","grant-"+identityID,identityID,tenantID,credentialManageGrant);err!=nil{t.Fatal(err)}
    }
    return identityID
}

type credentialPostgresGates struct{}
func (credentialPostgresGates) Enabled(context.Context,Scope)(bool,error){return true,nil}

func TestPostgresCredentialServiceLifecycleAndCurrentIdentity(t *testing.T){
    f:=newCredentialPostgresFixture(t)
    now:=time.Now().UTC().Truncate(time.Microsecond)
    pepper:=[]byte("credential-postgres-test-pepper-at-least-32-bytes")
    resolver:=PostgresAuthorizationResolver{DB:f.pool}
    service:=CredentialService{Repository:f.repo,Grants:f.repo,Tenants:f.repo,Resolver:resolver,Gates:credentialPostgresGates{},Pepper:pepper,Now:func()time.Time{return now}}
    issued,err:=service.IssueForOrganization(f.ctx,f.actorID,IssueCredentialInput{
        OrganizationID:f.organizationID,PropertyIDs:[]string{f.propertyID},
        Scopes:[]Scope{ScopePropertiesRead},Reason:"issue integration test credential",
    })
    if err!=nil{t.Fatalf("issue credential: %v",err)}
    digest:=fmt.Sprintf("%x",tokenDigest(issued.Token,pepper))
    record,err:=f.repo.GetByDigest(f.ctx,digest)
    if err!=nil{t.Fatalf("digest lookup: %v",err)}
    if record.ID!=issued.ID||record.Digest!=digest||len(record.PropertyIDs)!=1||record.PropertyIDs[0]!=f.propertyID||len(record.Scopes)!=1||record.Scopes[0]!=ScopePropertiesRead{
        t.Fatalf("persisted credential does not match issuance: %+v",record)
    }
    var stored int
    if err=f.pool.QueryRow(f.ctx,"SELECT count(*) FROM b2b_integration_credentials WHERE digest=$1",digest).Scan(&stored);err!=nil||stored!=1{
        t.Fatalf("only the digest should be persisted: count=%d err=%v",stored,err)
    }
    if _,err=service.Authenticate(f.ctx,f.actorID,issued.Token,f.propertyID,ScopePropertiesRead);err!=nil{t.Fatalf("authenticate with current identity: %v",err)}
    record,err=f.repo.GetByID(f.ctx,f.tenantID,issued.ID)
    if err!=nil||record.LastUsedAt==nil{t.Fatalf("last-used metadata missing: %+v %v",record,err)}
    if _,err=f.pool.Exec(f.ctx,"UPDATE b2b_integration_credentials SET last_used_at=NULL WHERE id=$1",issued.ID);err==nil{
        t.Fatal("credential last-used evidence was unexpectedly cleared")
    }
    if _,err=resolver.ResolveCurrent(f.ctx,"different-identity",f.tenantID,f.organizationID,f.propertyID);err==nil{
        t.Fatal("credential use by a different identity unexpectedly resolved")
    }
    if _,err=f.pool.Exec(f.ctx,"UPDATE property_memberships SET status='revoked' WHERE identity_id=$1 AND property_id=$2",f.actorID,f.propertyID);err!=nil{t.Fatal(err)}
    if _,err=service.Authenticate(f.ctx,f.actorID,issued.Token,f.propertyID,ScopePropertiesRead);err==nil{
        t.Fatal("revoked property delegation unexpectedly authenticated")
    }
    if err=service.RevokeForIdentity(f.ctx,f.actorID,issued.ID,"operator requested revocation");err!=nil{t.Fatalf("revoke: %v",err)}
    if err=service.RevokeForIdentity(f.ctx,f.actorID,issued.ID,"idempotent repeat");err!=nil{t.Fatalf("idempotent revoke: %v",err)}
    if _,err=service.Authenticate(f.ctx,f.actorID,issued.Token,f.propertyID,ScopePropertiesRead);err==nil{
        t.Fatal("revoked credential unexpectedly authenticated")
    }
    var events int
    if err=f.pool.QueryRow(f.ctx,"SELECT count(*) FROM b2b_integration_credential_events WHERE credential_id=$1",issued.ID).Scan(&events);err!=nil||events!=2{
        t.Fatalf("issuance and revocation should append two events: count=%d err=%v",events,err)
    }
    if _,err=f.pool.Exec(f.ctx,"UPDATE b2b_integration_credential_events SET reason='tampered' WHERE credential_id=$1",issued.ID);err==nil{
        t.Fatal("credential evidence update unexpectedly succeeded")
    }
    if _,err=f.pool.Exec(f.ctx,"DELETE FROM b2b_integration_credential_properties WHERE credential_id=$1",issued.ID);err==nil{
        t.Fatal("credential property binding deletion unexpectedly succeeded")
    }
    if _,err=f.pool.Exec(f.ctx,"DELETE FROM b2b_integration_credentials WHERE id=$1",issued.ID);err==nil{
        t.Fatal("credential deletion unexpectedly succeeded")
    }
    if _,err=f.pool.Exec(f.ctx,"TRUNCATE b2b_integration_credentials");err==nil{
        t.Fatal("credential truncate unexpectedly succeeded")
    }
    if err=f.pool.QueryRow(f.ctx,"SELECT count(*) FROM operator_action_grants WHERE tenant_id=$1 AND action='finance:case:manage'",f.tenantID).Scan(&stored);err!=nil{
        t.Fatal(err)
    }
    // Migration 055 must preserve the finance-case action while adding B2B.
    if _,err=f.pool.Exec(f.ctx,"INSERT INTO operator_action_grants(id,identity_id,tenant_id,action) VALUES('finance-grant','finance-identity',$1,'finance:case:manage')",f.tenantID);err!=nil{
        t.Fatalf("finance case action was dropped from the shared allowlist: %v",err)
    }
    if _,err=f.pool.Exec(f.ctx,"INSERT INTO operator_permission_events(id,action) VALUES('finance-event','finance:case:manage')");err!=nil{
        t.Fatalf("finance case event action was dropped from the shared allowlist: %v",err)
    }
}

func TestPostgresCredentialCreateRejectsInvisiblePropertyAndRollsBackAudit(t *testing.T){
    f:=newCredentialPostgresFixture(t)
    outsider:=addCredentialTestIdentity(t,f.ctx,f.pool,f.tenantID,f.organizationID,f.propertyID,false,true)
    now:=time.Now().UTC().Truncate(time.Microsecond)
    record:=CredentialRecord{ID:"credential-invisible",TenantID:f.tenantID,OrganizationID:f.organizationID,
        PropertyIDs:[]string{f.propertyID},Scopes:[]Scope{ScopePropertiesRead},Digest:strings.Repeat("b",64),
        CreatedBy:outsider,Reason:"must not issue without property visibility",CreatedAt:now}
    if err:=f.repo.Create(f.ctx,record);err!=ErrCredentialManagementDenied{
        t.Fatalf("invisible property issuance should deny: %v",err)
    }
    if _,err:=f.pool.Exec(f.ctx,`
        CREATE FUNCTION reject_credential_issue_event() RETURNS trigger LANGUAGE plpgsql
        AS 'BEGIN RAISE EXCEPTION ''audit unavailable''; END;'
    `);err!=nil{t.Fatal(err)}
    if _,err:=f.pool.Exec(f.ctx,`
        CREATE TRIGGER reject_credential_issue_event BEFORE INSERT ON b2b_integration_credential_events
        FOR EACH ROW EXECUTE FUNCTION reject_credential_issue_event()
    `);err!=nil{t.Fatal(err)}
    record.ID="credential-audit-failure"
    record.Digest=strings.Repeat("c",64)
    record.CreatedBy=f.actorID
    record.Reason="audit failure must rollback credential"
    if err:=f.repo.Create(f.ctx,record);err!=ErrCredentialRepository{
        t.Fatalf("issuance audit failure should fail closed: %v",err)
    }
    var count int
    if err:=f.pool.QueryRow(f.ctx,"SELECT count(*) FROM b2b_integration_credentials WHERE id=$1",record.ID).Scan(&count);err!=nil||count!=0{
        t.Fatalf("credential row survived failed audit transaction: count=%d err=%v",count,err)
    }
}
