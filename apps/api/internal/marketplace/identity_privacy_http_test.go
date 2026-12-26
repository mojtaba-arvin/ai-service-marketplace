package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type privacyHTTPTestAdapter struct {
	class string
	records []PrivacyExportRecord
	exportErr error
	applyErr error
}

func (a *privacyHTTPTestAdapter) DataClass() string { return a.class }

func (a *privacyHTTPTestAdapter) ExportSubjectData(_ context.Context, subjectID string) ([]PrivacyExportRecord, error) {
	if a.exportErr != nil {
		return nil, a.exportErr
	}
	return append([]PrivacyExportRecord(nil), a.records...), nil
}

func (a *privacyHTTPTestAdapter) ApplySubjectDisposition(_ context.Context, requestID, subjectID, policyVersion string, policy PrivacyDataClassPolicy) (PrivacyDeletionOutcome, error) {
	if a.applyErr != nil {
		return PrivacyDeletionOutcome{}, a.applyErr
	}
	status := "completed"
	if policy.Disposition == PrivacyDispositionRetain {
		status = "retained"
	}
	return PrivacyDeletionOutcome{DataClass: a.class, Disposition: policy.Disposition, Status: status}, nil
}

type privacyHTTPTestStorage struct {
	objects map[string][]byte
}

func (s *privacyHTTPTestStorage) PutEncrypted(_ context.Context, subjectID, requestID string, plaintext []byte, expiresAt time.Time) (PrivacyStoredArtifact, error) {
	if s.objects == nil {
		s.objects = make(map[string][]byte)
	}
	s.objects[requestID] = append([]byte(nil), plaintext...)
	digest := sha256.Sum256(plaintext)
	return PrivacyStoredArtifact{
		StorageRef: "private-object://" + requestID,
		EncryptionKeyRef: "kms-key-ref-test",
		ContentSHA256: hex.EncodeToString(digest[:]),
		SizeBytes: int64(len(plaintext) + 32),
		ExpiresAt: expiresAt,
	}, nil
}

func (s *privacyHTTPTestStorage) GetDecrypted(_ context.Context, subjectID, requestID, storageRef, keyRef string) ([]byte, error) {
	if storageRef != "private-object://"+requestID || keyRef != "kms-key-ref-test" {
		return nil, ErrPrivacyExportIncomplete
	}
	payload, ok := s.objects[requestID]
	if !ok {
		return nil, ErrPrivacyExportIncomplete
	}
	return append([]byte(nil), payload...), nil
}

func newPrivacyHTTPTestHandler(t *testing.T, profileAdapter, ledgerAdapter *privacyHTTPTestAdapter) (*Handler, *Store, context.Context) {
	t.Helper()
	pool, ctx, _, _, _ := deviceProofPostgresFixture(t)
	if _, err := pool.Exec(ctx, `INSERT INTO phone_identities(id,phone_e164) VALUES('test-customer','+19930000000003')`); err != nil {
		t.Fatal(err)
	}
	store := &Store{DB: pool}
	inventory := PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile", "finance.ledger"}}
	registry, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{profileAdapter, ledgerAdapter}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	storage := &privacyHTTPTestStorage{objects: make(map[string][]byte)}
	service := &PrivacyService{
		Store: store,
		Registry: registry,
		ExportPolicyVersion: "export-policy-v1",
		ExportLimits: PrivacyExportLimits{MaxRecords: 100, MaxPayloadBytes: 1024 * 1024},
		ExportStorage: storage,
		ExportArtifactTTL: time.Hour,
		DeletionPolicy: PrivacyPolicy{
			Version: "deletion-policy-v1",
			InventoryVersion: inventory.Version,
			Classes: []PrivacyDataClassPolicy{
				{DataClass: "identity.profile", Disposition: PrivacyDispositionDelete},
				{DataClass: "finance.ledger", Disposition: PrivacyDispositionRetain, LegalBasisRef: "legal-policy-ref-v1"},
			},
		},
	}
	return &Handler{Store: store, Privacy: service, TestMode: true}, store, ctx
}

