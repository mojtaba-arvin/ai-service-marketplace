package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/serviceforms"
)

var (
 ErrInvalidOrderRequest = errors.New("invalid scheduled order request")
 ErrServiceFormAnswersRequired = errors.New("published service form answers are required")
 ErrServiceFormAnswersInvalid = errors.New("service form answers are invalid")
)

func orderCustomerLockKey(actor Actor) string {
	// Length-prefix both components to create an unambiguous PostgreSQL text key.
	return fmt.Sprintf("%d:%s:%d:%s", len(actor.TenantID), actor.TenantID, len(actor.SubjectID), actor.SubjectID)
}

func scheduledOrderRegionalEventDimensions(directory,marketCode,regionCode,cityCode,areaCode string) (map[string]any,string) {
	marketCode,err:=normalizeProviderMarketCode(marketCode)
	if err!=nil { return nil,"node_unavailable" }
	regionCode=strings.TrimSpace(regionCode)
	cityCode=strings.TrimSpace(cityCode)
	areaCode=strings.TrimSpace(areaCode)
	if !geographyNodeCodePattern.MatchString(regionCode) ||
		!geographyNodeCodePattern.MatchString(cityCode) ||
		!geographyNodeCodePattern.MatchString(areaCode) {
		return nil,"node_unavailable"
	}
	if err=validateProviderServiceAreaCatalog(directory,marketCode,regionCode,cityCode,areaCode);err!=nil {
		if errors.Is(err,ErrGeographyCatalogUnavailable) { return nil,"catalog_unavailable" }
		return nil,"node_unavailable"
	}
	return map[string]any{"region_code":regionCode,"city_code":cityCode,"area_code":areaCode},"validated"
}

func validOrderArea(country,region,city,area string) bool {
	if len(country)!=2 || country[0]<'A' || country[0]>'Z' || country[1]<'A' || country[1]>'Z' { return false }
	return region!="" && city!="" && area!="" && len(region)<=100 && len(city)<=100 && len(area)<=100
}

func sameScheduledOrder(existing Order,menuID string,scheduledAt time.Time,country,region,city,area string,existingMenuID string) bool {
	return existingMenuID==menuID && existing.ScheduledAt!=nil && existing.ScheduledAt.Equal(scheduledAt) &&
		existing.CountryCode!=nil && *existing.CountryCode==country &&
		existing.RegionCode!=nil && *existing.RegionCode==region &&
		existing.CityCode!=nil && *existing.CityCode==city &&
		existing.AreaCode!=nil && *existing.AreaCode==area
}

// CreateScheduledOrder creates a customer-owned order with an immutable price
// version and service-area/schedule snapshot. Replays return the original only
// when every request dimension matches the original idempotency payload.
func (s *Store) CreateScheduledOrder(ctx context.Context,actor Actor,idempotencyKey,menuID string,
 scheduledAt time.Time,country,region,city,area string) (Order,bool,error) {
 return s.CreateScheduledOrderWithAnswers(ctx,actor,idempotencyKey,menuID,scheduledAt,country,region,city,area,nil)
}

// CreateScheduledOrderWithAnswers validates the active market questionnaire and
// atomically stores its exact version and canonical answer snapshot with the order.
func (s *Store) CreateScheduledOrderWithAnswers(ctx context.Context,actor Actor,idempotencyKey,menuID string,
 scheduledAt time.Time,country,region,city,area string,answersJSON []byte) (Order,bool,error) {
 return s.CreateScheduledOrderWithAddressAndAnswers(ctx,actor,idempotencyKey,menuID,scheduledAt,country,region,city,area,"",answersJSON)
}

func (s *Store) CreateScheduledOrderWithAddressAndAnswers(ctx context.Context, actor Actor, idempotencyKey, menuID string,
 scheduledAt time.Time, country, region, city, area, savedAddressID string, answersJSON []byte) (Order, bool, error) {
	return s.createScheduledOrderWithPriceVersionAndAddressAndAnswers(ctx, actor, idempotencyKey, menuID, "", scheduledAt, country, region, city, area, savedAddressID, answersJSON)
}

