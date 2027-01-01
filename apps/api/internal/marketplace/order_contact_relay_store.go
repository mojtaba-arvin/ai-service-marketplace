package marketplace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

const orderContactRelaySessionColumns = `
	id, tenant_id, order_id, market_id, locale, order_state, order_state_version,
	initiator_identity_id, target_identity_id, channel, state,
	provider_session_id, masked_address, policy_version, retention_policy_version,
	customer_consent_purpose, professional_consent_purpose,
	customer_consent_policy_version, professional_consent_policy_version,
	created_at, expires_at, retain_until, revoked_at, idempotency_key, request_hash
FROM order_contact_relay_sessions
`

type orderContactRelayRecord struct {
	Session           contact.Session
	ProviderSessionID string
	RequestHash       string
	IdempotencyKey    string
}

func scanOrderContactRelayRecord(row pgx.Row) (orderContactRelayRecord, error) {
	var record orderContactRelayRecord
	var channel, state string
	var providerID, maskedAddress pgtype.Text
	var revokedAt pgtype.Timestamptz
	err := row.Scan(
		&record.Session.ID, &record.Session.TenantID, &record.Session.OrderID,
		&record.Session.MarketID, &record.Session.Locale, &record.Session.OrderState,
		&record.Session.StateVersion, &record.Session.InitiatorIdentityID,
		&record.Session.TargetIdentityID, &channel, &state, &providerID,
		&maskedAddress, &record.Session.PolicyVersion, &record.Session.RetentionPolicyVersion,
		&record.Session.CustomerConsentPurpose, &record.Session.ProfessionalConsentPurpose,
		&record.Session.CustomerConsentPolicyVersion, &record.Session.ProfessionalConsentPolicyVersion,
		&record.Session.CreatedAt, &record.Session.ExpiresAt, &record.Session.RetainUntil,
		&revokedAt, &record.IdempotencyKey, &record.RequestHash,
	)
	if err != nil {
		return orderContactRelayRecord{}, err
	}
	record.Session.Channel = contact.Channel(channel)
	record.Session.State = contact.SessionState(state)
	if providerID.Valid {
		record.ProviderSessionID = providerID.String
	}
	if maskedAddress.Valid {
		record.Session.MaskedAddress = maskedAddress.String
	}
	if revokedAt.Valid {
		value := revokedAt.Time
		record.Session.RevokedAt = &value
	}
	return record, nil
}

