package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrPrivacyRequestNotFound = errors.New("privacy request not found")
	ErrPrivacyRequestConflict = errors.New("privacy request idempotency conflict")
	ErrPrivacyRequestStateConflict = errors.New("privacy request state conflict")
)

type PrivacyRequestType string

const (
	PrivacyRequestTypeExport PrivacyRequestType = "export"
	PrivacyRequestTypeDeletion PrivacyRequestType = "deletion"
)

type PrivacyRequestClassInput struct {
	DataClass string
	Disposition PrivacyDisposition
	LegalBasisRef string
}

type PrivacyRequestInput struct {
	SubjectIdentityID string
	ActorIdentityID string
	Type PrivacyRequestType
	InventoryVersion string
	PolicyVersion string
	IdempotencyKey string
	Classes []PrivacyRequestClassInput
}

type PrivacyRequestClass struct {
	DataClass string `json:"data_class"`
	Disposition PrivacyDisposition `json:"disposition"`
	Status string `json:"status"`
	RecordCount *int `json:"record_count,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	ReasonCategory string `json:"reason_category,omitempty"`
	LegalBasisRef string `json:"legal_basis_ref,omitempty"`
}

type PrivacyRequest struct {
	ID string `json:"id"`
	SubjectIdentityID string `json:"subject_identity_id"`
	ActorIdentityID string `json:"actor_identity_id"`
	Type PrivacyRequestType `json:"type"`
	InventoryVersion string `json:"inventory_version"`
	PolicyVersion string `json:"policy_version"`
	State string `json:"state"`
	ResultSHA256 string `json:"result_sha256,omitempty"`
	FailureReasonCategory string `json:"failure_reason_category,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Classes []PrivacyRequestClass `json:"classes"`
}

