package b2bintegration

import (
    "context"
    "encoding/json"
    "errors"
    "strings"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
)

var ErrCredentialRepository = errors.New("integration credential repository operation failed")

func (r PostgresCredentialRepository) ResolveTenantForOrganization(ctx context.Context,identityID,organizationID string)(string,error){
    if r.DB==nil||strings.TrimSpace(identityID)==""||strings.TrimSpace(organizationID)==""{return "",ErrCredentialManagementDenied}
    var tenantID string
    err:=r.DB.QueryRow(ctx,`
        SELECT o.tenant_id
        FROM organizations o
        JOIN organization_memberships om ON om.organization_id=o.id AND om.tenant_id=o.tenant_id
        JOIN identity_memberships im ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id AND im.role=om.identity_role
        WHERE o.id=$1 AND o.status='active' AND om.identity_id=$2
          AND om.status='active' AND im.status='active' AND im.role='operator'
        FOR SHARE OF o,om,im
    `,organizationID,identityID).Scan(&tenantID)
    if errors.Is(err,pgx.ErrNoRows){return "",ErrCredentialManagementDenied}
    if err!=nil{return "",ErrCredentialRepository}
    return tenantID,nil
}

func (r PostgresCredentialRepository) ResolveTenantForCredential(ctx context.Context,identityID,credentialID string)(string,error){
    if r.DB==nil||strings.TrimSpace(identityID)==""||strings.TrimSpace(credentialID)==""{return "",ErrCredentialManagementDenied}
    var tenantID string
    err:=r.DB.QueryRow(ctx,`
        SELECT c.tenant_id
        FROM b2b_integration_credentials c
        JOIN organization_memberships om ON om.organization_id=c.organization_id AND om.tenant_id=c.tenant_id
        JOIN identity_memberships im ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id AND im.role=om.identity_role
        WHERE c.id=$1 AND om.identity_id=$2 AND om.status='active'
          AND im.status='active' AND im.role='operator'
        FOR SHARE OF c,om,im
    `,credentialID,identityID).Scan(&tenantID)
    if errors.Is(err,pgx.ErrNoRows){return "",ErrCredentialManagementDenied}
    if err!=nil{return "",ErrCredentialRepository}
    return tenantID,nil
}

func (r PostgresCredentialRepository) HasGrant(ctx context.Context, tenantID, identityID, action string) (bool,error) {
    if r.DB==nil||strings.TrimSpace(tenantID)==""||strings.TrimSpace(identityID)==""||action!=credentialManageGrant {
        return false,ErrCredentialManagementDenied
    }
    var allowed bool
    err:=r.DB.QueryRow(ctx,`
        SELECT EXISTS(
            SELECT 1 FROM operator_action_grants g
            JOIN identity_memberships im ON im.identity_id=g.identity_id AND im.tenant_id=g.tenant_id
            WHERE g.tenant_id=$1 AND g.identity_id=$2 AND g.action=$3
              AND g.revoked_at IS NULL AND im.role='operator' AND im.status='active'
        )
    `,tenantID,identityID,action).Scan(&allowed)
    if err!=nil{return false,ErrCredentialRepository}
    return allowed,nil
}

// PostgresCredentialRepository persists only peppered digests. The tables it
// uses are coordinator-owned and are introduced by the #232 migration.
type PostgresCredentialRepository struct { DB *pgxpool.Pool }

