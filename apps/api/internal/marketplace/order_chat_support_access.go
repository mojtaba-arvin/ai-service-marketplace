package marketplace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrOrderChatSupportAccessInvalid         = errors.New("invalid order chat support access input")
	ErrOrderChatSupportAccessUnavailable     = errors.New("order chat support access unavailable")
	ErrOrderChatSupportAccessNotFound        = errors.New("order chat support access grant not found")
	ErrOrderChatSupportAccessConflict        = errors.New("order chat support access idempotency key conflict")
	ErrOrderChatSupportAccessAlreadyRevoked  = errors.New("order chat support access grant already revoked")
)

const (
	orderChatSupportAccessRead     = "read"
	orderChatSupportAccessReadSend = "read_send"
)

type OrderChatSupportAccessGrant struct {
	ID                     string     `json:"id"`
	TenantID               string     `json:"tenant_id"`
	OrderID                string     `json:"order_id"`
	SupportIdentityID      string     `json:"support_identity_id"`
	GrantedByIdentityID    string     `json:"granted_by_identity_id"`
	AccessLevel            string     `json:"access_level"`
	ReasonCode             string     `json:"reason_code"`
	ExpiresAt              time.Time  `json:"expires_at"`
	CreatedAt              time.Time  `json:"created_at"`
	RevokedAt              *time.Time `json:"revoked_at,omitempty"`
	RevokedByIdentityID    string     `json:"revoked_by_identity_id,omitempty"`
	RevokeReasonCode       string     `json:"revoke_reason_code,omitempty"`
	IdempotencyKeyHash     string     `json:"-"`
	RequestFingerprint     string     `json:"-"`
	RevokeIdempotencyHash  string     `json:"-"`
	RevokeRequestFingerprint string   `json:"-"`
}

type OrderChatSupportAccessGrantInput struct {
	OrderID           string
	SupportIdentityID string
	AccessLevel       string
	ReasonCode        string
	ExpiresAt         time.Time
	IdempotencyKey    string
}

type OrderChatSupportAccessRevokeInput struct {
	OrderID        string
	GrantID        string
	ReasonCode     string
	IdempotencyKey string
}