type PrivacyExportArtifact struct {
	RequestID string `json:"request_id"`
	StorageRef string `json:"-"`
	EncryptionKeyRef string `json:"-"`
	ContentSHA256 string `json:"content_sha256"`
	SizeBytes int64 `json:"size_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
	RetrievedAt *time.Time `json:"retrieved_at,omitempty"`
}

func privacyRequestFingerprint(input PrivacyRequestInput) ([32]byte, error) {
	classes := append([]PrivacyRequestClassInput(nil), input.Classes...)
	sort.Slice(classes, func(i, j int) bool { return classes[i].DataClass < classes[j].DataClass })
	canonical, err := json.Marshal(struct {
		Type PrivacyRequestType
		InventoryVersion string
		PolicyVersion string
		Classes []PrivacyRequestClassInput
	}{input.Type, input.InventoryVersion, input.PolicyVersion, classes})
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(canonical), nil
}

func validatePrivacyRequestInput(input PrivacyRequestInput) error {
	if strings.TrimSpace(input.SubjectIdentityID) == "" || len(input.SubjectIdentityID) > 200 ||
		input.ActorIdentityID != input.SubjectIdentityID || len(input.ActorIdentityID) > 200 ||
		strings.TrimSpace(input.IdempotencyKey) == "" || len(input.IdempotencyKey) > 200 ||
		strings.TrimSpace(input.InventoryVersion) == "" || len(input.InventoryVersion) > 80 ||
		strings.TrimSpace(input.PolicyVersion) == "" || len(input.PolicyVersion) > 80 ||
		len(input.Classes) == 0 || len(input.Classes) > 100 {
		return ErrPrivacyDeletionIncomplete
	}
	if input.Type != PrivacyRequestTypeExport && input.Type != PrivacyRequestTypeDeletion {
		return ErrPrivacyDeletionIncomplete
	}
	classes := append([]PrivacyRequestClassInput(nil), input.Classes...)
	sort.Slice(classes, func(i, j int) bool { return classes[i].DataClass < classes[j].DataClass })
	for i, class := range classes {
		if strings.TrimSpace(class.DataClass) == "" || len(class.DataClass) > 80 ||
			(i > 0 && classes[i-1].DataClass == class.DataClass) {
			return ErrPrivacyPolicyMissing
		}
		if input.Type == PrivacyRequestTypeExport {
			if class.Disposition != "export" || class.LegalBasisRef != "" {
				return ErrPrivacyPolicyMissing
			}
			continue
		}
		switch class.Disposition {
		case PrivacyDispositionDelete, PrivacyDispositionAnonymize:
			if class.LegalBasisRef != "" {
				return ErrPrivacyPolicyMissing
			}
		case PrivacyDispositionRetain:
			if strings.TrimSpace(class.LegalBasisRef) == "" || len(class.LegalBasisRef) > 120 {
				return ErrPrivacyPolicyMissing
			}
		default:
			return ErrPrivacyPolicyMissing
		}
	}
	return nil
}

// CreatePrivacyRequest stores only a subject-scoped request fingerprint and
// bounded class metadata. The raw idempotency key and all exported payloads
// remain outside the database.
func (s *Store) CreatePrivacyRequest(ctx context.Context, input PrivacyRequestInput) (PrivacyRequest, bool, error) {
	if s == nil || s.DB == nil || validatePrivacyRequestInput(input) != nil {
		return PrivacyRequest{}, false, ErrPrivacyDeletionIncomplete
	}
	fingerprint, err := privacyRequestFingerprint(input)
	if err != nil {
		return PrivacyRequest{}, false, err
	}
	idempotencyHash := sha256.Sum256([]byte(input.IdempotencyKey))
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return PrivacyRequest{}, false, err
	}
	defer tx.Rollback(ctx)

	requestID, err := newID()
	if err != nil {
		return PrivacyRequest{}, false, err
	}
	var insertedID string
	err = tx.QueryRow(ctx, `
		INSERT INTO identity_privacy_requests
			(id,subject_identity_id,actor_identity_id,request_type,inventory_version,
			 policy_version,idempotency_key_hash,request_fingerprint)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT(subject_identity_id,request_type,idempotency_key_hash) DO NOTHING
		RETURNING id
	`, requestID, input.SubjectIdentityID, input.ActorIdentityID, string(input.Type),
		input.InventoryVersion, input.PolicyVersion, idempotencyHash[:], fingerprint[:]).Scan(&insertedID)
	if errors.Is(err, pgx.ErrNoRows) {
		var existingID string
		var existingFingerprint []byte
		err = tx.QueryRow(ctx, `
			SELECT id,request_fingerprint FROM identity_privacy_requests
			WHERE subject_identity_id=$1 AND request_type=$2 AND idempotency_key_hash=$3
			FOR UPDATE
		`, input.SubjectIdentityID, string(input.Type), idempotencyHash[:]).Scan(&existingID, &existingFingerprint)
		if err != nil {
			return PrivacyRequest{}, false, err
		}
		if !equalPrivacyDigest(existingFingerprint, fingerprint[:]) {
			return PrivacyRequest{}, false, ErrPrivacyRequestConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return PrivacyRequest{}, false, err
		}
		existing, err := s.GetPrivacyRequest(ctx, input.SubjectIdentityID, existingID)
		return existing, false, err
	}
	if err != nil {
		return PrivacyRequest{}, false, err
	}
	for _, class := range input.Classes {
		_, err = tx.Exec(ctx, `
			INSERT INTO identity_privacy_request_classes
				(request_id,data_class,disposition,legal_basis_ref)
			VALUES($1,$2,$3,NULLIF($4,''))
		`, requestID, class.DataClass, string(class.Disposition), class.LegalBasisRef)
		if err != nil {
			return PrivacyRequest{}, false, err
		}
	}
	if err = appendPrivacyRequestEvent(ctx, tx, requestID, input.ActorIdentityID,
		"request_created", "pending", "", input.PolicyVersion, ""); err != nil {
		return PrivacyRequest{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PrivacyRequest{}, false, err
	}
	request, err := s.GetPrivacyRequest(ctx, input.SubjectIdentityID, requestID)
	return request, true, err
}

func equalPrivacyDigest(a, b []byte) bool {
	return len(a) == len(b) && string(a) == string(b)
}

func equalOptionalPrivacyInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (s *Store) GetPrivacyRequest(ctx context.Context, subjectIdentityID, requestID string) (PrivacyRequest, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(subjectIdentityID) == "" || strings.TrimSpace(requestID) == "" {
		return PrivacyRequest{}, ErrPrivacyRequestNotFound
	}
	var request PrivacyRequest
	var resultDigest []byte
	err := s.DB.QueryRow(ctx, `
		SELECT id,subject_identity_id,actor_identity_id,request_type,inventory_version,
			policy_version,state,result_sha256,COALESCE(failure_reason_category,''),
			created_at,updated_at,completed_at
		FROM identity_privacy_requests
		WHERE id=$1 AND subject_identity_id=$2
	`, requestID, subjectIdentityID).Scan(&request.ID, &request.SubjectIdentityID,
		&request.ActorIdentityID, &request.Type, &request.InventoryVersion, &request.PolicyVersion,
		&request.State, &resultDigest, &request.FailureReasonCategory,
		&request.CreatedAt, &request.UpdatedAt, &request.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrivacyRequest{}, ErrPrivacyRequestNotFound
	}
	if err != nil {
		return PrivacyRequest{}, err
	}
	if len(resultDigest) > 0 {
		request.ResultSHA256 = hex.EncodeToString(resultDigest)
	}
	rows, err := s.DB.Query(ctx, `
		SELECT data_class,disposition,status,record_count,content_sha256,
			COALESCE(reason_category,''),COALESCE(legal_basis_ref,'')
		FROM identity_privacy_request_classes WHERE request_id=$1
		ORDER BY data_class
	`, requestID)
	if err != nil {
		return PrivacyRequest{}, err
	}
	defer rows.Close()
	request.Classes = make([]PrivacyRequestClass, 0)
	for rows.Next() {
		var class PrivacyRequestClass
		var digest []byte
		if err = rows.Scan(&class.DataClass, &class.Disposition, &class.Status,
			&class.RecordCount, &digest, &class.ReasonCategory, &class.LegalBasisRef); err != nil {
			return PrivacyRequest{}, err
		}
		if len(digest) > 0 {
			class.ContentSHA256 = hex.EncodeToString(digest)
		}
		request.Classes = append(request.Classes, class)
	}
	if err = rows.Err(); err != nil {
		return PrivacyRequest{}, err
	}
	return request, nil
}

func appendPrivacyRequestEvent(ctx context.Context, tx pgx.Tx, requestID, actorIdentityID,
	eventType, state, dataClass, policyVersion, reasonCategory string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO identity_privacy_request_events
			(request_id,actor_identity_id,event_type,request_state,data_class,policy_version,reason_category)
		VALUES($1,$2,$3,$4,NULLIF($5,''),$6,NULLIF($7,''))
	`, requestID, actorIdentityID, eventType, state, dataClass, policyVersion, reasonCategory)
	return err
}

