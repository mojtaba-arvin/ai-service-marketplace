package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ReencryptBatch atomically re-encrypts at most batchSize rows to the active key.
// Row locks plus SKIP LOCKED make concurrent workers safe; a crash rolls back the
// current batch and committed batches remain resumable. No plaintext is logged.
func (a postgresProfessionalOfflineApplier) ReencryptBatch(ctx context.Context, rotationID string, batchSize int) (int, error) {
	if a.store == nil || a.store.DB == nil {
		return 0, errors.New("offline sync database unavailable")
	}
	if rotationID == "" || batchSize < 1 || batchSize > 1000 {
		return 0, errors.New("offline sync rotation requires a rotation ID and batch size between 1 and 1000")
	}
	keyRing, err := a.offlineKeyRing()
	if err != nil {
		return 0, err
	}
	if keyRing == nil || keyRing.ActiveKeyID() == "" {
		return 0, errors.New("offline sync active key is not configured")
	}
	var previouslyRetired bool
	if err = a.store.DB.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM professional_offline_command_key_rotations WHERE old_key_id=$1)", keyRing.ActiveKeyID()).Scan(&previouslyRetired); err != nil {
		return 0, err
	}
	if previouslyRetired {
		return 0, errors.New("offline sync active key ID was previously rotated away and cannot be reactivated")
	}

	tx, err := a.store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	if _, err = tx.Exec(ctx, "SELECT set_config('app.offline_sync_reencrypt','on',true)"); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, "SELECT set_config('app.offline_sync_rotation_id',$1,true)", rotationID); err != nil {
		return 0, err
	}

	type candidate struct {
		id         string
		oldKeyID   string
		ciphertext []byte
	}
	candidates := make([]candidate, 0, batchSize)
	rows, err := tx.Query(ctx, `
		SELECT id,key_id,payload_ciphertext
		FROM professional_offline_commands
		WHERE key_id <> $1
		ORDER BY created_at,id
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	`, keyRing.ActiveKeyID(), batchSize)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.id, &item.oldKeyID, &item.ciphertext); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, item)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}

	for _, item := range candidates {
		command, decryptErr := keyRing.DecryptCommand(item.oldKeyID, item.ciphertext)
		if decryptErr != nil {
			return 0, fmt.Errorf("decrypt offline command %s with key ID %s: %w", item.id, item.oldKeyID, decryptErr)
		}
		newKeyID, newCiphertext, encryptErr := keyRing.EncryptCommand(command)
		if encryptErr != nil {
			return 0, encryptErr
		}
		if newKeyID != keyRing.ActiveKeyID() || newKeyID == item.oldKeyID {
			return 0, errors.New("offline sync rotation did not advance to the active key ID")
		}

		oldHash := sha256.Sum256(item.ciphertext)
		newHash := sha256.Sum256(newCiphertext)
		auditID, idErr := newID()
		if idErr != nil {
			return 0, idErr
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO professional_offline_command_key_rotations
				(id,rotation_id,command_id,old_key_id,new_key_id,old_ciphertext_sha256,new_ciphertext_sha256)
			VALUES($1,$2,$3,$4,$5,$6,$7)
		`, auditID, rotationID, item.id, item.oldKeyID, newKeyID,
			hex.EncodeToString(oldHash[:]), hex.EncodeToString(newHash[:]))
		if err != nil {
			return 0, err
		}
		tag, updateErr := tx.Exec(ctx, `
			UPDATE professional_offline_commands
			SET key_id=$2,payload_ciphertext=$3,updated_at=now()
			WHERE id=$1 AND key_id=$4
		`, item.id, newKeyID, newCiphertext, item.oldKeyID)
		if updateErr != nil {
			return 0, updateErr
		}
		if tag.RowsAffected() != 1 {
			return 0, errors.New("offline sync command changed during key rotation")
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(candidates), nil
}

// ReencryptOfflineSyncCommands exposes one bounded rotation batch to the
// operator-only maintenance command. It never removes or retires a key.
func ReencryptOfflineSyncCommands(ctx context.Context, store *Store, keyRing *OfflineSyncKeyRing, rotationID string, batchSize int) (int, error) {
	return (postgresProfessionalOfflineApplier{store: store, keyRing: keyRing}).ReencryptBatch(ctx, rotationID, batchSize)
}

// OfflineSyncKeyIDsInUse reports live journal key IDs. Backup inventory is
// external evidence and must be checked separately before an operator retires a key.
func OfflineSyncKeyIDsInUse(ctx context.Context, store *Store) ([]string, error) {
	if store == nil || store.DB == nil {
		return nil, errors.New("offline sync database unavailable")
	}
	rows, err := store.DB.Query(ctx, "SELECT DISTINCT key_id FROM professional_offline_commands ORDER BY key_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
