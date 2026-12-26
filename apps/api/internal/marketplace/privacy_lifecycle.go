package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var (
	ErrPrivacyPolicyMissing = errors.New("privacy policy is missing")
	ErrPrivacyAdapterMissing = errors.New("privacy data adapter is missing")
	ErrPrivacyExportIncomplete = errors.New("privacy export is incomplete")
	ErrPrivacyDeletionIncomplete = errors.New("privacy deletion is incomplete")
	ErrDeviceProofPolicyMissing = errors.New("device proof policy is missing")
	ErrDeviceProofRejected = errors.New("device proof rejected")
	ErrDeviceProofReplay = errors.New("device proof nonce was already consumed")
)

type PrivacyDisposition string

const (
	PrivacyDispositionDelete PrivacyDisposition = "delete"
	PrivacyDispositionAnonymize PrivacyDisposition = "anonymize"
	PrivacyDispositionRetain PrivacyDisposition = "retain"
)

type PrivacyDataClassPolicy struct {
	DataClass string `json:"data_class"`
	Disposition PrivacyDisposition `json:"disposition"`
	LegalBasisRef string `json:"legal_basis_ref,omitempty"`
}

type PrivacyDataInventory struct {
	Version string `json:"version"`
	Classes []string `json:"classes"`
}

type PrivacyPolicy struct {
	Version string `json:"version"`
	InventoryVersion string `json:"inventory_version"`
	Classes []PrivacyDataClassPolicy `json:"classes"`
}

type PrivacyExportRecord struct {
	DataClass string `json:"data_class"`
	RecordRef string `json:"record_ref"`
	SchemaVersion string `json:"schema_version"`
	SubjectIdentityID string `json:"subject_identity_id"`
	Payload json.RawMessage `json:"payload"`
}

type PrivacyDataAdapter interface {
	DataClass() string
	ExportSubjectData(context.Context, string) ([]PrivacyExportRecord, error)
	ApplySubjectDisposition(context.Context, string, string, string, PrivacyDataClassPolicy) (PrivacyDeletionOutcome, error)
}

type PrivacyDeletionOutcome struct {
	DataClass string `json:"data_class"`
	Disposition PrivacyDisposition `json:"disposition"`
	Status string `json:"status"`
	ReasonCategory string `json:"reason_category,omitempty"`
}

type PrivacyExportClassManifest struct {
	DataClass string `json:"data_class"`
	RecordCount int `json:"record_count"`
	Status string `json:"status"`
}

type PrivacyExportBundle struct {
	SchemaVersion string `json:"schema_version"`
	SubjectIdentityID string `json:"subject_identity_id"`
	CreatedAt time.Time `json:"created_at"`
	Classes []PrivacyExportClassManifest `json:"classes"`
	Records []PrivacyExportRecord `json:"records"`
	ContentSHA256 string `json:"content_sha256"`
}

type PrivacyAdapterRegistry struct {
	adapters map[string]PrivacyDataAdapter
	inventoryVersion string
	dataClasses []string
}

func NewPrivacyAdapterRegistry(adapters []PrivacyDataAdapter, inventory PrivacyDataInventory) (*PrivacyAdapterRegistry, error) {
	if strings.TrimSpace(inventory.Version) == "" || len(inventory.Version) > 80 || len(inventory.Classes) == 0 {
		return nil, ErrPrivacyPolicyMissing
	}
	classes := append([]string(nil), inventory.Classes...)
	sort.Strings(classes)
	for i, class := range classes {
		if strings.TrimSpace(class) == "" || len(class) > 80 || (i > 0 && classes[i-1] == class) {
			return nil, errors.New("privacy data inventory contains an invalid or duplicate class")
		}
	}
	registry := &PrivacyAdapterRegistry{adapters: make(map[string]PrivacyDataAdapter, len(adapters)), inventoryVersion: inventory.Version, dataClasses: classes}
	for _, adapter := range adapters {
		if adapter == nil {
			return nil, errors.New("nil privacy adapter")
		}
		class := strings.TrimSpace(adapter.DataClass())
		if class == "" || len(class) > 80 {
			return nil, errors.New("privacy adapter data class is invalid")
		}
		if _, exists := registry.adapters[class]; exists {
			return nil, fmt.Errorf("duplicate privacy adapter for data class %q", class)
		}
		registry.adapters[class] = adapter
	}
	if len(registry.adapters) != len(classes) {
		return nil, ErrPrivacyAdapterMissing
	}
	for _, class := range classes {
		if _, ok := registry.adapters[class]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrPrivacyAdapterMissing, class)
		}
	}
	return registry, nil
}

