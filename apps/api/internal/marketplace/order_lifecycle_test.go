package marketplace

import "testing"

func TestOrderLifecycleAllowedRoleEdges(t *testing.T) {
	for _, edge := range orderLifecycleEdges {
		if !canTransitionOrderLifecycle(edge.from, edge.to, edge.role) {
			t.Errorf("expected %s -> %s for role %s", edge.from, edge.to, edge.role)
		}
	}
	for _, state := range orderLifecycleCancellableStates {
		cases := []struct {
			to   OrderLifecycleState
			role Role
		}{
			{OrderLifecycleCancelledCustomer, RoleCustomer},
			{OrderLifecycleCancelledProfessional, RoleProfessional},
			{OrderLifecycleCancelledOperator, RoleOperator},
			{OrderLifecycleCancelledSystem, Role("system")},
		}
		for _, tc := range cases {
			if !canTransitionOrderLifecycle(state, tc.to, tc.role) {
				t.Errorf("expected %s -> %s for role %s", state, tc.to, tc.role)
			}
		}
	}
}

func TestOrderLifecycleRejectsForbiddenRoleAndTerminalEdges(t *testing.T) {
	for _, tc := range []struct {
		from OrderLifecycleState
		to   OrderLifecycleState
		role Role
	}{
		{OrderLifecycleRequested, OrderLifecycleAccepted, RoleCustomer},
		{OrderLifecycleRequested, OrderLifecycleOffered, RoleOperator},
		{OrderLifecycleOffered, OrderLifecycleAccepted, RoleCustomer},
		{OrderLifecycleAccepted, OrderLifecycleInProgress, RoleCustomer},
		{OrderLifecycleInProgress, OrderLifecycleCompletedByPro, RoleOperator},
		{OrderLifecycleCompletedByPro, OrderLifecycleConfirmed, RoleProfessional},
		{OrderLifecycleConfirmed, OrderLifecycleCancelledCustomer, RoleCustomer},
		{OrderLifecycleCancelledCustomer, OrderLifecycleRequested, RoleCustomer},
		{OrderLifecycleCancelledProfessional, OrderLifecycleMatching, RoleOperator},
		{OrderLifecycleSettled, OrderLifecycleResolved, RoleOperator},
		{OrderLifecycleResolved, OrderLifecycleSettled, Role("system")},
		{OrderLifecycleDisputed, OrderLifecycleConfirmed, RoleCustomer},
	} {
		if canTransitionOrderLifecycle(tc.from, tc.to, tc.role) {
			t.Errorf("unexpected transition %s -> %s for role %s", tc.from, tc.to, tc.role)
		}
	}
}
