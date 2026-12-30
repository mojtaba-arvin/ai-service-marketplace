package marketplace

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidateProfessionalTrackingCiphertextRequiresOpaqueAuthenticatedMaterial(t *testing.T) {
	valid := ProfessionalTrackingCiphertext{
		Ciphertext: []byte("ciphertext"),
		Nonce: []byte("nonce"),
		KeyRef: "kms://tracking/key-v1",
		Fingerprint: strings.Repeat("a", 64),
	}
	if err := ValidateProfessionalTrackingCiphertext(valid); err != nil {
		t.Fatalf("valid encrypted material rejected: %v", err)
	}
	invalid := valid
	invalid.Fingerprint = "plain-sha256"
	if !errors.Is(ValidateProfessionalTrackingCiphertext(invalid), ErrProfessionalTrackingCipherOutputInvalid) {
		t.Fatal("non-HMAC-shaped fingerprint must be rejected")
	}
	invalid = valid
	invalid.KeyRef = "../untrusted"
	if !errors.Is(ValidateProfessionalTrackingCiphertext(invalid), ErrProfessionalTrackingCipherOutputInvalid) {
		t.Fatal("unsafe key reference must be rejected")
	}
	invalid = valid
	invalid.Ciphertext = nil
	if !errors.Is(ValidateProfessionalTrackingCiphertext(invalid), ErrProfessionalTrackingCipherOutputInvalid) {
		t.Fatal("empty ciphertext must be rejected")
	}
}

func TestProfessionalTrackingScopeRequiresAllAssignmentBindings(t *testing.T) {
	scope := ProfessionalTrackingScope{
		TenantID: "tenant-1",
		OrderID: "order-1",
		AssignmentID: "assignment-1",
		ProfessionalIdentityID: "professional-1",
	}
	if !scope.valid() {
		t.Fatal("complete authenticated tracking scope should be valid")
	}
	scope.AssignmentID = ""
	if scope.valid() {
		t.Fatal("ciphertext scope must be bound to an exact assignment")
	}
}

func TestProfessionalTrackingCiphertextRedactsOnFormattingAndJSON(t *testing.T) {
	value := ProfessionalTrackingCiphertext{
		Ciphertext: []byte("private-ciphertext"),
		Nonce: []byte("private-nonce"),
		KeyRef: "kms://private/key",
		Fingerprint: strings.Repeat("b", 64),
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-ciphertext", "private-nonce", "kms://private/key"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("encrypted metadata leaked during JSON serialization: %s", encoded)
		}
	}
	if strings.Contains(value.String(), "private") || strings.Contains(value.GoString(), "private") {
		t.Fatal("encrypted metadata leaked during string formatting")
	}
}
