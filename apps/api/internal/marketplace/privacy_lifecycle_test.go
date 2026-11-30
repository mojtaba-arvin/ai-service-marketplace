package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type privacyAdapterFake struct {
	class string
	records []PrivacyExportRecord
	exportErr error
	outcome PrivacyDeletionOutcome
	applyErr error
	calls int
}

func (f *privacyAdapterFake) DataClass() string { return f.class }
func (f *privacyAdapterFake) ExportSubjectData(_ context.Context, _ string) ([]PrivacyExportRecord, error) {
	return f.records, f.exportErr
}
func (f *privacyAdapterFake) ApplySubjectDisposition(_ context.Context, _, _, _ string, policy PrivacyDataClassPolicy) (PrivacyDeletionOutcome, error) {
	f.calls++
	if f.applyErr != nil { return PrivacyDeletionOutcome{}, f.applyErr }
	if f.outcome.DataClass == "" {
		status := "completed"
		if policy.Disposition == PrivacyDispositionRetain { status = "retained" }
		return PrivacyDeletionOutcome{DataClass: f.class, Disposition: policy.Disposition, Status: status}, nil
	}
	return f.outcome, nil
}

func TestPrivacyRegistryRejectsDuplicateAndInvalidAdapters(t *testing.T) {
	adapter := &privacyAdapterFake{class: "identity.profile"}
	if _, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{adapter, adapter}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile"}}); err == nil {
		t.Fatal("duplicate data class was accepted")
	}
	if _, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{&privacyAdapterFake{class: " "}}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile"}}); err == nil {
		t.Fatal("empty data class was accepted")
	}
}


func TestPrivacyAdapterRegistryRequiresExactApprovedInventoryCoverage(t *testing.T) {
	identity := &privacyAdapterFake{class: "identity.profile"}
	inventory := PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile", "orders.customer"}}
	if _, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{identity}, inventory); !errors.Is(err, ErrPrivacyAdapterMissing) {
		t.Fatalf("missing data-class adapter should fail closed: %v", err)
	}
	if _, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{identity}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile", "identity.profile"}}); err == nil {
		t.Fatal("duplicate inventory class was accepted")
	}
}

func TestBuildSubjectPrivacyExportRequiresEveryAdapterAndExactSubject(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	record := PrivacyExportRecord{
		DataClass: "identity.profile", RecordRef: "profile:opaque-1", SchemaVersion: "1",
		SubjectIdentityID: "subject-1", Payload: json.RawMessage(`{"display_name":"Example"}`),
	}
	adapter := &privacyAdapterFake{class: "identity.profile", records: []PrivacyExportRecord{record}}
	registry, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{adapter}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile"}})
	if err != nil { t.Fatal(err) }
	if _, err = BuildSubjectPrivacyExport(ctx, "subject-2", registry, PrivacyExportLimits{MaxRecords: 100, MaxPayloadBytes: 1 << 20}, now); !errors.Is(err, ErrPrivacyExportIncomplete) {
		t.Fatalf("out-of-scope subject record should fail closed, got %v", err)
	}
	adapter.records[0].SubjectIdentityID = "subject-1"
	bundle, err := BuildSubjectPrivacyExport(ctx, "subject-1", registry, PrivacyExportLimits{MaxRecords: 100, MaxPayloadBytes: 1 << 20}, now)
	if err != nil { t.Fatal(err) }
	if bundle.SchemaVersion != "1" || bundle.ContentSHA256 == "" || len(bundle.Classes) != 1 || bundle.Classes[0].Status != "complete" {
		t.Fatalf("unexpected export manifest: %#v", bundle)
	}
}

func TestBuildSubjectPrivacyExportRejectsMalformedAdapterPayload(t *testing.T) {
	adapter := &privacyAdapterFake{class: "identity.profile", records: []PrivacyExportRecord{{
		DataClass: "identity.profile", RecordRef: "profile:1", SchemaVersion: "1",
		SubjectIdentityID: "subject-1", Payload: json.RawMessage(`{"unclosed":`),
	}}}
	registry, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{adapter}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile"}})
	if err != nil { t.Fatal(err) }
	if _, err = BuildSubjectPrivacyExport(context.Background(), "subject-1", registry, PrivacyExportLimits{MaxRecords: 100, MaxPayloadBytes: 1 << 20}, time.Now()); !errors.Is(err, ErrPrivacyExportIncomplete) {
		t.Fatalf("malformed payload should fail closed, got %v", err)
	}
}

