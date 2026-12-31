package marketplace

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
)

// OrderChatScopeResolver is the Orders-owned adapter for Messaging's
// transaction-bound scope port. The caller supplies only an authenticated
// identity and server-selected tenant; participant role and eligibility are
// derived from persisted Orders state.
type OrderChatScopeResolver struct{}

func (OrderChatScopeResolver) ResolveOrderChatScope(ctx context.Context, tx pgx.Tx, principal chat.Principal, orderID string) (chat.OrderChatScope, error) {
	if tx == nil || principal.TenantID == "" || principal.IdentityID == "" || orderID == "" {
		return chat.OrderChatScope{}, ErrForbidden
	}

	var scope chat.OrderChatScope
	var state string
	var auditVersion string
	err := tx.QueryRow(ctx, `
		SELECT o.tenant_id, o.id, o.customer_id, p.identity_id,
		       o.internal_state,
		       COALESCE((
		           SELECT max(a.id)::text
		           FROM order_lifecycle_audit a
		           WHERE a.tenant_id = o.tenant_id AND a.order_id = o.id
		       ), '')
		FROM orders o
		JOIN provider_profiles p
		  ON p.id = o.assigned_provider_id AND p.tenant_id = o.tenant_id
		WHERE o.id = $1 AND o.tenant_id = $2
		FOR SHARE OF o, p
	`, orderID, principal.TenantID).Scan(
		&scope.TenantID,
		&scope.OrderID,
		&scope.CustomerIdentityID,
		&scope.ProfessionalIdentityID,
		&state,
		&auditVersion,
	)
	if err != nil {
		return chat.OrderChatScope{}, ErrForbidden
	}
	if scope.TenantID != principal.TenantID || scope.OrderID != orderID ||
		scope.CustomerIdentityID == "" || scope.ProfessionalIdentityID == "" ||
		auditVersion == "" {
		return chat.OrderChatScope{}, ErrForbidden
	}

	isCustomer := principal.IdentityID == scope.CustomerIdentityID
	isProfessional := principal.IdentityID == scope.ProfessionalIdentityID
	if isCustomer == isProfessional {
		return chat.OrderChatScope{}, ErrForbidden
	}
	if isCustomer {
		scope.ActorRole = string(RoleCustomer)
	} else {
		scope.ActorRole = string(RoleProfessional)
	}

	// Lock and revalidate both participant memberships in the same transaction
	// as message persistence/history so revocation serializes with chat access.
	if err := lockActiveOrderChatMembership(ctx, tx, scope.CustomerIdentityID, scope.TenantID, RoleCustomer); err != nil {
		return chat.OrderChatScope{}, ErrForbidden
	}
	if err := lockActiveOrderChatMembership(ctx, tx, scope.ProfessionalIdentityID, scope.TenantID, RoleProfessional); err != nil {
		return chat.OrderChatScope{}, ErrForbidden
	}

	scope.StateVersion = fmt.Sprintf("%s:%s", state, auditVersion)
	scope.CanRead, scope.CanSend = orderChatLifecycleAccess(OrderLifecycleState(state))
	if !scope.CanRead {
		return chat.OrderChatScope{}, ErrForbidden
	}
	return scope, nil
}

func lockActiveOrderChatMembership(ctx context.Context, tx pgx.Tx, identityID, tenantID string, role Role) error {
	var membershipID string
	err := tx.QueryRow(ctx, `
		SELECT id
		FROM identity_memberships
		WHERE identity_id = $1 AND tenant_id = $2 AND role = $3 AND status = 'active'
		FOR SHARE
	`, identityID, tenantID, string(role)).Scan(&membershipID)
	if err != nil || membershipID == "" {
		return ErrForbidden
	}
	return nil
}

func orderChatLifecycleAccess(state OrderLifecycleState) (canRead, canSend bool) {
	for _, activeState := range orderLifecycleDisputableStates {
		if state == activeState {
			return true, true
		}
	}
	switch state {
	case OrderLifecycleDisputed:
		return true, true
	case OrderLifecycleResolved:
		return true, false
	default:
		return false, false
	}
}