func validatePrivacyPolicy(policy PrivacyPolicy) ([]PrivacyDataClassPolicy, error) {
	if strings.TrimSpace(policy.Version) == "" || len(policy.Version) > 80 || len(policy.InventoryVersion) == 0 || len(policy.InventoryVersion) > 80 || len(policy.Classes) == 0 {
		return nil, ErrPrivacyPolicyMissing
	}
	classes := append([]PrivacyDataClassPolicy(nil), policy.Classes...)
	sort.Slice(classes, func(i, j int) bool { return classes[i].DataClass < classes[j].DataClass })
	for i, class := range classes {
		if strings.TrimSpace(class.DataClass) == "" || len(class.DataClass) > 80 {
			return nil, errors.New("privacy policy contains an invalid data class")
		}
		if i > 0 && classes[i-1].DataClass == class.DataClass {
			return nil, fmt.Errorf("duplicate privacy policy data class %q", class.DataClass)
		}
		switch class.Disposition {
		case PrivacyDispositionDelete, PrivacyDispositionAnonymize:
			if strings.TrimSpace(class.LegalBasisRef) != "" {
				return nil, errors.New("legal basis is only valid for an explicit retain disposition")
			}
		case PrivacyDispositionRetain:
			if strings.TrimSpace(class.LegalBasisRef) == "" || len(class.LegalBasisRef) > 120 {
				return nil, errors.New("retain disposition requires an explicit bounded legal basis")
			}
		default:
			return nil, fmt.Errorf("unsupported privacy disposition for %q", class.DataClass)
		}
	}
	return classes, nil
}

// BuildSubjectPrivacyExport requires an adopter-supplied positive resource limit and an adapter for every registered data class.
// Adapters must independently enforce subject ownership and minimize shared-tenant
// records. This function never accepts a caller-selected tenant or subject scope.
type PrivacyExportLimits struct { MaxRecords int; MaxPayloadBytes int64 }

func BuildSubjectPrivacyExport(ctx context.Context, subjectIdentityID string, registry *PrivacyAdapterRegistry, limits PrivacyExportLimits, now time.Time) (PrivacyExportBundle, error) {
	if strings.TrimSpace(subjectIdentityID) == "" || len(subjectIdentityID) > 200 || registry == nil || len(registry.dataClasses) == 0 || limits.MaxRecords <= 0 || limits.MaxPayloadBytes <= 0 || now.IsZero() {
		return PrivacyExportBundle{}, ErrPrivacyExportIncomplete
	}
	classes := append([]string(nil), registry.dataClasses...)
	bundle := PrivacyExportBundle{
		SchemaVersion: "1",
		SubjectIdentityID: subjectIdentityID,
		CreatedAt: now.UTC(),
		Classes: make([]PrivacyExportClassManifest, 0, len(classes)),
		Records: make([]PrivacyExportRecord, 0),
	}
	totalPayloadBytes := int64(0)
	for _, class := range classes {
		records, err := registry.adapters[class].ExportSubjectData(ctx, subjectIdentityID)
		if err != nil {
			return PrivacyExportBundle{}, fmt.Errorf("%w: %s", ErrPrivacyExportIncomplete, class)
		}
		records = append([]PrivacyExportRecord(nil), records...)
		sort.Slice(records, func(i, j int) bool { return records[i].RecordRef < records[j].RecordRef })
		lastRecordRef := ""
		for _, record := range records {
			totalPayloadBytes += int64(len(record.Payload))
			if len(bundle.Records) >= limits.MaxRecords || totalPayloadBytes > limits.MaxPayloadBytes {
				return PrivacyExportBundle{}, ErrPrivacyExportIncomplete
			}
			if record.DataClass != class || record.SubjectIdentityID != subjectIdentityID ||
				strings.TrimSpace(record.RecordRef) == "" || len(record.RecordRef) > 200 ||
				strings.TrimSpace(record.SchemaVersion) == "" || len(record.SchemaVersion) > 40 ||
				!json.Valid(record.Payload) || privacyExportPayloadContainsCredentialField(record.Payload) ||
				record.RecordRef == lastRecordRef {
				return PrivacyExportBundle{}, fmt.Errorf("%w: adapter returned an invalid, duplicate, secret-bearing or out-of-scope record for %s", ErrPrivacyExportIncomplete, class)
			}
			lastRecordRef = record.RecordRef
			bundle.Records = append(bundle.Records, record)
		}
		bundle.Classes = append(bundle.Classes, PrivacyExportClassManifest{DataClass: class, RecordCount: len(records), Status: "complete"})
	}
	encoded, err := json.Marshal(struct {
		SchemaVersion string `json:"schema_version"`
		SubjectIdentityID string `json:"subject_identity_id"`
		Classes []PrivacyExportClassManifest `json:"classes"`
		Records []PrivacyExportRecord `json:"records"`
	}{bundle.SchemaVersion, bundle.SubjectIdentityID, bundle.Classes, bundle.Records})
	if err != nil {
		return PrivacyExportBundle{}, fmt.Errorf("%w: could not encode export manifest", ErrPrivacyExportIncomplete)
	}
	digest := sha256.Sum256(encoded)
	bundle.ContentSHA256 = hex.EncodeToString(digest[:])
	return bundle, nil
}


