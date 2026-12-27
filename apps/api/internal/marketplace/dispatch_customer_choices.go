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

var (
	ErrDispatchChoiceUnavailable = errors.New("customer dispatch choices are unavailable")
	ErrDispatchChoiceAlreadySelected = errors.New("customer dispatch choice has already been selected")
)

type DispatchChoice struct {
	OfferID string `json:"offer_id"`
	ProviderID string `json:"provider_id"`
	DisplayName string `json:"display_name"`
	Position int `json:"position"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Store) ListCustomerDispatchChoices(ctx context.Context, actor Actor, orderID string) ([]DispatchChoice,error) {
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" || strings.TrimSpace(orderID)=="" {
		return nil,ErrForbidden
	}
	orderID=strings.TrimSpace(orderID)
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return nil,err }
	defer tx.Rollback(ctx)
	if err=authorizeMembershipTx(ctx,tx,actor,RoleCustomer);err!=nil { return nil,ErrForbidden }
	if err=Authorize(actor,Resource{TenantID:actor.TenantID,OwnerID:actor.SubjectID},ActionOrderRead);err!=nil { return nil,err }
	var tenantID,status string
	var assignedProviderID *string
	err=tx.QueryRow(ctx,`
		SELECT tenant_id,status,assigned_provider_id
		FROM orders WHERE id=$1 AND customer_id=$2 FOR SHARE
	`,orderID,actor.SubjectID).Scan(&tenantID,&status,&assignedProviderID)
	if errors.Is(err,pgx.ErrNoRows) { return nil,ErrOrderNotFound }
	if err!=nil { return nil,err }
	if tenantID!=actor.TenantID { return nil,ErrForbidden }
	if assignedProviderID!=nil { return nil,ErrDispatchChoiceUnavailable }
	releasedForReassignment:=false
	if status=="accepted" {
		if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignment_releases WHERE order_id=$1 AND tenant_id=$2)`,orderID,tenantID).Scan(&releasedForReassignment);err!=nil { return nil,err }
	}
	if status!="requested" && !releasedForReassignment { return nil,ErrDispatchChoiceUnavailable }
	var roundID string
	err=tx.QueryRow(ctx,`
		SELECT id FROM dispatch_rounds
		WHERE order_id=$1 AND strategy_type='customer_choice' AND expires_at>now()
		ORDER BY round_no DESC LIMIT 1
	`,orderID).Scan(&roundID)
	if errors.Is(err,pgx.ErrNoRows) { return nil,ErrDispatchChoiceUnavailable }
	if err!=nil { return nil,err }
	var selected bool
	if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_round_customer_selections WHERE round_id=$1)`,roundID).Scan(&selected);err!=nil { return nil,err }
	if selected { return nil,ErrDispatchChoiceAlreadySelected }
	rows,err:=tx.Query(ctx,`
		SELECT off.id,off.provider_id,p.display_name,off.strategy_position,off.expires_at
		FROM dispatch_offers off JOIN provider_profiles p ON p.id=off.provider_id
		WHERE off.round_id=$1 AND off.status='pending' AND off.expires_at>now()
		ORDER BY off.strategy_position
	`,roundID)
	if err!=nil { return nil,err }
	choices:=make([]DispatchChoice,0)
	for rows.Next() {
		var choice DispatchChoice
		if err=rows.Scan(&choice.OfferID,&choice.ProviderID,&choice.DisplayName,&choice.Position,&choice.ExpiresAt);err!=nil {
			rows.Close()
			return nil,err
		}
		choices=append(choices,choice)
	}
	if err=rows.Err();err!=nil { rows.Close(); return nil,err }
	rows.Close()
	if len(choices)==0 { return nil,ErrDispatchChoiceUnavailable }
	if err=tx.Commit(ctx);err!=nil { return nil,err }
	return choices,nil
}

func (s *Store) SelectCustomerDispatchChoice(ctx context.Context, actor Actor, orderID, providerID string) (DispatchOffer,error) {
	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" ||
		strings.TrimSpace(orderID)=="" || strings.TrimSpace(providerID)=="" {
		return DispatchOffer{},ErrForbidden
	}
	orderID=strings.TrimSpace(orderID)
	providerID=strings.TrimSpace(providerID)
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return DispatchOffer{},err }
	defer tx.Rollback(ctx)
	if err=authorizeMembershipTx(ctx,tx,actor,RoleCustomer);err!=nil { return DispatchOffer{},ErrForbidden }
	if err=Authorize(actor,Resource{TenantID:actor.TenantID,OwnerID:actor.SubjectID},ActionDispatchChoiceSelect);err!=nil {
		return DispatchOffer{},err
	}
	var tenantID,status,country,region,city,area string
	var assignedProviderID,priceVersionID *string
	err=tx.QueryRow(ctx,`
		SELECT tenant_id,status,assigned_provider_id,country_code,region_code,city_code,area_code,price_version_id
		FROM orders WHERE id=$1 AND customer_id=$2 FOR UPDATE
	`,orderID,actor.SubjectID).Scan(&tenantID,&status,&assignedProviderID,&country,&region,&city,&area,&priceVersionID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchOffer{},ErrOrderNotFound }
	if err!=nil { return DispatchOffer{},err }
	if tenantID!=actor.TenantID { return DispatchOffer{},ErrForbidden }
	if assignedProviderID!=nil { return DispatchOffer{},ErrDispatchChoiceUnavailable }
	releasedForReassignment:=false
	if status=="accepted" {
		if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignment_releases WHERE order_id=$1 AND tenant_id=$2)`,orderID,tenantID).Scan(&releasedForReassignment);err!=nil { return DispatchOffer{},err }
	}
	if (status!="requested" && !releasedForReassignment) || priceVersionID==nil { return DispatchOffer{},ErrDispatchChoiceUnavailable }
	var roundID string
	var roundExpiresAt time.Time
	var strategyConfigID *string
	err=tx.QueryRow(ctx,`
		SELECT id,expires_at,strategy_config_id FROM dispatch_rounds
		WHERE order_id=$1 AND strategy_type='customer_choice' AND expires_at>now()
		ORDER BY round_no DESC LIMIT 1 FOR UPDATE
	`,orderID).Scan(&roundID,&roundExpiresAt,&strategyConfigID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchOffer{},ErrDispatchChoiceUnavailable }
	if err!=nil { return DispatchOffer{},err }
	var selected bool
	if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_round_customer_selections WHERE round_id=$1)`,roundID).Scan(&selected);err!=nil { return DispatchOffer{},err }
	if selected { return DispatchOffer{},ErrDispatchChoiceAlreadySelected }
	var offer DispatchOffer
	err=tx.QueryRow(ctx,`
		SELECT id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,created_at
		FROM dispatch_offers
		WHERE round_id=$1 AND provider_id=$2 AND status='pending' AND expires_at>now()
		FOR UPDATE
	`,roundID,providerID).Scan(&offer.ID,&offer.RoundID,&offer.OrderID,&offer.ProviderID,&offer.StartAt,&offer.EndAt,
		&offer.Timezone,&offer.Status,&offer.ExpiresAt,&offer.CreatedAt)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchOffer{},ErrDispatchChoiceUnavailable }
	if err!=nil { return DispatchOffer{},err }
	var previouslyAssigned bool
	if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignments WHERE order_id=$1 AND provider_id=$2)`,orderID,providerID).Scan(&previouslyAssigned);err!=nil {
		return DispatchOffer{},err
	}
	if previouslyAssigned { return DispatchOffer{},ErrProviderUnavailable }
	var categoryID string
	err=tx.QueryRow(ctx,`SELECT category_id FROM service_price_menus m JOIN service_price_versions v ON v.menu_id=m.id WHERE v.id=$1`,*priceVersionID).Scan(&categoryID)
	if err!=nil { return DispatchOffer{},err }
	eligible,err:=dispatchProviderEligibleTx(ctx,tx,tenantID,providerID,categoryID,country,region,city,area,offer.StartAt,offer.EndAt)
	if err!=nil { return DispatchOffer{},err }
	if !eligible { return DispatchOffer{},ErrProviderUnavailable }
	var providerIdentity string
	err=tx.QueryRow(ctx,`
		SELECT p.identity_id FROM provider_profiles p
		JOIN identity_memberships im ON im.identity_id=p.identity_id AND im.tenant_id=p.tenant_id
		WHERE p.id=$1 AND p.tenant_id=$2 AND im.role='professional' AND im.status='active'
		FOR SHARE OF im
	`,providerID,tenantID).Scan(&providerIdentity)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchOffer{},ErrProviderUnavailable }
	if err!=nil { return DispatchOffer{},err }
	locale,hasLocale,err:=defaultNotificationLocaleTx(ctx,tx,country)
	if err!=nil { return DispatchOffer{},err }
	now:=time.Now().UTC()
	trustEligible,err:=s.trustDispatchEligibleTx(ctx,tx,tenantID,providerID,providerIdentity,country,locale,categoryID,now)
	if err!=nil { return DispatchOffer{},err }
	if !trustEligible { return DispatchOffer{},ErrProviderUnavailable }
	offerTTLSeconds:=600
	if strategyConfigID!=nil {
		if err=tx.QueryRow(ctx,`SELECT offer_ttl_seconds FROM dispatch_strategy_configs WHERE id=$1 AND tenant_id=$2`,*strategyConfigID,tenantID).Scan(&offerTTLSeconds);err!=nil {
			return DispatchOffer{},err
		}
	}
	offerExpiresAt:=now.Add(time.Duration(offerTTLSeconds)*time.Second)
	if roundExpiresAt.Before(offerExpiresAt) { offerExpiresAt=roundExpiresAt }
	selectionID,err:=newID()
	if err!=nil { return DispatchOffer{},err }
	if _,err=tx.Exec(ctx,`
		INSERT INTO dispatch_round_customer_selections(id,tenant_id,round_id,order_id,provider_id,selected_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6)
	`,selectionID,tenantID,roundID,orderID,providerID,actor.SubjectID);err!=nil { return DispatchOffer{},err }
	tag,err:=tx.Exec(ctx,`
		UPDATE dispatch_offers SET status='offered',expires_at=$2,offered_at=now()
		WHERE id=$1 AND status='pending'
	`,offer.ID,offerExpiresAt)
	if err!=nil { return DispatchOffer{},err }
	if tag.RowsAffected()!=1 { return DispatchOffer{},ErrDispatchChoiceUnavailable }
	if _,err=tx.Exec(ctx,`
		UPDATE dispatch_offers SET status='superseded',decided_at=now()
		WHERE round_id=$1 AND id<>$2 AND status='pending'
	`,roundID,offer.ID);err!=nil { return DispatchOffer{},err }
	offer.Status="offered"
	offer.ExpiresAt=offerExpiresAt
	selectionPayload,err:=json.Marshal(map[string]any{"selection_id":selectionID,"round_id":roundID,"order_id":orderID,"provider_id":providerID,"offer_id":offer.ID})
	if err!=nil { return DispatchOffer{},err }
	selectionEventID,err:=newID()
	if err!=nil { return DispatchOffer{},err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
		ID:selectionEventID,Type:"dispatch.customer_choice_selected",Version:1,OccurredAt:now,TenantID:tenantID,
		Aggregate:outbox.EventAggregate{Type:"dispatch_round",ID:roundID},Data:selectionPayload,
	});err!=nil { return DispatchOffer{},err }
	offerPayload,err:=json.Marshal(map[string]any{"offer_id":offer.ID,"order_id":orderID,"provider_id":providerID,"expires_at":offerExpiresAt})
	if err!=nil { return DispatchOffer{},err }
	offerEventID,err:=newID()
	if err!=nil { return DispatchOffer{},err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
		ID:offerEventID,Type:"dispatch.offer_created",Version:1,OccurredAt:now,TenantID:tenantID,
		Aggregate:outbox.EventAggregate{Type:"dispatch_offer",ID:offer.ID},Data:offerPayload,
	});err!=nil { return DispatchOffer{},err }
	if hasLocale {
		if err=appendTransactionalNotification(ctx,tx,tenantID,providerIdentity,country,locale,"dispatch.offer_created",offerPayload);err!=nil {
			return DispatchOffer{},err
		}
	}
	if err=tx.Commit(ctx);err!=nil { return DispatchOffer{},err }
	return offer,nil
}