func TestApplySubjectPrivacyPolicyPreflightsAndRequiresExplicitRetainBasis(t *testing.T) {
	identity := &privacyAdapterFake{class: "identity.profile"}
	orders := &privacyAdapterFake{class: "orders.customer"}
	registry, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{identity, orders}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile", "orders.customer"}})
	if err != nil { t.Fatal(err) }
	policy := PrivacyPolicy{Version: "policy-v3", InventoryVersion: "inventory-v1", Classes: []PrivacyDataClassPolicy{
		{DataClass: "identity.profile", Disposition: PrivacyDispositionAnonymize},
		{DataClass: "orders.customer", Disposition: PrivacyDispositionRetain},
	}}
	if _, err = ApplySubjectPrivacyPolicy(context.Background(), "request-1", "subject-1", policy, registry); err == nil {
		t.Fatal("retain without explicit legal basis was accepted")
	}
	policy.Classes[1].LegalBasisRef = "adopter-policy-reference-7"
	outcomes, err := ApplySubjectPrivacyPolicy(context.Background(), "request-1", "subject-1", policy, registry)
	if err != nil { t.Fatal(err) }
	if len(outcomes) != 2 || outcomes[1].Status != "retained" || identity.calls != 1 || orders.calls != 1 {
		t.Fatalf("unexpected deletion outcomes: %#v calls=%d/%d", outcomes, identity.calls, orders.calls)
	}
}

func TestApplySubjectPrivacyPolicyDoesNotStartPartialWorkWhenAdapterMissing(t *testing.T) {
	identity := &privacyAdapterFake{class: "identity.profile"}
	registry, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{identity}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile"}})
	if err != nil { t.Fatal(err) }
	policy := PrivacyPolicy{Version: "policy-v1", InventoryVersion: "inventory-v1", Classes: []PrivacyDataClassPolicy{
		{DataClass: "identity.profile", Disposition: PrivacyDispositionDelete},
		{DataClass: "orders.customer", Disposition: PrivacyDispositionDelete},
	}}
	if _, err = ApplySubjectPrivacyPolicy(context.Background(), "request-1", "subject-1", policy, registry); !errors.Is(err, ErrPrivacyAdapterMissing) {
		t.Fatalf("missing adapter should fail closed, got %v", err)
	}
	if identity.calls != 0 { t.Fatalf("preflight failure invoked an adapter %d times", identity.calls) }
}

func TestApplySubjectPrivacyPolicyNeverReportsPartialCompletion(t *testing.T) {
	identity := &privacyAdapterFake{class: "identity.profile"}
	orders := &privacyAdapterFake{class: "orders.customer", applyErr: errors.New("private adapter failure")}
	registry, err := NewPrivacyAdapterRegistry([]PrivacyDataAdapter{identity, orders}, PrivacyDataInventory{Version: "inventory-v1", Classes: []string{"identity.profile", "orders.customer"}})
	if err != nil { t.Fatal(err) }
	policy := PrivacyPolicy{Version: "policy-v1", InventoryVersion: "inventory-v1", Classes: []PrivacyDataClassPolicy{
		{DataClass: "identity.profile", Disposition: PrivacyDispositionDelete},
		{DataClass: "orders.customer", Disposition: PrivacyDispositionDelete},
	}}
	outcomes, err := ApplySubjectPrivacyPolicy(context.Background(), "request-1", "subject-1", policy, registry)
	if !errors.Is(err, ErrPrivacyDeletionIncomplete) || len(outcomes) != 1 {
		t.Fatalf("partial adapter failure must remain incomplete: outcomes=%#v err=%v", outcomes, err)
	}
}

type deviceVerifierFake struct { result DeviceProofVerification; err error }
func (f deviceVerifierFake) Verify(context.Context, DeviceProofChallenge, []byte) (DeviceProofVerification, error) {
	return f.result, f.err
}

type deviceProofUseStoreFake struct { calls int; err error }
func (f *deviceProofUseStoreFake) ConsumeDeviceProof(context.Context, DeviceProofChallenge, DeviceProofVerification) error {
	f.calls++
	return f.err
}

func validDeviceProof(now time.Time) (DeviceProofPolicy, DeviceProofChallenge, DeviceProofVerification) {
	policy := DeviceProofPolicy{Version: "policy-v4", Actions: map[string]DeviceProofRequirement{
		"device.trust": {Purpose: DeviceProofPurposeTrust, ProviderID: "configured-verifier", ProofType: "adopter-proof-v1", MaxAge: 2 * time.Minute},
	}}
	challenge := DeviceProofChallenge{
		Purpose: DeviceProofPurposeTrust, IdentityID: "identity-1", SessionID: "session-1",
		DeviceID: "device-1", Action: "device.trust", Nonce: "nonce-1", PolicyVersion: "policy-v4",
		ProviderID: "configured-verifier", ProofType: "adopter-proof-v1", ExpiresAt: now.Add(time.Minute),
	}
	verified := DeviceProofVerification{
		Verified: true, Purpose: challenge.Purpose, IdentityID: challenge.IdentityID, SessionID: challenge.SessionID,
		DeviceID: challenge.DeviceID, Action: challenge.Action, Nonce: challenge.Nonce,
		PolicyVersion: challenge.PolicyVersion, ProviderID: challenge.ProviderID, ProofType: challenge.ProofType,
		VerifiedAt: now.Add(-time.Second), ExpiresAt: now.Add(30*time.Second), EvidenceRef: "opaque-proof-ref",
	}
	return policy, challenge, verified
}