func (s *Store) GrantOrderChatSupportAccess(ctx context.Context, actor Actor, input OrderChatSupportAccessGrantInput) (OrderChatSupportAccessGrant, bool, error) {
	if s == nil || s.DB == nil {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessUnavailable
	}
	if actor.Role != RoleOperator {
		return OrderChatSupportAccessGrant{}, false, ErrForbidden
	}
	if !validOrderChatSupportAccessGrantInput(input) {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessInvalid
	}
	now := time.Now().UTC()
	expiresAt := input.ExpiresAt.UTC()
	if !expiresAt.After(now) {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessInvalid
	}

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	defer tx.Rollback(ctx)

	if err := authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOrderChatSupportGrant); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}

	idempotencyHash := orderChatSupportAccessHash(input.IdempotencyKey)
	fingerprint := orderChatSupportAccessFingerprint(struct {
		TenantID          string    `json:"tenant_id"`
		ActorIdentityID   string    `json:"actor_identity_id"`
		OrderID           string    `json:"order_id"`
		SupportIdentityID string    `json:"support_identity_id"`
		AccessLevel       string    `json:"access_level"`
		ReasonCode        string    `json:"reason_code"`
		ExpiresAt         time.Time `json:"expires_at"`
	}{actor.TenantID, actor.SubjectID, input.OrderID, input.SupportIdentityID, input.AccessLevel, input.ReasonCode, expiresAt})

	existing, err := scanOrderChatSupportAccessGrant(tx.QueryRow(ctx, `
		SELECT id,tenant_id,order_id,support_identity_id,granted_by_identity_id,
		       access_level,reason_code,expires_at,created_at,revoked_at,revoked_by_identity_id,
		       revoke_reason_code,idempotency_key_hash,request_fingerprint,
		       COALESCE(revoke_idempotency_key_hash,''),COALESCE(revoke_request_fingerprint,'')
		FROM order_chat_support_access
		WHERE tenant_id=$1 AND order_id=$2 AND support_identity_id=$3 AND idempotency_key_hash=$4
		FOR UPDATE
	`, actor.TenantID, input.OrderID, input.SupportIdentityID, idempotencyHash))
	if err == nil {
		if existing.RequestFingerprint != fingerprint {
			return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return OrderChatSupportAccessGrant{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return OrderChatSupportAccessGrant{}, false, err
	}

	var orderID string
	if err := tx.QueryRow(ctx, `
		SELECT id FROM orders WHERE id=$1 AND tenant_id=$2 FOR SHARE
	`, input.OrderID, actor.TenantID).Scan(&orderID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessNotFound
		}
		return OrderChatSupportAccessGrant{}, false, err
	}
	var supportIdentityID string
	if err := tx.QueryRow(ctx, `
		SELECT sa.identity_id
		FROM support_agents sa
		JOIN identity_memberships im
		  ON im.tenant_id=sa.tenant_id AND im.identity_id=sa.identity_id
		WHERE sa.tenant_id=$1 AND sa.identity_id=$2
		  AND sa.active=true AND im.role='support' AND im.status='active'
		FOR SHARE OF sa,im
	`, actor.TenantID, input.SupportIdentityID).Scan(&supportIdentityID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OrderChatSupportAccessGrant{}, false, ErrForbidden
		}
		return OrderChatSupportAccessGrant{}, false, err
	}

	id := newOrderChatSupportAccessID()
	if id == "" {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessUnavailable
	}
	if err := setOrderChatSupportAccessContext(ctx, tx, actor, "app.order_chat_support_access_write"); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	grant := OrderChatSupportAccessGrant{
		ID: id, TenantID: actor.TenantID, OrderID: input.OrderID,
		SupportIdentityID: input.SupportIdentityID, GrantedByIdentityID: actor.SubjectID,
		AccessLevel: input.AccessLevel, ReasonCode: input.ReasonCode,
		ExpiresAt: expiresAt, IdempotencyKeyHash: idempotencyHash,
		RequestFingerprint: fingerprint,
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO order_chat_support_access (
			id,tenant_id,order_id,support_identity_id,granted_by_identity_id,
			access_level,reason_code,expires_at,idempotency_key_hash,request_fingerprint
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (tenant_id,order_id,support_identity_id,idempotency_key_hash) DO NOTHING
		RETURNING created_at
	`, grant.ID, grant.TenantID, grant.OrderID, grant.SupportIdentityID,
		grant.GrantedByIdentityID, grant.AccessLevel, grant.ReasonCode,
		grant.ExpiresAt, grant.IdempotencyKeyHash, grant.RequestFingerprint,
	).Scan(&grant.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		existing, lookupErr := scanOrderChatSupportAccessGrant(tx.QueryRow(ctx, `
			SELECT id,tenant_id,order_id,support_identity_id,granted_by_identity_id,
			       access_level,reason_code,expires_at,created_at,revoked_at,revoked_by_identity_id,
			       revoke_reason_code,idempotency_key_hash,request_fingerprint,
			       COALESCE(revoke_idempotency_key_hash,''),COALESCE(revoke_request_fingerprint,'')
			FROM order_chat_support_access
			WHERE tenant_id=$1 AND order_id=$2 AND support_identity_id=$3 AND idempotency_key_hash=$4
			FOR UPDATE
		`, actor.TenantID, input.OrderID, input.SupportIdentityID, idempotencyHash))
		if lookupErr != nil {
			return OrderChatSupportAccessGrant{}, false, lookupErr
		}
		if existing.RequestFingerprint != fingerprint {
			return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return OrderChatSupportAccessGrant{}, false, err
		}
		return existing, true, nil
	}
	if err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	if err := setOrderChatSupportAccessContext(ctx, tx, actor, "app.order_chat_support_access_audit_write"); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	if err := insertOrderChatSupportAccessEvent(ctx, tx, grant, actor.SubjectID, "grant", grant.ReasonCode, grant.IdempotencyKeyHash, grant.RequestFingerprint); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	return grant, false, nil
}

func (s *Store) RevokeOrderChatSupportAccess(ctx context.Context, actor Actor, input OrderChatSupportAccessRevokeInput) (OrderChatSupportAccessGrant, bool, error) {
	if s == nil || s.DB == nil {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessUnavailable
	}
	if actor.Role != RoleOperator {
		return OrderChatSupportAccessGrant{}, false, ErrForbidden
	}
	if !validOrderChatSupportAccessRevokeInput(input) {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessInvalid
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	defer tx.Rollback(ctx)
	if err := authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionOrderChatSupportGrant); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}

	idempotencyHash := orderChatSupportAccessHash(input.IdempotencyKey)
	fingerprint := orderChatSupportAccessFingerprint(struct {
		TenantID    string `json:"tenant_id"`
		ActorID     string `json:"actor_identity_id"`
		OrderID     string `json:"order_id"`
		GrantID     string `json:"grant_id"`
		ReasonCode  string `json:"reason_code"`
	}{actor.TenantID, actor.SubjectID, input.OrderID, input.GrantID, input.ReasonCode})

	grant, err := scanOrderChatSupportAccessGrant(tx.QueryRow(ctx, `
		SELECT id,tenant_id,order_id,support_identity_id,granted_by_identity_id,
		       access_level,reason_code,expires_at,created_at,revoked_at,revoked_by_identity_id,
		       revoke_reason_code,idempotency_key_hash,request_fingerprint,
		       COALESCE(revoke_idempotency_key_hash,''),COALESCE(revoke_request_fingerprint,'')
		FROM order_chat_support_access
		WHERE id=$1 AND tenant_id=$2 AND order_id=$3
		FOR UPDATE
	`, input.GrantID, actor.TenantID, input.OrderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessNotFound
	}
	if err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	if grant.RevokedAt != nil {
		if grant.RevokeIdempotencyHash == idempotencyHash {
			if grant.RevokeRequestFingerprint != fingerprint {
				return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessConflict
			}
			if err := tx.Commit(ctx); err != nil {
				return OrderChatSupportAccessGrant{}, false, err
			}
			return grant, true, nil
		}
		return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessAlreadyRevoked
	}

	if err := setOrderChatSupportAccessContext(ctx, tx, actor, "app.order_chat_support_access_revoke"); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	var revokedAt time.Time
	err = tx.QueryRow(ctx, `
		UPDATE order_chat_support_access
		SET revoked_at=transaction_timestamp(),revoked_by_identity_id=$4,
		    revoke_reason_code=$5,revoke_idempotency_key_hash=$6,revoke_request_fingerprint=$7
		WHERE id=$1 AND tenant_id=$2 AND order_id=$3 AND revoked_at IS NULL
		RETURNING revoked_at
	`, grant.ID, actor.TenantID, input.OrderID, actor.SubjectID, input.ReasonCode, idempotencyHash, fingerprint).Scan(&revokedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return OrderChatSupportAccessGrant{}, false, ErrOrderChatSupportAccessConflict
		}
		return OrderChatSupportAccessGrant{}, false, err
	}
	grant.RevokedAt = &revokedAt
	grant.RevokedByIdentityID = actor.SubjectID
	grant.RevokeReasonCode = input.ReasonCode
	grant.RevokeIdempotencyHash = idempotencyHash
	grant.RevokeRequestFingerprint = fingerprint

	if err := setOrderChatSupportAccessContext(ctx, tx, actor, "app.order_chat_support_access_audit_write"); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	if err := insertOrderChatSupportAccessEvent(ctx, tx, grant, actor.SubjectID, "revoke", input.ReasonCode, idempotencyHash, fingerprint); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrderChatSupportAccessGrant{}, false, err
	}
	return grant, false, nil
}

func insertOrderChatSupportAccessEvent(ctx context.Context, tx pgx.Tx, grant OrderChatSupportAccessGrant, actorID, action, reasonCode, idempotencyHash, fingerprint string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO order_chat_support_access_events (
			grant_id,tenant_id,order_id,support_identity_id,actor_identity_id,
			action,reason_code,access_level,expires_at,idempotency_key_hash,request_fingerprint
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	`, grant.ID, grant.TenantID, grant.OrderID, grant.SupportIdentityID, actorID,
		action, reasonCode, grant.AccessLevel, grant.ExpiresAt, idempotencyHash, fingerprint)
	return err
}

