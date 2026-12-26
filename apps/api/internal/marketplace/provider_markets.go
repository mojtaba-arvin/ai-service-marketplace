package marketplace

import (
    "context"
    "errors"
    "strconv"
    "strings"
    "time"

    "github.com/jackc/pgx/v5"
)

var (
    ErrInvalidProviderMarketCode = errors.New("invalid provider market code")
    ErrProviderMarketNotFound = errors.New("provider market membership not found")
    ErrProviderMarketPreconditionRequired = errors.New("provider market membership version is required")
    ErrInvalidProviderMarketVersion = errors.New("invalid provider market membership version")
    ErrProviderMarketVersionConflict = errors.New("provider market membership version conflict")
)

type ProviderMarketMembership struct {
    ID string `json:"id"`
    MarketCode string `json:"market_code"`
    Active bool `json:"active"`
    MarketEnabled bool `json:"market_enabled"`
    Version int `json:"version"`
    CreatedAt time.Time `json:"created_at"`
    UpdatedAt time.Time `json:"updated_at"`
    ProviderID string `json:"-"`
    TenantID string `json:"-"`
}

func normalizeProviderMarketCode(raw string) (string,error) {
    code := strings.ToUpper(strings.TrimSpace(raw))
    if !marketCodePattern.MatchString(code) {
        return "",ErrInvalidProviderMarketCode
    }
    return code,nil
}

// An empty If-Match is represented by version zero. The store permits that
// only for an idempotent DELETE of an already inactive membership.
func parseProviderMarketVersion(raw string) (int,error) {
    raw = strings.TrimSpace(raw)
    if raw == "" {
        return 0,nil
    }
    if len(raw) < 3 || raw[0] != '"' || raw[len(raw)-1] != '"' {
        return 0,ErrInvalidProviderMarketVersion
    }
    version,err := strconv.Atoi(raw[1:len(raw)-1])
    if err != nil || version < 1 {
        return 0,ErrInvalidProviderMarketVersion
    }
    return version,nil
}

func providerProfileIDForMarketTx(ctx context.Context, tx pgx.Tx, actor Actor, exclusive bool) (string,error) {
    if actor.Role != RoleProfessional || actor.SubjectID == "" || strings.TrimSpace(actor.TenantID) == "" {
        return "",ErrForbidden
    }
    if err := authorizeMembershipTx(ctx,tx,actor,RoleProfessional); err != nil {
        return "",err
    }
    lock := "FOR SHARE"
    if exclusive {
        lock = "FOR UPDATE"
    }
    var providerID string
    query := "SELECT id FROM provider_profiles WHERE identity_id=$1 AND tenant_id=$2 " + lock
    err := tx.QueryRow(ctx,query,actor.SubjectID,strings.TrimSpace(actor.TenantID)).Scan(&providerID)
    if errors.Is(err,pgx.ErrNoRows) {
        return "",ErrProviderNotFound
    }
    return providerID,err
}

func (s *Store) ListProviderMarketMemberships(ctx context.Context, actor Actor) ([]ProviderMarketMembership,error) {
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil {
        return nil,err
    }
    defer tx.Rollback(ctx)

    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,false)
    if err != nil {
        return nil,err
    }
    rows,err := tx.Query(ctx,`
        SELECT pm.id,pm.market_code,pm.active,m.enabled,pm.version,pm.created_at,pm.updated_at
        FROM provider_market_memberships pm
        JOIN markets m ON m.code=pm.market_code
        WHERE pm.provider_id=$1 AND pm.tenant_id=$2
        ORDER BY pm.market_code,pm.created_at,pm.id
    `,providerID,strings.TrimSpace(actor.TenantID))
    if err != nil {
        return nil,err
    }
    memberships := make([]ProviderMarketMembership,0)
    for rows.Next() {
        var item ProviderMarketMembership
        if err = rows.Scan(&item.ID,&item.MarketCode,&item.Active,&item.MarketEnabled,&item.Version,&item.CreatedAt,&item.UpdatedAt); err != nil {
            rows.Close()
            return nil,err
        }
        item.ProviderID = providerID
        item.TenantID = strings.TrimSpace(actor.TenantID)
        memberships = append(memberships,item)
    }
    if err = rows.Err(); err != nil {
        rows.Close()
        return nil,err
    }
    rows.Close()
    if err = tx.Commit(ctx); err != nil {
        return nil,err
    }
    return memberships,nil
}

