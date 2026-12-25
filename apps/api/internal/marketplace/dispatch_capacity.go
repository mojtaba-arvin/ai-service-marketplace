package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrDispatchCapacityInput = errors.New("invalid dispatch capacity scope input")
	ErrDispatchCapacityVersionConflict = errors.New("dispatch capacity scope version conflict")
	ErrDispatchCapacityUnavailable = errors.New("dispatch capacity schema is not installed")
)

type DispatchCapacityScopeInput struct {
	MarketCode string
	CategoryID string
	RegionCode string
	CityCode string
	AreaCode string
	Open bool
	EffectiveFrom time.Time
	EffectiveUntil time.Time
	Reason string
	ExpectedVersion int
}

type DispatchCapacityScope struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	MarketCode string `json:"market_code"`
	CategoryID string `json:"category_id"`
	RegionCode string `json:"region_code"`
	CityCode string `json:"city_code"`
	AreaCode string `json:"area_code"`
	Status string `json:"status"`
	EffectiveFrom time.Time `json:"effective_from"`
	EffectiveUntil time.Time `json:"effective_until"`
	Reason string `json:"reason"`
	Version int `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func normalizeDispatchCapacityInput(input DispatchCapacityScopeInput) (DispatchCapacityScopeInput, error) {
	input.MarketCode = strings.ToUpper(strings.TrimSpace(input.MarketCode))
	input.CategoryID = strings.TrimSpace(input.CategoryID)
	input.RegionCode = strings.TrimSpace(input.RegionCode)
	input.CityCode = strings.TrimSpace(input.CityCode)
	input.AreaCode = strings.TrimSpace(input.AreaCode)
	input.Reason = strings.TrimSpace(input.Reason)
	if !marketCodePattern.MatchString(input.MarketCode) ||
		!featureFlagIDPattern.MatchString(input.CategoryID) ||
		!geographyNodeCodePattern.MatchString(input.RegionCode) ||
		!geographyNodeCodePattern.MatchString(input.CityCode) ||
		!geographyNodeCodePattern.MatchString(input.AreaCode) ||
		input.Reason == "" || len(input.Reason) > 500 ||
		input.ExpectedVersion < 0 ||
		input.EffectiveFrom.IsZero() || input.EffectiveUntil.IsZero() ||
		!input.EffectiveUntil.After(input.EffectiveFrom) {
		return DispatchCapacityScopeInput{}, ErrDispatchCapacityInput
	}
	input.EffectiveFrom = input.EffectiveFrom.UTC().Truncate(time.Microsecond)
	input.EffectiveUntil = input.EffectiveUntil.UTC().Truncate(time.Microsecond)
	return input, nil
}

// SetDispatchCapacityScope performs authorization, optimistic concurrency,
// state mutation and append-only audit insertion in one transaction.
func (s *Store) SetDispatchCapacityScope(ctx context.Context, actor Actor, input DispatchCapacityScopeInput) (DispatchCapacityScope, error) {
	input, err := normalizeDispatchCapacityInput(input)
	if err != nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return DispatchCapacityScope{}, ErrDispatchCapacityInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return DispatchCapacityScope{}, err }
	defer tx.Rollback(ctx)
	var schemaAvailable bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('dispatch_capacity_scopes') IS NOT NULL`).Scan(&schemaAvailable); err != nil {
		return DispatchCapacityScope{}, err
	}
	if !schemaAvailable {
		return DispatchCapacityScope{}, ErrDispatchCapacityUnavailable
	}
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionDispatchCapacityManage); err != nil {
		return DispatchCapacityScope{}, err
	}
	var targetExists bool
	if err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM markets m
			JOIN service_categories c ON c.id=$2 AND c.enabled=true
			WHERE m.code=$1 AND m.enabled=true
		)
	`, input.MarketCode, input.CategoryID).Scan(&targetExists); err != nil { return DispatchCapacityScope{}, err }
	if !targetExists { return DispatchCapacityScope{}, ErrMarketUnavailable }
	if err = validateProviderServiceAreaCatalog(GeographyCatalogDirectory(), input.MarketCode, input.RegionCode, input.CityCode, input.AreaCode); err != nil {
		return DispatchCapacityScope{}, err
	}

	lockKey := strings.Join([]string{actor.TenantID,input.MarketCode,input.CategoryID,input.RegionCode,input.CityCode,input.AreaCode}, ":")
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "dispatch-capacity:"+lockKey); err != nil {
		return DispatchCapacityScope{}, err
	}
	var current DispatchCapacityScope
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,market_code,category_id,region_code,city_code,area_code,status,
			effective_from,effective_until,reason,version,created_at,updated_at
		FROM dispatch_capacity_scopes
		WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3 AND region_code=$4
			AND city_code=$5 AND area_code=$6 AND effective_from=$7
		FOR UPDATE
	`, actor.TenantID,input.MarketCode,input.CategoryID,input.RegionCode,input.CityCode,input.AreaCode,input.EffectiveFrom).Scan(
		&current.ID,&current.TenantID,&current.MarketCode,&current.CategoryID,&current.RegionCode,&current.CityCode,&current.AreaCode,
		&current.Status,&current.EffectiveFrom,&current.EffectiveUntil,&current.Reason,&current.Version,&current.CreatedAt,&current.UpdatedAt)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) { return DispatchCapacityScope{}, err }
	if (!exists && input.ExpectedVersion != 0) || (exists && current.Version != input.ExpectedVersion) {
		return DispatchCapacityScope{}, ErrDispatchCapacityVersionConflict
	}
	status := "closed"
	action := "closed"
	if input.Open { status = "open"; action = "opened" }
	if exists && current.Status == status { action = "window_updated" }
	var previous any
	var scope DispatchCapacityScope
	if exists {
		previous, err = json.Marshal(current)
		if err != nil { return DispatchCapacityScope{}, err }
		err = tx.QueryRow(ctx, `
			UPDATE dispatch_capacity_scopes
			SET status=$2,effective_until=$3,reason=$4,version=version+1,
				updated_by_identity_id=$5,updated_at=now()
			WHERE id=$1
			RETURNING id,tenant_id,market_code,category_id,region_code,city_code,area_code,status,
				effective_from,effective_until,reason,version,created_at,updated_at
		`,current.ID,status,input.EffectiveUntil,input.Reason,actor.SubjectID).Scan(
			&scope.ID,&scope.TenantID,&scope.MarketCode,&scope.CategoryID,&scope.RegionCode,&scope.CityCode,&scope.AreaCode,
			&scope.Status,&scope.EffectiveFrom,&scope.EffectiveUntil,&scope.Reason,&scope.Version,&scope.CreatedAt,&scope.UpdatedAt)
	} else {
		id, idErr := newID()
		if idErr != nil { return DispatchCapacityScope{}, idErr }
		err = tx.QueryRow(ctx, `
			INSERT INTO dispatch_capacity_scopes
				(id,tenant_id,market_code,category_id,region_code,city_code,area_code,status,
				 effective_from,effective_until,reason,created_by_identity_id,updated_by_identity_id)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12)
			RETURNING id,tenant_id,market_code,category_id,region_code,city_code,area_code,status,
				effective_from,effective_until,reason,version,created_at,updated_at
		`,id,actor.TenantID,input.MarketCode,input.CategoryID,input.RegionCode,input.CityCode,input.AreaCode,
			status,input.EffectiveFrom,input.EffectiveUntil,input.Reason,actor.SubjectID).Scan(
			&scope.ID,&scope.TenantID,&scope.MarketCode,&scope.CategoryID,&scope.RegionCode,&scope.CityCode,&scope.AreaCode,
			&scope.Status,&scope.EffectiveFrom,&scope.EffectiveUntil,&scope.Reason,&scope.Version,&scope.CreatedAt,&scope.UpdatedAt)
	}
	if err != nil { return DispatchCapacityScope{}, err }
	snapshot, err := json.Marshal(scope)
	if err != nil { return DispatchCapacityScope{}, err }
	auditID, err := newID()
	if err != nil { return DispatchCapacityScope{}, err }
	if _, err = tx.Exec(ctx, `
		INSERT INTO dispatch_capacity_scope_audit
			(id,scope_id,tenant_id,actor_identity_id,action,previous_version,new_version,
			 previous_snapshot,new_snapshot,reason)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`,auditID,scope.ID,actor.TenantID,actor.SubjectID,action,
		func() any { if exists { return current.Version }; return nil }(),scope.Version,previous,snapshot,input.Reason); err != nil {
		return DispatchCapacityScope{}, err
	}
	if err = tx.Commit(ctx); err != nil { return DispatchCapacityScope{}, err }
	return scope, nil
}

