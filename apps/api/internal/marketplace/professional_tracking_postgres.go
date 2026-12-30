package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/consent"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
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
			),
			(
				SELECT MIN(a.created_at)
				FROM order_lifecycle_audit a
				WHERE a.tenant_id=o.tenant_id
				  AND a.order_id=o.id
				  AND a.to_state='ARRIVED'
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
	var arrivedAt pgtype.Timestamptz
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
		&arrivedAt,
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
	if arrivedAt.Valid {
		value := arrivedAt.Time.UTC()
		result.ArrivedAt = &value
	}
	result.State = OrderLifecycleState(state)
	result.RegionKey = professionalTrackingRegionKey(result.RegionCode, result.CityCode, result.AreaCode)
	if result.MarketCode == "" || result.Locale == "" || result.MarketTimezone == "" {
		return ProfessionalTrackingOrderContext{}, ErrProfessionalTrackingUnavailable
	}
	return result, nil
}


func (s *Store) SaveProfessionalTrackingLocationUpdate(
	ctx context.Context,
	actor Actor,
	orderID, idempotencyKey string,
	point ProfessionalLocationPoint,
	policy ProfessionalTrackingPolicy,
	cipher ProfessionalTrackingCipher,
	consents *consent.Service,
) (ProfessionalTrackingLocationUpdate, bool, error) {
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	if s == nil || s.DB == nil || cipher == nil || consents == nil ||
		len(idempotencyKey) < 16 || len(idempotencyKey) > 200 ||
		idempotencyKey != strings.TrimSpace(idempotencyKey) {
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUnavailable
	}
	if err := ValidateProfessionalTrackingPolicy(policy); err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	defer tx.Rollback(ctx)

	order, err := s.GetProfessionalTrackingOrderContextTx(ctx, tx, actor.TenantID, strings.TrimSpace(orderID), true)
	if err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	if order.MarketCode != policy.MarketCode || order.Locale != policy.Locale {
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUnavailable
	}
	if err = AuthorizeProfessionalTrackingWrite(actor, order, policy); err != nil {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_write", "denied", "authorization_denied", "", "")
		_ = tx.Commit(ctx)
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingAccessDenied
	}
	consentScope := consent.Scope{
		TenantID: order.TenantID,
		MarketID: order.MarketCode,
		Locale: order.Locale,
		Purpose: consent.PurposeProfessionalLocationTracking,
	}
	currentConsent, err := consents.RequireTx(ctx, tx, consentScope, order.ProfessionalIdentityID)
	if err != nil {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_write", "denied", "consent_required", "", "")
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationUpdate{}, false, commitErr
		}
		return ProfessionalTrackingLocationUpdate{}, false, err
	}

	var databaseNow time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	if databaseNow.Before(policy.EffectiveAt.UTC()) || (!policy.ExpiresAt.IsZero() && !databaseNow.Before(policy.ExpiresAt.UTC())) {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_write", "denied", "policy_not_current", currentConsent.ID, "")
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationUpdate{}, false, commitErr
		}
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUnavailable
	}

	scope := ProfessionalTrackingScope{
		TenantID: order.TenantID,
		OrderID: order.OrderID,
		AssignmentID: order.AssignmentID,
		ProfessionalIdentityID: order.ProfessionalIdentityID,
	}
	encrypted, err := cipher.Encrypt(ctx, scope, point)
	if err != nil || ValidateProfessionalTrackingCiphertext(encrypted) != nil {
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUnavailable
	}
	keyDigest := sha256.Sum256([]byte(idempotencyKey))
	keyHash := hex.EncodeToString(keyDigest[:])

	var existing ProfessionalTrackingLocationUpdate
	var existingFingerprint string
	err = tx.QueryRow(ctx, `
		SELECT id,captured_at,received_at,expires_at,content_fingerprint
		FROM professional_location_updates
		WHERE tenant_id=$1 AND order_id=$2 AND assignment_id=$3 AND idempotency_key_hash=$4
		FOR SHARE
	`, order.TenantID, order.OrderID, order.AssignmentID, keyHash).Scan(
		&existing.ID, &existing.CapturedAt, &existing.ReceivedAt, &existing.ExpiresAt, &existingFingerprint,
	)
	if err == nil {
		if existingFingerprint != encrypted.Fingerprint {
			return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ProfessionalTrackingLocationUpdate{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}

	var lastCapturedAt *time.Time
	var last time.Time
	err = tx.QueryRow(ctx, `
		SELECT captured_at FROM professional_location_updates
		WHERE tenant_id=$1 AND order_id=$2 AND assignment_id=$3
		ORDER BY captured_at DESC,received_at DESC LIMIT 1
		FOR SHARE
	`, order.TenantID, order.OrderID, order.AssignmentID).Scan(&last)
	if err == nil {
		lastCapturedAt = &last
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	decision, err := EvaluateProfessionalLocationUpdate(policy, point, databaseNow, lastCapturedAt)
	if err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	if !decision.Eligible {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_write", "denied", decision.Reason, currentConsent.ID, "")
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationUpdate{}, false, commitErr
		}
		if decision.Reason == ProfessionalTrackingReasonUpdateOutOfOrder {
			return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUpdateOutOfOrder
		}
		return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingUnavailable
	}

	id, err := newID()
	if err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	var saved ProfessionalTrackingLocationUpdate
	err = tx.QueryRow(ctx, `
		INSERT INTO professional_location_updates
			(id,tenant_id,order_id,assignment_id,professional_identity_id,consent_id,market_code,
			 captured_at,received_at,expires_at,key_ref,nonce,ciphertext,content_fingerprint,idempotency_key_hash)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT DO NOTHING
		RETURNING id,captured_at,received_at,expires_at
	`, id, order.TenantID, order.OrderID, order.AssignmentID, order.ProfessionalIdentityID,
		currentConsent.ID, order.MarketCode, point.CapturedAt.UTC(), databaseNow.UTC(), decision.ExpiresAt.UTC(),
		encrypted.KeyRef, encrypted.Nonce, encrypted.Ciphertext, encrypted.Fingerprint, keyHash).Scan(
		&saved.ID, &saved.CapturedAt, &saved.ReceivedAt, &saved.ExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			SELECT id,captured_at,received_at,expires_at,content_fingerprint
			FROM professional_location_updates
			WHERE tenant_id=$1 AND order_id=$2 AND assignment_id=$3 AND idempotency_key_hash=$4
			FOR SHARE
		`, order.TenantID, order.OrderID, order.AssignmentID, keyHash).Scan(
			&saved.ID, &saved.CapturedAt, &saved.ReceivedAt, &saved.ExpiresAt, &existingFingerprint,
		)
		if err != nil {
			return ProfessionalTrackingLocationUpdate{}, false, err
		}
		if existingFingerprint != encrypted.Fingerprint {
			return ProfessionalTrackingLocationUpdate{}, false, ErrProfessionalTrackingIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ProfessionalTrackingLocationUpdate{}, false, err
		}
		return saved, true, nil
	}
	if err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	if err = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_write", "allowed", "", currentConsent.ID, ""); err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalTrackingLocationUpdate{}, false, err
	}
	return saved, false, nil
}

func (s *Store) ReadProfessionalTrackingLocation(
	ctx context.Context,
	actor Actor,
	orderID, supportGrantID string,
	policy ProfessionalTrackingPolicy,
	cipher ProfessionalTrackingCipher,
	consents *consent.Service,
) (ProfessionalTrackingLocationView, error) {
	if s == nil || s.DB == nil || cipher == nil || consents == nil || ValidateProfessionalTrackingPolicy(policy) != nil {
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	defer tx.Rollback(ctx)
	order, err := s.GetProfessionalTrackingOrderContextTx(ctx, tx, actor.TenantID, strings.TrimSpace(orderID), true)
	if err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	if order.MarketCode != policy.MarketCode || order.Locale != policy.Locale {
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingUnavailable
	}
	grant, authErr := AuthorizeProfessionalTrackingRead(ctx, tx, actor, order, policy, supportGrantID, s)
	if authErr != nil {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "denied", "authorization_denied", "", "")
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationView{}, commitErr
		}
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingAccessDenied
	}
	consentScope := consent.Scope{
		TenantID: order.TenantID,
		MarketID: order.MarketCode,
		Locale: order.Locale,
		Purpose: consent.PurposeProfessionalLocationTracking,
	}
	currentConsent, err := consents.RequireTx(ctx, tx, consentScope, order.ProfessionalIdentityID)
	if err != nil {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "denied", "consent_required", "", grant.ID)
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationView{}, commitErr
		}
		return ProfessionalTrackingLocationView{}, err
	}
	var databaseNow time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	if databaseNow.Before(policy.EffectiveAt.UTC()) || (!policy.ExpiresAt.IsZero() && !databaseNow.Before(policy.ExpiresAt.UTC())) {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "denied", "policy_not_current", currentConsent.ID, grant.ID)
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationView{}, commitErr
		}
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingUnavailable
	}

	var encrypted ProfessionalTrackingCiphertext
	var result ProfessionalTrackingLocationUpdate
	err = tx.QueryRow(ctx, `
		SELECT id,captured_at,received_at,expires_at,key_ref,nonce,ciphertext,content_fingerprint
		FROM professional_location_updates
		WHERE tenant_id=$1 AND order_id=$2 AND assignment_id=$3
		  AND consent_id=$4 AND expires_at>$5
		ORDER BY captured_at DESC,received_at DESC LIMIT 1
		FOR SHARE
	`, order.TenantID, order.OrderID, order.AssignmentID, currentConsent.ID, databaseNow.UTC()).Scan(
		&result.ID, &result.CapturedAt, &result.ReceivedAt, &result.ExpiresAt,
		&encrypted.KeyRef, &encrypted.Nonce, &encrypted.Ciphertext, &encrypted.Fingerprint,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "denied", "location_unavailable", currentConsent.ID, grant.ID)
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationView{}, commitErr
		}
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingUnavailable
	}
	if err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	if result.CapturedAt.After(databaseNow.Add(time.Duration(policy.MaxClockSkewSeconds)*time.Second)) ||
		databaseNow.Sub(result.CapturedAt) > time.Duration(policy.FreshnessSeconds)*time.Second {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "denied", "location_update_stale", currentConsent.ID, grant.ID)
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationView{}, commitErr
		}
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingUnavailable
	}
	point, err := cipher.Decrypt(ctx, ProfessionalTrackingScope{
		TenantID: order.TenantID,
		OrderID: order.OrderID,
		AssignmentID: order.AssignmentID,
		ProfessionalIdentityID: order.ProfessionalIdentityID,
	}, encrypted)
	if err != nil {
		_ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "denied", "decryption_failed", currentConsent.ID, grant.ID)
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return ProfessionalTrackingLocationView{}, commitErr
		}
		return ProfessionalTrackingLocationView{}, ErrProfessionalTrackingUnavailable
	}
	if err = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "location_update_read", "allowed", "", currentConsent.ID, grant.ID); err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalTrackingLocationView{}, err
	}
	return ProfessionalTrackingLocationView{
		Latitude: point.Latitude,
		Longitude: point.Longitude,
		AccuracyMeters: point.AccuracyMeters,
		CapturedAt: point.CapturedAt.UTC(),
		ReceivedAt: result.ReceivedAt.UTC(),
		ExpiresAt: result.ExpiresAt.UTC(),
	}, nil
}

func (s *Store) RecordProfessionalArrivalObservation(
    ctx context.Context,
    actor Actor,
    orderID, idempotencyKey string,
    policy ProfessionalTrackingPolicy,
    consents *consent.Service,
) (ProfessionalArrivalObservationResult, bool, error) {
    idempotencyKey = strings.TrimSpace(idempotencyKey)
    if s == nil || s.DB == nil || consents == nil ||
        len(idempotencyKey) < 16 || len(idempotencyKey) > 200 ||
        ValidateProfessionalTrackingPolicy(policy) != nil {
        return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingUnavailable
    }
    tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    defer tx.Rollback(ctx)

    order, err := s.GetProfessionalTrackingOrderContextTx(ctx, tx, actor.TenantID, strings.TrimSpace(orderID), true)
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    if order.MarketCode != policy.MarketCode || order.Locale != policy.Locale {
        return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingUnavailable
    }
    if err = AuthorizeProfessionalArrivalObservation(actor, order, policy); err != nil {
        _ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "arrival_observation_write", "denied", "authorization_denied", "", "")
        _ = tx.Commit(ctx)
        return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingAccessDenied
    }
    if order.ArrivedAt == nil || order.EnRouteAt == nil || order.ScheduledAt.IsZero() ||
        order.RegionKey == "" || order.RegionKey == "unknown" ||
        order.CategoryCode == "" || order.CategoryCode == "unknown" ||
        (order.TrafficClass != "production" && order.TrafficClass != "demo" && order.TrafficClass != "test") {
        return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingUnavailable
    }
    location, err := time.LoadLocation(order.MarketTimezone)
    if err != nil { return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingUnavailable }
    observedAt := order.ArrivedAt.UTC()
    duration := observedAt.Sub(order.EnRouteAt.UTC())
    if duration < 0 || duration > time.Duration(maxProfessionalTrackingSeconds)*time.Second {
        return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingUnavailable
    }
    durationSeconds := int64(duration.Seconds())
    localScheduled := order.ScheduledAt.In(location)
	scheduledHour := time.Date(localScheduled.Year(), localScheduled.Month(), localScheduled.Day(), localScheduled.Hour(), 0, 0, 0, location)
    consentScope := consent.Scope{
        TenantID: order.TenantID, MarketID: order.MarketCode,
        Locale: order.Locale, Purpose: consent.PurposeProfessionalLocationTracking,
    }
    currentConsent, err := consents.RequireTx(ctx, tx, consentScope, order.ProfessionalIdentityID)
    if err != nil {
        _ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "arrival_observation_write", "denied", "consent_required", "", "")
        if commitErr := tx.Commit(ctx); commitErr != nil {
            return ProfessionalArrivalObservationResult{}, false, commitErr
        }
        return ProfessionalArrivalObservationResult{}, false, err
    }
    var databaseNow time.Time
    if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
        return ProfessionalArrivalObservationResult{}, false, err
    }
    if databaseNow.Before(policy.EffectiveAt.UTC()) || (!policy.ExpiresAt.IsZero() && !databaseNow.Before(policy.ExpiresAt.UTC())) {
        _ = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "arrival_observation_write", "denied", "policy_not_current", currentConsent.ID, "")
        if commitErr := tx.Commit(ctx); commitErr != nil {
            return ProfessionalArrivalObservationResult{}, false, commitErr
        }
        return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingUnavailable
    }

    data := map[string]any{
        "category_code": order.CategoryCode,
        "region_key": order.RegionKey,
        "scheduled_hour": scheduledHour,
        "market_timezone": order.MarketTimezone,
        "source_version": ProfessionalTrackingSourceVersion,
        "consent_policy_version": currentConsent.PolicyVersion,
        "observed_duration_seconds": durationSeconds,
        "observed_at": observedAt,
    }
    requestBytes, err := json.Marshal([]any{
        order.TenantID, order.OrderID, order.AssignmentID, order.ProfessionalIdentityID,
        currentConsent.ID, order.MarketCode, order.TrafficClass, data,
    })
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    requestDigest := sha256.Sum256(requestBytes)
    requestFingerprint := hex.EncodeToString(requestDigest[:])
    keyDigest := sha256.Sum256([]byte(idempotencyKey))
    idempotencyHash := hex.EncodeToString(keyDigest[:])

    var existing ProfessionalArrivalObservationResult
    var existingKeyHash, existingFingerprint string
    err = tx.QueryRow(ctx,
        "SELECT observed_at,duration_seconds,source_version,consent_policy_version,idempotency_key_hash,request_fingerprint "+
            "FROM professional_arrival_observations WHERE tenant_id=$1 AND order_id=$2 AND assignment_id=$3 FOR UPDATE",
        order.TenantID, order.OrderID, order.AssignmentID,
    ).Scan(&existing.ObservedAt, &existing.DurationSeconds, &existing.SourceVersion, &existing.ConsentPolicyVersion,
        &existingKeyHash, &existingFingerprint)
    if err == nil {
        if existingKeyHash != idempotencyHash || existingFingerprint != requestFingerprint {
            return ProfessionalArrivalObservationResult{}, false, ErrProfessionalTrackingIdempotencyConflict
        }
        if err = tx.Commit(ctx); err != nil { return ProfessionalArrivalObservationResult{}, false, err }
        return existing, true, nil
    }
    if !errors.Is(err, pgx.ErrNoRows) { return ProfessionalArrivalObservationResult{}, false, err }

    eventData, err := json.Marshal(data)
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    eventID, err := newID()
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    bucketIdentity := strings.Join([]string{
        order.TenantID, order.MarketCode, order.TrafficClass, order.CategoryCode, order.RegionKey,
        scheduledHour.Format(time.RFC3339), order.MarketTimezone, ProfessionalTrackingSourceVersion, currentConsent.PolicyVersion,
    }, "\x00")
    bucketDigest := sha256.Sum256([]byte(bucketIdentity))
    domainEvent := outbox.DomainEvent{
        ID: eventID, Type: "professional.arrival_observed", Version: 1,
        OccurredAt: observedAt, TenantID: order.TenantID,
        Aggregate: outbox.EventAggregate{Type: "professional_arrival_bucket", ID: hex.EncodeToString(bucketDigest[:])},
        Data: eventData,
        Metadata: map[string]string{"market_code": order.MarketCode, "traffic_class": order.TrafficClass},
    }
    outboxEventID, err := outbox.AppendDomainEvent(ctx, tx, domainEvent)
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    observationID, err := newID()
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    expiresAt := databaseNow.UTC().Add(time.Duration(policy.RetentionSeconds) * time.Second)
    _, err = tx.Exec(ctx,
        "INSERT INTO professional_arrival_observations "+
            "(id,tenant_id,order_id,assignment_id,professional_identity_id,consent_id,market_code,traffic_class,"+
            "category_code,region_key,scheduled_hour,market_timezone,source_version,consent_policy_version,"+
            "observed_at,duration_seconds,expires_at,idempotency_key_hash,request_fingerprint,outbox_event_id) "+
            "VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)",
        observationID, order.TenantID, order.OrderID, order.AssignmentID, order.ProfessionalIdentityID,
        currentConsent.ID, order.MarketCode, order.TrafficClass, order.CategoryCode, order.RegionKey,
        scheduledHour, order.MarketTimezone, ProfessionalTrackingSourceVersion, currentConsent.PolicyVersion,
        observedAt, durationSeconds, expiresAt, idempotencyHash, requestFingerprint, outboxEventID,
    )
    if err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    if err = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "arrival_observation_write", "allowed", "", currentConsent.ID, ""); err != nil {
        return ProfessionalArrivalObservationResult{}, false, err
    }
    if err = tx.Commit(ctx); err != nil { return ProfessionalArrivalObservationResult{}, false, err }
    return ProfessionalArrivalObservationResult{
        ObservedAt: observedAt, DurationSeconds: durationSeconds,
        SourceVersion: ProfessionalTrackingSourceVersion, ConsentPolicyVersion: currentConsent.PolicyVersion,
    }, false, nil
}
