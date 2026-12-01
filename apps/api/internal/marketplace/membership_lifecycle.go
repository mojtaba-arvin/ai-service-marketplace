package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const ActionIdentityMembershipManage = "identity:membership:manage"

var (
	ErrMembershipNotFound = errors.New("identity membership not found")
	ErrMembershipVersionConflict = errors.New("identity membership version conflict")
	ErrMembershipIdempotencyConflict = errors.New("identity membership idempotency key payload conflict")
	ErrMembershipStateConflict = errors.New("identity membership state conflict")
	ErrLastActiveOperator = errors.New("cannot suspend, revoke or demote the last active tenant operator")
	ErrMembershipOperatorRoleProtected = errors.New("tenant membership managers cannot grant or reactivate operator membership")
	ErrMembershipSelfTarget = errors.New("membership managers cannot target their own identity")
	ErrMembershipTargetNotFound = errors.New("target phone identity not found")
)

type IdentityMembershipRecord struct {
	ID string `json:"id"`
	IdentityID string `json:"identity_id"`
	TenantID string `json:"tenant_id"`
	Role Role `json:"role"`
	Status string `json:"status"`
	Version int64 `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	SuspendedAt *time.Time `json:"suspended_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedByIdentityID *string `json:"created_by_identity_id,omitempty"`
	UpdatedByIdentityID *string `json:"updated_by_identity_id,omitempty"`
}

type membershipCommandRequest struct {
	Action string `json:"action"`
	MembershipID string `json:"membership_id,omitempty"`
	TargetIdentityID string `json:"target_identity_id"`
	TargetRole Role `json:"target_role"`
	ExpectedVersion int64 `json:"expected_version"`
	TargetExpectedVersion int64 `json:"target_expected_version"`
	Reason string `json:"reason"`
}

const identityMembershipSelect = "SELECT id,identity_id,tenant_id,role,status,version,created_at,updated_at,suspended_at,revoked_at,created_by_identity_id,updated_by_identity_id FROM identity_memberships "

func scanIdentityMembership(row pgx.Row) (IdentityMembershipRecord, error) {
	var membership IdentityMembershipRecord
	err := row.Scan(
		&membership.ID, &membership.IdentityID, &membership.TenantID, &membership.Role,
		&membership.Status, &membership.Version, &membership.CreatedAt, &membership.UpdatedAt,
		&membership.SuspendedAt, &membership.RevokedAt,
		&membership.CreatedByIdentityID, &membership.UpdatedByIdentityID,
	)
	return membership, err
}

func readMembershipByIDTx(ctx context.Context, tx pgx.Tx, tenantID, membershipID string, lock bool) (IdentityMembershipRecord, error) {
	query := identityMembershipSelect + "WHERE tenant_id=$1 AND id=$2"
	if lock {
		query += " FOR UPDATE"
	}
	return scanIdentityMembership(tx.QueryRow(ctx, query, tenantID, membershipID))
}

func readMembershipByIdentityRoleTx(ctx context.Context, tx pgx.Tx, tenantID, identityID string, role Role) (IdentityMembershipRecord, error) {
	return scanIdentityMembership(tx.QueryRow(ctx, identityMembershipSelect+"WHERE tenant_id=$1 AND identity_id=$2 AND role=$3 FOR UPDATE", tenantID, identityID, string(role)))
}

func membershipRequestHash(request membershipCommandRequest) (string, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func validateMembershipCommand(actor Actor, idempotencyKey, reason string, expectedVersion int64) error {
	if actor.Role != RoleOperator || strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" {
		return ErrForbidden
	}
	if len(strings.TrimSpace(idempotencyKey)) < 1 || len(strings.TrimSpace(idempotencyKey)) > 200 ||
		len(strings.TrimSpace(reason)) < 1 || len(strings.TrimSpace(reason)) > 500 || expectedVersion < 0 {
		return ErrForbidden
	}
	return nil
}

