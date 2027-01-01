package consent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	DB *pgxpool.Pool
}

var _ Repository = (*PostgresRepository)(nil)

func NewPostgresRepository(db *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{DB: db}
}

type rowScanner interface {
	Scan(dest ...any) error
}

const consentColumns = `id, tenant_id, subject_identity_id, market_id, locale, purpose,
	policy_version, policy_published_at, document_sha256, grant_actor_identity_id,
	grant_source, granted_at, revoked_at, revoked_by_identity_id, revocation_reason`

func scanConsent(row rowScanner) (Consent, error) {
	var value Consent
	var revokedAt pgtype.Timestamptz
	var revokedBy, reason pgtype.Text
	err := row.Scan(
		&value.ID, &value.TenantID, &value.SubjectID, &value.MarketID, &value.Locale,
		&value.Purpose, &value.PolicyVersion, &value.PolicyPublishedAt, &value.DocumentSHA256,
		&value.GrantActorID, &value.GrantSource, &value.GrantedAt, &revokedAt, &revokedBy, &reason,
	)
	if err != nil {
		return Consent{}, err
	}
	if revokedAt.Valid {
		at := revokedAt.Time
		value.RevokedAt = &at
	}
	if revokedBy.Valid {
		value.RevokedBy = revokedBy.String
	}
	if reason.Valid {
		value.RevocationReason = reason.String
	}
	return value, nil
}

func loadConsent(ctx context.Context, tx pgx.Tx, tenantID, consentID string) (Consent, error) {
	return scanConsent(tx.QueryRow(ctx, `SELECT `+consentColumns+`
		FROM consent_grants WHERE tenant_id=$1 AND id=$2`, tenantID, consentID))
}

type idempotencyOutcome struct {
	ConsentID string
	Action EventAction
	RequestSHA256 string
}

func loadIdempotencyOutcome(ctx context.Context, tx pgx.Tx, tenantID, actorID, key string) (idempotencyOutcome, error) {
	var outcome idempotencyOutcome
	var action string
	err := tx.QueryRow(ctx, `
		SELECT consent_id, action, request_sha256
		FROM consent_events
		WHERE tenant_id=$1 AND actor_identity_id=$2 AND idempotency_key=$3
		FOR UPDATE
	`, tenantID, actorID, key).Scan(&outcome.ConsentID, &action, &outcome.RequestSHA256)
	outcome.Action = EventAction(action)
	return outcome, err
}

func newConsentID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func uniqueConflict(err error) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) && postgresError.Code == "23505"
}

