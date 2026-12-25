package marketplace

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

const maxPaymentWebhookPayloadBytes = 1 << 20

// recordWebhookReceiptTx is the shared provider/event payload-deduplication
// primitive used by payment-operation and finance-case webhook transactions.
// Each aggregate supplies its own receipt table and keeps its own state/audit
// transition in the same transaction.
func recordWebhookReceiptTx(
	ctx context.Context,
	tx pgx.Tx,
	insertSQL string,
	lookupSQL string,
	insertArgs []any,
	lookupArgs []any,
	payloadHash []byte,
	conflict error,
) (bool, error) {
	if len(payloadHash) != sha256.Size || conflict == nil {
		return false, ErrPaymentStateConflict
	}
	tag, err := tx.Exec(ctx, insertSQL, insertArgs...)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() != 0 {
		return false, nil
	}
	var existingHash []byte
	if err = tx.QueryRow(ctx, lookupSQL, lookupArgs...).Scan(&existingHash); err != nil {
		return false, err
	}
	if len(existingHash) != sha256.Size || subtle.ConstantTimeCompare(existingHash, payloadHash) != 1 {
		return false, conflict
	}
	return true, nil
}

func validPaymentProviderCode(value string) bool {
	if len(value) < 2 || len(value) > 41 || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for i := 1; i < len(value); i++ {
		c := value[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// ApplyPaymentWebhook verifies a provider event before opening a transaction,
// then atomically persists its receipt, applies an allowed operation transition,
// and appends the immutable audit event. A duplicate receipt without an audit
// event (left by the legacy receipt-only primitive) is completed rather than
// acknowledged as if the operation had already been updated.
func (s *Store) ApplyPaymentWebhook(
	ctx context.Context,
	providerCode string,
	provider PaymentProvider,
	payload []byte,
	signature string,
) (PaymentOperation, bool, error) {
	providerCode = strings.ToLower(strings.TrimSpace(providerCode))
	if !validPaymentProviderCode(providerCode) || provider == nil ||
		len(payload) == 0 || len(payload) > maxPaymentWebhookPayloadBytes {
		return PaymentOperation{}, false, ErrPaymentStateConflict
	}

	// Signature verification and strict event validation happen before any
	// durable mutation or transaction is opened.
	event, err := provider.VerifyWebhook(ctx, payload, signature)
	if err != nil {
		return PaymentOperation{}, false, err
	}
	if event.EventID == "" || event.EventID != strings.TrimSpace(event.EventID) || len(event.EventID) > 200 ||
		event.OperationKey == "" || event.OperationKey != strings.TrimSpace(event.OperationKey) || len(event.OperationKey) > 200 ||
		(event.Status != "succeeded" && event.Status != "failed") ||
		event.ExternalReference != strings.TrimSpace(event.ExternalReference) || len(event.ExternalReference) > 200 ||
		event.FailureCode != strings.TrimSpace(event.FailureCode) || len(event.FailureCode) > 200 ||
		(event.Status == "succeeded" && event.ExternalReference == "") {
		return PaymentOperation{}, false, ErrPaymentStateConflict
	}

	payloadHash := sha256.Sum256(payload)
	payloadHashHex := hex.EncodeToString(payloadHash[:])
	eventIDHash := sha256.Sum256([]byte(event.EventID))
	details := fmt.Sprintf(
		"provider_event_id_sha256=%s;payload_sha256=%s",
		hex.EncodeToString(eventIDHash[:]),
		payloadHashHex,
	)

	receiptID, err := newID()
	if err != nil {
		return PaymentOperation{}, false, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return PaymentOperation{}, false, err
	}
	defer tx.Rollback(ctx)

	_, err = recordWebhookReceiptTx(ctx, tx,
		`INSERT INTO payment_webhook_receipts(id,provider_code,event_id,payload_hash)
			VALUES($1,$2,$3,$4)
			ON CONFLICT(provider_code,event_id) DO NOTHING`,
		`SELECT payload_hash FROM payment_webhook_receipts
			WHERE provider_code=$1 AND event_id=$2 FOR UPDATE`,
			[]any{receiptID, providerCode, event.EventID, payloadHash[:]},
			[]any{providerCode, event.EventID},
			payloadHash[:],
			ErrPaymentWebhookConflict,
		)
	if err != nil {
		return PaymentOperation{}, false, err
	}

	// The provider code and exact provider operation key are the only lookup
	// keys. Amount, currency, timestamps and external references never identify
	// an operation.
	op, err := scanPaymentOperation(tx.QueryRow(ctx, `
		SELECT id,provider_code,operation_type,idempotency_key,amount_minor,currency,
			status,external_reference,failure_code,created_at,updated_at
		FROM payment_operations
		WHERE provider_code=$1 AND idempotency_key=$2
		FOR UPDATE
	`, providerCode, event.OperationKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return PaymentOperation{}, false, ErrPaymentOperationNotFound
	}
	if err != nil {
		return PaymentOperation{}, false, err
	}

	// A receipt is considered applied only when its matching immutable audit
	// event exists. This also repairs a receipt-only record created by the old
	// RecordPaymentWebhook primitive without duplicating an already-applied event.
	var alreadyApplied bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM payment_operation_events
			WHERE operation_id=$1
				AND event_type IN ('provider_webhook','webhook_ignored')
				AND left(details, length($2)) = $2
		)
	`, op.ID, details).Scan(&alreadyApplied)
	if err != nil {
		return PaymentOperation{}, false, err
	}
	if alreadyApplied {
		if err = s.syncEscrowHoldOutcomeTx(ctx, tx, op.ID, op.Status, op.ExternalReference, op.FailureCode); err != nil {
			return PaymentOperation{}, false, err
		}
		if err = tx.Commit(ctx); err != nil {
			return PaymentOperation{}, false, err
		}
		return op, true, nil
	}

	switch op.Status {
	case "pending", "unknown":
		updated, updateErr := scanPaymentOperation(tx.QueryRow(ctx, `
			UPDATE payment_operations
			SET status=$2,external_reference=NULLIF($3,''),failure_code=NULLIF($4,''),updated_at=now()
			WHERE id=$1 AND status=$5
			RETURNING id,provider_code,operation_type,idempotency_key,amount_minor,currency,
				status,external_reference,failure_code,created_at,updated_at
		`, op.ID, event.Status, event.ExternalReference, event.FailureCode, op.Status))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return PaymentOperation{}, false, ErrPaymentStateConflict
		}
		if updateErr != nil {
			return PaymentOperation{}, false, updateErr
		}
		auditID, idErr := newID()
		if idErr != nil {
			return PaymentOperation{}, false, idErr
		}
		if _, err = tx.Exec(ctx, `
			INSERT INTO payment_operation_events
				(id,operation_id,event_type,from_status,to_status,details)
			VALUES($1,$2,'provider_webhook',$3,$4,$5)
		`, auditID, op.ID, op.Status, event.Status, details); err != nil {
			return PaymentOperation{}, false, err
		}
		op = updated
		if err = s.syncEscrowHoldOutcomeTx(ctx, tx, op.ID, op.Status, op.ExternalReference, op.FailureCode); err != nil {
			return PaymentOperation{}, false, err
		}

	case "succeeded", "failed":
		// Terminal state is immutable. A later contradictory or duplicate
		// provider event is recorded as ignored, never as a state transition.
		auditID, idErr := newID()
		if idErr != nil {
			return PaymentOperation{}, false, idErr
		}
		ignoredDetails := details + ";incoming_status=" + event.Status
		if _, err = tx.Exec(ctx, `
			INSERT INTO payment_operation_events
				(id,operation_id,event_type,from_status,to_status,details)
			VALUES($1,$2,'webhook_ignored',$3,$3,$4)
		`, auditID, op.ID, op.Status, ignoredDetails); err != nil {
			return PaymentOperation{}, false, err
		}

	default:
		return PaymentOperation{}, false, ErrPaymentStateConflict
	}

	if err = tx.Commit(ctx); err != nil {
		return PaymentOperation{}, false, err
	}
	return op, false, nil
}