func (r PostgresCredentialRepository) Create(ctx context.Context, record CredentialRecord) error {
    if r.DB == nil || record.ID == "" || record.TenantID == "" || record.OrganizationID == "" ||
        record.CreatedBy == "" || record.Digest == "" || len(record.Digest) != 64 ||
        strings.TrimSpace(record.Reason) == "" || len(record.Reason) > 500 ||
        len(record.PropertyIDs) == 0 || len(record.Scopes) == 0 || record.CreatedAt.IsZero() ||
        (record.ExpiresAt != nil && !record.ExpiresAt.After(record.CreatedAt)) {
        return ErrInvalidCredential
    }
    tx, err := r.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
    if err != nil { return ErrCredentialRepository }
    defer tx.Rollback(ctx)

    var membershipRole string
    err = tx.QueryRow(ctx, `
        SELECT om.role
        FROM organizations o
        JOIN organization_memberships om
          ON om.organization_id=o.id AND om.tenant_id=o.tenant_id
        JOIN identity_memberships im
          ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id
         AND im.role=om.identity_role AND im.role='operator'
        WHERE o.id=$1 AND o.tenant_id=$2 AND om.identity_id=$3
          AND o.status='active' AND om.status='active' AND im.status='active'
        FOR SHARE OF o,om,im
    `, record.OrganizationID, record.TenantID, record.CreatedBy).Scan(&membershipRole)
    if errors.Is(err, pgx.ErrNoRows) { return ErrCredentialManagementDenied }
    if err != nil { return ErrCredentialRepository }
    var grantID string
    err=tx.QueryRow(ctx,`
        SELECT id FROM operator_action_grants
        WHERE tenant_id=$1 AND identity_id=$2
          AND action='b2b:integrations:credentials:manage' AND revoked_at IS NULL
        FOR SHARE
    `,record.TenantID,record.CreatedBy).Scan(&grantID)
    if errors.Is(err,pgx.ErrNoRows){return ErrCredentialManagementDenied}
    if err!=nil{return ErrCredentialRepository}

    visible := make(map[string]struct{}, len(record.PropertyIDs))
    rows, err := tx.Query(ctx, `
        SELECT p.id
        FROM properties p
        JOIN organizations o ON o.id=p.organization_id AND o.tenant_id=p.tenant_id
        JOIN organization_memberships om
          ON om.organization_id=p.organization_id AND om.tenant_id=p.tenant_id
         AND om.identity_id=$1 AND om.status='active'
        JOIN identity_memberships im
          ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id
         AND im.role=om.identity_role AND im.status='active'
        LEFT JOIN property_memberships pm
          ON pm.property_id=p.id AND pm.organization_id=p.organization_id
         AND pm.tenant_id=p.tenant_id AND pm.identity_id=om.identity_id
         AND pm.identity_role=om.identity_role AND pm.status='active'
        WHERE p.tenant_id=$2 AND p.organization_id=$3 AND p.status='active'
          AND o.status='active' AND p.id=ANY($4::text[])
          AND (om.role IN ('owner','admin','manager') OR pm.id IS NOT NULL)
        FOR SHARE OF o,om,im,p
    `, record.CreatedBy, record.TenantID, record.OrganizationID, record.PropertyIDs)
    if err != nil { return ErrCredentialRepository }
    for rows.Next() {
        var propertyID string
        if err = rows.Scan(&propertyID); err != nil { rows.Close(); return ErrCredentialRepository }
        visible[propertyID] = struct{}{}
    }
    rowsErr := rows.Err()
    rows.Close()
    if rowsErr != nil || len(visible) != len(record.PropertyIDs) { return ErrCredentialManagementDenied }
    if membershipRole!="owner"&&membershipRole!="admin"&&membershipRole!="manager" {
        locked:=make(map[string]struct{},len(record.PropertyIDs))
        lockRows,lockErr:=tx.Query(ctx,`
            SELECT property_id FROM property_memberships
            WHERE tenant_id=$1 AND organization_id=$2 AND identity_id=$3
              AND identity_role='operator' AND status='active'
              AND property_id=ANY($4::text[])
            FOR SHARE
        `,record.TenantID,record.OrganizationID,record.CreatedBy,record.PropertyIDs)
        if lockErr!=nil{return ErrCredentialRepository}
        for lockRows.Next(){var propertyID string;if lockErr=lockRows.Scan(&propertyID);lockErr!=nil{lockRows.Close();return ErrCredentialRepository};locked[propertyID]=struct{}{}}
        lockErr=lockRows.Err();lockRows.Close()
        if lockErr!=nil||len(locked)!=len(record.PropertyIDs){return ErrCredentialManagementDenied}
    }

    _, err = tx.Exec(ctx, `
        INSERT INTO b2b_integration_credentials
            (id,tenant_id,organization_id,digest,created_by_identity_id,created_at,expires_at)
        VALUES($1,$2,$3,$4,$5,$6,$7)
    `, record.ID, record.TenantID, record.OrganizationID, record.Digest, record.CreatedBy, record.CreatedAt, record.ExpiresAt)
    if err != nil { return ErrCredentialRepository }
    for _, propertyID := range record.PropertyIDs {
        if _, err = tx.Exec(ctx, `
            INSERT INTO b2b_integration_credential_properties
                (credential_id,tenant_id,organization_id,property_id)
            VALUES($1,$2,$3,$4)
        `, record.ID, record.TenantID, record.OrganizationID, propertyID); err != nil { return ErrCredentialRepository }
    }
    for _, scope := range record.Scopes {
        if !knownScope(scope) { return ErrInvalidCredential }
        if _, err = tx.Exec(ctx, `
            INSERT INTO b2b_integration_credential_scopes(credential_id,tenant_id,organization_id,scope)
            VALUES($1,$2,$3,$4)
        `, record.ID, record.TenantID, record.OrganizationID, string(scope)); err != nil { return ErrCredentialRepository }
    }
    state, _ := json.Marshal(map[string]any{"property_count":len(record.PropertyIDs),"scopes":record.Scopes,"expires_at":record.ExpiresAt})
    if _, err = tx.Exec(ctx, `
        INSERT INTO b2b_integration_credential_events
            (id,credential_id,tenant_id,actor_identity_id,event_type,reason,before_state,after_state,created_at)
        VALUES($1,$2,$3,$4,'issued',$5,'{}'::jsonb,$6::jsonb,$7)
    `, record.ID+"-issued", record.ID, record.TenantID, record.CreatedBy, record.Reason, string(state), record.CreatedAt); err != nil {
        return ErrCredentialRepository
    }
    if err = tx.Commit(ctx); err != nil { return ErrCredentialRepository }
    return nil
}

