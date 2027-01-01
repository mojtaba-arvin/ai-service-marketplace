package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

// PostgresStore resolves Orders scope and persists messages/audit in the same
// transaction. It never queries Orders-owned tables itself.
type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) (*PostgresStore, error) {
	if pool == nil {
		return nil, ErrChatUnavailable
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) CreateMessage(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message) (Message, bool, error) {
	return s.createMessage(ctx, principal, orderID, resolver, message, nil)
}
func (s *PostgresStore) CreateMessageWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message, policy RateLimitPolicy) (Message, bool, error) {
	if !policy.valid() { return Message{}, false, ErrChatUnavailable }
	return s.createMessage(ctx, principal, orderID, resolver, message, &policy)
}
func (s *PostgresStore) createMessage(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, message Message, policy *RateLimitPolicy) (Message, bool, error) {
	if s == nil || s.pool == nil || resolver == nil || !validPrincipal(principal) ||
		!validOrderID(orderID) || message.ID == "" || message.SenderIdentityID != principal.IdentityID ||
		message.OrderID != orderID || message.TenantID != principal.TenantID ||
		message.PayloadSHA256 == "" || message.Body == "" || message.CreatedAt.IsZero() ||
		!message.ExpiresAt.After(message.CreatedAt) {
		return Message{}, false, ErrChatUnavailable
	}
	if message.RedactionReasons == nil {
		message.RedactionReasons = []string{}
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Message{}, false, err
	}
	defer tx.Rollback(ctx)

	scope, err := resolver.ResolveOrderChatScope(ctx, tx, principal, orderID)
	if err != nil {
		return Message{}, false, ErrChatForbidden
	}
	if err := validateOrderChatScope(principal, orderID, scope); err != nil || !scope.CanSend {
		return Message{}, false, ErrChatForbidden
	}
	message.TenantID = scope.TenantID
	message.OrderID = scope.OrderID
	message.OrderStateVersion = scope.StateVersion
	message.SenderRole = scope.ActorRole
	message.SupportAccessGrantID = scope.SupportAccessGrantID
	actor := Actor{TenantID: principal.TenantID, IdentityID: principal.IdentityID, Role: scope.ActorRole}

	if err := setAuditContext(ctx, tx, actor, scope.SupportAccessGrantID); err != nil {
		return Message{}, false, err
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('app.order_chat_write', 'enabled', true)"); err != nil {
		return Message{}, false, err
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO order_chat_messages (
			id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role, support_access_grant_id,
			client_message_id, payload_sha256, body, contact_redacted,
			redaction_reasons, retention_policy_version, created_at, expires_at
		)
		VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (tenant_id, order_id, sender_identity_id, client_message_id) DO NOTHING
		RETURNING created_at
	`,
		message.ID, message.TenantID, message.OrderID, message.OrderStateVersion,
		message.SenderIdentityID, message.SenderRole, message.SupportAccessGrantID, message.ClientMessageID,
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
			if auditErr := insertAudit(ctx, tx, actor, message.OrderID, message.OrderStateVersion, existing.ID, scope.SupportAccessGrantID, "message_send", "conflict", "idempotency_payload_mismatch"); auditErr != nil {
				return Message{}, false, auditErr
			}
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return Message{}, false, commitErr
			}
			return Message{}, false, ErrChatIdempotencyConflict
		}
		if auditErr := insertAudit(ctx, tx, actor, message.OrderID, message.OrderStateVersion, existing.ID, scope.SupportAccessGrantID, "message_send", "replayed", "idempotency_replay"); auditErr != nil {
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
	if policy != nil {
		if err := consumeChatRateLimit(ctx, tx, principal, orderID, "send", policy.Send); err != nil { return Message{}, false, err }
	}

	outcome, reason := "accepted", "none"
	if message.ContactRedacted {
		outcome, reason = "redacted", "contact_redacted"
	}
	if err := insertAudit(ctx, tx, actor, message.OrderID, message.OrderStateVersion, message.ID, scope.SupportAccessGrantID, "message_send", outcome, reason); err != nil {
		return Message{}, false, err
	}
	eventData, err := json.Marshal(map[string]any{
		"message_id":        message.ID,
		"order_id":          message.OrderID,
		"sender_role":       message.SenderRole,
		"created_at":        message.CreatedAt.UTC(),
		"contact_redacted":  message.ContactRedacted,
		"redaction_reasons": message.RedactionReasons,
	})
	if err != nil {
		return Message{}, false, err
	}
	event := outbox.DomainEvent{
		ID:         "order-chat-message:" + message.ID,
		Type:       "order.chat.message.created",
		Version:    1,
		OccurredAt: message.CreatedAt.UTC(),
		TenantID:   message.TenantID,
		Aggregate:  outbox.EventAggregate{Type: "order", ID: message.OrderID},
		Data:       json.RawMessage(eventData),
	}
	if _, err := outbox.AppendDomainEvent(ctx, tx, event); err != nil {
		return Message{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Message{}, false, err
	}
	return message, false, nil
}

func (s *PostgresStore) ListMessages(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time) (MessagePage, error) {
	return s.listMessages(ctx, principal, orderID, resolver, cursor, limit, at, nil)
}
func (s *PostgresStore) ListMessagesWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, policy RateLimitPolicy) (MessagePage, error) {
	if !policy.valid() { return MessagePage{}, ErrChatUnavailable }
	return s.listMessages(ctx, principal, orderID, resolver, cursor, limit, at, &policy)
}
func (s *PostgresStore) listMessages(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, policy *RateLimitPolicy) (MessagePage, error) {
	if s == nil || s.pool == nil || resolver == nil || !validPrincipal(principal) ||
		!validOrderID(orderID) || limit < 1 || limit > maxHistoryLimit {
		return MessagePage{}, ErrChatUnavailable
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		return MessagePage{}, err
	}
	defer tx.Rollback(ctx)

	scope, err := resolver.ResolveOrderChatScope(ctx, tx, principal, orderID)
	if err != nil {
		return MessagePage{}, ErrChatForbidden
	}
	if err := validateOrderChatScope(principal, orderID, scope); err != nil {
		return MessagePage{}, err
	}
	actor := Actor{TenantID: principal.TenantID, IdentityID: principal.IdentityID, Role: scope.ActorRole}
	if err := setAuditContext(ctx, tx, actor, scope.SupportAccessGrantID); err != nil {
		return MessagePage{}, err
	}
	if policy != nil {
		if err := consumeChatRateLimit(ctx, tx, principal, orderID, "read", policy.Read); err != nil { return MessagePage{}, err }
	}

	rows, err := queryMessagePage(ctx, tx, principal.TenantID, orderID, cursor, limit, at, false)
	if err != nil {
		return MessagePage{}, err
	}
	page := makeMessagePage(rows, limit)
	if err := insertAudit(ctx, tx, actor, orderID, scope.StateVersion, "", scope.SupportAccessGrantID, "message_history_read", "success", "bounded_page"); err != nil {
		return MessagePage{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MessagePage{}, err
	}
	return page, nil
}

func (s *PostgresStore) ListMessagesAfter(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time) (MessagePage, error) {
	return s.listMessagesAfter(ctx, principal, orderID, resolver, cursor, limit, at, nil)
}
func (s *PostgresStore) ListMessagesAfterWithRateLimit(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, policy RateLimitPolicy) (MessagePage, error) {
	if !policy.valid() { return MessagePage{}, ErrChatUnavailable }
	return s.listMessagesAfter(ctx, principal, orderID, resolver, cursor, limit, at, &policy)
}
func (s *PostgresStore) listMessagesAfter(ctx context.Context, principal Principal, orderID string, resolver OrderScopeResolver, cursor string, limit int, at time.Time, policy *RateLimitPolicy) (MessagePage, error) {
	if s == nil || s.pool == nil || resolver == nil || !validPrincipal(principal) ||
		!validOrderID(orderID) || limit < 1 || limit > maxHistoryLimit {
		return MessagePage{}, ErrChatUnavailable
	}
	cursorTime, cursorID, err := decodeCursor(cursor)
	if err != nil {
		return MessagePage{}, ErrChatCursorInvalid
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		return MessagePage{}, err
	}
	defer tx.Rollback(ctx)

	scope, err := resolver.ResolveOrderChatScope(ctx, tx, principal, orderID)
	if err != nil {
		return MessagePage{}, ErrChatForbidden
	}
	if err := validateOrderChatScope(principal, orderID, scope); err != nil {
		return MessagePage{}, err
	}
	actor := Actor{TenantID: principal.TenantID, IdentityID: principal.IdentityID, Role: scope.ActorRole}
	if err := setAuditContext(ctx, tx, actor, scope.SupportAccessGrantID); err != nil {
		return MessagePage{}, err
	}
	if policy != nil {
		if err := consumeChatRateLimit(ctx, tx, principal, orderID, "read", policy.Read); err != nil { return MessagePage{}, err }
	}

	rows, err := queryMessagesAfter(ctx, tx, principal.TenantID, orderID, cursorTime, cursorID, limit, at)
	if err != nil {
		return MessagePage{}, err
	}
	page := makeMessagePage(rows, limit)
	if len(page.Messages) > 0 {
		if err := insertAudit(ctx, tx, actor, orderID, scope.StateVersion, "", scope.SupportAccessGrantID, "message_history_read", "success", "realtime_poll"); err != nil {
			return MessagePage{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return MessagePage{}, err
	}
	return page, nil
}

func consumeChatRateLimit(ctx context.Context, tx pgx.Tx, principal Principal, orderID, operation string, policy OperationRateLimit) error {
	if !(RateLimitPolicy{Send: policy, Read: policy}).valid() || (operation != "send" && operation != "read") { return ErrChatUnavailable }
	// Expired windows are reclaimed in bounded batches without blocking active requests.
	if _, err := tx.Exec(ctx, `
		WITH expired AS (
			SELECT tenant_id, order_id, identity_id, operation, window_started_at
			FROM order_chat_rate_limits WHERE expires_at <= clock_timestamp()
			ORDER BY expires_at LIMIT 100 FOR UPDATE SKIP LOCKED
		)
		DELETE FROM order_chat_rate_limits AS limits USING expired
		WHERE limits.tenant_id=expired.tenant_id AND limits.order_id=expired.order_id
		  AND limits.identity_id=expired.identity_id AND limits.operation=expired.operation
		  AND limits.window_started_at=expired.window_started_at
	`); err != nil { return err }
	window := policy.Window.String()
	var windowStart time.Time
	if err := tx.QueryRow(ctx, `SELECT date_bin($1::interval, clock_timestamp(), TIMESTAMPTZ 'epoch')`, window).Scan(&windowStart); err != nil { return err }
	var count int
	err := tx.QueryRow(ctx, `
		INSERT INTO order_chat_rate_limits (tenant_id,order_id,identity_id,operation,window_started_at,request_count,expires_at)
		VALUES ($1,$2,$3,$4,$5,1,$5 + $6::interval)
		ON CONFLICT (tenant_id,order_id,identity_id,operation,window_started_at)
		DO UPDATE SET request_count=order_chat_rate_limits.request_count+1, expires_at=EXCLUDED.expires_at
		WHERE order_chat_rate_limits.request_count < $7
		RETURNING request_count
	`, principal.TenantID, orderID, principal.IdentityID, operation, windowStart, window, policy.Limit).Scan(&count)
	if errors.Is(err, pgx.ErrNoRows) {
		var retrySeconds int
		if retryErr := tx.QueryRow(ctx, `SELECT GREATEST(1, CEIL(EXTRACT(EPOCH FROM ($1::timestamptz + $2::interval - clock_timestamp())))::integer)`, windowStart, window).Scan(&retrySeconds); retryErr != nil { return retryErr }
		return &RateLimitError{RetryAfter: time.Duration(retrySeconds) * time.Second}
	}
	return err
}

func queryMessagePage(ctx context.Context, tx pgx.Tx, tenantID, orderID, cursor string, limit int, at time.Time, after bool) ([]Message, error) {
	var rows pgx.Rows
	var err error
	if cursor == "" {
		rows, err = tx.Query(ctx, `
			SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role, support_access_grant_id,
			       client_message_id, payload_sha256, body, contact_redacted,
			       redaction_reasons, retention_policy_version, created_at, expires_at
			FROM order_chat_messages
			WHERE tenant_id = $1 AND order_id = $2 AND expires_at > $3
			ORDER BY created_at DESC, id DESC
			LIMIT $4
		`, tenantID, orderID, at.UTC(), limit+1)
	} else {
		cursorTime, cursorID, cursorErr := decodeCursor(cursor)
		if cursorErr != nil {
			return nil, ErrChatCursorInvalid
		}
		if after {
			return queryMessagesAfter(ctx, tx, tenantID, orderID, cursorTime, cursorID, limit, at)
		}
		rows, err = tx.Query(ctx, `
			SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role, support_access_grant_id,
			       client_message_id, payload_sha256, body, contact_redacted,
			       redaction_reasons, retention_policy_version, created_at, expires_at
			FROM order_chat_messages
			WHERE tenant_id = $1 AND order_id = $2 AND expires_at > $3
			  AND (created_at, id) < ($4, $5)
			ORDER BY created_at DESC, id DESC
			LIMIT $6
		`, tenantID, orderID, at.UTC(), cursorTime, cursorID, limit+1)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}

func queryMessagesAfter(ctx context.Context, tx pgx.Tx, tenantID, orderID string, cursorTime time.Time, cursorID string, limit int, at time.Time) ([]Message, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role, support_access_grant_id,
		       client_message_id, payload_sha256, body, contact_redacted,
		       redaction_reasons, retention_policy_version, created_at, expires_at
		FROM order_chat_messages
		WHERE tenant_id = $1 AND order_id = $2 AND expires_at > $3
		  AND (created_at, id) > ($4, $5)
		ORDER BY created_at ASC, id ASC
		LIMIT $6
	`, tenantID, orderID, at.UTC(), cursorTime, cursorID, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}

func scanMessages(rows pgx.Rows) ([]Message, error) {
	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		var supportAccessGrantID pgtype.Text
		if err := rows.Scan(
			&message.ID, &message.TenantID, &message.OrderID, &message.OrderStateVersion,
			&message.SenderIdentityID, &message.SenderRole, &supportAccessGrantID, &message.ClientMessageID,
			&message.PayloadSHA256, &message.Body, &message.ContactRedacted,
			&message.RedactionReasons, &message.RetentionPolicyVersion,
			&message.CreatedAt, &message.ExpiresAt,
		); err != nil {
			return nil, err
		}
		if supportAccessGrantID.Valid {
			message.SupportAccessGrantID = supportAccessGrantID.String
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return messages, nil
}

func makeMessagePage(messages []Message, limit int) MessagePage {
	page := MessagePage{Messages: messages}
	if len(messages) > limit {
		page.Messages = messages[:limit]
		page.NextCursor = encodeCursor(page.Messages[len(page.Messages)-1])
	}
	return page
}

func readExistingMessage(ctx context.Context, tx pgx.Tx, actor Actor, requested Message) (Message, error) {
	var existing Message
	var supportAccessGrantID pgtype.Text
	err := tx.QueryRow(ctx, `
		SELECT id, tenant_id, order_id, order_state_version, sender_identity_id, sender_role, support_access_grant_id,
		       client_message_id, payload_sha256, body, contact_redacted,
		       redaction_reasons, retention_policy_version, created_at, expires_at
		FROM order_chat_messages
		WHERE tenant_id = $1 AND order_id = $2
		  AND sender_identity_id = $3 AND client_message_id = $4
		FOR UPDATE
	`, actor.TenantID, requested.OrderID, actor.IdentityID, requested.ClientMessageID).Scan(
		&existing.ID, &existing.TenantID, &existing.OrderID, &existing.OrderStateVersion,
		&existing.SenderIdentityID, &existing.SenderRole, &supportAccessGrantID, &existing.ClientMessageID,
		&existing.PayloadSHA256, &existing.Body, &existing.ContactRedacted,
		&existing.RedactionReasons, &existing.RetentionPolicyVersion,
		&existing.CreatedAt, &existing.ExpiresAt,
	)
	if err != nil {
		return Message{}, fmt.Errorf("read idempotent chat message: %w", err)
	}
	if supportAccessGrantID.Valid {
		existing.SupportAccessGrantID = supportAccessGrantID.String
	}
	return existing, nil
}

type Actor struct {
	TenantID   string
	IdentityID string
	Role       string
}

func setAuditContext(ctx context.Context, tx pgx.Tx, actor Actor, supportAccessGrantID string) error {
	if actor.TenantID == "" || actor.IdentityID == "" || actor.Role == "" {
		return ErrChatForbidden
	}
	for key, value := range map[string]string{
		"app.order_chat_audit_write": "enabled",
		"app.order_chat_tenant_id":   actor.TenantID,
		"app.order_chat_actor_id":    actor.IdentityID,
		"app.order_chat_actor_role":  actor.Role,
		"app.order_chat_support_access_grant_id": supportAccessGrantID,
	} {
		if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", key, value); err != nil {
			return err
		}
	}
	return nil
}

func insertAudit(ctx context.Context, tx pgx.Tx, actor Actor, orderID, stateVersion, messageID, supportAccessGrantID, action, outcome, reason string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO order_chat_audit_events (
			tenant_id, order_id, order_state_version, actor_identity_id, actor_role,
			message_id, support_access_grant_id, action, outcome, reason_code
		) VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),$8,$9,$10)
	`, actor.TenantID, orderID, stateVersion, actor.IdentityID, actor.Role, messageID, supportAccessGrantID, action, outcome, reason)
	return err
}