func (r *OrderContactRelayRepository) appendEvent(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, orderID, sessionID, actorID, targetID, action, reasonCode, grantID,
	policyVersion, retentionPolicyVersion, disclosurePolicyVersion string,
	at, retainUntil time.Time,
) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO order_contact_relay_events(
			tenant_id, order_id, session_id, actor_identity_id, target_identity_id,
			action, reason_code, grant_id, policy_version, retention_policy_version,
			disclosure_policy_version, created_at, retain_until
		)
		VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),
		       $6,NULLIF($7,''),NULLIF($8,''),$9,$10,NULLIF($11,''),$12,$13)
	`, tenantID, orderID, sessionID, actorID, targetID, action, reasonCode,
		grantID, policyVersion, retentionPolicyVersion, disclosurePolicyVersion, at, retainUntil)
	return err
}

func (r *OrderContactRelayRepository) consumeRateLimitTx(
	ctx context.Context, tx pgx.Tx, tenantID, orderID, identityID, operation string,
	policy contact.Policy, now time.Time,
) error {
	if policy.RateLimitCount < 1 || policy.RateLimitWindow <= 0 {
		return contact.ErrUnavailable
	}
	windowStart := now.Truncate(policy.RateLimitWindow)
	windowExpires := windowStart.Add(policy.RateLimitWindow)
	var count int
	err := tx.QueryRow(ctx, `
		INSERT INTO order_contact_relay_rate_limits(
			tenant_id, order_id, identity_id, operation, window_started_at, request_count, expires_at
		)
		VALUES($1,$2,$3,$4,$5,1,$6)
		ON CONFLICT(tenant_id,order_id,identity_id,operation,window_started_at)
		DO UPDATE SET request_count=order_contact_relay_rate_limits.request_count+1
		RETURNING request_count
	`, tenantID, orderID, identityID, operation, windowStart, windowExpires).Scan(&count)
	if err != nil {
		return err
	}
	if count > policy.RateLimitCount {
		return contact.ErrRateLimited
	}
	return nil
}

func (r *OrderContactRelayRepository) Reserve(ctx context.Context, reservation contact.Reservation, policy contact.Policy) (contact.Reservation, bool, error) {
	if !r.available() {
		return contact.Reservation{}, false, contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return contact.Reservation{}, false, err
	}
	defer tx.Rollback(ctx)
	if err := r.validateReservationTx(ctx, tx, reservation, policy); err != nil {
		return contact.Reservation{}, false, err
	}

	existing, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE tenant_id=$1 AND order_id=$2 AND initiator_identity_id=$3 AND idempotency_key=$4 FOR UPDATE`,
		reservation.TenantID, reservation.OrderID, reservation.InitiatorIdentityID, reservation.IdempotencyKey))
	if err == nil {
		if existing.IdempotencyKey != reservation.IdempotencyKey || existing.RequestHash != reservation.RequestHash ||
			existing.Session.PolicyVersion != reservation.PolicyVersion ||
			existing.Session.CustomerConsentPolicyVersion != reservation.CustomerConsentPolicyVersion ||
			existing.Session.ProfessionalConsentPolicyVersion != reservation.ProfessionalConsentPolicyVersion {
			return contact.Reservation{}, false, contact.ErrConflict
		}
		if existing.Session.State == contact.SessionActive {
			if existing.Session.ExpiresAt.After(reservation.CreatedAt) {
				return contact.Reservation{ID: existing.Session.ID, Session: &existing.Session}, true, tx.Commit(ctx)
			}
			_, err := tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='expired' WHERE id=$1", existing.Session.ID)
			if err != nil {
				return contact.Reservation{}, false, err
			}
			if err := r.appendEvent(ctx, tx, reservation.TenantID, reservation.OrderID, existing.Session.ID,
				reservation.InitiatorIdentityID, reservation.TargetIdentityID, "relay_expired", "", "",
				existing.Session.PolicyVersion, existing.Session.RetentionPolicyVersion, "",
				reservation.CreatedAt, existing.Session.RetainUntil); err != nil {
				return contact.Reservation{}, false, err
			}
			existing.Session.State = contact.SessionExpired
			return contact.Reservation{ID: existing.Session.ID, Session: &existing.Session}, true, tx.Commit(ctx)
		}
		if existing.Session.State == contact.SessionPending {
			return contact.Reservation{}, false, contact.ErrConflict
		}
		if existing.Session.State == contact.SessionFailed {
			return contact.Reservation{}, false, contact.ErrProviderUnavailable
		}
		return contact.Reservation{ID: existing.Session.ID, Session: &existing.Session}, true, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return contact.Reservation{}, false, err
	}

	if err := r.consumeRateLimitTx(ctx, tx, reservation.TenantID, reservation.OrderID, reservation.InitiatorIdentityID, "start", policy, reservation.CreatedAt); err != nil {
		return contact.Reservation{}, false, fmt.Errorf("consume relay start rate limit: %w", err)
	}
	var activeCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)
		FROM order_contact_relay_sessions
		WHERE tenant_id=$1 AND order_id=$2
		  AND state IN ('pending','active','revocation_pending')
		  AND expires_at>$3
	`, reservation.TenantID, reservation.OrderID, reservation.CreatedAt).Scan(&activeCount); err != nil {
		return contact.Reservation{}, false, err
	}
	if activeCount >= policy.MaxActiveSessionsPerOrder {
		return contact.Reservation{}, false, contact.ErrActiveSessionLimit
	}
	id, err := newID()
	if err != nil {
		return contact.Reservation{}, false, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO order_contact_relay_sessions(
			id, tenant_id, order_id, initiator_identity_id, target_identity_id,
			market_id, locale, order_state, order_state_version, channel, state,
			policy_version, retention_policy_version, customer_consent_purpose,
			professional_consent_purpose, customer_consent_policy_version,
			professional_consent_policy_version, idempotency_key, request_hash,
			created_at, expires_at, retain_until
		)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)
	`, id, reservation.TenantID, reservation.OrderID, reservation.InitiatorIdentityID,
		reservation.TargetIdentityID, reservation.MarketID, reservation.Locale, reservation.OrderState,
		reservation.StateVersion, string(reservation.Channel), reservation.PolicyVersion,
		reservation.RetentionPolicyVersion, reservation.CustomerConsentPurpose,
		reservation.ProfessionalConsentPurpose, reservation.CustomerConsentPolicyVersion,
		reservation.ProfessionalConsentPolicyVersion, reservation.IdempotencyKey,
		reservation.RequestHash, reservation.CreatedAt, reservation.ExpiresAt, reservation.RetainUntil)
	if err != nil {
		return contact.Reservation{}, false, err
	}
	if err := r.appendEvent(ctx, tx, reservation.TenantID, reservation.OrderID, id,
		reservation.InitiatorIdentityID, reservation.TargetIdentityID, "relay_reserved", "",
		"", reservation.PolicyVersion, reservation.RetentionPolicyVersion, "",
		reservation.CreatedAt, reservation.RetainUntil); err != nil {
		return contact.Reservation{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return contact.Reservation{}, false, err
	}
	reservation.ID = id
	return reservation, false, nil
}

