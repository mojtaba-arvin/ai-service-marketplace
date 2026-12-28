package marketplace

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/professionaloffline"
)

type postgresProfessionalOfflineApplier struct {
	store *Store
	encryptionKey []byte
	keyRing *OfflineSyncKeyRing
}

func (a postgresProfessionalOfflineApplier) offlineKeyRing() (*OfflineSyncKeyRing, error) {
	if a.keyRing != nil {
		return a.keyRing, nil
	}
	return ParseOfflineSyncKeyRing("", "", a.encryptionKey)
}

func encryptOfflineCommand(command professionaloffline.Command, key []byte) ([]byte, error) {
	if len(key) != 32 { return nil, errors.New("offline sync encryption key must be 32 bytes") }
	plain, err := json.Marshal(command)
	if err != nil { return nil, err }
	block, err := aes.NewCipher(key)
	if err != nil { return nil, err }
	gcm, err := cipher.NewGCM(block)
	if err != nil { return nil, err }
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil { return nil, err }
	sealed := gcm.Seal(nil, nonce, plain, []byte("professional-offline-command:v1"))
	return append(nonce, sealed...), nil
}

func (a postgresProfessionalOfflineApplier) validateSessionTx(ctx context.Context, tx pgx.Tx, principal professionaloffline.Principal) error {
	var deviceID *string
	err := tx.QueryRow(ctx, `
		SELECT device_id FROM auth_sessions
		WHERE id=$1 AND phone_identity_id=$2 AND revoked_at IS NULL AND access_expires_at>now()
		FOR SHARE
	`, principal.SessionID, principal.IdentityID).Scan(&deviceID)
	if errors.Is(err, pgx.ErrNoRows) { return professionaloffline.ErrSessionRevoked }
	if err != nil { return err }
	if deviceID != nil {
		var activeDevice string
		err = tx.QueryRow(ctx, `SELECT id FROM auth_devices WHERE id=$1 AND revoked_at IS NULL FOR SHARE`, *deviceID).Scan(&activeDevice)
		if errors.Is(err, pgx.ErrNoRows) { return professionaloffline.ErrSessionRevoked }
		if err != nil { return err }
	}
	var membershipID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM identity_memberships
		WHERE identity_id=$1 AND tenant_id=$2 AND role='professional' AND status='active'
		FOR SHARE
	`, principal.IdentityID, principal.TenantID).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) { return professionaloffline.ErrUnauthorized }
	return err
}

func (a postgresProfessionalOfflineApplier) Apply(ctx context.Context, principal professionaloffline.Principal, command professionaloffline.Command) (json.RawMessage, error) {
	if a.store == nil || a.store.DB == nil { return nil, errors.New("offline sync database unavailable") }
	keyRing, err := a.offlineKeyRing()
	if err != nil {
		return nil, err
	}
	if keyRing == nil {
		return nil, errors.New("offline sync encryption key is not configured")
	}
	if err := professionaloffline.ValidateCommand(command); err != nil { return nil, err }
	if command.Sequence > uint64(^uint64(0)>>1) { return nil, professionaloffline.ErrInvalidCommand }
	keyID, ciphertext, err := keyRing.EncryptCommand(command)
	if err != nil { return nil, err }
	payloadHash, err := professionaloffline.PayloadHash(command)
	if err != nil { return nil, err }

	tx, err := a.store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return nil, err }
	defer tx.Rollback(ctx)
	var retiredKeyID bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM professional_offline_command_key_rotations WHERE old_key_id=$1)", keyID).Scan(&retiredKeyID); err != nil {
		return nil, err
	}
	if retiredKeyID {
		return nil, errors.New("offline sync active key ID was previously rotated away")
	}
	if err = a.validateSessionTx(ctx, tx, principal); err != nil { return nil, err }

	var rowID string
	commandID, err := newID()
	if err != nil { return nil, err }
	err = tx.QueryRow(ctx, `
		INSERT INTO professional_offline_commands
			(id,tenant_id,identity_id,session_id,order_id,assignment_id,offer_id,
			 idempotency_key,payload_hash,sequence,depends_on,command_kind,key_id,payload_ciphertext,
			 state,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'pending',$15)
		ON CONFLICT (tenant_id,identity_id,idempotency_key) DO NOTHING
		RETURNING id
	`, commandID, principal.TenantID, principal.IdentityID, principal.SessionID,
		command.OrderID, command.AssignmentID, command.OfferID, command.IdempotencyKey,
		payloadHash, int64(command.Sequence), nullIfEmpty(command.DependsOn), string(command.Kind),
		keyID, ciphertext, command.CreatedAt.UTC()).Scan(&rowID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "professional_offline_commands_order_sequence_unique" {
			return nil, professionaloffline.ErrStaleOrder
		}
		return nil, err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		var existingHash, state string
		var existingID string
		var existingResult []byte
		err = tx.QueryRow(ctx, `
			SELECT id,payload_hash,state,result
			FROM professional_offline_commands
			WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3
			FOR UPDATE
		`, principal.TenantID, principal.IdentityID, command.IdempotencyKey).Scan(&existingID,&existingHash,&state,&existingResult)
		if err != nil { return nil, err }
		if existingHash != payloadHash { return nil, professionaloffline.ErrIdempotencyConflict }
		switch state {
		case "synced":
			if err = tx.Commit(ctx); err != nil { return nil, err }
			return append(json.RawMessage(nil), existingResult...), nil
		case "conflict":
			code := offlineResultCode(existingResult)
			return nil, offlineErrorForCode(code)
		case "rejected":
			code := offlineResultCode(existingResult)
			return nil, offlineErrorForCode(code)
		case "pending":
			rowID = existingID
		default:
			return nil, professionaloffline.ErrInvalidCommand
		}
	}

	var orderStatus, offerStatus, internalState string
	var assignedProviderID, providerIdentity, providerTenant string
	var offerExpiry time.Time
	var offerDecidedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT o.status,COALESCE(o.assigned_provider_id,''),p.identity_id,p.tenant_id,o.internal_state,
		       off.status,off.expires_at,off.decided_at
		FROM orders o
		JOIN dispatch_assignments assignment
		  ON assignment.order_id=o.id AND assignment.provider_id=o.assigned_provider_id
		JOIN dispatch_offers off
		  ON off.id=assignment.offer_id AND off.order_id=o.id
		JOIN provider_profiles p ON p.id=assignment.provider_id
		WHERE o.id=$1 AND o.tenant_id=$2
		  AND assignment.id=$3 AND assignment.offer_id=$4
		  AND p.identity_id=$5 AND p.tenant_id=$2
		  AND p.active=true AND p.verified_at IS NOT NULL
		FOR UPDATE OF o,assignment,off,p
	`, command.OrderID, principal.TenantID, command.AssignmentID, command.OfferID, principal.IdentityID).Scan(
		&orderStatus,&assignedProviderID,&providerIdentity,&providerTenant,&internalState,&offerStatus,&offerExpiry,&offerDecidedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a.finishOfflineCommand(ctx, tx, rowID, "conflict", "reassigned", professionaloffline.ErrReassigned)
	}
	if err != nil { return nil, err }
	if assignedProviderID == "" || providerIdentity != principal.IdentityID || providerTenant != principal.TenantID {
		return a.finishOfflineCommand(ctx, tx, rowID, "conflict", "reassigned", professionaloffline.ErrReassigned)
	}
	actor := Actor{SubjectID:principal.IdentityID,TenantID:principal.TenantID,Role:RoleProfessional}
	resource := Resource{TenantID:principal.TenantID,AssignedProfessionalID:providerIdentity}
	if err = Authorize(actor,resource,ActionOrderRead); err != nil {
		return a.finishOfflineCommand(ctx,tx,rowID,"rejected","unauthorized",professionaloffline.ErrUnauthorized)
	}
	if command.Kind == professionaloffline.CommandStatusIntent {
		if err = Authorize(actor,resource,ActionOrderStart); err != nil {
			return a.finishOfflineCommand(ctx,tx,rowID,"rejected","unauthorized",professionaloffline.ErrUnauthorized)
		}
	}
	if offerStatus != "accepted" || offerDecidedAt == nil || !offerDecidedAt.Before(offerExpiry) {
		return a.finishOfflineCommand(ctx, tx, rowID, "conflict", "offer_expired", professionaloffline.ErrOfferExpired)
	}
	if orderStatus != "accepted" && orderStatus != "in_progress" {
		return a.finishOfflineCommand(ctx, tx, rowID, "conflict", "stale_order", professionaloffline.ErrStaleOrder)
	}

	result := map[string]any{"recorded":true,"kind":string(command.Kind)}
	if command.Kind == professionaloffline.CommandStatusIntent {
		if orderStatus != "accepted" {
			return a.finishOfflineCommand(ctx, tx, rowID, "conflict", "stale_order", professionaloffline.ErrStaleOrder)
		}
		tag, updateErr := tx.Exec(ctx, `
			UPDATE orders SET status='in_progress',updated_at=now()
			WHERE id=$1 AND tenant_id=$2 AND status='accepted' AND assigned_provider_id=$3
		`, command.OrderID, principal.TenantID, assignedProviderID)
		if updateErr != nil { return nil, updateErr }
		if tag.RowsAffected() != 1 {
			return a.finishOfflineCommand(ctx, tx, rowID, "conflict", "stale_order", professionaloffline.ErrStaleOrder)
		}
		if err=recordOrderLifecycleTransitionTx(ctx,tx,actor,command.OrderID,OrderLifecycleState(internalState),OrderLifecycleInProgress,"professional_started_offline");err!=nil { return nil,err }
		eventData, marshalErr := json.Marshal(map[string]string{"order_id":command.OrderID,"from":"accepted","to":"in_progress"})
		if marshalErr != nil { return nil, marshalErr }
		eventID, idErr := newID()
		if idErr != nil { return nil, idErr }
		if _, err = outbox.AppendDomainEvent(ctx, tx, outbox.DomainEvent{
			ID:eventID,Type:"order.state_changed",Version:1,OccurredAt:time.Now().UTC(),
			TenantID:principal.TenantID,Aggregate:outbox.EventAggregate{Type:"order",ID:command.OrderID},Data:eventData,
		}); err != nil { return nil, err }
		result["order_status"] = "in_progress"
	}
	resultJSON, err := json.Marshal(result)
	if err != nil { return nil, err }
	_, err = tx.Exec(ctx, `
		UPDATE professional_offline_commands
		SET state='synced',result=$2::jsonb,updated_at=now(),completed_at=now()
		WHERE id=$1 AND state='pending'
	`, rowID, resultJSON)
	if err != nil { return nil, err }
	if err = tx.Commit(ctx); err != nil { return nil, err }
	return resultJSON, nil
}

