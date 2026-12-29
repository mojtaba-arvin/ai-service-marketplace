package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

var (
	ErrInvalidDispatchFanout = errors.New("dispatch fanout must be between 1 and 10")
	ErrDispatchRoundActive = errors.New("order already has an active dispatch round")
	ErrDispatchOfferUnavailable = errors.New("dispatch offer is no longer available")
	ErrDispatchOfferExpired = errors.New("dispatch offer has expired")
	ErrOrderAlreadyAssigned = errors.New("another provider already accepted this order")
	ErrDispatchStrategyExecutionPending = errors.New("configured dispatch strategy execution is not available yet")
	ErrDispatchRoundNotFound = errors.New("dispatch round not found")
)

type DispatchOffer struct {
	ID string `json:"id"`
	RoundID string `json:"round_id"`
	OrderID string `json:"order_id"`
	ProviderID string `json:"provider_id"`
	StartAt time.Time `json:"start_at"`
	EndAt time.Time `json:"end_at"`
	Timezone string `json:"timezone"`
	Status string `json:"status"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

type DispatchAssignment struct {
	ID string `json:"id"`
	OrderID string `json:"order_id"`
	ProviderID string `json:"provider_id"`
	OfferID string `json:"offer_id"`
	CreatedAt time.Time `json:"created_at"`
}

func dispatchProviderEligibleTx(ctx context.Context,tx pgx.Tx,tenantID,providerID,categoryID,country,region,city,area string,startAt,endAt time.Time) (bool,error) {
	capacityOpen, capacityErr := dispatchCapacityAllowsTx(ctx, tx, tenantID, country, categoryID, region, city, area, startAt, endAt)
	if capacityErr != nil {
		return false, capacityErr
	}
	if !capacityOpen {
		return false, nil
	}
	var eligible bool
	err:=tx.QueryRow(ctx,`
		WITH RECURSIVE ancestors AS (
			SELECT id,parent_id,enabled FROM service_categories WHERE id=$3
			UNION ALL
			SELECT c.id,c.parent_id,c.enabled FROM service_categories c JOIN ancestors a ON c.id=a.parent_id
		)
		SELECT EXISTS(
			SELECT 1 FROM provider_profiles p
			JOIN identity_memberships im ON im.identity_id=p.identity_id AND im.tenant_id=p.tenant_id
				AND im.role='professional' AND im.status='active'
			JOIN provider_skills ps ON ps.provider_id=p.id AND ps.category_id=$3 AND ps.verified_at IS NOT NULL
			JOIN provider_service_areas sa ON sa.provider_id=p.id AND sa.active=true
			JOIN provider_market_memberships pm ON pm.provider_id=p.id AND pm.tenant_id=p.tenant_id AND pm.market_code=sa.market_code AND pm.active=true
		JOIN markets m ON m.code=sa.market_code AND m.enabled=true
			WHERE p.id=$2 AND p.tenant_id=$1 AND p.active=true AND p.verified_at IS NOT NULL
			  AND sa.market_code=$4 AND sa.region_code=$5 AND sa.city_code=$6 AND sa.area_code=$7
			  AND (SELECT COALESCE(bool_and(enabled),false) FROM ancestors)
			  AND EXISTS(SELECT 1 FROM provider_availability_windows w
				WHERE w.provider_id=p.id AND w.window_type='available' AND w.start_at<=$8 AND w.end_at>=$9)
			  AND NOT EXISTS(SELECT 1 FROM provider_availability_windows w
				WHERE w.provider_id=p.id AND w.window_type='unavailable'
				  AND tstzrange(w.start_at,w.end_at,'[)') && tstzrange($8,$9,'[)'))
			  AND NOT EXISTS(SELECT 1 FROM provider_bookings b
				WHERE b.provider_id=p.id AND b.status='booked'
				  AND tstzrange(b.start_at,b.end_at,'[)') && tstzrange($8,$9,'[)'))
		)
	`,tenantID,providerID,categoryID,country,region,city,area,startAt,endAt).Scan(&eligible)
	return eligible,err
}

func (s *Store) CreateDispatchOffers(ctx context.Context,actor Actor,orderID string,providerIDs []string,maxFanout int,expiresAt time.Time) ([]DispatchOffer,error) {
	if actor.Role!=RoleOperator || actor.SubjectID=="" || actor.TenantID=="" { return nil,ErrForbidden }
	if maxFanout<1 || maxFanout>10 || len(providerIDs)<1 || len(providerIDs)>maxFanout || len(providerIDs)>10 {
		return nil,ErrInvalidDispatchFanout
	}
	providerIDs=append([]string(nil),providerIDs...)
	seen:=make(map[string]bool,len(providerIDs))
	for _,id:=range providerIDs {
		if strings.TrimSpace(id)=="" || seen[id] { return nil,ErrInvalidDispatchFanout }
		seen[id]=true
	}
	now:=time.Now().UTC()
	if expiresAt.Before(now.Add(30*time.Second)) || expiresAt.After(now.Add(30*time.Minute)) { return nil,ErrDispatchOfferExpired }
	var requestedTenantID string
	err:=s.DB.QueryRow(ctx,`SELECT tenant_id FROM orders WHERE id=$1`,orderID).Scan(&requestedTenantID)
	if errors.Is(err,pgx.ErrNoRows) { return nil,ErrOrderNotFound }
	if err!=nil { return nil,err }
	if requestedTenantID!=actor.TenantID { return nil,ErrForbidden }
	candidates,err:=s.FindDispatchCandidatesForOrder(ctx,actor,orderID,time.Time{},time.Time{})
	if err!=nil { return nil,err }
	eligibleSet:=make(map[string]bool,len(candidates))
	candidateByID:=make(map[string]DispatchCandidate,len(candidates))
	for _,candidate:=range candidates {
		eligibleSet[candidate.ProviderID]=true
		candidateByID[candidate.ProviderID]=candidate
	}
	for _,id:=range providerIDs { if !eligibleSet[id] { return nil,ErrProviderUnavailable } }

	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return nil,err }
	defer tx.Rollback(ctx)
	if err=authorizeOperatorTx(ctx,tx,actor,Resource{TenantID:actor.TenantID},ActionOrderAssign);err!=nil{return nil,err}
	var status,country,region,city,area,orderTenantID,internalState string
	var scheduledAt *time.Time
	var priceVersionID *string
	var assignedProviderID *string
	err=tx.QueryRow(ctx,`
		SELECT status,scheduled_at,price_version_id,country_code,region_code,city_code,area_code,assigned_provider_id,tenant_id,internal_state
		FROM orders WHERE id=$1 FOR UPDATE
	`,orderID).Scan(&status,&scheduledAt,&priceVersionID,&country,&region,&city,&area,&assignedProviderID,&orderTenantID,&internalState)
	if errors.Is(err,pgx.ErrNoRows) { return nil,ErrOrderNotFound }
	if err!=nil { return nil,err }
	if orderTenantID != actor.TenantID { return nil,ErrForbidden }
	releasedForReassignment:=false
	if status=="accepted" && assignedProviderID==nil {
		if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignment_releases WHERE order_id=$1 AND tenant_id=$2)`,orderID,actor.TenantID).Scan(&releasedForReassignment);err!=nil { return nil,err }
	}
	if (status!="requested" && !releasedForReassignment) || scheduledAt==nil || priceVersionID==nil || assignedProviderID!=nil { return nil,ErrOrderAlreadyAssigned }
	var activeRound bool
	err=tx.QueryRow(ctx,`
		SELECT EXISTS(SELECT 1 FROM dispatch_offers WHERE order_id=$1 AND status IN ('offered','pending') AND expires_at>now())
	`,orderID).Scan(&activeRound)
	if err!=nil { return nil,err }
	if activeRound { return nil,ErrDispatchRoundActive }
	locale,hasLocale,localeErr:=defaultNotificationLocaleTx(ctx,tx,country)
	if localeErr!=nil { return nil,localeErr }
	var categoryID,timezone string
	err=tx.QueryRow(ctx,`
		SELECT m.category_id,market.timezone
		FROM service_price_versions v JOIN service_price_menus m ON m.id=v.menu_id
		JOIN markets market ON market.code=$2 AND market.enabled=true
		WHERE v.id=$1
	`,*priceVersionID,country).Scan(&categoryID,&timezone)
	if errors.Is(err,pgx.ErrNoRows) { return nil,ErrProviderUnavailable }
	if err!=nil { return nil,err }
	var strategyConfigID *string
	strategyType:=DispatchStrategyBroadcast
	strategyVersion:=1
	offerTTLSeconds:=600
	strategyConfig,strategyErr:=getActiveDispatchStrategyConfigTx(ctx,tx,actor.TenantID,country,categoryID)
	if strategyErr==nil {
		if len(providerIDs)>strategyConfig.FanoutLimit { return nil,ErrInvalidDispatchFanout }
		strategyConfigID=&strategyConfig.ID
		strategyType=strategyConfig.StrategyType
		strategyVersion=strategyConfig.Version
		maxFanout=strategyConfig.FanoutLimit
		offerTTLSeconds=strategyConfig.OfferTTLSeconds
	} else if !errors.Is(strategyErr,pgx.ErrNoRows) { return nil,strategyErr }
	startAt:=scheduledAt.Add(-30*time.Minute).UTC().Truncate(time.Microsecond)
	endAt:=scheduledAt.Add(30*time.Minute).UTC().Truncate(time.Microsecond)
	rankingConfig,rankingErr:=getActiveDispatchRankingConfigTx(ctx,tx,orderTenantID,country,categoryID)
	if rankingErr!=nil && !errors.Is(rankingErr,pgx.ErrNoRows) { return nil,rankingErr }
	var rankingConfigPtr *DispatchRankingConfig
	var rankingConfigID *string
	var rankingVersion int
	if rankingErr==nil {
		rankingConfigPtr=&rankingConfig
		rankingConfigID=&rankingConfig.ID
		rankingVersion=rankingConfig.Version
	}
	candidates,err=rankDispatchCandidatesTx(ctx,tx,orderID,orderTenantID,country,categoryID,startAt,endAt,candidates,rankingConfigPtr)
	if err!=nil { return nil,err }
	candidateByID=make(map[string]DispatchCandidate,len(candidates))
	rankingPosition:=make(map[string]int,len(candidates))
	for index,candidate:=range candidates {
		candidateByID[candidate.ProviderID]=candidate
		rankingPosition[candidate.ProviderID]=index
	}
	sort.SliceStable(providerIDs,func(i,j int) bool { return rankingPosition[providerIDs[i]]<rankingPosition[providerIDs[j]] })
	providerIdentityByID:=make(map[string]string,len(providerIDs))
	for _,providerID:=range providerIDs {
		var previouslyAssigned bool
		if checkErr:=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignments WHERE order_id=$1 AND provider_id=$2)`,orderID,providerID).Scan(&previouslyAssigned);checkErr!=nil { return nil,checkErr }
		if previouslyAssigned { return nil,ErrProviderUnavailable }
		ok,checkErr:=dispatchProviderEligibleTx(ctx,tx,actor.TenantID,providerID,categoryID,country,region,city,area,startAt,endAt)
		if checkErr!=nil { return nil,checkErr }
		if !ok { return nil,ErrProviderUnavailable }
		var membershipID,providerIdentity string
		checkErr=tx.QueryRow(ctx,`
			SELECT im.id,p.identity_id FROM provider_profiles p
			JOIN identity_memberships im ON im.identity_id=p.identity_id AND im.tenant_id=p.tenant_id
			WHERE p.id=$1 AND p.tenant_id=$2 AND im.role='professional' AND im.status='active'
			FOR SHARE OF im
		`,providerID,actor.TenantID).Scan(&membershipID,&providerIdentity)
		if errors.Is(checkErr,pgx.ErrNoRows) { return nil,ErrProviderUnavailable }
		if checkErr!=nil { return nil,checkErr }
		trustEligible, trustErr := s.trustDispatchEligibleTx(ctx, tx, actor.TenantID, providerID,
			providerIdentity, country, locale, categoryID, now)
		if trustErr != nil {
			return nil, trustErr
		}
		if !trustEligible {
			return nil, ErrProviderUnavailable
		}
		providerIdentityByID[providerID]=providerIdentity
	}
	var roundNo int
	if err=tx.QueryRow(ctx,`SELECT COALESCE(MAX(round_no),0)+1 FROM dispatch_rounds WHERE order_id=$1`,orderID).Scan(&roundNo); err!=nil {
		return nil,err
	}
	roundID,err:=newID()
	if err!=nil { return nil,err }
	_,err=tx.Exec(ctx,`
		INSERT INTO dispatch_rounds(id,order_id,round_no,fanout_limit,offer_count,expires_at,created_by_identity_id,strategy_config_id,strategy_type,strategy_version,ranking_config_id,ranking_version)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
	`,roundID,orderID,roundNo,maxFanout,len(providerIDs),expiresAt,actor.SubjectID,strategyConfigID,string(strategyType),strategyVersion,rankingConfigID,rankingVersion)
	if err!=nil { return nil,err }
	offers:=make([]DispatchOffer,0,len(providerIDs))
	for position,providerID:=range providerIDs {
		evidenceID,genErr:=newID()
		if genErr!=nil { return nil,genErr }
		candidate:=candidateByID[providerID]
		evidenceFields:=map[string]any{
			"eligible":true,"strategy_type":strategyType,"candidate_position":position+1,"checked_at":now,
		}
		for key,value:=range candidate.RankingEvidence { evidenceFields[key]=value }
		evidence,marshalErr:=json.Marshal(evidenceFields)
		if marshalErr!=nil { return nil,marshalErr }
		if _,err=tx.Exec(ctx,`
			INSERT INTO dispatch_round_candidate_evidence
				(id,tenant_id,round_id,order_id,strategy_config_id,strategy_version,ranking_config_id,ranking_version,provider_id,candidate_position,eligibility_evidence)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb)
		`,evidenceID,orderTenantID,roundID,orderID,strategyConfigID,strategyVersion,rankingConfigID,rankingVersion,providerID,position+1,evidence);err!=nil { return nil,err }
		id,genErr:=newID()
		if genErr!=nil { return nil,genErr }
		offerStatus:="offered"
		offerExpiresAt:=expiresAt
		notifyProvider:=true
		if offerTTLSeconds>0 {
			candidateExpiry:=now.Add(time.Duration(offerTTLSeconds)*time.Second)
			if candidateExpiry.Before(offerExpiresAt) { offerExpiresAt=candidateExpiry }
		}
		if strategyType==DispatchStrategySequential && position>0 || strategyType==DispatchStrategyCustomerChoice {
			offerStatus="pending"
			offerExpiresAt=expiresAt
			notifyProvider=false
		}
		var offer DispatchOffer
		err=tx.QueryRow(ctx,`
			INSERT INTO dispatch_offers(id,round_id,order_id,provider_id,start_at,end_at,timezone,expires_at,status,strategy_position,offered_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,CASE WHEN $9='offered' THEN now() ELSE NULL END)
			RETURNING id,round_id,order_id,provider_id,start_at,end_at,timezone,status,expires_at,created_at
		`,id,roundID,orderID,providerID,startAt,endAt,timezone,offerExpiresAt,offerStatus,position+1).Scan(&offer.ID,&offer.RoundID,&offer.OrderID,
			&offer.ProviderID,&offer.StartAt,&offer.EndAt,&offer.Timezone,&offer.Status,&offer.ExpiresAt,&offer.CreatedAt)
		if err!=nil { return nil,err }
		if notifyProvider {
			payload,marshalErr:=json.Marshal(map[string]any{"offer_id":offer.ID,"order_id":orderID,"provider_id":providerID,"expires_at":offerExpiresAt.UTC()})
			if marshalErr!=nil { return nil,marshalErr }
			eventID,idErr:=newID()
			if idErr!=nil { return nil,idErr }
			if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{ID:eventID,Type:"dispatch.offer_created",Version:1,OccurredAt:time.Now().UTC(),TenantID:orderTenantID,Aggregate:outbox.EventAggregate{Type:"dispatch_offer",ID:offer.ID},Data:payload}); err!=nil { return nil,err }
			if hasLocale {
				notificationPayload,notificationErr:=json.Marshal(map[string]any{"offer_id":offer.ID,"order_id":orderID,"expires_at":offerExpiresAt.UTC()})
				if notificationErr!=nil { return nil,notificationErr }
				if err=appendTransactionalNotification(ctx,tx,orderTenantID,providerIdentityByID[providerID],country,locale,"dispatch.offer_created",notificationPayload); err!=nil {
					return nil,err
				}
			}
		}
		offers=append(offers,offer)
	}
	if internalState==string(OrderLifecycleRequested) || internalState==string(OrderLifecycleOffered) {
		if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,orderID,OrderLifecycleState(internalState),OrderLifecycleMatching,"dispatch_matching_started");err!=nil { return nil,err }
	} else if internalState!=string(OrderLifecycleMatching) {
		return nil,ErrInvalidOrderLifecycleTransition
	}
	if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,orderID,OrderLifecycleMatching,OrderLifecycleOffered,"dispatch_offers_created");err!=nil { return nil,err }
	if err=tx.Commit(ctx); err!=nil { return nil,err }
	return offers,nil
}

func (s *Store) AcceptDispatchOffer(ctx context.Context,actor Actor,offerID string) (DispatchAssignment,error) {
	if actor.Role!=RoleProfessional || actor.SubjectID=="" || actor.TenantID=="" { return DispatchAssignment{},ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return DispatchAssignment{},err }
	defer tx.Rollback(ctx)
	var orderID string
	err=tx.QueryRow(ctx,`SELECT order_id FROM dispatch_offers WHERE id=$1`,offerID).Scan(&orderID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchAssignment{},ErrDispatchOfferUnavailable }
	if err!=nil { return DispatchAssignment{},err }
	var lockedOrderID string
	err=tx.QueryRow(ctx,`SELECT id FROM orders WHERE id=$1 FOR UPDATE`,orderID).Scan(&lockedOrderID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchAssignment{},ErrOrderNotFound }
	if err!=nil { return DispatchAssignment{},err }

	var providerID,providerIdentity,providerTenant,offerStatus,timezone string
	var expiresAt,startAt,endAt,scheduledAt time.Time
	var orderStatus,country,region,city,area,orderTenantID string
	var priceVersionID *string
	var assignedProviderID *string
	err=tx.QueryRow(ctx,`
		SELECT off.order_id,off.provider_id,p.identity_id,p.tenant_id,off.status,off.expires_at,
			off.start_at,off.end_at,off.timezone,o.status,o.scheduled_at,o.price_version_id,
			o.country_code,o.region_code,o.city_code,o.area_code,o.assigned_provider_id,o.tenant_id
		FROM dispatch_offers off JOIN provider_profiles p ON p.id=off.provider_id
		JOIN orders o ON o.id=off.order_id
		WHERE off.id=$1 FOR UPDATE OF off,p
	`,offerID).Scan(&orderID,&providerID,&providerIdentity,&providerTenant,&offerStatus,&expiresAt,
		&startAt,&endAt,&timezone,&orderStatus,&scheduledAt,&priceVersionID,&country,&region,&city,&area,&assignedProviderID,&orderTenantID)
	if errors.Is(err,pgx.ErrNoRows) { return DispatchAssignment{},ErrDispatchOfferUnavailable }
	if err!=nil { return DispatchAssignment{},err }
	if providerIdentity!=actor.SubjectID || providerTenant!=orderTenantID || actor.TenantID!=orderTenantID { return DispatchAssignment{},ErrForbidden }
	if err=authorizeMembershipTx(ctx,tx,actor,RoleProfessional);err!=nil { return DispatchAssignment{},ErrForbidden }
	if err=Authorize(actor,Resource{TenantID:providerTenant,OwnerID:providerIdentity},ActionDispatchOfferRespond); err!=nil {
		return DispatchAssignment{},err
	}
	releasedForReassignment:=false
	if orderStatus=="accepted" && assignedProviderID==nil {
		if err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM dispatch_assignment_releases WHERE order_id=$1 AND tenant_id=$2)`,orderID,orderTenantID).Scan(&releasedForReassignment);err!=nil { return DispatchAssignment{},err }
	}
	if (orderStatus!="requested" && !releasedForReassignment) || assignedProviderID!=nil { return DispatchAssignment{},ErrOrderAlreadyAssigned }
	if offerStatus!="offered" { return DispatchAssignment{},ErrDispatchOfferUnavailable }
	now := time.Now().UTC()
	if !now.Before(expiresAt) { return DispatchAssignment{},ErrDispatchOfferExpired }
	if priceVersionID==nil || scheduledAt.Before(startAt) || !scheduledAt.Before(endAt) { return DispatchAssignment{},ErrProviderUnavailable }
	var categoryID string
	err=tx.QueryRow(ctx,`
		SELECT m.category_id FROM service_price_versions v JOIN service_price_menus m ON m.id=v.menu_id WHERE v.id=$1
	`,*priceVersionID).Scan(&categoryID)
	if err!=nil { return DispatchAssignment{},err }
	eligible,err:=dispatchProviderEligibleTx(ctx,tx,providerTenant,providerID,categoryID,country,region,city,area,startAt,endAt)
	if err!=nil { return DispatchAssignment{},err }
	if !eligible { return DispatchAssignment{},ErrProviderUnavailable }
	locale,_,localeErr:=defaultNotificationLocaleTx(ctx,tx,country)
	if localeErr!=nil { return DispatchAssignment{},localeErr }
	trustEligible,trustErr:=s.trustDispatchEligibleTx(ctx,tx,providerTenant,providerID,providerIdentity,country,locale,categoryID,now)
	if trustErr!=nil { return DispatchAssignment{},trustErr }
	if !trustEligible { return DispatchAssignment{},ErrProviderUnavailable }

	tag,err:=tx.Exec(ctx,`UPDATE dispatch_offers SET status='accepted',decided_at=now() WHERE id=$1 AND status='offered'`,offerID)
	if err!=nil { return DispatchAssignment{},err }
	if tag.RowsAffected()!=1 { return DispatchAssignment{},ErrDispatchOfferUnavailable }
	assignmentID,err:=newID()
	if err!=nil { return DispatchAssignment{},err }
	var assignment DispatchAssignment
	err=tx.QueryRow(ctx,`
		INSERT INTO dispatch_assignments(id,order_id,provider_id,offer_id)
		VALUES($1,$2,$3,$4)
		RETURNING id,order_id,provider_id,offer_id,created_at
	`,assignmentID,orderID,providerID,offerID).Scan(&assignment.ID,&assignment.OrderID,&assignment.ProviderID,&assignment.OfferID,&assignment.CreatedAt)
	if err!=nil {
		var pgErr *pgconn.PgError
		if errors.As(err,&pgErr) && pgErr.Code=="23505" { return DispatchAssignment{},ErrOrderAlreadyAssigned }
		return DispatchAssignment{},err
	}
	bookingID,err:=newID()
	if err!=nil { return DispatchAssignment{},err }
	_,err=tx.Exec(ctx,`
		INSERT INTO provider_bookings(id,provider_id,order_id,start_at,end_at,timezone,created_by_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$7)
	`,bookingID,providerID,orderID,startAt,endAt,timezone,actor.SubjectID)
	if err!=nil {
		var pgErr *pgconn.PgError
		if errors.As(err,&pgErr) && pgErr.Code=="23P01" { return DispatchAssignment{},ErrProviderBookingConflict }
		if errors.As(err,&pgErr) && pgErr.Code=="23505" { return DispatchAssignment{},ErrOrderAlreadyAssigned }
		return DispatchAssignment{},err
	}
	updated,err:=tx.Exec(ctx,`
		UPDATE orders SET status='accepted',assigned_provider_id=$2,updated_at=now()
		WHERE id=$1 AND status IN ('requested','accepted') AND assigned_provider_id IS NULL
	`,orderID,providerID)
	if err!=nil { return DispatchAssignment{},err }
	if updated.RowsAffected()!=1 { return DispatchAssignment{},ErrOrderAlreadyAssigned }
	if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,orderID,OrderLifecycleOffered,OrderLifecycleAccepted,"dispatch_offer_accepted");err!=nil { return DispatchAssignment{},err }
	if _,err=tx.Exec(ctx,`
		UPDATE dispatch_offers SET status='superseded',decided_at=now()
		WHERE order_id=$1 AND id<>$2 AND status IN ('offered','pending')
	`,orderID,offerID); err!=nil { return DispatchAssignment{},err }
	payload,marshalErr:=json.Marshal(map[string]any{"order_id":orderID,"provider_id":providerID,"assignment_id":assignment.ID,"offer_id":offerID})
	if marshalErr!=nil { return DispatchAssignment{},marshalErr }
	eventID,err:=newID()
	if err!=nil { return DispatchAssignment{},err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{ID:eventID,Type:"order.provider_assigned",Version:1,OccurredAt:time.Now().UTC(),TenantID:orderTenantID,Aggregate:outbox.EventAggregate{Type:"order",ID:orderID},Data:payload}); err!=nil { return DispatchAssignment{},err }
	if err=tx.Commit(ctx); err!=nil { return DispatchAssignment{},err }
	return assignment,nil
}

