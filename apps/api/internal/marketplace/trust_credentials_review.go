package marketplace

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/trust/verification"
)

var (
	ErrTrustEvidenceBusy = errors.New("trust evidence is currently being deleted")
	ErrTrustEvidenceNotAvailable = errors.New("trust evidence is not available")
)

type OperatorCredentialView struct {
	ID string `json:"id"`
	ProviderID string `json:"provider_id"`
	SubjectIdentityID string `json:"subject_identity_id"`
	MarketID string `json:"market_id"`
	Locale string `json:"locale"`
	PolicyVersion string `json:"policy_version"`
	ServiceRisk string `json:"service_risk"`
	CheckID string `json:"check_id"`
	Status string `json:"status"`
	ProviderOutcome string `json:"provider_outcome"`
	CheckedAt time.Time `json:"checked_at"`
	ExpiresAt time.Time `json:"expires_at"`
	ReviewDueAt time.Time `json:"review_due_at"`
	ReviewerIdentityID *string `json:"reviewer_identity_id,omitempty"`
	DecisionReason string `json:"decision_reason,omitempty"`
	EvidenceAvailable bool `json:"evidence_available"`
}

type TrustCredentialEventView struct {
	Action string `json:"action"`
	ActorKind string `json:"actor_kind"`
	ActorIdentityID *string `json:"actor_identity_id,omitempty"`
	Reason string `json:"reason,omitempty"`
	FromStatus *string `json:"from_status,omitempty"`
	ToStatus string `json:"to_status"`
	CreatedAt time.Time `json:"created_at"`
}

type TrustCredentialEvidenceLifecycleUpdate struct {
	RetentionExpiresAt *time.Time `json:"retention_expires_at"`
	ClearRetention bool `json:"clear_retention"`
	LegalHold *bool `json:"legal_hold"`
	Reason string `json:"reason"`
}

