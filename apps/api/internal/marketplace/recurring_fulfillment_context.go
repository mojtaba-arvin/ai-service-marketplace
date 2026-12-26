package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrRecurringFulfillmentContextUnavailable = errors.New("recurring fulfillment context is unavailable")
	ErrRecurringFulfillmentContextStale = errors.New("recurring fulfillment context no longer matches its approved version")
	ErrGrowthOccurrenceLeaseLost = errors.New("growth occurrence lease is no longer owned by this worker")
)

// RecurringFulfillmentContext is resolved from a customer-selected immutable
// order snapshot. Growth persists only ContextOrderID and the exact geography
// catalog version; address and answer data stay inside Orders.
type RecurringFulfillmentContext struct {
	ContextOrderID string
	GeographyCatalogVersion string
	CountryCode string
	RegionCode string
	CityCode string
	AreaCode string
	SavedAddressID string
	AddressSnapshotJSON []byte
	AddressSnapshotAt time.Time
	FormVersionID string
	AnswersJSON []byte
}

func (c RecurringFulfillmentContext) Validate() error {
	if strings.TrimSpace(c.ContextOrderID) == "" ||
		strings.TrimSpace(c.GeographyCatalogVersion) == "" ||
		!validOrderArea(c.CountryCode, c.RegionCode, c.CityCode, c.AreaCode) ||
		strings.TrimSpace(c.SavedAddressID) == "" ||
		c.AddressSnapshotAt.IsZero() ||
		len(c.AddressSnapshotJSON) == 0 || len(c.AddressSnapshotJSON) > 16*1024 ||
		!jsonObject(c.AddressSnapshotJSON) || len(c.AnswersJSON) > 16*1024 {
		return ErrRecurringFulfillmentContextUnavailable
	}
	if c.FormVersionID == "" {
		if len(c.AnswersJSON) != 0 {
			return ErrRecurringFulfillmentContextUnavailable
		}
	} else if !jsonObject(c.AnswersJSON) {
		return ErrRecurringFulfillmentContextUnavailable
	}
	return nil
}

func jsonObject(raw []byte) bool {
	var value map[string]any
	return json.Unmarshal(raw, &value) == nil && value != nil
}

func sameRecurringFulfillmentContext(a, b RecurringFulfillmentContext) bool {
	return a.ContextOrderID == b.ContextOrderID &&
		a.GeographyCatalogVersion == b.GeographyCatalogVersion &&
		a.CountryCode == b.CountryCode &&
		a.RegionCode == b.RegionCode &&
		a.CityCode == b.CityCode &&
		a.AreaCode == b.AreaCode &&
		a.SavedAddressID == b.SavedAddressID &&
		a.AddressSnapshotAt.Equal(b.AddressSnapshotAt) &&
		a.FormVersionID == b.FormVersionID &&
		bytes.Equal(a.AddressSnapshotJSON, b.AddressSnapshotJSON) &&
		bytes.Equal(a.AnswersJSON, b.AnswersJSON)
}

