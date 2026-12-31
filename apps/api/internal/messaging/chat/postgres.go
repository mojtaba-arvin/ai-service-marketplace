package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore persists messages and metadata-only access audit in the same
// transaction. It never queries Orders-owned tables.
type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) (*PostgresStore, error) {
	if pool == nil {
		return nil, ErrChatUnavailable
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) CreateMessage(ctx context.Context, actor Actor, scope OrderChatScope, message Message) (Message, bool, error) {
	if message.RedactionReasons == nil {
		message.RedactionReasons = []string{}
	}
	if s == nil || s.pool == nil || message.ID == "" || message.TenantID != actor.TenantID ||
		message.SenderIdentityID != actor.IdentityID || message.SenderRole != actor.Role ||
		message.OrderID == "" || message.OrderStateVersion == "" || message.PayloadSHA256 == "" ||
		!scope.ChatAllowed || scope.TenantID != actor.TenantID || scope.OrderID != message.OrderID ||
		scope.StateVersion != message.OrderStateVersion || !actorIsParticipant(actor, scope) ||
		message.Body == "" || message.CreatedAt.IsZero() || !message.ExpiresAt.After(message.CreatedAt) {
		return Message{}, false, ErrChatUnavailable
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Message{}, false, err
	}
	defer tx.Rollback(ctx)

	if err := setAuditContext(ctx, tx, actor); err != nil {
		return Message{}, false, err
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('app.order_chat_write', 'enabled', true)"); err != nil {
		return Message{}, false, err
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO order_chat_messages (
			id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role,
			client_message_id, payload_sha256, body, contact_redacted,
			redaction_reasons, retention_policy_version, created_at, expires_at
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (tenant_id, order_id, sender_identity_id, client_message_id) DO NOTHING
		RETURNING created_at
	`,
		message.ID, message.TenantID, message.OrderID, message.OrderStateVersion,
		message.SenderIdentityID, message.SenderRole, message.ClientMessageID,
		message.PayloadSHA256, message.Body, message.ContactRedacted,
		message.RedactionReasons, message.RetentionPolicyVersion,
		message.CreatedAt, message.ExpiresAt,
	).Scan(&message.CreatedAt)

	if errors.Is(err, pgx.ErrNoRows) {
		existing, readErr := readExistingMessage(ctx, tx, actor, message)
		if readErr != nil {
			return Message{}, false, readErr
		}
		if !existing.ExpiresAt.After(message.CreatedAt) {
			return Message{}, false, ErrChatUnavailable
		}
		if existing.PayloadSHA256 != message.PayloadSHA256 {
			if auditErr := insertAudit(ctx, tx, actor, message.OrderID, message.OrderStateVersion, existing.ID, "message_send", "conflict", "idempotency_payload_mismatch"); auditErr != nil {
				return Message{}, false, auditErr
			}
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return Message{}, false, commitErr
			}
			return Message{}, false, ErrChatIdempotencyConflict
		}
		if auditErr := insertAudit(ctx, tx, actor, message.OrderID, message.OrderStateVersion, existing.ID, "message_send", "replayed", "idempotency_replay"); auditErr != nil {
			return Message{}, false, auditErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return Message{}, false, commitErr
		}
		return existing, true, nil
	}
	if err != nil {
		return Message{}, false, err
	}

	outcome, reason := "accepted", "none"
	if message.ContactRedacted {
		outcome, reason = "redacted", "contact_redacted"
	}
	if err := insertAudit(ctx, tx, actor, message.OrderID, message.OrderStateVersion, message.ID, "message_send", outcome, reason); err != nil {
		return Message{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Message{}, false, err
	}
	return message, false, nil
}

func (s *PostgresStore) ListMessages(ctx context.Context, actor Actor, scope OrderChatScope, cursor string, limit int, at time.Time) (MessagePage, error) {
	if s == nil || s.pool == nil || scope.TenantID != actor.TenantID || scope.OrderID == "" ||
		scope.StateVersion == "" || !scope.ChatAllowed || !actorIsParticipant(actor, scope) ||
		limit < 1 || limit > maxHistoryLimit {
		return MessagePage{}, ErrChatUnavailable
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		return MessagePage{}, err
	}
	defer tx.Rollback(ctx)
	if err := setAuditContext(ctx, tx, actor); err != nil {
		return MessagePage{}, err
	}

	var rows pgx.Rows
	if cursor == "" {
		rows, err = tx.Query(ctx, `
			SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role,
			       client_message_id, payload_sha256, body, contact_redacted,
			       redaction_reasons, retention_policy_version, created_at, expires_at
			FROM order_chat_messages
			WHERE tenant_id = $1 AND order_id = $2 AND expires_at > $3
			ORDER BY created_at DESC, id DESC
			LIMIT $4
		`, scope.TenantID, scope.OrderID, at.UTC(), limit+1)
	} else {
		cursorTime, cursorID, cursorErr := decodeCursor(cursor)
		if cursorErr != nil {
			return MessagePage{}, ErrChatCursorInvalid
		}
		rows, err = tx.Query(ctx, `
			SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role,
			       client_message_id, payload_sha256, body, contact_redacted,
			       redaction_reasons, retention_policy_version, created_at, expires_at
			FROM order_chat_messages
			WHERE tenant_id = $1 AND order_id = $2 AND expires_at > $3
			  AND (created_at, id) < ($4, $5)
			ORDER BY created_at DESC, id DESC
			LIMIT $6
		`, scope.TenantID, scope.OrderID, at.UTC(), cursorTime, cursorID, limit+1)
	}
	if err != nil {
		return MessagePage{}, err
	}
	defer rows.Close()

	messages := make([]Message, 0, limit+1)
	for rows.Next() {
		var message Message
		if err := rows.Scan(
			&message.ID, &message.TenantID, &message.OrderID, &message.OrderStateVersion,
			&message.SenderIdentityID, &message.SenderRole, &message.ClientMessageID,
			&message.PayloadSHA256, &message.Body, &message.ContactRedacted,
			&message.RedactionReasons, &message.RetentionPolicyVersion,
			&message.CreatedAt, &message.ExpiresAt,
		); err != nil {
			return MessagePage{}, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return MessagePage{}, err
	}

	page := MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.NextCursor = encodeCursor(page.Messages[len(page.Messages)-1])
	}
	if err := insertAudit(ctx, tx, actor, scope.OrderID, scope.StateVersion, "", "message_history_read", "success", "bounded_page"); err != nil {
		return MessagePage{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MessagePage{}, err
	}
	return page, nil
}

func readExistingMessage(ctx context.Context, tx pgx.Tx, actor Actor, requested Message) (Message, error) {
	var existing Message
	err := tx.QueryRow(ctx, `
		SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role,
		       client_message_id, payload_sha256, body, contact_redacted,
		       redaction_reasons, retention_policy_version, created_at, expires_at
		FROM order_chat_messages
		WHERE tenant_id = $1 AND order_id = $2
		  AND sender_identity_id = $3 AND client_message_id = $4
		FOR UPDATE
	`, actor.TenantID, requested.OrderID, actor.IdentityID, requested.ClientMessageID).Scan(
		&existing.ID, &existing.TenantID, &existing.OrderID, &existing.OrderStateVersion,
		&existing.SenderIdentityID, &existing.SenderRole, &existing.ClientMessageID,
		&existing.PayloadSHA256, &existing.Body, &existing.ContactRedacted,
		&existing.RedactionReasons, &existing.RetentionPolicyVersion,
		&existing.CreatedAt, &existing.ExpiresAt,
	)
	if err != nil {
		return Message{}, fmt.Errorf("read idempotent chat message: %w", err)
	}
	return existing, nil
}

func setAuditContext(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if actor.TenantID == "" || actor.IdentityID == "" || actor.Role == "" {
		return ErrChatForbidden
	}
	for key, value := range map[string]string{
		"app.order_chat_audit_write": "enabled",
		"app.order_chat_tenant_id":   actor.TenantID,
		"app.order_chat_actor_id":    actor.IdentityID,
		"app.order_chat_actor_role":  actor.Role,
	} {
		if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", key, value); err != nil {
			return err
		}
	}
	return nil
}

func insertAudit(ctx context.Context, tx pgx.Tx, actor Actor, orderID, stateVersion, messageID, action, outcome, reason string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO order_chat_audit_events (
			tenant_id, order_id, order_state_version, actor_identity_id, actor_role,
			message_id, action, outcome, reason_code
		) VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9)
	`, actor.TenantID, orderID, stateVersion, actor.IdentityID, actor.Role, messageID, action, outcome, reason)
	return err
}
