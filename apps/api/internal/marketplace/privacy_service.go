package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"
)

type PrivacyStoredArtifact struct {
	StorageRef string
	EncryptionKeyRef string
	ContentSHA256 string
	SizeBytes int64
	ExpiresAt time.Time
}

// PrivacyExportStorage is an adopter-provided private encrypted store. PutEncrypted
// must durably write ciphertext and verify its read-back before returning. It must
// be idempotent by requestID. GetDecrypted must authorize the same subject/request
// and must never return a public or presigned URL.
type PrivacyExportStorage interface {
	PutEncrypted(context.Context, string, string, []byte, time.Time) (PrivacyStoredArtifact, error)
	GetDecrypted(context.Context, string, string, string, string) ([]byte, error)
}

type PrivacyService struct {
	Store *Store
	Registry *PrivacyAdapterRegistry
	ExportPolicyVersion string
	ExportLimits PrivacyExportLimits
	ExportStorage PrivacyExportStorage
	ExportArtifactTTL time.Duration
	DeletionPolicy PrivacyPolicy
}

func (s *PrivacyService) RequestExport(ctx context.Context, subjectIdentityID, idempotencyKey string) (PrivacyRequest, error) {
	if s == nil || s.Store == nil || s.Registry == nil || s.ExportStorage == nil ||
		strings.TrimSpace(s.ExportPolicyVersion) == "" || len(s.ExportPolicyVersion) > 80 ||
		s.ExportArtifactTTL <= 0 || s.ExportLimits.MaxRecords <= 0 || s.ExportLimits.MaxPayloadBytes <= 0 {
		return PrivacyRequest{}, ErrPrivacyPolicyMissing
	}
	classes := make([]PrivacyRequestClassInput, 0, len(s.Registry.dataClasses))
	for _, class := range s.Registry.dataClasses {
		classes = append(classes, PrivacyRequestClassInput{DataClass: class, Disposition: "export"})
	}
	request, _, err := s.Store.CreatePrivacyRequest(ctx, PrivacyRequestInput{
		SubjectIdentityID: subjectIdentityID,
		ActorIdentityID: subjectIdentityID,
		Type: PrivacyRequestTypeExport,
		InventoryVersion: s.Registry.inventoryVersion,
		PolicyVersion: s.ExportPolicyVersion,
		IdempotencyKey: idempotencyKey,
		Classes: classes,
	})
	if err != nil {
		return PrivacyRequest{}, err
	}
	if request.State == "completed" {
		return request, nil
	}

	now := time.Now().UTC()
	bundleCreatedAt := request.CreatedAt.UTC()
	if bundleCreatedAt.IsZero() {
		return request, ErrPrivacyExportIncomplete
	}
	bundle, buildErr := BuildSubjectPrivacyExport(ctx, subjectIdentityID, s.Registry, s.ExportLimits, bundleCreatedAt)
	if buildErr != nil {
		current, _ := s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
		for _, class := range current.Classes {
			if class.Status == "pending" || class.Status == "blocked" || class.Status == "failed" {
				_ = s.Store.RecordPrivacyClassOutcome(ctx, subjectIdentityID, request.ID, PrivacyClassOutcome{
					DataClass: class.DataClass, Status: "blocked", ReasonCategory: "export_incomplete",
				})
			}
		}
		current, _ = s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
		return current, ErrPrivacyExportIncomplete
	}

	for _, manifest := range bundle.Classes {
		records := make([]PrivacyExportRecord, 0, manifest.RecordCount)
		for _, record := range bundle.Records {
			if record.DataClass == manifest.DataClass {
				records = append(records, record)
			}
		}
		sort.Slice(records, func(i, j int) bool { return records[i].RecordRef < records[j].RecordRef })
		encodedRecords, encodeErr := json.Marshal(records)
		if encodeErr != nil {
			return request, ErrPrivacyExportIncomplete
		}
		classDigest := sha256.Sum256(encodedRecords)
		recordCount := manifest.RecordCount
		if err = s.Store.RecordPrivacyClassOutcome(ctx, subjectIdentityID, request.ID, PrivacyClassOutcome{
			DataClass: manifest.DataClass,
			Status: "completed",
			RecordCount: &recordCount,
			ContentSHA256: hex.EncodeToString(classDigest[:]),
		}); err != nil {
			current, _ := s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
			return current, ErrPrivacyExportIncomplete
		}
	}

	payload, err := json.Marshal(bundle)
	if err != nil {
		return request, ErrPrivacyExportIncomplete
	}
	if int64(len(payload)) > s.ExportLimits.MaxPayloadBytes {
		return request, ErrPrivacyExportIncomplete
	}
	artifactDigest := sha256.Sum256(payload)
	contentSHA256 := hex.EncodeToString(artifactDigest[:])
	requestedExpiry := now.Add(s.ExportArtifactTTL)
	if !requestedExpiry.After(now) {
		return request, ErrPrivacyPolicyMissing
	}
	stored, storageErr := s.ExportStorage.PutEncrypted(ctx, subjectIdentityID, request.ID, payload, requestedExpiry)
	if storageErr != nil || !validPrivacyStorageReference(stored.StorageRef) ||
		!validPrivacyKeyReference(stored.EncryptionKeyRef) || stored.ContentSHA256 != contentSHA256 ||
		stored.SizeBytes <= 0 || !stored.ExpiresAt.After(now) || stored.ExpiresAt.After(requestedExpiry) {
		current, _ := s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
		return current, ErrPrivacyExportIncomplete
	}
	if err = s.Store.RecordPrivacyExportArtifact(ctx, subjectIdentityID, request.ID,
		stored.StorageRef, stored.EncryptionKeyRef, contentSHA256, stored.SizeBytes, stored.ExpiresAt); err != nil {
		current, _ := s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
		return current, ErrPrivacyExportIncomplete
	}
	return s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
}