// CreateScheduledOrderFromSubscription creates an occurrence using the exact
// immutable price version approved in the customer's subscription snapshot.
// It revalidates current market/catalog eligibility but never substitutes the
// menu's latest active price version. Growth recurrence workers must use
// CreateScheduledOrderForSubscriptionOccurrenceWithContext to serialize subscription state and the pinned context with order creation.
func (s *Store) CreateScheduledOrderFromSubscription(ctx context.Context, actor Actor, idempotencyKey, menuID, priceVersionID string,
 scheduledAt time.Time, country, region, city, area, savedAddressID string, answersJSON []byte) (Order, bool, error) {
	priceVersionID = strings.TrimSpace(priceVersionID)
	if priceVersionID == "" {
		return Order{}, false, ErrInvalidOrderRequest
	}
	return s.createScheduledOrderWithPriceVersionAndAddressAndAnswers(ctx, actor, idempotencyKey, menuID, priceVersionID, scheduledAt, country, region, city, area, savedAddressID, answersJSON)
}

func (s *Store) createScheduledOrderWithPriceVersionAndAddressAndAnswers(ctx context.Context, actor Actor, idempotencyKey, menuID, pinnedPriceVersionID string,
 scheduledAt time.Time, country, region, city, area, savedAddressID string, answersJSON []byte) (Order, bool, error) {
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Order{}, false, err
	}
	defer tx.Rollback(ctx)
	order, created, err := s.createScheduledOrderWithTx(ctx, tx, actor, idempotencyKey, menuID, pinnedPriceVersionID,
		scheduledAt, country, region, city, area, savedAddressID, answersJSON, true, nil, "", false, nil, "", "", "")
	if err != nil {
		return Order{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Order{}, false, err
	}
	return order, created, nil
}

