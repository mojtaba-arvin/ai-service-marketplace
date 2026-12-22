package marketplace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const identityRetentionPreviewMaxCandidates = 10000

// IdentityRetentionPreviewCounts contains aggregate counts only. It never
// includes a phone number, OTP, session ID, device ID or record reference.
type IdentityRetentionPreviewCounts struct {
	Inspected int            `json:"inspected"`
	Eligible  int            `json:"eligible"`
	Skipped   map[string]int `json:"skipped"`
}

// IdentityRetentionPreview is a read-only, bounded snapshot using the database
// transaction timestamp. Truncated is reported per record class.
type IdentityRetentionPreview struct {
	PolicyID       string                                `json:"policy_id"`
	PolicyVersion  string                                `json:"policy_version"`
	DatabaseNow    time.Time                             `json:"database_now"`
	LimitPerClass  int                                   `json:"limit_per_class"`
	ByRecordClass  map[string]IdentityRetentionPreviewCounts `json:"by_record_class"`
	Truncated      map[string]bool                       `json:"truncated"`
}

// PreviewIdentityRetention evaluates a bounded, repeatable-read snapshot. The
// read-only transaction cannot claim, mutate, audit or delete any record.
func (s *Store) PreviewIdentityRetention(ctx context.Context, policy IdentityRetentionPolicy, limit int) (IdentityRetentionPreview, error) {
	if s == nil || s.DB == nil {
		return IdentityRetentionPreview{}, errors.New("identity retention preview store is unavailable")
	}
	if limit < 1 || limit > identityRetentionPreviewMaxCandidates {
		return IdentityRetentionPreview{}, fmt.Errorf("identity retention preview limit must be between 1 and %d", identityRetentionPreviewMaxCandidates)
	}
	if err := ValidateIdentityRetentionPolicy(policy); err != nil {
		return IdentityRetentionPreview{}, err
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return IdentityRetentionPreview{}, err
	}
	defer tx.Rollback(ctx)

	var databaseNow time.Time
	if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&databaseNow); err != nil {
		return IdentityRetentionPreview{}, err
	}

	preview := IdentityRetentionPreview{
		PolicyID: policy.PolicyID, PolicyVersion: policy.Version,
		DatabaseNow: databaseNow, LimitPerClass: limit,
		ByRecordClass: map[string]IdentityRetentionPreviewCounts{
			IdentityRetentionOTPChallenge: {Skipped: make(map[string]int)},
			IdentityRetentionAuthSession:  {Skipped: make(map[string]int)},
		},
		Truncated: map[string]bool{
			IdentityRetentionOTPChallenge: false,
			IdentityRetentionAuthSession:  false,
		},
	}
	if err := previewIdentityOTPChallenges(ctx, tx, policy, databaseNow, limit, &preview); err != nil {
		return IdentityRetentionPreview{}, err
	}
	if err := previewIdentitySessionFamilies(ctx, tx, policy, databaseNow, limit, &preview); err != nil {
		return IdentityRetentionPreview{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IdentityRetentionPreview{}, err
	}
	return preview, nil
}