func (s *PrivacyService) RequestDeletion(ctx context.Context, subjectIdentityID, idempotencyKey string) (PrivacyRequest, error) {
	if s == nil || s.Store == nil || s.Registry == nil {
		return PrivacyRequest{}, ErrPrivacyPolicyMissing
	}
	classes, err := validatePrivacyPolicy(s.DeletionPolicy)
	if err != nil || s.DeletionPolicy.InventoryVersion != s.Registry.inventoryVersion ||
		len(classes) != len(s.Registry.dataClasses) {
		return PrivacyRequest{}, ErrPrivacyPolicyMissing
	}
	requestClasses := make([]PrivacyRequestClassInput, 0, len(classes))
	for i, class := range classes {
		if class.DataClass != s.Registry.dataClasses[i] {
			return PrivacyRequest{}, ErrPrivacyPolicyMissing
		}
		requestClasses = append(requestClasses, PrivacyRequestClassInput{
			DataClass: class.DataClass,
			Disposition: class.Disposition,
			LegalBasisRef: class.LegalBasisRef,
		})
	}
	request, _, err := s.Store.CreatePrivacyRequest(ctx, PrivacyRequestInput{
		SubjectIdentityID: subjectIdentityID,
		ActorIdentityID: subjectIdentityID,
		Type: PrivacyRequestTypeDeletion,
		InventoryVersion: s.Registry.inventoryVersion,
		PolicyVersion: s.DeletionPolicy.Version,
		IdempotencyKey: idempotencyKey,
		Classes: requestClasses,
	})
	if err != nil {
		return PrivacyRequest{}, err
	}
	if request.State == "completed" {
		return request, nil
	}

	outcomes, applyErr := ApplySubjectPrivacyPolicy(ctx, request.ID, subjectIdentityID, s.DeletionPolicy, s.Registry)
	outcomeClasses := make(map[string]bool, len(outcomes))
	for _, outcome := range outcomes {
		outcomeClasses[outcome.DataClass] = true
		if err = s.Store.RecordPrivacyClassOutcome(ctx, subjectIdentityID, request.ID, PrivacyClassOutcome{
			DataClass: outcome.DataClass,
			Status: outcome.Status,
		}); err != nil {
			current, _ := s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
			return current, ErrPrivacyDeletionIncomplete
		}
	}
	current, err := s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
	if err != nil {
		return PrivacyRequest{}, err
	}
	if applyErr != nil || len(outcomes) != len(classes) {
		for _, class := range current.Classes {
			if outcomeClasses[class.DataClass] || (class.Status != "pending" && class.Status != "blocked" && class.Status != "failed") {
				continue
			}
			if err = s.Store.RecordPrivacyClassOutcome(ctx, subjectIdentityID, request.ID, PrivacyClassOutcome{
				DataClass: class.DataClass,
				Status: "blocked",
				ReasonCategory: "adapter_unavailable",
			}); err != nil {
				current, _ = s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
				return current, ErrPrivacyDeletionIncomplete
			}
		}
		current, err = s.Store.GetPrivacyRequest(ctx, subjectIdentityID, request.ID)
		if err != nil {
			return PrivacyRequest{}, err
		}
	}
	if applyErr != nil || current.State != "completed" {
		return current, ErrPrivacyDeletionIncomplete
	}
	return current, nil
}

func validPrivacyStorageReference(ref string) bool {
	value := strings.TrimSpace(ref)
	lower := strings.ToLower(value)
	return value != "" && len(value) <= 200 && !strings.ContainsAny(value, "?# \t\r\n") &&
		!strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://")
}

func validPrivacyKeyReference(ref string) bool {
	value := strings.TrimSpace(ref)
	lower := strings.ToLower(value)
	return value != "" && len(value) <= 120 && !strings.ContainsAny(value, "?# \t\r\n") &&
		!strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://")
}

func (s *PrivacyService) DownloadExport(ctx context.Context, subjectIdentityID, requestID string) ([]byte, error) {
	if s == nil || s.Store == nil || s.ExportStorage == nil || s.ExportLimits.MaxPayloadBytes <= 0 {
		return nil, ErrPrivacyPolicyMissing
	}
	artifact, err := s.Store.GetPrivacyExportArtifact(ctx, subjectIdentityID, requestID)
	if err != nil {
		return nil, err
	}
	plaintext, err := s.ExportStorage.GetDecrypted(ctx, subjectIdentityID, requestID, artifact.StorageRef, artifact.EncryptionKeyRef)
	if err != nil {
		return nil, ErrPrivacyExportIncomplete
	}
	if len(plaintext) == 0 || int64(len(plaintext)) > s.ExportLimits.MaxPayloadBytes {
		return nil, ErrPrivacyExportIncomplete
	}
	digest := sha256.Sum256(plaintext)
	if hex.EncodeToString(digest[:]) != artifact.ContentSHA256 {
		return nil, ErrPrivacyExportIncomplete
	}
	if err = s.Store.RecordPrivacyExportArtifactRetrieved(ctx, subjectIdentityID, requestID); err != nil {
		return nil, ErrPrivacyExportIncomplete
	}
	return plaintext, nil
}
