package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type DispatchStrategyType string

const (
	DispatchStrategyBroadcast DispatchStrategyType = "broadcast"
	DispatchStrategySequential DispatchStrategyType = "sequential"
	DispatchStrategyCustomerChoice DispatchStrategyType = "customer_choice"
)

var (
	ErrDispatchStrategyConfig = errors.New("invalid dispatch strategy configuration")
	ErrDispatchStrategyConfigNotFound = errors.New("active dispatch strategy configuration not found")
)

type DispatchStrategyConfig struct {
	ID string `json:"id"`
	TenantID string `json:"tenant_id"`
	MarketCode string `json:"market_code"`
	CategoryID string `json:"category_id"`
	StrategyType DispatchStrategyType `json:"strategy_type"`
	Version int `json:"version"`
	FanoutLimit int `json:"fanout_limit"`
	OfferTTLSeconds int `json:"offer_ttl_seconds"`
	CustomerChoiceTTLSeconds int `json:"customer_choice_ttl_seconds"`
	Status string `json:"status"`
	CreatedByIdentityID string `json:"created_by_identity_id"`
	CreatedAt time.Time `json:"created_at"`
}

type DispatchStrategyConfigInput struct {
	MarketCode string
	CategoryID string
	StrategyType DispatchStrategyType
	FanoutLimit int
	OfferTTLSeconds int
	CustomerChoiceTTLSeconds int
}

func validateDispatchStrategyConfig(in DispatchStrategyConfigInput) error {
	in.MarketCode = strings.ToUpper(strings.TrimSpace(in.MarketCode))
	in.CategoryID = strings.TrimSpace(in.CategoryID)
	switch in.StrategyType {
	case DispatchStrategyBroadcast, DispatchStrategySequential, DispatchStrategyCustomerChoice:
	default:
		return ErrDispatchStrategyConfig
	}
	if len(in.MarketCode) < 2 || len(in.MarketCode) > 8 || in.CategoryID == "" ||
		in.FanoutLimit < 1 || in.FanoutLimit > 10 ||
		in.OfferTTLSeconds < 60 || in.OfferTTLSeconds > 1800 ||
		in.CustomerChoiceTTLSeconds < 60 || in.CustomerChoiceTTLSeconds > 1800 {
		return ErrDispatchStrategyConfig
	}
	return nil
}