func TestValidateDeviceProofPolicyRequiresExplicitBoundedActionRequirements(t *testing.T) {
	if err := ValidateDeviceProofPolicy(DeviceProofPolicy{}); !errors.Is(err, ErrDeviceProofPolicyMissing) {
		t.Fatalf("empty policy should fail closed: %v", err)
	}
	if err := ValidateDeviceProofPolicy(DeviceProofPolicy{Version: "policy-v1", Actions: map[string]DeviceProofRequirement{
		"sensitive.action": {Purpose: DeviceProofPurposeStepUp, ProviderID: "configured-verifier", ProofType: "adopter-proof-v1"},
	}}); !errors.Is(err, ErrDeviceProofPolicyMissing) {
		t.Fatalf("missing max-age requirement should fail closed: %v", err)
	}
	if err := ValidateDeviceProofPolicy(DeviceProofPolicy{Version: "policy-v1", Actions: map[string]DeviceProofRequirement{
		"sensitive.action": {Purpose: DeviceProofPurposeStepUp, ProviderID: "configured-verifier", ProofType: "adopter-proof-v1", MaxAge: time.Minute},
	}}); err != nil {
		t.Fatalf("explicit valid policy rejected: %v", err)
	}
}

func TestVerifyBoundDeviceProofBindsEveryContextFieldAndConsumesNonce(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	policy, challenge, verified := validDeviceProof(now)
	useStore := &deviceProofUseStoreFake{}
	got, err := VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("opaque assertion"),
		deviceVerifierFake{result: verified}, useStore, now)
	if err != nil { t.Fatal(err) }
	if got.EvidenceRef != "opaque-proof-ref" || useStore.calls != 1 {
		t.Fatalf("proof was not accepted and consumed: %#v calls=%d", got, useStore.calls)
	}
	verified.Action = "other.sensitive.action"
	if _, err = VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("opaque assertion"),
		deviceVerifierFake{result: verified}, &deviceProofUseStoreFake{}, now); !errors.Is(err, ErrDeviceProofRejected) {
		t.Fatalf("proof for another action was accepted: %v", err)
	}
	verified.Action = challenge.Action
	verified.Purpose = DeviceProofPurposeStepUp
	if _, err = VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("opaque assertion"),
		deviceVerifierFake{result: verified}, &deviceProofUseStoreFake{}, now); !errors.Is(err, ErrDeviceProofRejected) {
		t.Fatalf("step-up proof was accepted for device-trust purpose: %v", err)
	}
}

func TestVerifyBoundDeviceProofFailsClosedForMissingPolicyProviderAndReplay(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	policy, challenge, verified := validDeviceProof(now)
	if _, err := VerifyBoundDeviceProof(context.Background(), DeviceProofPolicy{}, challenge, []byte("proof"),
		deviceVerifierFake{result: verified}, &deviceProofUseStoreFake{}, now); !errors.Is(err, ErrDeviceProofPolicyMissing) {
		t.Fatalf("missing policy should fail closed: %v", err)
	}
	if _, err := VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("proof"),
		deviceVerifierFake{result: verified}, nil, now); !errors.Is(err, ErrDeviceProofRejected) {
		t.Fatalf("missing replay store should fail closed: %v", err)
	}
	replay := &deviceProofUseStoreFake{err: errors.New("nonce already used")}
	if _, err := VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("proof"),
		deviceVerifierFake{result: verified}, replay, now); !errors.Is(err, ErrDeviceProofReplay) {
		t.Fatalf("replayed nonce should fail closed: %v", err)
	}
}

func TestVerifyBoundDeviceProofRejectsExpiredAndCrossSessionProofs(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	policy, challenge, verified := validDeviceProof(now)
	challenge.ExpiresAt = now.Add(-time.Second)
	if _, err := VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("proof"),
		deviceVerifierFake{result: verified}, &deviceProofUseStoreFake{}, now); !errors.Is(err, ErrDeviceProofRejected) {
		t.Fatalf("expired challenge should fail: %v", err)
	}
	_, challenge, verified = validDeviceProof(now)
	verified.SessionID = "other-session"
	if _, err := VerifyBoundDeviceProof(context.Background(), policy, challenge, []byte("proof"),
		deviceVerifierFake{result: verified}, &deviceProofUseStoreFake{}, now); !errors.Is(err, ErrDeviceProofRejected) {
		t.Fatalf("cross-session proof should fail: %v", err)
	}
}