func (s *Store) DeclineDispatchOffer(ctx context.Context,actor Actor,offerID string) error {
	if actor.Role!=RoleProfessional || actor.SubjectID=="" || actor.TenantID=="" { return ErrForbidden }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return err }
	defer tx.Rollback(ctx)
	var identityID,tenantID,status,orderTenantID,roundID string
	var expiresAt time.Time
	var orderID string
	err=tx.QueryRow(ctx,`SELECT order_id FROM dispatch_offers WHERE id=$1`,offerID).Scan(&orderID)
	if errors.Is(err,pgx.ErrNoRows) { return ErrDispatchOfferUnavailable }
	if err!=nil { return err }
	var lockedOrderID string
	if err=tx.QueryRow(ctx,`SELECT id FROM orders WHERE id=$1 FOR UPDATE`,orderID).Scan(&lockedOrderID);errors.Is(err,pgx.ErrNoRows) { return ErrOrderNotFound }
	if err!=nil { return err }
	err=tx.QueryRow(ctx,`
		SELECT p.identity_id,p.tenant_id,off.status,off.expires_at,off.round_id,off.order_id,o.tenant_id
		FROM dispatch_offers off JOIN provider_profiles p ON p.id=off.provider_id
		JOIN orders o ON o.id=off.order_id
		WHERE off.id=$1 FOR UPDATE OF off,p
	`,offerID).Scan(&identityID,&tenantID,&status,&expiresAt,&roundID,&orderID,&orderTenantID)
	if errors.Is(err,pgx.ErrNoRows) { return ErrDispatchOfferUnavailable }
	if err!=nil { return err }
	if identityID!=actor.SubjectID || tenantID!=orderTenantID || actor.TenantID!=orderTenantID { return ErrForbidden }
	if err=authorizeMembershipTx(ctx,tx,actor,RoleProfessional);err!=nil { return ErrForbidden }
	if err=Authorize(actor,Resource{TenantID:tenantID,OwnerID:identityID},ActionDispatchOfferRespond); err!=nil { return err }
	if status!="offered" { return ErrDispatchOfferUnavailable }
	if !time.Now().Before(expiresAt) { return ErrDispatchOfferExpired }
	if _,err=tx.Exec(ctx,`UPDATE dispatch_offers SET status='declined',decided_at=now() WHERE id=$1 AND status='offered'`,offerID); err!=nil { return err }
	payload,marshalErr:=json.Marshal(map[string]any{"offer_id":offerID,"order_id":orderID,"provider_id":actor.SubjectID})
	if marshalErr!=nil { return marshalErr }
	eventID,err:=newID()
	if err!=nil { return err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{ID:eventID,Type:"dispatch.offer_declined",Version:1,OccurredAt:time.Now().UTC(),TenantID:orderTenantID,Aggregate:outbox.EventAggregate{Type:"dispatch_offer",ID:offerID},Data:payload}); err!=nil { return err }
	if err=s.advanceSequentialDispatchRoundTx(ctx,tx,roundID);err!=nil { return err }
	return tx.Commit(ctx)
}