// SetDispatchStrategyConfig replaces the active immutable strategy version for
// one tenant/market/category scope. Existing rounds retain their pinned version.
func (s *Store) SetDispatchStrategyConfig(ctx context.Context, actor Actor, in DispatchStrategyConfigInput) (DispatchStrategyConfig, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return DispatchStrategyConfig{}, ErrForbidden
	}
	in.MarketCode = strings.ToUpper(strings.TrimSpace(in.MarketCode))
	in.CategoryID = strings.TrimSpace(in.CategoryID)
	if err := validateDispatchStrategyConfig(in); err != nil {
		return DispatchStrategyConfig{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return DispatchStrategyConfig{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOrderAssign); err != nil {
		return DispatchStrategyConfig{}, err
	}
	var enabled bool
	if err = tx.QueryRow(ctx, `
		SELECT m.enabled AND c.enabled
		FROM markets m CROSS JOIN service_categories c
		WHERE m.code=$1 AND c.id=$2
	`, in.MarketCode, in.CategoryID).Scan(&enabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DispatchStrategyConfig{}, ErrDispatchStrategyConfig
		}
		return DispatchStrategyConfig{}, err
	}
	if !enabled {
		return DispatchStrategyConfig{}, ErrDispatchStrategyConfig
	}

	var current DispatchStrategyConfig
	err = tx.QueryRow(ctx, `
		SELECT id,tenant_id,market_code,category_id,strategy_type,version,fanout_limit,
			offer_ttl_seconds,customer_choice_ttl_seconds,status,created_by_identity_id,created_at
		FROM dispatch_strategy_configs
		WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3 AND status='active'
		FOR UPDATE
	`, actor.TenantID, in.MarketCode, in.CategoryID).Scan(
		&current.ID,&current.TenantID,&current.MarketCode,&current.CategoryID,&current.StrategyType,
		&current.Version,&current.FanoutLimit,&current.OfferTTLSeconds,&current.CustomerChoiceTTLSeconds,
		&current.Status,&current.CreatedByIdentityID,&current.CreatedAt,
	)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return DispatchStrategyConfig{}, err
	}
	if err == nil {
		auditID, idErr := newID()
		if idErr != nil { return DispatchStrategyConfig{}, idErr }
		snapshot, marshalErr := json.Marshal(current)
		if marshalErr != nil { return DispatchStrategyConfig{}, marshalErr }
		if _, err = tx.Exec(ctx, `
			INSERT INTO dispatch_strategy_config_audit
				(id,config_id,tenant_id,actor_identity_id,action,version,snapshot)
			VALUES($1,$2,$3,$4,'superseded',$5,$6::jsonb)
		`, auditID,current.ID,actor.TenantID,actor.SubjectID,current.Version,snapshot); err != nil {
			return DispatchStrategyConfig{}, err
		}
		if _, err = tx.Exec(ctx, `
			UPDATE dispatch_strategy_configs
			SET status='superseded',superseded_at=now(),superseded_by_identity_id=$2
			WHERE id=$1 AND status='active'
		`, current.ID,actor.SubjectID); err != nil {
			return DispatchStrategyConfig{}, err
		}
	}

	var version int
	if err = tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version),0)+1 FROM dispatch_strategy_configs
		WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3
	`, actor.TenantID,in.MarketCode,in.CategoryID).Scan(&version); err != nil {
		return DispatchStrategyConfig{}, err
	}
	id, err := newID()
	if err != nil { return DispatchStrategyConfig{}, err }
	var result DispatchStrategyConfig
	err = tx.QueryRow(ctx, `
		INSERT INTO dispatch_strategy_configs
			(id,tenant_id,market_code,category_id,strategy_type,version,fanout_limit,
			 offer_ttl_seconds,customer_choice_ttl_seconds,created_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id,tenant_id,market_code,category_id,strategy_type,version,fanout_limit,
			offer_ttl_seconds,customer_choice_ttl_seconds,status,created_by_identity_id,created_at
	`, id,actor.TenantID,in.MarketCode,in.CategoryID,string(in.StrategyType),version,
		in.FanoutLimit,in.OfferTTLSeconds,in.CustomerChoiceTTLSeconds,actor.SubjectID).Scan(
		&result.ID,&result.TenantID,&result.MarketCode,&result.CategoryID,&result.StrategyType,
		&result.Version,&result.FanoutLimit,&result.OfferTTLSeconds,&result.CustomerChoiceTTLSeconds,
		&result.Status,&result.CreatedByIdentityID,&result.CreatedAt,
	)
	if err != nil { return DispatchStrategyConfig{}, err }
	auditID, err := newID()
	if err != nil { return DispatchStrategyConfig{}, err }
	snapshot, err := json.Marshal(result)
	if err != nil { return DispatchStrategyConfig{}, err }
	if _, err = tx.Exec(ctx, `
		INSERT INTO dispatch_strategy_config_audit
			(id,config_id,tenant_id,actor_identity_id,action,version,snapshot)
		VALUES($1,$2,$3,$4,'created',$5,$6::jsonb)
	`, auditID,result.ID,actor.TenantID,actor.SubjectID,result.Version,snapshot); err != nil {
		return DispatchStrategyConfig{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return DispatchStrategyConfig{}, err
	}
	return result,nil
}

func getActiveDispatchStrategyConfigTx(ctx context.Context, tx pgx.Tx, tenantID, marketCode, categoryID string) (DispatchStrategyConfig, error) {
	var result DispatchStrategyConfig
	err := tx.QueryRow(ctx, `
		SELECT id,tenant_id,market_code,category_id,strategy_type,version,fanout_limit,
			offer_ttl_seconds,customer_choice_ttl_seconds,status,created_by_identity_id,created_at
		FROM dispatch_strategy_configs
		WHERE tenant_id=$1 AND market_code=$2 AND category_id=$3 AND status='active'
	`, tenantID,strings.ToUpper(strings.TrimSpace(marketCode)),strings.TrimSpace(categoryID)).Scan(
		&result.ID,&result.TenantID,&result.MarketCode,&result.CategoryID,&result.StrategyType,
		&result.Version,&result.FanoutLimit,&result.OfferTTLSeconds,&result.CustomerChoiceTTLSeconds,
		&result.Status,&result.CreatedByIdentityID,&result.CreatedAt,
	)
	return result,err
}

func (s *Store) GetActiveDispatchStrategyConfig(ctx context.Context, actor Actor, marketCode, categoryID string) (DispatchStrategyConfig, error) {
	if actor.SubjectID == "" || actor.TenantID == "" || (actor.Role != RoleOperator && actor.Role != RoleCustomer) {
		return DispatchStrategyConfig{}, ErrForbidden
	}
	tx,err := s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err != nil { return DispatchStrategyConfig{},err }
	defer tx.Rollback(ctx)
	if actor.Role == RoleOperator {
		if err = authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionOrderAssign); err != nil {
			return DispatchStrategyConfig{},err
		}
	} else if err = authorizeMembershipTx(ctx,tx,actor,RoleCustomer); err != nil {
		return DispatchStrategyConfig{},ErrForbidden
	}
	result,err := getActiveDispatchStrategyConfigTx(ctx,tx,actor.TenantID,marketCode,categoryID)
	if errors.Is(err, pgx.ErrNoRows) { return DispatchStrategyConfig{}, ErrDispatchStrategyConfigNotFound }
	if err != nil { return DispatchStrategyConfig{},err }
	if err = tx.Commit(ctx); err != nil { return DispatchStrategyConfig{},err }
	return result,nil
}

func (s *Store) GetActiveDispatchStrategyConfigForOrder(ctx context.Context, actor Actor, orderID string) (DispatchStrategyConfig, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" || strings.TrimSpace(orderID) == "" {
		return DispatchStrategyConfig{}, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return DispatchStrategyConfig{}, err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOrderAssign); err != nil {
		return DispatchStrategyConfig{}, err
	}
	var marketCode, categoryID string
	err = tx.QueryRow(ctx, `
		SELECT o.country_code,m.category_id
		FROM orders o
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN service_price_menus m ON m.id=v.menu_id
		WHERE o.id=$1 AND o.tenant_id=$2
	`, orderID, actor.TenantID).Scan(&marketCode, &categoryID)
	if errors.Is(err, pgx.ErrNoRows) { return DispatchStrategyConfig{}, ErrOrderNotFound }
	if err != nil { return DispatchStrategyConfig{}, err }
	result, err := getActiveDispatchStrategyConfigTx(ctx, tx, actor.TenantID, marketCode, categoryID)
	if errors.Is(err, pgx.ErrNoRows) { return DispatchStrategyConfig{}, ErrDispatchStrategyConfigNotFound }
	if err != nil { return DispatchStrategyConfig{}, err }
	if err = tx.Commit(ctx); err != nil { return DispatchStrategyConfig{}, err }
	return result, nil
}