func (r PostgresCredentialRepository) GetByID(ctx context.Context, tenantID, id string) (CredentialRecord, error) {
    return r.load(ctx, "c.tenant_id=$1 AND c.id=$2", tenantID, id)
}

func (r PostgresCredentialRepository) GetByDigest(ctx context.Context, digest string) (CredentialRecord, error) {
    return r.load(ctx, "c.digest=$1", digest)
}

func (r PostgresCredentialRepository) load(ctx context.Context, predicate string, args ...any) (CredentialRecord, error) {
    var record CredentialRecord
    if r.DB == nil { return record, ErrCredentialRepository }
    tx, err := r.DB.BeginTx(ctx, pgx.TxOptions{AccessMode:pgx.ReadOnly})
    if err != nil { return record, ErrCredentialRepository }
    defer tx.Rollback(ctx)
    query := "SELECT c.id,c.tenant_id,c.organization_id,c.digest,c.created_by_identity_id,c.created_at,c.expires_at,c.revoked_at,c.last_used_at FROM b2b_integration_credentials c WHERE "+predicate
    err = tx.QueryRow(ctx, query, args...).Scan(&record.ID,&record.TenantID,&record.OrganizationID,&record.Digest,&record.CreatedBy,&record.CreatedAt,&record.ExpiresAt,&record.RevokedAt,&record.LastUsedAt)
    if errors.Is(err,pgx.ErrNoRows) { return CredentialRecord{},ErrInvalidCredential }
    if err != nil { return CredentialRecord{},ErrCredentialRepository }
    rows, err := tx.Query(ctx,"SELECT property_id FROM b2b_integration_credential_properties WHERE credential_id=$1 ORDER BY property_id",record.ID)
    if err != nil { return CredentialRecord{},ErrCredentialRepository }
    for rows.Next() { var id string; if err=rows.Scan(&id);err!=nil { rows.Close();return CredentialRecord{},ErrCredentialRepository };record.PropertyIDs=append(record.PropertyIDs,id) }
    rowsErr:=rows.Err();rows.Close();if rowsErr!=nil{return CredentialRecord{},ErrCredentialRepository}
    rows,err=tx.Query(ctx,"SELECT scope FROM b2b_integration_credential_scopes WHERE credential_id=$1 ORDER BY scope",record.ID)
    if err!=nil{return CredentialRecord{},ErrCredentialRepository}
    for rows.Next(){var scope string;if err=rows.Scan(&scope);err!=nil{rows.Close();return CredentialRecord{},ErrCredentialRepository};record.Scopes=append(record.Scopes,Scope(scope))}
    rowsErr=rows.Err();rows.Close();if rowsErr!=nil{return CredentialRecord{},ErrCredentialRepository}
    if err=tx.Commit(ctx);err!=nil{return CredentialRecord{},ErrCredentialRepository}
    return record,nil
}

