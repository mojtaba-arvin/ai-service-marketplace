package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	identityRetentionCleanupMaxBatch = 500
	identityRetentionCleanupVersion = "v1"
)

var ErrIdentityRetentionCleanupClaimUnavailable = errors.New("identity retention cleanup claim is unavailable")

// IdentityRetentionCleanupClaim is an internal execution handle. Its record
// reference must never be serialized into operator output or telemetry.
type IdentityRetentionCleanupClaim struct {
	ID             string
	RecordClass    string
	RecordRef      string
	PolicyID       string
	PolicyVersion  string
	ClaimToken     string
	AttemptNumber  int
	LeaseExpiresAt time.Time
}

type IdentityRetentionCleanupBatch struct {
	Inspected int
	Claimed   int
	Skipped   int
	Claims    []IdentityRetentionCleanupClaim
}

type IdentityRetentionCleanupOutcome struct {
	Deleted int
	Skipped int
	Failed  int
}

func (s *Store) ClaimIdentityRetentionCleanupBatch(ctx context.Context, policy IdentityRetentionPolicy, limit int, lease time.Duration) (IdentityRetentionCleanupBatch, error) {
	if s == nil || s.DB == nil {
		return IdentityRetentionCleanupBatch{}, errors.New("identity retention cleanup store is unavailable")
	}
	if err := ValidateIdentityRetentionPolicy(policy); err != nil {
		return IdentityRetentionCleanupBatch{}, err
	}
	if limit < 1 || limit > identityRetentionCleanupMaxBatch {
		return IdentityRetentionCleanupBatch{}, fmt.Errorf("identity retention cleanup batch limit must be between 1 and %d", identityRetentionCleanupMaxBatch)
	}
	if lease < 30*time.Second || lease > time.Hour {
		return IdentityRetentionCleanupBatch{}, errors.New("identity retention cleanup lease must be between 30 seconds and one hour")
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return IdentityRetentionCleanupBatch{}, err
	}
	defer tx.Rollback(ctx)

	var databaseNow time.Time
	if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
		return IdentityRetentionCleanupBatch{}, err
	}
	batch := IdentityRetentionCleanupBatch{Claims: make([]IdentityRetentionCleanupClaim, 0, limit)}
	if err := s.claimIdentityRetentionOTP(ctx, tx, policy, databaseNow, limit, lease, &batch); err != nil {
		return IdentityRetentionCleanupBatch{}, err
	}
	remaining := limit - batch.Inspected
	if remaining > 0 {
		if err := s.claimIdentityRetentionSessionFamilies(ctx, tx, policy, databaseNow, remaining, lease, &batch); err != nil {
			return IdentityRetentionCleanupBatch{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return IdentityRetentionCleanupBatch{}, err
	}
	return batch, nil
}

func (s *Store) claimIdentityRetentionOTP(ctx context.Context, tx pgx.Tx, policy IdentityRetentionPolicy, databaseNow time.Time, limit int, lease time.Duration, batch *IdentityRetentionCleanupBatch) error {
	var hasExternalReferences bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE contype='f'
			  AND confrelid='otp_challenges'::regclass
			  AND conrelid <> 'otp_challenges'::regclass
		)
	`).Scan(&hasExternalReferences); err != nil {
		return err
	}

	rows, err := tx.Query(ctx, `
		SELECT id,
		       CASE
		         WHEN consumed_at IS NOT NULL THEN 'consumed'
		         WHEN invalidated_at IS NOT NULL THEN 'invalidated'
		         WHEN expires_at <= $1 THEN 'expired'
		         ELSE 'active'
		       END,
		       CASE
		         WHEN consumed_at IS NOT NULL THEN consumed_at
		         WHEN invalidated_at IS NOT NULL THEN invalidated_at
		         WHEN expires_at <= $1 THEN expires_at
		         ELSE NULL
		       END,
		       created_at
		FROM otp_challenges
		WHERE NOT EXISTS (
			SELECT 1 FROM identity_retention_cleanup_claims claim
			WHERE claim.record_class='otp_challenge'
			  AND claim.record_ref=otp_challenges.id
			  AND (
				claim.state='deleted'
				OR (claim.state='claimed' AND claim.lease_expires_at > $1)
				OR (claim.state IN ('failed','skipped') AND claim.available_at > $1
				    AND claim.policy_id=$3 AND claim.policy_version=$4)
			  )
		)
		ORDER BY created_at ASC, id ASC
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	`, databaseNow, limit, policy.PolicyID, policy.Version)
	if err != nil {
		return err
	}
	type candidate struct {
		id, state string
		terminal  *time.Time
		created   time.Time
	}
	var candidates []candidate
	for rows.Next() {
		var item candidate
		var terminalValue pgtype.Timestamptz
		if err := rows.Scan(&item.id, &item.state, &terminalValue, &item.created); err != nil {
			rows.Close()
			return err
		}
		if terminalValue.Valid {
			value := terminalValue.Time
			item.terminal = &value
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, item := range candidates {
		batch.Inspected++
		candidate := IdentityRetentionCandidate{
			RecordClass: IdentityRetentionOTPChallenge,
			TerminalState: item.state,
			TerminalAt: item.terminal,
			HasProtectedReference: hasExternalReferences || item.created.Add(otpIssuanceRateLimitWindow).After(databaseNow),
		}
		decision, err := EvaluateIdentityRetention(policy, candidate, databaseNow)
		if err != nil {
			return err
		}
		if !decision.Eligible {
			batch.Skipped++
			if err := persistIdentityRetentionCleanupSkip(ctx, tx, IdentityRetentionOTPChallenge, item.id, policy, candidate, decision, databaseNow); err != nil {
				return err
			}
			continue
		}
		claim, claimed, err := insertIdentityRetentionCleanupClaim(ctx, tx, IdentityRetentionOTPChallenge, item.id, policy, databaseNow, lease)
		if err != nil {
			return err
		}
		if claimed {
			batch.Claims = append(batch.Claims, claim)
			batch.Claimed++
		}
	}
	return nil
}

func (s *Store) claimIdentityRetentionSessionFamilies(ctx context.Context, tx pgx.Tx, policy IdentityRetentionPolicy, databaseNow time.Time, limit int, lease time.Duration, batch *IdentityRetentionCleanupBatch) error {
	rows, err := tx.Query(ctx, `
		SELECT family_id
		FROM auth_sessions
		GROUP BY family_id
		HAVING NOT EXISTS (
			SELECT 1 FROM identity_retention_cleanup_claims claim
			WHERE claim.record_class='auth_session'
			  AND claim.record_ref=auth_sessions.family_id
			  AND (
				claim.state='deleted'
				OR (claim.state='claimed' AND claim.lease_expires_at > $1)
				OR (claim.state IN ('failed','skipped') AND claim.available_at > $1
				    AND claim.policy_id=$2 AND claim.policy_version=$3)
			  )
		)
		ORDER BY min(created_at), family_id
		LIMIT $4
	`, databaseNow, policy.PolicyID, policy.Version, limit)
	if err != nil {
		return err
	}
	var families []string
	for rows.Next() {
		var familyID string
		if err := rows.Scan(&familyID); err != nil {
			rows.Close()
			return err
		}
		families = append(families, familyID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	var offlineTableExists, offlineForeignKeyExists, unknownExternalReference bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('professional_offline_commands') IS NOT NULL").Scan(&offlineTableExists); err != nil {
		return err
	}
	if offlineTableExists {
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_constraint
				WHERE contype='f'
				  AND conrelid='professional_offline_commands'::regclass
				  AND confrelid='auth_sessions'::regclass
			)
		`).Scan(&offlineForeignKeyExists); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE contype='f'
			  AND confrelid='auth_sessions'::regclass
			  AND conrelid <> 'auth_sessions'::regclass
			  AND conrelid <> COALESCE(to_regclass('professional_offline_commands'), 'auth_sessions'::regclass)
		)
	`).Scan(&unknownExternalReference); err != nil {
		return err
	}

	for _, familyID := range families {
		lockedRows, err := tx.Query(ctx, "SELECT id FROM auth_sessions WHERE family_id=$1 ORDER BY id FOR UPDATE SKIP LOCKED", familyID)
		if err != nil {
			return err
		}
		locked := 0
		for lockedRows.Next() {
			var id string
			if err := lockedRows.Scan(&id); err != nil {
				lockedRows.Close()
				return err
			}
			locked++
		}
		if err := lockedRows.Err(); err != nil {
			lockedRows.Close()
			return err
		}
		lockedRows.Close()
		var familySize int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE family_id=$1", familyID).Scan(&familySize); err != nil {
			return err
		}
		if locked == 0 || locked != familySize {
			continue
		}

		var terminalValue, replayValue pgtype.Timestamptz
		var hasActive, anyRevoked bool
		if err := tx.QueryRow(ctx, `
			SELECT
				max(CASE WHEN revoked_at IS NOT NULL THEN revoked_at ELSE refresh_expires_at END),
				max(refresh_expires_at),
				bool_or(revoked_at IS NULL AND refresh_expires_at > $2),
				bool_or(revoked_at IS NOT NULL)
			FROM auth_sessions
			WHERE family_id=$1
		`, familyID, databaseNow).Scan(&terminalValue, &replayValue, &hasActive, &anyRevoked); err != nil {
			return err
		}
		var terminalAt, replayUntil *time.Time
		if terminalValue.Valid {
			value := terminalValue.Time
			terminalAt = &value
		}
		if replayValue.Valid {
			value := replayValue.Time
			replayUntil = &value
		}
		terminalState := IdentityRetentionStateExpired
		if anyRevoked {
			terminalState = IdentityRetentionStateRevoked
		}
		hasProtectedReference := !offlineTableExists || !offlineForeignKeyExists || unknownExternalReference
		if offlineTableExists && offlineForeignKeyExists {
			var referenced bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1
					FROM professional_offline_commands c
					JOIN auth_sessions referenced ON referenced.id=c.session_id
					WHERE referenced.family_id=$1
				) OR EXISTS (
					SELECT 1
					FROM auth_sessions predecessor
					JOIN auth_sessions target ON target.id=predecessor.replaced_by
					WHERE target.family_id=$1
					  AND predecessor.family_id <> $1
				)
			`, familyID).Scan(&referenced); err != nil {
				return err
			}
			hasProtectedReference = hasProtectedReference || referenced
		}
		batch.Inspected++
		candidate := IdentityRetentionCandidate{
			RecordClass: IdentityRetentionAuthSession,
			TerminalState: terminalState,
			TerminalAt: terminalAt,
			ReplayWindowUntil: replayUntil,
			HasActiveSessionReference: hasActive,
			HasProtectedReference: hasProtectedReference,
		}
		decision, err := EvaluateIdentityRetention(policy, candidate, databaseNow)
		if err != nil {
			return err
		}
		if !decision.Eligible {
			batch.Skipped++
			if err := persistIdentityRetentionCleanupSkip(ctx, tx, IdentityRetentionAuthSession, familyID, policy, candidate, decision, databaseNow); err != nil {
				return err
			}
			continue
		}
		claim, claimed, err := insertIdentityRetentionCleanupClaim(ctx, tx, IdentityRetentionAuthSession, familyID, policy, databaseNow, lease)
		if err != nil {
			return err
		}
		if claimed {
			batch.Claims = append(batch.Claims, claim)
			batch.Claimed++
		}
	}
	return nil
}

