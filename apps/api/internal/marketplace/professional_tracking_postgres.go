package marketplace

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// GetProfessionalTrackingOrderContext is the Orders application boundary used
// by tracking. Tracking code receives only the current participant, assignment,
// lifecycle, market and coarse service-area facts; it never queries Orders or
// Dispatch operational tables itself.
func (s *Store) GetProfessionalTrackingOrderContext(ctx context.Context, tenantID, orderID string) (ProfessionalTrackingOrderContext, error) {
	if s == nil || s.DB == nil || tenantID == "" || orderID == "" {
		return ProfessionalTrackingOrderContext{}, ErrOrderNotFound
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return ProfessionalTrackingOrderContext{}, err
	}
	defer tx.Rollback(ctx)
	result, err := s.GetProfessionalTrackingOrderContextTx(ctx, tx, tenantID, orderID, false)
	if err != nil {
		return ProfessionalTrackingOrderContext{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalTrackingOrderContext{}, err
	}
	return result, nil
}

// GetProfessionalTrackingOrderContextTx resolves the current assignment and
// lifecycle under the caller's transaction. lockOrder serializes a write or
// read against concurrent assignment release/reassignment and lifecycle work.
func (s *Store) GetProfessionalTrackingOrderContextTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, orderID string,
	lockOrder bool,
) (ProfessionalTrackingOrderContext, error) {
	if s == nil || s.DB == nil || tx == nil || tenantID == "" || orderID == "" {
		return ProfessionalTrackingOrderContext{}, ErrOrderNotFound
	}
	query := `
		SELECT
			o.tenant_id,
			o.id,
			o.customer_id,
			o.assigned_provider_id,
			p.identity_id,
			da.id,
			COALESCE(o.internal_state,''),
			COALESCE(f.market_code,o.country_code::text),
			COALESCE(f.locale,m.default_locale),
			m.timezone,
			COALESCE(m.traffic_class,''),
			COALESCE(category.slug,'unknown'),
			COALESCE(o.country_code::text,''),
			COALESCE(o.region_code,''),
			COALESCE(o.city_code,''),
			COALESCE(o.area_code,''),
			o.scheduled_at,
			da.created_at,
			(
				SELECT MIN(a.created_at)
				FROM order_lifecycle_audit a
				WHERE a.tenant_id=o.tenant_id
				  AND a.order_id=o.id
				  AND a.to_state='EN_ROUTE'
				  AND a.created_at >= da.created_at
			)
		FROM orders o
		JOIN dispatch_assignments da
		  ON da.order_id=o.id
		 AND da.provider_id=o.assigned_provider_id
		 AND da.released_at IS NULL
		JOIN provider_profiles p
		  ON p.id=o.assigned_provider_id
		 AND p.tenant_id=o.tenant_id
		 AND p.active=true
		 AND p.verified_at IS NOT NULL
		JOIN identity_memberships professional_membership
		  ON professional_membership.identity_id=p.identity_id
		 AND professional_membership.tenant_id=o.tenant_id
		 AND professional_membership.role='professional'
		 AND professional_membership.status='active'
		LEFT JOIN order_service_form_answers form_answers ON form_answers.order_id=o.id
		LEFT JOIN service_form_versions f ON f.id=form_answers.form_version_id
		JOIN markets m
		  ON m.code=COALESCE(f.market_code,o.country_code::text)
		 AND m.enabled=true
		LEFT JOIN service_price_versions price_version ON price_version.id=o.price_version_id
		LEFT JOIN service_price_menus price_menu ON price_menu.id=price_version.menu_id
		LEFT JOIN service_categories category ON category.id=price_menu.category_id
		WHERE o.id=$1 AND o.tenant_id=$2
	`
	if lockOrder {
		query += " FOR UPDATE OF o"
	}
	var result ProfessionalTrackingOrderContext
	var state string
	var scheduledAt pgtype.Timestamptz
	var enRouteAt pgtype.Timestamptz
	err := tx.QueryRow(ctx, query, orderID, tenantID).Scan(
		&result.TenantID,
		&result.OrderID,
		&result.CustomerIdentityID,
		&result.AssignedProviderID,
		&result.ProfessionalIdentityID,
		&result.AssignmentID,
		&state,
		&result.MarketCode,
		&result.Locale,
		&result.MarketTimezone,
		&result.TrafficClass,
		&result.CategoryCode,
		&result.CountryCode,
		&result.RegionCode,
		&result.CityCode,
		&result.AreaCode,
		&scheduledAt,
		&result.AssignmentCreatedAt,
		&enRouteAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalTrackingOrderContext{}, ErrOrderNotFound
	}
	if err != nil {
		return ProfessionalTrackingOrderContext{}, err
	}
	if scheduledAt.Valid {
		result.ScheduledAt = scheduledAt.Time.UTC()
	}
	if enRouteAt.Valid {
		value := enRouteAt.Time.UTC()
		result.EnRouteAt = &value
	}
	result.State = OrderLifecycleState(state)
	result.RegionKey = professionalTrackingRegionKey(result.RegionCode, result.CityCode, result.AreaCode)
	if result.MarketCode == "" || result.Locale == "" || result.MarketTimezone == "" {
		return ProfessionalTrackingOrderContext{}, ErrProfessionalTrackingUnavailable
	}
	return result, nil
}
