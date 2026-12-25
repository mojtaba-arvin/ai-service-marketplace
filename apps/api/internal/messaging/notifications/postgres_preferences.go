package notifications

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrPreferenceScopeInvalid = errors.New("invalid transactional notification preference scope")
	ErrPreferenceMembershipUnavailable = errors.New("active customer membership is required")
)

// PostgresTransactionalPreferenceStore persists only transactional delivery
// preferences. Marketing consent remains in the platform consent service.
type PostgresTransactionalPreferenceStore struct {
	DB *pgxpool.Pool
}

var _ TransactionalPreferenceReader = (*PostgresTransactionalPreferenceStore)(nil)

func NewPostgresTransactionalPreferenceStore(db *pgxpool.Pool) *PostgresTransactionalPreferenceStore {
	return &PostgresTransactionalPreferenceStore{DB: db}
}

func validPreferenceScope(tenantID, recipientID, marketID, locale string) bool {
	return strings.TrimSpace(tenantID) == tenantID && tenantID != "" && len(tenantID) <= 120 &&
		strings.TrimSpace(recipientID) == recipientID && recipientID != "" && len(recipientID) <= 120 &&
		marketPattern.MatchString(marketID) && localePattern.MatchString(locale)
}

// CurrentTransactionalEnabled returns configured=false when no explicit
// preference exists or the recipient no longer has an active customer
// membership in this tenant. It never supplies a default opt-in.
func (s *PostgresTransactionalPreferenceStore) CurrentTransactionalEnabled(
	ctx context.Context, tenantID, recipientID, marketID, locale string,
) (enabled bool, configured bool, err error) {
	if s == nil || s.DB == nil || !validPreferenceScope(tenantID, recipientID, marketID, locale) {
		return false, false, ErrPreferenceScopeInvalid
	}
	err = s.DB.QueryRow(ctx, `
		SELECT p.enabled
		FROM notification_transactional_preferences p
		JOIN markets market ON market.code=p.market_id AND market.enabled=true
		JOIN market_locales locale ON locale.market_code=p.market_id AND locale.locale=p.locale
		JOIN identity_memberships m
		  ON m.id=p.subject_membership_id
		 AND m.identity_id=p.subject_identity_id
		 AND m.tenant_id=p.tenant_id
		 AND m.role IN ('customer','professional')
		 AND m.status='active'
		WHERE p.tenant_id=$1 AND p.subject_identity_id=$2
		  AND p.market_id=$3 AND p.locale=$4
	`, tenantID, recipientID, marketID, locale).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return enabled, true, nil
}

// SetTransactionalEnabled records a preference and an immutable audit event
// atomically. The authenticated subject can update only their own exact scope.
func (s *PostgresTransactionalPreferenceStore) SetTransactionalEnabled(
	ctx context.Context, tenantID, recipientID, marketID, locale string, enabled bool,
) error {
	if s == nil || s.DB == nil || !validPreferenceScope(tenantID, recipientID, marketID, locale) {
		return ErrPreferenceScopeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var marketAvailable bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM markets m
			JOIN market_locales l ON l.market_code=m.code
			WHERE m.code=$1 AND m.enabled=true AND l.locale=$2
		)
	`, marketID, locale).Scan(&marketAvailable)
	if err != nil {
		return err
	}
	if !marketAvailable {
		return ErrPreferenceScopeInvalid
	}

	var membershipID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role IN ('customer','professional') AND status='active'
		FOR SHARE
	`, recipientID, tenantID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPreferenceMembershipUnavailable
	}
	if err != nil {
		return err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO notification_transactional_preferences
			(tenant_id, subject_identity_id, subject_membership_id, market_id, locale, enabled)
		VALUES($1,$2,$3,$4,$5,$6)
		ON CONFLICT (tenant_id, subject_identity_id, market_id, locale)
		DO UPDATE SET enabled=EXCLUDED.enabled, subject_membership_id=EXCLUDED.subject_membership_id,
			updated_at=now()
	`, tenantID, recipientID, membershipID, marketID, locale, enabled)
	if err != nil {
		return err
	}

	var raw [16]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return err
	}
	eventID := hex.EncodeToString(raw[:])
	_, err = tx.Exec(ctx, `
		INSERT INTO notification_transactional_preference_events
			(id, tenant_id, subject_identity_id, market_id, locale, enabled, actor_identity_id)
		VALUES($1,$2,$3,$4,$5,$6,$3)
	`, eventID, tenantID, recipientID, marketID, locale, enabled)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