func insertIdentityRetentionCleanupClaim(ctx context.Context, tx pgx.Tx, recordClass, recordRef string, policy IdentityRetentionPolicy, databaseNow time.Time, lease time.Duration) (IdentityRetentionCleanupClaim, bool, error) {
	id, err := newID()
	if err != nil {
		return IdentityRetentionCleanupClaim{}, false, err
	}
	token, err := newID()
	if err != nil {
		return IdentityRetentionCleanupClaim{}, false, err
	}
	var claim IdentityRetentionCleanupClaim
	err = tx.QueryRow(ctx, `
		INSERT INTO identity_retention_cleanup_claims (
			id, record_class, record_ref, policy_id, policy_version,
			claim_token, state, attempt_count, lease_expires_at, available_at,
			last_reason, created_at, updated_at, completed_at
		) VALUES ($1,$2,$3,$4,$5,$6,'claimed',1,$7,$8,'claimed',$8,$8,NULL)
		ON CONFLICT (record_class, record_ref) DO UPDATE SET
			policy_id=EXCLUDED.policy_id,
			policy_version=EXCLUDED.policy_version,
			claim_token=EXCLUDED.claim_token,
			state='claimed',
			attempt_count=identity_retention_cleanup_claims.attempt_count+1,
			lease_expires_at=EXCLUDED.lease_expires_at,
			available_at=EXCLUDED.available_at,
			last_reason='claimed',
			updated_at=EXCLUDED.updated_at,
			completed_at=NULL
		WHERE (
				identity_retention_cleanup_claims.state='skipped'
				AND (
					identity_retention_cleanup_claims.policy_id <> EXCLUDED.policy_id
					OR identity_retention_cleanup_claims.policy_version <> EXCLUDED.policy_version
					OR identity_retention_cleanup_claims.available_at <= $8
				)
		   ) OR (
				identity_retention_cleanup_claims.state IN ('claimed','failed')
				AND identity_retention_cleanup_claims.lease_expires_at <= $8
				AND (
					identity_retention_cleanup_claims.available_at <= $8
					OR identity_retention_cleanup_claims.policy_id <> EXCLUDED.policy_id
					OR identity_retention_cleanup_claims.policy_version <> EXCLUDED.policy_version
				)
		   )
		RETURNING id, attempt_count, lease_expires_at
	`, id, recordClass, recordRef, policy.PolicyID, policy.Version, token, databaseNow.Add(lease), databaseNow).Scan(&claim.ID, &claim.AttemptNumber, &claim.LeaseExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return IdentityRetentionCleanupClaim{}, false, nil
	}
	if err != nil {
		return IdentityRetentionCleanupClaim{}, false, err
	}
	claim.RecordClass, claim.RecordRef = recordClass, recordRef
	claim.PolicyID, claim.PolicyVersion, claim.ClaimToken = policy.PolicyID, policy.Version, token
	return claim, true, nil
}


