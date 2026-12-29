package marketplace

import (
    "context"
    "encoding/json"
    "errors"
    "io"
    "net/http"
    "strconv"
    "strings"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/analytics"
    "github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

type PublicCatalogItem struct {
    CategoryID string `json:"category_id"`
    ParentID *string `json:"parent_id,omitempty"`
    CategorySlug string `json:"category_slug"`
    CategoryName string `json:"category_name"`
    MenuID string `json:"menu_id"`
    ServiceCode string `json:"service_code"`
    AmountMinor int64 `json:"amount_minor"`
    Currency string `json:"currency"`
}

type ProfessionalOrder struct {
    ID string `json:"id"`
    AmountMinor int64 `json:"amount_minor"`
    Currency string `json:"currency"`
    Status string `json:"status"`
    ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
    CountryCode *string `json:"country_code,omitempty"`
    RegionCode *string `json:"region_code,omitempty"`
    CityCode *string `json:"city_code,omitempty"`
    AreaCode *string `json:"area_code,omitempty"`
    AssignmentID *string `json:"assignment_id,omitempty"`
    OfferID *string `json:"offer_id,omitempty"`
}

type OperatorProvider struct {
    ID string `json:"id"`
    IdentityID string `json:"identity_id"`
    DisplayName string `json:"display_name"`
    Active bool `json:"active"`
    VerifiedAt *time.Time `json:"verified_at,omitempty"`
    CategoryID *string `json:"category_id,omitempty"`
    SkillVerifiedAt *time.Time `json:"skill_verified_at,omitempty"`
}

type OperatorOrder struct {
    ID string `json:"id"`
    CustomerID string `json:"customer_id"`
    AmountMinor int64 `json:"amount_minor"`
    Currency string `json:"currency"`
    Status string `json:"status"`
    ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
    CountryCode *string `json:"country_code,omitempty"`
    RegionCode *string `json:"region_code,omitempty"`
    CityCode *string `json:"city_code,omitempty"`
    AreaCode *string `json:"area_code,omitempty"`
    AssignedProviderID *string `json:"assigned_provider_id,omitempty"`
    CreatedAt time.Time `json:"created_at"`
    UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) ListPublicCatalog(ctx context.Context, marketCode string) ([]PublicCatalogItem, error) {
    if _, err := s.GetMarket(ctx, marketCode); err != nil {
        return nil, err
    }
    rows, err := s.DB.Query(ctx, `
        SELECT c.id,c.parent_id,c.slug,COALESCE(t.display_name,c.display_name),
            m.id,m.service_code,v.amount_minor,v.currency
        FROM service_categories c
        JOIN market_category_visibility visibility
          ON visibility.category_id=c.id AND visibility.market_code=$1 AND visibility.visible=true
        LEFT JOIN category_translations t
          ON t.category_id=c.id AND t.market_code=$1
         AND t.locale=(SELECT default_locale FROM markets WHERE code=$1 AND enabled=true)
        JOIN service_price_menus m ON m.category_id=c.id
        JOIN service_price_versions v ON v.id=m.active_version_id
        JOIN markets market ON market.code=$1 AND market.enabled=true AND market.currency=v.currency
        WHERE c.enabled=true
        ORDER BY c.slug,m.service_code
    `, strings.ToUpper(strings.TrimSpace(marketCode)))
    if err != nil {
        return nil, err
    }
    defer rows.Close()
    items := make([]PublicCatalogItem, 0)
    for rows.Next() {
        var item PublicCatalogItem
        if err = rows.Scan(&item.CategoryID,&item.ParentID,&item.CategorySlug,&item.CategoryName,
            &item.MenuID,&item.ServiceCode,&item.AmountMinor,&item.Currency); err != nil {
            return nil, err
        }
        items = append(items, item)
    }
    if err = rows.Err(); err != nil {
        return nil, err
    }
    return items, nil
}

func (s *Store) ListProfessionalOffers(ctx context.Context, actor Actor) ([]DispatchOffer, error) {
    if actor.Role != RoleProfessional || actor.SubjectID == "" || actor.TenantID == "" {
        return nil, ErrForbidden
    }
    rows, err := s.DB.Query(ctx, `
        SELECT off.id,off.round_id,off.order_id,off.provider_id,off.start_at,off.end_at,
            off.timezone,off.status,off.expires_at,off.created_at
        FROM dispatch_offers off
        JOIN provider_profiles p ON p.id=off.provider_id
        JOIN identity_memberships im ON im.identity_id=p.identity_id AND im.tenant_id=p.tenant_id
          AND im.role='professional' AND im.status='active'
        WHERE p.identity_id=$1 AND p.tenant_id=$2
          AND off.status='offered' AND off.expires_at>now()
        ORDER BY off.expires_at,off.created_at
        LIMIT 50
    `, actor.SubjectID, actor.TenantID)
    if err != nil {
        return nil, err
    }
    defer rows.Close()
    offers := make([]DispatchOffer, 0)
    for rows.Next() {
        var offer DispatchOffer
        if err = rows.Scan(&offer.ID,&offer.RoundID,&offer.OrderID,&offer.ProviderID,&offer.StartAt,
            &offer.EndAt,&offer.Timezone,&offer.Status,&offer.ExpiresAt,&offer.CreatedAt); err != nil {
            return nil, err
        }
        offers = append(offers, offer)
    }
    if err = rows.Err(); err != nil {
        return nil, err
    }
    return offers, nil
}

func (s *Store) ListOperatorOrders(ctx context.Context, actor Actor, marketCode string) ([]OperatorOrder, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return nil, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOrderRead); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT id,customer_id,amount_minor,currency,status,scheduled_at,country_code,
			region_code,city_code,area_code,assigned_provider_id,created_at,updated_at
		FROM orders
		WHERE tenant_id=$1 AND country_code=$2
		ORDER BY created_at DESC,id DESC
		LIMIT 100
	`, actor.TenantID, strings.ToUpper(strings.TrimSpace(marketCode)))
	if err != nil {
		return nil, err
	}
	orders := make([]OperatorOrder, 0)
	for rows.Next() {
		var order OperatorOrder
		if err = rows.Scan(&order.ID,&order.CustomerID,&order.AmountMinor,&order.Currency,&order.Status,
			&order.ScheduledAt,&order.CountryCode,&order.RegionCode,&order.CityCode,&order.AreaCode,
			&order.AssignedProviderID,&order.CreatedAt,&order.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		orders = append(orders, order)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return orders, nil
}


func (s *Store) ListProfessionalOrders(ctx context.Context, actor Actor) ([]ProfessionalOrder, error) {
    if actor.Role != RoleProfessional || actor.SubjectID == "" || actor.TenantID == "" {
        return nil, ErrForbidden
    }
    rows, err := s.DB.Query(ctx, `
        SELECT o.id,o.amount_minor,o.currency,o.status,o.scheduled_at,
            o.country_code,o.region_code,o.city_code,o.area_code,
            assignment.id,assignment.offer_id
        FROM orders o
        JOIN provider_profiles p ON p.id=o.assigned_provider_id
        JOIN identity_memberships im ON im.identity_id=p.identity_id AND im.tenant_id=p.tenant_id
          AND im.role='professional' AND im.status='active'
        LEFT JOIN dispatch_assignments assignment
          ON assignment.order_id=o.id
         AND assignment.provider_id=o.assigned_provider_id
        WHERE p.identity_id=$1 AND p.tenant_id=$2
          AND o.tenant_id=p.tenant_id
          AND o.status IN ('accepted','in_progress')
        ORDER BY o.scheduled_at,o.created_at
        LIMIT 100
    `,actor.SubjectID,actor.TenantID)
    if err != nil { return nil,err }
    defer rows.Close()
    orders:=make([]ProfessionalOrder,0)
    for rows.Next() {
        var order ProfessionalOrder
        if err=rows.Scan(&order.ID,&order.AmountMinor,&order.Currency,&order.Status,&order.ScheduledAt,
            &order.CountryCode,&order.RegionCode,&order.CityCode,&order.AreaCode,
            &order.AssignmentID,&order.OfferID);err!=nil {
            return nil,err
        }
        orders=append(orders,order)
    }
    if err=rows.Err();err!=nil { return nil,err }
    return orders,nil
}

func (s *Store) ListOperatorProviders(ctx context.Context, actor Actor) ([]OperatorProvider, error) {
	if actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" {
		return nil, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionProviderVerify); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT p.id,p.identity_id,p.display_name,p.active,p.verified_at,
			ps.category_id,ps.verified_at
		FROM provider_profiles p
		LEFT JOIN provider_skills ps ON ps.provider_id=p.id
		WHERE p.tenant_id=$1
		ORDER BY p.created_at DESC,p.id,ps.category_id
		LIMIT 200
	`, actor.TenantID)
	if err != nil {
		return nil, err
	}
	providers := make([]OperatorProvider, 0)
	for rows.Next() {
		var provider OperatorProvider
		if err = rows.Scan(&provider.ID,&provider.IdentityID,&provider.DisplayName,&provider.Active,
			&provider.VerifiedAt,&provider.CategoryID,&provider.SkillVerifiedAt); err != nil {
			rows.Close()
			return nil, err
		}
		providers = append(providers, provider)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return providers, nil
}


