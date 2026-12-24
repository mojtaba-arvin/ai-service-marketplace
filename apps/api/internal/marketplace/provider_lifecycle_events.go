package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

const (
	TrafficClassProduction = "production"
	TrafficClassDemo       = "demo"
	TrafficClassTest       = "test"
)

var (
	ErrInvalidTrafficClass = errors.New("invalid market traffic class")
	ErrTrafficClassImmutable = errors.New("market traffic class is immutable once configured")
)

func validTrafficClass(value string) bool {
	switch strings.TrimSpace(value) {
	case TrafficClassProduction, TrafficClassDemo, TrafficClassTest:
		return true
	default:
		return false
	}
}

// SetMarketTrafficClass is restricted to the platform market-configuration
// operator. A missing class is never interpreted as production.
func (s *Store) SetMarketTrafficClass(ctx context.Context, actor Actor, rawMarketCode, trafficClass string) error {
	marketCode, err := normalizeProviderMarketCode(rawMarketCode)
	if err != nil {
		return err
	}
	trafficClass = strings.TrimSpace(trafficClass)
	if !validTrafficClass(trafficClass) {
		return ErrInvalidTrafficClass
	}
	if actor.Role != RoleOperator || actor.TenantID != platformTenantID || strings.TrimSpace(actor.SubjectID) == "" {
		return ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionMarketConfigure); err != nil {
		return err
	}
	var previous string
	if err = tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1 FOR UPDATE`, marketCode).Scan(&previous); errors.Is(err, pgx.ErrNoRows) {
		return ErrMarketUnavailable
	} else if err != nil {
		return err
	}
	if previous == trafficClass {
		return tx.Commit(ctx)
	}
	if previous != "" {
		return fmt.Errorf("%w: existing=%q requested=%q", ErrTrafficClassImmutable, previous, trafficClass)
	}
	if _, err = tx.Exec(ctx, `UPDATE markets SET traffic_class=$2,version=version+1,updated_at=now() WHERE code=$1`, marketCode, trafficClass); err != nil {
		return err
	}
	auditID, err := newID()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO market_traffic_class_audit(id,market_code,actor_identity_id,previous_traffic_class,new_traffic_class)
		VALUES($1,$2,$3,NULLIF($4,''),$5)
	`, auditID, marketCode, actor.SubjectID, previous, trafficClass); err != nil {
		return err
	}
	if err = appendProviderCurrentLifecycleForMarket(ctx, tx, marketCode, trafficClass); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GetMarketTrafficClass reads the platform-owned classification, including NULL for legacy markets.
// Only a platform operator with market:configure authority may inspect this global configuration.
func (s *Store) GetMarketTrafficClass(ctx context.Context, actor Actor, rawMarketCode string) (*string, error) {
	marketCode, err := normalizeProviderMarketCode(rawMarketCode)
	if err != nil { return nil, err }
	if actor.Role != RoleOperator || actor.TenantID != platformTenantID || strings.TrimSpace(actor.SubjectID) == "" { return nil, ErrForbidden }
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return nil, err }
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionMarketConfigure); err != nil { return nil, err }
	var value string
	var configured bool
	err = tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,''),traffic_class IS NOT NULL FROM markets WHERE code=$1`, marketCode).Scan(&value, &configured)
	if errors.Is(err, pgx.ErrNoRows) { return nil, ErrMarketUnavailable }
	if err != nil { return nil, err }
	if err = tx.Commit(ctx); err != nil { return nil, err }
	if !configured { return nil, nil }
	return &value, nil
}

func appendProviderLifecycleEvent(ctx context.Context, tx pgx.Tx, providerID, tenantID, marketCode, trafficClass, eventType string) error {
	if trafficClass == "" || len(marketCode) != 2 {
		return nil
	}
	if !validTrafficClass(trafficClass) {
		return ErrInvalidTrafficClass
	}
	id, err := newID()
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]string{"provider_id": providerID})
	if err != nil {
		return err
	}
	var occurredAt time.Time
	if err = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&occurredAt); err != nil {
		return err
	}
	_, err = outbox.AppendDomainEvent(ctx, tx, outbox.DomainEvent{
		ID: id, Type: eventType, Version: 1, OccurredAt: occurredAt.UTC(),
		TenantID: tenantID, Aggregate: outbox.EventAggregate{Type: "provider", ID: providerID},
		Data: data, Metadata: map[string]string{"market_code": marketCode, "traffic_class": trafficClass},
	})
	return err
}

func appendProviderLifecycleEventsForProfile(ctx context.Context, tx pgx.Tx, providerID, eventType string) error {
	var tenantID string
	var verified, active bool
	if err := tx.QueryRow(ctx, `
		SELECT tenant_id,verified_at IS NOT NULL,active FROM provider_profiles WHERE id=$1 FOR SHARE
	`, providerID).Scan(&tenantID, &verified, &active); err != nil {
		return err
	}
	if eventType == "provider.verified" && !verified {
		return nil
	}
	if eventType == "provider.activated" && (!verified || !active) {
		return nil
	}
	if eventType == "provider.deactivated" && !verified {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT pm.market_code,COALESCE(m.traffic_class,'')
		FROM provider_market_memberships pm
		JOIN markets m ON m.code=pm.market_code
		WHERE pm.provider_id=$1 AND pm.tenant_id=$2 AND pm.active=true
		ORDER BY pm.market_code
	`, providerID, tenantID)
	if err != nil {
		return err
	}
	type target struct{ market, class string }
	var targets []target
	for rows.Next() {
		var item target
		if err = rows.Scan(&item.market, &item.class); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range targets {
		if err = appendProviderLifecycleEvent(ctx, tx, providerID, tenantID, item.market, item.class, eventType); err != nil {
			return err
		}
		if eventType == "provider.verified" && active {
			if err = appendProviderLifecycleEvent(ctx, tx, providerID, tenantID, item.market, item.class, "provider.activated"); err != nil {
				return err
			}
		}
	}
	return nil
}

