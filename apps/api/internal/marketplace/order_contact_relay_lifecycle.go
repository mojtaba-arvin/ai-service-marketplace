package marketplace

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/contact"
)

func (r *OrderContactRelayRepository) BeginRevoke(ctx context.Context, principal contact.Principal, orderID, sessionID, reasonCode string, now time.Time) (contact.Session, string, error) {
	if !r.available() {
		return contact.Session{}, "", contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return contact.Session{}, "", err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE tenant_id=$1 AND order_id=$2 AND id=$3 FOR UPDATE`,
		principal.TenantID, orderID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return contact.Session{}, "", contact.ErrForbidden
	}
	if err != nil {
		return contact.Session{}, "", err
	}
	if principal.IdentityID != record.Session.InitiatorIdentityID && principal.IdentityID != record.Session.TargetIdentityID {
		return contact.Session{}, "", contact.ErrForbidden
	}
	if record.Session.State == contact.SessionRevoked || record.Session.State == contact.SessionExpired {
		return record.Session, "", tx.Commit(ctx)
	}
	if record.Session.State == contact.SessionPending || record.Session.State == contact.SessionFailed {
		return contact.Session{}, "", contact.ErrConflict
	}
	if record.Session.State == contact.SessionActive {
		if err := r.consumeRateLimitTx(ctx, tx, principal.TenantID, orderID, principal.IdentityID, "revoke", r.Policy, now); err != nil {
			return contact.Session{}, "", err
		}
		_, err = tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='revocation_pending' WHERE id=$1", sessionID)
		if err != nil {
			return contact.Session{}, "", err
		}
		if err := r.appendEvent(ctx, tx, principal.TenantID, orderID, sessionID,
			principal.IdentityID, orderContactRelayOtherParticipant(record.Session, principal.IdentityID), "revoke_requested", reasonCode, "",
			record.Session.PolicyVersion, record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
			return contact.Session{}, "", err
		}
	}
	if record.ProviderSessionID == "" {
		return contact.Session{}, "", contact.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return contact.Session{}, "", err
	}
	record.Session.State = contact.SessionRevocationPending
	return record.Session, record.ProviderSessionID, nil
}

func (r *OrderContactRelayRepository) CompleteRevoke(ctx context.Context, sessionID string, now time.Time) error {
	if !r.available() || sessionID == "" {
		return contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE id=$1 FOR UPDATE`, sessionID))
	if err != nil {
		return err
	}
	if record.Session.State == contact.SessionRevoked || record.Session.State == contact.SessionExpired {
		return tx.Commit(ctx)
	}
	if record.Session.State != contact.SessionRevocationPending {
		return contact.ErrConflict
	}
	_, err = tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='revoked', revoked_at=$2 WHERE id=$1", sessionID, now)
	if err != nil {
		return err
	}
	if err := r.appendEvent(ctx, tx, record.Session.TenantID, record.Session.OrderID, sessionID,
		"", "", "relay_revoked", "", "", record.Session.PolicyVersion,
		record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *OrderContactRelayRepository) BeginExpire(ctx context.Context, principal contact.Principal, orderID, sessionID string, now time.Time) (contact.Session, string, error) {
	if !r.available() {
		return contact.Session{}, "", contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return contact.Session{}, "", err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE tenant_id=$1 AND order_id=$2 AND id=$3 FOR UPDATE`,
		principal.TenantID, orderID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return contact.Session{}, "", contact.ErrForbidden
	}
	if err != nil {
		return contact.Session{}, "", err
	}
	if principal.IdentityID != record.Session.InitiatorIdentityID && principal.IdentityID != record.Session.TargetIdentityID {
		return contact.Session{}, "", contact.ErrForbidden
	}
	if record.Session.State == contact.SessionRevoked || record.Session.State == contact.SessionExpired {
		return record.Session, "", tx.Commit(ctx)
	}
	if record.Session.ExpiresAt.After(now) || record.Session.State == contact.SessionPending || record.Session.State == contact.SessionFailed {
		return contact.Session{}, "", contact.ErrConflict
	}
	if record.Session.State == contact.SessionActive {
		_, err = tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='revocation_pending' WHERE id=$1", sessionID)
		if err != nil {
			return contact.Session{}, "", err
		}
		if err := r.appendEvent(ctx, tx, principal.TenantID, orderID, sessionID,
			principal.IdentityID, orderContactRelayOtherParticipant(record.Session, principal.IdentityID), "expire_requested", "", "",
			record.Session.PolicyVersion, record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
			return contact.Session{}, "", err
		}
	}
	if record.ProviderSessionID == "" {
		return contact.Session{}, "", contact.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return contact.Session{}, "", err
	}
	record.Session.State = contact.SessionRevocationPending
	return record.Session, record.ProviderSessionID, nil
}

func (r *OrderContactRelayRepository) CompleteExpire(ctx context.Context, sessionID string, now time.Time) error {
	if !r.available() || sessionID == "" {
		return contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE id=$1 FOR UPDATE`, sessionID))
	if err != nil {
		return err
	}
	if record.Session.State == contact.SessionExpired || record.Session.State == contact.SessionRevoked {
		return tx.Commit(ctx)
	}
	if record.Session.State != contact.SessionRevocationPending {
		return contact.ErrConflict
	}
	_, err = tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='expired' WHERE id=$1", sessionID)
	if err != nil {
		return err
	}
	if err := r.appendEvent(ctx, tx, record.Session.TenantID, record.Session.OrderID, sessionID,
		"", "", "relay_expired", "", "", record.Session.PolicyVersion,
		record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *OrderContactRelayRepository) RecordProviderFailure(ctx context.Context, sessionID, operation string, now time.Time) error {
	if !r.available() || sessionID == "" {
		return contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE id=$1 FOR UPDATE`, sessionID))
	if err != nil {
		return err
	}
	if err := r.appendEvent(ctx, tx, record.Session.TenantID, record.Session.OrderID, sessionID,
		"", "", "provider_failure", operation, "", record.Session.PolicyVersion,
		record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *OrderContactRelayRepository) ReportAbuse(ctx context.Context, principal contact.Principal, orderID, sessionID, reasonCode string, now time.Time) (contact.Session, string, error) {
	if !r.available() {
		return contact.Session{}, "", contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return contact.Session{}, "", err
	}
	defer tx.Rollback(ctx)
	record, err := scanOrderContactRelayRecord(tx.QueryRow(ctx,
		"SELECT "+orderContactRelaySessionColumns+` WHERE tenant_id=$1 AND order_id=$2 AND id=$3 FOR UPDATE`,
		principal.TenantID, orderID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return contact.Session{}, "", contact.ErrForbidden
	}
	if err != nil {
		return contact.Session{}, "", err
	}
	if principal.IdentityID != record.Session.InitiatorIdentityID && principal.IdentityID != record.Session.TargetIdentityID {
		return contact.Session{}, "", contact.ErrForbidden
	}
	if record.Session.State == contact.SessionRevoked || record.Session.State == contact.SessionExpired {
		if err := r.consumeRateLimitTx(ctx, tx, principal.TenantID, orderID, principal.IdentityID, "abuse", r.Policy, now); err != nil {
			return contact.Session{}, "", err
		}
		if err := r.appendEvent(ctx, tx, principal.TenantID, orderID, sessionID,
			principal.IdentityID, orderContactRelayOtherParticipant(record.Session, principal.IdentityID), "abuse_reported", reasonCode, "",
			record.Session.PolicyVersion, record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
			return contact.Session{}, "", err
		}
		return record.Session, "", tx.Commit(ctx)
	}
	if record.Session.State == contact.SessionPending || record.Session.State == contact.SessionFailed {
		return contact.Session{}, "", contact.ErrConflict
	}
	if err := r.consumeRateLimitTx(ctx, tx, principal.TenantID, orderID, principal.IdentityID, "abuse", r.Policy, now); err != nil {
		return contact.Session{}, "", err
	}
	if record.Session.State == contact.SessionActive {
		_, err = tx.Exec(ctx, "UPDATE order_contact_relay_sessions SET state='revocation_pending' WHERE id=$1", sessionID)
		if err != nil {
			return contact.Session{}, "", err
		}
	}
	if err := r.appendEvent(ctx, tx, principal.TenantID, orderID, sessionID,
		principal.IdentityID, orderContactRelayOtherParticipant(record.Session, principal.IdentityID), "abuse_reported", reasonCode, "",
		record.Session.PolicyVersion, record.Session.RetentionPolicyVersion, "", now, record.Session.RetainUntil); err != nil {
		return contact.Session{}, "", err
	}
	if record.ProviderSessionID == "" {
		return contact.Session{}, "", contact.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return contact.Session{}, "", err
	}
	record.Session.State = contact.SessionRevocationPending
	return record.Session, record.ProviderSessionID, nil
}

func (r *OrderContactRelayRepository) RecordDisclosure(ctx context.Context, record contact.DisclosureRecord) error {
	if !r.available() || record.TenantID == "" || record.OrderID == "" ||
		record.ActorIdentityID == "" || record.TargetIdentityID == "" ||
		record.PolicyVersion == "" || record.DisclosurePolicyVersion == "" ||
		record.RetentionPolicyVersion == "" || !record.RetainUntil.After(record.At) {
		return contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := r.appendEvent(ctx, tx, record.TenantID, record.OrderID, "",
		record.ActorIdentityID, record.TargetIdentityID, "direct_disclosure", record.ReasonCode,
		record.GrantID, record.PolicyVersion, record.RetentionPolicyVersion,
		record.DisclosurePolicyVersion, record.At, record.RetainUntil); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteExpiredContactRelayData applies the explicit per-session retention
// deadline. The transaction-local setting is the only permitted event-delete path.
func (r *OrderContactRelayRepository) DeleteExpiredContactRelayData(ctx context.Context, now time.Time) (int64, error) {
	if r == nil || r.Store == nil || r.Store.DB == nil {
		return 0, contact.ErrUnavailable
	}
	tx, err := r.Store.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('app.order_contact_relay_retention_cleanup','enabled',true)"); err != nil {
		return 0, err
	}
	var deleted int64
	events, err := tx.Exec(ctx, "DELETE FROM order_contact_relay_events WHERE retain_until <= $1", now)
	if err != nil {
		return 0, err
	}
	deleted += events.RowsAffected()
	sessions, err := tx.Exec(ctx, "DELETE FROM order_contact_relay_sessions WHERE retain_until <= $1", now)
	if err != nil {
		return 0, err
	}
	deleted += sessions.RowsAffected()
	limits, err := tx.Exec(ctx, "DELETE FROM order_contact_relay_rate_limits WHERE expires_at <= $1", now)
	if err != nil {
		return 0, err
	}
	deleted += limits.RowsAffected()
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return deleted, nil
}

func orderContactRelayOtherParticipant(session contact.Session, actorID string) string {
	if actorID == session.InitiatorIdentityID {
		return session.TargetIdentityID
	}
	return session.InitiatorIdentityID
}