// Grant appends the immutable grant event and creates its current projection in
// one transaction. The membership row is locked and must still be active with
// the role required by the exact consent purpose.
func (r *PostgresRepository) Grant(ctx context.Context, consent Consent, idempotencyKey, requestSHA256 string) (Consent, bool, error) {
	scope := Scope{TenantID: consent.TenantID, MarketID: consent.MarketID, Locale: consent.Locale, Purpose: consent.Purpose}
	if r == nil || r.DB == nil || !scope.valid() || !validIdentifier(consent.SubjectID) ||
		!validIdentifier(consent.GrantActorID) || consent.GrantActorID != consent.SubjectID ||
		consent.GrantSource != expectedGrantSourceForPurpose(consent.Purpose) || !versionPattern.MatchString(consent.PolicyVersion) ||
		!digestPattern.MatchString(consent.DocumentSHA256) || consent.PolicyPublishedAt.IsZero() ||
		consent.GrantedAt.IsZero() || consent.GrantedAt.Before(consent.PolicyPublishedAt) ||
		!validIdempotencyKey(idempotencyKey) || !digestPattern.MatchString(requestSHA256) {
		return Consent{}, false, ErrInvalidRequest
	}

	tx, err := r.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Consent{}, false, err
	}
	defer tx.Rollback(ctx)

	membershipRole := "customer"
	if consent.Purpose == PurposeProfessionalLocationTracking || consent.Purpose == PurposeOrderContactRelayProfessional {
		membershipRole = "professional"
	}
	var membershipID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role=$3 AND status='active'
		FOR SHARE
	`, consent.SubjectID, consent.TenantID, membershipRole).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Consent{}, false, ErrUnauthorized
	}
	if err != nil {
		return Consent{}, false, err
	}

	consentID, err := newConsentID()
	if err != nil {
		return Consent{}, false, err
	}
	eventID, err := newConsentID()
	if err != nil {
		return Consent{}, false, err
	}
	var insertedEventID string
	err = tx.QueryRow(ctx, `
		INSERT INTO consent_events
			(id, consent_id, tenant_id, subject_identity_id, market_id, locale, purpose,
			 policy_version, policy_published_at, document_sha256, action, actor_identity_id,
			 source, reason, idempotency_key, request_sha256, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'granted',$4,$11,NULL,$12,$13,$14)
		ON CONFLICT (tenant_id, actor_identity_id, idempotency_key) DO NOTHING
		RETURNING id
	`, eventID, consentID, consent.TenantID, consent.SubjectID, consent.MarketID, consent.Locale,
		consent.Purpose, consent.PolicyVersion, consent.PolicyPublishedAt, consent.DocumentSHA256,
		consent.GrantSource, idempotencyKey, requestSHA256, consent.GrantedAt).Scan(&insertedEventID)
	if errors.Is(err, pgx.ErrNoRows) {
		outcome, lookupErr := loadIdempotencyOutcome(ctx, tx, consent.TenantID, consent.GrantActorID, idempotencyKey)
		if lookupErr != nil {
			return Consent{}, false, lookupErr
		}
		if outcome.Action != EventGranted || outcome.RequestSHA256 != requestSHA256 {
			return Consent{}, false, ErrConflict
		}
		existing, lookupErr := loadConsent(ctx, tx, consent.TenantID, outcome.ConsentID)
		if lookupErr != nil {
			return Consent{}, false, lookupErr
		}
		if err = tx.Commit(ctx); err != nil {
			return Consent{}, false, err
		}
		return existing, true, nil
	}
	if err != nil {
		return Consent{}, false, err
	}

	consent.ID = consentID
	_, err = tx.Exec(ctx, `
		INSERT INTO consent_grants
			(id, tenant_id, subject_identity_id, subject_membership_id, market_id, locale, purpose,
			 policy_version, policy_published_at, document_sha256, grant_actor_identity_id,
			 grant_source, granted_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
	`, consent.ID, consent.TenantID, consent.SubjectID, membershipID, consent.MarketID, consent.Locale,
		consent.Purpose, consent.PolicyVersion, consent.PolicyPublishedAt, consent.DocumentSHA256,
		consent.GrantActorID, consent.GrantSource, consent.GrantedAt)
	if err != nil {
		if uniqueConflict(err) {
			return Consent{}, false, ErrConflict
		}
		return Consent{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Consent{}, false, err
	}
	return consent, false, nil
}

// Revoke appends the subject's revocation event and updates only the revocation
// projection in one transaction. It intentionally does not require an active
// customer membership or current policy; a signed-in subject can always
// withdraw their own consent after a market or membership is disabled.
func (r *PostgresRepository) Revoke(ctx context.Context, scope Scope, subjectID, consentID, actorID, reason string, at time.Time, idempotencyKey, requestSHA256 string) (Consent, bool, error) {
	reason = strings.TrimSpace(reason)
	if r == nil || r.DB == nil || !scope.valid() || !validIdentifier(subjectID) ||
		!validIdentifier(consentID) || actorID != subjectID || reason == "" || len(reason) > 500 ||
		at.IsZero() || !validIdempotencyKey(idempotencyKey) || !digestPattern.MatchString(requestSHA256) {
		return Consent{}, false, ErrInvalidRequest
	}

	tx, err := r.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Consent{}, false, err
	}
	defer tx.Rollback(ctx)

	outcome, err := loadIdempotencyOutcome(ctx, tx, scope.TenantID, actorID, idempotencyKey)
	if err == nil {
		if outcome.Action != EventRevoked || outcome.RequestSHA256 != requestSHA256 {
			return Consent{}, false, ErrConflict
		}
		existing, lookupErr := loadConsent(ctx, tx, scope.TenantID, outcome.ConsentID)
		if lookupErr != nil {
			return Consent{}, false, lookupErr
		}
		if err = tx.Commit(ctx); err != nil {
			return Consent{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Consent{}, false, err
	}

	current, err := scanConsent(tx.QueryRow(ctx, `SELECT `+consentColumns+`
		FROM consent_grants
		WHERE id=$1 AND tenant_id=$2 AND subject_identity_id=$3
		  AND market_id=$4 AND locale=$5 AND purpose=$6
		FOR UPDATE
	`, consentID, scope.TenantID, subjectID, scope.MarketID, scope.Locale, scope.Purpose))
	if errors.Is(err, pgx.ErrNoRows) {
		return Consent{}, false, ErrNotFound
	}
	if err != nil {
		return Consent{}, false, err
	}

	// Recheck after the row lock so concurrent retries with the same key replay
	// the first committed outcome instead of reporting a false lifecycle conflict.
	outcome, err = loadIdempotencyOutcome(ctx, tx, scope.TenantID, actorID, idempotencyKey)
	if err == nil {
		if outcome.Action != EventRevoked || outcome.RequestSHA256 != requestSHA256 || outcome.ConsentID != consentID {
			return Consent{}, false, ErrConflict
		}
		existing, lookupErr := loadConsent(ctx, tx, scope.TenantID, outcome.ConsentID)
		if lookupErr != nil {
			return Consent{}, false, lookupErr
		}
		if err = tx.Commit(ctx); err != nil {
			return Consent{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Consent{}, false, err
	}
	if current.RevokedAt != nil {
		return Consent{}, false, ErrConflict
	}

	eventID, err := newConsentID()
	if err != nil {
		return Consent{}, false, err
	}
	var insertedEventID string
	err = tx.QueryRow(ctx, `
		INSERT INTO consent_events
			(id, consent_id, tenant_id, subject_identity_id, market_id, locale, purpose,
			 policy_version, policy_published_at, document_sha256, action, actor_identity_id,
			 source, reason, idempotency_key, request_sha256, created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'revoked',$4,NULL,$11,$12,$13,$14)
		ON CONFLICT (tenant_id, actor_identity_id, idempotency_key) DO NOTHING
		RETURNING id
	`, eventID, consentID, scope.TenantID, subjectID, scope.MarketID, scope.Locale,
		scope.Purpose, current.PolicyVersion, current.PolicyPublishedAt, current.DocumentSHA256,
		reason, idempotencyKey, requestSHA256, at).Scan(&insertedEventID)
	if errors.Is(err, pgx.ErrNoRows) {
		outcome, lookupErr := loadIdempotencyOutcome(ctx, tx, scope.TenantID, actorID, idempotencyKey)
		if lookupErr != nil {
			return Consent{}, false, lookupErr
		}
		if outcome.Action != EventRevoked || outcome.RequestSHA256 != requestSHA256 || outcome.ConsentID != consentID {
			return Consent{}, false, ErrConflict
		}
		existing, lookupErr := loadConsent(ctx, tx, scope.TenantID, outcome.ConsentID)
		if lookupErr != nil {
			return Consent{}, false, lookupErr
		}
		if err = tx.Commit(ctx); err != nil {
			return Consent{}, false, err
		}
		return existing, true, nil
	}
	if err != nil {
		return Consent{}, false, err
	}

	tag, err := tx.Exec(ctx, `
		UPDATE consent_grants
		SET revoked_at=$1, revoked_by_identity_id=$2, revocation_reason=$3
		WHERE id=$4 AND tenant_id=$5 AND revoked_at IS NULL
	`, at, actorID, reason, consentID, scope.TenantID)
	if err != nil {
		return Consent{}, false, err
	}
	if tag.RowsAffected() != 1 {
		return Consent{}, false, ErrConflict
	}
	current.RevokedAt = &at
	current.RevokedBy = actorID
	current.RevocationReason = reason
	if err = tx.Commit(ctx); err != nil {
		return Consent{}, false, err
	}
	return current, false, nil
}

func (r *PostgresRepository) Current(ctx context.Context, scope Scope, subjectID string) (Consent, error) {
	if r == nil || r.DB == nil || !scope.valid() || !validIdentifier(subjectID) {
		return Consent{}, ErrInvalidRequest
	}
	value, err := scanConsent(r.DB.QueryRow(ctx, `SELECT `+consentColumns+`
		FROM consent_grants
		WHERE tenant_id=$1 AND subject_identity_id=$2 AND market_id=$3 AND locale=$4 AND purpose=$5
		ORDER BY granted_at DESC, id DESC
		LIMIT 1
	`, scope.TenantID, subjectID, scope.MarketID, scope.Locale, scope.Purpose))
	if errors.Is(err, pgx.ErrNoRows) {
		return Consent{}, ErrNotFound
	}
	return value, err
}

// CurrentTx locks the latest consent projection for the caller's transaction.
func (r *PostgresRepository) CurrentTx(ctx context.Context, tx pgx.Tx, scope Scope, subjectID string) (Consent, error) {
	if r == nil || r.DB == nil || tx == nil || !scope.valid() || !validIdentifier(subjectID) {
		return Consent{}, ErrInvalidRequest
	}
	value, err := scanConsent(tx.QueryRow(ctx, `SELECT `+consentColumns+`
		FROM consent_grants
		WHERE tenant_id=$1 AND subject_identity_id=$2 AND market_id=$3 AND locale=$4 AND purpose=$5
		ORDER BY granted_at DESC, id DESC
		LIMIT 1
		FOR SHARE
	`, scope.TenantID, subjectID, scope.MarketID, scope.Locale, scope.Purpose))
	if errors.Is(err, pgx.ErrNoRows) {
		return Consent{}, ErrNotFound
	}
	return value, err
}

func (r *PostgresRepository) Events(ctx context.Context, scope Scope, subjectID string) ([]Event, error) {
	if r == nil || r.DB == nil || !scope.valid() || !validIdentifier(subjectID) {
		return nil, ErrInvalidRequest
	}
	rows, err := r.DB.Query(ctx, `
		SELECT id, consent_id, tenant_id, subject_identity_id, market_id, locale, purpose,
			policy_version, policy_published_at, document_sha256, action, actor_identity_id,
			source, reason, created_at
		FROM consent_events
		WHERE tenant_id=$1 AND subject_identity_id=$2 AND market_id=$3 AND locale=$4 AND purpose=$5
		ORDER BY created_at, id
	`, scope.TenantID, subjectID, scope.MarketID, scope.Locale, scope.Purpose)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]Event, 0)
	for rows.Next() {
		var event Event
		var action string
		var source, reason pgtype.Text
		if err = rows.Scan(
			&event.ID, &event.ConsentID, &event.TenantID, &event.SubjectID, &event.MarketID,
			&event.Locale, &event.Purpose, &event.PolicyVersion, &event.PolicyPublishedAt,
			&event.DocumentSHA256, &action, &event.ActorID, &source, &reason, &event.At,
		); err != nil {
			return nil, err
		}
		event.Action = EventAction(action)
		if source.Valid {
			event.Source = source.String
		}
		if reason.Valid {
			event.Reason = reason.String
		}
		events = append(events, event)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}