type PrivacyClassOutcome struct {
	DataClass string
	Status string
	RecordCount *int
	ContentSHA256 string
	ReasonCategory string
}

// RecordPrivacyClassOutcome is retry-safe only for the first pending outcome.
// A completed class cannot be silently rewritten by a later worker attempt.
func (s *Store) RecordPrivacyClassOutcome(ctx context.Context, subjectIdentityID, requestID string, outcome PrivacyClassOutcome) error {
	if s == nil || s.DB == nil || strings.TrimSpace(subjectIdentityID) == "" ||
		strings.TrimSpace(requestID) == "" || strings.TrimSpace(outcome.DataClass) == "" ||
		len(outcome.DataClass) > 80 {
		return ErrPrivacyDeletionIncomplete
	}
	if outcome.Status != "completed" && outcome.Status != "retained" &&
		outcome.Status != "blocked" && outcome.Status != "failed" {
		return ErrPrivacyDeletionIncomplete
	}
	if (outcome.Status == "blocked" || outcome.Status == "failed") &&
		(strings.TrimSpace(outcome.ReasonCategory) == "" || len(outcome.ReasonCategory) > 80) {
		return ErrPrivacyDeletionIncomplete
	}
	var digest []byte
	if outcome.ContentSHA256 != "" {
		decoded, err := hex.DecodeString(outcome.ContentSHA256)
		if err != nil || len(decoded) != 32 {
			return ErrPrivacyDeletionIncomplete
		}
		digest = decoded
	}
	if outcome.RecordCount != nil && *outcome.RecordCount < 0 {
		return ErrPrivacyDeletionIncomplete
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var requestType PrivacyRequestType
	var policyVersion string
	var actorIdentityID string
	err = tx.QueryRow(ctx, `
		SELECT request_type,policy_version,actor_identity_id
		FROM identity_privacy_requests
		WHERE id=$1 AND subject_identity_id=$2 FOR UPDATE
	`, requestID, subjectIdentityID).Scan(&requestType, &policyVersion, &actorIdentityID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPrivacyRequestNotFound
	}
	if err != nil {
		return err
	}
	var disposition PrivacyDisposition
	var classState string
	var currentRecordCount *int
	var currentDigest []byte
	var currentReason string
	err = tx.QueryRow(ctx, `
		SELECT disposition,status,record_count,content_sha256,COALESCE(reason_category,'')
		FROM identity_privacy_request_classes
		WHERE request_id=$1 AND data_class=$2 FOR UPDATE
	`, requestID, outcome.DataClass).Scan(&disposition, &classState, &currentRecordCount, &currentDigest, &currentReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPrivacyRequestNotFound
	}
	if err != nil {
		return err
	}
	if classState == "completed" || classState == "retained" {
		if classState == outcome.Status && equalOptionalPrivacyInt(currentRecordCount, outcome.RecordCount) &&
			equalPrivacyDigest(currentDigest, digest) && currentReason == outcome.ReasonCategory {
			return tx.Commit(ctx)
		}
		return ErrPrivacyRequestStateConflict
	}
	if classState != "pending" && classState != "blocked" && classState != "failed" {
		return ErrPrivacyRequestStateConflict
	}
	if requestType == PrivacyRequestTypeExport {
		if disposition != "export" || (outcome.Status != "completed" && outcome.Status != "blocked" && outcome.Status != "failed") {
			return ErrPrivacyDeletionIncomplete
		}
		if outcome.Status == "completed" && (outcome.RecordCount == nil || outcome.ContentSHA256 == "") {
			return ErrPrivacyExportIncomplete
		}
	} else {
		if disposition == PrivacyDispositionRetain && outcome.Status != "retained" &&
			outcome.Status != "blocked" && outcome.Status != "failed" {
			return ErrPrivacyDeletionIncomplete
		}
		if disposition != PrivacyDispositionRetain && outcome.Status == "retained" {
			return ErrPrivacyDeletionIncomplete
		}
		if outcome.ContentSHA256 != "" {
			return ErrPrivacyDeletionIncomplete
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE identity_privacy_request_classes SET status=$3,record_count=$4,
			content_sha256=$5,reason_category=NULLIF($6,''),updated_at=now()
		WHERE request_id=$1 AND data_class=$2
	`, requestID, outcome.DataClass, outcome.Status, outcome.RecordCount, digest, outcome.ReasonCategory)
	if err != nil {
		return err
	}
	var pending, completed, blocked, failed int
	err = tx.QueryRow(ctx, `
		SELECT count(*) FILTER(WHERE status='pending'),
			count(*) FILTER(WHERE status IN ('completed','retained')),
			count(*) FILTER(WHERE status='blocked'),
			count(*) FILTER(WHERE status='failed')
		FROM identity_privacy_request_classes WHERE request_id=$1
	`, requestID).Scan(&pending, &completed, &blocked, &failed)
	if err != nil {
		return err
	}
	nextState := "processing"
	if pending == 0 {
		if requestType == PrivacyRequestTypeDeletion && blocked == 0 && failed == 0 {
			nextState = "completed"
		} else if requestType == PrivacyRequestTypeExport && blocked == 0 && failed == 0 {
			nextState = "processing" // encrypted artifact publication is a separate required step
		} else if completed > 0 {
			nextState = "partial"
		} else {
			nextState = "blocked"
		}
	} else if completed > 0 || blocked > 0 || failed > 0 {
		nextState = "partial"
	}
	_, err = tx.Exec(ctx, `
		UPDATE identity_privacy_requests SET state=$2,
			failure_reason_category=NULLIF($3,''),updated_at=now(),
			completed_at=CASE WHEN $2='completed' THEN now() ELSE NULL END
		WHERE id=$1
	`, requestID, nextState, outcome.ReasonCategory)
	if err != nil {
		return err
	}
	if err = appendPrivacyRequestEvent(ctx, tx, requestID, actorIdentityID,
		"class_outcome", nextState, outcome.DataClass, policyVersion, outcome.ReasonCategory); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RecordPrivacyExportArtifact records metadata only after a private encrypted
// storage adapter has durably written and verified the ciphertext. No URL,
// object payload, or encryption key material is persisted here.
func (s *Store) RecordPrivacyExportArtifact(ctx context.Context, subjectIdentityID, requestID,
	storageRef, encryptionKeyRef, contentSHA256 string, sizeBytes int64, expiresAt time.Time) error {
	if s == nil || s.DB == nil || strings.TrimSpace(subjectIdentityID) == "" ||
		strings.TrimSpace(requestID) == "" || strings.TrimSpace(storageRef) == "" ||
		len(storageRef) > 200 || strings.TrimSpace(encryptionKeyRef) == "" ||
		len(encryptionKeyRef) > 120 || sizeBytes <= 0 || expiresAt.IsZero() {
		return ErrPrivacyExportIncomplete
	}
	digest, err := hex.DecodeString(contentSHA256)
	if err != nil || len(digest) != 32 {
		return ErrPrivacyExportIncomplete
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var requestType PrivacyRequestType
	var state, policyVersion, actorIdentityID string
	err = tx.QueryRow(ctx, `
		SELECT request_type,state,policy_version,actor_identity_id
		FROM identity_privacy_requests
		WHERE id=$1 AND subject_identity_id=$2 FOR UPDATE
	`, requestID, subjectIdentityID).Scan(&requestType, &state, &policyVersion, &actorIdentityID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPrivacyRequestNotFound
	}
	if err != nil {
		return err
	}
	if requestType != PrivacyRequestTypeExport {
		return ErrPrivacyRequestStateConflict
	}
	var databaseNow time.Time
	if err = tx.QueryRow(ctx, "SELECT now()").Scan(&databaseNow); err != nil {
		return err
	}
	expiresAt = expiresAt.UTC().Truncate(time.Microsecond)
	if !expiresAt.After(databaseNow) {
		return ErrPrivacyExportIncomplete
	}
	var total, completed int
	if err = tx.QueryRow(ctx, `
		SELECT count(*),count(*) FILTER(WHERE status='completed')
		FROM identity_privacy_request_classes WHERE request_id=$1
	`, requestID).Scan(&total, &completed); err != nil {
		return err
	}
	if total == 0 || total != completed {
		return ErrPrivacyExportIncomplete
	}
	if state == "completed" {
		var existingStorageRef, existingKeyRef string
		var existingDigest []byte
		var existingSize int64
		var existingExpiry time.Time
		err = tx.QueryRow(ctx, `
			SELECT storage_ref,encryption_key_ref,content_sha256,size_bytes,expires_at
			FROM identity_privacy_export_artifacts WHERE request_id=$1
		`, requestID).Scan(&existingStorageRef, &existingKeyRef, &existingDigest, &existingSize, &existingExpiry)
		if err != nil {
			return err
		}
		if existingStorageRef != storageRef || existingKeyRef != encryptionKeyRef ||
			existingSize != sizeBytes || !equalPrivacyDigest(existingDigest, digest) ||
			!existingExpiry.Equal(expiresAt.UTC()) {
			return ErrPrivacyRequestStateConflict
		}
		return tx.Commit(ctx)
	}
	if state != "processing" {
		return ErrPrivacyRequestStateConflict
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO identity_privacy_export_artifacts
			(request_id,subject_identity_id,storage_ref,encryption_key_ref,content_sha256,size_bytes,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7)
	`, requestID, subjectIdentityID, storageRef, encryptionKeyRef, digest, sizeBytes, expiresAt.UTC())
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE identity_privacy_requests SET state='completed',result_sha256=$2,
			updated_at=now(),completed_at=now(),failure_reason_category=NULL
		WHERE id=$1
	`, requestID, digest)
	if err != nil {
		return err
	}
	if err = appendPrivacyRequestEvent(ctx, tx, requestID, actorIdentityID,
		"export_artifact_created", "completed", "", policyVersion, ""); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GetPrivacyExportArtifact authorizes retrieval by the original subject and
// records retrieval without exposing a public or presigned URL.
func (s *Store) GetPrivacyExportArtifact(ctx context.Context, subjectIdentityID, requestID string) (PrivacyExportArtifact, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(subjectIdentityID) == "" || strings.TrimSpace(requestID) == "" {
		return PrivacyExportArtifact{}, ErrPrivacyExportIncomplete
	}
	var artifact PrivacyExportArtifact
	var digest []byte
	err := s.DB.QueryRow(ctx, `
		SELECT a.request_id,a.storage_ref,a.encryption_key_ref,a.content_sha256,
			a.size_bytes,a.expires_at,a.retrieved_at
		FROM identity_privacy_export_artifacts a
		JOIN identity_privacy_requests r ON r.id=a.request_id
		WHERE a.request_id=$1 AND a.subject_identity_id=$2
			AND r.subject_identity_id=$2 AND r.state='completed' AND a.expires_at>now()
	`, requestID, subjectIdentityID).Scan(&artifact.RequestID, &artifact.StorageRef,
		&artifact.EncryptionKeyRef, &digest, &artifact.SizeBytes, &artifact.ExpiresAt,
		&artifact.RetrievedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		var requestExists bool
		if lookupErr := s.DB.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM identity_privacy_requests WHERE id=$1 AND subject_identity_id=$2)
		`, requestID, subjectIdentityID).Scan(&requestExists); lookupErr != nil {
			return PrivacyExportArtifact{}, lookupErr
		}
		if !requestExists {
			return PrivacyExportArtifact{}, ErrPrivacyRequestNotFound
		}
		return PrivacyExportArtifact{}, ErrPrivacyExportIncomplete
	}
	if err != nil {
		return PrivacyExportArtifact{}, err
	}
	artifact.ContentSHA256 = hex.EncodeToString(digest)
	return artifact, nil
}