func validateMembershipTargetRole(role Role) error {
	switch role {
	case RoleCustomer, RoleProfessional, RoleSupport:
		return nil
	case RoleOperator:
		return ErrMembershipOperatorRoleProtected
	default:
		return ErrForbidden
	}
}

func authorizeMembershipManagerTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if actor.Role != RoleOperator {
		return ErrForbidden
	}
	return authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: actor.TenantID}, ActionIdentityMembershipManage)
}

func requireActiveMembershipTx(ctx context.Context, tx pgx.Tx, actor Actor) error {
	if strings.TrimSpace(actor.SubjectID) == "" || strings.TrimSpace(actor.TenantID) == "" || actor.Role == "" {
		return ErrForbidden
	}
	var membershipID string
	err := tx.QueryRow(ctx,
		"SELECT id FROM identity_memberships WHERE identity_id=$1 AND tenant_id=$2 AND role=$3 AND status='active' FOR SHARE",
		actor.SubjectID, actor.TenantID, string(actor.Role),
	).Scan(&membershipID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func authorizeActorTx(ctx context.Context, tx pgx.Tx, actor Actor, resource Resource, action Action) error {
	if actor.Role == RoleOperator {
		return authorizeOperatorTx(ctx, tx, actor, resource, action)
	}
	if err := requireActiveMembershipTx(ctx, tx, actor); err != nil {
		return err
	}
	return Authorize(actor, resource, action)
}

func lockTenantMembershipLifecycleTx(ctx context.Context, tx pgx.Tx, tenantID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", tenantID)
	return err
}

func ensureMembershipTargetIdentityTx(ctx context.Context, tx pgx.Tx, identityID string) error {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM phone_identities WHERE id=$1)", identityID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrMembershipTargetNotFound
	}
	return nil
}

func activeOperatorCountTx(ctx context.Context, tx pgx.Tx, tenantID string) (int, error) {
	var count int
	err := tx.QueryRow(ctx, "SELECT count(*) FROM identity_memberships WHERE tenant_id=$1 AND role='operator' AND status='active'", tenantID).Scan(&count)
	return count, err
}

func ensureNotLastActiveOperatorTx(ctx context.Context, tx pgx.Tx, tenantID string, membership IdentityMembershipRecord) error {
	if membership.Role != RoleOperator || membership.Status != "active" {
		return nil
	}
	count, err := activeOperatorCountTx(ctx, tx, tenantID)
	if err != nil {
		return err
	}
	if count <= 1 {
		return ErrLastActiveOperator
	}
	return nil
}

func membershipCommandReplayTx(ctx context.Context, tx pgx.Tx, actor Actor, idempotencyKey, requestHash string) (IdentityMembershipRecord, bool, error) {
	var commandID, targetMembershipID, storedHash string
	err := tx.QueryRow(ctx,
		"SELECT id,target_membership_id,request_sha256 FROM identity_membership_commands WHERE tenant_id=$1 AND actor_identity_id=$2 AND idempotency_key=$3 FOR SHARE",
		actor.TenantID, actor.SubjectID, idempotencyKey,
	).Scan(&commandID, &targetMembershipID, &storedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return IdentityMembershipRecord{}, false, nil
	}
	if err != nil {
		return IdentityMembershipRecord{}, false, err
	}
	if storedHash != requestHash {
		return IdentityMembershipRecord{}, false, ErrMembershipIdempotencyConflict
	}
	var afterState []byte
	if err = tx.QueryRow(ctx,
		"SELECT after_state FROM identity_membership_events WHERE command_id=$1 AND membership_id=$2 ORDER BY created_at DESC,id DESC LIMIT 1",
		commandID, targetMembershipID,
	).Scan(&afterState); err != nil {
		return IdentityMembershipRecord{}, false, fmt.Errorf("membership command result event missing: %w", err)
	}
	var membership IdentityMembershipRecord
	if err = json.Unmarshal(afterState, &membership); err != nil {
		return IdentityMembershipRecord{}, false, err
	}
	return membership, true, nil
}