func privacyExportPayloadContainsCredentialField(payload json.RawMessage) bool {
	var value any
	if json.Unmarshal(payload, &value) != nil {
		return true
	}
	return privacyValueContainsCredentialField(value)
}

func privacyValueContainsCredentialField(value any) bool {
	switch current := value.(type) {
	case map[string]any:
		for key, child := range current {
			normalized := strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(key))
			if strings.Contains(normalized, "secret") || strings.Contains(normalized, "password") ||
				strings.Contains(normalized, "privatekey") || strings.Contains(normalized, "encryptionkey") ||
				strings.Contains(normalized, "assertion") || strings.Contains(normalized, "accesstoken") ||
				strings.Contains(normalized, "refreshtoken") || strings.Contains(normalized, "sessiontoken") ||
				strings.Contains(normalized, "otp") || strings.Contains(normalized, "apikey") ||
				strings.Contains(normalized, "authorizationheader") || strings.Contains(normalized, "biometric") ||
				normalized == "token" || normalized == "tokendigest" || normalized == "tokenhash" ||
				normalized == "idtoken" {
				return true
			}
			if privacyValueContainsCredentialField(child) {
				return true
			}
		}
	case []any:
		for _, child := range current {
			if privacyValueContainsCredentialField(child) {
				return true
			}
		}
	}
	return false
}

