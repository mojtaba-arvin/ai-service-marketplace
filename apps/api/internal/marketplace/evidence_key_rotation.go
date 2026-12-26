package marketplace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// EvidenceKeyRotationWorker performs an explicitly operator-coordinated
// one-shot re-encryption. API and retention-worker writes must be stopped.
type EvidenceKeyRotationWorker struct {
	DB        *pgxpool.Pool
	Service   *EvidenceService
	BatchSize int
}

func (w *EvidenceKeyRotationWorker) RunAll(ctx context.Context) (int, error) {
	if w == nil || w.DB == nil || w.Service == nil || w.Service.Storage == nil ||
		w.Service.ActiveKeyID == "" || w.BatchSize < 1 || w.BatchSize > 500 {
		return 0, errors.New("invalid evidence key rotation configuration")
	}
	if _, ok := w.Service.Storage.(PrivateEvidenceAtomicReplacer); !ok {
		return 0, errors.New("private evidence storage does not support atomic replacement")
	}
	// Inventory first so unknown encrypted objects block key retirement.
	inventoryWorker := &EvidenceDeletionWorker{DB: w.DB, Storage: w.Service.Storage, BatchSize: 500, Lease: time.Minute, WorkerID: "evidence-key-rotation"}
	if _, err := inventoryWorker.ReconcileOrphans(ctx, 10000); err != nil {
		return 0, errors.New("evidence orphan inventory failed; retain historical keys")
	}
	var unresolved int
	if err := w.DB.QueryRow(ctx, "SELECT count(*) FROM incident_evidence_orphans WHERE status='pending_review'").Scan(&unresolved); err != nil {
		return 0, err
	}
	if unresolved > 0 {
		return 0, errors.New("unresolved evidence orphans block key rotation")
	}

	total := 0
	cursor := ""
	for {
		rows, err := w.DB.Query(ctx, `
			SELECT id,tenant_id,report_id,media_type
			FROM incident_evidence
			WHERE id > $1 AND deletion_state IN ('active','deletion_pending')
			ORDER BY id
			LIMIT $2
		`, cursor, w.BatchSize)
		if err != nil {
			return total, err
		}
		type item struct{ id, tenant, report, mediaType string }
		items := make([]item, 0, w.BatchSize)
		for rows.Next() {
			var value item
			if err = rows.Scan(&value.id, &value.tenant, &value.report, &value.mediaType); err != nil {
				rows.Close()
				return total, err
			}
			items = append(items, value)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return total, err
		}
		rows.Close()
		if len(items) == 0 {
			break
		}
		for _, value := range items {
			keyID, keyErr := w.Service.StoredKeyID(ctx, value.id)
			if keyErr != nil {
				if err = w.record(ctx, value.id, value.tenant, value.report, "key_reencrypted", "failure"); err != nil {
					return total, err
				}
				return total, errors.New("evidence key rotation failed; retain all historical keys")
			}
			pending, pendingErr := w.hasPendingAttempt(ctx, value.id)
			if pendingErr != nil {
				return total, pendingErr
			}
			if keyID != w.Service.ActiveKeyID {
				if err = w.record(ctx, value.id, value.tenant, value.report, "key_reencryption_started", "success"); err != nil {
					return total, err
				}
			}
			changed, rotateErr := w.Service.ReencryptObject(ctx, value.id, value.mediaType)
			if rotateErr != nil {
				if err = w.record(ctx, value.id, value.tenant, value.report, "key_reencrypted", "failure"); err != nil {
					return total, err
				}
				return total, errors.New("evidence key rotation failed; retain all historical keys")
			}
			if changed {
				total++
			}
			if changed || pending || keyID != w.Service.ActiveKeyID {
				if err = w.record(ctx, value.id, value.tenant, value.report, "key_reencrypted", "success"); err != nil {
					return total, err
				}
			}
			cursor = value.id
		}
		if len(items) < w.BatchSize {
			break
		}
	}
	trustTotal, err := w.rotateTrustCredentialEvidence(ctx)
	if err != nil {
		return total, err
	}
	return total + trustTotal, nil
}