func (a postgresProfessionalOfflineApplier) finishOfflineCommand(ctx context.Context, tx pgx.Tx, id, state, code string, resultErr error) (json.RawMessage, error) {
	resultJSON, err := json.Marshal(map[string]string{"code":code})
	if err != nil { return nil, err }
	if _, err = tx.Exec(ctx, `
		UPDATE professional_offline_commands
		SET state=$2,result=$3::jsonb,updated_at=now(),completed_at=now()
		WHERE id=$1 AND state='pending'
	`, id, state, resultJSON); err != nil { return nil, err }
	if err = tx.Commit(ctx); err != nil { return nil, err }
	return nil, resultErr
}

func offlineResultCode(result []byte) string {
	var value struct { Code string `json:"code"` }
	_ = json.Unmarshal(result, &value)
	return value.Code
}

func offlineErrorForCode(code string) error {
	switch code {
	case "reassigned": return professionaloffline.ErrReassigned
	case "offer_expired": return professionaloffline.ErrOfferExpired
	case "stale_order": return professionaloffline.ErrStaleOrder
	case "session_revoked": return professionaloffline.ErrSessionRevoked
	case "unauthorized": return professionaloffline.ErrUnauthorized
	default: return fmt.Errorf("offline command has terminal outcome %q", code)
	}
}

func (a postgresProfessionalOfflineApplier) IsSynced(ctx context.Context, principal professionaloffline.Principal, key string) (bool, error) {
	if a.store == nil || a.store.DB == nil { return false, errors.New("offline sync database unavailable") }
	tx, err := a.store.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return false, err }
	defer tx.Rollback(ctx)
	if err = a.validateSessionTx(ctx, tx, principal); err != nil { return false, err }
	var state string
	err = tx.QueryRow(ctx, `
		SELECT state FROM professional_offline_commands
		WHERE tenant_id=$1 AND identity_id=$2 AND idempotency_key=$3
	`, principal.TenantID, principal.IdentityID, key).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) { return false, nil }
	if err != nil { return false, err }
	if err = tx.Commit(ctx); err != nil { return false, err }
	return state == "synced", nil
}

func offlineSyncErrorStatus(err error) int {
	switch {
	case errors.Is(err, professionaloffline.ErrInvalidCommand), errors.Is(err, professionaloffline.ErrQueueLimit):
		return 400
	case errors.Is(err, professionaloffline.ErrUnauthorized), errors.Is(err, professionaloffline.ErrSessionRevoked):
		return 403
	default:
		return 503
	}
}
