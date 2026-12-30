package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var professionalTrackingSupportGrantReasonCodes = map[string]struct{}{
	"support_case_investigation": {},
	"safety_incident": {},
	"customer_reported_delay": {},
	"service_dispute": {},
}

var professionalTrackingSupportRevokeReasonCodes = map[string]struct{}{
	"access_no_longer_required": {},
	"support_case_closed": {},
	"consent_withdrawn": {},
	"policy_changed": {},
}

func validProfessionalTrackingSupportGrantReason(code string) bool {
	_, ok := professionalTrackingSupportGrantReasonCodes[strings.TrimSpace(code)]
	return ok
}

func validProfessionalTrackingSupportRevokeReason(code string) bool {
	_, ok := professionalTrackingSupportRevokeReasonCodes[strings.TrimSpace(code)]
	return ok
}

func (s *Store) GrantProfessionalTrackingSupportAccess(
	ctx context.Context,
	actor Actor,
	orderID, supportIdentityID, reasonCode, idempotencyKey string,
	expiresAt time.Time,
	policy ProfessionalTrackingPolicy,
) (ProfessionalTrackingSupportAccess, bool, error) {
	orderID = strings.TrimSpace(orderID)
	supportIdentityID = strings.TrimSpace(supportIdentityID)
	reasonCode = strings.TrimSpace(reasonCode)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	now := time.Now().UTC()
	expiresAt = expiresAt.UTC()
	if err := ValidateProfessionalTrackingPolicy(policy); err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	if s == nil || s.DB == nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		orderID == "" || supportIdentityID == "" || supportIdentityID == actor.SubjectID ||
		len(idempotencyKey) < 16 || len(idempotencyKey) > 200 ||
		!validProfessionalTrackingSupportGrantReason(reasonCode) ||
		!policy.CollectionEnabled || !policy.SupportAccessEnabled || policy.SupportAccessMaxDurationSeconds <= 0 ||
		now.Before(policy.EffectiveAt.UTC()) || (!policy.ExpiresAt.IsZero() && !now.Before(policy.ExpiresAt.UTC())) ||
		!expiresAt.After(now) ||
		expiresAt.Sub(now) > time.Duration(policy.SupportAccessMaxDurationSeconds)*time.Second {
		return ProfessionalTrackingSupportAccess{}, false, ErrProfessionalTrackingAccessDenied
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	defer tx.Rollback(ctx)

	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionProfessionalTrackingSupportGrant); err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	order, err := s.GetProfessionalTrackingOrderContextTx(ctx, tx, actor.TenantID, orderID, true)
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	if policy.MarketCode != order.MarketCode || policy.Locale != order.Locale ||
		(order.State != OrderLifecycleState(ProfessionalTrackingStateEnRoute) &&
			order.State != OrderLifecycleState(ProfessionalTrackingStateArrived)) {
		return ProfessionalTrackingSupportAccess{}, false, ErrProfessionalTrackingAccessDenied
	}
	if err = authorizeProfessionalTrackingSupportAgentTx(ctx, tx, actor.TenantID, supportIdentityID); err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}

	keyHash := sha256.Sum256([]byte(idempotencyKey))
	requestBytes, err := json.Marshal(struct {
		TenantID string
		OrderID string
		AssignmentID string
		SupportIdentityID string
		ReasonCode string
		ExpiresAt string
	}{actor.TenantID, order.OrderID, order.AssignmentID, supportIdentityID, reasonCode, expiresAt.Format(time.RFC3339Nano)})
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	requestHash := sha256.Sum256(requestBytes)
	idempotencyHash := hex.EncodeToString(keyHash[:])
	requestFingerprint := hex.EncodeToString(requestHash[:])

	existing, err := scanProfessionalTrackingSupportAccess(tx.QueryRow(ctx, professionalTrackingSupportAccessSelect+`
		WHERE tenant_id=$1 AND order_id=$2 AND assignment_id=$3
		  AND support_identity_id=$4 AND idempotency_key_hash=$5
		FOR UPDATE
	`, actor.TenantID, order.OrderID, order.AssignmentID, supportIdentityID, idempotencyHash))
	if err == nil {
		if existing.RequestFingerprint != requestFingerprint {
			return ProfessionalTrackingSupportAccess{}, false, ErrProfessionalTrackingIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return ProfessionalTrackingSupportAccess{}, false, err
		}
		return existing, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalTrackingSupportAccess{}, false, err
	}

	id, err := newID()
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	grant, err := scanProfessionalTrackingSupportAccess(tx.QueryRow(ctx, `
		INSERT INTO professional_tracking_support_access
			(id,tenant_id,order_id,assignment_id,support_identity_id,granted_by_identity_id,
			 reason_code,expires_at,idempotency_key_hash,request_fingerprint)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id,tenant_id,order_id,assignment_id,support_identity_id,granted_by_identity_id,
			reason_code,expires_at,created_at,revoked_at,revoked_by_identity_id,
			COALESCE(revoke_reason_code,''),idempotency_key_hash,request_fingerprint
	`, id, actor.TenantID, order.OrderID, order.AssignmentID, supportIdentityID, actor.SubjectID,
		reasonCode, expiresAt, idempotencyHash, requestFingerprint))
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	if err = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "support_access_grant", "allowed", reasonCode, "", grant.ID); err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalTrackingSupportAccess{}, false, err
	}
	return grant, false, nil
}

