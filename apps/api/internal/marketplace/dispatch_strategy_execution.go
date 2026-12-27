package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

// advanceSequentialDispatchRoundTx activates exactly one next candidate while
// holding the round lock. Eligibility and trust are rechecked at activation time.
func (s *Store) advanceSequentialDispatchRoundTx(ctx context.Context, tx pgx.Tx, roundID string) error {
	var strategyType,tenantID,orderID,orderStatus,country,region,city,area string
	var strategyConfigID *string
	var assignedProviderID *string
	var roundExpiresAt time.Time
	var priceVersionID *string
	var lockedOrderID string
	err:=tx.QueryRow(ctx,`
		SELECT o.id FROM orders o JOIN dispatch_rounds r ON r.order_id=o.id
		WHERE r.id=$1 FOR UPDATE OF o
	`,roundID).Scan(&lockedOrderID)
	if errors.Is(err,pgx.ErrNoRows) { return ErrDispatchRoundNotFound }
	if err!=nil { return err }
	err=tx.QueryRow(ctx,`
		SELECT r.strategy_type,r.strategy_config_id,r.expires_at,o.tenant_id,r.order_id,o.status,o.assigned_provider_id,o.country_code,
			o.region_code,o.city_code,o.area_code,o.price_version_id
		FROM dispatch_rounds r JOIN orders o ON o.id=r.order_id
		WHERE r.id=$1 FOR UPDATE OF r
	`,roundID).Scan(&strategyType,&strategyConfigID,&roundExpiresAt,&tenantID,&orderID,&orderStatus,&assignedProviderID,&country,&region,&city,&area,&priceVersionID)
	if errors.Is(err,pgx.ErrNoRows) { return ErrDispatchRoundNotFound }
	if err!=nil { return err }
	if strategyType!=string(DispatchStrategySequential) { return nil }
	if assignedProviderID!=nil { return nil }
	if orderStatus!="requested" && orderStatus!="accepted" { return nil }
	if orderStatus=="accepted" {
		var released bool
		if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignment_releases WHERE order_id=$1 AND tenant_id=$2)`,orderID,tenantID).Scan(&released);err!=nil { return err }
		if !released { return nil }
	}
	now:=time.Now().UTC()
	if !now.Before(roundExpiresAt) { return nil }
	if priceVersionID==nil { return ErrProviderUnavailable }
	var offerTTLSeconds int
	if strategyConfigID==nil {
		offerTTLSeconds=600
	} else if err=tx.QueryRow(ctx,`SELECT offer_ttl_seconds FROM dispatch_strategy_configs WHERE id=$1 AND tenant_id=$2`,*strategyConfigID,tenantID).Scan(&offerTTLSeconds);err!=nil {
		return err
	}
	var categoryID string
	if err=tx.QueryRow(ctx,`SELECT category_id FROM service_price_menus m JOIN service_price_versions v ON v.menu_id=m.id WHERE v.id=$1`,*priceVersionID).Scan(&categoryID);err!=nil {
		return err
	}
	locale,hasLocale,err:=defaultNotificationLocaleTx(ctx,tx,country)
	if err!=nil { return err }
	for {
		var offerID,providerID,timezone string
		var startAt,endAt time.Time
		err=tx.QueryRow(ctx,`
			SELECT id,provider_id,start_at,end_at,timezone
			FROM dispatch_offers
			WHERE round_id=$1 AND status='pending' AND expires_at>now()
			ORDER BY strategy_position,id
			LIMIT 1 FOR UPDATE
		`,roundID).Scan(&offerID,&providerID,&startAt,&endAt,&timezone)
		if errors.Is(err,pgx.ErrNoRows) {
			var alreadyExhausted bool
			if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM outbox_events WHERE event_type='dispatch.round_exhausted' AND aggregate_id=$1)`,roundID).Scan(&alreadyExhausted);err!=nil { return err }
			if !alreadyExhausted {
				payload,_:=json.Marshal(map[string]any{"round_id":roundID,"reason":"no_remaining_eligible_candidates"})
				eventID,idErr:=newID()
				if idErr!=nil { return idErr }
				if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
					ID:eventID,Type:"dispatch.round_exhausted",Version:1,OccurredAt:now,TenantID:tenantID,
					Aggregate:outbox.EventAggregate{Type:"dispatch_round",ID:roundID},Data:payload,
				});err!=nil { return err }
			}
			return nil
		}
		if err!=nil { return err }
		eligible,checkErr:=dispatchProviderEligibleTx(ctx,tx,tenantID,providerID,categoryID,country,region,city,area,startAt,endAt)
		if checkErr!=nil { return checkErr }
		var providerIdentity string
		if eligible {
			checkErr=tx.QueryRow(ctx,`
				SELECT p.identity_id FROM provider_profiles p
				JOIN identity_memberships im ON im.identity_id=p.identity_id AND im.tenant_id=p.tenant_id
				WHERE p.id=$1 AND p.tenant_id=$2 AND im.role='professional' AND im.status='active'
				FOR SHARE OF im
			`,providerID,tenantID).Scan(&providerIdentity)
			if errors.Is(checkErr,pgx.ErrNoRows) { eligible=false } else if checkErr!=nil { return checkErr }
		}
		if eligible {
			trustEligible,trustErr:=s.trustDispatchEligibleTx(ctx,tx,tenantID,providerID,providerIdentity,country,locale,categoryID,now)
			if trustErr!=nil { return trustErr }
			eligible=trustEligible
		}
		if !eligible {
			if _,err=tx.Exec(ctx,`UPDATE dispatch_offers SET status='superseded',decided_at=now() WHERE id=$1 AND status='pending'`,offerID);err!=nil { return err }
			continue
		}
		offerExpiresAt:=now.Add(time.Duration(offerTTLSeconds)*time.Second)
		if roundExpiresAt.Before(offerExpiresAt) { offerExpiresAt=roundExpiresAt }
		tag,updateErr:=tx.Exec(ctx,`
			UPDATE dispatch_offers SET status='offered',expires_at=$2,offered_at=now()
			WHERE id=$1 AND status='pending'
		`,offerID,offerExpiresAt)
		if updateErr!=nil { return updateErr }
		if tag.RowsAffected()!=1 { return ErrDispatchOfferUnavailable }
		payload,marshalErr:=json.Marshal(map[string]any{"offer_id":offerID,"order_id":orderID,"provider_id":providerID,"expires_at":offerExpiresAt})
		if marshalErr!=nil { return marshalErr }
		eventID,idErr:=newID()
		if idErr!=nil { return idErr }
		if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
			ID:eventID,Type:"dispatch.offer_created",Version:1,OccurredAt:now,TenantID:tenantID,
			Aggregate:outbox.EventAggregate{Type:"dispatch_offer",ID:offerID},Data:payload,
		});err!=nil { return err }
		if hasLocale {
			notificationPayload,notificationErr:=json.Marshal(map[string]any{"offer_id":offerID,"order_id":roundID,"expires_at":offerExpiresAt})
			if notificationErr!=nil { return notificationErr }
			if err=appendTransactionalNotification(ctx,tx,tenantID,providerIdentity,country,locale,"dispatch.offer_created",notificationPayload);err!=nil {
				return err
			}
		}
		return nil
	}
}