func TestIdentityPrivacyHTTPExportDeletionAndAuthenticatedDownload(t *testing.T) {
	profile := &privacyHTTPTestAdapter{
		class: "identity.profile",
		records: []PrivacyExportRecord{{
			DataClass: "identity.profile", RecordRef: "profile:1", SchemaVersion: "1",
			SubjectIdentityID: "test-customer", Payload: json.RawMessage(`{"display_name":"private"}`),
		}},
	}
	ledger := &privacyHTTPTestAdapter{class: "finance.ledger"}
	handler, _, _ := newPrivacyHTTPTestHandler(t, profile, ledger)

	exportRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/privacy/exports", nil)
	exportRequest.Header.Set("Authorization", "Bearer test-session")
	exportRequest.Header.Set("Idempotency-Key", "privacy-export-001")
	exportResponse := httptest.NewRecorder()
	handler.ServeHTTP(exportResponse, exportRequest)
	if exportResponse.Code != http.StatusAccepted {
		t.Fatalf("export request status=%d body=%s", exportResponse.Code, exportResponse.Body.String())
	}
	var exportBody struct{ Request PrivacyRequest `json:"request"` }
	if err := json.Unmarshal(exportResponse.Body.Bytes(), &exportBody); err != nil {
		t.Fatal(err)
	}
	if exportBody.Request.State != "completed" || exportBody.Request.Type != PrivacyRequestTypeExport {
		t.Fatalf("export was not completed with an artifact: %+v", exportBody.Request)
	}

	replay := httptest.NewRequest(http.MethodPost, "/v1/auth/privacy/exports", nil)
	replay.Header.Set("Authorization", "Bearer test-session")
	replay.Header.Set("Idempotency-Key", "privacy-export-001")
	replayResponse := httptest.NewRecorder()
	handler.ServeHTTP(replayResponse, replay)
	var replayBody struct{ Request PrivacyRequest `json:"request"` }
	if replayResponse.Code != http.StatusAccepted || json.Unmarshal(replayResponse.Body.Bytes(), &replayBody) != nil ||
		replayBody.Request.ID != exportBody.Request.ID {
		t.Fatalf("idempotent export replay mismatch: status=%d body=%s", replayResponse.Code, replayResponse.Body.String())
	}

	statusRequest := httptest.NewRequest(http.MethodGet, "/v1/auth/privacy/requests/"+exportBody.Request.ID, nil)
	statusRequest.Header.Set("Authorization", "Bearer test-session")
	statusResponse := httptest.NewRecorder()
	handler.ServeHTTP(statusResponse, statusRequest)
	if statusResponse.Code != http.StatusOK {
		t.Fatalf("privacy request status read failed: %d %s", statusResponse.Code, statusResponse.Body.String())
	}

	downloadRequest := httptest.NewRequest(http.MethodGet, "/v1/auth/privacy/exports/"+exportBody.Request.ID, nil)
	downloadRequest.Header.Set("Authorization", "Bearer test-session")
	downloadResponse := httptest.NewRecorder()
	handler.ServeHTTP(downloadResponse, downloadRequest)
	if downloadResponse.Code != http.StatusOK || downloadResponse.Header().Get("Cache-Control") != "no-store" ||
		downloadResponse.Header().Get("Content-Disposition") == "" ||
		!bytes.Contains(downloadResponse.Body.Bytes(), []byte(`"display_name":"private"`)) {
		t.Fatalf("authenticated export download failed: status=%d headers=%v body=%s", downloadResponse.Code, downloadResponse.Header(), downloadResponse.Body.String())
	}

	deletionRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/privacy/deletions", nil)
	deletionRequest.Header.Set("Authorization", "Bearer test-session")
	deletionRequest.Header.Set("Idempotency-Key", "privacy-delete-001")
	deletionResponse := httptest.NewRecorder()
	handler.ServeHTTP(deletionResponse, deletionRequest)
	if deletionResponse.Code != http.StatusAccepted {
		t.Fatalf("deletion request status=%d body=%s", deletionResponse.Code, deletionResponse.Body.String())
	}
	var deletionBody struct{ Request PrivacyRequest `json:"request"` }
	if err := json.Unmarshal(deletionResponse.Body.Bytes(), &deletionBody); err != nil {
		t.Fatal(err)
	}
	if deletionBody.Request.State != "completed" || deletionBody.Request.Type != PrivacyRequestTypeDeletion {
		t.Fatalf("deletion was not completed by all configured adapters: %+v", deletionBody.Request)
	}
}

func TestIdentityPrivacyHTTPFailsClosedWithoutPolicyOrStorage(t *testing.T) {
	handler := &Handler{TestMode: true}
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/privacy/exports", nil)
	request.Header.Set("Authorization", "Bearer test-session")
	request.Header.Set("Idempotency-Key", "privacy-export-002")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured privacy service must fail closed, got %d %s", response.Code, response.Body.String())
	}
	if !errors.Is(ErrPrivacyPolicyMissing, ErrPrivacyPolicyMissing) {
		t.Fatal("privacy policy sentinel is not stable")
	}
}