func insertMembershipCommandTx(ctx context.Context, tx pgx.Tx, actor Actor, idempotencyKey, requestHash, action, targetIdentityID string, targetRole Role, targetMembershipID string, expectedVersion, targetExpectedVersion int64, reason string) (string, IdentityMembershipRecord, bool, error) {
	if replay, ok, err := membershipCommandReplayTx(ctx, tx, actor, idempotencyKey, requestHash); err != nil || ok {
		return "", replay, ok, err
	}
	commandID, err := newID()
	if err != nil {
		return "", IdentityMembershipRecord{}, false, err
	}
	tag, err := tx.Exec(ctx,
		"INSERT INTO identity_membership_commands(id,tenant_id,actor_identity_id,idempotency_key,request_sha256,action,target_identity_id,target_role,target_membership_id,expected_version,target_expected_version,reason) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (tenant_id,actor_identity_id,idempotency_key) DO NOTHING",
		commandID, actor.TenantID, actor.SubjectID, idempotencyKey, requestHash, action,
		targetIdentityID, string(targetRole), targetMembershipID, expectedVersion, targetExpectedVersion, reason,
	)
	if err != nil {
		return "", IdentityMembershipRecord{}, false, err
	}
	if tag.RowsAffected() == 0 {
		replay, ok, replayErr := membershipCommandReplayTx(ctx, tx, actor, idempotencyKey, requestHash)
		return "", replay, ok, replayErr
	}
	return commandID, IdentityMembershipRecord{}, false, nil
}

func setMembershipCommandContextTx(ctx context.Context, tx pgx.Tx, actor Actor, commandID, action, reason string) error {
	_, err := tx.Exec(ctx,
		"SELECT set_config('app.identity_membership_actor_id',$1,true), set_config('app.identity_membership_command_id',$2,true), set_config('app.identity_membership_action',$3,true), set_config('app.identity_membership_reason',$4,true)",
		actor.SubjectID, commandID, action, reason,
	)
	return err
}

func insertMembershipEventTx(ctx context.Context, tx pgx.Tx, commandID string, actor Actor, action, reason string, before, after IdentityMembershipRecord) error {
	id, err := newID()
	if err != nil {
		return err
	}
	beforeState, err := json.Marshal(before)
	if err != nil {
		return err
	}
	afterState, err := json.Marshal(after)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		"INSERT INTO identity_membership_events(id,command_id,membership_id,identity_id,tenant_id,actor_kind,actor_identity_id,action,reason,before_state,after_state,before_version,after_version) VALUES($1,$2,$3,$4,$5,'operator',$6,$7,$8,$9::jsonb,$10::jsonb,$11,$12)",
		id, commandID, after.ID, after.IdentityID, after.TenantID, actor.SubjectID, action, reason,
		string(beforeState), string(afterState), before.Version, after.Version,
	)
	return err
}

func membershipUpdatedAt(previous time.Time) time.Time {
	now := time.Now().UTC()
	if !now.After(previous) {
		return previous.Add(time.Microsecond)
	}
	return now
}

func updateMembershipStateTx(ctx context.Context, tx pgx.Tx, commandID string, actor Actor, action, reason string, before, after IdentityMembershipRecord) error {
	if err := insertMembershipEventTx(ctx, tx, commandID, actor, action, reason, before, after); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx,
		"UPDATE identity_memberships SET status=$2,version=$3,updated_at=$4,suspended_at=$5,revoked_at=$6,updated_by_identity_id=$7 WHERE id=$1 AND tenant_id=$8 AND version=$9",
		before.ID, after.Status, after.Version, after.UpdatedAt, after.SuspendedAt, after.RevokedAt,
		actor.SubjectID, before.TenantID, before.Version,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrMembershipVersionConflict
	}
	return nil
}