// dispatchCapacityAllowsTx treats any overlapping closed scope as a hard gate.
// No matching policy means no capacity override; a matching closed policy fails closed.
func dispatchCapacityAllowsTx(ctx context.Context, tx pgx.Tx, tenantID, marketCode, categoryID, region, city, area string, startAt, endAt time.Time) (bool, error) {
	if tenantID == "" || marketCode == "" || categoryID == "" || region == "" || city == "" || area == "" ||
		!endAt.After(startAt) {
		return false, ErrDispatchCapacityInput
	}
	var schemaAvailable bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('dispatch_capacity_scopes') IS NOT NULL`).Scan(&schemaAvailable); err != nil {
		return false, err
	}
	if !schemaAvailable {
		// Before migration 080 is installed, no capacity policy can exist.
		// Preserve the pre-feature dispatch behavior; operator APIs remain unavailable.
		return true, nil
	}
	lockKey := strings.Join([]string{tenantID, strings.ToUpper(strings.TrimSpace(marketCode)), strings.TrimSpace(categoryID),
		strings.TrimSpace(region), strings.TrimSpace(city), strings.TrimSpace(area)}, ":")
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended($1,0))`, "dispatch-capacity:"+lockKey); err != nil {
		return false, err
	}
	var allowed bool
	err := tx.QueryRow(ctx, `
		SELECT NOT EXISTS (
			SELECT 1 FROM dispatch_capacity_scopes
			WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3
				AND region_code=$4 AND city_code=$5 AND area_code=$6
				AND status='closed'
				AND tstzrange(effective_from,effective_until,'[)') && tstzrange($7,$8,'[)')
		)
	`,tenantID,strings.ToUpper(strings.TrimSpace(marketCode)),strings.TrimSpace(categoryID),
		strings.TrimSpace(region),strings.TrimSpace(city),strings.TrimSpace(area),startAt.UTC(),endAt.UTC()).Scan(&allowed)
	return allowed, err
}

 
// ListDispatchCapacityScopes returns only the authenticated operator's tenant
// and requires the same dedicated grant used for mutations.
func (s *Store) ListDispatchCapacityScopes(ctx context.Context, actor Actor, marketCode string) ([]DispatchCapacityScope, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return nil, ErrForbidden
	}
	marketCode = strings.ToUpper(strings.TrimSpace(marketCode))
	if marketCode != "" && !marketCodePattern.MatchString(marketCode) {
		return nil, ErrDispatchCapacityInput
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return nil, err }
	defer tx.Rollback(ctx)
	var schemaAvailable bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('dispatch_capacity_scopes') IS NOT NULL`).Scan(&schemaAvailable); err != nil {
		return nil, err
	}
	if !schemaAvailable {
		return nil, ErrDispatchCapacityUnavailable
	}
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionDispatchCapacityManage); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT id,tenant_id,market_code,category_id,region_code,city_code,area_code,status,
			effective_from,effective_until,reason,version,created_at,updated_at
		FROM dispatch_capacity_scopes
		WHERE tenant_id=$1 AND ($2='' OR market_code=$2)
		ORDER BY effective_from DESC,id DESC
		LIMIT 100
	`, actor.TenantID, marketCode)
	if err != nil { return nil, err }
	defer rows.Close()
	scopes := make([]DispatchCapacityScope, 0)
	for rows.Next() {
		var scope DispatchCapacityScope
		if err = rows.Scan(&scope.ID,&scope.TenantID,&scope.MarketCode,&scope.CategoryID,&scope.RegionCode,&scope.CityCode,
			&scope.AreaCode,&scope.Status,&scope.EffectiveFrom,&scope.EffectiveUntil,&scope.Reason,&scope.Version,&scope.CreatedAt,&scope.UpdatedAt); err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	if err = rows.Err(); err != nil { return nil, err }
	if err = tx.Commit(ctx); err != nil { return nil, err }
	return scopes, nil
}