func previewIdentityOTPChallenges(ctx context.Context, tx pgx.Tx, policy IdentityRetentionPolicy, databaseNow time.Time, limit int, preview *IdentityRetentionPreview) error {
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
		       END AS terminal_state,
		       CASE
		         WHEN consumed_at IS NOT NULL THEN consumed_at
		         WHEN invalidated_at IS NOT NULL THEN invalidated_at
		         WHEN expires_at <= $1 THEN expires_at
		         ELSE NULL
		       END AS terminal_at,
		       created_at
		FROM otp_challenges
		ORDER BY terminal_at ASC NULLS LAST, id ASC
		LIMIT $2
	`, databaseNow, limit+1)
	if err != nil {
		return err
	}
	defer rows.Close()

	processed := 0
	for rows.Next() {
		if processed == limit {
			preview.Truncated[IdentityRetentionOTPChallenge] = true
			break
		}
		var recordID, terminalState string
		var terminalAt pgtype.Timestamptz
		var createdAt time.Time
		if err := rows.Scan(&recordID, &terminalState, &terminalAt, &createdAt); err != nil {
			return err
		}
		var terminal *time.Time
		if terminalAt.Valid {
			value := terminalAt.Time
			terminal = &value
		}
		// OTP issuance counts every challenge created during this window,
		// including consumed and invalidated rows. Preserve that evidence.
		hasRateLimitEvidence := createdAt.Add(otpIssuanceRateLimitWindow).After(databaseNow)
		decision, err := EvaluateIdentityRetention(policy, IdentityRetentionCandidate{
			RecordClass: IdentityRetentionOTPChallenge,
			TerminalState: terminalState, TerminalAt: terminal,
			HasProtectedReference: hasExternalReferences || hasRateLimitEvidence,
		}, databaseNow)
		if err != nil {
			return err
		}
		counts := preview.ByRecordClass[IdentityRetentionOTPChallenge]
		countIdentityRetentionDecision(&counts, decision)
		preview.ByRecordClass[IdentityRetentionOTPChallenge] = counts
		processed++
	}
	return rows.Err()
}

func previewIdentitySessionFamilies(ctx context.Context, tx pgx.Tx, policy IdentityRetentionPolicy, databaseNow time.Time, limit int, preview *IdentityRetentionPreview) error {
	var offlineTableExists bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('public.professional_offline_commands') IS NOT NULL").Scan(&offlineTableExists); err != nil {
		return err
	}
	offlineForeignKeyExists := false
	if offlineTableExists {
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_constraint
				WHERE contype='f'
				  AND conrelid='public.professional_offline_commands'::regclass
				  AND confrelid='auth_sessions'::regclass
			)
		`).Scan(&offlineForeignKeyExists); err != nil {
			return err
		}
	}

	var unknownExternalReference bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE contype='f'
			  AND confrelid='auth_sessions'::regclass
			  AND conrelid <> 'auth_sessions'::regclass
			  AND conrelid <> COALESCE(to_regclass('public.professional_offline_commands'), 'auth_sessions'::regclass)
		)
	`).Scan(&unknownExternalReference); err != nil {
		return err
	}

	query := `
		SELECT s.family_id,
		       max(CASE WHEN s.revoked_at IS NOT NULL THEN s.revoked_at ELSE s.refresh_expires_at END) AS terminal_at,
		       max(s.refresh_expires_at) AS replay_window_until,
		       bool_or(s.revoked_at IS NULL AND s.refresh_expires_at > $1) AS has_active_session,
		       bool_or(s.revoked_at IS NOT NULL) AS any_revoked,
		       false AS has_offline_reference
		FROM auth_sessions s
		GROUP BY s.family_id
		ORDER BY terminal_at ASC, s.family_id ASC
		LIMIT $2
	`
	if offlineTableExists {
		query = `
			SELECT s.family_id,
			       max(CASE WHEN s.revoked_at IS NOT NULL THEN s.revoked_at ELSE s.refresh_expires_at END) AS terminal_at,
			       max(s.refresh_expires_at) AS replay_window_until,
			       bool_or(s.revoked_at IS NULL AND s.refresh_expires_at > $1) AS has_active_session,
			       bool_or(s.revoked_at IS NOT NULL) AS any_revoked,
			       (
			           EXISTS (
			               SELECT 1
			               FROM professional_offline_commands c
			               JOIN auth_sessions referenced ON referenced.id=c.session_id
			               WHERE referenced.family_id=s.family_id
			           )
			           OR EXISTS (
			               SELECT 1
			               FROM auth_sessions predecessor
			               JOIN auth_sessions target ON target.id=predecessor.replaced_by
			               WHERE target.family_id=s.family_id
			                 AND predecessor.family_id <> s.family_id
			           )
			       ) AS has_protected_reference
			FROM auth_sessions s
			GROUP BY s.family_id
			ORDER BY terminal_at ASC, s.family_id ASC
			LIMIT $2
		`
	}
	rows, err := tx.Query(ctx, query, databaseNow, limit+1)
	if err != nil {
		return err
	}
	defer rows.Close()

	processed := 0
	for rows.Next() {
		if processed == limit {
			preview.Truncated[IdentityRetentionAuthSession] = true
			break
		}
		var familyID, terminalState string
		var terminalAt, replayWindowUntil pgtype.Timestamptz
		var hasActiveSession, anyRevoked, hasProtectedReference bool
		if err := rows.Scan(&familyID, &terminalAt, &replayWindowUntil, &hasActiveSession, &anyRevoked, &hasProtectedReference); err != nil {
			return err
		}
		if anyRevoked {
			terminalState = IdentityRetentionStateRevoked
		} else {
			terminalState = IdentityRetentionStateExpired
		}
		var terminal, replayUntil *time.Time
		if terminalAt.Valid {
			value := terminalAt.Time
			terminal = &value
		}
		if replayWindowUntil.Valid {
			value := replayWindowUntil.Time
			replayUntil = &value
		}
		// The offline command table is an append-only FK dependent. If its
		// table or expected FK is absent, or another external FK is unknown,
		// preserve the entire family rather than assuming it is unreferenced.
		protected := !offlineTableExists || !offlineForeignKeyExists || unknownExternalReference || hasProtectedReference
		decision, err := EvaluateIdentityRetention(policy, IdentityRetentionCandidate{
			RecordClass: IdentityRetentionAuthSession,
			TerminalState: terminalState, TerminalAt: terminal,
			ReplayWindowUntil: replayUntil,
			HasActiveSessionReference: hasActiveSession,
			HasProtectedReference: protected,
		}, databaseNow)
		if err != nil {
			return err
		}
		counts := preview.ByRecordClass[IdentityRetentionAuthSession]
		countIdentityRetentionDecision(&counts, decision)
		preview.ByRecordClass[IdentityRetentionAuthSession] = counts
		processed++
	}
	return rows.Err()
}

func countIdentityRetentionDecision(counts *IdentityRetentionPreviewCounts, decision IdentityRetentionDecision) {
	counts.Inspected++
	if decision.Eligible {
		counts.Eligible++
		return
	}
	if counts.Skipped == nil {
		counts.Skipped = make(map[string]int)
	}
	counts.Skipped[decision.Reason]++
}
