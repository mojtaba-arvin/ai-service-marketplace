package marketplace

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

type OrderLifecycleState string

const (
	OrderLifecycleDraft                OrderLifecycleState = "DRAFT"
	OrderLifecycleRequested            OrderLifecycleState = "REQUESTED"
	OrderLifecycleMatching             OrderLifecycleState = "MATCHING"
	OrderLifecycleOffered              OrderLifecycleState = "OFFERED"
	OrderLifecycleAccepted             OrderLifecycleState = "ACCEPTED"
	OrderLifecycleEnRoute              OrderLifecycleState = "EN_ROUTE"
	OrderLifecycleArrived              OrderLifecycleState = "ARRIVED"
	OrderLifecycleInProgress           OrderLifecycleState = "IN_PROGRESS"
	OrderLifecycleVariationPending     OrderLifecycleState = "VARIATION_PENDING"
	OrderLifecycleCompletedByPro       OrderLifecycleState = "COMPLETED_BY_PRO"
	OrderLifecycleConfirmed            OrderLifecycleState = "CONFIRMED"
	OrderLifecycleAutoConfirmed        OrderLifecycleState = "AUTO_CONFIRMED"
	OrderLifecycleSettled              OrderLifecycleState = "SETTLED"
	OrderLifecycleDisputed             OrderLifecycleState = "DISPUTED"
	OrderLifecycleResolved             OrderLifecycleState = "RESOLVED"
	OrderLifecycleCancelledCustomer    OrderLifecycleState = "CANCELLED_CUSTOMER"
	OrderLifecycleCancelledProfessional OrderLifecycleState = "CANCELLED_PROFESSIONAL"
	OrderLifecycleCancelledOperator    OrderLifecycleState = "CANCELLED_OPERATOR"
	OrderLifecycleCancelledSystem      OrderLifecycleState = "CANCELLED_SYSTEM"
)

var (
	ErrInvalidOrderLifecycleTransition = errors.New("invalid order lifecycle transition")
	ErrStaleOrderLifecycleTransition   = errors.New("stale order lifecycle transition")
	orderLifecycleReasonPattern        = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)
)

type orderLifecycleEdge struct {
	from OrderLifecycleState
	to   OrderLifecycleState
	role Role
}

var orderLifecycleEdges = []orderLifecycleEdge{
	{OrderLifecycleDraft, OrderLifecycleRequested, RoleCustomer},
	{OrderLifecycleRequested, OrderLifecycleMatching, RoleOperator},
	{OrderLifecycleRequested, OrderLifecycleMatching, Role("system")},
	{OrderLifecycleMatching, OrderLifecycleOffered, RoleOperator},
	{OrderLifecycleOffered, OrderLifecycleMatching, RoleOperator},
	{OrderLifecycleMatching, OrderLifecycleOffered, Role("system")},
	{OrderLifecycleOffered, OrderLifecycleMatching, Role("system")},
	{OrderLifecycleOffered, OrderLifecycleAccepted, RoleProfessional},
	{OrderLifecycleOffered, OrderLifecycleAccepted, Role("system")},
	{OrderLifecycleAccepted, OrderLifecycleMatching, RoleOperator},
	{OrderLifecycleAccepted, OrderLifecycleMatching, Role("system")},
	{OrderLifecycleAccepted, OrderLifecycleEnRoute, RoleProfessional},
	{OrderLifecycleAccepted, OrderLifecycleInProgress, RoleProfessional},
	{OrderLifecycleEnRoute, OrderLifecycleArrived, RoleProfessional},
	{OrderLifecycleArrived, OrderLifecycleInProgress, RoleProfessional},
	{OrderLifecycleAccepted, OrderLifecycleVariationPending, RoleProfessional},
	{OrderLifecycleInProgress, OrderLifecycleVariationPending, RoleProfessional},
	{OrderLifecycleVariationPending, OrderLifecycleAccepted, RoleCustomer},
	{OrderLifecycleVariationPending, OrderLifecycleInProgress, RoleCustomer},
	{OrderLifecycleInProgress, OrderLifecycleCompletedByPro, RoleProfessional},
	{OrderLifecycleCompletedByPro, OrderLifecycleConfirmed, RoleCustomer},
	{OrderLifecycleCompletedByPro, OrderLifecycleAutoConfirmed, Role("system")},
	{OrderLifecycleConfirmed, OrderLifecycleSettled, RoleOperator},
	{OrderLifecycleConfirmed, OrderLifecycleSettled, Role("system")},
	{OrderLifecycleAutoConfirmed, OrderLifecycleSettled, RoleOperator},
	{OrderLifecycleAutoConfirmed, OrderLifecycleSettled, Role("system")},
	{OrderLifecycleDisputed, OrderLifecycleResolved, RoleOperator},
	{OrderLifecycleDisputed, OrderLifecycleResolved, Role("system")},
}