func persistIdentityRetentionCleanupSkip(ctx context.Context, tx pgx.Tx, recordClass, recordRef string, policy IdentityRetentionPolicy, candidate IdentityRetentionCandidate, decision IdentityRetentionDecision, databaseNow time.Time) error {
	id, err := newID()
	if err != nil {
		return err
	}
	token, err := newCleanupToken()
	if err != nil {
		return err
	}
	availableAt := identityRetentionCleanupRecheckAt(policy, candidate, decision.Reason, databaseNow)
	var attempt int
	err = tx.QueryRow(ctx, `
		INSERT INTO identity_retention_cleanup_claims (
			id, record_class, record_ref, policy_id, policy_version,
			claim_token, state, attempt_count, lease_expires_at, available_at,
			last_reason, created_at, updated_at, completed_at
		) VALUES ($1,$2,$3,$4,$5,$6,'skipped',1,$7,$8,$9,$7,$7,$7)
		ON CONFLICT (record_class, record_ref) DO UPDATE SET
			policy_id=EXCLUDED.policy_id,
			policy_version=EXCLUDED.policy_version,
			claim_token=EXCLUDED.claim_token,
			state='skipped',
			attempt_count=identity_retention_cleanup_claims.attempt_count+1,
			lease_expires_at=EXCLUDED.lease_expires_at,
			available_at=EXCLUDED.available_at,
			last_reason=EXCLUDED.last_reason,
			updated_at=EXCLUDED.updated_at,
			completed_at=EXCLUDED.completed_at
		WHERE (
			identity_retention_cleanup_claims.state='skipped'
			AND (
				identity_retention_cleanup_claims.policy_id <> EXCLUDED.policy_id
				OR identity_retention_cleanup_claims.policy_version <> EXCLUDED.policy_version
				OR identity_retention_cleanup_claims.available_at <= $7
			)
		) OR (
			identity_retention_cleanup_claims.state IN ('claimed','failed')
			AND identity_retention_cleanup_claims.lease_expires_at <= $7
			AND (
				identity_retention_cleanup_claims.available_at <= $7
				OR identity_retention_cleanup_claims.policy_id <> EXCLUDED.policy_id
				OR identity_retention_cleanup_claims.policy_version <> EXCLUDED.policy_version
			)
		)
		RETURNING attempt_count
	`, id, recordClass, recordRef, policy.PolicyID, policy.Version, token, databaseNow, availableAt, decision.Reason).Scan(&attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return appendIdentityRetentionCleanupAudit(ctx, tx, recordClass, recordRef, policy, "skipped", decision.Reason, token, attempt)
}

func identityRetentionCleanupRecheckAt(policy IdentityRetentionPolicy, candidate IdentityRetentionCandidate, reason string, databaseNow time.Time) time.Time {
	switch reason {
	case "policy_missing_for_record_class", "record_predates_policy":
		return time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	case "policy_not_effective":
		return policy.EffectiveAt
	case "retention_not_elapsed":
		if candidate.TerminalAt != nil {
			for _, rule := range policy.Rules {
				if rule.RecordClass == candidate.RecordClass {
					return candidate.TerminalAt.Add(time.Duration(rule.RetentionSeconds) * time.Second)
				}
			}
		}
	case "replay_window_open":
		if candidate.ReplayWindowUntil != nil {
			return *candidate.ReplayWindowUntil
		}
	case "terminal_time_future":
		if candidate.TerminalAt != nil {
			return *candidate.TerminalAt
		}
	case "claim_lease_expired":
		return databaseNow
	case "database_conflict", "retryable_failure":
		return databaseNow.Add(30 * time.Second)
	case "terminal_state_required":
		return databaseNow.Add(5 * time.Minute)
	}
	return databaseNow.Add(time.Hour)
}

func (s *Store) ExecuteIdentityRetentionCleanupClaim(ctx context.Context, claimToken string, policy IdentityRetentionPolicy) (string, error) {
	if s == nil || s.DB == nil {
		return "", errors.New("identity retention cleanup store is unavailable")
	}
	if err := ValidateIdentityRetentionPolicy(policy); err != nil {
		return "", err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	var claim IdentityRetentionCleanupClaim
	err = tx.QueryRow(ctx, `
		SELECT id, record_class, record_ref, policy_id, policy_version,
		       claim_token, attempt_count, lease_expires_at
		FROM identity_retention_cleanup_claims
		WHERE claim_token=$1 AND state='claimed'
		FOR UPDATE
	`, claimToken).Scan(&claim.ID, &claim.RecordClass, &claim.RecordRef, &claim.PolicyID, &claim.PolicyVersion, &claim.ClaimToken, &claim.AttemptNumber, &claim.LeaseExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrIdentityRetentionCleanupClaimUnavailable
	}
	if err != nil {
		return "", err
	}
	if claim.PolicyID != policy.PolicyID || claim.PolicyVersion != policy.Version {
		return "", ErrIdentityRetentionPolicyUnconfigured
	}
	var databaseNow time.Time
	if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
		return "", err
	}
	if !claim.LeaseExpiresAt.After(databaseNow) {
		if err := appendIdentityRetentionCleanupAudit(ctx, tx, claim.RecordClass, claim.RecordRef, policy, "skipped", "claim_lease_expired", claim.ClaimToken, claim.AttemptNumber); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE identity_retention_cleanup_claims
			SET state='skipped', last_reason='claim_lease_expired',
			    available_at=$2, completed_at=$2, updated_at=$2
			WHERE id=$1
		`, claim.ID, databaseNow); err != nil {
			return "", err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		return "skipped", nil
	}

	decision, exists, err := evaluateIdentityRetentionClaim(ctx, tx, claim, policy, databaseNow)
	if err != nil {
		return "", err
	}
	if !exists {
		decision = IdentityRetentionDecision{PolicyID: policy.PolicyID, PolicyVersion: policy.Version, RecordClass: claim.RecordClass, Reason: "database_conflict"}
	}
	if !decision.Eligible {
		if err := appendIdentityRetentionCleanupAudit(ctx, tx, claim.RecordClass, claim.RecordRef, policy, "skipped", decision.Reason, claim.ClaimToken, claim.AttemptNumber); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE identity_retention_cleanup_claims
			SET state='skipped', last_reason=$2, available_at=$4,
			    completed_at=$3, updated_at=$3
			WHERE id=$1
		`, claim.ID, decision.Reason, databaseNow, databaseNow.Add(time.Hour)); err != nil {
			return "", err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		return "skipped", nil
	}

	// The audit insert and destructive statement share one transaction. If the
	// audit cannot be persisted, the source record cannot be deleted.
	if err := appendIdentityRetentionCleanupAudit(ctx, tx, claim.RecordClass, claim.RecordRef, policy, "deleted", "eligible", claim.ClaimToken, claim.AttemptNumber); err != nil {
		return "", err
	}
	var tag pgconnCommandTag
	switch claim.RecordClass {
	case IdentityRetentionOTPChallenge:
		tag, err = tx.Exec(ctx, "DELETE FROM otp_challenges WHERE id=$1", claim.RecordRef)
	case IdentityRetentionAuthSession:
		tag, err = tx.Exec(ctx, "DELETE FROM auth_sessions WHERE family_id=$1", claim.RecordRef)
	default:
		return "", ErrIdentityRetentionCandidateInvalid
	}
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", errors.New("identity retention candidate changed before deletion")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE identity_retention_cleanup_claims
		SET state='deleted', last_reason='eligible',
		    completed_at=$2, updated_at=$2
		WHERE id=$1
	`, claim.ID, databaseNow); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return "deleted", nil
}

type pgconnCommandTag interface {
	RowsAffected() int64
}

func evaluateIdentityRetentionClaim(ctx context.Context, tx pgx.Tx, claim IdentityRetentionCleanupClaim, policy IdentityRetentionPolicy, databaseNow time.Time) (IdentityRetentionDecision, bool, error) {
	switch claim.RecordClass {
	case IdentityRetentionOTPChallenge:
		var state string
		var terminalValue pgtype.Timestamptz
		var createdAt time.Time
		err := tx.QueryRow(ctx, `
			SELECT
				CASE
					WHEN consumed_at IS NOT NULL THEN 'consumed'
					WHEN invalidated_at IS NOT NULL THEN 'invalidated'
					WHEN expires_at <= $2 THEN 'expired'
					ELSE 'active'
				END,
				CASE
					WHEN consumed_at IS NOT NULL THEN consumed_at
					WHEN invalidated_at IS NOT NULL THEN invalidated_at
					WHEN expires_at <= $2 THEN expires_at
					ELSE NULL
				END,
				created_at
			FROM otp_challenges
			WHERE id=$1
			FOR UPDATE
		`, claim.RecordRef, databaseNow).Scan(&state, &terminalValue, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return IdentityRetentionDecision{}, false, nil
		}
		if err != nil {
			return IdentityRetentionDecision{}, false, err
		}
		var externalReferences bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_constraint
				WHERE contype='f' AND confrelid='otp_challenges'::regclass
				  AND conrelid <> 'otp_challenges'::regclass
			)
		`).Scan(&externalReferences); err != nil {
			return IdentityRetentionDecision{}, false, err
		}
		var terminalAt *time.Time
		if terminalValue.Valid {
			value := terminalValue.Time
			terminalAt = &value
		}
		decision, err := EvaluateIdentityRetention(policy, IdentityRetentionCandidate{
			RecordClass: IdentityRetentionOTPChallenge, TerminalState: state,
			TerminalAt: terminalAt,
			HasProtectedReference: externalReferences || createdAt.Add(otpIssuanceRateLimitWindow).After(databaseNow),
		}, databaseNow)
		return decision, true, err
	case IdentityRetentionAuthSession:
		lockedRows, err := tx.Query(ctx, "SELECT id FROM auth_sessions WHERE family_id=$1 ORDER BY id FOR UPDATE", claim.RecordRef)
		if err != nil {
			return IdentityRetentionDecision{}, false, err
		}
		lockedCount := 0
		for lockedRows.Next() {
			var sessionID string
			if err := lockedRows.Scan(&sessionID); err != nil {
				lockedRows.Close()
				return IdentityRetentionDecision{}, false, err
			}
			lockedCount++
		}
		if err := lockedRows.Err(); err != nil {
			lockedRows.Close()
			return IdentityRetentionDecision{}, false, err
		}
		lockedRows.Close()
		if lockedCount == 0 {
			return IdentityRetentionDecision{}, false, nil
		}
		var terminalValue, replayValue pgtype.Timestamptz
		var active, revoked bool
		err = tx.QueryRow(ctx, `
			SELECT max(CASE WHEN revoked_at IS NOT NULL THEN revoked_at ELSE refresh_expires_at END),
			       max(refresh_expires_at),
			       bool_or(revoked_at IS NULL AND refresh_expires_at > $2),
			       bool_or(revoked_at IS NOT NULL)
			FROM auth_sessions
			WHERE family_id=$1
		`, claim.RecordRef, databaseNow).Scan(&terminalValue, &replayValue, &active, &revoked)
		if err != nil {
			return IdentityRetentionDecision{}, false, err
		}
		if !terminalValue.Valid {
			return IdentityRetentionDecision{}, false, nil
		}
		terminalAt := terminalValue.Time
		var replayUntil *time.Time
		if replayValue.Valid {
			value := replayValue.Time
			replayUntil = &value
		}
		terminalState := IdentityRetentionStateExpired
		if revoked {
			terminalState = IdentityRetentionStateRevoked
		}
		var offlineExists, offlineFK, unknownExternal, protected bool
		if err := tx.QueryRow(ctx, "SELECT to_regclass('professional_offline_commands') IS NOT NULL").Scan(&offlineExists); err != nil {
			return IdentityRetentionDecision{}, false, err
		}
		if offlineExists {
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM pg_constraint
					WHERE contype='f' AND conrelid='professional_offline_commands'::regclass
					  AND confrelid='auth_sessions'::regclass
				)
			`).Scan(&offlineFK); err != nil {
				return IdentityRetentionDecision{}, false, err
			}
		}
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_constraint
				WHERE contype='f' AND confrelid='auth_sessions'::regclass
				  AND conrelid <> 'auth_sessions'::regclass
				  AND conrelid <> COALESCE(to_regclass('professional_offline_commands'), 'auth_sessions'::regclass)
			)
		`).Scan(&unknownExternal); err != nil {
			return IdentityRetentionDecision{}, false, err
		}
		protected = !offlineExists || !offlineFK || unknownExternal
		if offlineExists && offlineFK {
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM professional_offline_commands c
					JOIN auth_sessions referenced ON referenced.id=c.session_id
					WHERE referenced.family_id=$1
				) OR EXISTS (
					SELECT 1 FROM auth_sessions predecessor
					JOIN auth_sessions target ON target.id=predecessor.replaced_by
					WHERE target.family_id=$1 AND predecessor.family_id <> $1
				)
			`, claim.RecordRef).Scan(&protected); err != nil {
				return IdentityRetentionDecision{}, false, err
			}
			protected = protected || unknownExternal
		}
		decision, err := EvaluateIdentityRetention(policy, IdentityRetentionCandidate{
			RecordClass: IdentityRetentionAuthSession, TerminalState: terminalState,
			TerminalAt: &terminalAt, ReplayWindowUntil: replayUntil,
			HasActiveSessionReference: active, HasProtectedReference: protected,
		}, databaseNow)
		return decision, true, err
	default:
		return IdentityRetentionDecision{}, false, ErrIdentityRetentionCandidateInvalid
	}
}

func appendIdentityRetentionCleanupAudit(ctx context.Context, tx pgx.Tx, recordClass, recordRef string, policy IdentityRetentionPolicy, outcome, reason, claimToken string, attempt int) error {
	id, err := newID()
	if err != nil {
		return err
	}
	if len(reason) == 0 {
		reason = "retryable_failure"
	}
	digest := sha256.Sum256([]byte(recordClass + "\x00" + recordRef))
	_, err = tx.Exec(ctx, `
		INSERT INTO identity_retention_cleanup_audit (
			id, record_class, record_digest, policy_id, policy_version,
			outcome, reason_code, claim_token, attempt_number, worker_version
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, id, recordClass, hex.EncodeToString(digest[:]), policy.PolicyID, policy.Version,
		outcome, reason, claimToken, attempt, identityRetentionCleanupVersion)
	return err
}