// RecordPrivacyExportArtifactRetrieved appends a successful subject-authorized
// retrieval event only after the storage adapter has returned and the service
// has verified the plaintext digest.
func (s *Store) RecordPrivacyExportArtifactRetrieved(ctx context.Context, subjectIdentityID, requestID string) error {
	if s == nil || s.DB == nil || strings.TrimSpace(subjectIdentityID) == "" || strings.TrimSpace(requestID) == "" {
		return ErrPrivacyExportIncomplete
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var policyVersion, actorIdentityID string
	err = tx.QueryRow(ctx, `
		SELECT r.policy_version,r.actor_identity_id
		FROM identity_privacy_export_artifacts a
		JOIN identity_privacy_requests r ON r.id=a.request_id
		WHERE a.request_id=$1 AND a.subject_identity_id=$2
			AND r.subject_identity_id=$2 AND r.state='completed' AND a.expires_at>now()
		FOR UPDATE OF a
	`, requestID, subjectIdentityID).Scan(&policyVersion, &actorIdentityID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPrivacyExportIncomplete
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		UPDATE identity_privacy_export_artifacts SET retrieved_at=COALESCE(retrieved_at,now())
		WHERE request_id=$1
	`, requestID)
	if err != nil {
		return err
	}
	if err = appendPrivacyRequestEvent(ctx, tx, requestID, actorIdentityID,
		"export_artifact_retrieved", "completed", "", policyVersion, ""); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