func (w *EvidenceKeyRotationWorker) rotateTrustCredentialEvidence(ctx context.Context) (int, error) {
	total := 0
	cursor := ""
	for {
		rows, err := w.DB.Query(ctx, `
			SELECT id,tenant_id,media_type
			FROM trust_credential_evidence
			WHERE id > $1 AND deletion_state IN ('active','pending')
			ORDER BY id
			LIMIT $2
		`, cursor, w.BatchSize)
		if err != nil {
			return total, err
		}
		type item struct{ id, tenant, mediaType string }
		items := make([]item, 0, w.BatchSize)
		for rows.Next() {
			var value item
			if err = rows.Scan(&value.id, &value.tenant, &value.mediaType); err != nil {
				rows.Close()
				return total, err
			}
			items = append(items, value)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return total, err
		}
		rows.Close()
		if len(items) == 0 {
			break
		}
		for _, value := range items {
			keyID, keyErr := w.Service.StoredKeyID(ctx, value.id)
			if keyErr != nil {
				if err = w.recordTrust(ctx, value.id, value.tenant, "key_reencrypted", "failed"); err != nil {
					return total, err
				}
				return total, errors.New("trust credential evidence key rotation failed; retain all historical keys")
			}
			pending, pendingErr := w.hasPendingTrustAttempt(ctx, value.id)
			if pendingErr != nil {
				return total, pendingErr
			}
			if keyID != w.Service.ActiveKeyID {
				if err = w.recordTrust(ctx, value.id, value.tenant, "key_reencryption_started", "success"); err != nil {
					return total, err
				}
			}
			changed, rotateErr := w.Service.ReencryptObject(ctx, value.id, value.mediaType)
			if rotateErr != nil {
				if err = w.recordTrust(ctx, value.id, value.tenant, "key_reencrypted", "failed"); err != nil {
					return total, err
				}
				return total, errors.New("trust credential evidence key rotation failed; retain all historical keys")
			}
			if changed {
				total++
			}
			if changed || pending || keyID != w.Service.ActiveKeyID {
				if err = w.recordTrust(ctx, value.id, value.tenant, "key_reencrypted", "success"); err != nil {
					return total, err
				}
			}
			cursor = value.id
		}
		if len(items) < w.BatchSize {
			break
		}
	}
	return total, nil
}

func (w *EvidenceKeyRotationWorker) hasPendingTrustAttempt(ctx context.Context, evidenceID string) (bool, error) {
	var pending bool
	err := w.DB.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM trust_credential_evidence_access_events started
			WHERE started.evidence_id=$1 AND started.action='key_reencryption_started'
			AND NOT EXISTS (
				SELECT 1 FROM trust_credential_evidence_access_events finished
				WHERE finished.evidence_id=started.evidence_id
				  AND finished.action='key_reencrypted'
				  AND finished.created_at >= started.created_at
			)
		)
	`, evidenceID).Scan(&pending)
	return pending, err
}

func (w *EvidenceKeyRotationWorker) recordTrust(ctx context.Context, evidenceID, tenantID, action, outcome string) error {
	tx, err := w.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = insertSystemTrustEvidenceAccessEvent(ctx, tx, evidenceID, tenantID, action, outcome, "key_rotation"); err != nil {
		return fmt.Errorf("record trust credential evidence key rotation audit event: %w", err)
	}
	return tx.Commit(ctx)
}

func (w *EvidenceKeyRotationWorker) hasPendingAttempt(ctx context.Context, evidenceID string) (bool, error) {
	var pending bool
	err := w.DB.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM incident_evidence_access_events started
			WHERE started.evidence_id=$1 AND started.action='key_reencryption_started'
			AND NOT EXISTS (
				SELECT 1 FROM incident_evidence_access_events finished
				WHERE finished.evidence_id=started.evidence_id
				  AND finished.action='key_reencrypted'
				  AND finished.created_at >= started.created_at
			)
		)
	`, evidenceID).Scan(&pending)
	return pending, err
}

func (w *EvidenceKeyRotationWorker) record(ctx context.Context, evidenceID, tenantID, reportID, action, outcome string) error {
	_, err := w.DB.Exec(ctx, `
		INSERT INTO incident_evidence_access_events
			(tenant_id,report_id,evidence_id,actor_identity_id,action,outcome,reason_category,attempt)
		VALUES($1,$2,$3,'system:evidence-key-rotation',$4,$5,'key_rotation',1)
	`, tenantID, reportID, evidenceID, action, outcome)
	if err != nil {
		return fmt.Errorf("record evidence key rotation audit event: %w", err)
	}
	return nil
}