func newCleanupToken() (string, error) {
	return newID()
}

func (s *Store) FailIdentityRetentionCleanupClaim(ctx context.Context, claimToken string) error {
	if s == nil || s.DB == nil {
		return errors.New("identity retention cleanup store is unavailable")
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var claim IdentityRetentionCleanupClaim
	err = tx.QueryRow(ctx, `
		SELECT id, record_class, record_ref, policy_id, policy_version,
		       claim_token, attempt_count, lease_expires_at
		FROM identity_retention_cleanup_claims
		WHERE claim_token=$1 AND state='claimed'
		FOR UPDATE
	`, claimToken).Scan(&claim.ID, &claim.RecordClass, &claim.RecordRef, &claim.PolicyID, &claim.PolicyVersion, &claim.ClaimToken, &claim.AttemptNumber, &claim.LeaseExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrIdentityRetentionCleanupClaimUnavailable
	}
	if err != nil {
		return err
	}
	policy := IdentityRetentionPolicy{PolicyID: claim.PolicyID, Version: claim.PolicyVersion}
	if err := appendIdentityRetentionCleanupAudit(ctx, tx, claim.RecordClass, claim.RecordRef, policy, "retryable_failure", "retryable_failure", claim.ClaimToken, claim.AttemptNumber); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE identity_retention_cleanup_claims
		SET state='failed', last_reason='retryable_failure',
		    available_at=transaction_timestamp()+interval '30 seconds',
		    lease_expires_at=transaction_timestamp(),
		    completed_at=transaction_timestamp(), updated_at=transaction_timestamp()
		WHERE id=$1
	`, claim.ID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
