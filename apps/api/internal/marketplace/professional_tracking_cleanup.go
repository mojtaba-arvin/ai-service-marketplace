package marketplace

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

var ErrInvalidProfessionalTrackingCleanupLimit = errors.New("invalid professional tracking cleanup limit")

type ProfessionalTrackingCleanupSummary struct {
	LocationUpdatesDeleted int64 `json:"location_updates_deleted"`
	ArrivalObservationsDeleted int64 `json:"arrival_observations_deleted"`
}

// CleanupExpiredProfessionalTracking deletes only rows whose expiry was
// committed from an explicitly approved tracking policy. The database triggers
// independently reject early deletion and all truncation attempts.
func (s *Store) CleanupExpiredProfessionalTracking(ctx context.Context, limit int) (ProfessionalTrackingCleanupSummary, error) {
	if s == nil || s.DB == nil || limit < 1 || limit > 500 {
		return ProfessionalTrackingCleanupSummary{}, ErrInvalidProfessionalTrackingCleanupLimit
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalTrackingCleanupSummary{}, err
	}
	defer tx.Rollback(ctx)

	var summary ProfessionalTrackingCleanupSummary
	locationTag, err := tx.Exec(ctx, `
		WITH expired AS (
			SELECT id FROM professional_location_updates
			WHERE expires_at <= transaction_timestamp()
			ORDER BY expires_at,id
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		)
		DELETE FROM professional_location_updates target
		USING expired
		WHERE target.id=expired.id
	`, limit)
	if err != nil {
		return ProfessionalTrackingCleanupSummary{}, err
	}
	summary.LocationUpdatesDeleted = locationTag.RowsAffected()

	arrivalTag, err := tx.Exec(ctx, `
		WITH expired AS (
			SELECT id FROM professional_arrival_observations
			WHERE expires_at <= transaction_timestamp()
			ORDER BY expires_at,id
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		)
		DELETE FROM professional_arrival_observations target
		USING expired
		WHERE target.id=expired.id
	`, limit)
	if err != nil {
		return ProfessionalTrackingCleanupSummary{}, err
	}
	summary.ArrivalObservationsDeleted = arrivalTag.RowsAffected()

	if err = tx.Commit(ctx); err != nil {
		return ProfessionalTrackingCleanupSummary{}, err
	}
	return summary, nil
}