var orderLifecycleDisputableStates = []OrderLifecycleState{
	OrderLifecycleAccepted, OrderLifecycleEnRoute, OrderLifecycleArrived,
	OrderLifecycleInProgress, OrderLifecycleVariationPending,
	OrderLifecycleCompletedByPro, OrderLifecycleConfirmed,
	OrderLifecycleAutoConfirmed, OrderLifecycleSettled,
}

var orderLifecycleCancellableStates = []OrderLifecycleState{
	OrderLifecycleDraft, OrderLifecycleRequested, OrderLifecycleMatching, OrderLifecycleOffered,
	OrderLifecycleAccepted, OrderLifecycleEnRoute, OrderLifecycleArrived,
	OrderLifecycleInProgress, OrderLifecycleVariationPending,
}

func canTransitionOrderLifecycle(from, to OrderLifecycleState, role Role) bool {
	for _, edge := range orderLifecycleEdges {
		if edge.from == from && edge.to == to && edge.role == role {
			return true
		}
	}
	for _, state := range orderLifecycleCancellableStates {
		if state != from {
			continue
		}
		switch {
		case to == OrderLifecycleCancelledCustomer && role == RoleCustomer:
			return true
		case to == OrderLifecycleCancelledProfessional && role == RoleProfessional:
			return true
		case to == OrderLifecycleCancelledOperator && role == RoleOperator:
			return true
		case to == OrderLifecycleCancelledSystem && role == Role("system"):
			return true
		}
	}
	if to == OrderLifecycleDisputed && (role == RoleCustomer || role == RoleOperator || role == Role("system")) {
		for _, state := range orderLifecycleDisputableStates {
			if from == state { return true }
		}
	}
	return false
}

// recordOrderLifecycleTransitionTx is the only application write path for the
// internal lifecycle column. It locks the order, validates tenant/state/role,
// and appends the audit row in the same transaction. The owning command
// keeps its existing domain/outbox event in that transaction; this helper does
// not add a new public event or mutate the public status.
func setOrderLifecycleAuditContext(ctx context.Context, tx pgx.Tx, tenantID string, actor Actor, reasonCode string) error {
	settings := []struct{ key, value string }{
		{"app.order_lifecycle_transition", "enabled"},
		{"app.order_lifecycle_tenant_id", tenantID},
		{"app.order_lifecycle_actor_id", actor.SubjectID},
		{"app.order_lifecycle_actor_role", string(actor.Role)},
		{"app.order_lifecycle_reason", reasonCode},
	}
	for _, setting := range settings {
		if _, err := tx.Exec(ctx, "SELECT set_config($1,$2,true)", setting.key, setting.value); err != nil {
			return err
		}
	}
	return nil
}

