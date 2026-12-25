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
	ErrPreferenceMembershipUnavailable = errors.New("active customer or professional membership is required")
)

// PostgresTransactionalPreferenceStore persists only transactional delivery
// preferences. Marketing consent remains in the platform consent service.
type PostgresTransactionalPreferenceStore struct {
	DB *pgxpool.Pool
}

var _ TransactionalPreferenceStore = (*PostgresTransactionalPreferenceStore)(nil)
var _ TransactionalPreferenceReader = (*PostgresTransactionalPreferenceStore)(nil)

func NewPostgresTransactionalPreferenceStore(db *pgxpool.Pool) *PostgresTransactionalPreferenceStore {
	return &PostgresTransactionalPreferenceStore{DB: db}
}

func validPreferenceScope(tenantID, recipientID, marketID, locale string) bool {
	return strings.TrimSpace(tenantID) == tenantID && tenantID != "" && len(tenantID) <= 120 &&
		strings.TrimSpace(recipientID) == recipientID && recipientID != "" && len(recipientID) <= 120 &&
		marketPattern.MatchString(marketID) && localePattern.MatchString(locale)
}

// ValidateTransactionalScope accepts only the market's persisted default locale.
// It never guesses from request headers, phone metadata, or a supported-locale list.
func (s *PostgresTransactionalPreferenceStore) ValidateTransactionalScope(
	ctx context.Context, marketID, locale string,
) error {
	if s == nil || s.DB == nil || !marketPattern.MatchString(marketID) || !localePattern.MatchString(locale) {
		return ErrPreferenceScopeInvalid
	}
	var defaultLocale string
	err := s.DB.QueryRow(ctx, `
		SELECT default_locale FROM markets WHERE code=$1 AND enabled=true
	`, marketID).Scan(&defaultLocale)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && defaultLocale != locale {
		return ErrPreferenceScopeInvalid
	}
	return err
}

// CurrentTransactionalEnabled returns configured=false when no explicit
// preference exists or the recipient no longer has an active customer or
// professional membership in this tenant. It never supplies a default opt-in.
func (s *PostgresTransactionalPreferenceStore) CurrentTransactionalEnabled(
	ctx context.Context, tenantID, recipientID, marketID, locale string,
) (enabled bool, configured bool, err error) {
	if s == nil || s.DB == nil || !validPreferenceScope(tenantID, recipientID, marketID, locale) {
		return false, false, ErrPreferenceScopeInvalid
	}
	err = s.DB.QueryRow(ctx, `
		SELECT p.enabled
		FROM notification_transactional_preferences p
		JOIN markets market ON market.code=p.market_id AND market.default_locale=p.locale AND market.enabled=true
		WHERE p.tenant_id=$1 AND p.subject_identity_id=$2
		  AND p.market_id=$3 AND p.locale=$4
		  AND EXISTS (
			SELECT 1 FROM identity_memberships m
			WHERE m.identity_id=p.subject_identity_id AND m.tenant_id=p.tenant_id
			  AND m.role IN ('customer','professional') AND m.status='active'
		  )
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
	ctx context.Context, tenantID, recipientID, actorRole, marketID, locale string, enabled bool,
) error {
	if s == nil || s.DB == nil || !validPreferenceScope(tenantID, recipientID, marketID, locale) ||
		(actorRole != "customer" && actorRole != "professional") {
		return ErrPreferenceScopeInvalid
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var defaultLocale string
	err = tx.QueryRow(ctx, `
		SELECT default_locale FROM markets WHERE code=$1 AND enabled=true FOR SHARE
	`, marketID).Scan(&defaultLocale)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && defaultLocale != locale {
		return ErrPreferenceScopeInvalid
	}
	if err != nil {
		return err
	}

	var membershipID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role=$3 AND status='active'
		ORDER BY id LIMIT 1 FOR SHARE
	`, recipientID, tenantID, actorRole).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPreferenceMembershipUnavailable
	}
	if err != nil {
		return err
	}

	var persisted bool
	err = tx.QueryRow(ctx, `
		INSERT INTO notification_transactional_preferences
			(tenant_id, subject_identity_id, market_id, locale, enabled)
		VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (tenant_id, subject_identity_id, market_id, locale)
		DO UPDATE SET enabled=EXCLUDED.enabled, updated_at=clock_timestamp()
		WHERE notification_transactional_preferences.enabled IS DISTINCT FROM EXCLUDED.enabled
		RETURNING enabled
	`, tenantID, recipientID, marketID, locale, enabled).Scan(&persisted)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Commit(ctx)
	}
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
			(id, tenant_id, subject_identity_id, market_id, locale, enabled, actor_identity_id, actor_role)
		VALUES($1,$2,$3,$4,$5,$6,$3,$7)
	`, eventID, tenantID, recipientID, marketID, locale, persisted, actorRole)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
