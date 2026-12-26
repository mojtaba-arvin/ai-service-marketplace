package marketplace

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPrivacyRequestPostgresExportLifecycleAndSubjectBinding(t *testing.T) {
	pool, ctx, identityID, _, _ := deviceProofPostgresFixture(t)
	store := &Store{DB: pool}
	if _, err := pool.Exec(ctx, `INSERT INTO phone_identities(id,phone_e164) VALUES('privacy-other','+19930000000002')`); err != nil {
		t.Fatal(err)
	}
	input := PrivacyRequestInput{
		SubjectIdentityID: identityID,
		ActorIdentityID: identityID,
		Type: PrivacyRequestTypeExport,
		InventoryVersion: "inventory-v1",
		PolicyVersion: "export-policy-v1",
		IdempotencyKey: "export-request-key",
		Classes: []PrivacyRequestClassInput{
			{DataClass: "identity.profile", Disposition: "export"},
			{DataClass: "orders.customer", Disposition: "export"},
		},
	}
	request, created, err := store.CreatePrivacyRequest(ctx, input)
	if err != nil {
		t.Fatalf("create privacy export request: %v", err)
	}
	if !created || request.State != "pending" || len(request.Classes) != 2 {
		t.Fatalf("unexpected new request: created=%v request=%+v", created, request)
	}
	replayed, created, err := store.CreatePrivacyRequest(ctx, input)
	if err != nil || created || replayed.ID != request.ID {
		t.Fatalf("idempotent replay: created=%v id=%q err=%v", created, replayed.ID, err)
	}
	conflicting := input
	conflicting.PolicyVersion = "different-policy-v1"
	if _, _, err = store.CreatePrivacyRequest(ctx, conflicting); !errors.Is(err, ErrPrivacyRequestConflict) {
		t.Fatalf("idempotency key with a different fingerprint should conflict, got %v", err)
	}
	if _, _, err = store.CreatePrivacyRequest(ctx, PrivacyRequestInput{
		SubjectIdentityID: identityID, ActorIdentityID: "privacy-other",
		Type: PrivacyRequestTypeExport, InventoryVersion: "inventory-v1",
		PolicyVersion: "export-policy-v1", IdempotencyKey: "spoof-subject",
		Classes: input.Classes,
	}); !errors.Is(err, ErrPrivacyDeletionIncomplete) {
		t.Fatalf("client-selected subject should be rejected, got %v", err)
	}

	recordCount := 1
	digest := strings.Repeat("a", 64)
	firstOutcome := PrivacyClassOutcome{
		DataClass: "identity.profile", Status: "completed", RecordCount: &recordCount, ContentSHA256: digest,
	}
	if err = store.RecordPrivacyClassOutcome(ctx, identityID, request.ID, firstOutcome); err != nil {
		t.Fatalf("record first export class: %v", err)
	}
	if err = store.RecordPrivacyClassOutcome(ctx, identityID, request.ID, firstOutcome); err != nil {
		t.Fatalf("exact class outcome replay should be idempotent: %v", err)
	}
	if err = store.RecordPrivacyExportArtifact(ctx, identityID, request.ID,
		"private-object://exports/one", "kms-key-ref-v1", digest, 128, time.Now().UTC().Add(time.Hour)); !errors.Is(err, ErrPrivacyExportIncomplete) {
		t.Fatalf("artifact must not publish before every class completes: %v", err)
	}
	if err = store.RecordPrivacyClassOutcome(ctx, identityID, request.ID, PrivacyClassOutcome{
		DataClass: "orders.customer", Status: "completed", RecordCount: &recordCount, ContentSHA256: strings.Repeat("b", 64),
	}); err != nil {
		t.Fatalf("record second export class: %v", err)
	}
	expiresAt := time.Now().UTC().Add(time.Hour)
	if err = store.RecordPrivacyExportArtifact(ctx, identityID, request.ID,
		"private-object://exports/one", "kms-key-ref-v1", digest, 128, expiresAt); err != nil {
		t.Fatalf("record encrypted artifact metadata: %v", err)
	}
	if err = store.RecordPrivacyExportArtifact(ctx, identityID, request.ID,
		"private-object://exports/one", "kms-key-ref-v1", digest, 128, expiresAt); err != nil {
		t.Fatalf("exact artifact publication replay should be idempotent: %v", err)
	}
	artifact, err := store.GetPrivacyExportArtifact(ctx, identityID, request.ID)
	if err != nil {
		t.Fatalf("read artifact metadata: %v", err)
	}
	if artifact.StorageRef != "private-object://exports/one" || artifact.EncryptionKeyRef != "kms-key-ref-v1" ||
		artifact.ContentSHA256 != digest || artifact.SizeBytes != 128 || artifact.RetrievedAt != nil {
		t.Fatalf("unexpected artifact metadata before retrieval: %+v", artifact)
	}
	if err = store.RecordPrivacyExportArtifactRetrieved(ctx, identityID, request.ID); err != nil {
		t.Fatalf("record verified artifact retrieval: %v", err)
	}
	artifact, err = store.GetPrivacyExportArtifact(ctx, identityID, request.ID)
	if err != nil || artifact.RetrievedAt == nil {
		t.Fatalf("retrieval timestamp was not recorded: artifact=%+v err=%v", artifact, err)
	}
	if _, err = store.GetPrivacyExportArtifact(ctx, "privacy-other", request.ID); !errors.Is(err, ErrPrivacyExportIncomplete) {
		t.Fatalf("cross-subject artifact retrieval should fail closed, got %v", err)
	}
	final, err := store.GetPrivacyRequest(ctx, identityID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.State != "completed" || final.ResultSHA256 != digest || final.CompletedAt == nil {
		t.Fatalf("export request was not completed with its artifact: %+v", final)
	}
	var events int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM identity_privacy_request_events WHERE request_id=$1", request.ID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 5 {
		t.Fatalf("privacy audit events = %d, want request + two class outcomes + artifact create + retrieval", events)
	}
	if _, err = pool.Exec(ctx, "UPDATE identity_privacy_request_events SET reason_category='rewritten' WHERE request_id=$1", request.ID); err == nil {
		t.Fatal("append-only privacy audit event accepted an update")
	}
}

