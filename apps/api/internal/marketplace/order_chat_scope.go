package marketplace

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/messaging/chat"
)

// OrderChatScopeResolver composes Orders participant/lifecycle state with
// Support-owned explicit grants for Messaging's transaction-bound scope port.
// The caller supplies only an authenticated identity and server-selected tenant;
// actor role and eligibility are derived from persisted authorization state.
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
	if isCustomer && isProfessional {
		return chat.OrderChatScope{}, ErrForbidden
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
	lifecycleCanRead, lifecycleCanSend := orderChatLifecycleAccess(OrderLifecycleState(state))
	if isCustomer {
		scope.ActorRole = string(RoleCustomer)
		scope.CanRead, scope.CanSend = lifecycleCanRead, lifecycleCanSend
	} else if isProfessional {
		scope.ActorRole = string(RoleProfessional)
		scope.CanRead, scope.CanSend = lifecycleCanRead, lifecycleCanSend
	} else {
		grantID, accessLevel, canRead, canSend, err := resolveSupportOrderChatAccess(ctx, tx, principal, orderID)
		if err != nil {
			return chat.OrderChatScope{}, ErrForbidden
		}
		if !canRead {
			return chat.OrderChatScope{}, ErrForbidden
		}
		scope.ActorRole = string(RoleSupport)
		scope.SupportIdentityID = principal.IdentityID
		scope.SupportAccessGrantID = grantID
		scope.CanRead = lifecycleCanRead
		scope.CanSend = lifecycleCanSend && canSend && accessLevel == "read_send"
	}
	if !scope.CanRead {
		return chat.OrderChatScope{}, ErrForbidden
	}
	return scope, nil
}

func resolveSupportOrderChatAccess(ctx context.Context, tx pgx.Tx, principal chat.Principal, orderID string) (grantID, accessLevel string, canRead, canSend bool, err error) {
	var supportIdentityID string
	err = tx.QueryRow(ctx, `
		SELECT sa.identity_id
		FROM support_agents sa
		JOIN identity_memberships im
		  ON im.tenant_id=sa.tenant_id AND im.identity_id=sa.identity_id
		WHERE sa.tenant_id=$1 AND sa.identity_id=$2
		  AND sa.active=true AND im.role='support' AND im.status='active'
		FOR SHARE OF sa, im
	`, principal.TenantID, principal.IdentityID).Scan(&supportIdentityID)
	if err != nil || supportIdentityID != principal.IdentityID {
		return "", "", false, false, ErrForbidden
	}

	if err := lockSupportOrderChatAction(ctx, tx, principal.TenantID, principal.IdentityID, ActionSupportOrderChatRead); err != nil {
		return "", "", false, false, ErrForbidden
	}
	var sendAction string
	sendErr := tx.QueryRow(ctx, `
		SELECT action
		FROM support_agent_action_grants
		WHERE tenant_id=$1 AND identity_id=$2 AND action=$3 AND revoked_at IS NULL
		FOR SHARE
	`, principal.TenantID, principal.IdentityID, string(ActionSupportOrderChatSend)).Scan(&sendAction)
	if sendErr == nil {
		canSend = true
	} else if !errors.Is(sendErr, pgx.ErrNoRows) {
		return "", "", false, false, ErrForbidden
	}

	err = tx.QueryRow(ctx, `
		SELECT id, access_level
		FROM order_chat_support_access
		WHERE tenant_id=$1 AND order_id=$2 AND support_identity_id=$3
		  AND revoked_at IS NULL AND expires_at>transaction_timestamp()
		ORDER BY CASE access_level WHEN 'read_send' THEN 1 ELSE 0 END DESC,
		         expires_at DESC, created_at DESC, id DESC
		LIMIT 1
		FOR SHARE
	`, principal.TenantID, orderID, principal.IdentityID).Scan(&grantID, &accessLevel)
	if err != nil || grantID == "" || (accessLevel != "read" && accessLevel != "read_send") {
		return "", "", false, false, ErrForbidden
	}
	return grantID, accessLevel, true, canSend, nil
}

func lockSupportOrderChatAction(ctx context.Context, tx pgx.Tx, tenantID, identityID string, action Action) error {
	var grantedAction string
	err := tx.QueryRow(ctx, `
		SELECT action
		FROM support_agent_action_grants
		WHERE tenant_id=$1 AND identity_id=$2 AND action=$3 AND revoked_at IS NULL
		FOR SHARE
	`, tenantID, identityID, string(action)).Scan(&grantedAction)
	if err != nil || grantedAction != string(action) {
		return ErrForbidden
	}
	return nil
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