// ApplySubjectPrivacyPolicy preflights every adapter before invoking any
// disposition. requestID is the durable idempotency key; adapters must make
// each operation idempotent and persist its own outcome/audit atomically. The policy version is passed explicitly.
func ApplySubjectPrivacyPolicy(ctx context.Context, requestID, subjectIdentityID string, policy PrivacyPolicy, registry *PrivacyAdapterRegistry) ([]PrivacyDeletionOutcome, error) {
	if strings.TrimSpace(requestID) == "" || len(requestID) > 200 || strings.TrimSpace(subjectIdentityID) == "" || len(subjectIdentityID) > 200 || registry == nil {
		return nil, ErrPrivacyDeletionIncomplete
	}
	if policy.InventoryVersion != registry.inventoryVersion {
		return nil, ErrPrivacyPolicyMissing
	}
	classes, err := validatePrivacyPolicy(policy)
	if err != nil {
		return nil, err
	}
	for _, class := range classes {
		if _, ok := registry.adapters[class.DataClass]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrPrivacyAdapterMissing, class.DataClass)
		}
	}
	if len(classes) != len(registry.dataClasses) { return nil, ErrPrivacyPolicyMissing }
	for i, class := range classes { if class.DataClass != registry.dataClasses[i] { return nil, ErrPrivacyPolicyMissing } }
	outcomes := make([]PrivacyDeletionOutcome, 0, len(classes))
	for _, class := range classes {
		outcome, applyErr := registry.adapters[class.DataClass].ApplySubjectDisposition(ctx, requestID, subjectIdentityID, policy.Version, class)
		if applyErr != nil {
			return outcomes, fmt.Errorf("%w: %s", ErrPrivacyDeletionIncomplete, class.DataClass)
		}
		expectedStatus := "completed"
		if class.Disposition == PrivacyDispositionRetain {
			expectedStatus = "retained"
		}
		if outcome.DataClass != class.DataClass || outcome.Disposition != class.Disposition || outcome.Status != expectedStatus {
			return outcomes, fmt.Errorf("%w: adapter outcome does not match policy for %s", ErrPrivacyDeletionIncomplete, class.DataClass)
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

type DeviceProofPurpose string

const (
	DeviceProofPurposeTrust DeviceProofPurpose = "device_trust"
	DeviceProofPurposeStepUp DeviceProofPurpose = "step_up"
)

type DeviceProofRequirement struct {
	Purpose DeviceProofPurpose `json:"purpose"`
	ProviderID string `json:"provider_id"`
	ProofType string `json:"proof_type"`
	MaxAge time.Duration `json:"max_age"`
}

type DeviceProofPolicy struct {
	Version string `json:"version"`
	Actions map[string]DeviceProofRequirement `json:"actions"`
}

type DeviceProofChallenge struct {
	Purpose DeviceProofPurpose `json:"purpose"`
	IdentityID string `json:"identity_id"`
	SessionID string `json:"session_id"`
	DeviceID string `json:"device_id"`
	Action string `json:"action"`
	Nonce string `json:"nonce"`
	PolicyVersion string `json:"policy_version"`
	ProviderID string `json:"provider_id"`
	ProofType string `json:"proof_type"`
	ExpiresAt time.Time `json:"expires_at"`
}

type DeviceProofVerification struct {
	Purpose DeviceProofPurpose
	Verified bool
	IdentityID string
	SessionID string
	DeviceID string
	Action string
	Nonce string
	PolicyVersion string
	ProviderID string
	ProofType string
	VerifiedAt time.Time
	ExpiresAt time.Time
	EvidenceRef string
}

type DeviceProofVerifier interface {
	Verify(context.Context, DeviceProofChallenge, []byte) (DeviceProofVerification, error)
}

type DeviceProofUseStore interface {
	// ConsumeDeviceProof must atomically consume the nonce and bind it to the
	// challenge context. Callers must use the same transaction/locking boundary
	// as trusted-device activation or the protected step-up operation.
	ConsumeDeviceProof(context.Context, DeviceProofChallenge, DeviceProofVerification) error
}

func ValidateDeviceProofPolicy(policy DeviceProofPolicy) error {
	if strings.TrimSpace(policy.Version) == "" || len(policy.Version) > 80 || len(policy.Actions) == 0 {
		return ErrDeviceProofPolicyMissing
	}
	for action, requirement := range policy.Actions {
		if strings.TrimSpace(action) == "" || len(action) > 120 ||
			(requirement.Purpose != DeviceProofPurposeTrust && requirement.Purpose != DeviceProofPurposeStepUp) ||
			strings.TrimSpace(requirement.ProviderID) == "" || len(requirement.ProviderID) > 80 ||
			strings.TrimSpace(requirement.ProofType) == "" || len(requirement.ProofType) > 80 ||
			requirement.MaxAge <= 0 {
			return ErrDeviceProofPolicyMissing
		}
	}
	return nil
}

func VerifyBoundDeviceProof(ctx context.Context, policy DeviceProofPolicy, challenge DeviceProofChallenge, assertion []byte, verifier DeviceProofVerifier, useStore DeviceProofUseStore, now time.Time) (DeviceProofVerification, error) {
	if ValidateDeviceProofPolicy(policy) != nil || challenge.PolicyVersion != policy.Version ||
		challenge.IdentityID == "" || len(challenge.IdentityID) > 200 || challenge.SessionID == "" || len(challenge.SessionID) > 200 ||
		challenge.DeviceID == "" || len(challenge.DeviceID) > 200 || challenge.Action == "" || len(challenge.Action) > 120 ||
		challenge.Nonce == "" || len(challenge.Nonce) > 200 || challenge.ProviderID == "" || len(challenge.ProviderID) > 80 ||
		challenge.ProofType == "" || len(challenge.ProofType) > 80 || now.IsZero() ||
		(challenge.Purpose != DeviceProofPurposeTrust && challenge.Purpose != DeviceProofPurposeStepUp) {
		return DeviceProofVerification{}, ErrDeviceProofPolicyMissing
	}
	requirement, ok := policy.Actions[challenge.Action]
	if !ok || strings.TrimSpace(requirement.ProviderID) == "" || strings.TrimSpace(requirement.ProofType) == "" || requirement.MaxAge <= 0 {
		return DeviceProofVerification{}, ErrDeviceProofPolicyMissing
	}
	if verifier == nil || useStore == nil || len(assertion) == 0 || len(assertion) > 64*1024 || !challenge.ExpiresAt.After(now) ||
		challenge.ExpiresAt.After(now.Add(requirement.MaxAge)) {
		return DeviceProofVerification{}, ErrDeviceProofRejected
	}
	if challenge.Purpose != requirement.Purpose || challenge.ProviderID != requirement.ProviderID || challenge.ProofType != requirement.ProofType {
		return DeviceProofVerification{}, ErrDeviceProofRejected
	}
	verified, err := verifier.Verify(ctx, challenge, assertion)
	if err != nil || !verified.Verified ||
		verified.Purpose != challenge.Purpose || verified.IdentityID != challenge.IdentityID || verified.SessionID != challenge.SessionID ||
		verified.DeviceID != challenge.DeviceID || verified.Action != challenge.Action ||
		verified.Nonce != challenge.Nonce || verified.PolicyVersion != challenge.PolicyVersion ||
		verified.ProviderID != requirement.ProviderID || verified.ProofType != requirement.ProofType ||
		verified.EvidenceRef == "" || len(verified.EvidenceRef) > 200 ||
		verified.VerifiedAt.After(now) || now.Sub(verified.VerifiedAt) > requirement.MaxAge ||
		!verified.ExpiresAt.After(now) || verified.ExpiresAt.After(challenge.ExpiresAt) {
		return DeviceProofVerification{}, ErrDeviceProofRejected
	}
	if err = useStore.ConsumeDeviceProof(ctx, challenge, verified); err != nil {
		return DeviceProofVerification{}, fmt.Errorf("%w: %v", ErrDeviceProofReplay, err)
	}
	return verified, nil
}
