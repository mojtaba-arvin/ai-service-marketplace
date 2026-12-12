package marketplace

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/professionaloffline"
)

func validOfflineSyncKeyCommand(t *testing.T) professionaloffline.Command {
	t.Helper()
	key, err := professionaloffline.NewIdempotencyKey()
	if err != nil {
		t.Fatal(err)
	}
	return professionaloffline.Command{
		IdempotencyKey: key,
		OrderID:        "order-keyring-1",
		AssignmentID:   "assignment-keyring-1",
		OfferID:        "offer-keyring-1",
		Kind:           professionaloffline.CommandNote,
		CreatedAt:      time.Now().UTC(),
		Sequence:       1,
		Note:           "encrypted note payload",
	}
}

func TestParseOfflineSyncKeyRingSupportsLegacyAndVersionedKeys(t *testing.T) {
	legacy := bytes.Repeat([]byte{1}, 32)
	ring, err := ParseOfflineSyncKeyRing("", "", legacy)
	if err != nil {
		t.Fatal(err)
	}
	if ring.ActiveKeyID() != "legacy" {
		t.Fatalf("legacy active key ID = %q", ring.ActiveKeyID())
	}
	if key, ok := ring.Key("legacy"); !ok || !bytes.Equal(key, legacy) {
		t.Fatal("legacy key was not retained")
	}

	active := bytes.Repeat([]byte{2}, 32)
	encoded, err := json.Marshal(map[string]string{
		"legacy":   base64.StdEncoding.EncodeToString(legacy),
		"2026-12-a": base64.StdEncoding.EncodeToString(active),
	})
	if err != nil {
		t.Fatal(err)
	}
	ring, err = ParseOfflineSyncKeyRing(string(encoded), "2026-12-a", legacy)
	if err != nil {
		t.Fatal(err)
	}
	if ring.ActiveKeyID() != "2026-12-a" {
		t.Fatalf("active key ID = %q", ring.ActiveKeyID())
	}
	if len(ring.KeyIDs()) != 2 {
		t.Fatalf("key IDs = %#v", ring.KeyIDs())
	}
}

func TestParseOfflineSyncKeyRingFailsClosed(t *testing.T) {
	valid := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	cases := []struct {
		name, encoded, active string
		legacy                []byte
	}{
		{name: "invalid JSON", encoded: "{", active: "k1"},
		{name: "missing active ID", encoded: `{"k1":"` + valid + `"}`},
		{name: "unknown active ID", encoded: `{"k1":"` + valid + `"}`, active: "k2"},
		{name: "invalid key ID", encoded: `{"bad key":"` + valid + `"}`, active: "bad key"},
		{name: "short key", encoded: `{"k1":"AQID"}`, active: "k1"},
		{name: "duplicate key material", encoded: `{"k1":"` + valid + `","k2":"` + valid + `"}`, active: "k1"},
		{name: "legacy conflict", encoded: `{"legacy":"` + valid + `"}`, active: "legacy", legacy: bytes.Repeat([]byte{4}, 32)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseOfflineSyncKeyRing(tc.encoded, tc.active, tc.legacy); err == nil {
				t.Fatal("expected invalid key ring to fail closed")
			}
		})
	}
	if _, err := ParseOfflineSyncKeyRing("", "", bytes.Repeat([]byte{1}, 31)); err == nil {
		t.Fatal("short legacy key must be rejected")
	}
}

func TestOfflineSyncKeyRingEncryptsAndDecryptsByKeyID(t *testing.T) {
	legacy := bytes.Repeat([]byte{5}, 32)
	active := bytes.Repeat([]byte{6}, 32)
	encoded, err := json.Marshal(map[string]string{
		"legacy": base64.StdEncoding.EncodeToString(legacy),
		"key-v2": base64.StdEncoding.EncodeToString(active),
	})
	if err != nil {
		t.Fatal(err)
	}
	ring, err := ParseOfflineSyncKeyRing(string(encoded), "key-v2", legacy)
	if err != nil {
		t.Fatal(err)
	}
	command := validOfflineSyncKeyCommand(t)
	keyID, ciphertext, err := ring.EncryptCommand(command)
	if err != nil {
		t.Fatal(err)
	}
	if keyID != "key-v2" {
		t.Fatalf("encrypted key ID = %q", keyID)
	}
	if bytes.Contains(ciphertext, []byte(command.Note)) {
		t.Fatal("ciphertext contains plaintext note")
	}
	decoded, err := ring.DecryptCommand(keyID, ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Note != command.Note || decoded.IdempotencyKey != command.IdempotencyKey {
		t.Fatalf("decrypted command mismatch: %#v", decoded)
	}

	legacyCiphertext, err := encryptOfflineCommand(command, legacy)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = ring.DecryptCommand("legacy", legacyCiphertext)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Note != command.Note {
		t.Fatalf("legacy decrypt mismatch: %#v", decoded)
	}
}

func TestOfflineSyncKeyRingRejectsUnknownKeysAndTampering(t *testing.T) {
	active := bytes.Repeat([]byte{7}, 32)
	encoded := `{"key-v2":"` + base64.StdEncoding.EncodeToString(active) + `"}`
	ring, err := ParseOfflineSyncKeyRing(encoded, "key-v2", nil)
	if err != nil {
		t.Fatal(err)
	}
	command := validOfflineSyncKeyCommand(t)
	keyID, ciphertext, err := ring.EncryptCommand(command)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ring.DecryptCommand("missing", ciphertext); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("unknown key ID error = %v", err)
	}
	ciphertext[len(ciphertext)-1] ^= 0x80
	if _, err = ring.DecryptCommand(keyID, ciphertext); err == nil {
		t.Fatal("tampered ciphertext must be rejected")
	}
}