func (s *Store) RevokeProfessionalTrackingSupportAccess(
	ctx context.Context,
	actor Actor,
	orderID, grantID, reasonCode string,
) (ProfessionalTrackingSupportAccess, error) {
	orderID = strings.TrimSpace(orderID)
	grantID = strings.TrimSpace(grantID)
	reasonCode = strings.TrimSpace(reasonCode)
	if s == nil || s.DB == nil || actor.Role != RoleOperator || actor.SubjectID == "" || actor.TenantID == "" ||
		orderID == "" || grantID == "" || !validProfessionalTrackingSupportRevokeReason(reasonCode) {
		return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionProfessionalTrackingSupportGrant); err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	grant, err := scanProfessionalTrackingSupportAccess(tx.QueryRow(ctx, professionalTrackingSupportAccessSelect+`
		WHERE id=$1 AND tenant_id=$2 AND order_id=$3
		FOR UPDATE
	`, grantID, actor.TenantID, orderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingSupportGrantNotFound
	}
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	if grant.RevokedAt != nil {
		if err = tx.Commit(ctx); err != nil {
			return ProfessionalTrackingSupportAccess{}, err
		}
		return grant, nil
	}
	var revokedAt pgtype.Timestamptz
	var revokedBy pgtype.Text
	err = tx.QueryRow(ctx, `
		UPDATE professional_tracking_support_access
		SET revoked_at=transaction_timestamp(),revoked_by_identity_id=$2,revoke_reason_code=$3
		WHERE id=$1
		RETURNING revoked_at,revoked_by_identity_id,COALESCE(revoke_reason_code,'')
	`, grant.ID, actor.SubjectID, reasonCode).Scan(&revokedAt, &revokedBy, &grant.RevokeReasonCode)
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	if revokedAt.Valid {
		value := revokedAt.Time.UTC()
		grant.RevokedAt = &value
	}
	if revokedBy.Valid {
		value := revokedBy.String
		grant.RevokedByIdentityID = &value
	}
	order := ProfessionalTrackingOrderContext{TenantID: grant.TenantID, OrderID: grant.OrderID, AssignmentID: grant.AssignmentID}
	if err = insertProfessionalTrackingAccessAuditTx(ctx, tx, actor, order, "support_access_revoke", "allowed", reasonCode, "", grant.ID); err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	return grant, nil
}

func (s *Store) AuthorizeProfessionalTrackingSupportAccessTx(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
	order ProfessionalTrackingOrderContext,
	grantID string,
) (ProfessionalTrackingSupportAccess, error) {
	if s == nil || tx == nil || actor.Role != RoleSupport || actor.SubjectID == "" ||
		actor.TenantID == "" || actor.TenantID != order.TenantID || strings.TrimSpace(grantID) == "" {
		return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingAccessDenied
	}
	grant, err := scanProfessionalTrackingSupportAccess(tx.QueryRow(ctx, professionalTrackingSupportAccessSelect+`
		WHERE id=$1 AND tenant_id=$2 AND order_id=$3 AND assignment_id=$4
		  AND support_identity_id=$5 AND revoked_at IS NULL AND expires_at>transaction_timestamp()
		FOR SHARE
	`, strings.TrimSpace(grantID), order.TenantID, order.OrderID, order.AssignmentID, actor.SubjectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return ProfessionalTrackingSupportAccess{}, ErrProfessionalTrackingSupportGrantNotFound
	}
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	if err = authorizeProfessionalTrackingSupportAgentTx(ctx, tx, actor.TenantID, actor.SubjectID); err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	return grant, nil
}

const professionalTrackingSupportAccessSelect = `
	SELECT id,tenant_id,order_id,assignment_id,support_identity_id,granted_by_identity_id,
		reason_code,expires_at,created_at,revoked_at,revoked_by_identity_id,
		COALESCE(revoke_reason_code,''),idempotency_key_hash,request_fingerprint
	FROM professional_tracking_support_access
`

type professionalTrackingSupportAccessScanner interface {
	Scan(...any) error
}

func scanProfessionalTrackingSupportAccess(row professionalTrackingSupportAccessScanner) (ProfessionalTrackingSupportAccess, error) {
	var grant ProfessionalTrackingSupportAccess
	var revokedAt pgtype.Timestamptz
	var revokedBy pgtype.Text
	err := row.Scan(
		&grant.ID, &grant.TenantID, &grant.OrderID, &grant.AssignmentID,
		&grant.SupportIdentityID, &grant.GrantedByIdentityID, &grant.ReasonCode,
		&grant.ExpiresAt, &grant.CreatedAt, &revokedAt, &revokedBy,
		&grant.RevokeReasonCode, &grant.IdempotencyKeyHash, &grant.RequestFingerprint,
	)
	if err != nil {
		return ProfessionalTrackingSupportAccess{}, err
	}
	if revokedAt.Valid {
		value := revokedAt.Time.UTC()
		grant.RevokedAt = &value
	}
	if revokedBy.Valid {
		value := revokedBy.String
		grant.RevokedByIdentityID = &value
	}
	return grant, nil
}

func authorizeProfessionalTrackingSupportAgentTx(ctx context.Context, tx pgx.Tx, tenantID, identityID string) error {
	var authorized string
	err := tx.QueryRow(ctx, `
		SELECT a.identity_id
		FROM support_agents a
		JOIN identity_memberships membership
		  ON membership.tenant_id=a.tenant_id
		 AND membership.identity_id=a.identity_id
		 AND membership.role='support'
		 AND membership.status='active'
		JOIN support_agent_action_grants grant_row
		  ON grant_row.tenant_id=a.tenant_id
		 AND grant_row.identity_id=a.identity_id
		 AND grant_row.action='support:case:read'
		 AND grant_row.revoked_at IS NULL
		WHERE a.tenant_id=$1 AND a.identity_id=$2 AND a.active=true
		FOR SHARE OF a,membership,grant_row
	`, tenantID, identityID).Scan(&authorized)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProfessionalTrackingAccessDenied
	}
	return err
}

func insertProfessionalTrackingAccessAuditTx(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
	order ProfessionalTrackingOrderContext,
	action, outcome, reasonCode, consentID, supportGrantID string,
) error {
	id, err := newID()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO professional_tracking_access_audit
			(id,tenant_id,order_id,assignment_id,actor_identity_id,actor_role,action,outcome,
			 reason_code,consent_id,support_access_grant_id)
		VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,NULLIF($9,''),NULLIF($10,''),NULLIF($11,''))
	`, id, order.TenantID, order.OrderID, order.AssignmentID, actor.SubjectID, string(actor.Role),
		action, outcome, reasonCode, consentID, supportGrantID)
	return err
}