func (r *OrderContactRelayRepository) Complete(ctx context.Context, reservation contact.Reservation, providerSession contact.ProviderSession, policy contact.Policy) (contact.Session, error) {
	if !r.available() || reservation.ID == "" {
		return contact.Session{}, contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return contact.Session{}, err
	}
	defer tx.Rollback(ctx)
	if err := r.validateReservationTx(ctx, tx, reservation, policy); err != nil {
		return contact.Session{}, err
	}
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE id=$1 AND tenant_id=$2 AND state='pending' FOR UPDATE`,
		reservation.ID, reservation.TenantID))
	if err != nil {
		return contact.Session{}, err
	}
	if record.Session.OrderID != reservation.OrderID ||
		record.Session.MarketID != reservation.MarketID || record.Session.Locale != reservation.Locale ||
		record.Session.OrderState != reservation.OrderState || record.Session.StateVersion != reservation.StateVersion ||
		record.IdempotencyKey != reservation.IdempotencyKey || record.RequestHash != reservation.RequestHash ||
		record.Session.InitiatorIdentityID != reservation.InitiatorIdentityID ||
		record.Session.TargetIdentityID != reservation.TargetIdentityID ||
		record.Session.PolicyVersion != reservation.PolicyVersion ||
		record.Session.RetentionPolicyVersion != reservation.RetentionPolicyVersion ||
		record.Session.CustomerConsentPolicyVersion != reservation.CustomerConsentPolicyVersion ||
		record.Session.ProfessionalConsentPolicyVersion != reservation.ProfessionalConsentPolicyVersion ||
		record.Session.CustomerConsentPurpose != reservation.CustomerConsentPurpose ||
		record.Session.ProfessionalConsentPurpose != reservation.ProfessionalConsentPurpose ||
		!providerSession.ExpiresAt.After(reservation.CreatedAt) ||
		providerSession.ExpiresAt.After(reservation.ExpiresAt) {
		return contact.Session{}, contact.ErrConflict
	}
	now := r.now()
	_, err = tx.Exec(ctx, `
		UPDATE order_contact_relay_sessions
		SET state='active', provider_session_id=$2, masked_address=$3, expires_at=$4
		WHERE id=$1 AND state='pending'
	`, reservation.ID, providerSession.ID, providerSession.MaskedAddress, providerSession.ExpiresAt)
	if err != nil {
		return contact.Session{}, err
	}
	if err := r.appendEvent(ctx, tx, reservation.TenantID, reservation.OrderID, reservation.ID,
		reservation.InitiatorIdentityID, reservation.TargetIdentityID, "relay_activated", "",
		"", reservation.PolicyVersion, reservation.RetentionPolicyVersion, "",
		now, reservation.RetainUntil); err != nil {
		return contact.Session{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return contact.Session{}, err
	}
	record.Session.State = contact.SessionActive
	record.Session.MaskedAddress = providerSession.MaskedAddress
	record.Session.ExpiresAt = providerSession.ExpiresAt
	return record.Session, nil
}

func (r *OrderContactRelayRepository) Fail(ctx context.Context, reservation contact.Reservation, reasonCode string) error {
	if !r.available() || reservation.ID == "" {
		return contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE id=$1 AND tenant_id=$2 FOR UPDATE`,
		reservation.ID, reservation.TenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if record.Session.State != contact.SessionPending {
		return tx.Commit(ctx)
	}
	if record.Session.OrderID != reservation.OrderID ||
		record.Session.InitiatorIdentityID != reservation.InitiatorIdentityID ||
		record.Session.TargetIdentityID != reservation.TargetIdentityID ||
		record.IdempotencyKey != reservation.IdempotencyKey ||
		record.RequestHash != reservation.RequestHash {
		return contact.ErrConflict
	}
	_, err = tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='failed' WHERE id=$1", reservation.ID)
	if err != nil {
		return err
	}
	if err := r.appendEvent(ctx, tx, reservation.TenantID, reservation.OrderID, reservation.ID,
		reservation.InitiatorIdentityID, reservation.TargetIdentityID, "relay_failed", reasonCode,
		"", reservation.PolicyVersion, reservation.RetentionPolicyVersion, "",
		r.now(), reservation.RetainUntil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
