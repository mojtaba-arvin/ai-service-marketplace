package marketplace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrProviderNotFound = errors.New("provider profile not found")
	ErrProviderNotEligible = errors.New("provider requires verified profile, verified skill, and active service area")
)

type ProviderProfile struct {
	ID          string     `json:"id"`
	IdentityID  string     `json:"identity_id"`
	TenantID    string     `json:"tenant_id"`
	DisplayName string     `json:"display_name"`
	Active      bool       `json:"active"`
	VerifiedAt  *time.Time `json:"verified_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type ProviderCandidate struct {
	ProviderID string `json:"provider_id"`
	IdentityID string `json:"identity_id"`
	DisplayName string `json:"display_name"`
}

func (s *Store) CreateProviderProfile(ctx context.Context, actor Actor, displayName string) (ProviderProfile, error) {
	displayName = strings.TrimSpace(displayName)
	if actor.Role != RoleProfessional || actor.SubjectID == "" || actor.TenantID == "" || displayName == "" || len(displayName) > 160 {
		return ProviderProfile{}, ErrForbidden
	}
	if err := Authorize(actor, Resource{TenantID: actor.TenantID, OwnerID: actor.SubjectID}, ActionProfileUpdate); err != nil {
		return ProviderProfile{}, err
	}
	id, err := newID()
	if err != nil { return ProviderProfile{}, err }
	var profile ProviderProfile
	err = s.DB.QueryRow(ctx, `
		INSERT INTO provider_profiles(id,identity_id,tenant_id,display_name)
		VALUES($1,$2,$3,$4)
		RETURNING id,identity_id,tenant_id,display_name,active,verified_at,created_at
	`, id, actor.SubjectID, actor.TenantID, displayName).Scan(&profile.ID,&profile.IdentityID,&profile.TenantID,
		&profile.DisplayName,&profile.Active,&profile.VerifiedAt,&profile.CreatedAt)
	if err != nil { return ProviderProfile{}, fmt.Errorf("create provider profile: %w", err) }
	return profile,nil
}

func (s *Store) authorizeProvider(ctx context.Context, actor Actor, providerID string, action Action) (string,error) {
	var identityID,tenantID string
	err := s.DB.QueryRow(ctx,`SELECT identity_id,tenant_id FROM provider_profiles WHERE id=$1`,providerID).Scan(&identityID,&tenantID)
	if errors.Is(err,pgx.ErrNoRows) { return "",ErrProviderNotFound }
	if err != nil { return "",err }
	if err = Authorize(actor,Resource{TenantID:tenantID,OwnerID:identityID},action); err != nil { return "",err }
	return identityID,nil
}

func authorizeProviderOperatorTx(ctx context.Context, tx pgx.Tx, actor Actor, providerID string, action Action) (string, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return "", ErrForbidden
	}
	var identityID, tenantID string
	err := tx.QueryRow(ctx, `
		SELECT identity_id,tenant_id FROM provider_profiles WHERE id=$1 FOR SHARE
	`, providerID).Scan(&identityID, &tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrProviderNotFound
	}
	if err != nil {
		return "", err
	}
	if tenantID != actor.TenantID {
		return "", ErrForbidden
	}
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: tenantID, OwnerID: identityID}, action); err != nil {
		return "", err
	}
	return identityID, nil
}

func (s *Store) AddProviderSkill(ctx context.Context, actor Actor, providerID, categoryID string) error {
	if _,err:=s.authorizeProvider(ctx,actor,providerID,ActionProfileUpdate); err!=nil { return err }
	enabled,err:=s.CanAcceptOrders(ctx,categoryID)
	if err!=nil { return err }
	if !enabled { return ErrCategoryDisabled }
	id,err:=newID()
	if err!=nil { return err }
	_,err=s.DB.Exec(ctx,`INSERT INTO provider_skills(id,provider_id,category_id) VALUES($1,$2,$3)`,id,providerID,categoryID)
	return err
}

func (s *Store) AddProviderServiceArea(ctx context.Context, actor Actor, providerID,marketCode,region,city,area string) error {
	profile,err := s.GetProviderProfileForActor(ctx,actor)
	if err != nil { return err }
	if profile.ID != providerID { return ErrForbidden }
	_,_,err = s.CreateProviderServiceArea(ctx,actor,marketCode,region,city,area)
	return err
}

func (s *Store) VerifyProviderProfile(ctx context.Context, actor Actor, providerID string) error {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = authorizeProviderOperatorTx(ctx, tx, actor, providerID, ActionProviderVerify); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE provider_profiles SET verified_at=now(),
			verified_by_identity_id=$2,updated_at=now()
		WHERE id=$1 AND verified_at IS NULL
	`, providerID, actor.SubjectID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		if err = appendProviderLifecycleEventsForProfile(ctx, tx, providerID, "provider.verified"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// RevokeProviderVerification records a global verification revocation and emits
// one per-market event for every currently active explicit membership.
func (s *Store) RevokeProviderVerification(ctx context.Context, actor Actor, providerID string) error {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = authorizeProviderOperatorTx(ctx, tx, actor, providerID, ActionProviderVerify); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE provider_profiles
		SET verified_at=NULL,verified_by_identity_id=NULL,updated_at=now()
		WHERE id=$1 AND verified_at IS NOT NULL
	`, providerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		if err = appendProviderLifecycleEventsForProfile(ctx, tx, providerID, "provider.revoked"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) VerifyProviderSkill(ctx context.Context, actor Actor, providerID, categoryID string) error {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = authorizeProviderOperatorTx(ctx, tx, actor, providerID, ActionProviderVerify); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE provider_skills SET verified_at=COALESCE(verified_at,now()),
			verified_by_identity_id=COALESCE(verified_by_identity_id,$3)
		WHERE provider_id=$1 AND category_id=$2
	`, providerID, categoryID, actor.SubjectID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrProviderNotEligible
	}
	return tx.Commit(ctx)
}

func (s *Store) SetProviderActive(ctx context.Context, actor Actor, providerID string, active bool) error {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = authorizeProviderOperatorTx(ctx, tx, actor, providerID, ActionProviderVerify); err != nil {
		return err
	}
	if active {
		var eligible bool
		err = tx.QueryRow(ctx, `
			SELECT p.verified_at IS NOT NULL
				AND EXISTS(SELECT 1 FROM provider_skills ps WHERE ps.provider_id=p.id AND ps.verified_at IS NOT NULL)
				AND EXISTS(
                    SELECT 1 FROM provider_service_areas sa
                    JOIN provider_market_memberships pm ON pm.provider_id=sa.provider_id AND pm.tenant_id=p.tenant_id AND pm.market_code=sa.market_code AND pm.active=true
                    JOIN markets m ON m.code=sa.market_code AND m.enabled=true
                    WHERE sa.provider_id=p.id AND sa.active=true
                )
			FROM provider_profiles p WHERE p.id=$1
		`, providerID).Scan(&eligible)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProviderNotFound
		}
		if err != nil {
			return err
		}
		if !eligible {
			return ErrProviderNotEligible
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE provider_profiles SET active=$2,updated_at=now() WHERE id=$1 AND active IS DISTINCT FROM $2`, providerID, active)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		eventType := "provider.deactivated"
		if active {
			eventType = "provider.activated"
		}
		if err = appendProviderLifecycleEventsForProfile(ctx, tx, providerID, eventType); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// FindEligibleProviders fails closed unless the category and every ancestor are
// enabled, the profile is active/verified, the skill is verified, and the
// service-area tuple matches exactly.
func (s *Store) FindEligibleProviders(ctx context.Context, categoryID,country,region,city,area string) ([]ProviderCandidate,error) {
	country=strings.ToUpper(strings.TrimSpace(country))
	if len(country)!=2 || region=="" || city=="" || area=="" { return nil,errors.New("complete service area is required") }
	rows,err:=s.DB.Query(ctx,`
		WITH RECURSIVE ancestors AS (
			SELECT id,parent_id,enabled FROM service_categories WHERE id=$1
			UNION ALL
			SELECT c.id,c.parent_id,c.enabled FROM service_categories c JOIN ancestors a ON c.id=a.parent_id
		)
		SELECT DISTINCT p.id,p.identity_id,p.display_name
		FROM provider_profiles p
		JOIN provider_skills ps ON ps.provider_id=p.id AND ps.category_id=$1 AND ps.verified_at IS NOT NULL
		JOIN provider_service_areas sa ON sa.provider_id=p.id AND sa.active=true
		JOIN provider_market_memberships pm ON pm.provider_id=p.id AND pm.tenant_id=p.tenant_id AND pm.market_code=sa.market_code AND pm.active=true
		JOIN markets m ON m.code=sa.market_code AND m.enabled=true
		WHERE p.active=true AND p.verified_at IS NOT NULL
		  AND sa.market_code=$2 AND sa.region_code=$3 AND sa.city_code=$4 AND sa.area_code=$5
		  AND (SELECT COALESCE(bool_and(enabled),false) FROM ancestors)
		ORDER BY p.id
	`,categoryID,country,region,city,area)
	if err!=nil { return nil,err }
	defer rows.Close()
	candidates:=make([]ProviderCandidate,0)
	for rows.Next() {
		var candidate ProviderCandidate
		if err=rows.Scan(&candidate.ProviderID,&candidate.IdentityID,&candidate.DisplayName); err!=nil { return nil,err }
		candidates=append(candidates,candidate)
	}
	if err=rows.Err(); err!=nil { return nil,err }
	return candidates,nil
}