func (s *Store) SetProviderMarketMembership(ctx context.Context, actor Actor, rawMarketCode string) (ProviderMarketMembership,bool,error) {
    marketCode,err := normalizeProviderMarketCode(rawMarketCode)
    if err != nil {
        return ProviderMarketMembership{},false,err
    }
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil {
        return ProviderMarketMembership{},false,err
    }
    defer tx.Rollback(ctx)
    tenantID := strings.TrimSpace(actor.TenantID)
    if err = lockProviderServiceAreaScopeTx(ctx,tx,tenantID,marketCode); err != nil {
        return ProviderMarketMembership{},false,err
    }

    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil {
        return ProviderMarketMembership{},false,err
    }

    var membership ProviderMarketMembership
    err = tx.QueryRow(ctx,`
        SELECT pm.id,pm.market_code,pm.active,m.enabled,pm.version,pm.created_at,pm.updated_at
        FROM provider_market_memberships pm
        JOIN markets m ON m.code=pm.market_code
        WHERE pm.provider_id=$1 AND pm.tenant_id=$2 AND pm.market_code=$3
        FOR UPDATE OF pm
    `,providerID,strings.TrimSpace(actor.TenantID),marketCode).Scan(
        &membership.ID,&membership.MarketCode,&membership.Active,&membership.MarketEnabled,
        &membership.Version,&membership.CreatedAt,&membership.UpdatedAt,
    )
    existing := err == nil
    if err != nil && !errors.Is(err,pgx.ErrNoRows) {
        return ProviderMarketMembership{},false,err
    }
    membership.ProviderID = providerID
    membership.TenantID = strings.TrimSpace(actor.TenantID)

    if existing && membership.Active {
        if err = tx.Commit(ctx); err != nil {
            return ProviderMarketMembership{},false,err
        }
        return membership,false,nil
    }

    var enabled bool
    err = tx.QueryRow(ctx,`SELECT enabled FROM markets WHERE code=$1 FOR SHARE`,marketCode).Scan(&enabled)
    if errors.Is(err,pgx.ErrNoRows) || (err == nil && !enabled) {
        return ProviderMarketMembership{},false,ErrMarketUnavailable
    }
    if err != nil {
        return ProviderMarketMembership{},false,err
    }

    created := !existing
    if created {
        membership.ID,err = newID()
        if err != nil {
            return ProviderMarketMembership{},false,err
        }
        err = tx.QueryRow(ctx,`
            INSERT INTO provider_market_memberships(
                id,provider_id,tenant_id,market_code,active,version,
                created_by_identity_id,updated_by_identity_id
            ) VALUES($1,$2,$3,$4,true,1,$5,$5)
            RETURNING id,market_code,active,version,created_at,updated_at
        `,membership.ID,providerID,strings.TrimSpace(actor.TenantID),marketCode,actor.SubjectID).Scan(
            &membership.ID,&membership.MarketCode,&membership.Active,&membership.Version,
            &membership.CreatedAt,&membership.UpdatedAt,
        )
        if err != nil {
            return ProviderMarketMembership{},false,err
        }
        membership.MarketEnabled = true
        membership.ProviderID = providerID
        membership.TenantID = strings.TrimSpace(actor.TenantID)
        if err = insertProviderMarketMembershipAudit(ctx,tx,actor,membership,"enrolled",nil,nil); err != nil {
            return ProviderMarketMembership{},false,err
        }
        if err = appendProviderCurrentLifecycleForMembership(ctx,tx,providerID,strings.TrimSpace(actor.TenantID),marketCode); err != nil {
            return ProviderMarketMembership{},false,err
        }
    } else {
        previousActive := false
        previousVersion := membership.Version
        err = tx.QueryRow(ctx,`
            UPDATE provider_market_memberships
            SET active=true,version=version+1,updated_by_identity_id=$2,updated_at=now()
            WHERE id=$1
            RETURNING id,market_code,active,version,created_at,updated_at
        `,membership.ID,actor.SubjectID).Scan(
            &membership.ID,&membership.MarketCode,&membership.Active,&membership.Version,
            &membership.CreatedAt,&membership.UpdatedAt,
        )
        if err != nil {
            return ProviderMarketMembership{},false,err
        }
        membership.MarketEnabled = true
        membership.ProviderID = providerID
        membership.TenantID = strings.TrimSpace(actor.TenantID)
        if err = insertProviderMarketMembershipAudit(ctx,tx,actor,membership,"reactivated",&previousActive,&previousVersion); err != nil {
            return ProviderMarketMembership{},false,err
        }
        if err = appendProviderActivationForMembership(ctx,tx,providerID,strings.TrimSpace(actor.TenantID),marketCode); err != nil {
            return ProviderMarketMembership{},false,err
        }
    }

    if err = tx.Commit(ctx); err != nil {
        return ProviderMarketMembership{},false,err
    }
    return membership,created,nil
}