func (s *Store) ListIdentityMemberships(ctx context.Context, actor Actor) ([]IdentityMembershipRecord, error) {
	if s == nil || s.DB == nil {
		return nil, errors.New("database unavailable")
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipManagerTx(ctx, tx, actor); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, identityMembershipSelect+"WHERE tenant_id=$1 ORDER BY role,identity_id,id", actor.TenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var memberships []IdentityMembershipRecord
	for rows.Next() {
		var item IdentityMembershipRecord
		if err = rows.Scan(
			&item.ID, &item.IdentityID, &item.TenantID, &item.Role, &item.Status, &item.Version,
			&item.CreatedAt, &item.UpdatedAt, &item.SuspendedAt, &item.RevokedAt,
			&item.CreatedByIdentityID, &item.UpdatedByIdentityID,
		); err != nil {
			return nil, err
		}
		memberships = append(memberships, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return memberships, nil
}

func (s *Store) GrantIdentityMembership(ctx context.Context, actor Actor, targetIdentityID string, targetRole Role, expectedVersion int64, idempotencyKey, reason string) (IdentityMembershipRecord, error) {
	targetIdentityID = strings.TrimSpace(targetIdentityID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	reason = strings.TrimSpace(reason)
	if err := validateMembershipCommand(actor, idempotencyKey, reason, expectedVersion); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if targetIdentityID == "" {
		return IdentityMembershipRecord{}, ErrMembershipTargetNotFound
	}
	if targetIdentityID == actor.SubjectID {
		return IdentityMembershipRecord{}, ErrMembershipSelfTarget
	}
	if err := validateMembershipTargetRole(targetRole); err != nil {
		return IdentityMembershipRecord{}, err
	}
	request := membershipCommandRequest{Action: "grant", TargetIdentityID: targetIdentityID, TargetRole: targetRole, ExpectedVersion: expectedVersion, Reason: reason}
	requestHash, err := membershipRequestHash(request)
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipManagerTx(ctx, tx, actor); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if err = lockTenantMembershipLifecycleTx(ctx, tx, actor.TenantID); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if replay, ok, replayErr := membershipCommandReplayTx(ctx, tx, actor, idempotencyKey, requestHash); replayErr != nil || ok {
		if replayErr != nil {
			return IdentityMembershipRecord{}, replayErr
		}
		if err = tx.Commit(ctx); err != nil {
			return IdentityMembershipRecord{}, err
		}
		return replay, nil
	}
	if err = ensureMembershipTargetIdentityTx(ctx, tx, targetIdentityID); err != nil {
		return IdentityMembershipRecord{}, err
	}
	current, lookupErr := readMembershipByIdentityRoleTx(ctx, tx, actor.TenantID, targetIdentityID, targetRole)
	exists := lookupErr == nil
	if lookupErr != nil && !errors.Is(lookupErr, pgx.ErrNoRows) {
		return IdentityMembershipRecord{}, lookupErr
	}
	if exists {
		if current.Version != expectedVersion {
			return IdentityMembershipRecord{}, ErrMembershipVersionConflict
		}
		if current.Status != "revoked" {
			return IdentityMembershipRecord{}, ErrMembershipStateConflict
		}
	} else if expectedVersion != 0 {
		return IdentityMembershipRecord{}, ErrMembershipVersionConflict
	}
	targetMembershipID := current.ID
	if !exists {
		targetMembershipID, err = newID()
		if err != nil {
			return IdentityMembershipRecord{}, err
		}
	}
	commandID, replay, replayed, err := insertMembershipCommandTx(ctx, tx, actor, idempotencyKey, requestHash, "grant", targetIdentityID, targetRole, targetMembershipID, expectedVersion, 0, reason)
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	if replayed {
		if err = tx.Commit(ctx); err != nil {
			return IdentityMembershipRecord{}, err
		}
		return replay, nil
	}
	if err = setMembershipCommandContextTx(ctx, tx, actor, commandID, "grant", reason); err != nil {
		return IdentityMembershipRecord{}, err
	}
	now := time.Now().UTC()
	if exists {
		next := current
		next.Status = "active"
		next.Version++
		next.UpdatedAt = membershipUpdatedAt(current.UpdatedAt)
		next.SuspendedAt = nil
		next.RevokedAt = nil
		next.UpdatedByIdentityID = &actor.SubjectID
		if err = updateMembershipStateTx(ctx, tx, commandID, actor, "grant", reason, current, next); err != nil {
			return IdentityMembershipRecord{}, err
		}
		current = next
	} else {
		_, err = tx.Exec(ctx,
			"INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status,version,created_at,updated_at,created_by_identity_id,updated_by_identity_id) VALUES($1,$2,$3,$4,'active',1,$5,$5,$6,$6)",
			targetMembershipID, targetIdentityID, actor.TenantID, string(targetRole), now, actor.SubjectID,
		)
		if err != nil {
			return IdentityMembershipRecord{}, err
		}
		current, err = readMembershipByIDTx(ctx, tx, actor.TenantID, targetMembershipID, false)
		if err != nil {
			return IdentityMembershipRecord{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return IdentityMembershipRecord{}, err
	}
	return current, nil
}

func (s *Store) transitionIdentityMembership(ctx context.Context, actor Actor, membershipID, action string, expectedVersion int64, idempotencyKey, reason string) (IdentityMembershipRecord, error) {
	membershipID = strings.TrimSpace(membershipID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	reason = strings.TrimSpace(reason)
	if err := validateMembershipCommand(actor, idempotencyKey, reason, expectedVersion); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if membershipID == "" || membershipID == actor.SubjectID {
		return IdentityMembershipRecord{}, ErrMembershipNotFound
	}
	request := membershipCommandRequest{Action: action, MembershipID: membershipID, ExpectedVersion: expectedVersion, Reason: reason}
	requestHash, err := membershipRequestHash(request)
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipManagerTx(ctx, tx, actor); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if err = lockTenantMembershipLifecycleTx(ctx, tx, actor.TenantID); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if replay, ok, replayErr := membershipCommandReplayTx(ctx, tx, actor, idempotencyKey, requestHash); replayErr != nil || ok {
		if replayErr != nil {
			return IdentityMembershipRecord{}, replayErr
		}
		if err = tx.Commit(ctx); err != nil {
			return IdentityMembershipRecord{}, err
		}
		return replay, nil
	}
	current, err := readMembershipByIDTx(ctx, tx, actor.TenantID, membershipID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return IdentityMembershipRecord{}, ErrMembershipNotFound
	}
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	if current.IdentityID == actor.SubjectID {
		return IdentityMembershipRecord{}, ErrMembershipSelfTarget
	}
	if current.Version != expectedVersion {
		return IdentityMembershipRecord{}, ErrMembershipVersionConflict
	}
	if action == "reactivate" && current.Role == RoleOperator {
		return IdentityMembershipRecord{}, ErrMembershipOperatorRoleProtected
	}
	if action == "suspend" && current.Status != "active" {
		return IdentityMembershipRecord{}, ErrMembershipStateConflict
	}
	if action == "reactivate" && current.Status != "suspended" {
		return IdentityMembershipRecord{}, ErrMembershipStateConflict
	}
	if action == "revoke" && current.Status != "active" && current.Status != "suspended" {
		return IdentityMembershipRecord{}, ErrMembershipStateConflict
	}
	if (action == "suspend" || action == "revoke") && current.Status == "active" {
		if err = ensureNotLastActiveOperatorTx(ctx, tx, actor.TenantID, current); err != nil {
			return IdentityMembershipRecord{}, err
		}
	}
	commandID, replay, replayed, err := insertMembershipCommandTx(ctx, tx, actor, idempotencyKey, requestHash, action, current.IdentityID, current.Role, current.ID, expectedVersion, 0, reason)
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	if replayed {
		if err = tx.Commit(ctx); err != nil {
			return IdentityMembershipRecord{}, err
		}
		return replay, nil
	}
	if err = setMembershipCommandContextTx(ctx, tx, actor, commandID, action, reason); err != nil {
		return IdentityMembershipRecord{}, err
	}
	next := current
	next.Version++
	next.UpdatedAt = membershipUpdatedAt(current.UpdatedAt)
	next.UpdatedByIdentityID = &actor.SubjectID
	now := time.Now().UTC()
	switch action {
	case "suspend":
		next.Status = "suspended"
		next.SuspendedAt = &now
		next.RevokedAt = nil
	case "reactivate":
		next.Status = "active"
		next.SuspendedAt = nil
		next.RevokedAt = nil
	case "revoke":
		next.Status = "revoked"
		next.SuspendedAt = nil
		next.RevokedAt = &now
	default:
		return IdentityMembershipRecord{}, ErrForbidden
	}
	if err = updateMembershipStateTx(ctx, tx, commandID, actor, action, reason, current, next); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return IdentityMembershipRecord{}, err
	}
	return next, nil
}

func (s *Store) SuspendIdentityMembership(ctx context.Context, actor Actor, membershipID string, expectedVersion int64, idempotencyKey, reason string) (IdentityMembershipRecord, error) {
	return s.transitionIdentityMembership(ctx, actor, membershipID, "suspend", expectedVersion, idempotencyKey, reason)
}

func (s *Store) ReactivateIdentityMembership(ctx context.Context, actor Actor, membershipID string, expectedVersion int64, idempotencyKey, reason string) (IdentityMembershipRecord, error) {
	return s.transitionIdentityMembership(ctx, actor, membershipID, "reactivate", expectedVersion, idempotencyKey, reason)
}

func (s *Store) RevokeIdentityMembership(ctx context.Context, actor Actor, membershipID string, expectedVersion int64, idempotencyKey, reason string) (IdentityMembershipRecord, error) {
	return s.transitionIdentityMembership(ctx, actor, membershipID, "revoke", expectedVersion, idempotencyKey, reason)
}

func (s *Store) ChangeIdentityMembershipRole(ctx context.Context, actor Actor, membershipID string, targetRole Role, expectedVersion, targetExpectedVersion int64, idempotencyKey, reason string) (IdentityMembershipRecord, error) {
	membershipID = strings.TrimSpace(membershipID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	reason = strings.TrimSpace(reason)
	if err := validateMembershipCommand(actor, idempotencyKey, reason, expectedVersion); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if err := validateMembershipTargetRole(targetRole); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if membershipID == "" || targetExpectedVersion < 0 {
		return IdentityMembershipRecord{}, ErrForbidden
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	defer tx.Rollback(ctx)
	if err = authorizeMembershipManagerTx(ctx, tx, actor); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if err = lockTenantMembershipLifecycleTx(ctx, tx, actor.TenantID); err != nil {
		return IdentityMembershipRecord{}, err
	}
	source, err := readMembershipByIDTx(ctx, tx, actor.TenantID, membershipID, true)
	if errors.Is(err, pgx.ErrNoRows) {
		return IdentityMembershipRecord{}, ErrMembershipNotFound
	}
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	if source.IdentityID == actor.SubjectID {
		return IdentityMembershipRecord{}, ErrMembershipSelfTarget
	}
	if source.Version != expectedVersion || source.Status != "active" || source.Role == targetRole {
		return IdentityMembershipRecord{}, ErrMembershipVersionConflict
	}
	if err = ensureNotLastActiveOperatorTx(ctx, tx, actor.TenantID, source); err != nil {
		return IdentityMembershipRecord{}, err
	}
	request := membershipCommandRequest{Action: "change_role", MembershipID: membershipID, TargetIdentityID: source.IdentityID, TargetRole: targetRole, ExpectedVersion: expectedVersion, TargetExpectedVersion: targetExpectedVersion, Reason: reason}
	requestHash, err := membershipRequestHash(request)
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	if replay, ok, replayErr := membershipCommandReplayTx(ctx, tx, actor, idempotencyKey, requestHash); replayErr != nil || ok {
		if replayErr != nil {
			return IdentityMembershipRecord{}, replayErr
		}
		if err = tx.Commit(ctx); err != nil {
			return IdentityMembershipRecord{}, err
		}
		return replay, nil
	}
	target, targetErr := readMembershipByIdentityRoleTx(ctx, tx, actor.TenantID, source.IdentityID, targetRole)
	targetExists := targetErr == nil
	if targetErr != nil && !errors.Is(targetErr, pgx.ErrNoRows) {
		return IdentityMembershipRecord{}, targetErr
	}
	if targetExists {
		if target.Version != targetExpectedVersion || target.Status == "active" {
			return IdentityMembershipRecord{}, ErrMembershipVersionConflict
		}
	} else if targetExpectedVersion != 0 {
		return IdentityMembershipRecord{}, ErrMembershipVersionConflict
	}
	targetID := target.ID
	if !targetExists {
		targetID, err = newID()
		if err != nil {
			return IdentityMembershipRecord{}, err
		}
	}
	commandID, replay, replayed, err := insertMembershipCommandTx(ctx, tx, actor, idempotencyKey, requestHash, "change_role", source.IdentityID, targetRole, targetID, expectedVersion, targetExpectedVersion, reason)
	if err != nil {
		return IdentityMembershipRecord{}, err
	}
	if replayed {
		if err = tx.Commit(ctx); err != nil {
			return IdentityMembershipRecord{}, err
		}
		return replay, nil
	}
	if err = setMembershipCommandContextTx(ctx, tx, actor, commandID, "change_role", reason); err != nil {
		return IdentityMembershipRecord{}, err
	}
	now := time.Now().UTC()
	sourceNext := source
	sourceNext.Status = "revoked"
	sourceNext.Version++
	sourceNext.UpdatedAt = membershipUpdatedAt(source.UpdatedAt)
	sourceNext.SuspendedAt = nil
	sourceNext.RevokedAt = &now
	sourceNext.UpdatedByIdentityID = &actor.SubjectID
	if err = updateMembershipStateTx(ctx, tx, commandID, actor, "change_role", reason, source, sourceNext); err != nil {
		return IdentityMembershipRecord{}, err
	}
	if targetExists {
		targetNext := target
		targetNext.Status = "active"
		targetNext.Version++
		targetNext.UpdatedAt = membershipUpdatedAt(target.UpdatedAt)
		targetNext.SuspendedAt = nil
		targetNext.RevokedAt = nil
		targetNext.UpdatedByIdentityID = &actor.SubjectID
		if err = updateMembershipStateTx(ctx, tx, commandID, actor, "change_role", reason, target, targetNext); err != nil {
			return IdentityMembershipRecord{}, err
		}
		target = targetNext
	} else {
		_, err = tx.Exec(ctx,
			"INSERT INTO identity_memberships(id,identity_id,tenant_id,role,status,version,created_at,updated_at,created_by_identity_id,updated_by_identity_id) VALUES($1,$2,$3,$4,'active',1,$5,$5,$6,$6)",
			targetID, source.IdentityID, actor.TenantID, string(targetRole), now, actor.SubjectID,
		)
		if err != nil {
			return IdentityMembershipRecord{}, err
		}
		target, err = readMembershipByIDTx(ctx, tx, actor.TenantID, targetID, false)
		if err != nil {
			return IdentityMembershipRecord{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return IdentityMembershipRecord{}, err
	}
	return target, nil
}