func (s *Store) TransitionOrderAsActor(ctx context.Context, actor Actor, orderID, target string) (Order, error) {
    tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
    if err != nil {
        return Order{}, err
    }
    defer tx.Rollback(ctx)

    var current Order
    var assignedProviderID *string
    var orderTenantID *string
    var internalState string
    err = tx.QueryRow(ctx, `
        SELECT id,customer_id,amount_minor,currency,status,price_version_id,scheduled_at,
            country_code,region_code,city_code,area_code,assigned_provider_id,tenant_id,internal_state
        FROM orders WHERE id=$1 FOR UPDATE
    `, orderID).Scan(&current.ID,&current.CustomerID,&current.AmountMinor,&current.Currency,
        &current.Status,&current.PriceVersionID,&current.ScheduledAt,&current.CountryCode,
        &current.RegionCode,&current.CityCode,&current.AreaCode,&assignedProviderID,&orderTenantID,&internalState)
    if errors.Is(err, pgx.ErrNoRows) {
        return Order{}, ErrOrderNotFound
    }
    if err != nil {
        return Order{}, err
    }

    switch actor.Role {
    case RoleCustomer:
        if orderTenantID == nil || Authorize(actor, Resource{TenantID:*orderTenantID,OwnerID:current.CustomerID}, ActionOrderCancel) != nil {
            return Order{}, ErrForbidden
        }
        // Cancellation has a separate policy/idempotency workflow. Never allow
        // the generic state-transition endpoint to bypass its fee/refund rules.
        if target == "cancelled" {
            return Order{}, ErrInvalidTransition
        }
        return Order{}, ErrForbidden
    case RoleProfessional:
        if assignedProviderID == nil {
            return Order{}, ErrForbidden
        }
        var identityID, tenantID string
        err = tx.QueryRow(ctx, `SELECT identity_id,tenant_id FROM provider_profiles WHERE id=$1`,
            *assignedProviderID).Scan(&identityID,&tenantID)
        if err != nil || orderTenantID == nil || tenantID != *orderTenantID || tenantID != actor.TenantID {
            return Order{}, ErrForbidden
        }
        if err=authorizeMembershipTx(ctx,tx,actor,RoleProfessional);err!=nil { return Order{},ErrForbidden }
        action := ActionOrderStart
        if target == "completed" {
            action = ActionOrderComplete
        } else if target != "in_progress" {
            return Order{}, ErrForbidden
        }
        if Authorize(actor, Resource{TenantID:tenantID,AssignedProfessionalID:identityID}, action) != nil {
            return Order{}, ErrForbidden
        }
    default:
        return Order{}, ErrForbidden
    }

    if current.Status == target {
        if err = tx.Commit(ctx); err != nil {
            return Order{}, err
        }
        return current, nil
    }
    if !CanTransition(current.Status, target) {
        return Order{}, ErrInvalidTransition
    }
    _, err = tx.Exec(ctx, `UPDATE orders SET status=$2,updated_at=now() WHERE id=$1`, orderID, target)
    if err != nil {
        return Order{}, err
    }
    lifecycleTarget:=OrderLifecycleInProgress
    lifecycleReason:="professional_started"
    if target=="completed" { lifecycleTarget=OrderLifecycleCompletedByPro; lifecycleReason="professional_completed" }
    if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,orderID,OrderLifecycleState(internalState),lifecycleTarget,lifecycleReason);err!=nil { return Order{},err }
    if orderTenantID == nil || strings.TrimSpace(*orderTenantID) == "" {
        return Order{}, ErrForbidden
    }
    payload, marshalErr := json.Marshal(map[string]string{"order_id":orderID,"from":current.Status,"to":target})
    if marshalErr != nil {
        return Order{}, marshalErr
    }
    eventID, err := newID()
    if err != nil {
        return Order{}, err
    }
    if _, err = outbox.AppendDomainEvent(ctx, tx, outbox.DomainEvent{
        ID:eventID, Type:"order.state_changed", Version:1, OccurredAt:time.Now().UTC(),
        TenantID:*orderTenantID, Aggregate:outbox.EventAggregate{Type:"order",ID:orderID}, Data:payload,
    }); err != nil {
        return Order{}, err
    }
    current.Status = target
    if err = tx.Commit(ctx); err != nil {
        return Order{}, err
    }
    return current, nil
}

func (h *Handler) actorForRole(r *http.Request, role Role) (Actor, error) {
    principal, err := h.principal(r)
    if err != nil {
        return Actor{}, err
    }
    if h.TestMode {
        if h.TestModeRole != "" && h.TestModeRole != role {
            return Actor{}, ErrForbidden
        }
        return Actor{SubjectID:principal.IdentityID,TenantID:h.DefaultTenantID,Role:role}, nil
    }
    return h.Store.ResolveActor(r.Context(), principal.IdentityID, h.DefaultTenantID, role)
}