func TestPrivacyRequestPostgresDeletionRequiresExplicitRetainBasis(t *testing.T) {
	pool, ctx, identityID, _, _ := deviceProofPostgresFixture(t)
	store := &Store{DB: pool}
	input := PrivacyRequestInput{
		SubjectIdentityID: identityID,
		ActorIdentityID: identityID,
		Type: PrivacyRequestTypeDeletion,
		InventoryVersion: "inventory-v1",
		PolicyVersion: "deletion-policy-v1",
		IdempotencyKey: "deletion-request-key",
		Classes: []PrivacyRequestClassInput{
			{DataClass: "identity.profile", Disposition: PrivacyDispositionDelete},
			{DataClass: "finance.ledger", Disposition: PrivacyDispositionRetain, LegalBasisRef: "legal-policy-ref-2026-01"},
		},
	}
	if _, _, err := store.CreatePrivacyRequest(ctx, PrivacyRequestInput{
		SubjectIdentityID: identityID, ActorIdentityID: identityID,
		Type: PrivacyRequestTypeDeletion, InventoryVersion: "inventory-v1",
		PolicyVersion: "deletion-policy-v1", IdempotencyKey: "missing-retain-basis",
		Classes: []PrivacyRequestClassInput{{DataClass: "finance.ledger", Disposition: PrivacyDispositionRetain}},
	}); !errors.Is(err, ErrPrivacyDeletionIncomplete) {
		t.Fatalf("retention without explicit legal basis should fail closed, got %v", err)
	}
	request, created, err := store.CreatePrivacyRequest(ctx, input)
	if err != nil || !created {
		t.Fatalf("create deletion request: created=%v err=%v", created, err)
	}
	if err = store.RecordPrivacyClassOutcome(ctx, identityID, request.ID, PrivacyClassOutcome{
		DataClass: "identity.profile", Status: "blocked", ReasonCategory: "adapter_unavailable",
	}); err != nil {
		t.Fatalf("record retryable deletion block: %v", err)
	}
	if err = store.RecordPrivacyClassOutcome(ctx, identityID, request.ID, PrivacyClassOutcome{
		DataClass: "identity.profile", Status: "completed",
	}); err != nil {
		t.Fatalf("retry blocked deletion class: %v", err)
	}
	partial, err := store.GetPrivacyRequest(ctx, identityID, request.ID)
	if err != nil || partial.State != "partial" {
		t.Fatalf("request should remain partial while another class is pending: state=%q err=%v", partial.State, err)
	}
	if err = store.RecordPrivacyClassOutcome(ctx, identityID, request.ID, PrivacyClassOutcome{
		DataClass: "finance.ledger", Status: "retained",
	}); err != nil {
		t.Fatalf("record explicit retention outcome: %v", err)
	}
	final, err := store.GetPrivacyRequest(ctx, identityID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	retentionEvidenceFound := false
	for _, class := range final.Classes {
		if class.DataClass == "finance.ledger" && class.Disposition == PrivacyDispositionRetain &&
			class.Status == "retained" && class.LegalBasisRef == "legal-policy-ref-2026-01" {
			retentionEvidenceFound = true
		}
	}
	if final.State != "completed" || final.CompletedAt == nil || !retentionEvidenceFound {
		t.Fatalf("deletion request did not complete with explicit retention evidence: %+v", final)
	}
}
