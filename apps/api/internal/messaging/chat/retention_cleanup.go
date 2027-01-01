package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	maxOrderChatRetentionCleanupBatch = 500
	maxOrderChatRetentionPolicyVersions = 20
)

var ErrInvalidOrderChatRetentionCleanup = errors.New("invalid order chat retention cleanup request")

// RetentionCleanupSummary is metadata-only evidence for one bounded run.
// It intentionally contains no message IDs, bodies, or contact values.
type RetentionCleanupSummary struct {
	RunID          string   \`json:"run_id"\`
	PolicyVersions []string \`json:"policy_versions"\`
	BatchLimit     int      \`json:"batch_limit"\`
	Eligible       int      \`json:"eligible"\`
	Deleted        int      \`json:"deleted"\`
	HasMore        bool     \`json:"has_more"\`
	DryRun         bool     \`json:"dry_run"\`
}

// CleanupExpiredMessages deletes only messages whose persisted expiry is due
// according to PostgreSQL's clock and whose persisted policy version is
// explicitly included in the caller's allowlist. The delete guard in migration
// 100 requires the transaction-local cleanup context set below.
func (s *PostgresStore) CleanupExpiredMessages(ctx context.Context, policyVersions []string, batchLimit int, dryRun bool) (RetentionCleanupSummary, error) {
	if s == nil || s.pool == nil || batchLimit < 1 || batchLimit > maxOrderChatRetentionCleanupBatch {
		return RetentionCleanupSummary{}, ErrInvalidOrderChatRetentionCleanup
	}
	versions, err := normalizeOrderChatRetentionPolicyVersions(policyVersions)
	if err != nil {
		return RetentionCleanupSummary{}, err
	}
	runID, err := newOrderChatRetentionCleanupRunID()
	if err != nil {
		return RetentionCleanupSummary{}, fmt.Errorf("generate cleanup run ID: %w", err)
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return RetentionCleanupSummary{}, err
	}
	defer tx.Rollback(ctx)

	summary := RetentionCleanupSummary{
		RunID: runID, PolicyVersions: versions, BatchLimit: batchLimit, DryRun: dryRun,
	}
	if dryRun {
		var candidates int
		err = tx.QueryRow(ctx, \`
			SELECT count(*)
			FROM (
				SELECT id
				FROM order_chat_messages
				WHERE expires_at <= clock_timestamp()
				  AND retention_policy_version = ANY($1::text[])
				ORDER BY expires_at, id
				LIMIT $2
			) AS eligible
		\`, versions, batchLimit+1).Scan(&candidates)
		if err != nil {
			return RetentionCleanupSummary{}, err
		}
		summary.Eligible = candidates
		if summary.Eligible > batchLimit {
			summary.Eligible = batchLimit
			summary.HasMore = true
		}
	} else {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.order_chat_retention_cleanup', 'enabled', true)"); err != nil {
			return RetentionCleanupSummary{}, err
		}
		var deleted int
		err = tx.QueryRow(ctx, \`
			WITH expired AS (
				SELECT id
				FROM order_chat_messages
				WHERE expires_at <= clock_timestamp()
				  AND retention_policy_version = ANY($1::text[])
				ORDER BY expires_at, id
				LIMIT $2
				FOR UPDATE SKIP LOCKED
			),
			deleted AS (
				DELETE FROM order_chat_messages AS message
				USING expired
				WHERE message.id = expired.id
				RETURNING message.id
			)
			SELECT count(*) FROM deleted
		\`, versions, batchLimit).Scan(&deleted)
		if err != nil {
			return RetentionCleanupSummary{}, err
		}
		summary.Eligible = deleted
		summary.Deleted = deleted
		if err := tx.QueryRow(ctx, \`
			SELECT EXISTS (
				SELECT 1
				FROM order_chat_messages
				WHERE expires_at <= clock_timestamp()
				  AND retention_policy_version = ANY($1::text[])
			)
		\`, versions).Scan(&summary.HasMore); err != nil {
			return RetentionCleanupSummary{}, err
		}
	}

	// Persist only policy versions and bounded counts in the same transaction
	// as deletion so a failed evidence write also rolls the deletion back.
	if _, err := tx.Exec(ctx, \`
		INSERT INTO order_chat_retention_cleanup_runs (
			run_id, policy_versions, batch_limit, dry_run,
			eligible_count, deleted_count, has_more
		) VALUES ($1,$2,$3,$4,$5,$6,$7)
	\`, summary.RunID, summary.PolicyVersions, summary.BatchLimit, summary.DryRun,
		summary.Eligible, summary.Deleted, summary.HasMore); err != nil {
		return RetentionCleanupSummary{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return RetentionCleanupSummary{}, err
	}
	return summary, nil
}

func normalizeOrderChatRetentionPolicyVersions(values []string) ([]string, error) {
	if len(values) < 1 || len(values) > maxOrderChatRetentionPolicyVersions {
		return nil, ErrInvalidOrderChatRetentionCleanup
	}
	seen := make(map[string]struct{}, len(values))
	versions := make([]string, 0, len(values))
	for _, raw := range values {
		version := strings.TrimSpace(raw)
		if version == "" || len(version) > 120 {
			return nil, ErrInvalidOrderChatRetentionCleanup
		}
		if _, exists := seen[version]; exists {
			return nil, ErrInvalidOrderChatRetentionCleanup
		}
		seen[version] = struct{}{}
		versions = append(versions, version)
	}
	sort.Strings(versions)
	return versions, nil
}

func newOrderChatRetentionCleanupRunID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
