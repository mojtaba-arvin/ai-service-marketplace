package professionaloffline

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
)

var queueAAD = []byte("ai-service-marketplace/pro-offline-queue/v1")
var queueMagic = []byte{'P', 'O', 'Q', 1}

// SealQueue encrypts a bounded queue using AES-256-GCM. The key must come from
// platform secure storage and must never be persisted beside the ciphertext.
func SealQueue(commands []Command, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("offline queue key must be 32 bytes")
	}
	if err := ValidateQueue(commands); err != nil {
		return nil, err
	}
	plain, err := json.Marshal(commands)
	if err != nil || len(plain) > MaxQueueBytes {
		return nil, ErrQueueLimit
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("initialize offline queue encryption: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("initialize offline queue authentication: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate offline queue nonce: %w", err)
	}
	sealed := gcm.Seal(nil, nonce, plain, queueAAD)
	out := make([]byte, 0, len(queueMagic)+len(nonce)+len(sealed))
	out = append(out, queueMagic...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

func OpenQueue(envelope, key []byte) ([]Command, error) {
	if len(key) != 32 {
		return nil, errors.New("offline queue key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	minimum := len(queueMagic) + gcm.NonceSize() + gcm.Overhead()
	if len(envelope) < minimum || len(envelope) > MaxQueueBytes+minimum {
		return nil, ErrQueueLimit
	}
	for i := range queueMagic {
		if envelope[i] != queueMagic[i] {
			return nil, errors.New("unsupported offline queue envelope version")
		}
	}
	nonceStart := len(queueMagic)
	nonceEnd := nonceStart + gcm.NonceSize()
	plain, err := gcm.Open(nil, envelope[nonceStart:nonceEnd], envelope[nonceEnd:], queueAAD)
	if err != nil {
		return nil, errors.New("offline queue authentication failed")
	}
	var commands []Command
	if err = json.Unmarshal(plain, &commands); err != nil {
		return nil, errors.New("offline queue payload is invalid")
	}
	if err = ValidateQueue(commands); err != nil {
		return nil, err
	}
	return commands, nil
}