func (s *Store) DeactivateProviderMarketMembership(ctx context.Context, actor Actor, rawMarketCode string, expectedVersion int) (ProviderMarketMembership,error) {
    marketCode,err := normalizeProviderMarketCode(rawMarketCode)
    if err != nil {
        return ProviderMarketMembership{},err
    }
    if expectedVersion < 0 {
        return ProviderMarketMembership{},ErrInvalidProviderMarketVersion
    }
    tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
    if err != nil {
        return ProviderMarketMembership{},err
    }
    defer tx.Rollback(ctx)
    tenantID := strings.TrimSpace(actor.TenantID)
    if err = lockProviderServiceAreaScopeTx(ctx,tx,tenantID,marketCode); err != nil {
        return ProviderMarketMembership{},err
    }

    providerID,err := providerProfileIDForMarketTx(ctx,tx,actor,true)
    if err != nil {
        return ProviderMarketMembership{},err
    }
    var membership ProviderMarketMembership
    err = tx.QueryRow(ctx,`
        SELECT pm.id,pm.market_code,pm.active,m.enabled,pm.version,pm.created_at,pm.updated_at
        FROM provider_market_memberships pm
        JOIN markets m ON m.code=pm.market_code
        WHERE pm.provider_id=$1 AND pm.tenant_id=$2 AND pm.market_code=$3
        FOR UPDATE OF pm
    `,providerID,strings.TrimSpace(actor.TenantID),marketCode).Scan(
        &membership.ID,&membership.MarketCode,&membership.Active,&membership.MarketEnabled,
        &membership.Version,&membership.CreatedAt,&membership.UpdatedAt,
    )
    if errors.Is(err,pgx.ErrNoRows) {
        return ProviderMarketMembership{},ErrProviderMarketNotFound
    }
    if err != nil {
        return ProviderMarketMembership{},err
    }
    membership.ProviderID = providerID
    membership.TenantID = strings.TrimSpace(actor.TenantID)

    if !membership.Active {
        if err = tx.Commit(ctx); err != nil {
            return ProviderMarketMembership{},err
        }
        return membership,nil
    }
    if expectedVersion == 0 {
        return ProviderMarketMembership{},ErrProviderMarketPreconditionRequired
    }
    if expectedVersion != membership.Version {
        return ProviderMarketMembership{},ErrProviderMarketVersionConflict
    }

    previousActive := true
    previousVersion := membership.Version
    err = tx.QueryRow(ctx,`
        UPDATE provider_market_memberships
        SET active=false,version=version+1,updated_by_identity_id=$2,updated_at=now()
        WHERE id=$1
        RETURNING id,market_code,active,version,created_at,updated_at
    `,membership.ID,actor.SubjectID).Scan(
        &membership.ID,&membership.MarketCode,&membership.Active,&membership.Version,
        &membership.CreatedAt,&membership.UpdatedAt,
    )
    if err != nil {
        return ProviderMarketMembership{},err
    }
    membership.ProviderID = providerID
    membership.TenantID = strings.TrimSpace(actor.TenantID)
    if err = insertProviderMarketMembershipAudit(ctx,tx,actor,membership,"deactivated",&previousActive,&previousVersion); err != nil {
        return ProviderMarketMembership{},err
    }
    if err = appendProviderDeactivationForMembership(ctx,tx,providerID,strings.TrimSpace(actor.TenantID),marketCode); err != nil {
        return ProviderMarketMembership{},err
    }
    if err = tx.Commit(ctx); err != nil {
        return ProviderMarketMembership{},err
    }
    return membership,nil
}

func insertProviderMarketMembershipAudit(ctx context.Context, tx pgx.Tx, actor Actor, membership ProviderMarketMembership, action string, previousActive *bool, previousVersion *int) error {
    auditID,err := newID()
    if err != nil {
        return err
    }
    _,err = tx.Exec(ctx,`
        INSERT INTO provider_market_membership_audit(
            id,membership_id,provider_id,tenant_id,market_code,actor_identity_id,
            action,previous_active,new_active,previous_version,new_version
        ) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
    `,auditID,membership.ID,membership.ProviderID,membership.TenantID,membership.MarketCode,
        actor.SubjectID,action,previousActive,membership.Active,previousVersion,membership.Version)
    return err
}
