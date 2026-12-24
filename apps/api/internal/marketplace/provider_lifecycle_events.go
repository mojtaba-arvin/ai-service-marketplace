package marketplace

import (
	"context"
	"encoding/json"
	"errors"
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

var ErrInvalidTrafficClass = errors.New("invalid market traffic class")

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
	if err = tx.QueryRow(ctx, `SELECT COALESCE(traffic_class,'') FROM markets WHERE code=$1 FOR UPDATE`, marketCode).Scan(&previous); err != nil {
		return err
	}
	if previous == trafficClass {
		return tx.Commit(ctx)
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
	return tx.Commit(ctx)
}

func appendProviderLifecycleEvent(ctx context.Context, tx pgx.Tx, providerID, tenantID, marketCode, trafficClass, eventType string) error {
	if trafficClass == "" {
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