func (r PostgresCredentialRepository) Revoke(ctx context.Context, tenantID, id, actorID, reason string, now time.Time) error {
    if r.DB==nil||strings.TrimSpace(tenantID)==""||strings.TrimSpace(id)==""||strings.TrimSpace(actorID)==""||strings.TrimSpace(reason)==""||len(reason)>500||now.IsZero(){return ErrInvalidCredential}
    tx,err:=r.DB.BeginTx(ctx,pgx.TxOptions{})
    if err!=nil{return ErrCredentialRepository}
    defer tx.Rollback(ctx)
    var revokedAt *time.Time
    var organizationID string
    err=tx.QueryRow(ctx,"SELECT revoked_at,organization_id FROM b2b_integration_credentials WHERE tenant_id=$1 AND id=$2 FOR UPDATE",tenantID,id).Scan(&revokedAt,&organizationID)
    if errors.Is(err,pgx.ErrNoRows){return ErrInvalidCredential}
    if err!=nil{return ErrCredentialRepository}
    var grantID string
    err=tx.QueryRow(ctx,`
        SELECT id FROM operator_action_grants
        WHERE tenant_id=$1 AND identity_id=$2
          AND action='b2b:integrations:credentials:manage' AND revoked_at IS NULL
        FOR SHARE
    `,tenantID,actorID).Scan(&grantID)
    if errors.Is(err,pgx.ErrNoRows){return ErrCredentialManagementDenied}
    if err!=nil{return ErrCredentialRepository}
    var membershipID string
    err=tx.QueryRow(ctx,`
        SELECT om.id FROM organization_memberships om
        JOIN identity_memberships im ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id AND im.role=om.identity_role
        WHERE om.tenant_id=$1 AND om.organization_id=$2 AND om.identity_id=$3
          AND om.status='active' AND im.status='active' AND im.role='operator'
        FOR SHARE OF om,im
    `,tenantID,organizationID,actorID).Scan(&membershipID)
    if errors.Is(err,pgx.ErrNoRows){return ErrCredentialManagementDenied}
    if err!=nil{return ErrCredentialRepository}
    if revokedAt!=nil { return tx.Commit(ctx) }
    tag,err:=tx.Exec(ctx,`
        UPDATE b2b_integration_credentials
        SET revoked_at=$1,revoked_by_identity_id=$2,revoke_reason=$3
        WHERE tenant_id=$4 AND id=$5 AND revoked_at IS NULL
    `,now,actorID,reason,tenantID,id)
    if err!=nil||tag.RowsAffected()!=1{return ErrCredentialRepository}
    before,_:=json.Marshal(map[string]any{"revoked":false})
    after,_:=json.Marshal(map[string]any{"revoked":true,"revoked_at":now.UTC()})
    if _,err=tx.Exec(ctx,`
        INSERT INTO b2b_integration_credential_events
            (id,credential_id,tenant_id,actor_identity_id,event_type,reason,before_state,after_state,created_at)
        VALUES($1,$2,$3,$4,'revoked',$5,$6::jsonb,$7::jsonb,$8)
    `,id+"-revoked",id,tenantID,actorID,reason,string(before),string(after),now);err!=nil{return ErrCredentialRepository}
    if err=tx.Commit(ctx);err!=nil{return ErrCredentialRepository}
    return nil
}