func appendProviderCurrentLifecycleForMembership(ctx context.Context, tx pgx.Tx, providerID, tenantID, marketCode string) error {
	var verified, active bool
	if err := tx.QueryRow(ctx, `SELECT verified_at IS NOT NULL,active FROM provider_profiles WHERE id=$1 AND tenant_id=$2 FOR SHARE`, providerID, tenantID).Scan(&verified, &active); err != nil {
		return err
	}
	var trafficClass string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1 FOR SHARE`, marketCode).Scan(&trafficClass); err != nil {
		return err
	}
	if !verified {
		return nil
	}
	if err := appendProviderLifecycleEvent(ctx, tx, providerID, tenantID, marketCode, trafficClass, "provider.verified"); err != nil {
		return err
	}
	if active {
		return appendProviderLifecycleEvent(ctx, tx, providerID, tenantID, marketCode, trafficClass, "provider.activated")
	}
	return nil
}

func appendProviderDeactivationForMembership(ctx context.Context, tx pgx.Tx, providerID, tenantID, marketCode string) error {
	var verified bool
	if err := tx.QueryRow(ctx, `SELECT verified_at IS NOT NULL FROM provider_profiles WHERE id=$1 AND tenant_id=$2 FOR SHARE`, providerID, tenantID).Scan(&verified); err != nil {
		return err
	}
	if !verified {
		return nil
	}
	var trafficClass string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1 FOR SHARE`, marketCode).Scan(&trafficClass); err != nil {
		return err
	}
	return appendProviderLifecycleEvent(ctx, tx, providerID, tenantID, marketCode, trafficClass, "provider.deactivated")
}

func appendProviderCurrentLifecycleForMarket(ctx context.Context, tx pgx.Tx, marketCode, trafficClass string) error {
	rows, err := tx.Query(ctx, `
		SELECT p.id,p.tenant_id,p.active
		FROM provider_market_memberships pm
		JOIN provider_profiles p ON p.id=pm.provider_id AND p.tenant_id=pm.tenant_id
		WHERE pm.market_code=$1 AND pm.active=true AND p.verified_at IS NOT NULL
		ORDER BY p.tenant_id,p.id
	`, marketCode)
	if err != nil {
		return err
	}
	type current struct { provider, tenant string; active bool }
	var providers []current
	for rows.Next() {
		var item current
		if err = rows.Scan(&item.provider,&item.tenant,&item.active); err != nil {
			rows.Close()
			return err
		}
		providers = append(providers,item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range providers {
		if err = appendProviderLifecycleEvent(ctx,tx,item.provider,item.tenant,marketCode,trafficClass,"provider.verified"); err != nil {
			return err
		}
		if item.active {
			if err = appendProviderLifecycleEvent(ctx,tx,item.provider,item.tenant,marketCode,trafficClass,"provider.activated"); err != nil {
				return err
			}
		}
	}
	return nil
}

func appendProviderActivationForMembership(ctx context.Context, tx pgx.Tx, providerID, tenantID, marketCode string) error {
	var verified, active bool
	if err := tx.QueryRow(ctx, `SELECT verified_at IS NOT NULL,active FROM provider_profiles WHERE id=$1 AND tenant_id=$2 FOR SHARE`, providerID, tenantID).Scan(&verified, &active); err != nil {
		return err
	}
	if !verified || !active {
		return nil
	}
	var trafficClass string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1 FOR SHARE`, marketCode).Scan(&trafficClass); err != nil {
		return err
	}
	return appendProviderLifecycleEvent(ctx, tx, providerID, tenantID, marketCode, trafficClass, "provider.activated")
}