// ResolveRecurringFulfillmentContext resolves the exact customer-approved
// order snapshot referenced by an immutable recurrence policy.
func (s *Store) ResolveRecurringFulfillmentContext(ctx context.Context, actor Actor, subscriptionID, contextOrderID, geographyCatalogVersion string) (RecurringFulfillmentContext, error) {
	if s == nil || s.DB == nil || actor.Role != RoleCustomer ||
		strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.SubjectID) == "" ||
		strings.TrimSpace(subscriptionID) == "" || strings.TrimSpace(contextOrderID) == "" ||
		strings.TrimSpace(geographyCatalogVersion) == "" {
		return RecurringFulfillmentContext{}, ErrRecurringFulfillmentContextUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return RecurringFulfillmentContext{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipTx(ctx, tx, actor, RoleCustomer); err != nil {
		return RecurringFulfillmentContext{}, err
	}
	subscription, err := loadServiceSubscriptionTx(ctx, tx, subscriptionID, actor.TenantID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecurringFulfillmentContext{}, ErrServiceSubscriptionNotFound
	}
	if err != nil {
		return RecurringFulfillmentContext{}, err
	}
	if subscription.CustomerIdentityID != actor.SubjectID {
		return RecurringFulfillmentContext{}, ErrForbidden
	}
	pkg, err := loadServicePackageTx(ctx, tx, subscription.PackageID)
	if err != nil {
		return RecurringFulfillmentContext{}, err
	}
	resolved, err := resolveRecurringFulfillmentContextTx(ctx, tx, actor, subscriptionID, pkg, contextOrderID, geographyCatalogVersion)
	if err != nil {
		return RecurringFulfillmentContext{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return RecurringFulfillmentContext{}, err
	}
	return resolved, nil
}

func resolveRecurringFulfillmentContextTx(ctx context.Context, tx pgx.Tx, actor Actor, subscriptionID string,
	pkg ServicePackage, contextOrderID, geographyCatalogVersion string) (RecurringFulfillmentContext, error) {
	var resolved RecurringFulfillmentContext
	var marketLocale string
	err := tx.QueryRow(ctx, `
		SELECT o.id, o.country_code, o.region_code, o.city_code, o.area_code,
		       o.saved_address_id, o.order_address_snapshot, o.order_address_snapshot_at,
		       market.default_locale
		FROM service_subscriptions s
		JOIN service_subscription_snapshots snapshot
		  ON snapshot.subscription_id = s.id AND snapshot.tenant_id = s.tenant_id
		JOIN service_packages pkg ON pkg.id = snapshot.package_id
		JOIN markets market ON market.code = pkg.market_code AND market.enabled = true
		JOIN orders o
		  ON o.id = $4 AND o.tenant_id = s.tenant_id AND o.customer_id = s.customer_identity_id
		JOIN service_price_versions order_price
		  ON order_price.id = o.price_version_id AND order_price.menu_id = pkg.price_menu_id
		JOIN customer_addresses address
		  ON address.id = o.saved_address_id
		 AND address.identity_id = o.customer_id
		 AND address.tenant_id = o.tenant_id
		 AND address.market_code = o.country_code
		 AND address.locale = market.default_locale
		 AND address.updated_at <= o.order_address_snapshot_at
		 AND jsonb_build_object(
		    'id',address.id,'label',address.label,'address_line1',address.address_line1,'address_line2',address.address_line2,
		    'locality',address.locality,'region',address.region,'postal_code',address.postal_code,'country_code',address.country_code,
		    'formatted_address',address.formatted_address,'latitude',address.latitude,'longitude',address.longitude
		 ) = o.order_address_snapshot
		WHERE s.id = $1 AND s.tenant_id = $2 AND s.customer_identity_id = $3
		  AND pkg.price_menu_id = $5 AND o.country_code = pkg.market_code
		  AND o.order_address_snapshot IS NOT NULL AND o.order_address_snapshot_at IS NOT NULL
		  AND o.region_code IS NOT NULL AND o.city_code IS NOT NULL AND o.area_code IS NOT NULL
		FOR SHARE OF o, address, pkg, market
	`, subscriptionID, actor.TenantID, actor.SubjectID, contextOrderID, pkg.PriceMenuID).Scan(
		&resolved.ContextOrderID, &resolved.CountryCode, &resolved.RegionCode, &resolved.CityCode, &resolved.AreaCode,
		&resolved.SavedAddressID, &resolved.AddressSnapshotJSON, &resolved.AddressSnapshotAt, &marketLocale)
	if errors.Is(err, pgx.ErrNoRows) {
		return RecurringFulfillmentContext{}, ErrRecurringFulfillmentContextStale
	}
	if err != nil {
		return RecurringFulfillmentContext{}, err
	}
	resolved.GeographyCatalogVersion = geographyCatalogVersion

	var formID, answers string
	err = tx.QueryRow(ctx, `
		SELECT answers.form_version_id, answers.answers::text
		FROM order_service_form_answers answers
		JOIN service_form_versions form ON form.id = answers.form_version_id
		WHERE answers.order_id = $1
		  AND form.menu_id = $2 AND form.market_code = $3
		  AND form.locale = $4
		  AND form.status IN ('published','retired')
	`, contextOrderID, pkg.PriceMenuID, pkg.MarketCode, marketLocale).Scan(&formID, &answers)
	if errors.Is(err, pgx.ErrNoRows) {
		var anyPublishedForm bool
		err = tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM service_form_versions form
				WHERE form.menu_id = $1 AND form.market_code = $2
				  AND form.locale = $3 AND form.status IN ('published','retired')
			)
		`, pkg.PriceMenuID, pkg.MarketCode, marketLocale).Scan(&anyPublishedForm)
		if err != nil {
			return RecurringFulfillmentContext{}, err
		}
		if anyPublishedForm {
			return RecurringFulfillmentContext{}, ErrRecurringFulfillmentContextStale
		}
	} else if err != nil {
		return RecurringFulfillmentContext{}, err
	} else {
		resolved.FormVersionID = formID
		resolved.AnswersJSON = []byte(answers)
	}

	catalog, err := LoadGeographyCatalog(GeographyCatalogDirectory(), resolved.CountryCode)
	if err != nil || catalog.CatalogVersion != geographyCatalogVersion {
		return RecurringFulfillmentContext{}, ErrRecurringFulfillmentContextStale
	}
	if err = validateProviderServiceAreaCatalogSnapshot(catalog, resolved.RegionCode, resolved.CityCode, resolved.AreaCode); err != nil {
		return RecurringFulfillmentContext{}, ErrRecurringFulfillmentContextStale
	}
	if err = resolved.Validate(); err != nil {
		return RecurringFulfillmentContext{}, err
	}
	return resolved, nil
}

// CreateScheduledOrderForSubscriptionOccurrenceWithContext resolves and
// revalidates the pinned context inside the same transaction that serializes
// subscription state, the Growth occurrence lease, and order creation.
func (s *Store) CreateScheduledOrderForSubscriptionOccurrenceWithContext(ctx context.Context, actor Actor,
	subscriptionID, occurrenceID, workerID, idempotencyKey string, scheduledAt time.Time, expected RecurringFulfillmentContext) (Order, bool, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(occurrenceID) == "" || strings.TrimSpace(workerID) == "" {
		return Order{}, false, ErrGrowthOccurrenceLeaseLost
	}
	if err := expected.Validate(); err != nil {
		return Order{}, false, err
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
	var storedKey, occurrenceStatus, leaseOwner string
	var storedScheduledAt time.Time
	var leaseExpiresAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT idempotency_key,scheduled_at,status,COALESCE(lease_owner, ''),lease_expires_at
		FROM growth_occurrences
		WHERE id=$1 AND tenant_id=$2 AND subscription_id=$3
		FOR UPDATE
	`, occurrenceID, actor.TenantID, subscriptionID).Scan(
		&storedKey, &storedScheduledAt, &occurrenceStatus, &leaseOwner, &leaseExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, false, ErrGrowthOccurrenceLeaseLost
	}
	if err != nil {
		return Order{}, false, err
	}
	if occurrenceStatus != "processing" || leaseOwner != workerID || leaseExpiresAt == nil ||
		!leaseExpiresAt.After(time.Now().UTC()) || storedKey != idempotencyKey ||
		!storedScheduledAt.Equal(scheduledAt.UTC().Truncate(time.Microsecond)) {
		return Order{}, false, ErrGrowthOccurrenceLeaseLost
	}
	pkg, err := loadServicePackageTx(ctx, tx, subscription.PackageID)
	if err != nil {
		return Order{}, false, err
	}
	if existing, found, findErr := findOccurrenceOrderTx(ctx, tx, actor, subscription, pkg,
		occurrenceID, idempotencyKey, scheduledAt, expected.ContextOrderID, expected.GeographyCatalogVersion); findErr != nil {
		return Order{}, false, findErr
	} else if found {
		if err = tx.Commit(ctx); err != nil {
			return Order{}, false, err
		}
		return existing, false, nil
	}
	if subscription.State == "cancelled" {
		return Order{}, false, ErrServiceSubscriptionCancelled
	}
	if subscription.State != "active" {
		return Order{}, false, ErrServiceSubscriptionStateConflict
	}
	resolved, err := resolveRecurringFulfillmentContextTx(ctx, tx, actor, subscriptionID, pkg,
		expected.ContextOrderID, expected.GeographyCatalogVersion)
	if err != nil {
		return Order{}, false, err
	}
	if !sameRecurringFulfillmentContext(resolved, expected) {
		return Order{}, false, ErrRecurringFulfillmentContextStale
	}
	order, created, err := s.createScheduledOrderWithTx(ctx, tx, actor, idempotencyKey,
		pkg.PriceMenuID, subscription.PriceVersionID, scheduledAt, resolved.CountryCode,
		resolved.RegionCode, resolved.CityCode, resolved.AreaCode, resolved.SavedAddressID,
		resolved.AnswersJSON, true, nil,
		resolved.FormVersionID, true, resolved.AddressSnapshotJSON,
		resolved.ContextOrderID, resolved.GeographyCatalogVersion, occurrenceID)
	if err != nil {
		return Order{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Order{}, false, err
	}
	return order, created, nil
}

// FindExistingScheduledOrderForOccurrence is a replay preflight. It is checked
// before mutable consent or fulfillment sources so an already-created order
// remains replayable after a later context edit.
func (s *Store) FindExistingScheduledOrderForOccurrence(ctx context.Context, actor Actor,
	subscriptionID, occurrenceID, idempotencyKey string, scheduledAt time.Time, contextOrderID, geographyCatalogVersion string) (Order, bool, error) {
	if s == nil || s.DB == nil {
		return Order{}, false, ErrRecurringFulfillmentContextUnavailable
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
	order, found, err := findOccurrenceOrderTx(ctx, tx, actor, subscription, pkg,
		occurrenceID, idempotencyKey, scheduledAt, contextOrderID, geographyCatalogVersion)
	if err != nil {
		return Order{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Order{}, false, err
	}
	return order, found, nil
}

func findOccurrenceOrderTx(ctx context.Context, tx pgx.Tx, actor Actor, subscription ServiceSubscription,
	pkg ServicePackage, occurrenceID, idempotencyKey string, scheduledAt time.Time,
	contextOrderID, geographyCatalogVersion string) (Order, bool, error) {
	var order Order
	var menuID, orderKey, occurrenceKey, occurrenceSubscriptionID string
	var occurrenceScheduledAt time.Time
	var storedContextOrderID, storedCatalogVersion string
	var occurrenceOrderID *string
	err := tx.QueryRow(ctx, `
		SELECT o.id,o.customer_id,o.amount_minor,o.currency,o.status,o.price_version_id,v.menu_id,
		       o.scheduled_at,o.country_code,o.region_code,o.city_code,o.area_code,
		       o.idempotency_key, occurrence.idempotency_key, occurrence.scheduled_at, occurrence.subscription_id, occurrence.order_id,
		       COALESCE(o.fulfillment_context_order_id,''),COALESCE(o.geography_catalog_version,'')
		FROM orders o
		JOIN service_price_versions v ON v.id=o.price_version_id
		JOIN growth_occurrences occurrence ON occurrence.id=o.growth_occurrence_id
		WHERE o.growth_occurrence_id=$1 AND o.tenant_id=$2 AND o.customer_id=$3
		  AND occurrence.tenant_id=$2 AND occurrence.subscription_id=$4
	`, occurrenceID, actor.TenantID, actor.SubjectID, subscription.ID).Scan(
		&order.ID, &order.CustomerID, &order.AmountMinor, &order.Currency, &order.Status,
		&order.PriceVersionID, &menuID, &order.ScheduledAt, &order.CountryCode,
		&order.RegionCode, &order.CityCode, &order.AreaCode,
		&orderKey, &occurrenceKey, &occurrenceScheduledAt, &occurrenceSubscriptionID, &occurrenceOrderID,
		&storedContextOrderID, &storedCatalogVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, false, nil
	}
	if err != nil {
		return Order{}, false, err
	}
	if order.ID == "" || menuID != pkg.PriceMenuID || !samePinnedPriceVersion(order, subscription.PriceVersionID) ||
		order.ScheduledAt == nil || !order.ScheduledAt.Equal(scheduledAt.UTC().Truncate(time.Microsecond)) ||
		!occurrenceScheduledAt.Equal(scheduledAt.UTC().Truncate(time.Microsecond)) ||
		orderKey != idempotencyKey || occurrenceKey != idempotencyKey ||
		occurrenceSubscriptionID != subscription.ID ||
		(occurrenceOrderID != nil && *occurrenceOrderID != order.ID) ||
		storedContextOrderID != contextOrderID || storedCatalogVersion != geographyCatalogVersion {
		return Order{}, false, ErrOrderIdempotencyConflict
	}
	return order, true, nil
}
