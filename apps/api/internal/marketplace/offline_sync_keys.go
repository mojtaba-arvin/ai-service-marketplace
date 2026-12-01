package marketplace

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/professionaloffline"
)

var offlineSyncKeyIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// OfflineSyncKeyRing holds immutable AES-256 keys and the key ID used for new rows.
// Key bytes are intentionally private and are never formatted or logged.
type OfflineSyncKeyRing struct {
	activeKeyID string
	keys        map[string][]byte
}

// ParseOfflineSyncKeyRing accepts a JSON object of key IDs to base64-encoded
// 32-byte keys. The legacy single-key setting is retained as the "legacy" key
// so pre-key-ID rows remain decryptable during migration.
func ParseOfflineSyncKeyRing(encodedKeys, activeKeyID string, legacyKey []byte) (*OfflineSyncKeyRing, error) {
	if len(legacyKey) != 0 && len(legacyKey) != 32 {
		return nil, errors.New("legacy offline sync key must be 32 bytes")
	}
	keys := make(map[string][]byte)
	if encodedKeys != "" {
		var encoded map[string]string
		if err := json.Unmarshal([]byte(encodedKeys), &encoded); err != nil || len(encoded) == 0 || len(encoded) > 16 {
			return nil, errors.New("offline sync key ring must be a JSON object with 1 to 16 entries")
		}
		for id, value := range encoded {
			if !offlineSyncKeyIDPattern.MatchString(id) {
				return nil, errors.New("offline sync key ring contains an invalid key ID")
			}
			key, err := base64.StdEncoding.Strict().DecodeString(value)
			if err != nil || len(key) != 32 {
				return nil, fmt.Errorf("offline sync key %q must be base64 for exactly 32 bytes", id)
			}
			for existingID, existingKey := range keys {
				if existingID != id && bytes.Equal(existingKey, key) {
					return nil, errors.New("offline sync key ring must not reuse key material across IDs")
				}
			}
			keys[id] = append([]byte(nil), key...)
		}
	}
	if len(legacyKey) == 32 {
		if existing, ok := keys["legacy"]; ok && !bytes.Equal(existing, legacyKey) {
			return nil, errors.New("legacy offline sync key conflicts with the legacy key-ring entry")
		}
		if _, ok := keys["legacy"]; !ok {
			for existingID, existingKey := range keys {
				if existingID != "legacy" && bytes.Equal(existingKey, legacyKey) {
					return nil, errors.New("legacy offline sync key must not reuse another key-ring entry")
				}
			}
			keys["legacy"] = append([]byte(nil), legacyKey...)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	if len(keys) > 16 {
		return nil, errors.New("offline sync key ring must contain at most 16 keys including legacy")
	}
	if activeKeyID == "" {
		if encodedKeys == "" && len(legacyKey) == 32 {
			activeKeyID = "legacy"
		} else {
			return nil, errors.New("OFFLINE_SYNC_ACTIVE_KEY_ID is required when a key ring is configured")
		}
	}
	if !offlineSyncKeyIDPattern.MatchString(activeKeyID) {
		return nil, errors.New("OFFLINE_SYNC_ACTIVE_KEY_ID is invalid")
	}
	if _, ok := keys[activeKeyID]; !ok {
		return nil, errors.New("OFFLINE_SYNC_ACTIVE_KEY_ID must exist in OFFLINE_SYNC_ENCRYPTION_KEYS")
	}
	return &OfflineSyncKeyRing{activeKeyID: activeKeyID, keys: keys}, nil
}

func (r *OfflineSyncKeyRing) ActiveKeyID() string {
	if r == nil {
		return ""
	}
	return r.activeKeyID
}

func (r *OfflineSyncKeyRing) Key(keyID string) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	key, ok := r.keys[keyID]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), key...), true
}

func (r *OfflineSyncKeyRing) KeyIDs() []string {
	if r == nil {
		return nil
	}
	ids := make([]string, 0, len(r.keys))
	for id := range r.keys {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (r *OfflineSyncKeyRing) EncryptCommand(command professionaloffline.Command) (string, []byte, error) {
	if r == nil || r.activeKeyID == "" {
		return "", nil, errors.New("offline sync encryption key ring is not configured")
	}
	if err := professionaloffline.ValidateCommand(command); err != nil {
		return "", nil, err
	}
	key := r.keys[r.activeKeyID]
	if len(key) != 32 {
		return "", nil, errors.New("active offline sync key is invalid")
	}
	plain, err := json.Marshal(command)
	if err != nil {
		return "", nil, err
	}
	ciphertext, err := sealOfflineSyncPayload(plain, key, offlineSyncAAD(r.activeKeyID))
	if err != nil {
		return "", nil, err
	}
	return r.activeKeyID, ciphertext, nil
}

func (r *OfflineSyncKeyRing) DecryptCommand(keyID string, ciphertext []byte) (professionaloffline.Command, error) {
	var command professionaloffline.Command
	if r == nil {
		return command, errors.New("offline sync encryption key ring is not configured")
	}
	key, ok := r.keys[keyID]
	if !ok || len(key) != 32 {
		return command, fmt.Errorf("offline sync key ID %q is unavailable", keyID)
	}
	plain, err := openOfflineSyncPayload(ciphertext, key, offlineSyncAAD(keyID))
	if err != nil {
		return command, err
	}
	if err = json.Unmarshal(plain, &command); err != nil {
		return command, errors.New("offline sync encrypted payload is invalid")
	}
	if err = professionaloffline.ValidateCommand(command); err != nil {
		return command, errors.New("offline sync encrypted command failed validation")
	}
	return command, nil
}

func offlineSyncAAD(keyID string) []byte {
	if keyID == "legacy" {
		return []byte("professional-offline-command:v1")
	}
	return []byte("professional-offline-command:v2:" + keyID)
}

func sealOfflineSyncPayload(plain, key, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return append(nonce, gcm.Seal(nil, nonce, plain, aad)...), nil
}

func openOfflineSyncPayload(ciphertext, key, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errors.New("offline sync ciphertext is truncated")
	}
	nonce, sealed := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, errors.New("offline sync ciphertext authentication failed")
	}
	return plain, nil
}