// recordOrderLifecycleTransitionTx is the only application write path for the
// internal lifecycle column. It locks the order, validates tenant/state/role,
// and appends the audit row in the same transaction. It never mutates the
// public status or emits an outbox event.
func recordOrderLifecycleTransitionTx(
	ctx context.Context,
	tx pgx.Tx,
	actor Actor,
	orderID string,
	expectedFrom OrderLifecycleState,
	target OrderLifecycleState,
	reasonCode string,
) error {
	if tx == nil || strings.TrimSpace(orderID) == "" ||
		strings.TrimSpace(actor.TenantID) == "" ||
		(actor.SubjectID == "" && actor.Role != Role("system")) ||
		(actor.Role != RoleCustomer && actor.Role != RoleProfessional &&
			actor.Role != RoleOperator && actor.Role != RoleSupport && actor.Role != Role("system")) ||
		!orderLifecycleReasonPattern.MatchString(reasonCode) {
		return ErrForbidden
	}
	var tenantID, currentValue string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(tenant_id,''),COALESCE(internal_state,'')
		FROM orders WHERE id=$1 FOR UPDATE
	`, orderID).Scan(&tenantID, &currentValue)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOrderNotFound
	}
	if err != nil {
		return err
	}
	if tenantID == "" || tenantID != actor.TenantID {
		return ErrForbidden
	}
	current := OrderLifecycleState(currentValue)
	if current != expectedFrom {
		return ErrStaleOrderLifecycleTransition
	}

	// A new tenant-scoped order is inserted with its legacy-compatible internal
	// projection already set to REQUESTED. Its first audit row is still a
	// distinct initial-creation record with a NULL from_state.
	if target == OrderLifecycleRequested && expectedFrom == OrderLifecycleRequested && actor.Role == RoleCustomer &&
		(currentValue == "" || current == OrderLifecycleRequested) {
		var hasAudit bool
		if err = tx.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM order_lifecycle_audit WHERE tenant_id=$1 AND order_id=$2)
		`, tenantID, orderID).Scan(&hasAudit); err != nil {
			return err
		}
		if hasAudit {
			return ErrStaleOrderLifecycleTransition
		}
		if err = setOrderLifecycleAuditContext(ctx, tx, tenantID, actor, reasonCode); err != nil {
			return err
		}
		if currentValue == "" {
			tag, updateErr := tx.Exec(ctx, `
				UPDATE orders SET internal_state=$2
				WHERE id=$1 AND tenant_id=$3 AND COALESCE(internal_state,'')=''
			`, orderID, string(target), tenantID)
			if updateErr != nil {
				return updateErr
			}
			if tag.RowsAffected() != 1 {
				return ErrStaleOrderLifecycleTransition
			}
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO order_lifecycle_audit(
				tenant_id,order_id,from_state,to_state,actor_identity_id,actor_role,reason_code
			) VALUES($1,$2,NULL,$3,NULLIF($4,''),$5,$6)
		`, tenantID, orderID, string(target), actor.SubjectID, string(actor.Role), reasonCode)
		return err
	}

	if current == target {
		return ErrStaleOrderLifecycleTransition
	}
	if !canTransitionOrderLifecycle(expectedFrom, target, actor.Role) {
		return ErrInvalidOrderLifecycleTransition
	}
	if currentValue == "" {
		return ErrInvalidOrderLifecycleTransition
	}
	if err = setOrderLifecycleAuditContext(ctx, tx, tenantID, actor, reasonCode); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE orders SET internal_state=$2
		WHERE id=$1 AND tenant_id=$3 AND COALESCE(internal_state,'')=$4
	`, orderID, string(target), tenantID, currentValue)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrStaleOrderLifecycleTransition
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO order_lifecycle_audit(
			tenant_id,order_id,from_state,to_state,actor_identity_id,actor_role,reason_code
		) VALUES($1,$2,NULLIF($3,''),$4,NULLIF($5,''),$6,$7)
	`, tenantID, orderID, currentValue, string(target), actor.SubjectID, string(actor.Role), reasonCode)
	return err
}

func resumeOrderLifecycleAfterVariationTx(ctx context.Context, tx pgx.Tx, actor Actor, orderID, reasonCode string) error {
	var previous string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(from_state,'')
		FROM order_lifecycle_audit
		WHERE tenant_id=$1 AND order_id=$2 AND to_state='VARIATION_PENDING'
		ORDER BY id DESC LIMIT 1
	`, actor.TenantID, orderID).Scan(&previous)
	if errors.Is(err, pgx.ErrNoRows) || previous == "" {
		return ErrInvalidOrderLifecycleTransition
	}
	return recordOrderLifecycleTransitionTx(ctx, tx, actor, orderID, OrderLifecycleVariationPending, OrderLifecycleState(previous), reasonCode)
}