func (r PostgresCredentialRepository) MarkUsed(ctx context.Context, tenantID, id string, now time.Time) error {
    if r.DB==nil{return ErrCredentialRepository}
    tag,err:=r.DB.Exec(ctx,`
        UPDATE b2b_integration_credentials
        SET last_used_at=GREATEST(COALESCE(last_used_at,$1),$1)
        WHERE tenant_id=$2 AND id=$3 AND revoked_at IS NULL
          AND (expires_at IS NULL OR expires_at>$1)
    `,now,tenantID,id)
    if err!=nil||tag.RowsAffected()!=1{return ErrInvalidCredential}
    return nil
}

// PostgresAuthorizationResolver binds every credential use to the actual
// authenticated identity, active organization membership and current property
// delegation. Order command authority remains a separate B2B-006 decision.
type PostgresAuthorizationResolver struct { DB *pgxpool.Pool }

func (r PostgresAuthorizationResolver) ResolveCurrent(ctx context.Context, identityID, tenantID, organizationID, propertyID string) (AuthorizationContext,error) {
    var result AuthorizationContext
    if r.DB==nil||identityID==""||tenantID==""||organizationID==""||propertyID=="" { return result,ErrAccessDenied }
    tx,err:=r.DB.BeginTx(ctx,pgx.TxOptions{IsoLevel:pgx.Serializable})
    if err!=nil{return result,ErrAccessDenied}
    defer tx.Rollback(ctx)
    var orgRole,identityRole,orgMembershipStatus,identityMembershipStatus,organizationStatus,propertyStatus string
    err=tx.QueryRow(ctx,`
        SELECT om.role,om.identity_role,om.status,im.status,o.status,p.status
        FROM organizations o
        JOIN organization_memberships om ON om.organization_id=o.id AND om.tenant_id=o.tenant_id
        JOIN identity_memberships im ON im.identity_id=om.identity_id AND im.tenant_id=om.tenant_id AND im.role=om.identity_role
        JOIN properties p ON p.organization_id=o.id AND p.tenant_id=o.tenant_id
        WHERE im.identity_id=$1 AND o.tenant_id=$2 AND o.id=$3 AND p.id=$4
        FOR SHARE OF o,om,im,p
    `,identityID,tenantID,organizationID,propertyID).Scan(&orgRole,&identityRole,&orgMembershipStatus,&identityMembershipStatus,&organizationStatus,&propertyStatus)
    if errors.Is(err,pgx.ErrNoRows){return result,ErrAccessDenied}
    if err!=nil||orgMembershipStatus!="active"||identityMembershipStatus!="active"||organizationStatus!="active"||propertyStatus!="active"{
        return result,ErrAccessDenied
    }
    visible:=orgRole=="owner"||orgRole=="admin"||orgRole=="manager"
    if !visible {
        var propertyMembershipID string
        err=tx.QueryRow(ctx,`
            SELECT id FROM property_memberships
            WHERE property_id=$1 AND organization_id=$2 AND tenant_id=$3
              AND identity_id=$4 AND identity_role=$5 AND status='active'
            FOR SHARE
        `,propertyID,organizationID,tenantID,identityID,identityRole).Scan(&propertyMembershipID)
        if errors.Is(err,pgx.ErrNoRows){return result,ErrAccessDenied}
        if err!=nil{return result,ErrAccessDenied}
        visible=true
    }
    if err=tx.Commit(ctx);err!=nil{return result,ErrAccessDenied}
    result=AuthorizationContext{TenantID:tenantID,OrganizationID:organizationID,PropertyID:propertyID,ActiveMembership:true,PropertyVisible:visible,OrderCreateCapability:false}
    if !visible{return AuthorizationContext{},ErrAccessDenied}
    return result,nil
}

var _ CredentialRepository = PostgresCredentialRepository{}
var _ CredentialGrantChecker = PostgresCredentialRepository{}
var _ CredentialTenantResolver = PostgresCredentialRepository{}
var _ AuthorizationResolver = PostgresAuthorizationResolver{}