func (s *Store) createScheduledOrderWithTx(ctx context.Context, tx pgx.Tx, actor Actor, idempotencyKey, menuID, pinnedPriceVersionID string,
 scheduledAt time.Time, country, region, city, area, savedAddressID string, answersJSON []byte, allowCreate bool, referralFingerprint []byte,
 pinnedFormVersionID string, pinFormVersion bool, expectedAddressSnapshot []byte, contextOrderID, geographyCatalogVersion, growthOccurrenceID string) (Order, bool, error) {
	var err error

	if actor.Role!=RoleCustomer || actor.SubjectID=="" || actor.TenantID=="" {
		return Order{},false,ErrForbidden
	}
	if err:=Authorize(actor,Resource{TenantID:actor.TenantID},ActionOrderCreate); err!=nil {
		return Order{},false,err
	}
	_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", orderCustomerLockKey(actor))
	if err != nil { return Order{}, false, err }
	idempotencyKey=strings.TrimSpace(idempotencyKey)
	country=strings.ToUpper(strings.TrimSpace(country))
	region=strings.TrimSpace(region); city=strings.TrimSpace(city); area=strings.TrimSpace(area)
	now:=time.Now().UTC()
	scheduledAt=scheduledAt.UTC().Truncate(time.Microsecond)
	if idempotencyKey=="" || len(idempotencyKey)>200 || menuID=="" ||
		(contextOrderID == "" && scheduledAt.Before(now.Add(30*time.Minute))) ||
		scheduledAt.After(now.Add(90*24*time.Hour)) ||
		!validOrderArea(country,region,city,area) || len(answersJSON)>16*1024 {
		return Order{},false,ErrInvalidOrderRequest
	}
 canonicalAnswers,canonicalErr:=canonicalFormAnswers(answersJSON)
 if canonicalErr!=nil{return Order{},false,ErrServiceFormAnswersInvalid}
 if growthOccurrenceID == "" && (contextOrderID != "" || geographyCatalogVersion != "") {
  return Order{}, false, ErrInvalidOrderRequest
 }


	var prior Order
	var priorMenuID string
	var priorAnswers *string
	var priorSavedAddressID *string
	var priorReferralFingerprint []byte
	var priorFormVersionID, priorContextOrderID, priorCatalogVersion, priorGrowthOccurrenceID string
	var priorAddressSnapshot []byte
	err=tx.QueryRow(ctx,`
		SELECT o.id,o.customer_id,o.amount_minor,o.currency,o.status,o.price_version_id,v.menu_id,
			o.scheduled_at,o.country_code,o.region_code,o.city_code,o.area_code,a.answers::text,o.saved_address_id,o.referral_token_fingerprint,
			COALESCE(a.form_version_id,''),o.order_address_snapshot,
			COALESCE(to_jsonb(o)->>'fulfillment_context_order_id',''),COALESCE(to_jsonb(o)->>'geography_catalog_version',''),COALESCE(to_jsonb(o)->>'growth_occurrence_id','')
		FROM orders o JOIN service_price_versions v ON v.id=o.price_version_id
		LEFT JOIN order_service_form_answers a ON a.order_id=o.id
		WHERE o.customer_id=$1 AND o.idempotency_key=$2 AND o.tenant_id=$3
	`,actor.SubjectID,idempotencyKey,actor.TenantID).Scan(&prior.ID,&prior.CustomerID,&prior.AmountMinor,&prior.Currency,
		&prior.Status,&prior.PriceVersionID,&priorMenuID,&prior.ScheduledAt,&prior.CountryCode,
		&prior.RegionCode,&prior.CityCode,&prior.AreaCode,&priorAnswers,&priorSavedAddressID,&priorReferralFingerprint,
		&priorFormVersionID,&priorAddressSnapshot,&priorContextOrderID,&priorCatalogVersion,&priorGrowthOccurrenceID)
	if err==nil {
		if !bytes.Equal(priorReferralFingerprint, referralFingerprint) || !sameScheduledOrder(prior,menuID,scheduledAt,country,region,city,area,priorMenuID) || !samePinnedPriceVersion(prior,pinnedPriceVersionID) || !sameFormAnswers(priorAnswers,canonicalAnswers) || !sameSavedAddressID(priorSavedAddressID,savedAddressID) ||
			(pinFormVersion && priorFormVersionID != pinnedFormVersionID) ||
			(expectedAddressSnapshot != nil && !bytes.Equal(priorAddressSnapshot, expectedAddressSnapshot)) ||
			priorContextOrderID != contextOrderID || priorCatalogVersion != geographyCatalogVersion || priorGrowthOccurrenceID != growthOccurrenceID {
			return Order{},false,ErrOrderIdempotencyConflict
		}
		return prior,false,nil
	}
	if !errors.Is(err,pgx.ErrNoRows) { return Order{},false,err }

	if len(referralFingerprint) > 0 {
		var hasPriorOrder bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE tenant_id=$1 AND customer_id=$2)`, actor.TenantID, actor.SubjectID).Scan(&hasPriorOrder); err != nil {
			return Order{}, false, err
		}
		if hasPriorOrder {
			return Order{}, false, ErrReferralNotEligible
		}
	}

	if !allowCreate {
		return Order{}, false, ErrServiceSubscriptionStateConflict
	}

	var version PriceVersion
	if pinnedPriceVersionID == "" {
		err = tx.QueryRow(ctx, `
			SELECT v.id,v.menu_id,v.version_no,v.amount_minor,v.currency,v.created_at
			FROM service_price_menus m JOIN service_price_versions v ON v.id=m.active_version_id
			WHERE m.id=$1 FOR SHARE OF m
		`, menuID).Scan(&version.ID, &version.MenuID, &version.VersionNo, &version.AmountMinor, &version.Currency, &version.CreatedAt)
	} else {
		err = tx.QueryRow(ctx, `
			SELECT v.id,v.menu_id,v.version_no,v.amount_minor,v.currency,v.created_at
			FROM service_price_menus m JOIN service_price_versions v ON v.menu_id=m.id
			WHERE m.id=$1 AND v.id=$2 FOR SHARE OF m,v
		`, menuID, pinnedPriceVersionID).Scan(&version.ID, &version.MenuID, &version.VersionNo, &version.AmountMinor, &version.Currency, &version.CreatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if pinnedPriceVersionID != "" {
			return Order{}, false, ErrPriceUnavailable
		}
		return Order{}, false, ErrPriceMenuNotFound
	}
	if err != nil {
		return Order{}, false, err
	}
	var categoryID string
	if err=tx.QueryRow(ctx,`SELECT category_id FROM service_price_menus WHERE id=$1`,menuID).Scan(&categoryID); err!=nil {
		return Order{},false,err
	}
	enabled,err:=categoryAvailableForOrder(ctx,tx,categoryID)
	if err!=nil { return Order{},false,err }
	if !enabled { return Order{},false,ErrPriceUnavailable }

	var marketCurrency,marketLocale,marketTrafficClass string
	err=tx.QueryRow(ctx,`SELECT currency,default_locale,COALESCE(traffic_class,'') FROM markets WHERE code=$1 AND enabled=true`,country).Scan(&marketCurrency,&marketLocale,&marketTrafficClass)
	if errors.Is(err,pgx.ErrNoRows) { return Order{},false,ErrMarketUnavailable }
	if err!=nil { return Order{},false,err }
	if marketCurrency!=version.Currency { return Order{},false,ErrPriceUnavailable }
	var marketVisible bool
	err=tx.QueryRow(ctx,`
		SELECT EXISTS(
			SELECT 1 FROM market_category_visibility
			WHERE market_code=$1 AND category_id=$2 AND visible=true
		)
	`,country,categoryID).Scan(&marketVisible)
	if err!=nil { return Order{},false,err }
	if !marketVisible { return Order{},false,ErrPriceUnavailable }

 // Resolve the exact approved questionnaire for recurring context orders.
 // Ordinary one-off orders continue to use the current published version.
 var formID string
 var formSchema []byte
 var formVersion int
 var serviceCode,locale string
 if pinFormVersion {
  if pinnedFormVersionID == "" {
   var anyPublishedForm bool
   err=tx.QueryRow(ctx,`
    SELECT EXISTS (
     SELECT 1 FROM service_form_versions f
     JOIN markets mk ON mk.code=f.market_code
     WHERE f.menu_id=$1 AND f.market_code=$2 AND f.locale=mk.default_locale
       AND f.status IN ('published','retired')
    )
   `,menuID,country).Scan(&anyPublishedForm)
   if err!=nil{return Order{},false,err}
   if anyPublishedForm || len(canonicalAnswers)>0{return Order{},false,ErrRecurringFulfillmentContextStale}
  } else {
   err=tx.QueryRow(ctx,`
    SELECT f.id,f.schema,f.version_no,m.service_code,f.locale
    FROM markets mk JOIN service_form_versions f ON f.market_code=mk.code AND f.locale=mk.default_locale
     AND f.menu_id=$1 AND f.id=$3 AND f.status IN ('published','retired')
    JOIN service_price_menus m ON m.id=f.menu_id
    WHERE mk.code=$2 AND mk.enabled=true
   `,menuID,country,pinnedFormVersionID).Scan(&formID,&formSchema,&formVersion,&serviceCode,&locale)
   if errors.Is(err,pgx.ErrNoRows){return Order{},false,ErrRecurringFulfillmentContextStale}
   if err!=nil{return Order{},false,err}
   if len(canonicalAnswers)==0{return Order{},false,ErrServiceFormAnswersRequired}
   definition,decodeErr:=decodeServiceFormSchema(formSchema,serviceCode,locale,formVersion)
   if decodeErr!=nil{return Order{},false,fmt.Errorf("%w: pinned schema is invalid",ErrServiceFormAnswersInvalid)}
   if validateErr:=serviceforms.ValidateAnswers(definition,canonicalAnswers);validateErr!=nil{return Order{},false,fmt.Errorf("%w: %v",ErrServiceFormAnswersInvalid,validateErr)}
  }
 } else {
  err=tx.QueryRow(ctx,`
   SELECT f.id,f.schema,f.version_no,m.service_code,f.locale
   FROM markets mk JOIN service_form_versions f ON f.market_code=mk.code AND f.locale=mk.default_locale
    AND f.menu_id=$1 AND f.status='published'
   JOIN service_price_menus m ON m.id=f.menu_id
   WHERE mk.code=$2 AND mk.enabled=true
  `,menuID,country).Scan(&formID,&formSchema,&formVersion,&serviceCode,&locale)
  if errors.Is(err,pgx.ErrNoRows) {
   if len(canonicalAnswers)>0{return Order{},false,ErrServiceFormAnswersInvalid}
   err=nil
  } else if err!=nil { return Order{},false,err
  } else {
   if len(canonicalAnswers)==0{return Order{},false,ErrServiceFormAnswersRequired}
   definition,decodeErr:=decodeServiceFormSchema(formSchema,serviceCode,locale,formVersion)
   if decodeErr!=nil{return Order{},false,fmt.Errorf("%w: published schema is invalid",ErrServiceFormAnswersInvalid)}
   if validateErr:=serviceforms.ValidateAnswers(definition,canonicalAnswers);validateErr!=nil{return Order{},false,fmt.Errorf("%w: %v",ErrServiceFormAnswersInvalid,validateErr)}
  }
 }
 var addressSnapshot []byte
 if savedAddressID!="" {
  if expectedAddressSnapshot != nil {
   var snapshotMatches bool
   err=tx.QueryRow(ctx,`
    SELECT jsonb_build_object(
     'id',id,'label',label,'address_line1',address_line1,'address_line2',address_line2,
     'locality',locality,'region',region,'postal_code',postal_code,'country_code',country_code,
     'formatted_address',formatted_address,'latitude',latitude,'longitude',longitude
    ) = $6::jsonb,
    jsonb_build_object(
     'id',id,'label',label,'address_line1',address_line1,'address_line2',address_line2,
     'locality',locality,'region',region,'postal_code',postal_code,'country_code',country_code,
     'formatted_address',formatted_address,'latitude',latitude,'longitude',longitude
    )
    FROM customer_addresses
    WHERE id=$1 AND identity_id=$2 AND tenant_id=$3 AND market_code=$4 AND locale=$5
    FOR SHARE
   `,savedAddressID,actor.SubjectID,actor.TenantID,country,marketLocale,string(expectedAddressSnapshot)).Scan(&snapshotMatches,&addressSnapshot)
   if errors.Is(err,pgx.ErrNoRows) { return Order{},false,ErrAddressNotFound }
   if err!=nil { return Order{},false,err }
   if !snapshotMatches { return Order{},false,ErrRecurringFulfillmentContextStale }
  } else {
   err=tx.QueryRow(ctx,`
    SELECT jsonb_build_object(
     'id',id,'label',label,'address_line1',address_line1,'address_line2',address_line2,
     'locality',locality,'region',region,'postal_code',postal_code,'country_code',country_code,
     'formatted_address',formatted_address,'latitude',latitude,'longitude',longitude
    )
    FROM customer_addresses
    WHERE id=$1 AND identity_id=$2 AND tenant_id=$3 AND market_code=$4 AND locale=$5
    FOR SHARE
   `,savedAddressID,actor.SubjectID,actor.TenantID,country,marketLocale).Scan(&addressSnapshot)
   if errors.Is(err,pgx.ErrNoRows) { return Order{},false,ErrAddressNotFound }
   if err!=nil { return Order{},false,err }
  }
 }
	id,err:=newID()
	if err!=nil { return Order{},false,err }
	var createdID string
	if growthOccurrenceID == "" {
		err = tx.QueryRow(ctx,`
			INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,price_version_id,
				scheduled_at,country_code,region_code,city_code,area_code,tenant_id,referral_token_fingerprint,
				saved_address_id,order_address_snapshot,order_address_snapshot_at)
			VALUES($1,$2,$3,$4,$5,'requested',$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''),$15::jsonb,
				CASE WHEN $14='' THEN NULL ELSE now() END)
			ON CONFLICT(customer_id,idempotency_key) DO NOTHING
			RETURNING id
		`,id,actor.SubjectID,idempotencyKey,version.AmountMinor,version.Currency,version.ID,
			scheduledAt,country,region,city,area,actor.TenantID,referralFingerprint,savedAddressID,addressSnapshot).Scan(&createdID)
	} else {
		err = tx.QueryRow(ctx,`
			INSERT INTO orders(id,customer_id,idempotency_key,amount_minor,currency,status,price_version_id,
				scheduled_at,country_code,region_code,city_code,area_code,tenant_id,referral_token_fingerprint,saved_address_id,order_address_snapshot,order_address_snapshot_at,
				fulfillment_context_order_id,geography_catalog_version,growth_occurrence_id)
			VALUES($1,$2,$3,$4,$5,'requested',$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''),$15::jsonb,
				CASE WHEN $14='' THEN NULL ELSE now() END,NULLIF($16,''),NULLIF($17,''),NULLIF($18,''))
			ON CONFLICT(customer_id,idempotency_key) DO NOTHING
			RETURNING id
		`,id,actor.SubjectID,idempotencyKey,version.AmountMinor,version.Currency,version.ID,
			scheduledAt,country,region,city,area,actor.TenantID,referralFingerprint,savedAddressID,addressSnapshot,
			contextOrderID,geographyCatalogVersion,growthOccurrenceID).Scan(&createdID)
	}
	if errors.Is(err,pgx.ErrNoRows) {
		var existing Order
		var existingMenuID string
		var existingSavedAddressID *string
		var existingReferralFingerprint []byte
		var existingFormVersionID, existingContextOrderID, existingCatalogVersion, existingGrowthOccurrenceID string
		var existingAddressSnapshot []byte
		err=tx.QueryRow(ctx,`
			SELECT o.id,o.customer_id,o.amount_minor,o.currency,o.status,o.price_version_id,v.menu_id,
				o.scheduled_at,o.country_code,o.region_code,o.city_code,o.area_code,o.saved_address_id,o.referral_token_fingerprint,
				COALESCE(a.form_version_id,''),o.order_address_snapshot,
				COALESCE(to_jsonb(o)->>'fulfillment_context_order_id',''),COALESCE(to_jsonb(o)->>'geography_catalog_version',''),COALESCE(to_jsonb(o)->>'growth_occurrence_id','')
			FROM orders o JOIN service_price_versions v ON v.id=o.price_version_id
			LEFT JOIN order_service_form_answers a ON a.order_id=o.id
			WHERE o.customer_id=$1 AND o.idempotency_key=$2 AND o.tenant_id=$3
		`,actor.SubjectID,idempotencyKey,actor.TenantID).Scan(&existing.ID,&existing.CustomerID,&existing.AmountMinor,&existing.Currency,
			&existing.Status,&existing.PriceVersionID,&existingMenuID,&existing.ScheduledAt,&existing.CountryCode,
			&existing.RegionCode,&existing.CityCode,&existing.AreaCode,&existingSavedAddressID,&existingReferralFingerprint,
			&existingFormVersionID,&existingAddressSnapshot,&existingContextOrderID,&existingCatalogVersion,&existingGrowthOccurrenceID)
		if errors.Is(err,pgx.ErrNoRows) { return Order{},false,ErrOrderIdempotencyConflict }
		if err!=nil { return Order{},false,err }
		if !bytes.Equal(existingReferralFingerprint, referralFingerprint) || !sameScheduledOrder(existing,menuID,scheduledAt,country,region,city,area,existingMenuID) || !samePinnedPriceVersion(existing,pinnedPriceVersionID) || !sameSavedAddressID(existingSavedAddressID,savedAddressID) ||
			(pinFormVersion && existingFormVersionID != pinnedFormVersionID) ||
			(expectedAddressSnapshot != nil && !bytes.Equal(existingAddressSnapshot, expectedAddressSnapshot)) ||
			existingContextOrderID != contextOrderID || existingCatalogVersion != geographyCatalogVersion || existingGrowthOccurrenceID != growthOccurrenceID {
			return Order{},false,ErrOrderIdempotencyConflict
		}
		return existing,false,nil
	}
	if err!=nil { return Order{},false,err }
 if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,id,OrderLifecycleRequested,OrderLifecycleRequested,"order_created");err!=nil { return Order{},false,err }
 if formID!="" {
  if _,err=tx.Exec(ctx,`INSERT INTO order_service_form_answers(order_id,form_version_id,answers,submitted_by) VALUES($1,$2,$3::jsonb,$4)`,id,formID,canonicalAnswers,actor.SubjectID);err!=nil{return Order{},false,err}
 }

	// Booking creation does not represent a payment authorization or funds hold.
	// Financial postings are created only by an explicit payment workflow.
	regionalDimensions,regionalDimensionsStatus:=scheduledOrderRegionalEventDimensions(GeographyCatalogDirectory(),country,region,city,area)
	eventData:=map[string]any{
		"order_id":id,
		"status":"requested",
		"price_version_id":version.ID,
		"scheduled_at":scheduledAt,
		// Never publish order location text as geography codes. Include the
		// dimensions only after the market catalog verifies the full hierarchy.
		"regional_dimensions_status":regionalDimensionsStatus,
	}
	for key,value:=range regionalDimensions { eventData[key]=value }
	if formID!="" { eventData["service_form_version_id"]=formID }
	payload,err:=json.Marshal(eventData)
	if err!=nil { return Order{},false,err }
	eventID,err:=newID()
	if err!=nil { return Order{},false,err }
	if _,err=outbox.AppendDomainEvent(ctx,tx,outbox.DomainEvent{
		ID:eventID,
		Type:"order.created",
		Version:1,
		OccurredAt:now,
		TenantID:actor.TenantID,
		Aggregate:outbox.EventAggregate{Type:"order",ID:id},
		Metadata:map[string]string{"market_code":country,"traffic_class":marketTrafficClass},
		Data:payload,
	});err!=nil {
		return Order{},false,err
	}
	return Order{ID:id,CustomerID:actor.SubjectID,AmountMinor:version.AmountMinor,Currency:version.Currency,
		Status:"requested",PriceVersionID:&version.ID,ScheduledAt:&scheduledAt,
		CountryCode:&country,RegionCode:&region,CityCode:&city,AreaCode:&area},true,nil

}

// CreateScheduledOrderForSubscriptionOccurrence serializes the active-subscription
// check with order creation by holding the Pricing subscription row lock until
// the order and outbox event commit. Existing idempotent orders remain replayable
// after pause/cancel; a new occurrence cannot be created after the transition.
func (s *Store) CreateScheduledOrderForSubscriptionOccurrence(ctx context.Context, actor Actor, subscriptionID, idempotencyKey string,
 scheduledAt time.Time, region, city, area, savedAddressID string, answersJSON []byte) (Order, bool, error) {
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID == "" {
		return Order{}, false, ErrInvalidOrderRequest
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Order{}, false, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return Order{}, false, err
	}
	subscription, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, actor.TenantID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, false, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return Order{}, false, err
	}
	if subscription.CustomerIdentityID != actor.SubjectID {
		return Order{}, false, ErrForbidden
	}
	pkg, err := loadServicePackageTx(ctx, tx, subscription.PackageID)
	if err != nil {
		return Order{}, false, err
	}
	order, created, err := s.createScheduledOrderWithTx(ctx, tx, actor, idempotencyKey,
		pkg.PriceMenuID, subscription.PriceVersionID, scheduledAt, pkg.MarketCode,
		region, city, area, savedAddressID, answersJSON, subscription.State == "active", nil, "", false, nil, "", "", "")
	if err != nil {
		return Order{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Order{}, false, err
	}
	return order, created, nil
}

func samePinnedPriceVersion(existing Order, pinnedPriceVersionID string) bool {
	if pinnedPriceVersionID == "" {
		return true
	}
	return existing.PriceVersionID != nil && *existing.PriceVersionID == pinnedPriceVersionID
}

// canonicalFormAnswers normalizes JSON key ordering for semantic idempotency.
func canonicalFormAnswers(raw []byte)([]byte,error){
 if len(raw)==0{return nil,nil};var value any;dec:=json.NewDecoder(strings.NewReader(string(raw)));dec.UseNumber();if err:=dec.Decode(&value);err!=nil{return nil,err};if err:=dec.Decode(new(any));!errors.Is(err,io.EOF){return nil,errors.New("trailing JSON")};return json.Marshal(value)
}
func sameFormAnswers(stored *string,submitted []byte)bool{if stored==nil{return len(submitted)==0};storedCanonical,storedErr:=canonicalFormAnswers([]byte(*stored));submittedCanonical,submittedErr:=canonicalFormAnswers(submitted);return storedErr==nil&&submittedErr==nil&&bytes.Equal(submittedCanonical,storedCanonical)}

func sameSavedAddressID(stored *string, submitted string) bool {
 if submitted=="" { return stored==nil || *stored=="" }
 return stored!=nil && *stored==submitted
}