func (s *Store) ListTrustCredentialReviews(ctx context.Context, actor Actor, status string) ([]OperatorCredentialView, error) {
	if s == nil || s.DB == nil || actor.Role != RoleOperator {
		return nil, ErrForbidden
	}
	status = strings.TrimSpace(status)
	if status == "" {
		status = string(verification.StatusReviewRequired)
	}
	switch verification.Status(status) {
	case verification.StatusVerified, verification.StatusReviewRequired, verification.StatusFailed,
		verification.StatusRevoked, verification.StatusRecheckDue, verification.StatusExpired:
	default:
		return nil, ErrTrustCredentialNotFound
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionTrustCredentialReview); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT c.id,c.provider_id,c.subject_identity_id,c.market_code,c.locale,c.policy_version,
			c.service_risk,c.check_id,c.status,c.provider_outcome,c.checked_at,c.expires_at,
			c.review_due_at,c.reviewer_identity_id,c.decision_reason,
			(e.deletion_state <> 'deleted' AND
			 (e.retention_expires_at IS NULL OR e.retention_expires_at > now() OR e.legal_hold))
		FROM trust_credential_reviews c
		JOIN trust_credential_evidence e ON e.id=c.evidence_id AND e.tenant_id=c.tenant_id
		WHERE c.tenant_id=$1 AND c.status=$2
		ORDER BY c.checked_at ASC,c.created_at ASC
		LIMIT 200
	`, actor.TenantID, status)
	if err != nil {
		return nil, err
	}
	items := make([]OperatorCredentialView, 0)
	for rows.Next() {
		var item OperatorCredentialView
		if err = rows.Scan(
			&item.ID, &item.ProviderID, &item.SubjectIdentityID, &item.MarketID, &item.Locale,
			&item.PolicyVersion, &item.ServiceRisk, &item.CheckID, &item.Status, &item.ProviderOutcome,
			&item.CheckedAt, &item.ExpiresAt, &item.ReviewDueAt, &item.ReviewerIdentityID,
			&item.DecisionReason, &item.EvidenceAvailable,
		); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) ListTrustCredentialEvents(ctx context.Context, actor Actor, credentialID string) ([]TrustCredentialEventView, error) {
	if s == nil || s.DB == nil || actor.Role != RoleOperator || strings.TrimSpace(credentialID) == "" {
		return nil, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionTrustCredentialReview); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM trust_credential_reviews WHERE id=$1 AND tenant_id=$2)
	`, credentialID, actor.TenantID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrTrustCredentialNotFound
	}
	rows, err := tx.Query(ctx, `
		SELECT action,actor_kind,actor_identity_id,reason,from_status,to_status,created_at
		FROM trust_credential_events
		WHERE credential_id=$1 AND tenant_id=$2
		ORDER BY created_at,id
	`, credentialID, actor.TenantID)
	if err != nil {
		return nil, err
	}
	items := make([]TrustCredentialEventView, 0)
	for rows.Next() {
		var item TrustCredentialEventView
		if err = rows.Scan(&item.Action, &item.ActorKind, &item.ActorIdentityID, &item.Reason,
			&item.FromStatus, &item.ToStatus, &item.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) ReviewTrustCredential(ctx context.Context, actor Actor, credentialID string, decision verification.ReviewDecision, reason string) (OperatorCredentialView, error) {
	if s == nil || s.DB == nil || actor.Role != RoleOperator || strings.TrimSpace(credentialID) == "" {
		return OperatorCredentialView{}, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return OperatorCredentialView{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionTrustCredentialReview); err != nil {
		return OperatorCredentialView{}, err
	}
	record, err := scanTrustCredentialRecord(tx.QueryRow(ctx, trustCredentialSelect+`
		WHERE id=$1 AND tenant_id=$2
		FOR UPDATE
	`, credentialID, actor.TenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return OperatorCredentialView{}, ErrTrustCredentialNotFound
	}
	if err != nil {
		return OperatorCredentialView{}, err
	}
	credential := trustCredentialDomainRecord(record)
	now := time.Now().UTC()
	updated, err := verification.Review(credential, actor.SubjectID, reason, decision, true, now)
	if err != nil {
		return OperatorCredentialView{}, err
	}
	event := updated.Events[len(updated.Events)-1]
	eventID, err := newID()
	if err != nil {
		return OperatorCredentialView{}, err
	}
	var consentID, consentVersion any
	if record.ConsentID != nil {
		consentID = *record.ConsentID
	}
	if record.ConsentPolicyVersion != nil {
		consentVersion = *record.ConsentPolicyVersion
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_events (
			id,credential_id,tenant_id,action,actor_kind,actor_identity_id,reason,
			from_status,to_status,evidence_id,provider_reference,consent_id,
			consent_policy_version,created_at
		) VALUES ($1,$2,$3,$4,'operator',$5,$6,$7,$8,$9,$10,$11,$12,$13)
	`, eventID, record.ID, actor.TenantID, event.Action, actor.SubjectID, event.Reason,
		string(event.From), string(event.To), record.EvidenceID, record.ProviderReference,
		consentID, consentVersion, now); err != nil {
		return OperatorCredentialView{}, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE trust_credential_reviews
		SET status=$2,reviewer_identity_id=$3,decision_reason=$4,updated_at=$5
		WHERE id=$1 AND tenant_id=$6
	`, record.ID, string(updated.Status), actor.SubjectID, updated.DecisionReason, now, actor.TenantID); err != nil {
		return OperatorCredentialView{}, err
	}
	var evidenceAvailable bool
	if err = tx.QueryRow(ctx, `
		SELECT deletion_state <> 'deleted' AND
			(retention_expires_at IS NULL OR retention_expires_at > now() OR legal_hold)
		FROM trust_credential_evidence
		WHERE id=$1 AND tenant_id=$2
	`, record.EvidenceID, actor.TenantID).Scan(&evidenceAvailable); err != nil {
		return OperatorCredentialView{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return OperatorCredentialView{}, err
	}
	record.Status = updated.Status
	record.ReviewerIdentityID = &actor.SubjectID
	record.DecisionReason = updated.DecisionReason
	return operatorCredentialView(record, evidenceAvailable), nil
}

func (s *Store) ReadTrustCredentialEvidence(ctx context.Context, actor Actor, credentialID string, evidence *EvidenceService) (string, []byte, error) {
	if s == nil || s.DB == nil || actor.Role != RoleOperator || evidence == nil || evidence.Storage == nil {
		return "", nil, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionTrustCredentialReview); err != nil {
		return "", nil, err
	}
	var evidenceID, mediaType, deletionState string
	var retentionExpiresAt *time.Time
	var legalHold bool
	err = tx.QueryRow(ctx, `
		SELECT e.id,e.media_type,e.deletion_state,e.retention_expires_at,e.legal_hold
		FROM trust_credential_reviews c
		JOIN trust_credential_evidence e ON e.id=c.evidence_id AND e.tenant_id=c.tenant_id
		WHERE c.id=$1 AND c.tenant_id=$2
		FOR SHARE OF c,e
	`, credentialID, actor.TenantID).Scan(&evidenceID, &mediaType, &deletionState, &retentionExpiresAt, &legalHold)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrTrustCredentialNotFound
	}
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UTC()
	if deletionState != "active" || (retentionExpiresAt != nil && !retentionExpiresAt.After(now) && !legalHold) {
		if err = insertTrustEvidenceAccessEvent(ctx, tx, evidenceID, credentialID, actor.TenantID, actor.SubjectID, "read", "denied", "evidence_retention_elapsed"); err != nil {
			return "", nil, err
		}
		if err = tx.Commit(ctx); err != nil {
			return "", nil, err
		}
		return "", nil, ErrTrustEvidenceNotAvailable
	}
	ciphertext, storageErr := evidence.Storage.Get(ctx, evidenceID, evidence.MaxBytes)
	if storageErr != nil {
		outcome := "failed"
		if errors.Is(storageErr, os.ErrNotExist) {
			outcome = "storage_missing"
		}
		if err = insertTrustEvidenceAccessEvent(ctx, tx, evidenceID, credentialID, actor.TenantID, actor.SubjectID, "read", outcome, "private_storage_read_failed"); err != nil {
			return "", nil, err
		}
		if err = tx.Commit(ctx); err != nil {
			return "", nil, err
		}
		return "", nil, storageErr
	}
	plaintext, decryptErr := evidence.decrypt(evidenceID, mediaType, ciphertext)
	if decryptErr != nil {
		if err = insertTrustEvidenceAccessEvent(ctx, tx, evidenceID, credentialID, actor.TenantID, actor.SubjectID, "read", "failed", "private_storage_decryption_failed"); err != nil {
			return "", nil, err
		}
		if err = tx.Commit(ctx); err != nil {
			return "", nil, err
		}
		return "", nil, decryptErr
	}
	if err = insertTrustEvidenceAccessEvent(ctx, tx, evidenceID, credentialID, actor.TenantID, actor.SubjectID, "read", "success", ""); err != nil {
		return "", nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		zeroEvidenceBytes(plaintext)
		return "", nil, err
	}
	return mediaType, plaintext, nil
}

func (s *Store) UpdateTrustCredentialEvidenceLifecycle(ctx context.Context, actor Actor, credentialID string, update TrustCredentialEvidenceLifecycleUpdate) error {
	update.Reason = strings.TrimSpace(update.Reason)
	if s == nil || s.DB == nil || actor.Role != RoleOperator ||
		update.Reason == "" || len(update.Reason) > 1000 ||
		(update.RetentionExpiresAt != nil && update.ClearRetention) ||
		(update.RetentionExpiresAt == nil && !update.ClearRetention && update.LegalHold == nil) {
		return ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionTrustEvidenceManage); err != nil {
		return err
	}
	var evidenceID, deletionState string
	var oldRetention *time.Time
	var oldLegalHold bool
	err = tx.QueryRow(ctx, `
		SELECT e.id,e.retention_expires_at,e.legal_hold,e.deletion_state
		FROM trust_credential_reviews c
		JOIN trust_credential_evidence e ON e.id=c.evidence_id AND e.tenant_id=c.tenant_id
		WHERE c.id=$1 AND c.tenant_id=$2
		FOR UPDATE OF e
	`, credentialID, actor.TenantID).Scan(&evidenceID, &oldRetention, &oldLegalHold, &deletionState)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTrustCredentialNotFound
	}
	if err != nil {
		return err
	}
	if deletionState == "deleted" {
		return ErrTrustEvidenceNotAvailable
	}
	if deletionState == "pending" {
		return ErrTrustEvidenceBusy
	}

	newRetention := oldRetention
	if update.ClearRetention {
		newRetention = nil
	} else if update.RetentionExpiresAt != nil {
		value := update.RetentionExpiresAt.UTC()
		newRetention = &value
	}
	newLegalHold := oldLegalHold
	if update.LegalHold != nil {
		newLegalHold = *update.LegalHold
	}
	retentionChanged := !sameOptionalTime(oldRetention, newRetention)
	holdChanged := oldLegalHold != newLegalHold
	if !retentionChanged && !holdChanged {
		return ErrTrustEvidenceInvalid
	}
	now := time.Now().UTC()
	if _, err = tx.Exec(ctx, `
		UPDATE trust_credential_evidence
		SET retention_expires_at=$2,legal_hold=$3,updated_at=$4
		WHERE id=$1 AND tenant_id=$5 AND deletion_state='active'
	`, evidenceID, newRetention, newLegalHold, now, actor.TenantID); err != nil {
		return err
	}
	if retentionChanged {
		if err = insertTrustEvidenceAccessEvent(ctx, tx, evidenceID, credentialID, actor.TenantID, actor.SubjectID, "retention_updated", "success", update.Reason); err != nil {
			return err
		}
	}
	if holdChanged {
		action := "legal_hold_released"
		if newLegalHold {
			action = "legal_hold_set"
		}
		if err = insertTrustEvidenceAccessEvent(ctx, tx, evidenceID, credentialID, actor.TenantID, actor.SubjectID, action, "success", update.Reason); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func trustCredentialDomainRecord(record trustCredentialRecord) verification.Credential {
	credential := verification.Credential{
		TenantRef: record.TenantID,
		SubjectRef: record.SubjectIdentityID,
		MarketID: record.MarketID,
		Locale: record.Locale,
		PolicyVersion: record.PolicyVersion,
		ServiceRisk: record.ServiceRisk,
		CheckID: record.CheckID,
		AdapterID: record.AdapterID,
		Status: record.Status,
		ProviderOutcome: record.ProviderOutcome,
		EvidenceRef: "private://trust/credential-evidence/" + record.EvidenceID,
		ProviderReference: record.ProviderReference,
		CheckedAt: record.CheckedAt,
		ExpiresAt: record.ExpiresAt,
		ReviewDueAt: record.ReviewDueAt,
		DecisionReason: record.DecisionReason,
	}
	if record.ConsentID != nil {
		credential.ConsentEvidenceRef = "private://consent/" + *record.ConsentID
	}
	if record.ReviewerIdentityID != nil {
		credential.ReviewerRef = *record.ReviewerIdentityID
	}
	return credential
}

func operatorCredentialView(record trustCredentialRecord, evidenceAvailable bool) OperatorCredentialView {
	return OperatorCredentialView{
		ID: record.ID,
		ProviderID: record.ProviderID,
		SubjectIdentityID: record.SubjectIdentityID,
		MarketID: record.MarketID,
		Locale: record.Locale,
		PolicyVersion: record.PolicyVersion,
		ServiceRisk: record.ServiceRisk,
		CheckID: record.CheckID,
		Status: string(record.Status),
		ProviderOutcome: string(record.ProviderOutcome),
		CheckedAt: record.CheckedAt,
		ExpiresAt: record.ExpiresAt,
		ReviewDueAt: record.ReviewDueAt,
		ReviewerIdentityID: record.ReviewerIdentityID,
		DecisionReason: record.DecisionReason,
		EvidenceAvailable: evidenceAvailable,
	}
}

func insertTrustEvidenceAccessEvent(ctx context.Context, tx pgx.Tx, evidenceID, credentialID, tenantID, actorID, action, outcome, reason string) error {
	id, err := newID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO trust_credential_evidence_access_events (
			id,evidence_id,credential_id,tenant_id,actor_kind,actor_identity_id,
			action,outcome,reason,created_at
		) VALUES ($1,$2,$3,$4,'operator',$5,$6,$7,$8,now())
	`, id, evidenceID, credentialID, tenantID, actorID, action, outcome, reason)
	return err
}

func sameOptionalTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}