func (s *Store) ExpireDispatchOffers(ctx context.Context,limit int) (int,error) {
	if limit<1 { limit=100 }
	if limit>500 { limit=500 }
	tx,err:=s.DB.BeginTx(ctx,pgx.TxOptions{})
	if err!=nil { return 0,err }
	defer tx.Rollback(ctx)
	roundRows,err:=tx.Query(ctx,`
		SELECT DISTINCT round_id FROM dispatch_offers
		WHERE status IN ('offered','pending') AND expires_at<=now()
		ORDER BY round_id LIMIT $1
	`,limit)
	if err!=nil { return 0,err }
	roundIDs:=make([]string,0,limit)
	for roundRows.Next() {
		var roundID string
		if err=roundRows.Scan(&roundID);err!=nil { roundRows.Close(); return 0,err }
		roundIDs=append(roundIDs,roundID)
	}
	if err=roundRows.Err();err!=nil { roundRows.Close(); return 0,err }
	roundRows.Close()
	type expiredOffer struct { id,orderID,tenantID,roundID,previousStatus string }
	expired:=make([]expiredOffer,0,limit)
	for _,roundID:=range roundIDs {
		var orderID,tenantID,lockedRoundID string
		err=tx.QueryRow(ctx,`
			SELECT o.id,o.tenant_id FROM orders o JOIN dispatch_rounds r ON r.order_id=o.id
			WHERE r.id=$1 FOR UPDATE OF o
		`,roundID).Scan(&orderID,&tenantID)
		if errors.Is(err,pgx.ErrNoRows) { continue }
		if err!=nil { return 0,err }
		err=tx.QueryRow(ctx,`SELECT id FROM dispatch_rounds WHERE id=$1 FOR UPDATE`,roundID).Scan(&lockedRoundID)
		if errors.Is(err,pgx.ErrNoRows) { continue }
		if err!=nil { return 0,err }
		remaining:=limit-len(expired)
		if remaining<=0 { break }
		rows,queryErr:=tx.Query(ctx,`
			WITH due AS (
				SELECT off.id,off.order_id,o.tenant_id,off.round_id,off.status
				FROM dispatch_offers off JOIN orders o ON o.id=off.order_id
				WHERE off.round_id=$1 AND off.status IN ('offered','pending') AND off.expires_at<=now()
				ORDER BY off.expires_at,off.id
				FOR UPDATE OF off SKIP LOCKED LIMIT $2
			)
			UPDATE dispatch_offers off SET status='expired',decided_at=now()
			FROM due d WHERE off.id=d.id
			RETURNING off.id,off.order_id,d.tenant_id,d.round_id,d.status
		`,roundID,remaining)
		if queryErr!=nil { return 0,queryErr }
		batch:=make([]expiredOffer,0,remaining)
		for rows.Next() {
			var item expiredOffer
			if queryErr=rows.Scan(&item.id,&item.orderID,&item.tenantID,&item.roundID,&item.previousStatus);queryErr!=nil {
				rows.Close()
				return 0,queryErr
			}
			batch=append(batch,item)
		}
		if queryErr=rows.Err();queryErr!=nil { rows.Close(); return 0,queryErr }
		rows.Close()
		for _,item:=range batch {
			payload,marshalErr:=json.Marshal(map[string]any{"offer_id":item.id,"order_id":item.orderID,"previous_status":item.previousStatus})
			if marshalErr!=nil { return 0,marshalErr }
			eventID,idErr:=newID()
			if idErr!=nil { return 0,idErr }
			if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
				ID:eventID,Type:"dispatch.offer_expired",Version:1,OccurredAt:time.Now().UTC(),TenantID:item.tenantID,
				Aggregate:outbox.EventAggregate{Type:"dispatch_offer",ID:item.id},Data:payload,
			});err!=nil { return 0,err }
		}
		expired=append(expired,batch...)
		if len(batch)>0 {
			if err=s.advanceSequentialDispatchRoundTx(ctx,tx,roundID);err!=nil { return 0,err }
		}
		if len(expired)>=limit { break }
	}
	if err=tx.Commit(ctx);err!=nil { return 0,err }
	return len(expired),nil
}