func scanOrderChatSupportAccessGrant(row pgx.Row) (OrderChatSupportAccessGrant, error) {
	var grant OrderChatSupportAccessGrant
	var revokedAt pgtype.Timestamptz
	var revokedBy, revokeReason pgtype.Text
	err := row.Scan(
		&grant.ID, &grant.TenantID, &grant.OrderID, &grant.SupportIdentityID,
		&grant.GrantedByIdentityID, &grant.AccessLevel, &grant.ReasonCode,
		&grant.ExpiresAt, &grant.CreatedAt, &revokedAt, &revokedBy, &revokeReason,
		&grant.IdempotencyKeyHash, &grant.RequestFingerprint,
		&grant.RevokeIdempotencyHash, &grant.RevokeRequestFingerprint,
	)
	if err != nil {
		return OrderChatSupportAccessGrant{}, err
	}
	if revokedAt.Valid {
		value := revokedAt.Time
		grant.RevokedAt = &value
	}
	if revokedBy.Valid {
		grant.RevokedByIdentityID = revokedBy.String
	}
	if revokeReason.Valid {
		grant.RevokeReasonCode = revokeReason.String
	}
	return grant, nil
}

func setOrderChatSupportAccessContext(ctx context.Context, tx pgx.Tx, actor Actor, flag string) error {
	if actor.TenantID == "" || actor.SubjectID == "" || actor.Role != RoleOperator {
		return ErrForbidden
	}
	for key, value := range map[string]string{
		flag: "enabled",
		"app.order_chat_support_access_tenant_id": actor.TenantID,
		"app.order_chat_support_access_actor_id": actor.SubjectID,
	} {
		if _, err := tx.Exec(ctx, "SELECT set_config($1,$2,true)", key, value); err != nil {
			return err
		}
	}
	return nil
}