func (h *Handler) serveMVP(w http.ResponseWriter, r *http.Request) bool {
    if h.TestMode {
        return false
    }
    if h.serveOperatorAdminRoutes(w, r) {
        return true
    }
    path := r.URL.Path
    switch {
    case r.Method == http.MethodPost && path == "/v1/growth/referrals/tokens":
        h.createReferralToken(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/growth/referrals/validate":
        h.validateReferralToken(w,r); return true
    case r.Method == http.MethodDelete && strings.HasPrefix(path,"/v1/growth/referrals/tokens/"):
        h.disableReferralToken(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/organization-invitations":
        h.organizationInvitationList(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/incidents":
        h.createIncidentReport(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/incidents/"):
        h.getIncidentReport(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/organizations":
        h.organizationCreate(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/organizations":
        h.organizationList(w,r); return true
    case strings.HasPrefix(path,"/v1/organizations/") && strings.Contains(path,"/properties/"):
        parts:=strings.Split(strings.Trim(path,"/"),"/")
        if len(parts)<5 || parts[0]!="v1" || parts[1]!="organizations" || parts[2]=="" || len(parts[2])>200 {
            writeError(w,http.StatusNotFound,"not found"); return true
        }
        if h.organizationPropertyManagementRoutes(w,r,parts[2]) { return true }
    case strings.HasPrefix(path,"/v1/organizations/") && isOrganizationRootPath(path) && (r.Method==http.MethodPatch || r.Method==http.MethodDelete):
        parts:=strings.Split(strings.Trim(path,"/"),"/")
        if len(parts)!=3 || parts[0]!="v1" || parts[1]!="organizations" || parts[2]=="" || len(parts[2])>200 {
            writeError(w,http.StatusNotFound,"not found"); return true
        }
        if h.organizationManagementRoutes(w,r,parts[2]) { return true }
    case strings.HasPrefix(path,"/v1/organizations/") && (strings.Contains(path,"/memberships/") || strings.HasSuffix(path,"/invitations/accept")):
        parts:=strings.Split(strings.Trim(path,"/"),"/")
        if len(parts)<5 || parts[0]!="v1" || parts[1]!="organizations" || parts[2]=="" {
            writeError(w,http.StatusNotFound,"not found"); return true
        }
        if h.organizationMembershipRoutes(w,r,parts[2]) { return true }
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/organizations/") && strings.HasSuffix(path,"/properties"):
        organizationID,ok:=parseOrganizationPath(path)
        if !ok { writeError(w,http.StatusNotFound,"not found"); return true }
        h.organizationPropertyCreate(w,r,organizationID); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/organizations/"):
        organizationID,ok:=parseOrganizationPath(path)
        if !ok { writeError(w,http.StatusNotFound,"not found"); return true }
        if strings.HasSuffix(path,"/properties") { h.organizationProperties(w,r,organizationID) } else { h.organizationGet(w,r,organizationID) }
        return true
    case r.Method == http.MethodPost && path == "/v1/operator/service-forms":
        h.createServiceFormDraft(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/operator/service-forms/") && strings.HasSuffix(path,"/publish"):
        h.publishServiceFormVersion(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/catalog/service-forms":
        h.getPublishedServiceForm(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/markets/") && strings.HasSuffix(path,"/geography"):
        parts:=strings.Split(strings.Trim(path,"/"),"/")
        if len(parts)!=4 || parts[0]!="v1" || parts[1]!="markets" || parts[2]=="" || parts[3]!="geography" {
            writeError(w,http.StatusNotFound,"not found"); return true
        }
        h.marketGeography(w,r,parts[2]); return true
    case r.Method == http.MethodGet && path == "/v1/catalog":
        h.publicCatalog(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/operator/pricing/menus":
        h.operatorPriceMenus(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/operator/pricing/menus/") && strings.HasSuffix(path,"/publish"):
        h.publishOperatorPriceVersion(w,r); return true
    case path == professionalInvoiceRequestPath || path == professionalInvoicesPath || strings.HasPrefix(path,professionalInvoicesPath+"/"):
        h.serveProfessionalInvoices(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/professional/orders/") && strings.HasSuffix(path,"/quotes"):
        h.createOrderQuote(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/professional/orders/") && strings.HasSuffix(path,"/quotes"):
        h.listOrderQuotes(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/orders/") && strings.HasSuffix(path,"/quotes"):
        h.listOrderQuotes(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/orders/") &&
        strings.Contains(path,"/quotes/") && (strings.HasSuffix(path,"/approve") || strings.HasSuffix(path,"/reject")):
        h.decideOrderQuote(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/professional/orders/") &&
        strings.Contains(path,"/quotes/") && strings.HasSuffix(path,"/accept"):
        h.acceptOrderQuote(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/professional/orders/") &&
        strings.Contains(path,"/quotes/") && strings.HasSuffix(path,"/variations"):
        h.proposeOrderQuoteVariation(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/professional/orders/") &&
        strings.HasSuffix(path,"/variations"):
        h.listOrderQuoteVariations(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/orders":
        h.createScheduledOrder(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/orders":
        h.orderHistory(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/orders/") && strings.HasSuffix(path,"/reorder"):
        h.reorderScheduledOrder(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/orders/") && strings.HasSuffix(path,"/completion-approval"):
        h.approveOrderCompletion(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/orders/") && strings.HasSuffix(path,"/variations"):
        h.listOrderQuoteVariations(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/orders/") &&
        strings.Contains(path,"/variations/") &&
        (strings.HasSuffix(path,"/approve") || strings.HasSuffix(path,"/reject")):
        h.decideOrderQuoteVariation(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/orders/") && strings.HasSuffix(path,"/address"):
        h.orderAddressSnapshot(w,r,RoleCustomer); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/professional/orders/") && strings.HasSuffix(path,"/address"):
        h.orderAddressSnapshot(w,r,RoleProfessional); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/orders/"):
        h.orderTimeline(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/orders/") && strings.HasSuffix(path,"/cancel"):
        h.cancelOrder(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/professional/service-areas":
        h.professionalServiceAreas(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/professional/service-areas":
        h.createProfessionalServiceArea(w,r); return true
    case (r.Method == http.MethodPatch || r.Method == http.MethodDelete) && strings.HasPrefix(path,"/v1/professional/service-areas/"):
        id,ok := parseProfessionalServiceAreaPath(path)
        if !ok { writeError(w,http.StatusNotFound,"not found"); return true }
        if r.Method == http.MethodPatch { h.updateProfessionalServiceArea(w,r,id) } else { h.deleteProfessionalServiceArea(w,r,id) }
        return true
    case r.Method == http.MethodGet && path == "/v1/professional/markets":
        h.professionalMarkets(w,r); return true
    case (r.Method == http.MethodPut || r.Method == http.MethodDelete) && strings.HasPrefix(path,"/v1/professional/markets/"):
        marketCode := strings.TrimPrefix(path,"/v1/professional/markets/")
        if marketCode == "" || strings.Contains(marketCode,"/") {
            writeError(w,http.StatusNotFound,"not found"); return true
        }
        if r.Method == http.MethodPut {
            h.putProfessionalMarket(w,r,marketCode)
        } else {
            h.deleteProfessionalMarket(w,r,marketCode)
        }
        return true
    case (r.Method == http.MethodGet || r.Method == http.MethodPut || r.Method == http.MethodDelete) && path == "/v1/professional/availability":
        h.professionalAvailability(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/professional/profile":
        h.professionalProfile(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/professional/profile":
        h.registerProfessional(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/professional/orders":
        h.professionalOrders(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/professional/profile/qualification":
        h.professionalQualification(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/professional/offers":
        h.professionalOffers(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/professional/offers/"):
        h.respondToOffer(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/professional/orders/") && strings.HasSuffix(path,"/transition"):
        h.professionalTransition(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/operator/incidents":
        h.operatorIncidents(w,r); return true
    case r.Method == http.MethodGet && strings.HasPrefix(path,"/v1/operator/incidents/"):
        h.operatorIncidents(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/operator/incidents/") && strings.HasSuffix(path,"/transition"):
        h.operatorIncidents(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/operator/permissions":
        h.operatorPermissions(w,r); return true
    case r.Method == http.MethodPost && path == "/v1/operator/permissions/grants":
        h.operatorPermissions(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/operator/permissions/grants/") && strings.HasSuffix(path,"/revoke"):
        h.operatorPermissions(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/operator/analytics/summary":
        h.operatorAnalyticsSummary(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/operator/orders":
        h.operatorOrders(w,r); return true
    case r.Method == http.MethodGet && path == "/v1/operator/providers":
        h.operatorProviders(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/operator/orders/") && strings.HasSuffix(path,"/dispatch"):
        h.dispatchOrder(w,r); return true
    case r.Method == http.MethodPost && strings.HasPrefix(path,"/v1/operator/providers/") && strings.HasSuffix(path,"/verify"):
        h.verifyProvider(w,r); return true
    }
    return false
}


func (h *Handler) platformOperatorForRequest(r *http.Request)(Actor,error){
 principal,err:=h.principal(r);if err!=nil{return Actor{},err}
 if h.TestMode {
		if h.TestModeRole != "" && h.TestModeRole != RoleOperator {
			return Actor{}, ErrForbidden
		}
		return Actor{SubjectID: principal.IdentityID, TenantID: platformTenantID, Role: RoleOperator}, nil
	}
 return h.Store.ResolveActor(r.Context(),principal.IdentityID,platformTenantID,RoleOperator)
}
func (h *Handler) createServiceFormDraft(w http.ResponseWriter,r *http.Request){
 actor,err:=h.platformOperatorForRequest(r);if err!=nil{writeError(w,http.StatusForbidden,"platform operator membership is required");return}
 var in struct{MenuID string `json:"menu_id"`;MarketCode string `json:"market_code"`;Locale string `json:"locale"`;Schema json.RawMessage `json:"schema"`}
 dec:=json.NewDecoder(r.Body);dec.DisallowUnknownFields()
 if dec.Decode(&in)!=nil||len(in.Schema)==0{writeError(w,http.StatusBadRequest,"invalid service form payload");return}
 if dec.Decode(new(any))!=io.EOF{writeError(w,http.StatusBadRequest,"invalid service form payload");return}
 form,err:=h.Store.CreateServiceFormDraft(r.Context(),actor,in.MenuID,in.MarketCode,in.Locale,in.Schema)
 if err!=nil{status:=http.StatusUnprocessableEntity;if errors.Is(err,ErrForbidden){status=http.StatusForbidden};if errors.Is(err,ErrPriceMenuNotFound){status=http.StatusNotFound};if errors.Is(err,ErrMarketUnavailable){status=http.StatusUnprocessableEntity};writeError(w,status,err.Error());return}
 writeJSON(w,http.StatusCreated,map[string]any{"form":form})
}
func (h *Handler) publishServiceFormVersion(w http.ResponseWriter,r *http.Request){
 actor,err:=h.platformOperatorForRequest(r);if err!=nil{writeError(w,http.StatusForbidden,"platform operator membership is required");return}
 parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
 if len(parts)!=5||parts[0]!="v1"||parts[1]!="operator"||parts[2]!="service-forms"||parts[3]==""||parts[4]!="publish"{writeError(w,http.StatusNotFound,"not found");return}
 form,err:=h.Store.PublishServiceFormVersion(r.Context(),actor,parts[3])
 if err!=nil{status:=http.StatusUnprocessableEntity;if errors.Is(err,ErrForbidden){status=http.StatusForbidden};if errors.Is(err,ErrServiceFormNotFound){status=http.StatusNotFound};writeError(w,status,err.Error());return}
 writeJSON(w,http.StatusOK,map[string]any{"form":form})
}
func (h *Handler) getPublishedServiceForm(w http.ResponseWriter,r *http.Request){
 menuID:=strings.TrimSpace(r.URL.Query().Get("menu_id"));marketCode:=strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("market")));if marketCode==""{marketCode=h.DefaultMarketCode}
 if menuID==""{writeError(w,http.StatusBadRequest,"menu_id is required");return}
 market,err:=h.Store.GetMarket(r.Context(),marketCode);if err!=nil{writeError(w,http.StatusNotFound,"market not found");return}
 locale:=strings.TrimSpace(r.URL.Query().Get("locale"));if locale==""{locale=market.DefaultLocale}
 form,err:=h.Store.GetPublishedServiceForm(r.Context(),menuID,marketCode,locale)
 if err!=nil{if errors.Is(err,ErrServiceFormNotFound){writeError(w,http.StatusNotFound,"published service form not found")}else{writeError(w,http.StatusInternalServerError,"could not load service form")};return}
 writeJSON(w,http.StatusOK,map[string]any{"form":publicServiceForm(form)})
}

func (h *Handler) publicCatalog(w http.ResponseWriter, r *http.Request) {
    market, err := h.Store.GetMarket(r.Context(),h.DefaultMarketCode)
    if err != nil {
        writeError(w,http.StatusServiceUnavailable,"market is unavailable")
        return
    }
    items, err := h.Store.ListPublicCatalog(r.Context(),h.DefaultMarketCode)
    if err != nil {
        writeError(w,http.StatusServiceUnavailable,"catalog is unavailable")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{
        "market":market.Code,"currency":market.Currency,"timezone":market.Timezone,
        "locale":market.DefaultLocale,"items":items,
    })
}

func (h *Handler) operatorPriceMenus(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Cache-Control","private, no-store")
    if _, err := h.platformOperatorForRequest(r); err != nil {
        writeError(w,http.StatusForbidden,"platform catalog operator membership is required")
        return
    }
    market, err := h.Store.GetMarket(r.Context(),h.DefaultMarketCode)
    if err != nil {
        writeError(w,http.StatusServiceUnavailable,"configured market is unavailable")
        return
    }
    items, err := h.Store.ListPublicCatalog(r.Context(),h.DefaultMarketCode)
    if err != nil {
        writeError(w,http.StatusServiceUnavailable,"market pricing catalog is unavailable")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"market":market.Code,"currency":market.Currency,"items":items})
}

func (h *Handler) publishOperatorPriceVersion(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Cache-Control","private, no-store")
    actor, err := h.platformOperatorForRequest(r)
    if err != nil {
        writeError(w,http.StatusForbidden,"platform catalog operator membership is required")
        return
    }
    parts := strings.Split(strings.Trim(r.URL.Path,"/"),"/")
    if len(parts) != 6 || parts[0] != "v1" || parts[1] != "operator" || parts[2] != "pricing" ||
        parts[3] != "menus" || parts[4] == "" || parts[5] != "publish" {
        writeError(w,http.StatusNotFound,"not found")
        return
    }
    var in struct {
        AmountMinor int64 `json:"amount_minor"`
        Currency string `json:"currency"`
        ExpectedActiveVersionID json.RawMessage `json:"expected_active_version_id"`
    }
    decoder := json.NewDecoder(r.Body)
    decoder.DisallowUnknownFields()
    if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF || len(in.ExpectedActiveVersionID) == 0 {
        writeError(w,http.StatusBadRequest,"amount_minor, currency and expected_active_version_id are required")
        return
    }
    var expected *string
    if string(in.ExpectedActiveVersionID) != "null" {
        var value string
        if json.Unmarshal(in.ExpectedActiveVersionID,&value) != nil || strings.TrimSpace(value) == "" {
            writeError(w,http.StatusBadRequest,"expected_active_version_id must be a version ID or null")
            return
        }
        expected = &value
    }
    version, created, err := h.Store.PublishMarketPriceVersion(
        r.Context(),actor,h.DefaultMarketCode,parts[4],r.Header.Get("Idempotency-Key"),
        expected,in.AmountMinor,in.Currency,
    )
    if err != nil {
        status := http.StatusUnprocessableEntity
        if errors.Is(err,ErrForbidden) { status = http.StatusForbidden }
        if errors.Is(err,ErrPriceMenuNotFound) { status = http.StatusNotFound }
        if errors.Is(err,ErrPricePublishConflict) || errors.Is(err,ErrPricePublishIdempotencyConflict) { status = http.StatusConflict }
        if errors.Is(err,ErrInvalidPricePublishInput) { status = http.StatusBadRequest }
        if errors.Is(err,ErrMarketUnavailable) || errors.Is(err,ErrPriceUnavailable) { status = http.StatusUnprocessableEntity }
        writeError(w,status,err.Error())
        return
    }
    code := http.StatusOK
    if created { code = http.StatusCreated }
    writeJSON(w,code,map[string]any{"version":version,"created":created})
}

func (h *Handler) createScheduledOrder(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleCustomer)
    if err != nil {
        writeError(w,http.StatusForbidden,"customer membership is required")
        return
    }
    var in struct {
        MenuID string `json:"menu_id"`
        ScheduledAt time.Time `json:"scheduled_at"`
        CountryCode string `json:"country_code"`
        RegionCode string `json:"region_code"`
        CityCode string `json:"city_code"`
        AreaCode string `json:"area_code"`
        Answers json.RawMessage `json:"answers"`
        SavedAddressID string `json:"saved_address_id"`
        ReferralToken string `json:"referral_token"`
    }
    if json.NewDecoder(r.Body).Decode(&in) != nil {
        writeError(w,http.StatusBadRequest,"invalid JSON")
        return
    }
    if strings.ToUpper(strings.TrimSpace(in.CountryCode)) != h.DefaultMarketCode {
        writeError(w,http.StatusUnprocessableEntity,"orders are limited to the configured launch market")
        return
    }
    order, created, err := h.Store.CreateScheduledOrderWithReferral(r.Context(),actor,r.Header.Get("Idempotency-Key"),
        in.MenuID,in.ScheduledAt,in.CountryCode,in.RegionCode,in.CityCode,in.AreaCode,in.SavedAddressID,in.Answers,in.ReferralToken,h.Referrals)
    if err != nil {
        status := http.StatusUnprocessableEntity
        if errors.Is(err,ErrForbidden) { status=http.StatusForbidden }
        if errors.Is(err,ErrOrderIdempotencyConflict) || errors.Is(err,ErrReferralNotEligible) { status=http.StatusConflict }
        if errors.Is(err,ErrReferralServiceUnavailable) { status=http.StatusServiceUnavailable }
        if errors.Is(err,ErrPriceMenuNotFound) || errors.Is(err,ErrServiceFormNotFound) || errors.Is(err,ErrAddressNotFound) { status=http.StatusNotFound }
        if errors.Is(err,ErrServiceFormAnswersRequired) || errors.Is(err,ErrServiceFormAnswersInvalid) { status=http.StatusUnprocessableEntity }
        writeError(w,status,err.Error())
        return
    }
    code := http.StatusOK
    if created { code=http.StatusCreated }
    writeJSON(w,code,map[string]any{"order":order,"created":created})
}

func (h *Handler) orderHistory(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleCustomer)
    if err != nil {
        writeError(w,http.StatusForbidden,"customer membership is required")
        return
    }
    limit := 20
    if raw := r.URL.Query().Get("limit"); raw != "" {
        parsed, parseErr := strconv.Atoi(raw)
        if parseErr != nil {
            writeError(w,http.StatusBadRequest,"invalid limit")
            return
        }
        limit = parsed
    }
    page, err := h.Store.ListOrderHistory(r.Context(),actor,limit,nil)
    if err != nil {
        writeError(w,http.StatusInternalServerError,"could not load order history")
        return
    }
    w.Header().Set("Cache-Control","public, max-age=60")
    writeJSON(w,http.StatusOK,page)
}

func (h *Handler) orderTimeline(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleCustomer)
    if err != nil {
        writeError(w,http.StatusForbidden,"customer membership is required")
        return
    }
    id := strings.TrimPrefix(r.URL.Path,"/v1/orders/")
    if id == "" || strings.Contains(id,"/") {
        writeError(w,http.StatusNotFound,"not found")
        return
    }
    item, err := h.Store.GetOrderTimeline(r.Context(),actor,id)
    if err != nil {
        writeError(w,http.StatusNotFound,"order not found")
        return
    }
    writeJSON(w,http.StatusOK,item)
}

func (h *Handler) reorderScheduledOrder(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r, RoleCustomer)
    if err != nil { writeError(w, http.StatusForbidden, "customer membership is required"); return }
    parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
    if len(parts) != 4 || parts[0] != "v1" || parts[1] != "orders" || parts[2] == "" || parts[3] != "reorder" {
        writeError(w, http.StatusNotFound, "not found"); return
    }
    key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
    if key == "" { writeError(w, http.StatusBadRequest, "Idempotency-Key is required"); return }
    var in struct { ScheduledAt time.Time `json:"scheduled_at"`; Answers json.RawMessage `json:"answers,omitempty"` }
    decoder := json.NewDecoder(r.Body)
    decoder.DisallowUnknownFields()
    if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF {
        writeError(w, http.StatusBadRequest, "invalid reorder payload"); return
    }
    order, created, err := h.Store.ReorderScheduledOrder(r.Context(), actor, parts[2], key, in.ScheduledAt, h.DefaultMarketCode, in.Answers)
    if err != nil {
        status := http.StatusInternalServerError
        if errors.Is(err, ErrForbidden) { status = http.StatusForbidden }
        if errors.Is(err, ErrOrderNotFound) || errors.Is(err, ErrPriceMenuNotFound) { status = http.StatusNotFound }
        if errors.Is(err, ErrOrderIdempotencyConflict) || errors.Is(err, ErrProviderUnavailable) || errors.Is(err, ErrInvalidTransition) { status = http.StatusConflict }
        if errors.Is(err, ErrInvalidOrderRequest) || errors.Is(err, ErrInvalidAvailability) || errors.Is(err, ErrMarketUnavailable) || errors.Is(err, ErrPriceUnavailable) || errors.Is(err, ErrServiceFormAnswersRequired) || errors.Is(err, ErrServiceFormAnswersInvalid) { status = http.StatusUnprocessableEntity }
        writeError(w, status, err.Error()); return
    }
    status := http.StatusOK
    if created { status = http.StatusCreated }
    writeJSON(w, status, map[string]any{"order": order, "created": created})
}
func (h *Handler) approveOrderCompletion(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r, RoleCustomer)
    if err != nil {
        writeError(w, http.StatusForbidden, "customer membership is required")
        return
    }
    parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
    if len(parts) != 4 || parts[0] != "v1" || parts[1] != "orders" || parts[2] == "" || parts[3] != "completion-approval" {
        writeError(w, http.StatusNotFound, "not found")
        return
    }
    approval, created, err := h.Store.ApproveOrderCompletion(r.Context(), actor, parts[2])
    if err != nil {
        status := http.StatusInternalServerError
        if errors.Is(err, ErrForbidden) { status = http.StatusForbidden }
        if errors.Is(err, ErrOrderNotFound) { status = http.StatusNotFound }
        if errors.Is(err, ErrInvalidTransition) { status = http.StatusConflict }
        writeError(w, status, err.Error())
        return
    }
    status := http.StatusOK
    if created { status = http.StatusCreated }
    writeJSON(w, status, map[string]any{"approval": approval, "created": created})
}
func (h *Handler) cancelOrder(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleCustomer)
    if err != nil {
        writeError(w,http.StatusForbidden,"customer membership is required")
        return
    }
    parts := strings.Split(strings.Trim(r.URL.Path,"/"),"/")
    if len(parts) != 4 {
        writeError(w,http.StatusNotFound,"not found")
        return
    }
    if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
        writeError(w,http.StatusBadRequest,"Idempotency-Key is required")
        return
    }
    var in struct { Reason string `json:"reason"` }
    if json.NewDecoder(r.Body).Decode(&in) != nil || strings.TrimSpace(in.Reason) == "" {
        writeError(w,http.StatusBadRequest,"reason is required")
        return
    }
    cancellation, err := h.Store.CancelOrder(r.Context(),actor,parts[2],r.Header.Get("Idempotency-Key"),in.Reason)
    if err != nil {
        status := http.StatusConflict
        if errors.Is(err,ErrForbidden) { status=http.StatusForbidden }
        if errors.Is(err,ErrOrderNotFound) { status=http.StatusNotFound }
        if errors.Is(err,ErrCancellationPolicyUnavailable) { status=http.StatusUnprocessableEntity }
        writeError(w,status,err.Error())
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"cancellation":cancellation,"funds_moved":false})
}

func writeProviderMarketError(w http.ResponseWriter, err error) {
    switch {
    case errors.Is(err,ErrInvalidProviderMarketCode), errors.Is(err,ErrInvalidProviderMarketVersion):
        writeError(w,http.StatusBadRequest,"invalid provider market request")
    case errors.Is(err,ErrProviderMarketPreconditionRequired):
        writeError(w,http.StatusPreconditionRequired,"if-match version is required for an active membership")
    case errors.Is(err,ErrProviderMarketVersionConflict):
        writeError(w,http.StatusConflict,"provider market membership version conflict")
    case errors.Is(err,ErrProviderMarketNotFound), errors.Is(err,ErrProviderNotFound), errors.Is(err,ErrMarketUnavailable):
        writeError(w,http.StatusNotFound,"provider market membership not found")
    case errors.Is(err,ErrForbidden), errors.Is(err,ErrMembershipNotFound):
        writeError(w,http.StatusForbidden,"professional membership is required")
    default:
        writeError(w,http.StatusInternalServerError,"provider market operation failed")
    }
}

func writeProfessionalMarketAuthError(w http.ResponseWriter, err error) {
    if errors.Is(err,ErrSessionInvalid) {
        writeError(w,http.StatusUnauthorized,"authentication is required")
        return
    }
    writeProviderMarketError(w,err)
}

func (h *Handler) professionalMarkets(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Cache-Control","private, no-store")
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeProfessionalMarketAuthError(w,err)
        return
    }
    memberships, err := h.Store.ListProviderMarketMemberships(r.Context(),actor)
    if err != nil {
        writeProviderMarketError(w,err)
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"markets":memberships})
}

func (h *Handler) putProfessionalMarket(w http.ResponseWriter, r *http.Request, marketCode string) {
    w.Header().Set("Cache-Control","private, no-store")
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeProfessionalMarketAuthError(w,err)
        return
    }
    membership, created, err := h.Store.SetProviderMarketMembership(r.Context(),actor,marketCode)
    if err != nil {
        writeProviderMarketError(w,err)
        return
    }
    w.Header().Set("ETag","\""+strconv.Itoa(membership.Version)+"\"")
    status := http.StatusOK
    if created {
        status = http.StatusCreated
    }
    writeJSON(w,status,map[string]any{"market":membership,"created":created})
}

func (h *Handler) deleteProfessionalMarket(w http.ResponseWriter, r *http.Request, marketCode string) {
    w.Header().Set("Cache-Control","private, no-store")
    expectedVersion, err := parseProviderMarketVersion(r.Header.Get("If-Match"))
    if err != nil {
        writeProviderMarketError(w,err)
        return
    }
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeProfessionalMarketAuthError(w,err)
        return
    }
    membership, err := h.Store.DeactivateProviderMarketMembership(r.Context(),actor,marketCode,expectedVersion)
    if err != nil {
        writeProviderMarketError(w,err)
        return
    }
    w.Header().Set("ETag","\""+strconv.Itoa(membership.Version)+"\"")
    writeJSON(w,http.StatusOK,map[string]any{"market":membership})
}

func (h *Handler) professionalProfile(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is required")
        return
    }
    profile, err := h.Store.GetProviderProfileForActor(r.Context(),actor)
    if err != nil {
        writeError(w,http.StatusNotFound,"professional profile not found")
        return
    }
    var qualified bool
    err = h.Store.DB.QueryRow(r.Context(),`
        SELECT
            EXISTS(SELECT 1 FROM provider_skills WHERE provider_id=$1) AND
            EXISTS(
                SELECT 1 FROM provider_service_areas sa
                JOIN provider_market_memberships pm ON pm.provider_id=sa.provider_id AND pm.tenant_id=$2 AND pm.market_code=sa.market_code AND pm.active=true
                JOIN markets m ON m.code=sa.market_code AND m.enabled=true
                WHERE sa.provider_id=$1 AND sa.active=true
            ) AND
            (
                EXISTS(SELECT 1 FROM provider_availability_windows
                       WHERE provider_id=$1 AND window_type='available' AND end_at>now())
                OR EXISTS(
                    SELECT 1 FROM provider_availability_schedules s
                    WHERE s.provider_id=$1 AND s.enabled=true AND (
                        jsonb_array_length(s.weekly_windows)>0 OR EXISTS(
                            SELECT 1 FROM jsonb_array_elements(s.exceptions) e WHERE e->>'type'='available'
                        )
                    )
                )
            )
    `,profile.ID,actor.TenantID).Scan(&qualified)
    if err != nil {
        writeError(w,http.StatusInternalServerError,"could not load professional qualification")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"profile":profile,"qualification_complete":qualified})
}

func (h *Handler) professionalOrders(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is required")
        return
    }
    orders, err := h.Store.ListProfessionalOrders(r.Context(),actor)
    if err != nil {
        writeError(w,http.StatusInternalServerError,"could not load assigned orders")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"orders":orders})
}

func (h *Handler) registerProfessional(w http.ResponseWriter, r *http.Request) {
    principal, err := h.principal(r)
    if err != nil {
        writeError(w,http.StatusUnauthorized,"unauthorized")
        return
    }
    var in struct { DisplayName string `json:"display_name"` }
    if json.NewDecoder(r.Body).Decode(&in) != nil || strings.TrimSpace(in.DisplayName) == "" {
        writeError(w,http.StatusBadRequest,"display_name is required")
        return
    }
    if err = h.Store.EnsureIdentityMembership(r.Context(),principal.IdentityID,h.DefaultTenantID,RoleProfessional); err != nil {
        writeError(w,http.StatusInternalServerError,"could not register professional role")
        return
    }
    actor, err := h.Store.ResolveActor(r.Context(),principal.IdentityID,h.DefaultTenantID,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is unavailable")
        return
    }
    profile, err := h.Store.CreateProviderProfile(r.Context(),actor,in.DisplayName)
    if err != nil {
        writeError(w,http.StatusConflict,"professional profile could not be created")
        return
    }
    writeJSON(w,http.StatusCreated,map[string]any{"profile":profile})
}

func (h *Handler) professionalOffers(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is required")
        return
    }
    offers, err := h.Store.ListProfessionalOffers(r.Context(),actor)
    if err != nil {
        writeError(w,http.StatusInternalServerError,"could not load offers")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"offers":offers})
}

func (h *Handler) respondToOffer(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is required")
        return
    }
    parts := strings.Split(strings.Trim(r.URL.Path,"/"),"/")
    if len(parts) != 5 || (parts[4] != "accept" && parts[4] != "decline") {
        writeError(w,http.StatusNotFound,"not found")
        return
    }
    offerID := parts[3]
    if parts[4] == "accept" {
        assignment, acceptErr := h.Store.AcceptDispatchOffer(r.Context(),actor,offerID)
        if acceptErr != nil {
            status := http.StatusConflict
            if errors.Is(acceptErr,ErrForbidden) { status=http.StatusForbidden }
            writeError(w,status,acceptErr.Error())
            return
        }
        writeJSON(w,http.StatusOK,map[string]any{"assignment":assignment})
        return
    }
    if err = h.Store.DeclineDispatchOffer(r.Context(),actor,offerID); err != nil {
        status := http.StatusConflict
        if errors.Is(err,ErrForbidden) { status=http.StatusForbidden }
        writeError(w,status,err.Error())
        return
    }
    writeJSON(w,http.StatusOK,map[string]string{"status":"declined"})
}

func (h *Handler) professionalTransition(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is required")
        return
    }
    parts := strings.Split(strings.Trim(r.URL.Path,"/"),"/")
    if len(parts) != 5 {
        writeError(w,http.StatusNotFound,"not found")
        return
    }
    var in struct { To string `json:"to"` }
    if json.NewDecoder(r.Body).Decode(&in) != nil {
        writeError(w,http.StatusBadRequest,"invalid JSON")
        return
    }
    order, err := h.Store.TransitionOrderAsActor(r.Context(),actor,parts[3],in.To)
    if err != nil {
        status := http.StatusConflict
        if errors.Is(err,ErrForbidden) { status=http.StatusForbidden }
        if errors.Is(err,ErrOrderNotFound) { status=http.StatusNotFound }
        writeError(w,status,err.Error())
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"order":order})
}

func (h *Handler) operatorOrders(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleOperator)
    if err != nil {
        writeError(w,http.StatusForbidden,"operator membership is required")
        return
    }
    orders, err := h.Store.ListOperatorOrders(r.Context(),actor,h.DefaultMarketCode)
    if err != nil {
        writeError(w,http.StatusInternalServerError,"could not load operational orders")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"orders":orders})
}

func (h *Handler) operatorAnalyticsSummary(w http.ResponseWriter,r *http.Request) {
    actor,err:=h.actorForRole(r,RoleOperator)
    if err!=nil {
        writeError(w,http.StatusForbidden,"operator analytics permission is required")
        return
    }
    query:=r.URL.Query()
    from,fromErr:=time.Parse(time.RFC3339,query.Get("from"))
    to,toErr:=time.Parse(time.RFC3339,query.Get("to"))
    marketCode:=strings.TrimSpace(query.Get("market_code"))
    if fromErr!=nil || toErr!=nil || !to.After(from) || to.Sub(from)>90*24*time.Hour ||
        (marketCode!="" && (len(marketCode)!=2 || marketCode!=strings.ToUpper(marketCode))) {
        writeError(w,http.StatusBadRequest,"from and to must be RFC3339 timestamps in a range up to 90 days; market_code must be uppercase ISO-3166 alpha-2")
        return
    }
    tx,err:=h.Store.DB.BeginTx(r.Context(),pgx.TxOptions{})
    if err!=nil {
        writeError(w,http.StatusInternalServerError,"could not load analytics summary")
        return
    }
    defer tx.Rollback(r.Context())
    if err=authorizeOperatorTx(r.Context(),tx,actor,Resource{TenantID:actor.TenantID},ActionAnalyticsRead);err!=nil {
        writeError(w,http.StatusForbidden,"operator analytics permission is required")
        return
    }
    summary,err:=analytics.QuerySummary(r.Context(),tx,actor.TenantID,analytics.SummaryFilter{
        From:from,To:to,MarketCode:marketCode,
    })
    if err!=nil {
        if errors.Is(err,analytics.ErrInvalidSummaryFilter) {
            writeError(w,http.StatusBadRequest,"invalid analytics summary filter")
            return
        }
        writeError(w,http.StatusInternalServerError,"could not load analytics summary")
        return
    }
    if err=tx.Commit(r.Context());err!=nil {
        writeError(w,http.StatusInternalServerError,"could not load analytics summary")
        return
    }
    w.Header().Set("Cache-Control","private, no-store")
    writeJSON(w,http.StatusOK,summary)
}


func (h *Handler) operatorProviders(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleOperator)
    if err != nil {
        writeError(w,http.StatusForbidden,"operator membership is required")
        return
    }
    providers, err := h.Store.ListOperatorProviders(r.Context(),actor)
    if err != nil {
        writeError(w,http.StatusInternalServerError,"could not load providers")
        return
    }
    writeJSON(w,http.StatusOK,map[string]any{"providers":providers})
}

func (h *Handler) dispatchOrder(w http.ResponseWriter, r *http.Request) {
	actor, err := h.actorForRole(r,RoleOperator)
	if err != nil {
		writeError(w,http.StatusForbidden,"operator membership is required")
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path,"/"),"/")
	if len(parts) != 5 {
		writeError(w,http.StatusNotFound,"not found")
		return
	}
	orderID := parts[3]
	limit := 3
	offerTTL := 10*time.Minute
	choiceTTL := 15*time.Minute
	strategyType := DispatchStrategyBroadcast
	config, configErr := h.Store.GetActiveDispatchStrategyConfigForOrder(r.Context(),actor,orderID)
	if configErr == nil {
		limit = config.FanoutLimit
		offerTTL = time.Duration(config.OfferTTLSeconds)*time.Second
		choiceTTL = time.Duration(config.CustomerChoiceTTLSeconds)*time.Second
		strategyType = config.StrategyType
	} else if !errors.Is(configErr,ErrDispatchStrategyConfigNotFound) {
		status:=http.StatusInternalServerError
		if errors.Is(configErr,ErrForbidden) { status=http.StatusForbidden }
		if errors.Is(configErr,ErrOrderNotFound) { status=http.StatusNotFound }
		writeError(w,status,"could not resolve dispatch strategy")
		return
	}
	candidates, err := h.Store.FindDispatchCandidatesForOrder(r.Context(),actor,orderID,time.Time{},time.Time{})
	if err != nil || len(candidates) == 0 {
		writeError(w,http.StatusConflict,"no eligible professional is currently available")
		return
	}
	if len(candidates) < limit { limit=len(candidates) }
	providerIDs := make([]string,0,limit)
	for i:=0;i<limit;i++ { providerIDs=append(providerIDs,candidates[i].ProviderID) }
	now:=time.Now().UTC()
	roundTTL:=offerTTL
	switch strategyType {
	case DispatchStrategySequential:
		roundTTL=offerTTL*time.Duration(len(providerIDs))
		if roundTTL<2*time.Minute { roundTTL=2*time.Minute }
	case DispatchStrategyCustomerChoice:
		roundTTL=choiceTTL
	}
	if roundTTL>30*time.Minute { roundTTL=30*time.Minute }
	offers, err := h.Store.CreateDispatchOffers(r.Context(),actor,orderID,providerIDs,limit,now.Add(roundTTL))
	if err != nil {
		status:=http.StatusConflict
		if errors.Is(err,ErrForbidden) { status=http.StatusForbidden }
		writeError(w,status,err.Error())
		return
	}
	writeJSON(w,http.StatusCreated,map[string]any{
		"offers":offers,
		"strategy_type":strategyType,
		"customer_choice_required":strategyType==DispatchStrategyCustomerChoice,
	})
}

func (h *Handler) professionalQualification(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleProfessional)
    if err != nil {
        writeError(w,http.StatusForbidden,"professional membership is required")
        return
    }
    profile, err := h.Store.GetProviderProfileForActor(r.Context(),actor)
    if err != nil {
        writeError(w,http.StatusNotFound,"professional profile not found")
        return
    }
    var in struct {
        CategoryID string `json:"category_id"`
        CountryCode string `json:"country_code"`
        RegionCode string `json:"region_code"`
        CityCode string `json:"city_code"`
        AreaCode string `json:"area_code"`
        AvailableFrom time.Time `json:"available_from"`
        AvailableUntil time.Time `json:"available_until"`
        Timezone string `json:"timezone"`
    }
    if json.NewDecoder(r.Body).Decode(&in) != nil || in.CategoryID == "" || in.CountryCode == "" ||
        in.RegionCode == "" || in.CityCode == "" || in.AreaCode == "" || in.AvailableFrom.IsZero() ||
        in.AvailableUntil.IsZero() || in.Timezone == "" {
        writeError(w,http.StatusBadRequest,"category, service area, availability range, and timezone are required")
        return
    }
    if err = h.Store.AddProviderSkill(r.Context(),actor,profile.ID,in.CategoryID); err == nil {
        err = h.Store.AddProviderServiceArea(r.Context(),actor,profile.ID,in.CountryCode,in.RegionCode,in.CityCode,in.AreaCode)
    }
    var window ProviderAvailabilityWindow
    if err == nil {
        window, err = h.Store.SetProviderAvailability(r.Context(),actor,profile.ID,"available",
            in.AvailableFrom,in.AvailableUntil,in.Timezone)
    }
    if err != nil {
        writeError(w,http.StatusUnprocessableEntity,err.Error())
        return
    }
    writeJSON(w,http.StatusCreated,map[string]any{"profile":profile,"availability":window,"verification_required":true})
}

func (h *Handler) verifyProvider(w http.ResponseWriter, r *http.Request) {
    actor, err := h.actorForRole(r,RoleOperator)
    if err != nil {
        writeError(w,http.StatusForbidden,"operator membership is required")
        return
    }
    parts := strings.Split(strings.Trim(r.URL.Path,"/"),"/")
    if len(parts) != 5 {
        writeError(w,http.StatusNotFound,"not found")
        return
    }
    var in struct { CategoryID string `json:"category_id"` }
    if json.NewDecoder(r.Body).Decode(&in) != nil || in.CategoryID == "" {
        writeError(w,http.StatusBadRequest,"category_id is required")
        return
    }
    providerID := parts[3]
    if err = h.Store.VerifyProviderProfile(r.Context(),actor,providerID); err == nil {
        err = h.Store.VerifyProviderSkill(r.Context(),actor,providerID,in.CategoryID)
    }
    if err == nil {
        err = h.Store.SetProviderActive(r.Context(),actor,providerID,true)
    }
    if err != nil {
        writeError(w,http.StatusConflict,err.Error())
        return
    }
    writeJSON(w,http.StatusOK,map[string]string{"status":"verified"})
}


// organizationInvitationList returns invitations for the authenticated identity
// in the selected tenant. X-Tenant-ID selects context; the store query enforces
// both identity and tenant ownership and never trusts the header by itself.
func (h *Handler) organizationInvitationList(w http.ResponseWriter, r *http.Request) {
	principal, err := h.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	items, err := h.Store.ListOrganizationInvitationsForIdentity(r.Context(), principal.IdentityID, h.organizationTenant(r))
	if err != nil {
		if errors.Is(err, ErrOrganizationAccessDenied) {
			writeError(w, http.StatusForbidden, "tenant context is required")
			return
		}
		writeError(w, http.StatusInternalServerError, "could not load organization invitations")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": items})
}


// incidentEmergencyNotice is intentionally explicit: incident intake is not
// monitored as an emergency service and does not dispatch help.
const incidentEmergencyNotice = "This service is not monitored as an emergency service. If anyone is in immediate danger, contact local emergency services directly."

func (h *Handler) createIncidentReport(w http.ResponseWriter, r *http.Request) {
    principal, err := h.principal(r)
    if err != nil {
        writeError(w,http.StatusUnauthorized,"unauthorized")
        return
    }
    var in struct {
        OrderID string `json:"order_id"`
        ReporterRole string `json:"reporter_role"`
        Category string `json:"category"`
        Narrative string `json:"narrative"`
        OccurredAt *time.Time `json:"occurred_at"`
        SeverityHint string `json:"severity_hint"`
        EvidenceReferences []string `json:"evidence_references"`
    }
    decoder := json.NewDecoder(io.LimitReader(r.Body, 12*1024))
    decoder.DisallowUnknownFields()
    if err = decoder.Decode(&in); err != nil {
        writeError(w,http.StatusBadRequest,"invalid incident report JSON")
        return
    }
    if err = decoder.Decode(new(any)); err != io.EOF {
        writeError(w,http.StatusBadRequest,"incident report body must contain one JSON object")
        return
    }
    if in.ReporterRole != string(RoleCustomer) && in.ReporterRole != string(RoleProfessional) {
        writeError(w,http.StatusBadRequest,"reporter_role must be customer or professional")
        return
    }
    actor, err := h.Store.ResolveActor(r.Context(),principal.IdentityID,h.DefaultTenantID,Role(in.ReporterRole))
    if err != nil {
        writeError(w,http.StatusForbidden,"order participant membership is required")
        return
    }
    report, err := h.Store.CreateIncidentReport(r.Context(),actor,IncidentReportInput{
        OrderID:in.OrderID, Category:in.Category, Narrative:in.Narrative,
        OccurredAt:in.OccurredAt, SeverityHint:in.SeverityHint,
        EvidenceRefs:in.EvidenceReferences,
    })
    if err != nil {
        switch {
        case errors.Is(err,ErrForbidden):
            writeError(w,http.StatusForbidden,"only the customer or assigned professional for this order may report an incident")
        case errors.Is(err,ErrIncidentReportInput):
            writeError(w,http.StatusBadRequest,"invalid incident report fields")
        default:
            writeError(w,http.StatusInternalServerError,"could not submit incident report")
        }
        return
    }
    writeJSON(w,http.StatusCreated,map[string]any{
        "report":report,
        "emergency_notice":incidentEmergencyNotice,
    })
}

func (h *Handler) getIncidentReport(w http.ResponseWriter, r *http.Request) {
    principal, err := h.principal(r)
    if err != nil {
        writeError(w,http.StatusUnauthorized,"unauthorized")
        return
    }
    reportID := strings.TrimPrefix(r.URL.Path,"/v1/incidents/")
    if reportID == "" || strings.Contains(reportID,"/") || len(reportID)>200 {
        writeError(w,http.StatusNotFound,"incident report not found")
        return
    }
    // A person may hold both customer and professional memberships. Try both
    // roles, but the Store still matches exact reporter identity and tenant.
    for _, role := range []Role{RoleCustomer,RoleProfessional} {
        actor, resolveErr := h.Store.ResolveActor(r.Context(),principal.IdentityID,h.DefaultTenantID,role)
        if resolveErr != nil {
            continue
        }
        report, getErr := h.Store.GetIncidentReportForReporter(r.Context(),actor,reportID)
        if getErr == nil {
            writeJSON(w,http.StatusOK,map[string]any{
                "report":report,
                "emergency_notice":incidentEmergencyNotice,
            })
            return
        }
        if !errors.Is(getErr,ErrIncidentReportNotFound) {
            writeError(w,http.StatusInternalServerError,"could not load incident report")
            return
        }
    }
    writeError(w,http.StatusNotFound,"incident report not found")
}


// operatorPermissions exposes tenant-scoped permission history and guarded
// grant/revoke operations. Tenant identity always comes from the authenticated
// operator context, never from request input.
func (h *Handler) operatorPermissions(w http.ResponseWriter, r *http.Request) {
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "operator membership is required")
		return
	}
	path := strings.TrimRight(r.URL.Path, "/")
	if r.Method == http.MethodGet && path == "/v1/operator/permissions" {
		grants, listErr := h.Store.ListOperatorActionGrants(r.Context(), actor)
		if errors.Is(listErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "operator permission-management grant is required")
			return
		}
		if listErr != nil {
			writeError(w, http.StatusInternalServerError, "could not list operator permissions")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
		return
	}
	if r.Method == http.MethodPost && path == "/v1/operator/permissions/grants" {
		var in struct {
			IdentityID string `json:"identity_id"`
			Action string `json:"action"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid permission grant request")
			return
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			writeError(w, http.StatusBadRequest, "request must contain one JSON object")
			return
		}
		grant, grantErr := h.Store.GrantOperatorAction(r.Context(), actor, actor.TenantID, in.IdentityID, Action(in.Action), in.Reason)
		if errors.Is(grantErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "operator permission-management grant or target membership is required")
			return
		}
		if errors.Is(grantErr, ErrOperatorGrantInput) {
			writeError(w, http.StatusBadRequest, "invalid permission grant fields or action")
			return
		}
		if errors.Is(grantErr, ErrOperatorGrantExists) {
			writeError(w, http.StatusConflict, "an active grant for this identity and action already exists")
			return
		}
		if grantErr != nil {
			writeError(w, http.StatusInternalServerError, "could not grant operator permission")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"grant": grant})
		return
	}
	if r.Method == http.MethodPost && strings.HasPrefix(path, "/v1/operator/permissions/grants/") && strings.HasSuffix(path, "/revoke") {
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) != 6 || parts[4] == "" || parts[5] != "revoke" {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		var in struct { Reason string `json:"reason"` }
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid permission revocation request")
			return
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			writeError(w, http.StatusBadRequest, "request must contain one JSON object")
			return
		}
		grant, revokeErr := h.Store.RevokeOperatorAction(r.Context(), actor, actor.TenantID, parts[4], in.Reason)
		if errors.Is(revokeErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "operator permission-management grant is required; self-revocation is not allowed")
			return
		}
		if errors.Is(revokeErr, ErrOperatorGrantInput) {
			writeError(w, http.StatusBadRequest, "a non-empty revocation reason is required")
			return
		}
		if errors.Is(revokeErr, ErrOperatorGrantNotFound) {
			writeError(w, http.StatusNotFound, "permission grant not found")
			return
		}
		if revokeErr != nil {
			writeError(w, http.StatusInternalServerError, "could not revoke operator permission")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"grant": grant})
		return
	}
	writeError(w, http.StatusNotFound, "not found")
}


// operatorIncidents is the reviewer-only surface. The Store enforces the
// dedicated incident:review grant in the same tenant-scoped transaction.
func (h *Handler) operatorIncidents(w http.ResponseWriter, r *http.Request) {
	actor, err := h.actorForRole(r, RoleOperator)
	if err != nil {
		writeError(w, http.StatusForbidden, "operator membership is required")
		return
	}
	path := strings.TrimRight(r.URL.Path, "/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if r.Method == http.MethodGet && path == "/v1/operator/incidents" {
		reports, listErr := h.Store.ListIncidentReportsForReviewer(r.Context(), actor, r.URL.Query().Get("status"))
		if errors.Is(listErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "active incident:review grant is required")
			return
		}
		if errors.Is(listErr, ErrIncidentReportInput) {
			writeError(w, http.StatusBadRequest, "invalid incident status filter")
			return
		}
		if listErr != nil {
			writeError(w, http.StatusInternalServerError, "could not list incident reports")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
		return
	}
	if r.Method == http.MethodGet && len(parts) == 4 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "incidents" && parts[3] != "" {
		report, getErr := h.Store.GetIncidentReportForReviewer(r.Context(), actor, parts[3])
		if errors.Is(getErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "active incident:review grant is required")
			return
		}
		if errors.Is(getErr, ErrIncidentReportNotFound) {
			writeError(w, http.StatusNotFound, "incident report not found")
			return
		}
		if getErr != nil {
			writeError(w, http.StatusInternalServerError, "could not load incident report")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report})
		return
	}
	if r.Method == http.MethodPost && len(parts) == 5 && parts[0] == "v1" && parts[1] == "operator" && parts[2] == "incidents" && parts[3] != "" && parts[4] == "transition" {
		var in struct {
			Action string `json:"action"`
			Status string `json:"status,omitempty"`
			SeverityHint string `json:"severity_hint,omitempty"`
			AssignedReviewerIdentityID string `json:"assigned_reviewer_identity_id,omitempty"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid incident transition request")
			return
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			writeError(w, http.StatusBadRequest, "request must contain one JSON object")
			return
		}
		report, transitionErr := h.Store.TransitionIncidentReport(r.Context(), actor, parts[3], IncidentReportTransitionInput{
			Action: in.Action,
			Status: in.Status,
			SeverityHint: in.SeverityHint,
			AssignedReviewerIdentityID: in.AssignedReviewerIdentityID,
			Reason: in.Reason,
		})
		if errors.Is(transitionErr, ErrForbidden) {
			writeError(w, http.StatusForbidden, "active same-tenant incident:review grant is required")
			return
		}
		if errors.Is(transitionErr, ErrIncidentReportNotFound) {
			writeError(w, http.StatusNotFound, "incident report not found")
			return
		}
		if errors.Is(transitionErr, ErrIncidentReportInput) {
			writeError(w, http.StatusBadRequest, "invalid incident transition or missing reason")
			return
		}
		if transitionErr != nil {
			writeError(w, http.StatusInternalServerError, "could not transition incident report")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": report})
		return
	}
	writeError(w, http.StatusNotFound, "not found")
}

func (h *Handler) orderAddressSnapshot(w http.ResponseWriter, r *http.Request, role Role) {
 w.Header().Set("Cache-Control", "private, no-store")
 w.Header().Set("Pragma", "no-cache")
 actor,err:=h.actorForRole(r,role)
 if err!=nil { writeError(w,http.StatusForbidden,"authorized order membership is required"); return }
 parts:=strings.Split(strings.Trim(r.URL.Path,"/"),"/")
 var orderID string
 if role==RoleCustomer && len(parts)==4 && parts[0]=="v1" && parts[1]=="orders" && parts[3]=="address" {
  orderID=parts[2]
 } else if role==RoleProfessional && len(parts)==5 && parts[0]=="v1" && parts[1]=="professional" && parts[2]=="orders" && parts[4]=="address" {
  orderID=parts[3]
 } else {
  writeError(w,http.StatusNotFound,"not found"); return
 }
 snapshot,err:=h.Store.GetOrderAddressSnapshot(r.Context(),actor,orderID)
 if err!=nil {
  if errors.Is(err,ErrOrderNotFound) { writeError(w,http.StatusNotFound,"order address not found"); return }
  if errors.Is(err,ErrForbidden) { writeError(w,http.StatusForbidden,"order address access denied"); return }
  writeError(w,http.StatusInternalServerError,"could not load order address"); return
 }
 w.Header().Set("Cache-Control","private, no-store")
 writeJSON(w,http.StatusOK,map[string]any{"address":snapshot})
}



func (h *Handler) marketGeography(w http.ResponseWriter, r *http.Request, marketCode string) {
    marketCode = strings.ToUpper(strings.TrimSpace(marketCode))
    if !marketCodePattern.MatchString(marketCode) {
        writeError(w,http.StatusBadRequest,"invalid_market_code")
        return
    }
    market, err := h.Store.GetMarket(r.Context(),marketCode)
    if errors.Is(err,ErrMarketUnavailable) {
        writeError(w,http.StatusNotFound,"market_unavailable")
        return
    }
    if err != nil {
        writeError(w,http.StatusServiceUnavailable,"market_lookup_unavailable")
        return
    }
    catalog, err := LoadGeographyCatalog(GeographyCatalogDirectory(),market.Code)
    if errors.Is(err,ErrGeographyCatalogUnavailable) {
        writeError(w,http.StatusServiceUnavailable,"geography_catalog_unavailable")
        return
    }
    if err != nil {
        writeError(w,http.StatusServiceUnavailable,"geography_catalog_unavailable")
        return
    }
    locale := strings.TrimSpace(r.URL.Query().Get("locale"))
    if locale != "" && !marketLocalePattern.MatchString(normalizeMarketLocale(locale)) {
        writeError(w,http.StatusBadRequest,"invalid_locale")
        return
    }
    limit := 50
    if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
        parsed, parseErr := strconv.Atoi(raw)
        if parseErr != nil || parsed < 1 || parsed > maxGeographyPageLimit {
            writeError(w,http.StatusBadRequest,"invalid_limit")
            return
        }
        limit = parsed
    }
    offset := 0
    if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
        parsed, parseErr := strconv.Atoi(raw)
        if parseErr != nil || parsed < 0 || parsed > maxGeographyOffset {
            writeError(w,http.StatusBadRequest,"invalid_offset")
            return
        }
        offset = parsed
    }
    parentCode := strings.TrimSpace(r.URL.Query().Get("parent_code"))
    if parentCode != "" && !geographyNodeCodePattern.MatchString(parentCode) {
        writeError(w,http.StatusBadRequest,"invalid_parent_code")
        return
    }
    page, err := catalog.ResolvePage(market,locale,parentCode,limit,offset)
    switch {
    case errors.Is(err,ErrGeographyNodeUnavailable):
        writeError(w,http.StatusNotFound,"geography_node_unavailable")
        return
    case errors.Is(err,ErrInvalidGeographyRequest):
        writeError(w,http.StatusBadRequest,"invalid_geography_request")
        return
    case errors.Is(err,ErrGeographyCatalogUnavailable):
        writeError(w,http.StatusServiceUnavailable,"geography_catalog_unavailable")
        return
    case err != nil:
        writeError(w,http.StatusServiceUnavailable,"geography_catalog_unavailable")
        return
    }
    w.Header().Set("Cache-Control","public, max-age=60")
    writeJSON(w,http.StatusOK,page)
}