func validOrderChatSupportAccessGrantInput(input OrderChatSupportAccessGrantInput) bool {
	return validOrderChatSupportAccessIdentifier(input.OrderID) &&
		validOrderChatSupportAccessIdentifier(input.SupportIdentityID) &&
		(input.AccessLevel == orderChatSupportAccessRead || input.AccessLevel == orderChatSupportAccessReadSend) &&
		validOrderChatSupportAccessGrantReason(input.ReasonCode) &&
		!input.ExpiresAt.IsZero() && validOrderChatSupportAccessIdempotencyKey(input.IdempotencyKey)
}

func validOrderChatSupportAccessRevokeInput(input OrderChatSupportAccessRevokeInput) bool {
	return validOrderChatSupportAccessIdentifier(input.OrderID) &&
		validOrderChatSupportAccessGrantID(input.GrantID) &&
		validOrderChatSupportAccessRevokeReason(input.ReasonCode) &&
		validOrderChatSupportAccessIdempotencyKey(input.IdempotencyKey)
}

func validOrderChatSupportAccessIdentifier(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && len(value) <= 120
}

func validOrderChatSupportAccessGrantID(value string) bool {
	if len(value) != 32 {
		return false
	}
	for _, r := range value {
		if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func validOrderChatSupportAccessIdempotencyKey(value string) bool {
	return len(value) >= 16 && len(value) <= 200 && value == strings.TrimSpace(value)
}

func validOrderChatSupportAccessGrantReason(value string) bool {
	switch value {
	case "support_case_investigation", "safety_incident", "customer_reported_delay", "service_dispute":
		return true
	default:
		return false
	}
}

func validOrderChatSupportAccessRevokeReason(value string) bool {
	switch value {
	case "access_no_longer_required", "support_case_closed", "consent_withdrawn", "policy_changed":
		return true
	default:
		return false
	}
}

func orderChatSupportAccessHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func orderChatSupportAccessFingerprint(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func newOrderChatSupportAccessID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(id[:])
}
